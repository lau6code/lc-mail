-- lc-mail 初始表结构（SQLite 方言）
-- 约定：时间戳统一存 unix 秒（INTEGER），布尔存 0/1 整数。
-- SQLite 不支持把注释存进库：列的含义以本文件的行尾注释为准。

-- 账户：登录名、口令散列、头像与二次认证信息。
CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,               -- 用户 ID
  username      TEXT    NOT NULL UNIQUE,                         -- 登录名，全局唯一
  password_hash TEXT    NOT NULL,                                -- bcrypt 散列；LDAP 账号存哨兵串 !no-local-password!
  source        TEXT    NOT NULL DEFAULT 'local' CHECK(source IN ('local','ldap')), -- 账号来源：local | ldap
  display_name  TEXT    NOT NULL DEFAULT '',                     -- 显示名
  email         TEXT,                                            -- 邮箱，可空（不做邮件验证）
  disabled      INTEGER NOT NULL DEFAULT 0 CHECK(disabled IN (0,1)), -- 1 = 账号已禁用
  -- 头像文件引用：文件被删时断开，用户退回「没有头像」。
  avatar_file_id INTEGER REFERENCES files(id) ON DELETE SET NULL, -- 头像文件 ID；NULL = 没有头像
  -- TOTP 密钥的密文（enc:v1:）；NULL = 没绑过认证器。
  mfa_secret    TEXT,                                            -- TOTP 密钥密文；不出现在任何 API 响应里
  mfa_bound_at  INTEGER,                                         -- 绑定认证器的时间（unix 秒）；NULL = 没绑过
  -- 管理员指定的二次认证策略：'' = 未指定，mfa / email = 强制通道，disabled = 强制关闭。
  twofa_policy  TEXT    NOT NULL DEFAULT '',                     -- 二次认证策略
  created_at    INTEGER NOT NULL,                                -- 创建时间（unix 秒）
  updated_at    INTEGER NOT NULL,                                -- 更新时间（unix 秒）
  created_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,  -- 创建者用户 ID；NULL = 无操作者
  updated_by    INTEGER REFERENCES users(id) ON DELETE SET NULL   -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_users_disabled ON users(disabled);

-- 角色：权限的载体。系统只写入 admin 与 user 两个内置角色。
CREATE TABLE IF NOT EXISTS roles (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,                -- 角色 ID
  key         TEXT    NOT NULL UNIQUE,                         -- 角色标识：admin | user
  name        TEXT    NOT NULL,                                 -- 显示名
  description TEXT    NOT NULL DEFAULT '',                      -- 说明
  builtin     INTEGER NOT NULL DEFAULT 0 CHECK(builtin IN (0,1)), -- 1 = 内置角色，不可删除
  created_at  INTEGER NOT NULL,                                 -- 创建时间（unix 秒）
  updated_at  INTEGER NOT NULL,                                 -- 更新时间（unix 秒）
  created_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,   -- 创建者用户 ID；NULL = 无操作者
  updated_by  INTEGER REFERENCES users(id) ON DELETE SET NULL    -- 最后修改者用户 ID；NULL = 无操作者
);

-- 用户与角色的关联：一个用户可以有多个角色。
CREATE TABLE IF NOT EXISTS user_roles (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 用户 ID
  role_id    INTEGER NOT NULL REFERENCES roles(id)  ON DELETE CASCADE, -- 角色 ID
  created_at INTEGER NOT NULL,                                -- 创建时间（unix 秒）
  updated_at INTEGER NOT NULL,                                -- 更新时间（unix 秒）
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,  -- 创建者用户 ID；NULL = 无操作者
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,  -- 最后修改者用户 ID；NULL = 无操作者
  PRIMARY KEY (user_id, role_id)
);
CREATE INDEX IF NOT EXISTS idx_user_roles_role ON user_roles(role_id);

