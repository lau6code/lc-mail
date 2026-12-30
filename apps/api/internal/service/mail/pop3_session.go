package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
	"github.com/lau6code/lc-mail/apps/api/internal/store"
)

var (
	errPOP3MessageGone   = errors.New("POP3 邮件已不存在")
	errPOP3BadMessageNum = errors.New("POP3 邮件序号不合法")
)

// pop3Session 是一次 POP3 连接；快照只在认证成功时取一次，DELE 只改会话内标记。
type pop3Session struct {
	service *MailService
	conn    net.Conn
	// writer 只写不读：命令行长要限长，textproto.Conn 内置的读缓冲不限长，
	// 未认证的连接能用一条超长行把服务端内存吃满。
	writer *textproto.Writer
	// reader 专读命令行，与 writer 各读各的写，不共用缓冲。
	reader    *bufio.Reader
	tlsConfig *tls.Config
	// usingTLS 表示当前连接已加密：STLS 升级过，或 POP3S 口一开始就是 TLS。
	usingTLS   bool
	remoteAddr string

	username string
	user     *domain.User
	messages []pop3Message
}

type pop3Message struct {
	messageID int64
	size      int64
	sizeKnown bool
	deleted   bool
}

func newPOP3Session(service *MailService, conn net.Conn, tlsConfig *tls.Config, alreadyTLS bool) *pop3Session {
	return &pop3Session{
		service:    service,
		conn:       conn,
		writer:     &textproto.Writer{W: bufio.NewWriter(conn)},
		reader:     newPOP3CommandReader(conn),
		tlsConfig:  tlsConfig,
		usingTLS:   alreadyTLS,
		remoteAddr: conn.RemoteAddr().String(),
	}
}

func (s *pop3Session) serve() error {
	if err := s.replyOK("lc-mail POP3 server ready"); err != nil {
		return err
	}
	for {
		if err := s.conn.SetReadDeadline(time.Now().Add(pop3IODeadline)); err != nil {
			return err
		}
		line, err := s.readCommandLine()
		if err != nil {
			return err
		}
		quit, err := s.handleLine(line)
		if err != nil {
			return err
		}
		if quit {
			return nil
		}
	}
}

// newPOP3CommandReader 建读命令行的缓冲：比长度上限大一点，
// 整条命令行能一次读出，超限判定不会因为缓冲边界而含糊。
func newPOP3CommandReader(conn net.Conn) *bufio.Reader {
	return bufio.NewReaderSize(conn, pop3MaxCommandLine+1)
}

// readCommandLine 读一条命令行，长度上限 pop3MaxCommandLine。
// 超限直接断开连接：命令行的剩余字节没法安全跳过，让对端重连比继续解析更稳。
func (s *pop3Session) readCommandLine() (string, error) {
	var buf []byte
	for {
		chunk, err := s.reader.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > pop3MaxCommandLine {
			return "", fmt.Errorf("POP3 命令行超过 %d 字节", pop3MaxCommandLine)
		}
		if err == nil {
			return strings.TrimRight(string(buf), "\r\n"), nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return "", err
		}
	}
}

func (s *pop3Session) close() error {
	return s.conn.Close()
}

func (s *pop3Session) handleLine(line string) (bool, error) {
	command, arg := splitPOP3Command(line)
	switch command {
	case "CAPA":
		return false, s.handleCAPA()
	case "STLS":
		return false, s.handleSTLS()
	case "USER":
		return false, s.handleUSER(arg)
	case "PASS":
		return false, s.handlePASS(arg)
	case "QUIT":
		return true, s.handleQUIT()
	case "STAT", "LIST", "UIDL", "RETR", "TOP", "DELE", "RSET", "NOOP":
		if s.user == nil {
			return false, s.replyErr("not authenticated")
		}
		return false, s.handleMailboxCommand(command, arg)
	default:
		return false, s.replyErr("unknown command")
	}
}

func (s *pop3Session) handleMailboxCommand(command, arg string) error {
	switch command {
	case "STAT":
		return s.handleSTAT(arg)
	case "LIST":
		return s.handleLIST(arg)
	case "UIDL":
		return s.handleUIDL(arg)
	case "RETR":
		return s.handleRETR(arg)
	case "TOP":
		return s.handleTOP(arg)
	case "DELE":
		return s.handleDELE(arg)
	case "RSET":
		return s.handleRSET(arg)
	case "NOOP":
		return s.handleNOOP(arg)
	}
	return s.replyErr("unknown command")
}

