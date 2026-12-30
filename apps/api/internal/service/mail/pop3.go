package mail

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/lau6code/lc-mail/apps/api/internal/config"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// POP3 单次读写的时限：客户端挂住时不能让连接永久占着 goroutine。
const pop3IODeadline = 30 * time.Second

// pop3MaxCommandLine 是命令行的长度上限：POP3 命令都很短，超长的一律不是正常客户端。
// 不限长的话，未认证的连接能用一条超长行把服务端内存吃满。
const pop3MaxCommandLine = 4 * 1024

// POP3 明文口与 POP3S 隐式 TLS 口的服务名，日志里靠它区分两个监听。
const (
	pop3ServiceName  = "POP3"
	pop3sServiceName = "POP3S"
)

// pop3Server 持有 POP3 监听器与活动连接，停止时关闭监听并等会话退出。
type pop3Server struct {
	service   *MailService
	listener  net.Listener
	tlsConfig *tls.Config
	// implicitTLS 表示连接一开始就是 TLS（POP3S 口）：会话不再提供 STLS 升级。
	implicitTLS bool
	// serviceName 是这个监听的服务名（日志里区分 POP3 与 POP3S 两个口）。
	serviceName string

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// startPOP3 起 POP3 明文口的监听，返回停止函数；端口为 0 或没有收信域名时返回 (nil, nil)。
func (s *MailService) startPOP3(cfg config.MailServerConfig, certs *tlsCertificate) (func(), error) {
	if cfg.POP3Port == 0 || len(cfg.Domains) == 0 {
		return nil, nil
	}
	return s.listenPOP3(cfg.POP3Port, certs.config(), false)
}

// startPOP3S 起 POP3S 端口的监听（隐式 TLS），返回停止函数；端口为 0 或没有收信域名时返回 (nil, nil)。
// POP3S 连接建立即 TLS，没有证书可提供：端口非 0 却没证书时让启动失败，
// 免得客户端连上来才发现这个口根本没法用。
func (s *MailService) startPOP3S(cfg config.MailServerConfig, certs *tlsCertificate) (func(), error) {
	if cfg.POP3SPort == 0 || len(cfg.Domains) == 0 {
		return nil, nil
	}
	tlsConfig := certs.config()
	if tlsConfig == nil {
		return nil, fmt.Errorf("%w: POP3S 必须配置 tls_cert 与 tls_key", faults.ErrMailServerMisconfigured)
	}
	return s.listenPOP3(cfg.POP3SPort, tlsConfig, true)
}

// listenPOP3 起一个 POP3 监听：implicitTLS 为 false 是明文口（配了证书可 STLS 升级），
// 为 true 是 POP3S 口（连接一开始就握手 TLS）。
func (s *MailService) listenPOP3(port int, tlsConfig *tls.Config, implicitTLS bool) (func(), error) {
	serviceName := pop3ServiceName
	if implicitTLS {
		serviceName = pop3sServiceName
	}
	addr := fmt.Sprintf(":%d", port)
	var listener net.Listener
	var err error
	if implicitTLS {
		listener, err = tls.Listen("tcp", addr, tlsConfig)
	} else {
		listener, err = net.Listen("tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("监听 %s 端口 %s: %w", serviceName, addr, err)
	}
	server := &pop3Server{
		service:     s,
		listener:    listener,
		tlsConfig:   tlsConfig,
		implicitTLS: implicitTLS,
		serviceName: serviceName,
		conns:       make(map[net.Conn]struct{}),
	}
	go server.serve()
	if implicitTLS {
		s.logger.Info("服务已启动", "service", serviceName, "addr", addr)
	} else {
		s.logger.Info("服务已启动", "service", serviceName, "addr", addr, "stls", tlsConfig != nil)
	}

	var once sync.Once
	return func() { once.Do(server.stop) }, nil
}

func (s *pop3Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.service.logger.Error("接受连接失败", "service", s.serviceName, "err", err)
			return
		}
		if !s.track(conn) {
			if closeErr := conn.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
				s.service.logger.Debug("关闭连接失败", "service", s.serviceName, "err", closeErr)
			}
			continue
		}
		go s.handle(conn)
	}
}

func (s *pop3Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[conn] = struct{}{}
	s.wg.Add(1)
	return true
}

func (s *pop3Server) handle(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()

	session := newPOP3Session(s.service, conn, s.tlsConfig, s.implicitTLS)
	err := session.serve()
	if closeErr := session.close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		s.service.logger.Debug("关闭连接失败", "service", s.serviceName, "remote", session.remoteAddr, "err", closeErr)
	}
	if err == nil || isPOP3Disconnect(err) {
		s.service.logger.Debug("会话结束", "service", s.serviceName, "remote", session.remoteAddr)
		return
	}
	s.service.logger.Info("会话异常结束", "service", s.serviceName, "remote", session.remoteAddr, "err", err)
}

func (s *pop3Server) stop() {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.mu.Unlock()

	if err := s.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.service.logger.Error("关闭监听失败", "service", s.serviceName, "err", err)
	}
	// 关掉活动连接让会话立即退出，否则关停要等每个连接耗完读超时。
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			s.service.logger.Debug("关闭连接失败", "service", s.serviceName, "err", err)
		}
	}
	s.wg.Wait()
	s.service.logger.Info("服务已停止", "service", s.serviceName)
}

// isPOP3Disconnect 判断会话结束是否只是客户端断开或读超时，这类不是服务端故障。
func isPOP3Disconnect(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