-- 用户访问令牌：原始令牌只在创建时返回一次，库里只存散列。
CREATE TABLE IF NOT EXISTS user_tokens (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,            -- 令牌 ID
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 所属用户 ID
  name           TEXT    NOT NULL,                              -- 令牌名称（用户自取）
  token_hash     TEXT    NOT NULL UNIQUE,                       -- sha256(原始令牌) 的 hex；永不出 API
  token_prefix   TEXT    NOT NULL,                              -- 展示用前缀，如 lc_a1b2c3
  scope          TEXT    NOT NULL DEFAULT 'readwrite',           -- 权限范围：readonly | readwrite，建完不能改
  created_at     INTEGER NOT NULL,                              -- 创建时间（unix 秒）
  expires_at     INTEGER,                                       -- 过期时间（unix 秒）；NULL = 永久有效
  last_used_at   INTEGER,                                       -- 最近一次使用时间（unix 秒）；NULL = 没用过
  updated_at     INTEGER NOT NULL,                              -- 更新时间（unix 秒）
  created_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,-- 创建者用户 ID；NULL = 无操作者
  updated_by     INTEGER REFERENCES users(id) ON DELETE SET NULL -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_user_tokens_user ON user_tokens(user_id);

-- 设置项：键值对存储，值是 JSON 编码的字符串。
CREATE TABLE IF NOT EXISTS system_settings (
  key        TEXT PRIMARY KEY,                                 -- 设置项键，如 logging.level
  value      TEXT NOT NULL,                                    -- JSON 编码的值
  created_at INTEGER NOT NULL,                                 -- 创建时间（unix 秒）
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,   -- 创建者用户 ID；NULL = 无操作者
  updated_at INTEGER NOT NULL,                                 -- 更新时间（unix 秒）
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL    -- 最后修改者用户 ID；NULL = 无操作者
);

-- 文件元数据：只存元数据，字节由 backend 指向的后端持有。
CREATE TABLE IF NOT EXISTS files (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,           -- 文件 ID
  storage_key     TEXT    NOT NULL,                             -- 对象在后端里的键（路径 / object key），唯一
  backend         TEXT    NOT NULL CHECK(backend IN ('local','db','s3')), -- 实际持有字节的后端：local | db | s3
  filename        TEXT    NOT NULL,                             -- 原始文件名
  content_type    TEXT    NOT NULL DEFAULT 'application/octet-stream', -- MIME 类型
  size_bytes      INTEGER NOT NULL,                            -- 字节数
  checksum_sha256 TEXT    NOT NULL,                             -- 内容摘要，迁移后逐字节校验用
  created_by      INTEGER REFERENCES users(id) ON DELETE SET NULL, -- 上传者用户 ID；用户被删后置 NULL，文件保留
  updated_by      INTEGER REFERENCES users(id) ON DELETE SET NULL, -- 最后修改者用户 ID；NULL = 无操作者
  created_at      INTEGER NOT NULL,                            -- 创建时间（unix 秒）
  updated_at      INTEGER NOT NULL,                            -- 更新时间（unix 秒）
  CONSTRAINT uk_files_storage_key UNIQUE (storage_key)
);
CREATE INDEX IF NOT EXISTS idx_files_created_by ON files(created_by);

-- 文件字节：只有 backend = 'db' 的文件才有这一行。
CREATE TABLE IF NOT EXISTS file_contents (
  file_id         INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE, -- 文件 ID
  data            BLOB    NOT NULL,                            -- 文件内容
  checksum_sha256 TEXT    NOT NULL,                             -- 内容摘要，冗余存一份便于校验
  created_at      INTEGER NOT NULL,                            -- 创建时间（unix 秒）
  updated_at      INTEGER NOT NULL,                            -- 更新时间（unix 秒）
  created_by      INTEGER REFERENCES users(id) ON DELETE SET NULL, -- 创建者用户 ID；NULL = 无操作者
  updated_by      INTEGER REFERENCES users(id) ON DELETE SET NULL  -- 最后修改者用户 ID；NULL = 无操作者
);

-- 存储迁移运行记录：一次「把文件搬到另一个后端」的进度。
CREATE TABLE IF NOT EXISTS storage_migration_runs (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,            -- 运行 ID
  from_driver    TEXT    NOT NULL,                              -- 源后端
  to_driver      TEXT    NOT NULL,                              -- 目标后端
  status         TEXT    NOT NULL CHECK(status IN ('running','done','failed')), -- 状态：running | done | failed
  total_files    INTEGER NOT NULL DEFAULT 0,                    -- 本次要迁的文件总数
  migrated_files INTEGER NOT NULL DEFAULT 0,                    -- 已复制成功数
  failed_files   INTEGER NOT NULL DEFAULT 0,                    -- 失败数
  error          TEXT    NOT NULL DEFAULT '',                   -- 第一个失败的原因
  created_at     INTEGER NOT NULL,                              -- 创建时间（unix 秒）
  updated_at     INTEGER NOT NULL,                              -- 更新时间（unix 秒）
  finished_at    INTEGER,                                       -- 结束时间（unix 秒）；NULL = 还在跑
  created_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,-- 创建者用户 ID；NULL = 无操作者
  updated_by     INTEGER REFERENCES users(id) ON DELETE SET NULL -- 最后修改者用户 ID；NULL = 无操作者
);

-- 迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑。
CREATE TABLE IF NOT EXISTS file_migration_staging (
  file_id         INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE, -- 文件 ID
  run_id          INTEGER NOT NULL REFERENCES storage_migration_runs(id) ON DELETE CASCADE, -- 所属运行 ID
  new_storage_key TEXT    NOT NULL,                             -- 目标后端里的新键
  checksum_sha256 TEXT    NOT NULL,                             -- 复制时的内容摘要，供阶段 2 复核
  migrated_at     INTEGER NOT NULL,                             -- 复制完成时间（unix 秒）
  created_at      INTEGER NOT NULL,                             -- 创建时间（unix 秒）
  updated_at      INTEGER NOT NULL,                             -- 更新时间（unix 秒）
  created_by      INTEGER REFERENCES users(id) ON DELETE SET NULL, -- 创建者用户 ID；NULL = 无操作者
  updated_by      INTEGER REFERENCES users(id) ON DELETE SET NULL  -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_file_migration_staging_run ON file_migration_staging(run_id);

-- 站点图标（浏览器标签页 / 书签的图标）：至多一行（id = 1）。
-- 只存文件引用，字节走当前存储后端；图标文件被删时引用断开，退回内置默认图标。
CREATE TABLE IF NOT EXISTS site_icon (
  id         INTEGER PRIMARY KEY CHECK (id = 1),                -- 固定为 1，至多一行
  file_id    INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE, -- 图标文件 ID，字节在存储后端里
  created_at INTEGER NOT NULL,                                 -- 创建时间（unix 秒）
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,   -- 创建者用户 ID；NULL = 无操作者
  updated_at INTEGER NOT NULL,                                 -- 更新时间（unix 秒）
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL    -- 最后修改者用户 ID；NULL = 无操作者
);

-- 操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理。
-- 用户名与显示名是事件发生时的快照：用户被删后 created_by 置 NULL，但历史仍能看出是谁做的。
CREATE TABLE IF NOT EXISTS operation_audits (
  id                  INTEGER PRIMARY KEY AUTOINCREMENT,        -- 事件 ID
  actor_username      TEXT    NOT NULL DEFAULT '',              -- 事件发生时的用户名快照
  actor_display_name  TEXT    NOT NULL DEFAULT '',              -- 事件发生时的显示名快照
  method              TEXT    NOT NULL,                         -- HTTP 方法：POST / PUT / PATCH / DELETE
  path                TEXT    NOT NULL,                         -- 请求路径（不含查询串）
  status_code         INTEGER NOT NULL,                         -- 响应状态码
  client_ip           TEXT    NOT NULL DEFAULT '',              -- 来源 IP
  request_id          TEXT    NOT NULL DEFAULT '',              -- 请求 ID，可与后端日志对照
  created_at          INTEGER NOT NULL,                         -- 创建时间（unix 秒）
  updated_at          INTEGER NOT NULL,                         -- 更新时间（unix 秒）
  created_by          INTEGER REFERENCES users(id) ON DELETE SET NULL, -- 操作者用户 ID；NULL = 无操作者
  updated_by          INTEGER REFERENCES users(id) ON DELETE SET NULL  -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_operation_audits_created_at ON operation_audits(created_at);
CREATE INDEX IF NOT EXISTS idx_operation_audits_username ON operation_audits(actor_username);

-- 运行指标采样：系统运维页的 CPU / 内存曲线。
-- 只记录本进程自身的资源占用，不涉及宿主机。
-- 这张表由采集协程写入，没有操作者，因此没有 created_by / updated_by。

CREATE TABLE IF NOT EXISTS ops_metric_samples (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,                 -- 采样 ID
  sampled_at  INTEGER NOT NULL,                                 -- 采样时刻（unix 秒）
  cpu_percent REAL    NOT NULL,                                 -- 进程占用的 CPU 百分比，单核为 100
  mem_bytes   INTEGER NOT NULL,                                 -- 进程向操作系统申请的内存总量（字节）
  created_at  INTEGER NOT NULL                                  -- 落库时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_ops_metric_samples_sampled_at ON ops_metric_samples(sampled_at);

-- 内置角色
INSERT OR IGNORE INTO roles (key, name, description, builtin, created_at, updated_at)
VALUES ('admin', '系统管理员', '可管理用户、角色与系统设置', 1,
        CAST(strftime('%s','now') AS INTEGER), CAST(strftime('%s','now') AS INTEGER));
INSERT OR IGNORE INTO roles (key, name, description, builtin, created_at, updated_at)
VALUES ('user',  '普通用户',   '可使用自己的令牌与文件', 1,
        CAST(strftime('%s','now') AS INTEGER), CAST(strftime('%s','now') AS INTEGER));

-- 邮件服务表结构（SQLite 方言）：邮件本体、收件关联、附件与自定义文件夹。
-- 约定：时间戳统一存 unix 秒（INTEGER），布尔存 0/1 整数。
-- 收件人地址列存 JSON 数组字符串（文本），读出时反序列化。

-- 邮件本体：正文留表里，附件走文件存储服务（mail_attachments 只存文件引用）。
CREATE TABLE IF NOT EXISTS mail_messages (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,                  -- 邮件 ID
  direction      INTEGER NOT NULL CHECK(direction IN (0,1)),       -- 0 = 收信，1 = 发信
  subject        TEXT    NOT NULL DEFAULT '',                       -- 主题（已消毒）
  from_name      TEXT    NOT NULL DEFAULT '',                       -- 发件人显示名
  from_address   TEXT    NOT NULL DEFAULT '',                       -- 发件人地址
  reply_to       TEXT    NOT NULL DEFAULT '',                       -- 回复地址
  to_address     TEXT    NOT NULL DEFAULT '[]',                     -- 收件人（JSON 数组）
  cc_address     TEXT    NOT NULL DEFAULT '[]',                     -- 抄送（JSON 数组）
  bcc_address    TEXT    NOT NULL DEFAULT '[]',                     -- 密送（JSON 数组）
  text_body      TEXT    NOT NULL DEFAULT '',                       -- 纯文本正文
  html_body      TEXT    NOT NULL DEFAULT '',                       -- HTML 正文（已消毒）
  size_bytes     INTEGER NOT NULL DEFAULT 0,                        -- 原始报文大小（字节）
  message_id     TEXT    NOT NULL DEFAULT '',                       -- RFC 5322 Message-ID
  spf_pass       INTEGER NOT NULL DEFAULT 0 CHECK(spf_pass IN (0,1)), -- SPF 校验结果
  dkim_pass      INTEGER NOT NULL DEFAULT 0 CHECK(dkim_pass IN (0,1)), -- DKIM 校验结果
  delivery_error TEXT    NOT NULL DEFAULT '',                       -- 外发失败原因；空串 = 没有失败
  received_at    INTEGER NOT NULL DEFAULT 0,                        -- 收信时间（unix 秒）
  sent_at        INTEGER NOT NULL DEFAULT 0,                        -- 发信时间（unix 秒）
  recalled_at    INTEGER NOT NULL DEFAULT 0,                        -- 撤回时间（unix 秒），0 = 未撤回
  created_at     INTEGER NOT NULL,                                  -- 建档时间（unix 秒）
  updated_at     INTEGER NOT NULL,                                  -- 更新时间（unix 秒）
  created_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,   -- 创建者用户 ID；NULL = 无操作者
  updated_by     INTEGER REFERENCES users(id) ON DELETE SET NULL    -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_mail_messages_created_at ON mail_messages(created_at);

-- 收件关联：一封邮件对多个收件人各一行。
-- folder 是 inbox / sent / deleted / junk，或自定义文件夹 ID 的十进制字符串；
-- status 是 0 正常、1 已删除、2 垃圾。
CREATE TABLE IF NOT EXISTS mail_message_recipients (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                     -- 关联 ID
  message_id INTEGER NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE, -- 邮件 ID
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,        -- 收件人（平台用户 ID）
  folder     TEXT    NOT NULL DEFAULT 'inbox',                      -- 所在文件夹
  is_read    INTEGER NOT NULL DEFAULT 0 CHECK(is_read IN (0,1)),   -- 已读
  status     INTEGER NOT NULL DEFAULT 0 CHECK(status IN (0,1,2)), -- 状态：0 正常，1 已删除，2 垃圾
  created_at INTEGER NOT NULL,                                     -- 关联创建时间（unix 秒）
  CONSTRAINT uk_mail_message_recipients UNIQUE (message_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_mail_message_recipients_user_folder ON mail_message_recipients(user_id, folder);

-- 附件：只存文件存储服务里的文件引用，字节不在邮件库里。
CREATE TABLE IF NOT EXISTS mail_attachments (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,                   -- 附件 ID
  message_id   INTEGER NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE, -- 所属邮件 ID
  file_id      INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,        -- 文件存储服务里的文件 ID
  filename     TEXT    NOT NULL DEFAULT '',                        -- 原始文件名
  content_type TEXT    NOT NULL DEFAULT '',                        -- MIME 类型
  size_bytes   INTEGER NOT NULL DEFAULT 0,                         -- 大小（字节）
  created_at   INTEGER NOT NULL                                   -- 创建时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_attachments_message ON mail_attachments(message_id);

-- 自定义文件夹：系统文件夹不用这张表，删掉文件夹不影响邮件本身。
CREATE TABLE IF NOT EXISTS mail_folders (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                     -- 文件夹 ID
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID
  name       TEXT    NOT NULL,                                     -- 文件夹名
  parent_id  INTEGER NOT NULL DEFAULT 0,                           -- 父文件夹 ID；0 = 顶层
  created_at INTEGER NOT NULL,                                     -- 创建时间（unix 秒）
  updated_at INTEGER NOT NULL                                      -- 更新时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_folders_user ON mail_folders(user_id);

-- 收信规则表结构（SQLite 方言）。
-- 约定：时间戳统一存 unix 秒（INTEGER），布尔存 0/1 整数。
-- conditions / actions 存 JSON 文本（形状见邮件服务规格 §6.5）。
-- 转发失败统计三列由转发动作在运行时写入，成功转发一次即清零。

CREATE TABLE IF NOT EXISTS mail_rules (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                     -- 规则 ID
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID
  name       TEXT    NOT NULL,                                     -- 规则名
  priority   INTEGER NOT NULL DEFAULT 0,                           -- 数值大者先执行
  enabled    INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),  -- 是否启用
  conditions TEXT    NOT NULL,                                     -- 条件 JSON 数组
  actions    TEXT    NOT NULL,                                     -- 动作 JSON 数组
  forward_fail_count    INTEGER NOT NULL DEFAULT 0,                -- 转发失败次数，成功转发一次即清零
  forward_last_error    TEXT    NOT NULL DEFAULT '',               -- 最近一次转发失败原因
  forward_last_error_at INTEGER NOT NULL DEFAULT 0,                -- 最近一次转发失败时间（unix 秒）
  created_at INTEGER NOT NULL,                                     -- 创建时间（unix 秒）
  updated_at INTEGER NOT NULL                                      -- 更新时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_rules_user ON mail_rules(user_id);

-- 拒收规则表结构（SQLite 方言）：管理员维护的实例级全局规则。
-- 约定：时间戳统一存 unix 秒（INTEGER），布尔存 0/1 整数。
-- (kind, value) 唯一：同类型同取值不重复建。

CREATE TABLE IF NOT EXISTS mail_reject_rules (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                     -- 规则 ID
  kind       TEXT    NOT NULL CHECK(kind IN ('domain','email','ip')), -- 规则类型：domain / email / ip
  value      TEXT    NOT NULL,                                     -- 取值：域名 / 邮箱 / IP / CIDR
  note       TEXT    NOT NULL DEFAULT '',                          -- 备注
  enabled    INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),   -- 是否启用
  created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 操作者用户 ID
  created_at INTEGER NOT NULL,                                     -- 创建时间（unix 秒）
  updated_at INTEGER NOT NULL,                                     -- 更新时间（unix 秒）
  CONSTRAINT uk_mail_reject_rules_kind_value UNIQUE (kind, value)
);

-- 个人拒收规则表结构（SQLite 方言）。
-- 约定：时间戳统一存 unix 秒（INTEGER），布尔存 0/1 整数。
-- (user_id, kind, value) 唯一：同一用户的同类型同取值不重复建；不同用户可各自建相同取值。

CREATE TABLE IF NOT EXISTS mail_user_reject_rules (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                     -- 规则 ID
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID
  kind       TEXT    NOT NULL CHECK(kind IN ('domain','email','ip')), -- 规则类型：domain / email / ip
  value      TEXT    NOT NULL,                                     -- 取值：域名 / 邮箱 / IP / CIDR
  note       TEXT    NOT NULL DEFAULT '',                          -- 备注
  enabled    INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),   -- 是否启用
  created_at INTEGER NOT NULL,                                     -- 创建时间（unix 秒）
  updated_at INTEGER NOT NULL,                                     -- 更新时间（unix 秒）
  CONSTRAINT uk_mail_user_reject_rules_user_kind_value UNIQUE (user_id, kind, value)
);

-- 用户邮件设置：与 users 一对一。约定同全库：布尔存 0/1，时间戳存 unix 秒（INTEGER）。
-- 没有行 = 用户从未配置，各项取默认值（保留发件副本）。

CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID（同时是主键）
  keep_sent_copy  INTEGER NOT NULL DEFAULT 1 CHECK(keep_sent_copy IN (0,1)),  -- 是否保留发件副本
  updated_at      INTEGER NOT NULL                                            -- 更新时间（unix 秒）
);
