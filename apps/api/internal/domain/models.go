package domain

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	Email        string `json:"email"`
	PasswordHash string `json:"-"`
	// source=local 的账号绝不回退到 LDAP。
	Source    string `json:"source"`
	Disabled  bool   `json:"disabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	// 取头像走 GET /api/v1/users/{id}/avatar：/files/{id}/content 带 attachment，浏览器不渲染。
	AvatarFileID *int64 `json:"avatar_file_id"`
	// CreatedBy / UpdatedBy 是操作者 user_id；NULL = 无操作者（向导、种子、启动期迁移）。
	// 名字由仓储层 JOIN users 带出，操作者被删后为空串。
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
	// Roles 由 UserRoleKeys 单独取，避免 N+1。
	Roles []string `json:"roles"`
	// "" = 跟随全局模式；"mfa"/"email" 强制该通道；"disabled" 强制关闭。
	TwoFAPolicy string `json:"twofa_policy"`
	// 密钥绝不出现在任何 API 响应里。
	MFASecret  string `json:"-"`
	MFABoundAt *int64 `json:"mfa_bound_at,omitempty"`
}

type Role struct {
	ID            int64  `json:"id"`
	Key           string `json:"key"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Builtin       bool   `json:"builtin"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
	UserCount     int    `json:"user_count"`
}

const (
	TokenScopeReadOnly  = "readonly"
	TokenScopeReadWrite = "readwrite"
)

type UserToken struct {
	ID            int64  `json:"id"`
	UserID        int64  `json:"-"`
	Name          string `json:"name"`
	TokenHash     string `json:"-"`
	TokenPrefix   string `json:"token_prefix"`
	Scope         string `json:"scope"`
	CreatedAt     int64  `json:"created_at"`
	ExpiresAt     *int64 `json:"expires_at"`
	LastUsedAt    *int64 `json:"last_used_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

type File struct {
	ID             int64  `json:"id"`
	StorageKey     string `json:"-"`
	Backend        string `json:"backend"`
	Filename       string `json:"filename"`
	ContentType    string `json:"content_type"`
	SizeBytes      int64  `json:"size_bytes"`
	ChecksumSHA256 string `json:"checksum_sha256"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	CreatedBy      *int64 `json:"created_by"`
	CreatedByName  string `json:"created_by_name"`
	UpdatedBy      *int64 `json:"updated_by"`
	UpdatedByName  string `json:"updated_by_name"`
}

// Setting.Value 已反序列化成 Go 值，数字是 json.Number（避免大整数丢精度）。
type Setting struct {
	Key           string `json:"key"`
	Value         any    `json:"value"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

// 存储迁移运行状态：running | done | failed。
type StorageMigrationRun struct {
	ID            int64  `json:"id"`
	FromDriver    string `json:"from_driver"`
	ToDriver      string `json:"to_driver"`
	Status        string `json:"status"`
	TotalFiles    int    `json:"total_files"`
	MigratedFiles int    `json:"migrated_files"`
	FailedFiles   int    `json:"failed_files"`
	Error         string `json:"error"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	FinishedAt    *int64 `json:"finished_at"`
	CreatedBy     *int64 `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	UpdatedBy     *int64 `json:"updated_by"`
	UpdatedByName string `json:"updated_by_name"`
}

// 已复制到目标后端、等待切换 storage_key 的暂存行。
type MigrationStaging struct {
	FileID         int64  `json:"file_id"`
	RunID          int64  `json:"run_id"`
	NewStorageKey  string `json:"new_storage_key"`
	ChecksumSHA256 string `json:"checksum_sha256"`
	MigratedAt     int64  `json:"migrated_at"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	CreatedBy      *int64 `json:"created_by"`
	CreatedByName  string `json:"created_by_name"`
	UpdatedBy      *int64 `json:"updated_by"`
	UpdatedByName  string `json:"updated_by_name"`
}

// MailMessage 是邮件本体。Direction 为 0 收信、1 发信；正文留在本表，附件走文件存储服务。
type MailMessage struct {
	ID            int64    `json:"id"`
	Direction     int      `json:"direction"` // 0 收信 1 发信
	Subject       string   `json:"subject"`
	FromName      string   `json:"from_name"`
	FromAddress   string   `json:"from_address"`
	ReplyTo       string   `json:"reply_to"`
	ToAddress     []string `json:"to_address"`
	CcAddress     []string `json:"cc_address"`
	BccAddress    []string `json:"bcc_address"`
	TextBody      string   `json:"text_body"`
	HtmlBody      string   `json:"html_body"`
	SizeBytes     int64    `json:"size_bytes"`
	MessageID     string   `json:"message_id"`
	SPFPass       bool     `json:"spf_pass"`
	DKIMPass      bool     `json:"dkim_pass"`
	DeliveryError string   `json:"delivery_error"`
	ReceivedAt    int64    `json:"received_at"`
	SentAt        int64    `json:"sent_at"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedAt     int64    `json:"updated_at"`
	// RecalledAt 是撤回时间（unix 秒），0 = 未撤回。只有发件人的副本会有这个值。
	RecalledAt int64 `json:"recalled_at"`
}

// MailRecallRecipient 是撤回结果里的一个收件人：撤回来了还是没有。
type MailRecallRecipient struct {
	Address string `json:"address"`
	// Recalled 为真表示这封信在对方那里已经撤掉。
	Recalled bool `json:"recalled"`
	// Reason 说明为什么没撤回来；撤回来了就是空串。
	Reason string `json:"reason,omitempty"`
}

// MailRecipient 是「某个用户在某封邮件上的状态」：一封邮件对多个收件人各一行。
// Folder 是 inbox|sent|deleted|junk 或自定义文件夹 ID 的十进制字符串；Status 为 0 正常、1 已删除、2 垃圾。
type MailRecipient struct {
	MessageID int64  `json:"message_id"`
	UserID    int64  `json:"user_id"`
	Folder    string `json:"folder"`
	IsRead    bool   `json:"is_read"`
	Status    int    `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

// MailAttachment 只存附件的文件引用，字节由文件存储服务持有。
type MailAttachment struct {
	ID          int64  `json:"id"`
	MessageID   int64  `json:"message_id"`
	FileID      int64  `json:"file_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	CreatedAt   int64  `json:"created_at"`
}

// MailItem 是列表与详情共用的响应项：邮件本体 + 该用户的收件状态 + 附件清单。
type MailItem struct {
	MailMessage
	IsRead      bool             `json:"is_read"`
	Attachments []MailAttachment `json:"attachments"`
}

// MailFolder 是用户的自定义邮件文件夹；ParentID 为 0 表示顶层。
type MailFolder struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	ParentID  int64  `json:"parent_id"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// MailFolderStat 是某个文件夹的占用统计：Folder 是文件夹键（系统文件夹用名字，
// 自定义文件夹用十进制 ID），Path 是自顶层的显示路径（test/test1），
// Count、UnreadCount 与 SizeBytes 是该文件夹及其所有子文件夹的合计。
type MailFolderStat struct {
	Folder      string `json:"folder"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	System      bool   `json:"system"`
	Depth       int    `json:"depth"`
	Count       int    `json:"count"`
	UnreadCount int    `json:"unread_count"`
	SizeBytes   int64  `json:"size_bytes"`
}

