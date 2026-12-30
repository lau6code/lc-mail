// Package config 加载配置：默认值 → YAML → 环境变量；system_settings 由 settings 服务运行期叠加。
package config

import "time"

type Config struct {
	DataDir   string          `yaml:"-"`
	Server    ServerConfig    `yaml:"server"`
	Database  DatabaseConfig  `yaml:"database"`
	Storage   StorageConfig   `yaml:"storage"`
	Cache     CacheConfig     `yaml:"cache"`
	Core      CoreConfig      `yaml:"core"`
	Access    AccessConfig    `yaml:"access"`
	Session   SessionConfig   `yaml:"session"`
	Password  PasswordConfig  `yaml:"password_transport"`
	LDAP      LDAPConfig      `yaml:"ldap"`
	Logging   LoggingConfig   `yaml:"logging"`
	Audit     AuditConfig     `yaml:"audit"`
	TwoFactor TwoFactorConfig `yaml:"twofactor"`
	Mail      MailConfig      `yaml:"mail"`
	// MailServer 是邮件服务域（收信 + 邮箱）的配置，与 Mail（验证码发信通道）互不干扰。
	MailServer MailServerConfig `yaml:"mail_server"`
	Ops        OpsConfig        `yaml:"ops"`
}

type ServerConfig struct {
	ListenAddr string `yaml:"listen_addr"`
	// ReadHeaderTimeoutSeconds 是请求头的读取时限（秒），挡慢速头攻击。
	// http.Server 字段启动时读一次，改它要重启（设置层标 T1）。
	ReadHeaderTimeoutSeconds int `yaml:"read_header_timeout_seconds"`
	// IdleTimeoutSeconds 是空闲连接的保留时长（秒），同样是启动时读一次的 T1 项。
	IdleTimeoutSeconds int `yaml:"idle_timeout_seconds"`
	// RequestTimeoutSeconds 是单个请求从进入到响应完成的总时长上限（秒）。
	// 由请求中间件按设置快照逐请求套 deadline，T0 热生效。
	RequestTimeoutSeconds int `yaml:"request_timeout_seconds"`
}

// HTTP 超时（秒）：配置层与设置层共用这一份范围。
const (
	MinReadHeaderTimeoutSeconds = 1
	MaxReadHeaderTimeoutSeconds = 300
	MinIdleTimeoutSeconds       = 1
	MaxIdleTimeoutSeconds       = 86400
	MinRequestTimeoutSeconds    = 1
	MaxRequestTimeoutSeconds    = 86400
)

