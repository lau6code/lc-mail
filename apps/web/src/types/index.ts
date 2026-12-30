/** 与后端 HTTP API 对应的类型；字段名逐字取自后端 JSON tag，后端改契约时前端跟着改。 */

export type Id = number | string

export interface ApiErrorBody {
  code: string
  message: string
  /** 附加诊断细节；字符串是原始诊断原文，对象/数组是结构化计数，两种都要保留。 */
  details?: unknown
}

/** 存储迁移失败的诊断计数（details 对象）。 */
export interface StorageMigrateFailureDetails {
  target_driver?: string
  migrated?: number
  failed?: number
  bytes?: number
  switched?: boolean
}

/** 目标库里一张表的行数（details 数组）。 */
export interface TargetTableCount {
  table: string
  rows: number
}

export interface ApiErrorResponse {
  error: ApiErrorBody
}

export type UserSource = 'local' | 'ldap'

export interface User {
  id: Id
  username: string
  display_name: string
  email: string
  source: UserSource
  /** 禁用后立刻踢下线，令牌全部失效。 */
  disabled: boolean
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
  roles: string[]
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
  /** 头像文件 id；null = 没有头像。取头像走内联 avatar 端点，不能用带 attachment 的下载端点。 */
  avatar_file_id: number | null
  /** 管理员指定的二次认证策略，优先于全局模式。 */
  twofa_policy: TwoFAPolicy
  /** 绑定认证器的时间（unix 秒）；null = 没绑过。 */
  mfa_bound_at?: number | null
  /** 登录锁定截止时间（unix 秒）；0 = 未锁定，仅列表响应携带。 */
  login_locked_until?: number
}

/** 二次认证策略：空串跟随全局，disabled 强制关闭。 */
export type TwoFAPolicy = '' | 'mfa' | 'email' | 'disabled'

export interface AuthUserResponse {
  /** 登录成功用户；二次认证未过时没有该字段。 */
  user?: User
  /** 二次认证状态：空 = 登录成功。 */
  status?: 'mfa_required' | 'mfa_setup_required'
  challenge_token?: string
  channel?: 'mfa' | 'email'
  setup_token?: string
}

export interface MfaSetupInfo {
  secret: string
  otpauth_uri: string
  token?: string
}

export interface TwoFactorImpact {
  users_without_email: number
}

export interface Role {
  id: Id
  key: string
  name: string
  description: string
  builtin: boolean
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
  user_count: number
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
}

/** 令牌权限范围；建令牌时必填、无默认值，建完不能改。 */
export type TokenScope = 'readonly' | 'readwrite'

export interface UserToken {
  id: Id
  name: string
  token_prefix: string
  scope: TokenScope
  /** unix 秒 */
  created_at: number
  /** null = 永久有效。 */
  expires_at: number | null
  last_used_at: number | null
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
}

export interface CreateTokenResult {
  /** 原始令牌值，只此一次可见。 */
  token: string
  item: UserToken
}

export type SettingTier = 'T0' | 'T1'

export type SettingSource = 'env' | 'db' | 'yaml' | 'default'

export interface SettingView {
  key: string
  value: unknown
  default: unknown
  source: SettingSource
  tier: SettingTier
  /** false = 只读（如 database.driver）。 */
  editable: boolean
  /** 被 env 钉死时给出变量名。 */
  env_var?: string
  type?: string
  enum?: string[]
  constraints?: Record<string, unknown>
  description?: string
  /** 不可编辑的原因。 */
  hint?: string
  /** unix 秒 */
  updated_at?: number
  updated_by?: Id | null
  updated_by_name?: string
  /** 密文项：后端不给值（value 恒为空串），只给 configured。 */
  secret?: boolean
  /** 密文项当前有值；留空提交 = 不改。 */
  configured?: boolean
}

export interface SettingsView {
  settings: SettingView[]
}

export interface SiteIconStatus {
  custom: boolean
  content_type?: string
  size_bytes?: number
  checksum_sha256?: string
  /** unix 秒；无自定义图标时不出现。 */
  updated_at?: number
}

