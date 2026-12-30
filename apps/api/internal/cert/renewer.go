package cert

import (
	"context"
	"log/slog"
	"time"
)

// RenewerConfig 是续签需要的信息；由调用方从设置快照拼出来。
type RenewerConfig struct {
	// Domains 是要签进证书的域名。
	Domains []string
	// ContactEmail 是签发机构要联系用的邮箱。
	ContactEmail string
}

// RenewCheckInterval 是检查证书有效期的间隔。
const RenewCheckInterval = 12 * time.Hour

// StartRenewer 起一个后台协程定期检查证书有效期，快到期时续签；ctx 取消时停止。
// 每轮还会把运行中的证书跟上磁盘上那张：上一轮换证书失败时靠这里重试。
// snapshot 返回 false 表示当前没有要续签的证书（例如没开自动签发），这一轮跳过。
// 立刻返回：它是后台任务，不能挡住启动流程。
func (m *Manager) StartRenewer(
	ctx context.Context, snapshot func() (RenewerConfig, bool), logger *slog.Logger,
) {
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		ticker := time.NewTicker(RenewCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.renewIfNeeded(snapshot, logger)
			}
		}
	}()
}

func (m *Manager) renewIfNeeded(snapshot func() (RenewerConfig, bool), logger *slog.Logger) {
	cfg, ok := snapshot()
	if !ok || len(cfg.Domains) == 0 {
		return
	}
	// 每轮先把运行中的证书跟上磁盘上那张：上一轮换证书失败时靠这里重试，
	// 证书快过期时不能还拿旧的对外服务。
	m.applyRunningCertificate(logger)
	info, err := ReadInfo(m.dataDir)
	if err != nil {
		logger.Error("读证书信息失败，无法判断是否需要续签", "err", err)
		return
	}
	if info == nil {
		return
	}
	if time.Until(info.NotAfter) > RenewBefore {
		return
	}
	logger.Info("证书快到期，开始自动续签",
		"domains", cfg.Domains, "not_after", info.NotAfter)
	if _, err := m.Obtain(cfg.Domains, cfg.ContactEmail); err != nil {
		logger.Error("证书自动续签失败", "err", err)
		return
	}
	logger.Info("证书自动续签完成", "domains", cfg.Domains)
}

// applyRunningCertificate 把运行中的证书换成磁盘上那张。
// 换不上就记错误日志：这件事必须让人看见，不能装作已经换好了。
func (m *Manager) applyRunningCertificate(logger *slog.Logger) {
	if err := m.applyCertificate(); err != nil {
		logger.Error("运行中的证书没换上磁盘上的证书", "err", err)
	}
}
