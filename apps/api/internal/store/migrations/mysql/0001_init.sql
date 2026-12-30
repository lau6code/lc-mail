-- lc-mail 初始表结构（MySQL 方言）
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔存 0/1（TINYINT）。
--
-- 注意：TEXT 列的两条硬约束（MySQL 5.7 实测）：
--   1. TEXT 列不能出现在 UNIQUE / PRIMARY KEY 里（Error 1170）；
--   2. TEXT 列不能带 DEFAULT：
--      - 任何**非空**字面量默认值（DEFAULT 'local'）一律 Error 1101，
--        与 sql_mode 无关——非严格模式同样直接报错；
--      - 只有**空串**默认值（DEFAULT ''）在非严格模式下建表成功，
--        但 DEFAULT 会被**静默丢弃**（SHOW CREATE TABLE 里看不到它）；
--        严格模式（STRICT_TRANS_TABLES）下空串默认值同样 Error 1101。
--      分界是「空串 vs 非空字面量」，不是「严格 vs 非严格」。
--   所以凡是被唯一键 / 主键约束、或带 DEFAULT 的列一律用 VARCHAR(191)
--   （utf8mb4 下 191 字符 = 764 字节，在 InnoDB 索引前缀上限里装得下）。
--
-- 注意：MySQL 5.7 只解析 CHECK 约束、**不执行**：
--   users.source 与 storage_migration_runs.status 的取值范围在 MySQL 上
--   没有数据库层保证，写这两列的代码路径要自己校验。
--
-- 注意：MySQL 不支持 CREATE INDEX IF NOT EXISTS，索引一律写在建表语句里
--   （CREATE TABLE IF NOT EXISTS 保证了整体幂等）。
--
-- 表与字段的中文说明用 COMMENT 写进库，SHOW CREATE TABLE 能直接看到。