export interface FileItem {
  id: Id
  filename: string
  content_type: string
  size_bytes: number
  checksum_sha256: string
  backend: string
  /** null = 无操作者（向导建的首个管理员）。 */
  created_by: Id | null
  created_by_name: string
  /** null = 无操作者。 */
  updated_by: Id | null
  updated_by_name: string
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
}

/** 邮件方向：0 = 收信，1 = 发信。 */
export type MailDirection = 0 | 1

export interface MailAttachment {
  id: Id
  message_id: Id
  /** 文件存储服务里的文件 id。 */
  file_id: Id
  filename: string
  content_type: string
  size_bytes: number
  /** unix 秒 */
  created_at: number
}

/** 批量操作邮件的动作。 */
export type BatchMessageAction = 'read' | 'unread' | 'move' | 'delete'

/** 批量操作的结果：真正处理掉的邮件数。 */
export interface MailBatchResult {
  affected: number
}

/** 撤回结果里的一个收件人。 */
export interface MailRecallRecipient {
  address: string
  /** 这封信在对方那里是否已经撤掉。 */
  recalled: boolean
  /** 没撤回来的原因；撤回来了就是空串。 */
  reason?: string
}

/** 撤回的结果：逐个收件人说明撤没撤回来。 */
export interface MailRecallResult {
  /** 撤回时间（unix 秒）；一个站内收件人都没撤回来时为 0。 */
  recalled_at: number
  recipients: MailRecallRecipient[]
}

/** 写信页的预填内容：回复或转发带过来的收件人、主题与正文。 */
export interface MailDraft {
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  /** 正文的纯文本：写信表单按它做非空校验。 */
  body: string
  /** 正文的 HTML：富文本编辑器按它显示。 */
  htmlBody: string
}

export interface MailMessage {
  id: Id
  direction: MailDirection
  subject: string
  from_name: string
  from_address: string
  reply_to: string
  to_address: string[]
  cc_address: string[]
  bcc_address: string[]
  /** 列表响应不带正文，详情响应带。 */
  text_body?: string
  html_body?: string
  size_bytes: number
  /** RFC 5322 Message-ID。 */
  message_id: string
  spf_pass: boolean
  dkim_pass: boolean
  /** 外发失败原因；空串 = 没有失败。 */
  delivery_error: string
  /** 收信时间（unix 秒）；发信邮件为 0。 */
  received_at: number
  /** 发送时间（unix 秒）；收信邮件为 0。 */
  sent_at: number
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
  /** 当前用户是否已读；列表与详情都带，缺字段按响应损坏处理。 */
  is_read: boolean
  /** 撤回时间（unix 秒）；0 = 未撤回。只有发出去的信会有这个值。 */
  recalled_at: number
  /** 附件清单；只有详情响应带。 */
  attachments?: MailAttachment[]
}

/** 附件上传响应（POST /mail/attachments）。 */
export interface MailAttachmentUpload {
  /** 文件存储服务里的文件 id；发信时作为 attachment_file_ids 提交。 */
  file_id: Id
  filename: string
  content_type: string
  size_bytes: number
}

/**
 * 发信投递结果：sent = 全部收件人投递成功；partial = 本地已收到、外部投递失败。
 * 全部外部收件人且投递失败时后端回 502，不走这个 201 响应。
 */
export type MailDelivery = 'sent'

/** 发信响应（POST /mail/messages）。 */
export interface MailSendResult {
  /** null = 发件人设置了不保留发件副本，「已发送」里没有这条记录。 */
  id: Id | null
  /** unix 秒 */
  sent_at: number
  delivery: MailDelivery
}

/** 本人发信设置，与后端 MailSettingsResult 逐字一致。 */
export interface MailSettings {
  keep_sent_copy: boolean
}

/** 发信请求体。 */
export interface MailSendRequest {
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  text_body: string
  html_body: string
  reply_to: string
  attachment_file_ids: Id[]
}

/** 文件夹列表项（GET /mail/folders）：系统文件夹 id 是固定名字，自定义文件夹是十进制 id 字符串。 */
export interface MailFolder {
  id: Id
  name: string
  system: boolean
  /** 自定义文件夹的父文件夹 ID；0 = 顶层。系统文件夹没有这个字段。 */
  parent_id?: Id
}

