package setup

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/lau6code/lc-mail/apps/api/internal/cert"
	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
	servicesetup "github.com/lau6code/lc-mail/apps/api/internal/service/setup"
)

// 邮件服务域的向导端点：预填配置、DNS 记录清单、DKIM 密钥、证书签发。
// 这些端点只在未初始化时可用，且都要带引导令牌：它们能连任意目标、签发证书。
func (h *Handlers) RegisterMailServer(r chi.Router) {
	r.Get("/setup/mail-server", h.handleSetupMailServer)
	r.Get("/setup/mail-server/dns", h.handleSetupMailServerDNS)
	r.Post("/setup/mail-server/dkim", h.handleSetupMailServerDKIM)
	r.Post("/setup/mail-server/certificate", h.handleSetupMailServerCertificate)
	r.Get("/setup/mail-server/certificate/{id}", h.handleSetupMailServerCertificateStatus)
}

// MailServerDNSResponse 是 DNS 记录清单的响应体。
type MailServerDNSResponse struct {
	// PublicIP 是记录里用的对外 IP（调用方没给时由服务端探测得到）。
	PublicIP string                            `json:"public_ip"`
	Groups   []servicesetup.MailServerDNSGroup `json:"groups"`
}

// DKIMKeyResponse 是一次 DKIM 密钥生成的结果：私钥进配置，公钥发布到 DNS。
type DKIMKeyResponse struct {
	PrivateKey   string `json:"private_key"`
	PublicRecord string `json:"public_record"`
}

// CertificateRequest 是发起证书签发的请求体。
type CertificateRequest struct {
	BootstrapToken string `json:"bootstrap_token"`
	// ContactEmail 是证书签发机构要联系用的邮箱；留空用 postmaster@localhost。
	ContactEmail string `json:"contact_email"`
	// Domains 是要签进证书的收信域名；留空按当前生效配置取。
	// 向导期配置还没落库，必须把用户填的域名传进来。
	Domains []string `json:"domains"`
}

// handleSetupMailServer 返回邮件服务域的生效配置（不含密文）。
func (h *Handlers) handleSetupMailServer(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	info, err := h.Setup.MailServerInfo()
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, info)
}

// handleSetupMailServerDNS 列出收信域名要发布到 DNS 的记录；ip 留空时探测本机出网地址。
func (h *Handlers) handleSetupMailServerDNS(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	query := r.URL.Query()
	result, err := h.Setup.MailServerDNSRecords(
		strings.TrimSpace(query.Get("ip")), queryDomains(query.Get("domains")), querySubdomains(query))
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, MailServerDNSResponse{
		PublicIP: result.PublicIP,
		Groups:   result.Groups,
	})
}

// handleSetupMailServerDKIM 生成一对 DKIM 密钥。
func (h *Handlers) handleSetupMailServerDKIM(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	var req struct {
		BootstrapToken string `json:"bootstrap_token"`
	}
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	privatePEM, publicRecord, err := h.Setup.GenerateDKIMKey()
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, DKIMKeyResponse{PrivateKey: privatePEM, PublicRecord: publicRecord})
}

// handleSetupMailServerCertificate 起一个证书签发任务。
func (h *Handlers) handleSetupMailServerCertificate(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	var req CertificateRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	if !h.BootstrapTokenOK(w, r, req.BootstrapToken) {
		return
	}
	job, err := h.startCertificate(req.ContactEmail, req.Domains)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, job)
}

// handleSetupMailServerCertificateStatus 返回签发任务的进度。
func (h *Handlers) handleSetupMailServerCertificateStatus(w http.ResponseWriter, r *http.Request) {
	if !h.SetupAvailable(w, r) {
		return
	}
	if !h.BootstrapTokenOK(w, r, r.URL.Query().Get("bootstrap_token")) {
		return
	}
	job, err := h.Setup.CertificateJob(chi.URLParam(r, "id"))
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, job)
}

// startCertificate 起签发任务；挑战方式固定为 HTTP-01。
func (h *Handlers) startCertificate(contactEmail string, domains []string) (*cert.Job, error) {
	certDomains, err := h.Setup.CertificateDomainsFor(domains)
	if err != nil {
		return nil, webapp.NewHTTPError(http.StatusBadRequest, webapp.ErrCodeInvalidRequest, err.Error(), nil)
	}
	return h.Setup.StartCertificateJob(certDomains, strings.TrimSpace(contactEmail))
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