type DatabaseConfig struct {
	Driver     string `yaml:"driver"`
	SQLitePath string `yaml:"sqlite_path"`
	// 只把 Password 当密文凭据，拆字段存是为了排查时能看见主机与库名。
	Host     string `yaml:"host"`
	Port     string `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Name     string `yaml:"name"`
	Schema   string `yaml:"schema"`
	SSLMode  string `yaml:"ssl_mode"`
	// TablePrefix 原样拼在表名前（不自动补 `_`），空串 = 无前缀；建表时固化。
	TablePrefix string `yaml:"table_prefix"`
	// QueryTimeoutSeconds 是单条 SQL 语句的时限（秒），store 层逐条套 deadline。
	QueryTimeoutSeconds int `yaml:"query_timeout_seconds"`
	// TxTimeoutSeconds 是整个事务的时限（秒），从 BEGIN 起算。
	TxTimeoutSeconds int `yaml:"tx_timeout_seconds"`
	// MaxOpenConns / MaxIdleConns 是连接池的打开/空闲上限；sqlite 强制走 1/1（单写者）。
	MaxOpenConns int `yaml:"max_open_conns"`
	MaxIdleConns int `yaml:"max_idle_conns"`
	// ConnMaxLifetimeSeconds / ConnMaxIdleTimeSeconds 是连接存活/空闲上限（秒），0 表示不限制。
	ConnMaxLifetimeSeconds int `yaml:"conn_max_lifetime_seconds"`
	ConnMaxIdleTimeSeconds int `yaml:"conn_max_idle_time_seconds"`
}

// 数据库语句/事务超时（秒）：配置层与设置层共用这一份范围。
const (
	MinQueryTimeoutSeconds = 1
	MaxQueryTimeoutSeconds = 3600
	MinTxTimeoutSeconds    = 1
	MaxTxTimeoutSeconds    = 86400
)

// 数据库连接池范围：配置层与设置层共用。
const (
	MinDatabaseMaxOpenConns           = 1
	MaxDatabaseMaxOpenConns           = 1000
	MinDatabaseMaxIdleConns           = 0
	MaxDatabaseMaxIdleConns           = 1000
	MinDatabaseConnMaxLifetimeSeconds = 0
	MaxDatabaseConnMaxLifetimeSeconds = 86400
	MinDatabaseConnMaxIdleTimeSeconds = 0
	MaxDatabaseConnMaxIdleTimeSeconds = 86400
)

type StorageConfig struct {
	Driver string       `yaml:"driver"`
	Local  LocalStorage `yaml:"local"`
	S3     S3Storage    `yaml:"s3"`
}

type LocalStorage struct {
	Root string `yaml:"root"`
}

type S3Storage struct {
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	PathStyle bool   `yaml:"path_style"`
}

type CacheConfig struct {
	Driver string     `yaml:"driver"`
	Local  LocalCache `yaml:"local"`
	Redis  RedisCache `yaml:"redis"`
}

type LocalCache struct {
	MaxEntries int `yaml:"max_entries"`
}

type RedisCache struct {
	Host        string        `yaml:"host"`
	Port        int           `yaml:"port"`
	Password    string        `yaml:"password"`
	DB          int           `yaml:"db"`
	Prefix      string        `yaml:"prefix"`
	TLS         bool          `yaml:"tls"`
	DialTimeout time.Duration `yaml:"dial_timeout"`
	ReadTimeout time.Duration `yaml:"read_timeout"`
	// PoolSize 是基础连接数，0 表示跟随 go-redis 默认（10×CPU 核数）。
	PoolSize int `yaml:"pool_size"`
	// MinIdleConns 是最小空闲连接数。
	MinIdleConns int `yaml:"min_idle_conns"`
	// MaxActiveConns 是最大活跃连接数（硬上限），0 表示不限制。
	MaxActiveConns int `yaml:"max_active_conns"`
	// PoolTimeoutSeconds 是取连接的等待上限（秒）。
	PoolTimeoutSeconds int `yaml:"pool_timeout_seconds"`
	// ConnMaxLifetimeSeconds / ConnMaxIdleTimeSeconds 是连接存活/空闲上限（秒），0 表示不限制。
	ConnMaxLifetimeSeconds int `yaml:"conn_max_lifetime_seconds"`
	ConnMaxIdleTimeSeconds int `yaml:"conn_max_idle_time_seconds"`
}

// Redis 连接池范围：配置层与设置层共用。
const (
	MinRedisPoolSize               = 0
	MaxRedisPoolSize               = 10000
	MinRedisMinIdleConns           = 0
	MaxRedisMinIdleConns           = 10000
	MinRedisMaxActiveConns         = 0
	MaxRedisMaxActiveConns         = 10000
	MinRedisPoolTimeoutSeconds     = 1
	MaxRedisPoolTimeoutSeconds     = 300
	MinRedisConnMaxLifetimeSeconds = 0
	MaxRedisConnMaxLifetimeSeconds = 86400
	MinRedisConnMaxIdleTimeSeconds = 0
	MaxRedisConnMaxIdleTimeSeconds = 86400
)

// ConnChanged 只看连接参数：重建 local 后端会清空缓存。
func (c CacheConfig) ConnChanged(o CacheConfig) bool {
	return c.Driver != o.Driver ||
		c.Redis.Host != o.Redis.Host ||
		c.Redis.Port != o.Redis.Port ||
		c.Redis.Password != o.Redis.Password ||
		c.Redis.DB != o.Redis.DB ||
		c.Redis.Prefix != o.Redis.Prefix ||
		c.Redis.TLS != o.Redis.TLS ||
		c.Redis.PoolSize != o.Redis.PoolSize ||
		c.Redis.MinIdleConns != o.Redis.MinIdleConns ||
		c.Redis.MaxActiveConns != o.Redis.MaxActiveConns ||
		c.Redis.PoolTimeoutSeconds != o.Redis.PoolTimeoutSeconds ||
		c.Redis.ConnMaxLifetimeSeconds != o.Redis.ConnMaxLifetimeSeconds ||
		c.Redis.ConnMaxIdleTimeSeconds != o.Redis.ConnMaxIdleTimeSeconds
}

type CoreConfig struct {
	SystemTitle              string `yaml:"system_title"`
	DocsURL                  string `yaml:"docs_url"`
	PublicURL                string `yaml:"public_url"`
	JWTTTLSeconds            int    `yaml:"jwt_ttl_seconds"`
	JWTRenewThresholdSeconds int    `yaml:"jwt_renew_threshold_seconds"`
	SessionCookieSecure      string `yaml:"session_cookie_secure"`
	UserTokenTTLSeconds      int    `yaml:"user_token_ttl_seconds"`
	// 不限制上传等于任意登录用户都能写满磁盘。
	MaxUploadBytes int `yaml:"max_upload_bytes"`
	// MaxJSONBodyBytes 是 JSON 请求体的上限（字节），超出回 413。
	MaxJSONBodyBytes int `yaml:"max_json_body_bytes"`
}

const (
	MinJSONBodyBytes     = 1 << 16
	MaxJSONBodyBytes     = 1 << 30
	DefaultJSONBodyBytes = 32 << 20
)

const (
	MinJWTTTLSeconds            = 300
	MaxJWTTTLSeconds            = 2592000
	MinJWTRenewThresholdSeconds = 1
	MaxJWTRenewThresholdSeconds = 2592000
)

// 邮件验证码有效期（秒）：1 分钟到 1 小时。配置层与设置层共用这一份范围。
const (
	MinEmailCodeTTLSeconds = 60
	MaxEmailCodeTTLSeconds = 3600
	// DefaultEmailCodeTTLSeconds 是默认有效期：5 分钟。
	DefaultEmailCodeTTLSeconds = 300
)

// 上传大小上限（字节）：配置层与设置层共用这一份范围。
const (
	MinUploadBytes     = 1 << 20
	MaxUploadBytes     = 1 << 30
	DefaultUploadBytes = 100 << 20
)

type AccessConfig struct {
	LoginFailLimit    int  `yaml:"login_fail_limit"`
	LoginLockSeconds  int  `yaml:"login_lock_seconds"`
	AllowMultiSession bool `yaml:"allow_multi_session"`
}

type TwoFactorConfig struct {
	Mode string `yaml:"mode"`
	// EmailCodeTTLSeconds 是邮件验证码的有效期（秒）。
	EmailCodeTTLSeconds int `yaml:"email_code_ttl_seconds"`
}

// 二次认证模式的唯一真源。
const (
	TwoFactorModeNone  = "none"
	TwoFactorModeMFA   = "mfa"
	TwoFactorModeEmail = "email"
)

type MailConfig struct {
	SMTPHost     string `yaml:"smtp_host"`
	SMTPPort     int    `yaml:"smtp_port"`
	SMTPUsername string `yaml:"smtp_username"`
	SMTPPassword string `yaml:"smtp_password"`
	SMTPSecurity string `yaml:"smtp_security"`
	FromAddress  string `yaml:"from_address"`
}

// MailServerConfig 是邮件服务域的参数：收信（端口、域名、限额）与外发（直投或中继、DKIM、提交端口）。
type MailServerConfig struct {
	// Domains 是收信域名列表；为空表示不收信。
	Domains []string `yaml:"domains"`
	// SMTPPort 是收信端口（明文 SMTP）。
	SMTPPort int `yaml:"smtp_port"`
	// MaxMessageBytes 是单封邮件大小上限（字节）。
	MaxMessageBytes int `yaml:"max_message_bytes"`
	// MaxRecipients 是单封邮件收件人数上限；0 表示不限制收件人数。
	MaxRecipients int `yaml:"max_recipients"`
	// SpamFilterLevel 决定未知收件人邮件的丢弃条件，见 settings 里的说明。
	SpamFilterLevel int `yaml:"spam_filter_level"`
	// AdKeywords 是广告邮件的判定关键词；标题或正文命中任一关键词即进广告箱。
	AdKeywords []string `yaml:"ad_keywords"`
	// SubmissionPort 是提交端口（已认证的发信客户端）；0 表示不监听。
	SubmissionPort int `yaml:"submission_port"`
	// SMTPSPort 是 SMTPS 提交端口（隐式 TLS，已认证的发信客户端）；0 表示不监听。
	SMTPSPort int `yaml:"smtps_port"`
	// OutboundMode 是外发方式：direct = MX 直投，relay = 经中继投递。
	OutboundMode string `yaml:"outbound_mode"`
	// RelayHost 是中继主机；OutboundMode=relay 时必填。
	RelayHost string `yaml:"relay_host"`
	// RelayPort 是中继端口。
	RelayPort int `yaml:"relay_port"`
	// RelayUsername 是中继账号；留空表示不认证。
	RelayUsername string `yaml:"relay_username"`
	// RelayPassword 是中继口令，密文落盘。
	RelayPassword string `yaml:"relay_password"`
	// RelaySecurity 是中继传输安全：none / starttls / tls。
	RelaySecurity string `yaml:"relay_security"`
	// CertificateMode 是证书的取得方式：空串 = 用户自己放证书（填 tls_cert 与 tls_key）；
	// http = 自动签发并用 HTTP-01 挑战续签。
	CertificateMode string `yaml:"certificate_mode"`
	// PlaintextFallback 决定直投时是否允许明文回退（关掉后只走 STARTTLS 与隐式 TLS）。
	PlaintextFallback bool `yaml:"plaintext_fallback"`
	// DKIMSelector 是 DKIM 选择器；与私钥同时为空表示不签名。
	DKIMSelector string `yaml:"dkim_selector"`
	// DKIMPrivateKey 是 DKIM 私钥（PEM，PKCS#8），密文落盘。
	DKIMPrivateKey string `yaml:"dkim_private_key"`
	// TLSCert 是提交端口与 POP3 的 STARTTLS、IMAP 的隐式 TLS 用的证书文件路径；留空表示不提供 TLS。
	TLSCert string `yaml:"tls_cert"`
	// TLSKey 是证书对应的私钥文件路径。
	TLSKey string `yaml:"tls_key"`
	// IMAPPort 是 IMAP 端口（隐式 TLS）；0 表示不监听。
	IMAPPort int `yaml:"imap_port"`
	// POP3Port 是 POP3 端口；0 表示不监听。
	POP3Port int `yaml:"pop3_port"`
	// POP3SPort 是 POP3S 端口（隐式 TLS）；0 表示不监听。
	POP3SPort int `yaml:"pop3s_port"`
}

// 外发方式与传输安全的取值：配置层与设置层共用这一份口径。
const (
	// OutboundModeDirect 是 MX 直投。
	OutboundModeDirect = "direct"
	// OutboundModeRelay 是经中继投递。
	OutboundModeRelay = "relay"

	// RelaySecurityNone 是明文传输。
	RelaySecurityNone = "none"
	// RelaySecurityStartTLS 是 STARTTLS 传输。
	RelaySecurityStartTLS = "starttls"
	// RelaySecurityTLS 是隐式 TLS（465）传输。
	RelaySecurityTLS = "tls"
)

// 收信与外发参数的取值范围与默认值：配置层与设置层共用这一份，避免设置页能填、启动就报错。
const (
	MinMailServerSMTPPort        = 1
	MaxMailServerSMTPPort        = 65535
	MinMailServerSpamFilterLevel = 0
	MaxMailServerSpamFilterLevel = 3
	MinMailServerMaxMessageBytes = 1
	// MinMailServerMaxRecipients 是 0：0 表示不限制收件人数。
	MinMailServerMaxRecipients = 0
	// MinMailServerSubmissionPort 是 0：提交端口默认不监听。
	MinMailServerSubmissionPort = 0
	MaxMailServerSubmissionPort = 65535
	// MinMailServerSMTPSPort 是 0：SMTPS 提交端口可以关掉。
	MinMailServerSMTPSPort = 0
	MaxMailServerSMTPSPort = 65535
	MinMailServerRelayPort = 1
	MaxMailServerRelayPort = 65535
	// IMAP / POP3 端口同样是 0 表示不监听：启用邮件服务不该顺带占两个端口。
	// 证书签发方式：空串（自己放证书）、http。
	CertificateModeHTTP = "http"

	MinMailServerIMAPPort  = 0
	MaxMailServerIMAPPort  = 65535
	MinMailServerPOP3Port  = 0
	MaxMailServerPOP3Port  = 65535
	MinMailServerPOP3SPort = 0
	MaxMailServerPOP3SPort = 65535

	DefaultMailServerSMTPPort        = 25
	DefaultMailServerMaxMessageBytes = 26214400
	DefaultMailServerMaxRecipients   = 50
	// 默认端口取邮件服务的标准口：25 收信、587 提交、993 IMAP（隐式 TLS）、
	// 110 POP3、995 POP3S（隐式 TLS）。
	DefaultMailServerSubmissionPort = 587
	DefaultMailServerSMTPSPort      = 465
	DefaultMailServerIMAPPort       = 993
	DefaultMailServerPOP3Port       = 110
	DefaultMailServerPOP3SPort      = 995
	DefaultMailServerRelayPort      = 587
	DefaultMailServerOutboundMode   = OutboundModeDirect
	DefaultMailServerRelaySecurity  = RelaySecurityStartTLS
)

// DefaultMailServerAdKeywords 是广告箱的默认判定关键词；标题或正文命中任一即进广告箱。
// 关键词偏保守：只收公认的推广词，避免把正常往来邮件误投进广告箱。
var DefaultMailServerAdKeywords = []string{
	"广告", "推广", "促销", "优惠码", "限时", "秒杀", "特价", "折扣", "退订",
	"unsubscribe", "promotion", "discount", "advertisement",
}

type SessionConfig struct {
	// CookieName 不是设置项，只是配置文件专有字段。
	CookieName string `yaml:"cookie_name"`
}

type PasswordConfig struct {
	// 默认值必须与设置项 password_transport.mode 一致。
	Mode string `yaml:"mode"`
}

type LDAPConfig struct {
	Enabled     bool   `yaml:"enabled"`
	URL         string `yaml:"url"`
	DC          string `yaml:"dc"`
	UserSegment string `yaml:"user_segment"`
	StartTLS    bool   `yaml:"start_tls"`
	AllowCreate bool   `yaml:"allow_create"`
	TimeoutSec  int    `yaml:"timeout_sec"`
}

type AuditConfig struct {
	RetainDays int `yaml:"retain_days"`
}

// OpsConfig 是系统运维的运行期参数：只管本进程的指标采集，不涉及宿主机。
type OpsConfig struct {
	// MetricsIntervalSeconds 是指标采样间隔（秒）。
	MetricsIntervalSeconds int `yaml:"metrics_interval_seconds"`
	// MetricsRetentionDays 是指标保留天数，超期记录被删除。
	MetricsRetentionDays int `yaml:"metrics_retention_days"`
}

// 指标采集参数的取值范围：配置层与设置层共用这一份常量。
const (
	MinMetricsIntervalSeconds = 10
	MaxMetricsIntervalSeconds = 3600
	MinMetricsRetentionDays   = 1
	MaxMetricsRetentionDays   = 365
)

type LoggingConfig struct {
	Level  string        `yaml:"level"`
	Output string        `yaml:"output"`
	File   FileLogConfig `yaml:"file"`
}

type FileLogConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Dir        string `yaml:"dir"`
	Filename   string `yaml:"filename"`
	MaxSizeMB  int    `yaml:"max_size_mb"`
	Rotate     string `yaml:"rotate"`
	RetainDays int    `yaml:"retain_days"`
}
