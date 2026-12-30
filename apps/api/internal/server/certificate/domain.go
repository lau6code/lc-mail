// Package certificate 是证书签发的 HTTP 端点：ACME 挑战应答、管理端的签发与续签操作。
package certificate

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	servicesetup "github.com/lau6code/lc-mail/apps/api/internal/service/setup"
)

type Handlers struct {
	*webapp.App
}

func New(app *webapp.App) *Handlers {
	return &Handlers{App: app}
}

// RegisterPublic 挂 ACME 挑战端点：证书签发机构来取 HTTP-01 挑战的应答内容。
// 公开是必须的——签发机构不带任何本实例的凭证。
func (h *Handlers) RegisterPublic(r chi.Router) {
	r.Get("/.well-known/acme-challenge/{token}", h.handleACMEChallenge)
}

// Register 挂管理端的证书操作端点。
func (h *Handlers) Register(r chi.Router, g webapp.Guards) {
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/certificate/mail-server/dns", h.handleDNSRecords)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/certificate/mail-server/dkim", h.handleDKIMKey)
	r.With(g.RoleAdmin, g.ReadWriteToken, g.SetupDone).Post("/admin/certificate/mail-server/certificate", h.handleIssueCertificate)
	r.With(g.RoleAdmin, g.ReadOnlyToken, g.SetupDone).Get("/admin/certificate/mail-server/certificate/{id}", h.handleCertificateStatus)
}

// handleACMEChallenge 回 HTTP-01 挑战的应答内容；令牌不存在就是 404。
func (h *Handlers) handleACMEChallenge(w http.ResponseWriter, r *http.Request) {
	if h.Certs == nil {
		http.NotFound(w, r)
		return
	}
	keyAuth, ok := h.Certs.HTTPKeyAuth(chi.URLParam(r, "token"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if _, err := w.Write([]byte(keyAuth)); err != nil {
		h.Logger.Error("写 ACME 挑战应答失败", "err", err)
	}
}

// DNSRecordsResponse 是 DNS 记录清单的响应体。
type DNSRecordsResponse struct {
	// PublicIP 是记录里用的对外 IP（调用方没给时由服务端探测得到）。
	PublicIP string                            `json:"public_ip"`
	Groups   []servicesetup.MailServerDNSGroup `json:"groups"`
}

// DKIMKeyResponse 是一次 DKIM 密钥生成的结果。
type DKIMKeyResponse struct {
	PrivateKey   string `json:"private_key"`
	PublicRecord string `json:"public_record"`
}

// IssueRequest 是发起证书签发的请求体。
type IssueRequest struct {
	// ContactEmail 是签发机构要联系用的邮箱。
	ContactEmail string `json:"contact_email"`
	// Domains 是要签进证书的收信域名；留空按当前生效配置取。
	Domains []string `json:"domains"`
}

// handleDNSRecords 列出收信域名要发布到 DNS 的记录。
func (h *Handlers) handleDNSRecords(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	result, err := h.Setup.MailServerDNSRecords(
		strings.TrimSpace(query.Get("ip")), queryDomains(query.Get("domains")), querySubdomains(query))
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, DNSRecordsResponse{
		PublicIP: result.PublicIP,
		Groups:   result.Groups,
	})
}

// handleDKIMKey 生成一对 DKIM 密钥。
func (h *Handlers) handleDKIMKey(w http.ResponseWriter, r *http.Request) {
	privatePEM, publicRecord, err := h.Setup.GenerateDKIMKey()
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, DKIMKeyResponse{PrivateKey: privatePEM, PublicRecord: publicRecord})
}

// handleIssueCertificate 起一个证书签发任务。
func (h *Handlers) handleIssueCertificate(w http.ResponseWriter, r *http.Request) {
	var req IssueRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	certDomains, err := h.Setup.CertificateDomainsFor(req.Domains)
	if err != nil {
		webapp.WriteError(w, http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error())
		return
	}
	job, err := h.Setup.StartCertificateJob(certDomains, strings.TrimSpace(req.ContactEmail))
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, job)
}

// handleCertificateStatus 返回签发任务的进度。
func (h *Handlers) handleCertificateStatus(w http.ResponseWriter, r *http.Request) {
	job, err := h.Setup.CertificateJob(chi.URLParam(r, "id"))
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, job)
}

// queryDomains 把逗号分隔的查询参数拆成域名列表。
func queryDomains(raw string) []string {
	out := []string{}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// querySubdomains 解析显式指定的子域清单：参数缺失返回 nil（按域名清单自动判断），
// 参数存在但为空返回空切片（明确不按子域处理）。
func querySubdomains(query map[string][]string) []string {
	raw, ok := query["subdomains"]
	if !ok {
		return nil
	}
	if len(raw) == 0 {
		return []string{}
	}
	return queryDomains(raw[0])
}