-- 账户：登录名、口令散列、头像与二次认证信息。
CREATE TABLE IF NOT EXISTS users (
  id            BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '用户 ID',
  username      VARCHAR(191) NOT NULL UNIQUE COMMENT '登录名，全局唯一',
  password_hash TEXT         NOT NULL COMMENT 'bcrypt 散列；LDAP 账号存哨兵串 !no-local-password!',
  source        VARCHAR(191) NOT NULL DEFAULT 'local' COMMENT '账号来源：local | ldap' CHECK(source IN ('local','ldap')),
  display_name  VARCHAR(191) NOT NULL DEFAULT '' COMMENT '显示名',
  email         TEXT         COMMENT '邮箱，可空（不做邮件验证）',
  disabled      TINYINT      NOT NULL DEFAULT 0 COMMENT '是否禁用账号' CHECK(disabled IN (0,1)),
  -- 头像文件引用；MySQL 上不建外键，文件被删时由 store.DeleteFile 显式置 NULL。
  avatar_file_id BIGINT      NULL COMMENT '头像文件 ID；NULL = 没有头像',
  -- TOTP 密钥的密文（enc:v1:）；NULL = 没绑过认证器。
  mfa_secret    TEXT         COMMENT 'TOTP 密钥密文；不出现在任何 API 响应里',
  mfa_bound_at  BIGINT       NULL COMMENT '绑定认证器的时间（unix 秒）；NULL = 没绑过',
  -- 管理员指定的二次认证策略：'' = 未指定，mfa / email = 强制通道，disabled = 强制关闭。
  twofa_policy  VARCHAR(16)  NOT NULL DEFAULT '' COMMENT '二次认证策略：空 = 未指定，mfa / email = 强制通道，disabled = 强制关闭',
  created_at    BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at    BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by    BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by    BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_users_disabled (disabled),
  CONSTRAINT fk_users_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_users_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='账户：登录名、口令散列、头像与二次认证信息';

-- 角色：权限的载体。系统只写入 admin 与 user 两个内置角色。
CREATE TABLE IF NOT EXISTS roles (
  id          BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '角色 ID',
  `key`       VARCHAR(191) NOT NULL UNIQUE COMMENT '角色标识：admin | user',
  name        TEXT         NOT NULL COMMENT '显示名',
  description VARCHAR(191) NOT NULL DEFAULT '' COMMENT '说明',
  builtin     TINYINT      NOT NULL DEFAULT 0 COMMENT '是否内置角色（内置角色不可删除）' CHECK(builtin IN (0,1)),
  created_at  BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at  BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by  BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by  BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_roles_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_roles_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='角色：权限的载体。系统只写入 admin 与 user 两个内置角色';

-- 用户与角色的关联：一个用户可以有多个角色。
CREATE TABLE IF NOT EXISTS user_roles (
  user_id    BIGINT NOT NULL COMMENT '用户 ID',
  role_id    BIGINT NOT NULL COMMENT '角色 ID',
  created_at BIGINT NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT NOT NULL COMMENT '更新时间（unix 秒）',
  created_by BIGINT NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by BIGINT NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  PRIMARY KEY (user_id, role_id),
  KEY idx_user_roles_role (role_id),
  CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_user_roles_role FOREIGN KEY (role_id) REFERENCES roles(id)  ON DELETE CASCADE,
  CONSTRAINT fk_user_roles_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_user_roles_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户与角色的关联：一个用户可以有多个角色';

-- 用户访问令牌：原始令牌只在创建时返回一次，库里只存散列。
CREATE TABLE IF NOT EXISTS user_tokens (
  id           BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '令牌 ID',
  user_id      BIGINT       NOT NULL COMMENT '所属用户 ID',
  name         TEXT         NOT NULL COMMENT '令牌名称（用户自取）',
  token_hash   VARCHAR(191) NOT NULL UNIQUE COMMENT 'sha256(原始令牌) 的 hex；永不出 API',
  token_prefix TEXT         NOT NULL COMMENT '展示用前缀，如 lc_a1b2c3',
  scope        VARCHAR(191) NOT NULL DEFAULT 'readwrite' COMMENT '权限范围：readonly | readwrite，建完不能改',
  created_at   BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  expires_at   BIGINT       COMMENT '过期时间（unix 秒）；NULL = 永久有效',
  last_used_at BIGINT       COMMENT '最近一次使用时间（unix 秒）；NULL = 没用过',
  updated_at   BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by   BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by   BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_user_tokens_user (user_id),
  CONSTRAINT fk_user_tokens_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_user_tokens_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_user_tokens_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户访问令牌：原始令牌只在创建时返回一次，库里只存散列';

-- 设置项：键值对存储，值是 JSON 编码的字符串。
CREATE TABLE IF NOT EXISTS system_settings (
  `key`      VARCHAR(191) NOT NULL PRIMARY KEY COMMENT '设置项键，如 logging.level',
  `value`    TEXT         NOT NULL COMMENT 'JSON 编码的值',
  created_at BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  created_by BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_at BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  updated_by BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_system_settings_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_system_settings_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='设置项：键值对存储，值是 JSON 编码的字符串';

-- 文件元数据：只存元数据，字节由 backend 指向的后端持有。
CREATE TABLE IF NOT EXISTS files (
  id              BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '文件 ID',
  storage_key     VARCHAR(191) NOT NULL COMMENT '对象在后端里的键（路径 / object key），唯一',
  backend         TEXT         NOT NULL COMMENT '实际持有字节的后端：local | db | s3' CHECK(backend IN ('local','db','s3')),
  filename        TEXT         NOT NULL COMMENT '原始文件名',
  content_type    VARCHAR(191) NOT NULL DEFAULT 'application/octet-stream' COMMENT 'MIME 类型',
  size_bytes      BIGINT       NOT NULL COMMENT '字节数',
  checksum_sha256 TEXT         NOT NULL COMMENT '内容摘要，迁移后逐字节校验用',
  created_by      BIGINT       NULL COMMENT '上传者用户 ID；用户被删后置 NULL，文件保留',
  updated_by      BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  created_at      BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  KEY idx_files_created_by (created_by),
  CONSTRAINT uk_files_storage_key UNIQUE (storage_key),
  CONSTRAINT fk_files_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_files_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件元数据：只存元数据，字节由 backend 指向的后端持有';

-- 文件字节：只有 backend = db 的文件才有这一行。
CREATE TABLE IF NOT EXISTS file_contents (
  file_id         BIGINT   NOT NULL PRIMARY KEY COMMENT '文件 ID',
  data            LONGBLOB NOT NULL COMMENT '文件内容',
  checksum_sha256 TEXT     NOT NULL COMMENT '内容摘要，冗余存一份便于校验',
  created_at      BIGINT   NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT   NOT NULL COMMENT '更新时间（unix 秒）',
  created_by      BIGINT   NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by      BIGINT   NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_file_contents_file FOREIGN KEY (file_id) REFERENCES files(id) ON DELETE CASCADE,
  CONSTRAINT fk_file_contents_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_file_contents_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文件字节：只有 backend = db 的文件才有这一行';

-- 存储迁移运行记录：一次「把文件搬到另一个后端」的进度。
CREATE TABLE IF NOT EXISTS storage_migration_runs (
  id             BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '运行 ID',
  from_driver    TEXT         NOT NULL COMMENT '源后端',
  to_driver      TEXT         NOT NULL COMMENT '目标后端',
  status         TEXT         NOT NULL COMMENT '状态：running | done | failed' CHECK(status IN ('running','done','failed')),
  total_files    BIGINT       NOT NULL DEFAULT 0 COMMENT '本次要迁的文件总数',
  migrated_files BIGINT       NOT NULL DEFAULT 0 COMMENT '已复制成功数',
  failed_files   BIGINT       NOT NULL DEFAULT 0 COMMENT '失败数',
  error          VARCHAR(191) NOT NULL DEFAULT '' COMMENT '第一个失败的原因',
  created_at     BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at     BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  finished_at    BIGINT       NULL COMMENT '结束时间（unix 秒）；NULL = 还在跑',
  created_by     BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by     BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  CONSTRAINT fk_storage_migration_runs_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_storage_migration_runs_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='存储迁移运行记录：一次「把文件搬到另一个后端」的进度';

-- 迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑。
CREATE TABLE IF NOT EXISTS file_migration_staging (
  file_id         BIGINT NOT NULL PRIMARY KEY COMMENT '文件 ID',
  run_id          BIGINT NOT NULL COMMENT '所属运行 ID',
  new_storage_key TEXT   NOT NULL COMMENT '目标后端里的新键',
  checksum_sha256 TEXT   NOT NULL COMMENT '复制时的内容摘要，供阶段 2 复核',
  migrated_at     BIGINT NOT NULL COMMENT '复制完成时间（unix 秒）',
  created_at      BIGINT NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at      BIGINT NOT NULL COMMENT '更新时间（unix 秒）',
  created_by      BIGINT NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by      BIGINT NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_file_migration_staging_run (run_id),
  CONSTRAINT fk_staging_file FOREIGN KEY (file_id) REFERENCES files(id) ON DELETE CASCADE,
  CONSTRAINT fk_staging_run  FOREIGN KEY (run_id)  REFERENCES storage_migration_runs(id) ON DELETE CASCADE,
  CONSTRAINT fk_file_migration_staging_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_file_migration_staging_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='迁移暂存：记录哪些文件已搬到新键，让迁移可断点续跑';

-- 站点图标（浏览器标签页 / 书签的图标）：至多一行（id = 1）。
-- 只存文件引用，字节走当前存储后端；MySQL 上不建外键，
-- 图标文件被删时由 store.DeleteFile 显式 DELETE FROM site_icon。
CREATE TABLE IF NOT EXISTS site_icon (
  id         TINYINT NOT NULL PRIMARY KEY COMMENT '固定为 1，至多一行',
  file_id    BIGINT  NOT NULL COMMENT '图标文件 ID，字节在存储后端里',
  created_at BIGINT  NOT NULL COMMENT '创建时间（unix 秒）',
  created_by BIGINT  NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_at BIGINT  NOT NULL COMMENT '更新时间（unix 秒）',
  updated_by BIGINT  NULL COMMENT '最后修改者用户 ID；NULL = 无操作者'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='站点图标：至多一行，只存文件引用，字节走存储后端';

-- 操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理。
-- 用户名与显示名是事件发生时的快照：用户被删后 created_by 置 NULL，但历史仍能看出是谁做的。
CREATE TABLE IF NOT EXISTS operation_audits (
  id             BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '事件 ID',
  actor_username VARCHAR(191) NOT NULL DEFAULT '' COMMENT '事件发生时的用户名快照',
  actor_display_name VARCHAR(191) NOT NULL DEFAULT '' COMMENT '事件发生时的显示名快照',
  method         VARCHAR(16)  NOT NULL COMMENT 'HTTP 方法：POST / PUT / PATCH / DELETE',
  path           TEXT         NOT NULL COMMENT '请求路径（不含查询串）',
  status_code    INT          NOT NULL COMMENT '响应状态码',
  client_ip      VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '来源 IP',
  request_id     VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '请求 ID，可与后端日志对照',
  created_at     BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at     BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by     BIGINT       NULL COMMENT '操作者用户 ID；NULL = 无操作者',
  updated_by     BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_operation_audits_created_at (created_at),
  KEY idx_operation_audits_username (actor_username),
  CONSTRAINT fk_operation_audits_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_operation_audits_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='操作审计事件：记录用户的操作行为，按 audit.retain_days 定期清理';

-- 运行指标采样：系统运维页的 CPU / 内存曲线。
-- 只记录本进程自身的资源占用，不涉及宿主机。
-- 这张表由采集协程写入，没有操作者，因此没有 created_by / updated_by。

CREATE TABLE IF NOT EXISTS ops_metric_samples (
  id          BIGINT      NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '采样 ID',
  sampled_at  BIGINT      NOT NULL COMMENT '采样时刻（unix 秒）',
  cpu_percent DOUBLE      NOT NULL COMMENT '进程占用的 CPU 百分比，单核为 100',
  mem_bytes   BIGINT      NOT NULL COMMENT '进程向操作系统申请的内存总量（字节）',
  created_at  BIGINT      NOT NULL COMMENT '落库时间（unix 秒）',
  KEY idx_ops_metric_samples_sampled_at (sampled_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='运行指标采样：系统运维页的 CPU / 内存曲线';

-- 内置角色
INSERT IGNORE INTO roles (`key`, name, description, builtin, created_at, updated_at)
VALUES ('admin', '系统管理员', '可管理用户、角色与系统设置', 1, UNIX_TIMESTAMP(), UNIX_TIMESTAMP());
INSERT IGNORE INTO roles (`key`, name, description, builtin, created_at, updated_at)
VALUES ('user',  '普通用户',   '可使用自己的令牌与文件', 1, UNIX_TIMESTAMP(), UNIX_TIMESTAMP());

-- 邮件服务表结构（MySQL 方言）：邮件本体、收件关联、附件与自定义文件夹。
-- 约定：时间戳统一存 unix 秒（BIGINT），布尔存 0/1（TINYINT）。
--
-- 注意：MySQL 5.7 只解析 CHECK 约束、**不执行**：
--   direction / status 的取值范围在 MySQL 上没有数据库层保证，
--   写这两列的代码路径要自己校验。
--
-- 注意：MySQL 不支持 CREATE INDEX IF NOT EXISTS，索引一律写在建表语句里
--   （CREATE TABLE IF NOT EXISTS 保证了整体幂等）。
--
-- 注意：TEXT 列不能带 DEFAULT（见 0001_init.sql 的说明），
--   因此正文、地址、主题、文件名等长文本列用 TEXT NOT NULL 且写入时总是显式给值；
--   只有确定短的列（folder、name、message_id、content_type）才用 VARCHAR(191)。

-- 邮件本体：正文留表里，附件走文件存储服务（mail_attachments 只存文件引用）。
CREATE TABLE IF NOT EXISTS mail_messages (
  id             BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '邮件 ID',
  direction      INT          NOT NULL COMMENT '0 = 收信，1 = 发信' CHECK(direction IN (0,1)),
  subject        TEXT         NOT NULL COMMENT '主题（已消毒）',
  from_name      TEXT         NOT NULL COMMENT '发件人显示名',
  from_address   TEXT         NOT NULL COMMENT '发件人地址',
  reply_to       TEXT         NOT NULL COMMENT '回复地址',
  to_address     TEXT         NOT NULL COMMENT '收件人（JSON 数组）',
  cc_address     TEXT         NOT NULL COMMENT '抄送（JSON 数组）',
  bcc_address    TEXT         NOT NULL COMMENT '密送（JSON 数组）',
  text_body      TEXT         NOT NULL COMMENT '纯文本正文',
  html_body      TEXT         NOT NULL COMMENT 'HTML 正文（已消毒）',
  size_bytes     BIGINT       NOT NULL DEFAULT 0 COMMENT '原始报文大小（字节）',
  message_id     VARCHAR(191) NOT NULL DEFAULT '' COMMENT 'RFC 5322 Message-ID',
  spf_pass       TINYINT      NOT NULL DEFAULT 0 COMMENT 'SPF 校验结果' CHECK(spf_pass IN (0,1)),
  dkim_pass      TINYINT      NOT NULL DEFAULT 0 COMMENT 'DKIM 校验结果' CHECK(dkim_pass IN (0,1)),
  delivery_error TEXT         NOT NULL COMMENT '外发失败原因；空串 = 没有失败',
  received_at    BIGINT       NOT NULL DEFAULT 0 COMMENT '收信时间（unix 秒）',
  sent_at        BIGINT       NOT NULL DEFAULT 0 COMMENT '发信时间（unix 秒）',
  recalled_at    BIGINT       NOT NULL DEFAULT 0 COMMENT '撤回时间（unix 秒），0 = 未撤回',
  created_at     BIGINT       NOT NULL COMMENT '建档时间（unix 秒）',
  updated_at     BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  created_by     BIGINT       NULL COMMENT '创建者用户 ID；NULL = 无操作者',
  updated_by     BIGINT       NULL COMMENT '最后修改者用户 ID；NULL = 无操作者',
  KEY idx_mail_messages_created_at (created_at),
  CONSTRAINT fk_mail_messages_created_by FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_mail_messages_updated_by FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='邮件本体：正文留表里，附件走文件存储服务';

-- 收件关联：一封邮件对多个收件人各一行。
-- folder 是 inbox / sent / deleted / junk，或自定义文件夹 ID 的十进制字符串；
-- status 是 0 正常、1 已删除、2 垃圾。
CREATE TABLE IF NOT EXISTS mail_message_recipients (
  id         BIGINT      NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '关联 ID',
  message_id BIGINT      NOT NULL COMMENT '邮件 ID',
  user_id    BIGINT      NOT NULL COMMENT '收件人（平台用户 ID）',
  folder     VARCHAR(191) NOT NULL DEFAULT 'inbox' COMMENT '所在文件夹：inbox / sent / deleted / junk 或自定义文件夹 ID',
  is_read    TINYINT     NOT NULL DEFAULT 0 COMMENT '已读' CHECK(is_read IN (0,1)),
  status     INT         NOT NULL DEFAULT 0 COMMENT '状态：0 正常，1 已删除，2 垃圾' CHECK(status IN (0,1,2)),
  created_at BIGINT      NOT NULL COMMENT '关联创建时间（unix 秒）',
  UNIQUE KEY uk_mail_message_recipients (message_id, user_id),
  KEY idx_mail_message_recipients_user_folder (user_id, folder),
  CONSTRAINT fk_mail_message_recipients_message FOREIGN KEY (message_id) REFERENCES mail_messages(id) ON DELETE CASCADE,
  CONSTRAINT fk_mail_message_recipients_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='收件关联：一封邮件对多个收件人各一行';

-- 附件：只存文件存储服务里的文件引用，字节不在邮件库里。
CREATE TABLE IF NOT EXISTS mail_attachments (
  id           BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '附件 ID',
  message_id   BIGINT       NOT NULL COMMENT '所属邮件 ID',
  file_id      BIGINT       NOT NULL COMMENT '文件存储服务里的文件 ID',
  filename     TEXT         NOT NULL COMMENT '原始文件名',
  content_type VARCHAR(191) NOT NULL DEFAULT '' COMMENT 'MIME 类型',
  size_bytes   BIGINT       NOT NULL DEFAULT 0 COMMENT '大小（字节）',
  created_at   BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  KEY idx_mail_attachments_message (message_id),
  CONSTRAINT fk_mail_attachments_message FOREIGN KEY (message_id) REFERENCES mail_messages(id) ON DELETE CASCADE,
  CONSTRAINT fk_mail_attachments_file FOREIGN KEY (file_id) REFERENCES files(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='附件：只存文件存储服务里的文件引用';

-- 自定义文件夹：系统文件夹不用这张表，删掉文件夹不影响邮件本身。
CREATE TABLE IF NOT EXISTS mail_folders (
  id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '文件夹 ID',
  user_id    BIGINT       NOT NULL COMMENT '归属用户 ID',
  name       TEXT         NOT NULL COMMENT '文件夹名',
  parent_id  BIGINT       NOT NULL DEFAULT 0 COMMENT '父文件夹 ID；0 = 顶层',
  created_at BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  KEY idx_mail_folders_user (user_id),
  CONSTRAINT fk_mail_folders_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户的自定义邮件文件夹';

-- 收信规则表结构（MySQL 方言）。
-- 条件 / 动作存 JSON 文本：TEXT 列不能带 DEFAULT，写入时总是显式给值。
-- 转发失败统计三列由转发动作在运行时写入，成功转发一次即清零。

CREATE TABLE IF NOT EXISTS mail_rules (
  id         BIGINT  NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '规则 ID',
  user_id    BIGINT  NOT NULL COMMENT '归属用户 ID',
  name       TEXT    NOT NULL COMMENT '规则名',
  priority   INT     NOT NULL DEFAULT 0 COMMENT '数值大者先执行',
  enabled    TINYINT NOT NULL DEFAULT 1 COMMENT '是否启用' CHECK(enabled IN (0,1)),
  conditions TEXT    NOT NULL COMMENT '条件 JSON 数组',
  actions    TEXT    NOT NULL COMMENT '动作 JSON 数组',
  forward_fail_count    BIGINT NOT NULL DEFAULT 0 COMMENT '转发失败次数，成功转发一次即清零',
  forward_last_error    TEXT   NOT NULL COMMENT '最近一次转发失败原因；写入时总是显式给值',
  forward_last_error_at BIGINT NOT NULL DEFAULT 0 COMMENT '最近一次转发失败时间（unix 秒）',
  created_at BIGINT  NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT  NOT NULL COMMENT '更新时间（unix 秒）',
  KEY idx_mail_rules_user (user_id),
  CONSTRAINT fk_mail_rules_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='收信规则：邮件落库时按 priority 降序、id 升序同步执行';

-- 拒收规则表结构（MySQL 方言）：管理员维护的实例级全局规则。
-- value 用 VARCHAR(255)：要进唯一索引，TEXT 列不能直接建索引。

CREATE TABLE IF NOT EXISTS mail_reject_rules (
  id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '规则 ID',
  kind       VARCHAR(16)  NOT NULL COMMENT '规则类型：domain / email / ip',
  value      VARCHAR(255) NOT NULL COMMENT '取值：域名 / 邮箱 / IP / CIDR',
  note       TEXT         NOT NULL COMMENT '备注',
  enabled    TINYINT      NOT NULL DEFAULT 1 COMMENT '是否启用' CHECK(enabled IN (0,1)),
  created_by BIGINT       NOT NULL COMMENT '操作者用户 ID',
  created_at BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  UNIQUE KEY uk_mail_reject_rules_kind_value (kind, value),
  CONSTRAINT fk_mail_reject_rules_user FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='拒收规则：命中即在 SMTP 收信阶段拒收该邮件';

-- 个人拒收规则表结构（MySQL 方言）。
-- value 用 VARCHAR(255)：要进唯一索引，TEXT 列不能直接建索引。

CREATE TABLE IF NOT EXISTS mail_user_reject_rules (
  id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '规则 ID',
  user_id    BIGINT       NOT NULL COMMENT '归属用户 ID',
  kind       VARCHAR(16)  NOT NULL COMMENT '规则类型：domain / email / ip',
  value      VARCHAR(255) NOT NULL COMMENT '取值：域名 / 邮箱 / IP / CIDR',
  note       TEXT         NOT NULL COMMENT '备注',
  enabled    TINYINT      NOT NULL DEFAULT 1 COMMENT '是否启用' CHECK(enabled IN (0,1)),
  created_at BIGINT       NOT NULL COMMENT '创建时间（unix 秒）',
  updated_at BIGINT       NOT NULL COMMENT '更新时间（unix 秒）',
  UNIQUE KEY uk_mail_user_reject_rules_user_kind_value (user_id, kind, value),
  CONSTRAINT fk_mail_user_reject_rules_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='个人拒收规则：命中只在 RCPT 阶段拒收该用户这一个收件人';

CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         BIGINT  NOT NULL PRIMARY KEY COMMENT '归属用户 ID（同时是主键）',
  keep_sent_copy  TINYINT NOT NULL DEFAULT 1 COMMENT '是否保留发件副本' CHECK(keep_sent_copy IN (0,1)),
  updated_at      BIGINT  NOT NULL COMMENT '更新时间（unix 秒）',
  CONSTRAINT fk_mail_user_settings_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户邮件设置：与 users 一对一，无行 = 各项取默认值';