func splitPOP3Command(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", ""
	}
	index := strings.IndexAny(line, " \t")
	if index < 0 {
		return strings.ToUpper(line), ""
	}
	return strings.ToUpper(line[:index]), strings.TrimSpace(line[index+1:])
}

func (s *pop3Session) handleCAPA() error {
	capabilities := []string{"USER", "UIDL", "TOP"}
	if s.tlsConfig != nil && !s.usingTLS {
		capabilities = append(capabilities, "STLS")
	}
	if err := s.replyOK("Capability list follows"); err != nil {
		return err
	}
	return s.writeDotLines(capabilities)
}

func (s *pop3Session) handleSTLS() error {
	if s.tlsConfig == nil {
		return s.replyErr("STLS not supported")
	}
	if s.usingTLS {
		return s.replyErr("already using TLS")
	}
	if s.user != nil {
		return s.replyErr("STLS not allowed after authentication")
	}
	if err := s.replyOK("Begin TLS negotiation"); err != nil {
		return err
	}
	tlsConn := tls.Server(s.conn, s.tlsConfig.Clone())
	if err := tlsConn.SetDeadline(time.Now().Add(pop3IODeadline)); err != nil {
		return err
	}
	if err := tlsConn.HandshakeContext(context.Background()); err != nil {
		s.service.logger.Info("POP3 STLS 握手失败", "remote", s.remoteAddr, "err", err)
		return err
	}
	if err := tlsConn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	s.conn = tlsConn
	s.writer = &textproto.Writer{W: bufio.NewWriter(tlsConn)}
	s.reader = newPOP3CommandReader(tlsConn)
	s.usingTLS = true
	// 升级前的 USER 参数不能沿用到加密会话里。
	s.username = ""
	return nil
}

func (s *pop3Session) handleUSER(arg string) error {
	if s.user != nil {
		return s.replyErr("already authenticated")
	}
	if s.tlsConfig != nil && !s.usingTLS {
		return s.replyErr("STLS required before authentication")
	}
	if arg == "" {
		return s.replyErr("missing username")
	}
	s.username = arg
	return s.replyOK("send PASS")
}

func (s *pop3Session) handlePASS(arg string) error {
	if s.user != nil {
		return s.replyErr("already authenticated")
	}
	if s.tlsConfig != nil && !s.usingTLS {
		return s.replyErr("STLS required before authentication")
	}
	if s.username == "" {
		return s.replyErr("send USER first")
	}
	user, err := s.service.verifyClientLogin(context.Background(), s.username, arg)
	if err != nil {
		if errors.Is(err, faults.ErrLoginLocked) {
			return s.replyErr("account locked")
		}
		if errors.Is(err, faults.ErrInvalidCredentials) {
			return s.replyErr("authentication failed")
		}
		s.service.logger.Error("POP3 认证出错", "username", s.username, "remote", s.remoteAddr, "err", err)
		return s.replyErr("authentication unavailable")
	}
	recipients, err := s.service.db.ListMailRecipients(context.Background(), user.ID, FolderInbox)
	if err != nil {
		s.service.logger.Error("POP3 读取收件箱快照失败",
			"user_id", user.ID, "remote", s.remoteAddr, "err", err)
		return s.replyErr("unable to open mailbox")
	}
	s.user = user
	s.messages = make([]pop3Message, len(recipients))
	for i, recipient := range recipients {
		s.messages[i].messageID = recipient.MessageID
	}
	return s.replyOK(fmt.Sprintf("maildrop has %d messages", len(s.messages)))
}

func (s *pop3Session) handleSTAT(arg string) error {
	if arg != "" {
		return s.replyErr("unexpected arguments")
	}
	count, total, err := s.maildropStatus()
	if err != nil {
		return s.failLoad("STAT", err)
	}
	return s.replyOK(fmt.Sprintf("%d %d", count, total))
}