/** 新建 / 重命名返回的完整文件夹对象。 */
export interface MailFolderRecord {
  id: Id
  user_id: Id
  name: string
  /** 0 = 顶层。 */
  parent_id: Id
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
}

/** 各文件夹的占用统计（GET /mail/folders/stats）。 */
export interface MailFolderStat {
  /** 文件夹键：系统文件夹用名字，自定义文件夹用十进制 id 字符串。 */
  folder: string
  /** 文件夹自己的名字；系统文件夹是英文名，自定义文件夹是用户起的名字。 */
  name: string
  /** 自顶层的显示路径，如 test/test1；系统文件夹就是自己的名字。 */
  path: string
  system: boolean
  /** 层级深度：顶层为 0。 */
  depth: number
  /** 该文件夹及其所有子文件夹的邮件数量。 */
  count: number
  /** 该文件夹及其所有子文件夹里的未读邮件数。 */
  unread_count: number
  /** 该文件夹及其所有子文件夹占用的字节数。 */
  size_bytes: number
}

/** 文件夹统计的完整结果。 */
export interface MailFolderStats {
  folders: MailFolderStat[]
  /** 顶层文件夹合计（子文件夹的量已含在父文件夹里，不重复计）。 */
  total_count: number
  total_size_bytes: number
}

export type MailRuleField = 'from' | 'to' | 'subject' | 'text' | 'content'

export type MailRuleOp = 'contains' | 'equals' | 'regex'

export interface MailRuleCondition {
  field: MailRuleField
  op: MailRuleOp
  value: string
}

export type MailRuleActionType = 'mark_read' | 'delete' | 'move' | 'forward'

export interface MailRuleAction {
  type: MailRuleActionType
  /** type=move 时的目标文件夹键。 */
  folder?: string
  /** type=forward 时的目标地址列表，逐个地址独立投递。 */
  addresses?: string[]
  /** type=forward 时为 true 表示全部投递成功后删掉原件；缺省为 false 表示保留原件。 */
  remove_original?: boolean
}

export interface MailRule {
  id: Id
  user_id: Id
  name: string
  /** 数值大者先执行。 */
  priority: number
  enabled: boolean
  conditions: MailRuleCondition[]
  actions: MailRuleAction[]
  /** 转发失败次数，成功转发一次即清零。 */
  forward_fail_count: number
  /** 最近一次转发失败原因；没有失败时为空串。 */
  forward_last_error: string
  /** 最近一次转发失败时间（unix 秒）；没有失败时为 0。 */
  forward_last_error_at: number
  /** unix 秒 */
  created_at: number
  /** unix 秒 */
  updated_at: number
}

/** POST /rules 与 PUT /rules/{id} 的请求体。 */
export interface MailRuleInput {
  name: string
  priority: number
  enabled: boolean
  conditions: MailRuleCondition[]
  actions: MailRuleAction[]
}

export interface SetupEnvPinned {
  key: string
  env_var: string
  /** 当前生效值；密文项不给（公开端点）。 */
  value?: unknown
}

export interface IgnoredEnvPinned {
  key: string
  env_var: string
}

export interface SetupStatus {
  initialized: boolean
  /** setup 端点当前是否可用（= 未初始化）。 */
  setup_available: boolean
  require_bootstrap_token: boolean
  database_driver: string
  /** 已满足的步骤：database / cache / storage / ldap / mail / admin。 */
  steps_completed: string[]
  env_pinned: SetupEnvPinned[]
  public_url: string
  storage_driver: string
  cache_driver: string
  /** Redis 编号；非 redis 后端时为 null。 */
  cache_redis_db: number | null
}

export interface SetupResult {
  initialized: boolean
  admin_username: string
  admin_user_id: Id
  ignored_env_pinned: IgnoredEnvPinned[]
  yaml_path: string
  database_driver: string
  cache_driver: string
  storage_driver: string
  ldap_enabled: boolean
  /** 实例会重启（换库、加载新配置、启动邮件服务端口都要重启才生效）。 */
  restarting?: boolean
}

