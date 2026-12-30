-- lc-mail 初始表结构（PostgreSQL 方言）
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔用原生 BOOLEAN。
-- 表与字段的中文说明用 COMMENT ON 写进库，psql 的 \d+ 能直接看到。

-- 账户：登录名、口令散列、头像与二次认证信息。
CREATE TABLE IF NOT EXISTS users (
  id            BIGSERIAL PRIMARY KEY,
  username      TEXT      NOT NULL UNIQUE,
  password_hash TEXT      NOT NULL,
  source        TEXT      NOT NULL DEFAULT 'local' CHECK(source IN ('local','ldap')),
  display_name  TEXT      NOT NULL DEFAULT '',
  email         TEXT,
  disabled      BOOLEAN   NOT NULL DEFAULT false,
  -- 头像文件引用：外键在 files 建表之后补充，避免前向引用建表失败。
  avatar_file_id BIGINT,
  -- TOTP 密钥的密文（enc:v1:）；NULL = 没绑过认证器。
  mfa_secret    TEXT,
  mfa_bound_at  BIGINT,
  -- 管理员指定的二次认证策略：'' = 未指定，mfa / email = 强制通道，disabled = 强制关闭。
  twofa_policy  TEXT      NOT NULL DEFAULT '',
  created_at    BIGINT    NOT NULL,
  updated_at    BIGINT    NOT NULL,
  created_by    BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by    BIGINT REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_users_disabled ON users(disabled);

-- 角色：权限的载体。系统只写入 admin 与 user 两个内置角色。
CREATE TABLE IF NOT EXISTS roles (
  id          BIGSERIAL PRIMARY KEY,
  key         TEXT    NOT NULL UNIQUE,
  name        TEXT    NOT NULL,
  description TEXT    NOT NULL DEFAULT '',
  builtin     BOOLEAN NOT NULL DEFAULT false,
  created_at  BIGINT  NOT NULL,
  updated_at  BIGINT  NOT NULL,
  created_by  BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by  BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- 用户与角色的关联：一个用户可以有多个角色。
CREATE TABLE IF NOT EXISTS user_roles (
  user_id    BIGINT   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role_id    BIGINT   NOT NULL REFERENCES roles(id)  ON DELETE CASCADE,
  created_at BIGINT   NOT NULL,
  updated_at BIGINT   NOT NULL,
  created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  PRIMARY KEY (user_id, role_id)
);
CREATE INDEX IF NOT EXISTS idx_user_roles_role ON user_roles(role_id);

-- 用户访问令牌：原始令牌只在创建时返回一次，库里只存散列。
CREATE TABLE IF NOT EXISTS user_tokens (
  id           BIGSERIAL PRIMARY KEY,
  user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT   NOT NULL,
  token_hash   TEXT   NOT NULL UNIQUE,
  token_prefix TEXT   NOT NULL,
  scope        TEXT   NOT NULL DEFAULT 'readwrite',
  created_at   BIGINT NOT NULL,
  expires_at   BIGINT,
  last_used_at BIGINT,
  updated_at   BIGINT NOT NULL,
  created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by   BIGINT REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_user_tokens_user ON user_tokens(user_id);

-- 设置项：键值对存储，值是 JSON 编码的字符串。
CREATE TABLE IF NOT EXISTS system_settings (
  key        TEXT   PRIMARY KEY,
  value      TEXT   NOT NULL,
  created_at BIGINT NOT NULL,
  created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_at BIGINT NOT NULL,
  updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- 文件元数据：只存元数据，字节由 backend 指向的后端持有。
CREATE TABLE IF NOT EXISTS files (
  id              BIGSERIAL PRIMARY KEY,
  storage_key     TEXT   NOT NULL,
  backend         TEXT   NOT NULL CHECK(backend IN ('local','db','s3')),
  filename        TEXT   NOT NULL,
  content_type    TEXT   NOT NULL DEFAULT 'application/octet-stream',
  size_bytes      BIGINT NOT NULL,
  checksum_sha256 TEXT   NOT NULL,
  created_by      BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by      BIGINT REFERENCES users(id) ON DELETE SET NULL,
  created_at      BIGINT NOT NULL,
  updated_at      BIGINT NOT NULL,
  CONSTRAINT uk_files_storage_key UNIQUE (storage_key)
);
CREATE INDEX IF NOT EXISTS idx_files_created_by ON files(created_by);

-- users 与 files 互相引用，头像外键必须等 files 建好后再补；先删后加保证重跑幂等。
ALTER TABLE users DROP CONSTRAINT IF EXISTS fk_users_avatar_file_id;
ALTER TABLE users ADD CONSTRAINT fk_users_avatar_file_id
  FOREIGN KEY (avatar_file_id) REFERENCES files(id) ON DELETE SET NULL;

-- 文件字节：只有 backend = 'db' 的文件才有这一行。
CREATE TABLE IF NOT EXISTS file_contents (
  file_id         BIGINT PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
  data            BYTEA  NOT NULL,
  checksum_sha256 TEXT   NOT NULL,
  created_at      BIGINT NOT NULL,
  updated_at      BIGINT NOT NULL,
  created_by      BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by      BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- 存储迁移运行记录：一次「把文件搬到另一个后端」的进度。
CREATE TABLE IF NOT EXISTS storage_migration_runs (
  id             BIGSERIAL PRIMARY KEY,
  from_driver    TEXT   NOT NULL,
  to_driver      TEXT   NOT NULL,
  status         TEXT   NOT NULL CHECK(status IN ('running','done','failed')),
  total_files    BIGINT NOT NULL DEFAULT 0,
  migrated_files BIGINT NOT NULL DEFAULT 0,
  failed_files   BIGINT NOT NULL DEFAULT 0,
  error          TEXT   NOT NULL DEFAULT '',
  created_at     BIGINT NOT NULL,
  updated_at     BIGINT NOT NULL,
  finished_at    BIGINT,
  created_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by     BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- 迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑。
CREATE TABLE IF NOT EXISTS file_migration_staging (
  file_id         BIGINT PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
  run_id          BIGINT NOT NULL REFERENCES storage_migration_runs(id) ON DELETE CASCADE,
  new_storage_key TEXT   NOT NULL,
  checksum_sha256 TEXT   NOT NULL,
  migrated_at     BIGINT NOT NULL,
  created_at      BIGINT NOT NULL,
  updated_at      BIGINT NOT NULL,
  created_by      BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by      BIGINT REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_file_migration_staging_run ON file_migration_staging(run_id);

-- 站点图标（浏览器标签页 / 书签的图标）：至多一行（id = 1）。
-- 只存文件引用，字节走当前存储后端；图标文件被删时引用断开，退回内置默认图标。
CREATE TABLE IF NOT EXISTS site_icon (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  file_id    BIGINT  NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  created_at BIGINT  NOT NULL,
  created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_at BIGINT  NOT NULL,
  updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

-- 操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理。
-- 用户名与显示名是事件发生时的快照：用户被删后 created_by 置 NULL，但历史仍能看出是谁做的。
CREATE TABLE IF NOT EXISTS operation_audits (
  id             BIGSERIAL PRIMARY KEY,
  actor_username TEXT   NOT NULL DEFAULT '',
  actor_display_name TEXT NOT NULL DEFAULT '',
  method         TEXT   NOT NULL,
  path           TEXT   NOT NULL,
  status_code    INTEGER NOT NULL,
  client_ip      TEXT   NOT NULL DEFAULT '',
  request_id     TEXT   NOT NULL DEFAULT '',
  created_at     BIGINT NOT NULL,
  updated_at     BIGINT NOT NULL,
  created_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,
  updated_by     BIGINT REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_operation_audits_created_at ON operation_audits(created_at);
CREATE INDEX IF NOT EXISTS idx_operation_audits_username ON operation_audits(actor_username);

-- 运行指标采样：系统运维页的 CPU / 内存曲线。
-- 只记录本进程自身的资源占用，不涉及宿主机。
-- 这张表由采集协程写入，没有操作者，因此没有 created_by / updated_by。

CREATE TABLE IF NOT EXISTS ops_metric_samples (
  id          BIGSERIAL PRIMARY KEY,
  sampled_at  BIGINT NOT NULL,
  cpu_percent DOUBLE PRECISION NOT NULL,
  mem_bytes   BIGINT NOT NULL,
  created_at  BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ops_metric_samples_sampled_at ON ops_metric_samples(sampled_at);

-- 内置角色
INSERT INTO roles (key, name, description, builtin, created_at, updated_at)
VALUES ('admin', '系统管理员', '可管理用户、角色与系统设置', true,
        EXTRACT(EPOCH FROM now())::BIGINT, EXTRACT(EPOCH FROM now())::BIGINT)
ON CONFLICT (key) DO NOTHING;
INSERT INTO roles (key, name, description, builtin, created_at, updated_at)
VALUES ('user',  '普通用户',   '可使用自己的令牌与文件', true,
        EXTRACT(EPOCH FROM now())::BIGINT, EXTRACT(EPOCH FROM now())::BIGINT)
ON CONFLICT (key) DO NOTHING;

-- 表与字段的中文说明。
COMMENT ON TABLE users IS '账户：登录名、口令散列、头像与二次认证信息';
COMMENT ON COLUMN users.id IS '用户 ID';
COMMENT ON COLUMN users.username IS '登录名，全局唯一';
COMMENT ON COLUMN users.password_hash IS 'bcrypt 散列；LDAP 账号存哨兵串 !no-local-password!';
COMMENT ON COLUMN users.source IS '账号来源：local | ldap';
COMMENT ON COLUMN users.display_name IS '显示名';
COMMENT ON COLUMN users.email IS '邮箱，可空（不做邮件验证）';
COMMENT ON COLUMN users.disabled IS '是否禁用账号';
COMMENT ON COLUMN users.avatar_file_id IS '头像文件 ID；NULL = 没有头像';
COMMENT ON COLUMN users.mfa_secret IS 'TOTP 密钥密文；不出现在任何 API 响应里';
COMMENT ON COLUMN users.mfa_bound_at IS '绑定认证器的时间（unix 秒）；NULL = 没绑过';
COMMENT ON COLUMN users.twofa_policy IS '二次认证策略：空 = 未指定，mfa / email = 强制通道，disabled = 强制关闭';
COMMENT ON COLUMN users.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN users.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN users.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN users.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE roles IS '角色：权限的载体。系统只写入 admin 与 user 两个内置角色';
COMMENT ON COLUMN roles.id IS '角色 ID';
COMMENT ON COLUMN roles.key IS '角色标识：admin | user';
COMMENT ON COLUMN roles.name IS '显示名';
COMMENT ON COLUMN roles.description IS '说明';
COMMENT ON COLUMN roles.builtin IS '是否内置角色（内置角色不可删除）';
COMMENT ON COLUMN roles.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN roles.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN roles.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN roles.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE user_roles IS '用户与角色的关联：一个用户可以有多个角色';
COMMENT ON COLUMN user_roles.user_id IS '用户 ID';
COMMENT ON COLUMN user_roles.role_id IS '角色 ID';
COMMENT ON COLUMN user_roles.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN user_roles.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN user_roles.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN user_roles.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE user_tokens IS '用户访问令牌：原始令牌只在创建时返回一次，库里只存散列';
COMMENT ON COLUMN user_tokens.id IS '令牌 ID';
COMMENT ON COLUMN user_tokens.user_id IS '所属用户 ID';
COMMENT ON COLUMN user_tokens.name IS '令牌名称（用户自取）';
COMMENT ON COLUMN user_tokens.token_hash IS 'sha256(原始令牌) 的 hex；永不出 API';
COMMENT ON COLUMN user_tokens.token_prefix IS '展示用前缀，如 lc_a1b2c3';
COMMENT ON COLUMN user_tokens.scope IS '权限范围：readonly | readwrite，建完不能改';
COMMENT ON COLUMN user_tokens.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN user_tokens.expires_at IS '过期时间（unix 秒）；NULL = 永久有效';
COMMENT ON COLUMN user_tokens.last_used_at IS '最近一次使用时间（unix 秒）；NULL = 没用过';
COMMENT ON COLUMN user_tokens.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN user_tokens.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN user_tokens.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE system_settings IS '设置项：键值对存储，值是 JSON 编码的字符串';
COMMENT ON COLUMN system_settings.key IS '设置项键，如 logging.level';
COMMENT ON COLUMN system_settings.value IS 'JSON 编码的值';
COMMENT ON COLUMN system_settings.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN system_settings.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN system_settings.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN system_settings.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE files IS '文件元数据：只存元数据，字节由 backend 指向的后端持有';
COMMENT ON COLUMN files.id IS '文件 ID';
COMMENT ON COLUMN files.storage_key IS '对象在后端里的键（路径 / object key），唯一';
COMMENT ON COLUMN files.backend IS '实际持有字节的后端：local | db | s3';
COMMENT ON COLUMN files.filename IS '原始文件名';
COMMENT ON COLUMN files.content_type IS 'MIME 类型';
COMMENT ON COLUMN files.size_bytes IS '字节数';
COMMENT ON COLUMN files.checksum_sha256 IS '内容摘要，迁移后逐字节校验用';
COMMENT ON COLUMN files.created_by IS '上传者用户 ID；用户被删后置 NULL，文件保留';
COMMENT ON COLUMN files.updated_by IS '最后修改者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN files.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN files.updated_at IS '更新时间（unix 秒）';

COMMENT ON TABLE file_contents IS '文件字节：只有 backend = db 的文件才有这一行';
COMMENT ON COLUMN file_contents.file_id IS '文件 ID';
COMMENT ON COLUMN file_contents.data IS '文件内容';
COMMENT ON COLUMN file_contents.checksum_sha256 IS '内容摘要，冗余存一份便于校验';
COMMENT ON COLUMN file_contents.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN file_contents.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN file_contents.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN file_contents.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE storage_migration_runs IS '存储迁移运行记录：一次「把文件搬到另一个后端」的进度';
COMMENT ON COLUMN storage_migration_runs.id IS '运行 ID';
COMMENT ON COLUMN storage_migration_runs.from_driver IS '源后端';
COMMENT ON COLUMN storage_migration_runs.to_driver IS '目标后端';
COMMENT ON COLUMN storage_migration_runs.status IS '状态：running | done | failed';
COMMENT ON COLUMN storage_migration_runs.total_files IS '本次要迁的文件总数';
COMMENT ON COLUMN storage_migration_runs.migrated_files IS '已复制成功数';
COMMENT ON COLUMN storage_migration_runs.failed_files IS '失败数';
COMMENT ON COLUMN storage_migration_runs.error IS '第一个失败的原因';
COMMENT ON COLUMN storage_migration_runs.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN storage_migration_runs.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN storage_migration_runs.finished_at IS '结束时间（unix 秒）；NULL = 还在跑';
COMMENT ON COLUMN storage_migration_runs.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN storage_migration_runs.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE file_migration_staging IS '迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑';
COMMENT ON COLUMN file_migration_staging.file_id IS '文件 ID';
COMMENT ON COLUMN file_migration_staging.run_id IS '所属运行 ID';
COMMENT ON COLUMN file_migration_staging.new_storage_key IS '目标后端里的新键';
COMMENT ON COLUMN file_migration_staging.checksum_sha256 IS '复制时的内容摘要，供阶段 2 复核';
COMMENT ON COLUMN file_migration_staging.migrated_at IS '复制完成时间（unix 秒）';
COMMENT ON COLUMN file_migration_staging.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN file_migration_staging.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN file_migration_staging.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN file_migration_staging.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE site_icon IS '站点图标：至多一行，只存文件引用，字节走存储后端';
COMMENT ON COLUMN site_icon.id IS '固定为 1，至多一行';
COMMENT ON COLUMN site_icon.file_id IS '图标文件 ID，字节在存储后端里';
COMMENT ON COLUMN site_icon.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN site_icon.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN site_icon.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN site_icon.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE operation_audits IS '操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理';
COMMENT ON COLUMN operation_audits.id IS '事件 ID';
COMMENT ON COLUMN operation_audits.actor_username IS '事件发生时的用户名快照';
COMMENT ON COLUMN operation_audits.actor_display_name IS '事件发生时的显示名快照';
COMMENT ON COLUMN operation_audits.method IS 'HTTP 方法：POST / PUT / PATCH / DELETE';
COMMENT ON COLUMN operation_audits.path IS '请求路径（不含查询串）';
COMMENT ON COLUMN operation_audits.status_code IS '响应状态码';
COMMENT ON COLUMN operation_audits.client_ip IS '来源 IP';
COMMENT ON COLUMN operation_audits.request_id IS '请求 ID，可与后端日志对照';
COMMENT ON COLUMN operation_audits.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN operation_audits.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN operation_audits.created_by IS '操作者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN operation_audits.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE ops_metric_samples IS '运行指标采样：系统运维页的 CPU / 内存曲线';
COMMENT ON COLUMN ops_metric_samples.id IS '采样 ID';
COMMENT ON COLUMN ops_metric_samples.sampled_at IS '采样时刻（unix 秒）';
COMMENT ON COLUMN ops_metric_samples.cpu_percent IS '进程占用的 CPU 百分比，单核为 100';
COMMENT ON COLUMN ops_metric_samples.mem_bytes IS '进程向操作系统申请的内存总量（字节）';
COMMENT ON COLUMN ops_metric_samples.created_at IS '落库时间（unix 秒）';

-- 邮件服务表结构（PostgreSQL 方言）：邮件本体、收件关联、附件与自定义文件夹。
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔用原生 BOOLEAN。
-- 收件人地址列存 JSON 数组字符串（TEXT），读出时反序列化。

-- 邮件本体：正文留表里，附件走文件存储服务（mail_attachments 只存文件引用）。
CREATE TABLE IF NOT EXISTS mail_messages (
  id             BIGSERIAL PRIMARY KEY,
  direction      INTEGER    NOT NULL CHECK(direction IN (0,1)),    -- 0 = 收信，1 = 发信
  subject        TEXT       NOT NULL DEFAULT '',                    -- 主题（已消毒）
  from_name      TEXT       NOT NULL DEFAULT '',                    -- 发件人显示名
  from_address   TEXT       NOT NULL DEFAULT '',                    -- 发件人地址
  reply_to       TEXT       NOT NULL DEFAULT '',                    -- 回复地址
  to_address     TEXT       NOT NULL DEFAULT '[]',                  -- 收件人（JSON 数组）
  cc_address     TEXT       NOT NULL DEFAULT '[]',                  -- 抄送（JSON 数组）
  bcc_address    TEXT       NOT NULL DEFAULT '[]',                  -- 密送（JSON 数组）
  text_body      TEXT       NOT NULL DEFAULT '',                    -- 纯文本正文
  html_body      TEXT       NOT NULL DEFAULT '',                    -- HTML 正文（已消毒）
  size_bytes     BIGINT     NOT NULL DEFAULT 0,                     -- 原始报文大小（字节）
  message_id     TEXT       NOT NULL DEFAULT '',                    -- RFC 5322 Message-ID
  spf_pass       BOOLEAN    NOT NULL DEFAULT false,                 -- SPF 校验结果
  dkim_pass      BOOLEAN    NOT NULL DEFAULT false,                 -- DKIM 校验结果
  delivery_error TEXT       NOT NULL DEFAULT '',                    -- 外发失败原因；空串 = 没有失败
  received_at    BIGINT     NOT NULL DEFAULT 0,                     -- 收信时间（unix 秒）
  sent_at        BIGINT     NOT NULL DEFAULT 0,                     -- 发信时间（unix 秒）
  recalled_at    BIGINT     NOT NULL DEFAULT 0,                     -- 撤回时间（unix 秒），0 = 未撤回
  created_at     BIGINT     NOT NULL,                               -- 建档时间（unix 秒）
  updated_at     BIGINT     NOT NULL,                               -- 更新时间（unix 秒）
  created_by     BIGINT REFERENCES users(id) ON DELETE SET NULL,    -- 创建者用户 ID；NULL = 无操作者
  updated_by     BIGINT REFERENCES users(id) ON DELETE SET NULL     -- 最后修改者用户 ID；NULL = 无操作者
);
CREATE INDEX IF NOT EXISTS idx_mail_messages_created_at ON mail_messages(created_at);

-- 收件关联：一封邮件对多个收件人各一行。
-- folder 是 inbox / sent / deleted / junk，或自定义文件夹 ID 的十进制字符串；
-- status 是 0 正常、1 已删除、2 垃圾。
CREATE TABLE IF NOT EXISTS mail_message_recipients (
  id         BIGSERIAL PRIMARY KEY,
  message_id BIGINT  NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE, -- 邮件 ID
  user_id    BIGINT  NOT NULL REFERENCES users(id) ON DELETE CASCADE,        -- 收件人（平台用户 ID）
  folder     TEXT    NOT NULL DEFAULT 'inbox',                     -- 所在文件夹
  is_read    BOOLEAN NOT NULL DEFAULT false,                      -- 已读
  status     INTEGER NOT NULL DEFAULT 0 CHECK(status IN (0,1,2)), -- 状态：0 正常，1 已删除，2 垃圾
  created_at BIGINT  NOT NULL,                                    -- 关联创建时间（unix 秒）
  CONSTRAINT uk_mail_message_recipients UNIQUE (message_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_mail_message_recipients_user_folder ON mail_message_recipients(user_id, folder);

-- 附件：只存文件存储服务里的文件引用，字节不在邮件库里。
CREATE TABLE IF NOT EXISTS mail_attachments (
  id           BIGSERIAL PRIMARY KEY,
  message_id   BIGINT NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE, -- 所属邮件 ID
  file_id      BIGINT NOT NULL REFERENCES files(id) ON DELETE CASCADE,        -- 文件存储服务里的文件 ID
  filename     TEXT   NOT NULL DEFAULT '',                       -- 原始文件名
  content_type TEXT   NOT NULL DEFAULT '',                       -- MIME 类型
  size_bytes   BIGINT NOT NULL DEFAULT 0,                        -- 大小（字节）
  created_at   BIGINT NOT NULL                                   -- 创建时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_attachments_message ON mail_attachments(message_id);

-- 自定义文件夹：系统文件夹不用这张表，删掉文件夹不影响邮件本身。
CREATE TABLE IF NOT EXISTS mail_folders (
  id         BIGSERIAL PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID
  name       TEXT   NOT NULL,                                    -- 文件夹名
  parent_id  BIGINT NOT NULL DEFAULT 0,                          -- 父文件夹 ID；0 = 顶层
  created_at BIGINT NOT NULL,                                    -- 创建时间（unix 秒）
  updated_at BIGINT NOT NULL                                     -- 更新时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_folders_user ON mail_folders(user_id);

-- 收信规则表结构（PostgreSQL 方言）。
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔用原生 BOOLEAN。
-- conditions / actions 存 JSON 文本（形状见邮件服务规格 §6.5）。
-- 转发失败统计三列由转发动作在运行时写入，成功转发一次即清零。

CREATE TABLE IF NOT EXISTS mail_rules (
  id         BIGSERIAL PRIMARY KEY,
  user_id    BIGINT  NOT NULL REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID
  name       TEXT    NOT NULL,                                        -- 规则名
  priority   INTEGER NOT NULL DEFAULT 0,                              -- 数值大者先执行
  enabled    BOOLEAN NOT NULL DEFAULT true,                           -- 是否启用
  conditions TEXT    NOT NULL,                                        -- 条件 JSON 数组
  actions    TEXT    NOT NULL,                                        -- 动作 JSON 数组
  forward_fail_count    BIGINT NOT NULL DEFAULT 0,                    -- 转发失败次数，成功转发一次即清零
  forward_last_error    TEXT   NOT NULL DEFAULT '',                   -- 最近一次转发失败原因
  forward_last_error_at BIGINT NOT NULL DEFAULT 0,                    -- 最近一次转发失败时间（unix 秒）
  created_at BIGINT  NOT NULL,                                        -- 创建时间（unix 秒）
  updated_at BIGINT  NOT NULL                                         -- 更新时间（unix 秒）
);
CREATE INDEX IF NOT EXISTS idx_mail_rules_user ON mail_rules(user_id);

-- 拒收规则表结构（PostgreSQL 方言）：管理员维护的实例级全局规则。
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔用原生 BOOLEAN。

CREATE TABLE IF NOT EXISTS mail_reject_rules (
  id         BIGSERIAL PRIMARY KEY,
  kind       TEXT    NOT NULL CHECK(kind IN ('domain','email','ip')),
  value      TEXT    NOT NULL,
  note       TEXT    NOT NULL DEFAULT '',
  enabled    BOOLEAN NOT NULL DEFAULT true,
  created_by BIGINT  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at BIGINT  NOT NULL,
  updated_at BIGINT  NOT NULL,
  UNIQUE(kind, value)
);

-- 个人拒收规则表结构（PostgreSQL 方言）。
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔用原生 BOOLEAN。

CREATE TABLE IF NOT EXISTS mail_user_reject_rules (
  id         BIGSERIAL PRIMARY KEY,
  user_id    BIGINT  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind       TEXT    NOT NULL CHECK(kind IN ('domain','email','ip')),
  value      TEXT    NOT NULL,
  note       TEXT    NOT NULL DEFAULT '',
  enabled    BOOLEAN NOT NULL DEFAULT true,
  created_at BIGINT  NOT NULL,
  updated_at BIGINT  NOT NULL,
  UNIQUE(user_id, kind, value)
);

CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         BIGINT  NOT NULL PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  keep_sent_copy  BOOLEAN NOT NULL DEFAULT true,
  updated_at      BIGINT  NOT NULL
);

-- 表与字段的中文说明。
COMMENT ON TABLE mail_messages IS '邮件本体：正文留表里，附件走文件存储服务';
COMMENT ON COLUMN mail_messages.id IS '邮件 ID';
COMMENT ON COLUMN mail_messages.direction IS '0 = 收信，1 = 发信';
COMMENT ON COLUMN mail_messages.subject IS '主题（已消毒）';
COMMENT ON COLUMN mail_messages.from_name IS '发件人显示名';
COMMENT ON COLUMN mail_messages.from_address IS '发件人地址';
COMMENT ON COLUMN mail_messages.reply_to IS '回复地址';
COMMENT ON COLUMN mail_messages.to_address IS '收件人（JSON 数组）';
COMMENT ON COLUMN mail_messages.cc_address IS '抄送（JSON 数组）';
COMMENT ON COLUMN mail_messages.bcc_address IS '密送（JSON 数组）';
COMMENT ON COLUMN mail_messages.text_body IS '纯文本正文';
COMMENT ON COLUMN mail_messages.html_body IS 'HTML 正文（已消毒）';
COMMENT ON COLUMN mail_messages.size_bytes IS '原始报文大小（字节）';
COMMENT ON COLUMN mail_messages.message_id IS 'RFC 5322 Message-ID';
COMMENT ON COLUMN mail_messages.spf_pass IS 'SPF 校验结果';
COMMENT ON COLUMN mail_messages.dkim_pass IS 'DKIM 校验结果';
COMMENT ON COLUMN mail_messages.delivery_error IS '外发失败原因；空串 = 没有失败';
COMMENT ON COLUMN mail_messages.received_at IS '收信时间（unix 秒）';
COMMENT ON COLUMN mail_messages.sent_at IS '发信时间（unix 秒）';
COMMENT ON COLUMN mail_messages.recalled_at IS '撤回时间（unix 秒），0 = 未撤回';
COMMENT ON COLUMN mail_messages.created_at IS '建档时间（unix 秒）';
COMMENT ON COLUMN mail_messages.updated_at IS '更新时间（unix 秒）';
COMMENT ON COLUMN mail_messages.created_by IS '创建者用户 ID；NULL = 无操作者';
COMMENT ON COLUMN mail_messages.updated_by IS '最后修改者用户 ID；NULL = 无操作者';

COMMENT ON TABLE mail_message_recipients IS '收件关联：一封邮件对多个收件人各一行';
COMMENT ON COLUMN mail_message_recipients.id IS '关联 ID';
COMMENT ON COLUMN mail_message_recipients.message_id IS '邮件 ID';
COMMENT ON COLUMN mail_message_recipients.user_id IS '收件人（平台用户 ID）';
COMMENT ON COLUMN mail_message_recipients.folder IS '所在文件夹：inbox / sent / deleted / junk 或自定义文件夹 ID';
COMMENT ON COLUMN mail_message_recipients.is_read IS '已读';
COMMENT ON COLUMN mail_message_recipients.status IS '状态：0 正常，1 已删除，2 垃圾';
COMMENT ON COLUMN mail_message_recipients.created_at IS '关联创建时间（unix 秒）';

COMMENT ON TABLE mail_attachments IS '附件：只存文件存储服务里的文件引用';
COMMENT ON COLUMN mail_attachments.id IS '附件 ID';
COMMENT ON COLUMN mail_attachments.message_id IS '所属邮件 ID';
COMMENT ON COLUMN mail_attachments.file_id IS '文件存储服务里的文件 ID';
COMMENT ON COLUMN mail_attachments.filename IS '原始文件名';
COMMENT ON COLUMN mail_attachments.content_type IS 'MIME 类型';
COMMENT ON COLUMN mail_attachments.size_bytes IS '大小（字节）';
COMMENT ON COLUMN mail_attachments.created_at IS '创建时间（unix 秒）';

COMMENT ON TABLE mail_folders IS '用户的自定义邮件文件夹';
COMMENT ON COLUMN mail_folders.id IS '文件夹 ID';
COMMENT ON COLUMN mail_folders.user_id IS '归属用户 ID';
COMMENT ON COLUMN mail_folders.name IS '文件夹名';
COMMENT ON COLUMN mail_folders.parent_id IS '父文件夹 ID；0 = 顶层';
COMMENT ON COLUMN mail_folders.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN mail_folders.updated_at IS '更新时间（unix 秒）';

COMMENT ON TABLE mail_rules IS '收信规则：邮件落库时按 priority 降序、id 升序同步执行';
COMMENT ON COLUMN mail_rules.id IS '规则 ID';
COMMENT ON COLUMN mail_rules.user_id IS '归属用户 ID';
COMMENT ON COLUMN mail_rules.name IS '规则名';
COMMENT ON COLUMN mail_rules.priority IS '数值大者先执行';
COMMENT ON COLUMN mail_rules.enabled IS '是否启用';
COMMENT ON COLUMN mail_rules.conditions IS '条件 JSON 数组';
COMMENT ON COLUMN mail_rules.actions IS '动作 JSON 数组';
COMMENT ON COLUMN mail_rules.forward_fail_count IS '转发失败次数，成功转发一次即清零';
COMMENT ON COLUMN mail_rules.forward_last_error IS '最近一次转发失败原因';
COMMENT ON COLUMN mail_rules.forward_last_error_at IS '最近一次转发失败时间（unix 秒）';
COMMENT ON COLUMN mail_rules.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN mail_rules.updated_at IS '更新时间（unix 秒）';

COMMENT ON TABLE mail_reject_rules IS '拒收规则：命中即在 SMTP 收信阶段拒收该邮件';
COMMENT ON COLUMN mail_reject_rules.id IS '规则 ID';
COMMENT ON COLUMN mail_reject_rules.kind IS '规则类型：domain / email / ip';
COMMENT ON COLUMN mail_reject_rules.value IS '取值：域名 / 邮箱 / IP / CIDR';
COMMENT ON COLUMN mail_reject_rules.note IS '备注';
COMMENT ON COLUMN mail_reject_rules.enabled IS '是否启用';
COMMENT ON COLUMN mail_reject_rules.created_by IS '操作者用户 ID';
COMMENT ON COLUMN mail_reject_rules.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN mail_reject_rules.updated_at IS '更新时间（unix 秒）';

COMMENT ON TABLE mail_user_reject_rules IS '个人拒收规则：命中只在 RCPT 阶段拒收该用户这一个收件人';
COMMENT ON COLUMN mail_user_reject_rules.id IS '规则 ID';
COMMENT ON COLUMN mail_user_reject_rules.user_id IS '归属用户 ID';
COMMENT ON COLUMN mail_user_reject_rules.kind IS '规则类型：domain / email / ip';
COMMENT ON COLUMN mail_user_reject_rules.value IS '取值：域名 / 邮箱 / IP / CIDR';
COMMENT ON COLUMN mail_user_reject_rules.note IS '备注';
COMMENT ON COLUMN mail_user_reject_rules.enabled IS '是否启用';
COMMENT ON COLUMN mail_user_reject_rules.created_at IS '创建时间（unix 秒）';
COMMENT ON COLUMN mail_user_reject_rules.updated_at IS '更新时间（unix 秒）';

COMMENT ON TABLE mail_user_settings IS '用户邮件设置：与 users 一对一，无行 = 各项取默认值';
COMMENT ON COLUMN mail_user_settings.user_id IS '归属用户 ID（同时是主键）';
COMMENT ON COLUMN mail_user_settings.keep_sent_copy IS '是否保留发件副本';
COMMENT ON COLUMN mail_user_settings.updated_at IS '更新时间（unix 秒）';