func (s *pop3Session) handleLIST(arg string) error {
	if arg != "" {
		index, err := s.parseMessageNumber(arg)
		if err != nil {
			return s.replyErr("no such message")
		}
		size, err := s.messageSize(index)
		if err != nil {
			return s.failLoad("LIST", err)
		}
		return s.replyOK(fmt.Sprintf("%d %d", index+1, size))
	}
	lines := make([]string, 0, len(s.messages))
	for i := range s.messages {
		if s.messages[i].deleted {
			continue
		}
		size, err := s.messageSize(i)
		if err != nil {
			return s.failLoad("LIST", err)
		}
		lines = append(lines, fmt.Sprintf("%d %d", i+1, size))
	}
	if err := s.replyOK("scan listing follows"); err != nil {
		return err
	}
	return s.writeDotLines(lines)
}

func (s *pop3Session) handleUIDL(arg string) error {
	if arg != "" {
		index, err := s.parseMessageNumber(arg)
		if err != nil {
			return s.replyErr("no such message")
		}
		return s.replyOK(fmt.Sprintf("%d %s", index+1, s.uniqueID(index)))
	}
	lines := make([]string, 0, len(s.messages))
	for i := range s.messages {
		if s.messages[i].deleted {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d %s", i+1, s.uniqueID(i)))
	}
	if err := s.replyOK("unique-id listing follows"); err != nil {
		return err
	}
	return s.writeDotLines(lines)
}

func (s *pop3Session) handleRETR(arg string) error {
	index, err := s.parseMessageNumber(arg)
	if err != nil {
		return s.replyErr("no such message")
	}
	raw, err := s.loadRawMessage(s.messages[index].messageID)
	if err != nil {
		return s.failLoad("RETR", err)
	}
	if err := s.replyOK(fmt.Sprintf("%d octets", len(raw))); err != nil {
		return err
	}
	return s.writeDotPayload(raw)
}

func (s *pop3Session) handleTOP(arg string) error {
	fields := strings.Fields(arg)
	if len(fields) != 2 {
		return s.replyErr("usage: TOP msg lines")
	}
	index, err := s.parseMessageNumber(fields[0])
	if err != nil {
		return s.replyErr("no such message")
	}
	lines, err := strconv.Atoi(fields[1])
	if err != nil || lines < 0 {
		return s.replyErr("invalid line count")
	}
	raw, err := s.loadRawMessage(s.messages[index].messageID)
	if err != nil {
		return s.failLoad("TOP", err)
	}
	header, body := splitMessageHeaderBody(raw)
	if err := s.replyOK("top of message follows"); err != nil {
		return err
	}
	return s.writeDotPayload(header, firstLines(body, lines))
}

func (s *pop3Session) handleDELE(arg string) error {
	index, err := s.parseMessageNumber(arg)
	if err != nil {
		return s.replyErr("no such message")
	}
	if s.messages[index].deleted {
		return s.replyErr("message already marked deleted")
	}
	s.messages[index].deleted = true
	return s.replyOK(fmt.Sprintf("message %d deleted", index+1))
}

func (s *pop3Session) handleRSET(arg string) error {
	if arg != "" {
		return s.replyErr("unexpected arguments")
	}
	for i := range s.messages {
		s.messages[i].deleted = false
	}
	return s.replyOK(fmt.Sprintf("maildrop has %d messages", len(s.messages)))
}

func (s *pop3Session) handleNOOP(arg string) error {
	if arg != "" {
		return s.replyErr("unexpected arguments")
	}
	return s.replyOK("")
}

// handleQUIT 把会话里标删的邮件移入已删除。
// RFC 1939 §6：移除失败时服务端要回 "-ERR some deleted messages not removed"，
// 让客户端知道邮件没删掉；回 +OK 会让客户端以为删干净了，下次同步邮件又出现。
func (s *pop3Session) handleQUIT() error {
	if s.user != nil {
		failed := 0
		for i := range s.messages {
			if !s.messages[i].deleted {
				continue
			}
			messageID := s.messages[i].messageID
			if err := s.service.db.DeleteMailMessage(context.Background(), s.user.ID, messageID); err != nil {
				failed++
				s.service.logger.Error("POP3 退出时把邮件移入已删除失败",
					"user_id", s.user.ID, "message_id", messageID, "remote", s.remoteAddr, "err", err)
			}
		}
		if failed > 0 {
			return s.replyErr(fmt.Sprintf("%d 封标删的邮件没能移入已删除", failed))
		}
	}
	return s.replyOK("bye")
}

func (s *pop3Session) parseMessageNumber(arg string) (int, error) {
	number, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || number < 1 || number > len(s.messages) {
		return 0, errPOP3BadMessageNum
	}
	return number - 1, nil
}

func (s *pop3Session) uniqueID(index int) string {
	return strconv.FormatInt(s.messages[index].messageID, 10)
}

func (s *pop3Session) maildropStatus() (int, int64, error) {
	count := 0
	var total int64
	for i := range s.messages {
		if s.messages[i].deleted {
			continue
		}
		size, err := s.messageSize(i)
		if err != nil {
			return 0, 0, err
		}
		count++
		total += size
	}
	return count, total, nil
}

func (s *pop3Session) messageSize(index int) (int64, error) {
	message := &s.messages[index]
	if message.sizeKnown {
		return message.size, nil
	}
	raw, err := s.loadRawMessage(message.messageID)
	if err != nil {
		return 0, err
	}
	message.size = int64(len(raw))
	message.sizeKnown = true
	return message.size, nil
}

func (s *pop3Session) loadRawMessage(messageID int64) ([]byte, error) {
	ctx := context.Background()
	msg, _, err := s.service.db.GetMailMessage(ctx, s.user.ID, messageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errPOP3MessageGone
		}
		return nil, fmt.Errorf("取邮件 %d: %w", messageID, err)
	}
	return s.service.rawMessage(ctx, msg)
}