export interface StorageTestResult {
  ok: boolean
  detail: string
  latency_ms: number
  /** 非空 = 能连上但有风险，不阻断向导。 */
  warnings: string[]
}

export interface SetupDatabase {
  /** sqlite | mysql | postgres */
  driver: string
  sqlite_path: string
  host: string
  port: string
  username: string
  /** 口令：表单是明文；发请求时换成信封或明文。 */
  password?: string
  name: string
  /** 仅 postgres：search_path；mysql 里库名即 schema。 */
  schema: string
  ssl_mode: string
  /** 表名前缀原样拼接（不自动补 _），空串 = 无前缀。 */
  table_prefix: string
}

export interface SetupCache {
  /** local | redis */
  driver: string
  /** local 条目上限；可空，区分没填与 0。 */
  local: { max_entries: number | null }
  redis: {
    /** Redis 主机与端口分开收，地址由后端拼。 */
    host: string
    /** Redis 端口（1..65535 整数）。 */
    port: string
    /** 口令：表单是明文；发请求时换成信封或明文。 */
    password?: string
    prefix: string
    /** null = 没填；选 redis 时必填，0 是合法编号。 */
    db: number | null
  }
}

export interface SetupStorage {
  /** local | db | s3 */
  driver: string
  local: { root: string }
  s3: {
    endpoint: string
    region: string
    bucket: string
    path_style: boolean
    /** 留空表示走环境变量。 */
    access_key?: string
    secret_key?: string
  }
}

export interface SetupLdap {
  enabled: boolean
  url: string
  dc: string
  user_segment: string
  start_tls: boolean
  allow_create: boolean
  timeout_sec: number
}

export interface SetupMail {
  smtp_host: string
  smtp_port: string
  smtp_username: string
  /** 口令：表单是明文；发请求时换成信封或明文。 */
  smtp_password?: string
  smtp_security: string
  from_address: string
}

/** 生效的邮件配置（GET /setup/mail）；不含口令。 */
export interface SetupMailInfo {
  smtp_host?: string
  smtp_port: number
  smtp_username?: string
  smtp_security?: string
  from_address?: string
}

/** 邮件服务域的向导表单：收信域名、外发方式、DKIM 与证书。 */
export interface SetupMailServer {
  domains: string[]
  smtp_port: number
  max_message_bytes: number
  max_recipients: number
  spam_filter_level: number
  submission_port: number
  smtps_port: number
  imap_port: number
  pop3_port: number
  pop3s_port: number
  /** direct = 直投；relay = 交给中继。 */
  outbound_mode: string
  relay_host: string
  relay_port: number
  relay_username: string
  /** 中继口令：表单是明文；发请求时换成信封或明文。 */
  relay_password?: string
  relay_security: string
  plaintext_fallback: boolean
  dkim_selector: string
  /** DKIM 私钥：表单是明文；发请求时换成信封或明文。 */
  dkim_private_key?: string
  /** 空串 = 自己提供证书；http = 让后端自动签发（HTTP-01 挑战）。 */
  certificate_mode: string
  tls_cert: string
  tls_key: string
}

/** 生效的邮件服务配置（GET /setup/mail-server）；两个密文项只回有没有值。 */
export interface SetupMailServerInfo {
  domains: string[]
  smtp_port: number
  max_message_bytes: number
  max_recipients: number
  spam_filter_level: number
  submission_port: number
  smtps_port: number
  imap_port: number
  pop3_port: number
  pop3s_port: number
  outbound_mode: string
  relay_host: string
  relay_port: number
  relay_username: string
  relay_security: string
  plaintext_fallback: boolean
  dkim_selector: string
  tls_cert: string
  tls_key: string
  relay_password_set: boolean
  dkim_private_key_set: boolean
  certificate: MailServerCertificateInfo | null
}

/** 已落盘证书的信息。 */
export interface MailServerCertificateInfo {
  domains: string[]
  not_before: string
  not_after: string
  /** 剩余天数；负数表示已过期。 */
  days_left: number
  issuer: string
}