// MailFolderStats 是文件夹统计的完整结果：Folders 按系统文件夹、自定义层级顺序排列，
// TotalCount 与 TotalSizeBytes 是顶层文件夹的合计（子文件夹已含在父文件夹里，不重复计）。
type MailFolderStats struct {
	Folders        []MailFolderStat `json:"folders"`
	TotalCount     int              `json:"total_count"`
	TotalSizeBytes int64            `json:"total_size_bytes"`
}

// MailRuleCondition 是收信规则的一条条件（字段与匹配方式见邮件服务规格 §6.5）。
type MailRuleCondition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// MailRuleAction 是收信规则的一条动作；folder 仅 move 使用，
// addresses 与 remove_original 仅 forward 使用。
type MailRuleAction struct {
	Type   string `json:"type"`
	Folder string `json:"folder,omitempty"`
	// Addresses 是 forward 的目标地址列表，逐个地址独立投递。
	Addresses []string `json:"addresses,omitempty"`
	// RemoveOriginal 为 true 时，forward 全部投递成功后才删掉原件；缺省为 false 表示保留原件。
	RemoveOriginal bool `json:"remove_original,omitempty"`
}

// MailRule 是用户的收信规则；Conditions / Actions 在库里是 JSON 文本列。
type MailRule struct {
	ID         int64               `json:"id"`
	UserID     int64               `json:"user_id"`
	Name       string              `json:"name"`
	Priority   int                 `json:"priority"`
	Enabled    bool                `json:"enabled"`
	Conditions []MailRuleCondition `json:"conditions"`
	Actions    []MailRuleAction    `json:"actions"`
	// ForwardFailCount 是这条规则的转发失败次数，成功转发一次即清零。
	ForwardFailCount int    `json:"forward_fail_count"`
	ForwardLastError string `json:"forward_last_error"`
	// ForwardLastErrorAt 是最近一次转发失败的时间（unix 秒），没有失败时为 0。
	ForwardLastErrorAt int64 `json:"forward_last_error_at"`
	CreatedAt          int64 `json:"created_at"`
	UpdatedAt          int64 `json:"updated_at"`
}

// 拒收规则的类型。
const (
	MailRejectRuleKindDomain = "domain"
	MailRejectRuleKindEmail  = "email"
	MailRejectRuleKindIP     = "ip"
)

// MailRejectRule 是实例级拒收规则：命中即在 SMTP 收信阶段拒收该邮件。
type MailRejectRule struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Note      string `json:"note"`
	Enabled   bool   `json:"enabled"`
	CreatedBy int64  `json:"created_by"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// MailUserRejectRule 是用户自己的拒收规则：命中只在 RCPT 阶段拒收该用户这一个收件人。
type MailUserRejectRule struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Note      string `json:"note"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// 用户邮件设置：与 users 一对一；库里没有行 = 各项取默认值（保留发件副本）。
type MailUserSettings struct {
	UserID       int64 `json:"-"`
	KeepSentCopy bool  `json:"keep_sent_copy"`
	UpdatedAt    int64 `json:"updated_at"`
}

// 用户操作审计事件，只追加不修改。
type OperationAudit struct {
	ID               int64  `json:"id"`
	ActorUsername    string `json:"actor_username"`
	ActorDisplayName string `json:"actor_display_name"`
	Method           string `json:"method"`
	Path             string `json:"path"`
	StatusCode       int    `json:"status_code"`
	ClientIP         string `json:"client_ip"`
	RequestID        string `json:"request_id"`
	CreatedAt        int64  `json:"created_at"`
	CreatedBy        *int64 `json:"created_by"`
}