func (s *pop3Session) failLoad(command string, err error) error {
	if errors.Is(err, errPOP3MessageGone) {
		s.service.logger.Info("POP3 会话中的邮件已不存在",
			"user_id", s.user.ID, "command", command, "err", err)
		return s.replyErr("no such message")
	}
	s.service.logger.Error("POP3 加载邮件失败",
		"user_id", s.user.ID, "command", command, "err", err)
	return s.replyErr("unable to load message")
}

func splitMessageHeaderBody(raw []byte) ([]byte, []byte) {
	if index := bytes.Index(raw, []byte("\r\n\r\n")); index >= 0 {
		return raw[:index+4], raw[index+4:]
	}
	if index := bytes.Index(raw, []byte("\n\n")); index >= 0 {
		return raw[:index+2], raw[index+2:]
	}
	return raw, nil
}

func firstLines(body []byte, count int) []byte {
	if count <= 0 {
		return nil
	}
	seen := 0
	for i, b := range body {
		if b == '\n' {
			seen++
			if seen == count {
				return body[:i+1]
			}
		}
	}
	return body
}

func (s *pop3Session) replyOK(message string) error {
	if message == "" {
		return s.writeLine("+OK")
	}
	return s.writeLine("+OK " + message)
}

func (s *pop3Session) replyErr(message string) error {
	return s.writeLine("-ERR " + message)
}

func (s *pop3Session) writeLine(line string) error {
	if err := s.conn.SetWriteDeadline(time.Now().Add(pop3IODeadline)); err != nil {
		return err
	}
	return s.writer.PrintfLine("%s", line)
}

func (s *pop3Session) writeDotLines(lines []string) error {
	var builder strings.Builder
	for _, line := range lines {
		builder.WriteString(line)
		builder.WriteByte('\n')
	}
	return s.writeDotPayload([]byte(builder.String()))
}

func (s *pop3Session) writeDotPayload(parts ...[]byte) error {
	hasData := false
	for _, part := range parts {
		if len(part) > 0 {
			hasData = true
			break
		}
	}
	if !hasData {
		return s.writeLine(".")
	}
	if err := s.conn.SetWriteDeadline(time.Now().Add(pop3IODeadline)); err != nil {
		return err
	}
	writer := s.writer.DotWriter()
	for _, part := range parts {
		if _, err := writer.Write(part); err != nil {
			if closeErr := writer.Close(); closeErr != nil {
				return errors.Join(err, closeErr)
			}
			return err
		}
	}
	return writer.Close()
}