/** 要发布到 DNS 的一条记录。 */
export interface MailServerDNSRecord {
  type: string
  host: string
  value: string
  ttl: number
  /** 记录的用途标识（a_root / mx / spf / dkim …），界面按它显示说明。 */
  role: string
}

/** 某个域名下要发布的 DNS 记录清单。 */
export interface MailServerDNSGroup {
  domain: string
  /** 主机列相对的 DNS 区域；域名是另一个收信域名的子域时是那个父域，主机列已补上子域前缀。 */
  zone: string
  records: MailServerDNSRecord[]
}

/** 证书签发任务的进度快照。 */
export interface MailServerCertificateJob {
  id: string
  domains: string[]
  /** running / succeeded / failed。 */
  state: string
  message: string
  info: MailServerCertificateInfo | null
}

/** 生效的数据库连接信息（GET /setup/database）；不含口令。 */
export interface SetupDatabaseInfo {
  driver: string
  /** 以下字段可能整个不存在（后端 omitempty），可选属性避免显示 undefined。 */
  sqlite_path?: string
  host?: string
  port?: string
  username?: string
  name?: string
  schema?: string
  ssl_mode?: string
  table_prefix?: string
}

/** 生效的存储配置（GET /setup/storage）；不含凭据。 */
export interface SetupStorageInfo {
  driver: string
  /** local 根目录；可能不存在（后端 omitempty）。 */
  local?: { root?: string }
  /** s3 参数；access_key / secret_key 不回显。 */
  s3?: {
    endpoint?: string
    region?: string
    bucket?: string
    path_style: boolean
  }
}

export interface OperationAudit {
  id: Id
  /** 事件发生时的用户名快照；登录失败为尝试登录的用户名。 */
  actor_username: string
  /** 事件发生时的显示名快照；无身份时为空串。 */
  actor_display_name: string
  method: string
  path: string
  status_code: number
  client_ip: string
  request_id: string
  /** unix 秒 */
  created_at: number
  created_by: Id | null
}

export interface MetricSample {
  /** 进程 CPU 百分比（单核 100）；首次采样为 null 而非 0。 */
  cpu_percent: number | null
  /** 进程申请的内存总量（字节）。 */
  mem_bytes: number
  /** 采样时刻（unix 秒）。 */
  sampled_at: number
}

export interface MetricPoint {
  /** 桶起始时刻（unix 秒）。 */
  sampled_at: number
  cpu_percent: number
  mem_bytes: number
}

export interface OpsMetrics {
  /** 最近一次采样；尚未采到第一帧时为 null。 */
  current: MetricSample | null
  uptime_seconds: number
  interval_seconds: number
  retention_days: number
  series: {
    range: string
    points: MetricPoint[]
  }
}

export interface LogFile {
  name: string
  size_bytes: number
  /** 修改时间（unix 秒）。 */
  modified_at: number
}

export interface OpsLogFiles {
  files: LogFile[]
  /** 文件日志有没有开：关掉时 files 为空是正常的。 */
  enabled: boolean
}

export interface LogLine {
  seq: number
  text: string
}

/** 拒收规则；kind 取 domain / email / ip。 */
export interface MailRejectRule {
  id: number
  kind: 'domain' | 'email' | 'ip'
  value: string
  note: string
  enabled: boolean
  created_by: number
  /** 创建时间（unix 秒）。 */
  created_at: number
  /** 更新时间（unix 秒）。 */
  updated_at: number
}

/** 用户自己的拒收规则：命中只在 RCPT 阶段拒收该用户这一个收件人。 */
export interface MailUserRejectRule {
  id: number
  user_id: number
  kind: MailRejectRule['kind']
  value: string
  note: string
  enabled: boolean
  /** 创建时间（unix 秒）。 */
  created_at: number
  /** 更新时间（unix 秒）。 */
  updated_at: number
}

/** 拒收规则页的并集视图：全局只读，个人归本人。 */
export interface MailRejectRulesUnion {
  global: MailRejectRule[]
  personal: MailUserRejectRule[]
}
