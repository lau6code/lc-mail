# 02 · 平台底座

## 1. 初始化向导

### 1.1 状态机

```
       ┌──────────────┐   POST /setup    ┌────────────────┐
       │  未初始化     │ ───────────────► │   已初始化      │
       │  /setup 可用  │                  │  /setup 返回 409│
       └──────────────┘                  └────────────────┘
```

判定依据是 `system_settings` 表里的**显式标记** `system.initialized`，不是「users 表为空」——
接了 LDAP 后，第一个目录用户登录就会让 users 表非空，用表空判断会导致实例永远卡在「无法初始化」。

**表不存在 = 一定没初始化过**，不是错误：目标库还没建表时，这个判断必须返回「未初始化」，
让向导继续走下去把表建出来。否则用户看到的是一句莫名其妙的
「连接失败：relation "system_settings" does not exist」——连接明明是通的，缺的是表。

**没有「退回未初始化」这一步**：向导一旦提交成功就固定在「已初始化」，
要重新初始化只能清空数据目录重来（见 §1.9）。

提交成功后的自动重启见 §1.7.4。

### 1.2 目标

新实例启动后，管理员打开浏览器走完七步，实例就绪：

1. **数据库** —— sqlite / mysql / postgres
2. **缓存** —— 进程内 / Redis
3. **文件存储** —— 本地文件 / 数据库 / 对象存储
4. **LDAP 认证** —— 可选
5. **发信通道** —— 可选；二次验证码与口令重置码走的外部 SMTP
6. **邮件服务** —— **必填**；本项目就是邮件服务：收信域名、监听端口、外发策略、DKIM、证书
7. **管理员账号** —— 用户名 / 显示名 / 邮箱 / 口令

### 1.3 端点

| 端点 | 鉴权 | 说明 |
|---|---|---|
| `GET /setup/status` | 公开 | 引导状态（是否已初始化、哪些项被 env 钉死、生效值） |
| `POST /setup` | 引导令牌 | 提交初始化 |
| `POST /setup/test/database` | 引导令牌 | 数据库连通性测试 |
| `POST /setup/test/cache` | 引导令牌 | 缓存连通性测试 |
| `POST /setup/test/storage` | 引导令牌 | 存储连通性测试 |
| `POST /setup/test/ldap` | 引导令牌 | LDAP 连通性测试 |
| `POST /setup/test/mail` | 引导令牌 | 邮件服务连通性测试（真实发一封测试邮件） |
| `GET /setup/database` | 引导令牌 | 数据库连接信息（预填用，**不含口令**） |
| `GET /setup/storage` | 引导令牌 | 存储配置（预填用，**不含凭据**） |
| `GET /setup/mail` | 引导令牌 | 发信通道配置（预填用，**不含口令**） |
| `GET /setup/mail-server` | 引导令牌 | 邮件服务配置（预填用，**不含密文**） |
| `GET /setup/mail-server/dns` | 引导令牌 | 收信域名要发布的 DNS 记录清单 |
| `POST /setup/mail-server/dkim` | 引导令牌 | 生成一对 DKIM 密钥 |
| `POST /setup/mail-server/certificate` | 引导令牌 | 起一个证书签发任务 |
| `GET /setup/mail-server/certificate/{id}` | 引导令牌 | 证书签发任务的进度 |

⚠️ 这些端点只在**未初始化**时可用（handler → service 双重校验）：
它们能连任意目标，留着就是长期可用的探测面。已初始化后一律返回 `409`。

### 1.4 引导令牌

初始化阶段还没有任何配置文件，服务端**没有可预发的令牌**。
所以令牌由**客户端**生成并随请求带来：

- 首次初始化：库里没有令牌摘要 → 校验**格式**后存下来
- 库里已有令牌摘要 → 必须**匹配**（换一把就是重初始化在运行中的实例）

```go
raw     = 客户端生成的 16..128 位随机串
库里的  = sha256(raw) 的 hex
```

**库里只存摘要，不存明文**——数据库被读走也不等于拿到可直接使用的凭证。

请求里没带令牌、或令牌不对 → `401`。

#### 1.4.1 令牌派生配置密钥

引导令牌同时是**配置凭据的密钥来源**（见 §4.3.3）：

```
key = HKDF-SHA256(ikm = 令牌明文, salt/info = 固定常量)[:32]
```

- 初始化提交时派生并写到 `<dataDir>/config/secrets.key`（0600）。
  派生是确定性的：同一个令牌重复初始化得到同一把密钥。
- 之后进程启动**只读这个文件**，不再需要令牌明文。
- 已存在的密钥文件与本次派生的密钥不一致 → **中止初始化**：
  覆盖它会让已写出的密文全部解不开，而后果要到下次启动才暴露。
- 密钥文件缺失、损坏，或凭据字段里是明文 → 启动失败（fail-closed，不兜底）。

### 1.5 七步的字段

#### 1.5.1 数据库

```jsonc
{
  "driver": "sqlite",        // sqlite | mysql | postgres
  "sqlite_path": "/data/db/lc-mail.db",
  "host": "", "port": "", "username": "", "password": "",
  "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "name": "",                // 库名
  "schema": "",              // 仅 postgres：search_path；mysql 里库名即 schema
  "ssl_mode": "",            // 仅 postgres
  "table_prefix": ""         // 表名前缀：原样拼在表名前，空串 = 无前缀
}
```

##### 1.5.1.1 口令的两种形态与绑定标识

⚠️ `password` 与 `password_envelope` **二选一**，放行哪一种由**口令传输模式闸门**
（`password_transport.mode`，见 [03-auth.md](./03-auth.md) §1.5.5）决定：

| mode | 收什么 | 收到另一种时 |
|---|---|---|
| `plaintext` | 只收 `password`（明文） | 400 `password_cipher_rejected` |
| `required` | 只收 `password_envelope`（信封） | 400 `password_plaintext_rejected` |

信封的**绑定标识**（信封明文里的 `username`，参与 HKDF 派生）：

| driver | 绑定标识 |
|---|---|
| `sqlite` | 常量 `setup:database`（sqlite 没有账号可绑） |
| `mysql` / `postgres` | trim 后的 `database.username`（为空 → 400 `invalid_request`） |

⚠️ 绑定标识算错的表现是**解不开**（`口令信封无效`），不是静默失败——
前后端必须算出同一个值。

**「没填」与「填了空」是两件事**：请求里**没有** `password` 字段（也没有信封）
= 没填 → 保留当前值 / 走环境变量；给了 `password: ""` = 显式给了一个空口令。

入参是**结构化**的，不接受整条连接串——两套拼法写在前端就是两处坑。
建连的活儿在 `store` 层（有驱动依赖的一侧）：入参是 `store.Target`，
mysql 走 `mysql.NewConnector`（凭据是结构体字段，不经过 DSN 语法），
postgres 走 URL（pgx 的 database/sql 入口只收连接串）。

sqlite 用 `sqlite_path`；mysql / postgres 用 host/port/username/password/name。

`table_prefix` 是表名前缀，三个驱动统一生效：trim 后可为空（空串 = 无前缀），
非空必须匹配 `^[A-Za-z][A-Za-z0-9_]{0,31}$`（字母开头，只许字母/数字/下划线，最多 32 字符）；
**原样拼接**，不自动补 `_`（填 `lc_` 得到 `lc_users`，填 `lc` 得到 `lcusers`）。
物理表名 = `table_prefix` + 逻辑表名（`schema_migrations` 同样带前缀）。
锚点表 `lc_meta` 固定不带前缀、记录实际使用的前缀，配置与记录不符时拒绝启动；
规则与表清单见 §2.2。

⚠️ **配置里也不存 DSN**：`application.yaml` 的 `database` 段存的是同一组结构化字段
（`host` / `port` / `username` / `password` / `name` / `schema` / `ssl_mode`），
整条链路不拼 DSN。**只有 `database.password` 是密文凭据**
（见 §4.3.3），主机 / 端口 / 用户名 / 库名保持明文，
排查连接问题时看得见。

#### 1.5.2 缓存

```jsonc
{
  "driver": "local",         // local | redis
  "local": { "max_entries": 10000 },
  "redis": {
    "host": "", "port": "6379", "password": "", "prefix": "lc:",
    "password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "db": null               // ← 指针：0 是合法编号，"没填"与"填了 0"必须分得开
  }
}
```

⚠️ Redis 口令的两种形态与闸门同 §1.5.1.1（`password` / `password_envelope` 二选一）。
绑定标识是**常量** `setup:cache.redis`（Redis 没有账号可绑）。

入参是**结构化**的：`host` 与 `port` 分开收，不接受整条 `host:port`——
端口必须是 1..65535 的整数（服务层 `redisHostPort` 点名报错），
前端只负责让用户分开填。口径与 §1.5.1 的数据库段一致。

配置与设置项同样**不存整条地址**：`application.yaml` 的 `cache.redis` 段与设置项
都是 `cache.redis.host` / `cache.redis.port` 两项，`internal/cache` 建连时才用
`net.JoinHostPort` 拼出 go-redis 要的地址。

⚠️ 选 `redis` 时 `db` **必填**，没有默认 0：共享 Redis 上 db 0 常常是别的应用在用，
默默用 0 等于把密钥写进别人的库。所以**报错**，不兜底。
向导界面预填 **1**（避免用户顺手用 0）；预填只是界面默认值，清空仍等于「没填」，后端照样拒。
向导界面把 `prefix` 预填成 `lc-mail:`（设置项 `cache.redis.prefix` 的默认值仍是 `lc:`）。

#### 1.5.3 文件存储

```jsonc
{
  "driver": "local",         // local | db | s3
  "local": { "root": "/data/files" },
  "s3": {
    "endpoint": "", "region": "", "bucket": "",
    "path_style": true,
    "access_key": "", "secret_key": "",   // 留空 = 走环境变量
    "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
  }
}
```

⚠️ S3 两把钥匙的两种形态与闸门同 §1.5.1.1（明文 `access_key` / `secret_key`
与信封 `access_key_envelope` / `secret_key_envelope` 二选一）。

绑定标识与处理顺序：

| 秘密 | 绑定标识 |
|---|---|
| `access_key` | 常量 `setup:storage.s3.access_key` |
| `secret_key` | **解开后的 access_key 的值**（trim 过） |

⚠️ `access_key` 的信封**不能绑 access_key 自己**：绑定标识必须在解密**之前**确定，
而 access_key 的值正是要解密才知道的东西。所以顺序固定：**先 access_key，后 secret_key**。
只给了 `secret_key`（没给 `access_key`）→ 400 `invalid_request`（没有标识可绑）。

`secure` **不在向导里**——它由 endpoint 的 scheme 推导（`https` → true），
让用户再单独填一次就是两处可能打架的配置。

`local.root` 是**部署级**的事（数据卷挂在哪），向导里给默认值，用户可改。

#### 1.5.4 LDAP

```jsonc
{
  "enabled": false,
  "url": "ldap://host:389",  // 或 ldaps://host:636
  "dc": "dc=example,dc=com",
  "user_segment": "uid={0},ou=people",   // 必须且只能含一个 {0} 占位符
  "start_tls": false,                    // ldap:// 时是否升级 TLS；目录不支持加密就保持 false
  "allow_create": true,      // 首次 bind 成功是否自动建影子账号
  "timeout_sec": 5
}
```

⚠️ LDAP **关着**时，细节字段在向导里是**看不见**的（模板按 `enabled` 展开）——用户没机会改它们。
不写、不报：拿看不见的字段去覆盖生效值，还报成「向导里的值被忽略」，都是噪声。

⚠️ 文本字段**空串不抹掉已有值**：否则会出现「向导没法完成初始化」——
env 把 LDAP 打开了（`LC_LDAP_ENABLED=true`），URL 却来自配置文件——
向导里没填 URL（空串）就把配置文件里的 URL 抹了，紧接着的校验报「启用 LDAP 时 url 不能为空」，初始化直接卡死。

空串只意味着「我没填」，不意味着「把它清空」。要清空这些字段去设置页。

##### 1.5.4.1 测试专用字段（只在 `POST /setup/test/ldap`）

```jsonc
{
  "bootstrap_token": "…",
  // …上面对应的 LDAP 段字段…
  "test_username": "alice",     // ← 测试账号，必填；也是口令的绑定标识
  "password": "••••••••",        // 明文形态（mode=plaintext 时收）
  "envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }   // 信封形态
}
```

- `test_username` **必填**（trim 后非空），否则 400 `invalid_request`。
- `url` **必填**（trim 后非空）、测试口令**非空**，否则 400 `invalid_request`
  （参数不合法，不是 LDAP 探测失败）。
- 测试口令的两种形态与闸门同 §1.5.1.1；绑定标识是 **trim 后的 `test_username`**。
  ⚠️ LDAP 的信封字段叫 `envelope`（**不叫** `password_envelope`），它不与别的段共用一套字段名。
- ⚠️ 这两个字段**只用于该端点**：不落库、不进配置，`POST /setup` **忽略**它们
  （提交路径没有它们的消费点，解析了等于凭一个毫无用途的口令把整个提交拒掉）。

#### 1.5.5 邮件服务（可选）

```jsonc
{
  "smtp_host": "smtp.example.com",
  "smtp_port": "587",
  "smtp_username": "noreply@example.com",
  "smtp_password": "",                                  // 明文形态；留空 = 不做认证 / 保留当前值
  "smtp_password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "smtp_security": "starttls",                         // none | starttls | tls
  "from_address": "noreply@example.com"
}
```

⚠️ 邮件服务**可选**：向导里的开关默认关闭，关闭时细节字段不可见、不提交 `mail` 段
（已有配置原样保留）；打开后 `smtp_host` / `smtp_port` / `smtp_security` / `from_address`
必填，`smtp_port` 为 1..65535 的整数。

⚠️ SMTP 口令的两种形态与闸门同 §1.5.1.1（`smtp_password` / `smtp_password_envelope` 二选一）。
绑定标识是**常量** `setup:mail.smtp_password`（SMTP 口令不绑某个账号）。

##### 1.5.5.1 测试专用字段（只在 `POST /setup/test/mail`）

```jsonc
{
  "bootstrap_token": "…",
  // …上面对应的邮件段字段（平铺在顶层）…
  "recipient": "admin@example.com"     // 测试收件人，必填
}
```

- `recipient` **必填**（trim 后非空），否则 400 `invalid_request`；**只用于该端点**，不落库、不进配置。
- 测试连接会**真实发一封测试邮件**（复用 `internal/mail` 的 `Send`），失败分类见 §1.6.2。

#### 1.5.6 邮件服务（收信 / 外发 / DKIM / 证书）

⚠️ 这一步与 §1.5.5 是**两回事**：§1.5.5 是发验证码用的外部 SMTP 通道（`mail.*`），
这一步是自家邮件服务（`mail_server.*`）：收信域名、监听端口、外发策略、DKIM 签名与证书。

⚠️ **这一步必填**：本项目本身就是邮件服务，没有它实例没有存在的意义。
没有总开关：向导里没有"启用/关闭"，`mail_server` 段不提交直接报 `invalid_request`。

```jsonc
{
  "domains": ["example.com"],           // 收信域名
  "smtp_port": 25,                      // 收信端口
  "max_message_bytes": 26214400,
  "max_recipients": 50,                  // 收件人数上限，0 = 不限制
  "spam_filter_level": 0,
  "submission_port": 587,               // 提交端口，0 = 不监听
  "smtps_port": 465,                    // SMTPS 提交（隐式 TLS），0 = 不监听
  "imap_port": 993,                     // IMAP（隐式 TLS），0 = 不监听
  "pop3_port": 110,                     // POP3（明文口，配了证书支持 STLS），0 = 不监听
  "pop3s_port": 995,                    // POP3S（隐式 TLS），0 = 不监听
  "outbound_mode": "direct",            // direct = MX 直投；relay = 经中继
  "relay_host": "", "relay_port": 587, "relay_username": "",
  "relay_password": "",                 // 明文形态
  "relay_password_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "relay_security": "starttls",
  "plaintext_fallback": true,
  "dkim_selector": "default",
  "dkim_private_key": "",               // 明文形态
  "dkim_private_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
  "certificate_mode": "",               // 空串 = 自己放证书；http = 自动签发（HTTP-01 挑战）
  "tls_cert": "", "tls_key": ""
}
```

- 段整体为 nil = 没提交这一步，报 `invalid_request`：邮件服务是必填项。
- 至少要一个收信域名，否则报 `invalid_request`。
- ⚠️ **IMAP、SMTPS 与 POP3S 端口非 0 时必须有证书**（都走隐式 TLS）：向导里报
  `setup_mail_server_certificate_missing`，配置校验（`config.Validate`）同样挡住——
  没有证书就起不来，必须在配置阶段就拦下，而不是等实例启动失败。
- 域名归一化：去空白、去重、统一小写；不含 `.` 的域名按非法拒掉。
- ⚠️ 两个密文项（`relay_password` / `dkim_private_key`）走 §1.5.1.1 的闸门，
  绑定标识分别是 `setup:mail_server.relay_password` 与 `setup:mail_server.dkim_private_key`。
- ⚠️ `certificate_mode` 非空时 `tls_cert` / `tls_key` **由服务端写死**成数据目录里的证书路径：
  自动签发的证书落在固定位置，用户填的路径只会指向别的文件。
- ⚠️ `certificate_mode` 非空但**还没有签发成功的证书**时，提交直接报错：
  实例启动时要读证书，证书不在会让整个实例起不来——当场拦住比留一个起不来的实例好。

##### 1.5.6.1 证书签发

| 端点 | 说明 |
|---|---|
| `POST /setup/mail-server/certificate` | body：`contact_email`；返回签发任务 |
| `GET /setup/mail-server/certificate/{id}` | 任务进度：`state` = running / succeeded / failed |

签发任务在后台跑，向导靠轮询任务状态显示进度。签发的域名是：每个收信域名的
`smtp` / `imap` / `pop` 三个主机名。⚠️ **收信域名本身不签**：产品配套的 DNS 模板里
MX 指向 `smtp.<域名>`、客户端连 `imap.` / `pop.` / `smtp.`，TLS 对手方只会是这三个主机名；
把 MX 指到裸域名会让证书对不上所连主机名，STARTTLS 校验失败，属于自担后果的配置。

⚠️ 公开访问 URL 的主机名**不在签发范围**：这张证书服务的是收信与客户端访问端口，
Web 的 HTTPS 由前置代理终结。

- **HTTP-01 挑战**：需要公网 80 端口把 `/.well-known/acme-challenge/` 转到本实例。
  该端点是**公开**的（签发机构不带本实例的任何凭证），令牌不在内存里就是 404。

⚠️ **联系邮箱**：填了就用它；留空由服务端取 `postmaster@<第一个收信域名>`——
留成 `postmaster@localhost` 会被证书机构以「联系邮箱非法」拒掉。
⚠️ `LC_ACME_CA_URL` 可以换证书签发机构（留空用 Let's Encrypt 生产环境）。
想先在 staging 环境把整条流程走一遍，就把它设成 staging 的目录地址；
它只影响证书签发，不覆盖任何配置项。

落盘位置（都在数据目录下，容器重建不丢）：

| 文件 | 内容 |
|---|---|
| `<dataDir>/config/acme/account.key` | ACME 账户密钥（0600） |
| `<dataDir>/config/tls/certificate.pem` | 签发的证书 |
| `<dataDir>/config/tls/private.key` | 证书私钥（0600） |
| `<dataDir>/config/tls/issuer.pem` | 签发机构证书 |

⚠️ **续签**：证书剩余 30 天以内时后台自动续签，走 HTTP-01 挑战，全自动。
续签失败会记错误日志；要重签可走管理端
（`POST /api/v1/admin/certificate/mail-server/certificate`）——**不谎称续签成功**。

⚠️ **续签后换上新的**：证书落盘后，运行中的提交端口 STARTTLS、POP3 的 STLS 与 IMAP、
SMTPS、POP3S 的隐式 TLS 立刻改用新证书，不用重启实例（已经建好的连接继续用旧证书，这是 TLS 的既有语义）。
换不上（证书读不出、路径配错）时报错并记日志——只写盘不算换好了；
后台每轮续签检查都会再换一次，换不上就重试。

##### 1.5.6.2 DKIM 密钥与 DNS 记录

`POST /setup/mail-server/dkim` 生成一对密钥：私钥是 PKCS#8 的 Ed25519 PEM（进 `dkim_private_key`，
密文落盘），公钥记录是 `v=DKIM1; k=ed25519; p=…`，发布到 `<selector>._domainkey.<域名>`。

`GET /setup/mail-server/dns` 返回按域名分组的记录清单，外加本次生效的对外 IP
（`public_ip`：调用方没传 `ip` 时由服务端探测得到，界面用它预填）。
查询参数 `domains` 是收信域名清单；可选参数 `subdomains` 用逗号分隔显式指定哪些域名按子域处理：
参数缺失时按域名清单自动判断，参数存在但为空表示都不按子域处理。
每组带 `zone`：主机列相对的 DNS 区域。域名没被选为子域时 `zone` 等于 `domain`；
被选为子域时 `zone` 取清单里最外层的父域，清单里没有父域时取去掉最左标签的直接父域
（`support.test.com` 相对 `test.com` 是 `support`、`smtp.support`，MX/SPF 根记录是 `support`，
DKIM 是 `<selector>._domainkey.support`）。
向导里每组标题旁有「子域名」开关按钮切换该组是否按子域填写，开启时在组下方显示说明。
每条记录带一个 `role`（用途标识，界面按它显示说明文字，说明文案在语言包里）：

| role | 类型 | 主机 | 值 | 干什么用 |
|---|---|---|---|---|
| `a_root` | A | `@` | 本机对外 IP | 域名本身指向本实例 |
| `a_smtp` | A | `smtp` | 本机对外 IP | MX 指向的就是它 |
| `a_imap` | A | `imap` | 本机对外 IP | 客户端连 `imap.<域名>` 用 |
| `a_pop` | A | `pop` | 本机对外 IP | 客户端连 `pop.<域名>` 用 |
| `a_web` | A | Web 主机 | 本机对外 IP | 浏览器按该名字访问用 |
| `mx` | MX | `@` | `smtp.<域名>` | 邮件路由 |
| `spf` | TXT | `@` | `v=spf1 a mx ~all` | 发信授权 |
| `dkim` | TXT | `<selector>._domainkey` | DKIM 公钥记录 | 签名校验 |

⚠️ 向导里要**把怎么配说清楚**，不只是丢一张表：DNS 在域名的服务商控制台上配，
类型 / 主机 / 值 / TTL 逐列照填，多个收信域名要各配一遍；DKIM 记录要先在向导里
生成密钥才出现；加完要等解析生效（分钟级）才能收信。

记录清单**随域名自动刷新**（填完域名就出表，不必手动点），按域名分组，
每组一张「主机 / 类型 / 值 / TTL」的表——照着抄进 DNS 控制台即可。

⚠️ **DKIM 记录由向导补行**：向导阶段私钥还没落库，后端从生效配置里算不出公钥，
所以公钥记录用「生成密钥」时返回的 `public_record` 由前端补进收信域名的那张表里。
不点「生成密钥」就没有这一行。

⚠️ 公网 IP 的探测只做一次 UDP 连接取本机地址，**不发任何包**；NAT 后面拿到的可能是内网地址，
所以界面上的这个值必须允许用户改成实际对外地址。

#### 1.5.7 管理员账号

```jsonc
{
  "admin_username": "admin",
  "admin_display_name": "系统管理员",
  "admin_email": "admin@example.com",
  "admin_password": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
}
```

- 用户名：3..64 字符，字母/数字/下划线/点/连字符，首字符必须是字母或数字
- 显示名：1..64 字符
- 邮箱：可空；非空时必须含 `@` 且不含空白
- 口令：至少 8 字符（完整口径见 [03-auth.md](./03-auth.md) §1.9.1：非空 / 8..72 **字节**）

⚠️ `admin_password` **接受四种形态**（服务端 `setupRequest.passwordSource` 逐一识别）：

| 形态 | 写法 |
|---|---|
| ① 明文口令 | `"admin_password": "••••••••"` |
| ② 信封对象 | `"admin_password": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }` |
| ③ 顶层 `envelope` | `"envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }` |
| ④ 顶层平铺信封 | `"kid": "…", "epk": "…", "nonce": "…", "ct": "…"` |

⚠️ **认得多种写法 ≠ 都放行**：放行哪一种由**口令传输模式闸门**
（`password_transport.mode`，见 [03-auth.md](./03-auth.md) §1.5.5）决定：

| mode | 放行 |
|---|---|
| `plaintext` | 只放行明文（①），收到信封 → 400 `password_cipher_rejected` |
| `required` | 只放行信封（②③④），收到明文 → 400 `password_plaintext_rejected` |

⚠️ 形态①与②③④互斥，不要同时给。服务端识别优先级是
**顶层 `envelope` → 顶层平铺 `kid/epk/nonce/ct` → `admin_password`**：
`admin_password` 放字符串是明文形态，放对象是信封形态。
mode=required 时把明文放进 `admin_password` → 400 `password_plaintext_rejected`；
mode=plaintext 时给 ②③④ → 400 `password_cipher_rejected`。

**当前前端按 `password_transport.mode` 分叉**（见 `apps/web/src/views/SetupView.vue`）：
向导页先 `GET /api/v1/auth/pubkey` 拿公钥与模式——`mode=plaintext` 发明文（形态①），
其余发明封（形态②）。⚠️ 恒发明封会让 `plaintext` 模式的实例**永远初始化不了**
（服务端同一个闸门收到信封 → 400 `password_cipher_rejected`）。

### 1.6 连通性测试

每步都有独立的测试端点，**先测通再提交**：

| 端点 | 测什么 | 失败处理 |
|---|---|---|
| `/setup/test/database` | 建连接 + 跑迁移（临时库） | **硬失败**——数据库连不上，初始化必然失败 |
| `/setup/test/cache` | Redis `PING` | **硬失败**——选了 redis 却连不上，重启后实例直接起不来。宁可现在失败，也不要留一个起不来的实例 |
| `/setup/test/storage` | local 建目录可写 / db 建表 / s3 写一个临时对象 → 读回 → 删掉 | **软失败**——给警告 + 允许继续。setup 所在的管理网可能访问不到对象存储，而运行期网络是通的 |
| `/setup/test/ldap` | 用测试账号 + 口令跑一次登录（bind + 读目录属性，与登录同一条路径） | **硬失败**——测不过去等于交付一个谁也登不上的实例 |
| `/setup/test/mail` | 用表单里的 SMTP 参数真实发一封测试邮件到 `recipient` | **硬失败**——发不出信等于登录的邮件验证码也发不出去 |

⚠️ `/setup/test/ldap` 的请求体带**测试专用**的 `test_username` + 口令（信封或明文），
这两个字段**只用于该端点**，不落库、不进配置。`/setup/test/mail` 同理带测试专用的
`recipient`，不落库、不进配置。

⚠️ 五个测试端点与提交端点收**同一种**凭据形态：明文字段或信封字段二选一，
由 `password_transport.mode` 闸门决定（§1.5.1.1）。绑定标识也一致——
测试端点算错绑定标识，同样表现为「口令信封无效」。

⚠️ **请求体的段字段位置不一样**：`POST /setup` 里四段**各包一层对象**
（`"database": {…}` / `"cache": {…}` / `"storage": {…}` / `"ldap": {…}`）；
四个**测试端点**里段字段**平铺在请求体顶层**（`"driver": …, "host": …` 直接铺开，
段内的 `local` / `redis` / `s3` 子对象仍保留嵌套）。两边形状不一样，别照抄。

#### 1.6.1 存储测试的返回

```jsonc
{
  "ok": true,
  "detail": "对象存储可用",
  "latency_ms": 42,
  "warnings": ["endpoint 使用 http://，凭据以明文传输"]
}
```

`ok=false` = 后端不可用，真实原因写进 `warnings`；`warnings` 非空 = 能连上但有风险，不阻断。
⚠️ 存储探测是**软失败**：连不上回 `200` + `ok=false` + `warnings`，**不阻断向导**，
也**从不**回 `setup_probe_failed`（那个码只属于数据库 / 缓存探测）。只有参数不合法
（驱动非法、S3 凭据只给一半）才回 `400 invalid_request`。

#### 1.6.2 硬失败端点的失败分类

`/setup/test/database` 与 `/setup/test/cache` 的失败分两类，对外 `error.code` **不同**：

| 失败 | `error.code` | 状态码 |
|---|---|---|
| 参数不合法（驱动非法、没填 `cache.redis.db`、地址为空） | `invalid_request` | 400 |
| 连不上目标（拨号失败 / 认证失败 / 超时） | `setup_probe_failed` | 400 |
| 内部故障（请求被取消、依赖出错） | `internal_error` | 500 |

⚠️ `setup_probe_failed` 的 `error.message` 带**真实原因**（如 `ping Redis 10.0.0.1:6379: dial tcp ...: connection refused`）。
前端按 code 翻语言包（见 [04-api.md](./04-api.md) §1），因此 `setup_probe_failed` 必须把 `error.message` 一并显示——
否则「Redis 连不上」会在界面上显示成「请求参数不合法」，真实原因被语言包覆盖掉。

`/setup/test/ldap` 的失败按**原因**分四类，各回各的 `error.code`（状态码都是 400）：

| 失败 | `error.code` |
|---|---|
| 账号或口令不正确 | `setup_ldap_credential_invalid` |
| 目录不可达 | `setup_ldap_unreachable` |
| 配置不合法（`user_segment` 的占位符不对） | `setup_ldap_config_invalid` |
| 其余 LDAP 失败 | `setup_ldap_failed` |

⚠️ **参数不合法**（`url` 为空、`test_username` 为空、测试口令为空）在进服务层之前就回
400 `invalid_request`——不是 `setup_ldap_failed`：「你少填了」与「LDAP 探测失败」是两件事。

⚠️ 这四类**不显示** `error.message`：前端按 code 翻语言包即可，
后端的中文诊断只进日志（英文界面下直接显示就是露中文）。
不属于这四类的 LDAP 错误回 `setup_ldap_failed`——**不是** `setup_probe_failed`：
后者是数据库 / 缓存探测的契约（要连同真实原因一起显示），LDAP 的后端 message 是中文诊断。

`/setup/test/mail` 的失败分类与凭据工具的邮件测试一致（状态码 400），
`details` 里带具体原因：

| 失败 | `error.code` |
|---|---|
| 参数不合法（缺 `recipient`、端口非法、主机/发件人为空） | `invalid_request` |
| 连不上 SMTP 服务器 | `mail_unreachable` |
| SMTP 认证没过 | `mail_auth_failed` |
| 连上了也认证过了，但这封信发不出去 | `mail_send_failed` |

### 1.7 提交：`POST /setup`

⚠️ 凭据字段收**信封或明文**，二选一，由 `password_transport.mode` 闸门决定；
字段名与绑定标识见 §1.5.1.1 / §1.5.2 / §1.5.3 / §1.5.5（数据库 `password` / `password_envelope`、
Redis `redis.password` / `redis.password_envelope`、S3 `s3.access_key` / `s3.access_key_envelope`
与 `s3.secret_key` / `s3.secret_key_envelope`、邮件 `mail.smtp_password` / `mail.smtp_password_envelope`）。
⚠️ 提交端点**忽略** LDAP 段的 `test_username` / `password` / `envelope`——
它们只属于 `/setup/test/ldap`。邮件服务关着时不提交 `mail` 段（保留已有配置）。

执行顺序**固定**：

```
1. 校验引导令牌（首次=校验格式并落库；重跑=必须匹配）
1.5 派生配置凭据密钥 → 写 secrets.key → 装进设置管理器
2. 校验公共访问 URL（core.public_url）
3. 校验管理员凭据
4. 合成配置（被 env 钉死的项一律不改；`mail` 段为 nil 时保留原值）
5. 校验合成后的配置（LDAP 段、redis 段、mail 段）
6. 换库（如向导里选了不同的库）—— 迁移在替换之前
7. 写 application.yaml（凭据字段写成 enc:v1: 密文）
8. 切换缓存后端（热切换，不等重启）
9. 同一事务里：建管理员 + 写初始化标记 + 存引导令牌摘要 + 写存储配置（凭据加密）
10. 重建设置快照
11. 回响应 → 让实例退出，由容器编排重新拉起
```

#### 1.7.1 换库必须先于建管理员

⚠️ **先切库再建管理员**：管理员、初始化标记、引导令牌摘要都要落在新库里。
反过来会留下「标记在旧库、业务在新库」的分裂状态——新库里没有 `system.initialized`，
实例会变回未初始化、`/setup` 重新开放。

切库失败 → 旧连接原封不动，初始化中止（不会留下半切换的状态）。

#### 1.7.2 事务边界

第 9 步的四件事（管理员、初始化标记、引导令牌摘要、存储配置）必须落在**同一个事务**里：
要么都成功，要么都不存在（半截状态会让后续 reset 校验对不上）。

#### 1.7.3 提交后

第 10 步「重建设置快照」的错误**必须报出来**，不能吞掉：数据库事务**已经提交**
（管理员已建、初始化标记已写），但运行期配置还停在旧值上——实例处在
「数据库已初始化、内存配置是旧的」的分裂状态。这时候回一句「初始化完成」是假成功。

这种情况返回 `ErrSetupConfigReloadFailed`，提示「要重启实例才能让新配置生效」。

#### 1.7.4 提交后必须重启

提交成功后实例**自己退出**（发 SIGTERM），由容器编排重新拉起。理由不是「顺手重启一下」：

- 收信 / 提交 / IMAP / POP3 / POP3S 端口只在启动期监听一次，且启动时没有收信域名就不监听——
  提交时填的域名与端口不回填到已监听的 socket 上，只能靠重启生效。
- 换了数据库、换了缓存后端时，启动期建立的那些连接（连接池、私钥搬运）同样要重建。

⚠️ 重启能力没接线时，`POST /setup` 直接回 `500`，**不提交**：初始化已经做完却没有重启，
邮件服务端口照样不会起来，那时再报错也来不及了。

⚠️ 响应必须先推给客户端再发退出信号，否则前端只会看到连接被断开、把成功的初始化当成失败。
响应体带 `restarting: true`：前端提交成功后先等 3 秒——实例在响应发出 0.5 秒后即发
退出信号并停收新连接，等过这个窗口才不会被「还没退场的旧进程」的 200 误判为已恢复——
随后轮询 `GET /readyz`，探测成功即整页跳转登录页；超时（90 秒）未恢复时页面报出原因
并提供重试，不停在原地干等。

### 1.8 被 env 钉死的项

env 优先级最高（env > 表 > 文件 > 默认值），向导改了也是白改——运行期短暂按向导的值走，
重启后 env 又盖回去，出现「初始化后关、重启后开」的翻转。

所以：

- `GET /setup/status` 的 `env_pinned` 列出被钉死的项（键 + 环境变量名）
- 向导把这些字段显示成**只读**，并**预填生效值**
- 提交时被钉死的项**不改配置、也不报错**

⚠️ 只在**真的被盖掉**时才记进响应的 `ignored_env_pinned`：
向导里被 env 钉死的项是只读的（前端预填生效值并禁用输入框），用户根本没机会改它——
把它报成「值被忽略」是在说一件没发生过的事。

判断「真的被盖掉」的条件：向导填了、且填的和**生效值不同**。

### 1.9 重新初始化

**没有应用内的重置入口**：向导一旦提交成功，实例就固定在「已初始化」，
`/setup/*` 全部回 `409 setup_already_done`。

要重新初始化，唯一路径是**清空数据目录**（`<dataDir>/` 下的数据库、配置文件、
`secrets.key`、`password-key.pem`）后重启实例，让它重新走一遍向导。
这是破坏性操作，实例的邮件、用户、文件全部丢失——**动手前先备份**。

⚠️ **引导令牌留在浏览器里**：它存在 `localStorage`，清空数据目录**不会**清掉它。
向导页有「重新生成」按钮，但换一把之前要想清楚：配置密钥是从令牌派生的
（§1.4.1），令牌换了，派生出的密钥就换了，而 `<dataDir>/config/secrets.key`
里那把旧密钥还在——两份不一致时初始化会**中止**，不会覆盖旧密钥。
想重新开始就**连数据目录一起清**，别只点「重新生成」。

### 1.10 启动与自动分流

⚠️ **启动接口只有 `-version`**：不带参数执行 `lc-mail` 启动 HTTP 服务，`lc-mail -version` 输出构建时
注入的版本号和构建时间；其它参数一律报错并以非零状态退出，不提供子命令或其他开关。
**未初始化的实例照样起服务**——界面自动进入 setup 阶段
（`/setup/*` 端点在初始化前就是活的，`/api/v1/*` 回 `409 setup_required`）。
不许在启动时因为「还没初始化」就拒绝拉起——那样就没人能打开向导了。
⚠️ **浏览器打开站点根路径时自动分流**：前端路由守卫先读 `GET /setup/status`，
没初始化 → 跳 `/setup` 向导，已初始化 → 进登录页。
所以**不需要用户记住 `/setup` 这个路径**——启动后打开根地址就行。

⚠️ **初始化只有网页向导这一条路**：CLI 不提供交互式初始化，
用户 / 角色 / 存储 / 设置的管理动作也全部走界面
（[04-api.md](./04-api.md) §4–§8）。CLI 再开一套同样的操作，只有两套口径漂移的份。

⚠️ **向导各段可以整段不提交**：请求里没带数据库 / 缓存 / 存储 / LDAP 某一段时，
对应的输入字段是 `nil`——「没问」与「显式关掉」必须分得开，
否则跑一次向导就把 LDAP 悄悄关了。

---

## 2. 数据模型

本文是表结构与迁移的**唯一清单**：建表约定、外键与删行行为、三方言差异、迁移机制。
其他文档引用表字段时指过来，不各自复述。

### 2.1 约定

- 时间戳统一存 **unix 秒**（`BIGINT` / `INTEGER`）。
- 布尔存 **0/1 整数**（MySQL 没有真布尔类型）。
- 主键统一 `id INTEGER PRIMARY KEY AUTOINCREMENT`（sqlite）/ `BIGSERIAL`（postgres）/ `BIGINT AUTO_INCREMENT`（mysql）。
- 表名、列名全小写下划线。
- 外键按**父表**与**删行行为**分类：
  - 引用 `users(id)` 且 **ON DELETE CASCADE**（删用户连带删行）：
    `user_roles.user_id` / `user_tokens.user_id` / `mail_message_recipients.user_id` /
    `mail_folders.user_id` / `mail_rules.user_id` / `mail_user_reject_rules.user_id`。
  - 引用 `users(id)` 且 **ON DELETE SET NULL**（删用户只置 NULL、**行保留**）：
    全部操作者列 `created_by` / `updated_by`（平台表 12 张 × 2 = 24 列）。
  - 引用 `roles(id)` 且 **ON DELETE CASCADE**：`user_roles.role_id`。
  - 引用 `files(id)` 且 **ON DELETE CASCADE**：`file_contents.file_id` / `file_migration_staging.file_id` /
    `mail_attachments.file_id`。
  - 引用 `files(id)` 且 **ON DELETE SET NULL**：`users.avatar_file_id`
    （mysql 上这一列没有外键，靠 `store.DeleteFile` 里的显式 `UPDATE`，见 §2.2.1）。
  - 引用 `storage_migration_runs(id)` 且 **ON DELETE CASCADE**：`file_migration_staging.run_id`。
  - 引用 `mail_messages(id)` 且 **ON DELETE CASCADE**：`mail_message_recipients.message_id` /
    `mail_attachments.message_id`。
  ⚠️ **sqlite 默认不开外键强制**（`PRAGMA foreign_keys` 默认 OFF），
  不显式打开的话上面这些 DB 级的 CASCADE / SET NULL **都不生效**。
  该 pragma 是**每连接**设置，所以要写进 DSN（`?_pragma=foreign_keys(1)`），
  不能只在某一条连接上执行一次 `PRAGMA foreign_keys=ON`。
  `store.Open` 是打开 sqlite 的唯一入口，由它保证这个 pragma 在位。
  ⚠️ **删用户不依赖外键强制**：`store.DeleteUserTx` 在同一个事务里用**显式 SQL** 做完
  `users(id)` 这一支的全部清理——`DELETE FROM user_roles / user_tokens WHERE user_id = ?`，
  以及 12 张表 × 2 = 24 条 `UPDATE … SET created_by / updated_by = NULL WHERE … = ?`。
  迁移脚本里的外键子句是「删一个用户到底该连带清掉什么」的权威定义，
  显式清单按它逐张核对覆盖，保证三方言行为一致、不因外键配置差异而分叉
  （`TestActorsAreNulledWithoutForeignKeys` 守这条）。
  同样地，`files(id)` 这一支由 `store.DeleteFile` 的显式清单覆盖
  （`file_contents` / `file_migration_staging` / `mail_attachments` 按 `file_id` 删、
  `users.avatar_file_id` 置 NULL；
  mysql 上 `users.avatar_file_id` 根本没有外键，那条 `UPDATE` 是唯一保证）。
  `storage_migration_runs(id)` 这一支由 `store.ClearMigrationStaging` 按 `run_id` 清暂存。
  `mail_messages(id)` 这一支由 `ON DELETE CASCADE` 承担，没有显式清单——
  删用户时邮件本体保留（`mail_message_recipients.user_id` 的 CASCADE 删掉本人那侧的关联行）。
  `roles(id)` 这一支没有显式清单——本项目不提供角色删除接口（见 [04-api.md](./04-api.md) §5）。
- **所有业务表**都有 `created_at` / `updated_at`（`INTEGER` / `BIGINT` NOT NULL，unix 秒）。
  例外：`schema_migrations`——它是迁移执行器自己的账本，只有 `version` / `applied_at` / `checksum`（见 §2.5）；
  `mail_message_recipients` 与 `mail_attachments` 只有 `created_at`（收件关联与附件引用是一次性写入的，
  不会被改内容）。
- **平台表**都有 `created_by` / `updated_by`：
  `INTEGER`（sqlite）/ `BIGINT`（postgres、mysql）**NULL** → `users(id)` **ON DELETE SET NULL**；
  `NULL` = 无操作者（向导、种子数据、启动期迁移）。
  ⚠️ 操作者列**不级联删行**：用户被删除时指向它的 `created_by` / `updated_by` 置 NULL，**行保留**。
  **邮件表没有操作者列**：`mail_messages` 有（写信与收信都记操作者），其余六张没有——
  收件关联、附件引用、文件夹、收信规则、拒收规则都是随主体产生即固定的记录。

### 2.2 表清单

⚠️ 下列表名是**逻辑表名**；配置了 `database.table_prefix` 时物理表名 = 前缀 + 逻辑表名
（见 §1.4.1）。`schema_migrations` 同样带前缀；
锚点表 `lc_meta` 固定不带前缀，记录本实例实际使用的前缀。

#### 2.2.1 `users` —— 账户

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `username` | TEXT UNIQUE NOT NULL | 登录名，全局唯一 |
| `password_hash` | TEXT NOT NULL | bcrypt 散列；LDAP 账号存**哨兵串** `!no-local-password!` |
| `source` | TEXT NOT NULL | `local` \| `ldap`。**单一真理源**：`source=local` 的账号绝不回退到 LDAP |
| `display_name` | TEXT NOT NULL DEFAULT '' | 显示名 |
| `email` | TEXT NULL | 邮箱，**可空**（不做邮件验证，见 §2.5） |
| `disabled` | INTEGER NOT NULL DEFAULT 0 | 1 = 禁用 |
| `avatar_file_id` | INTEGER NULL → `files(id)` ON DELETE SET NULL | 头像文件；NULL = 没有头像 |
| `mfa_secret` | TEXT NULL | TOTP 密钥的**密文**（`enc:v1:`）；NULL = 没绑过认证器。**不出现在任何 API 响应里** |
| `mfa_bound_at` | INTEGER NULL | 绑定认证器的时间（unix 秒）；NULL = 没绑过 |
| `twofa_policy` | TEXT NOT NULL DEFAULT '' | 管理员为这个用户指定的二次认证策略：`''` = 未指定（跟随全局模式与用户自助开关）、`mfa` / `email` = 强制通道、`disabled` = 强制关闭（见 [03-auth.md](./03-auth.md) §1.5.1） |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引：`idx_users_disabled (disabled)`。

⚠️ **头像**：`avatar_file_id` 指向 `files` 表里的一行，字节走当前存储后端（见 [02-platform.md](./02-platform.md)）。
文件被删（本人或管理员走 `DELETE /api/v1/files/{id}`）时引用断开，用户退回「没有头像」。
MySQL 上这一列**没有外键**（`0001_init.sql` 里有说明），
断开引用靠 `store.DeleteFile` 里的显式 `UPDATE users SET avatar_file_id = NULL`。

⚠️ **哨兵串**：LDAP 影子账号的 `password_hash` 存一个永远不等于任何真实口令的字符串，
保证 bcrypt 校验它必然失败。这样即使代码路径写错，也不会出现「LDAP 用户能用本地口令登录」。

#### 2.2.2 `roles` —— 角色

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `key` | TEXT UNIQUE NOT NULL | 角色标识：`admin` \| `user` |
| `name` | TEXT NOT NULL | 显示名 |
| `description` | TEXT NOT NULL DEFAULT '' | 说明 |
| `builtin` | INTEGER NOT NULL DEFAULT 0 | 1 = 内置角色，**不可删除** |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

⚠️ 基座**没有角色写端点**（见 [04-api.md](./04-api.md) §5）：角色只由迁移种子写入，
所以这两列**恒为 NULL**。上层项目自己扩展角色写接口时再填。

#### 2.2.3 `user_roles` —— 用户↔角色

| 列 | 类型 | 说明 |
|---|---|---|
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | |
| `role_id` | INTEGER NOT NULL → `roles(id)` ON DELETE CASCADE | |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

主键 `(user_id, role_id)`。索引 `idx_user_roles_role (role_id)`。

#### 2.2.4 `user_tokens` —— 用户访问令牌

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | |
| `name` | TEXT NOT NULL | 用户给令牌起的名字 |
| `token_hash` | TEXT UNIQUE NOT NULL | **sha256(原始令牌)** 的 hex。**永不出 API** |
| `token_prefix` | TEXT NOT NULL | 展示用前缀，如 `lc_a1b2c3` |
| `scope` | TEXT NOT NULL DEFAULT `'readwrite'` | 权限范围：`readonly` \| `readwrite`。**建令牌时必给，建完不能改**（见 [03-auth.md](./03-auth.md) §1.7.6） |
| `created_at` | INTEGER NOT NULL | |
| `expires_at` | INTEGER NULL | **NULL = 永久有效** |
| `last_used_at` | INTEGER NULL | 最近一次使用；没用过为 NULL |
| `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引：`idx_user_tokens_user (user_id)`。

#### 2.2.5 `system_settings` —— 设置项

| 列 | 类型 | 说明 |
|---|---|---|
| `key` | TEXT PK | 设置项键，如 `logging.level` |
| `value` | TEXT NOT NULL | JSON 编码的值（`bool` / `number` / `string` / `[]string`） |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 **user_id**；NULL = 无操作者 |

#### 2.2.6 `files` —— 文件元数据

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `storage_key` | TEXT NOT NULL | 对象在后端里的键（路径 / object key）。**唯一** |
| `backend` | TEXT NOT NULL | 实际持有字节的后端：`local` \| `db` \| `s3` |
| `filename` | TEXT NOT NULL | 原始文件名 |
| `content_type` | TEXT NOT NULL DEFAULT 'application/octet-stream' | |
| `size_bytes` | INTEGER NOT NULL | |
| `checksum_sha256` | TEXT NOT NULL | 内容摘要，迁移后逐字节校验用 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；上传者记在 `created_by`；用户被删后置 NULL，文件保留 |

唯一约束 `uk_files_storage_key (storage_key)`，索引 `idx_files_created_by (created_by)`。

⚠️ `backend` 列与 `storage.driver` 设置项**不是一回事**：

- `storage.driver` = **当前默认后端**，新文件往哪写
- `files.backend` = **这个文件实际在哪**，读的时候按它走

迁移期间两者会短暂不一致——这正是「读永远按行里的 `backend` 走」的意义：迁移中途也能正常读到旧文件。

#### 2.2.7 `file_contents` —— 数据库后端的字节

| 列 | 类型 | 说明 |
|---|---|---|
| `file_id` | PK → `files(id)` ON DELETE CASCADE | |
| `data` | BLOB NOT NULL | 文件内容 |
| `checksum_sha256` | TEXT NOT NULL | 冗余存一份，校验时不依赖 `files` 行 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

**只有 `backend='db'` 的文件才有这一行**。`local` / `s3` 后端的字节不在库里。

#### 2.2.8 `storage_migration_runs` —— 存储迁移运行记录

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `from_driver` | TEXT NOT NULL | 源后端 |
| `to_driver` | TEXT NOT NULL | 目标后端 |
| `status` | TEXT NOT NULL | `running` \| `done` \| `failed` |
| `total_files` | INTEGER NOT NULL | 本次要迁的文件总数 |
| `migrated_files` | INTEGER NOT NULL DEFAULT 0 | 已复制成功数 |
| `failed_files` | INTEGER NOT NULL DEFAULT 0 | 失败数 |
| `error` | TEXT NOT NULL DEFAULT '' | 第一个失败的原因 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `finished_at` | INTEGER NULL | 结束时刻 |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

#### 2.2.9 `file_migration_staging` —— 迁移暂存

| 列 | 类型 | 说明 |
|---|---|---|
| `file_id` | PK → `files(id)` ON DELETE CASCADE | |
| `run_id` | INTEGER NOT NULL → `storage_migration_runs(id)` ON DELETE CASCADE | |
| `new_storage_key` | TEXT NOT NULL | 目标后端里的新键 |
| `checksum_sha256` | TEXT NOT NULL | 复制时的内容摘要，供阶段 2 复核 |
| `migrated_at` | INTEGER NOT NULL | |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引 `idx_file_migration_staging_run (run_id)`。

这张表让迁移**可断点续跑**：进程重启后按 `run_id` 找到已复制完的文件，继续搬剩下的。
⚠️ 阶段 2 切换完成后，这张表与 `storage_migration_runs` 一起清理——它们是运行期状态，不是长期数据。

#### 2.2.10 `site_icon` —— 站点图标

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK，**固定为 1** | 至多一行；换图标 = 覆盖这一行 |
| `file_id` | INTEGER NOT NULL → `files(id)` ON DELETE CASCADE | 图标文件；**字节在存储后端里** |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

⚠️ **这里只存引用，字节走文件存储服务**：图标与头像（`users.avatar_file_id`）、
普通文件走同一条路——存在哪个后端由 `storage.driver` 决定。
图标因此能被存储迁移（local→s3）带着一起搬，表里不会有第二份字节。

⚠️ **元数据不重复存**：内容类型、字节数、内容摘要都在 `files` 行里
（`content_type` / `size_bytes` / `checksum_sha256`），读图标时从那一行取。

⚠️ **主键不是自增**：`id` 固定为 1（sqlite / postgres 用 `CHECK (id = 1)`，
mysql 用 `TINYINT PRIMARY KEY`），从数据模型上保证「只有一行」。

⚠️ **图标文件被删 = 退回默认图标**：`file_id` 是 `ON DELETE CASCADE`
（管理员在文件页删掉那个文件时，引用自动断开）；
mysql 上没有外键，靠 `store.DeleteFile` 里的显式
`DELETE FROM site_icon WHERE file_id = ?` 保证一致。

⚠️ **mysql 上没有外键**：MySQL 5.7 解析但忽略列定义里的 inline `REFERENCES`，
所以 `created_by` / `updated_by` 的引用断开由 `store.DeleteUserTx` 里的显式
`UPDATE` 保证（与 sqlite / postgres 的 `ON DELETE SET NULL` 行为一致）。

#### 2.2.11 `operation_audits` —— 操作审计事件

记录用户的操作行为（写操作、登录成功/失败、登出），按 `audit.retain_days` 定期清理。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `actor_username` | TEXT NOT NULL DEFAULT '' | 事件发生时的用户名**快照**（登录失败为尝试登录的用户名）；用户被删后仍保留 |
| `actor_display_name` | TEXT NOT NULL DEFAULT '' | 事件发生时的显示名**快照**；登录失败等没有身份时为空串 |
| `method` | TEXT NOT NULL | HTTP 方法：`POST` / `PUT` / `PATCH` / `DELETE` |
| `path` | TEXT NOT NULL | 请求路径（不含查询串） |
| `status_code` | INTEGER NOT NULL | 响应状态码 |
| `client_ip` | TEXT NOT NULL DEFAULT '' | 来源 IP |
| `request_id` | TEXT NOT NULL DEFAULT '' | 请求 ID，可与后端日志对照 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；匿名登录失败为 NULL；用户被删后置 NULL，行保留 |

索引：`idx_operation_audits_created_at (created_at)`、`idx_operation_audits_username (actor_username)`。

⚠️ **只追加不改写**：`updated_at` / `updated_by` 与写入时一致，仅为遵守全表约定。
审计记录写入失败时接口返回 500，不静默丢失审计；保留期清理由后台协程每 24 小时执行一次，
启动时也会先执行一次。

#### 2.2.12 `ops_metric_samples` —— 运行指标采样

记录本进程的资源占用（系统运维页的曲线），按 `ops.metrics_retention_days` 定期清理。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `sampled_at` | INTEGER NOT NULL | 采样时刻（unix 秒） |
| `cpu_percent` | REAL NOT NULL | 进程占用的 CPU 百分比，单核为 100 |
| `mem_bytes` | INTEGER NOT NULL | 进程向操作系统申请的内存总量（字节） |
| `created_at` | INTEGER NOT NULL | 落库时刻 |

索引：`idx_ops_metric_samples_sampled_at (sampled_at)`。

⚠️ 这张表由采集协程写入，**没有操作者**，因此不带 `created_by` / `updated_by`，
也不带 `updated_at`（行只追加，不改写）。

#### 2.2.13 `mail_messages` —— 邮件本体

一封邮件一行，收信（`direction=0`）与发信（`direction=1`）共用这张表。
邮件的**收件状态**不在这里，在 `mail_message_recipients`。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `direction` | INTEGER NOT NULL CHECK(direction IN (0,1)) | 0 = 收信，1 = 发信 |
| `subject` | TEXT NOT NULL DEFAULT '' | 主题（已消毒） |
| `from_name` | TEXT NOT NULL DEFAULT '' | 发件人显示名 |
| `from_address` | TEXT NOT NULL DEFAULT '' | 发件人地址 |
| `reply_to` | TEXT NOT NULL DEFAULT '' | 回复地址 |
| `to_address` | TEXT NOT NULL DEFAULT '[]' | 收件人（JSON 数组） |
| `cc_address` | TEXT NOT NULL DEFAULT '[]' | 抄送（JSON 数组） |
| `bcc_address` | TEXT NOT NULL DEFAULT '[]' | 密送（JSON 数组） |
| `text_body` | TEXT NOT NULL DEFAULT '' | 纯文本正文 |
| `html_body` | TEXT NOT NULL DEFAULT '' | HTML 正文（已消毒） |
| `size_bytes` | INTEGER NOT NULL DEFAULT 0 | 原始报文大小（字节） |
| `message_id` | TEXT NOT NULL DEFAULT '' | RFC 5322 Message-ID |
| `spf_pass` | INTEGER NOT NULL DEFAULT 0 | SPF 校验结果（1 = 通过） |
| `dkim_pass` | INTEGER NOT NULL DEFAULT 0 | DKIM 校验结果（1 = 通过） |
| `delivery_error` | TEXT NOT NULL DEFAULT '' | 外发失败原因；空串 = 没有失败 |
| `received_at` | INTEGER NOT NULL DEFAULT 0 | 收信时间（unix 秒） |
| `sent_at` | INTEGER NOT NULL DEFAULT 0 | 发信时间（unix 秒） |
| `recalled_at` | INTEGER NOT NULL DEFAULT 0 | 撤回时间（unix 秒），0 = 未撤回 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |
| `created_by` / `updated_by` | INTEGER NULL → `users(id)` ON DELETE SET NULL | 操作者 user_id；NULL = 无操作者 |

索引：`idx_mail_messages_created_at (created_at)`。

⚠️ `bcc_address` 存的是**发件人自己**的密送名单：收件人侧的记录里不写密送地址，
免得收件人看见别人的密送名单。

#### 2.2.14 `mail_message_recipients` —— 收件关联

一封邮件对多个收件人各一行。**收件状态全在这张表**：文件夹、已读、删除/垃圾标记。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `message_id` | INTEGER NOT NULL → `mail_messages(id)` ON DELETE CASCADE | 邮件 ID |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | 收件人（平台用户 ID） |
| `folder` | TEXT NOT NULL DEFAULT 'inbox' | 所在文件夹：`inbox` / `sent` / `deleted` / `junk`，或自定义文件夹 ID 的十进制字符串 |
| `is_read` | INTEGER NOT NULL DEFAULT 0 | 1 = 已读 |
| `status` | INTEGER NOT NULL DEFAULT 0 | 0 正常、1 已删除、2 垃圾 |
| `created_at` | INTEGER NOT NULL | 关联创建时间（unix 秒） |

约束：`UNIQUE (message_id, user_id)`——同一封邮件对同一用户只有一条关联。
索引：`idx_mail_message_recipients_user_folder (user_id, folder)`。

⚠️ **这条唯一约束要求投递前按用户去重**：同一地址重复出现在收件人清单里，
或同时出现在 To 与 Cc，只能生成一条关联行。收信与写信两条路径都做这个去重。

⚠️ 这张表**没有 `updated_at`**：关联行建立后只改状态字段（文件夹 / 已读 / status），
不改内容；也**没有操作者列**。

#### 2.2.15 `mail_attachments` —— 附件引用

只存文件存储服务里的文件引用，**字节不在邮件库里**。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `message_id` | INTEGER NOT NULL → `mail_messages(id)` ON DELETE CASCADE | 所属邮件 ID |
| `file_id` | INTEGER NOT NULL → `files(id)` ON DELETE CASCADE | 文件存储服务里的文件 ID |
| `filename` | TEXT NOT NULL DEFAULT '' | 原始文件名 |
| `content_type` | TEXT NOT NULL DEFAULT '' | MIME 类型 |
| `size_bytes` | INTEGER NOT NULL DEFAULT 0 | 大小（字节） |
| `created_at` | INTEGER NOT NULL | 创建时间（unix 秒） |

索引：`idx_mail_attachments_message (message_id)`。

⚠️ 这张表**没有 `updated_at`**，也**没有操作者列**。

#### 2.2.16 `mail_folders` —— 自定义文件夹

系统文件夹（`inbox` / `sent` / `deleted` / `junk` / `ads`）不用这张表——
它们的 ID 是固定字符串。删掉自定义文件夹不影响邮件本身。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | 归属用户 ID |
| `name` | TEXT NOT NULL | 文件夹名 |
| `parent_id` | INTEGER NOT NULL DEFAULT 0 | 父文件夹 ID；0 = 顶层 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |

索引：`idx_mail_folders_user (user_id)`。

⚠️ **同名判定按大小写不敏感**（`Foo` 与 `foo` 算重名），判定在存储层一处做完，
Web 端与 IMAP 的 `CREATE` / `RENAME` 共用同一份结果。
表上**没有唯一约束**：不同方言的字符串排序规则不同（MySQL 默认不区分大小写，
SQLite / Postgres 区分），靠数据库唯一索引表达「大小写不敏感的唯一」不可移植，
改由应用层折叠比较保证三种后端行为一致。

⚠️ 这张表**没有操作者列**。

#### 2.2.17 `mail_rules` —— 收信规则

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | 归属用户 ID |
| `name` | TEXT NOT NULL | 规则名 |
| `priority` | INTEGER NOT NULL DEFAULT 0 | 数值大者先执行 |
| `enabled` | INTEGER NOT NULL DEFAULT 1 | 是否启用 |
| `conditions` | TEXT NOT NULL | 条件 JSON 数组（形状见 [05-mail.md](./05-mail.md) §6.5） |
| `actions` | TEXT NOT NULL | 动作 JSON 数组 |
| `forward_fail_count` | INTEGER NOT NULL DEFAULT 0 | 转发失败次数，成功转发一次即清零 |
| `forward_last_error` | TEXT NOT NULL DEFAULT '' | 最近一次转发失败原因 |
| `forward_last_error_at` | INTEGER NOT NULL DEFAULT 0 | 最近一次转发失败时间（unix 秒） |
| `created_at` / `updated_at` | INTEGER NOT NULL | |

索引：`idx_mail_rules_user (user_id)`。

⚠️ 这张表**没有操作者列**。

#### 2.2.18 `mail_reject_rules` —— 全局拒收规则

管理员维护的**实例级**规则，所有用户共用。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `kind` | TEXT NOT NULL CHECK(kind IN ('domain','email','ip')) | 规则类型 |
| `value` | TEXT NOT NULL | 取值：域名 / 邮箱 / IP / CIDR |
| `note` | TEXT NOT NULL DEFAULT '' | 备注 |
| `enabled` | INTEGER NOT NULL DEFAULT 1 | 是否启用 |
| `created_by` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | 操作者用户 ID |
| `created_at` / `updated_at` | INTEGER NOT NULL | |

约束：`UNIQUE (kind, value)`——同类型同取值不重复建。

⚠️ 这张表**只有 `created_by` 没有 `updated_by`**：全局规则建完不改。

#### 2.2.19 `mail_user_reject_rules` —— 个人拒收规则

每个用户自己的拒收规则，与全局规则并行生效。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | PK | |
| `user_id` | INTEGER NOT NULL → `users(id)` ON DELETE CASCADE | 归属用户 ID |
| `kind` | TEXT NOT NULL CHECK(kind IN ('domain','email','ip')) | 规则类型 |
| `value` | TEXT NOT NULL | 取值：域名 / 邮箱 / IP / CIDR |
| `note` | TEXT NOT NULL DEFAULT '' | 备注 |
| `enabled` | INTEGER NOT NULL DEFAULT 1 | 是否启用 |
| `created_at` / `updated_at` | INTEGER NOT NULL | |

约束：`UNIQUE (user_id, kind, value)`——同一用户的同类型同取值不重复建；
不同用户可以各自建相同取值。

⚠️ 这张表**没有操作者列**。

### 2.3 种子数据
迁移 `0001_init.sql` 之后插入两个内置角色：

| key | name | builtin |
|---|---|---|
| `admin` | 系统管理员 | 1 |
| `user` | 普通用户 | 1 |

`admin` 的权限范围：用户管理、角色管理、系统设置写入、存储迁移、删除任何人的文件。
`user` 的权限范围：登录、自己的令牌、自己的文件、改自己的口令。

**角色是数据不是代码**——`user_roles` 关联表让「一个用户多个角色」成立，
上层业务项目可以在此之上再加角色，不需要改基座。

### 2.4 三方言差异

| | sqlite | postgres | mysql |
|---|---|---|---|
| 占位符 | `?` | `$1 $2` | `?` |
| 自增主键 | `INTEGER PRIMARY KEY AUTOINCREMENT` | `BIGSERIAL PRIMARY KEY` | `BIGINT AUTO_INCREMENT PRIMARY KEY` |
| 插入取 id | `RETURNING id` | `RETURNING id` | `LastInsertId()` |
| upsert | `ON CONFLICT (…) DO UPDATE` | `ON CONFLICT (…) DO UPDATE` | `ON DUPLICATE KEY UPDATE` |
| TEXT 主键 | OK | OK | **必须 VARCHAR(191)** |
| BLOB | `BLOB` | `BYTEA` | `LONGBLOB` |
| 布尔 | `INTEGER` 0/1 | `BOOLEAN` | `TINYINT` 0/1 |

#### 2.4.1 占位符重绑

`sql.Tx` **不会**自动 Rebind——PostgreSQL 需要 `$1` 形式的占位符，裸 `?` 会直接语法报错。
所以基座里**一律用 `store.Tx` 而不是裸 `*sql.Tx`**。

`Dialect.Rebind` 在改写时**跳过字符串字面量里的问号**，否则 `LIKE '%?%'` 会被改坏。

跳过范围必须包含**注释**与**转义**，否则占位符编号会错位——错位不是报错，
是**实参绑到错误的位置**（静默的数据错误）：

- `--` 行注释与 `/* */` 块注释里的 `?` 不是占位符，不能占用编号；
- 字符串字面量里的 `\'`（反斜杠转义）不结束字面量——否则后面的 `?`
  会被误判成占位符；
- `''`（SQL 标准的引号加倍）表示一个字面量里的单引号，不结束字面量。

⚠️ **`Rebind` 只支持「整条查询都用 `?`」的写法**。混用显式 `$N` 会静默换列：
postgres 按**编号**绑定实参（`$1` = 第 1 个实参），而 `Rebind` 给 `?` 编号时只看自己数出来的 `?`，
**不会**重编已经存在的 `$N`——`SELECT ? AS a, $1 AS b` 会被改成 `SELECT $2 AS a, $1 AS b`，
两列的值对调。基座的 SQL 一律用 `?`。

⚠️ 反斜杠是不是转义符**按方言而异**（实测）：

| | 普通 `'...'` 里 `\` | `E'...'` 前缀 | `--` 行注释 | `/* */` 块注释 | `$$` 美元引号 |
|---|---|---|---|---|---|
| postgres | **普通字符**（`standard_conforming_strings=on`） | 启用转义 | 总是注释 | 支持，可嵌套 | 支持 |
| mysql | **转义符** | 无此语法 | 需后接空白或行尾 | 不支持 | 无 |
| sqlite | 普通字符 | 无此语法 | 到行尾 | 不支持 | 无 |

把 mysql 的规则用到 postgres 上会**静默改写字面量内容**（`'a\'` 在 postgres 里是 `a\`，
反斜杠不是转义），并让占位符编号错位——实参绑到错误的位置，不报错。

#### 2.4.2 三个方言坑

**TEXT/BLOB 列不能做主键**：

```
Error 1170 (42000): BLOB/TEXT column 'version' used in key specification without a key length
```

所以 `schema_migrations.version` 在 MySQL 下用 `VARCHAR(191)`——utf8mb4 下 191 字符 = 764 字节，
在 InnoDB 索引前缀上限里装得下。sqlite / postgres 保持 `TEXT`。

**TEXT/BLOB 列不能带 DEFAULT**：

```
Error 1101 (42000): BLOB, TEXT, GEOMETRY or JSON column 'x' can't have a default value
```

MySQL 5.7 只对**空串**默认值放行，且放行的方式是**静默丢弃**——
`SHOW CREATE TABLE` 里看不到那个 DEFAULT，表和脚本对不上；
严格模式（`STRICT_TRANS_TABLES`，生产环境默认值）下空串默认值同样报 Error 1101。
非空字面量默认值（如 `DEFAULT 'local'`）在**任何**模式下都直接报错。

所以 MySQL 下凡是**带 DEFAULT** 或**被唯一键 / 主键约束**的列，一律 `VARCHAR(191)`。

**pgx 驱动不实现 `LastInsertId`**：

```
LastInsertId is not supported by this driver
```

调用它会返回错误——行插进去了、调用方却拿到错误。表现是「创建用户接口报 500，但用户其实已经建好了」。
所以 postgres 与 sqlite 走 `RETURNING id`，MySQL 走驱动的 `LastInsertId`。

#### 2.4.3 SQLite 单写者

SQLite 只能单写者：多连接会随机 `SQLITE_BUSY`，且 `busy_timeout` 对写锁竞争不生效。
所以 sqlite 方言下连接池强制 `maxOpen=1, maxIdle=1`（该强制优先于 `database.max_*_conns` 设置项）。

### 2.5 迁移机制

- 迁移文件是**按方言分目录**的 `.sql`，`go:embed` 进二进制。
- 文件名 `NNNN_描述.sql`，按名字**字典序**排序执行。
- 已执行的版本、当时的脚本内容校验和记在 `schema_migrations(version, applied_at, checksum)` 表里。
- **每个文件只应用一次**。已应用的文件内容不许再改：校验和与账本里记的不一致 → 直接报错，
  要求重建数据库。校验和按**替换前缀前的原始脚本**计算，所以改 `database.table_prefix`
  不会让既有迁移记录的校验和发生变化。

  为什么不靠重跑补齐：重跑只对 `CREATE TABLE IF NOT EXISTS` 生效——
  给既有表加列、改类型这类变更永远补不上，而校验和已经被更新成新值，
  结构漂移就此被静默吞掉：实例照常启动，写接口却在报「no such column」。
  校验和在这里的作用是**把「已应用的文件被改过」变成显式错误**，而不是自动修复。

- 迁移语句必须**幂等**（MySQL 无事务性 DDL，失败重跑要安全）：建表一律 `CREATE TABLE IF NOT EXISTS`，
  插入内置角色一律 `INSERT OR IGNORE` / `ON CONFLICT DO NOTHING` / `INSERT IGNORE`。
  其它语句报「已存在」是真问题（表重复、索引重复），必须暴露出来。

- 执行 SQL 时统一替换表名（与占位符 `?` 改写同一套词法边界，见 `store.renderSQL`）；
  文件内容与逻辑表名保持不变。

- 执行迁移失败时**不会**记版本号，所以下次启动会重跑这一条。

### 2.6 迁移文件清单

每个方言目录只有一个文件 `0001_init.sql`，承载**当前完整表结构**（平台表 + 邮件服务表）。

| 版本 | 内容 |
|---|---|
| `0001_init.sql` | `users` / `roles` / `user_roles` / `user_tokens` / `system_settings` / `files` / `file_contents` / `storage_migration_runs` / `file_migration_staging` / `site_icon` / `operation_audits` / `ops_metric_samples` / `mail_messages` / `mail_message_recipients` / `mail_attachments` / `mail_folders` / `mail_rules` / `mail_reject_rules` / `mail_user_reject_rules`；平台表都带 `created_at` / `updated_at` 与 `created_by` / `updated_by`（例外与邮件表的差异见 §2.1 与 §2.2.13–§2.2.19）；插入两个内置角色 |

`schema_migrations` 表由**迁移执行器自己**建（见 §2.5），不写在 `.sql` 文件里——
它是执行器的账本，不是业务表。锚点表 `lc_meta` 同样由执行器建（固定不带前缀），
记录实际使用的表前缀；配置前缀与记录不符时拒绝启动。

当前每个方言目录只有一个文件 `0001_init.sql`——它是**完整表结构**，不是「第一版」。
表结构变更直接改这个文件，三方言各改各的；改完要求使用者**重建数据库**重新部署。
已经跑过旧版迁移的库不会自动改结构：`schema_migrations` 记着旧文件名与旧校验和，
新版本启动会因校验和不一致直接报错（见 §2.5），这是有意的——不静默吞掉结构漂移。

### 2.7 表与字段的中文注释

三方言的注释落地方式**不一样**，但语义一致——同一张表、同一列在三个库里的说明是同一句话：

| 方言 | 落地方式 | 怎么看到 |
|---|---|---|
| postgres | `COMMENT ON TABLE / COLUMN` 语句 | `psql \d+ 表名` 的 Description 列 |
| mysql | 列定义内 `COMMENT '…'` + 建表末尾 `COMMENT='…'` | `SHOW FULL COLUMNS FROM 表名`、`SHOW TABLE STATUS` |
| sqlite | **不支持**，只以 `--` 行尾注释写在 `.sql` 文件里 | 看 `0001_init.sql` 源文件 |

⚠️ **mysql 的列定义里 `COMMENT` 必须在 `CHECK` 之前**：
`COLUMN ... CHECK(...) COMMENT '…'` 是语法错误（Error 1064），写成 `COLUMN ... COMMENT '…' CHECK(...)` 才通。

---

## 3. 文件存储

### 3.1 定位

基座提供**通用文件存储服务**：三种后端、一套接口、一个 HTTP API。
上层业务项目（镜像仓的 blob、AI 平台的文件、报表附件……）直接用它，不必各写一套。

```
service/file/  ──►  storage.Storage（接口）
                       ├─ local.Local   本地文件系统
                       ├─ db.DB         数据库 BLOB
                       └─ s3.S3         S3 兼容对象存储
```

### 3.2 接口

```go
// Storage 是文件存储的统一抽象。
type Storage interface {
    // Driver 返回后端名（local | db | s3）。
    Driver() string

    // Put 写入对象，返回内容摘要。
    Put(ctx context.Context, key string, r io.Reader, size int64, meta PutMeta) (sha256hex string, err error)

    // Get 打开对象读取。
    Get(ctx context.Context, key string) (io.ReadCloser, error)

    // Delete 删除对象。
    Delete(ctx context.Context, key string) error

    // Stat 返回对象元信息（大小、摘要）。
    Stat(ctx context.Context, key string) (ObjectInfo, error)

    // List 列出对象前缀下的键。
    //
    // ⚠️ 回调式，不是返回切片：后端可能有几百万个对象，
    // 返回切片 = 全部攒进内存。回调返回错误就停止遍历并把错误返回。
    List(ctx context.Context, prefix string, fn func(key string) error) error

    // Close 释放资源。
    Close() error
}

// PutMeta 是写入对象时附带的上下文。
//
// ⚠️ FileID 只在 db 后端有意义（file_contents.file_id 是主键），
// local / s3 后端忽略它——但签名统一，免得"换个后端要改调用方签名"
// 这种坑留到运行期才炸。
type PutMeta struct {
    FileID int64

    // ActorID 是操作者（只对 db 后端有意义：db 后端用它写 file_contents 的操作者列）。
    ActorID *int64

    // SkipMetadata 为真时**只写字节，不更新 files 行**的
    // size_bytes / checksum_sha256。
    //
    // ⚠️ 只有迁移阶段 1 用它：阶段 1 失败时 `files` 表必须**完全不动**
    // （§3.5.3），而阶段 1 又必须先把字节写进目标做校验。
    //
    // ⚠️ 正常上传路径**必须**留 false —— 内容与元数据在**同一个事务**里写
    // （内容写成功而元数据没更新，读出来的 size_bytes 就是错的）。
    SkipMetadata bool
}
```

**元数据不进后端**——文件名、内容类型、大小、摘要、属主都在 `files` 表里
（表名可带 `database.table_prefix` 前缀，见 §2.2）。
后端只管字节。这样换后端时元数据跟着数据库走，不丢。

### 3.3 三个后端

#### 3.3.1 `local` —— 本地文件系统

```
根目录（storage.local.root，默认 /data/files）
└── <yyyy>/<mm>/<dd>/<hex>
```

- 对象键**由服务生成**，不用原始文件名——原始文件名可能含 `/`、`..`、控制字符，
  直接拼路径就是路径穿越。
- 后端**自己再校验一遍**键：不含 `..` 段、不以 `/` 开头、拼出来的路径不得逃出根目录。
  键会进数据库（`files.storage_key`），只靠"生成它的代码守规矩"是不够的。
- ⚠️ **键校验挡不住符号链接**：根目录里若有一个指向外部的符号链接目录，
  拼出来的路径**词法上**仍在根目录之下，**OS 解析符号链接后落在根目录之外**。
  ⇒ 落盘路径必须**逐段解析**：从根目录往下检查每一段是不是符号链接，
  是就拒绝（对象本身是符号链接同样拒绝）。
  这条**在后端内部**做，不靠调用方守规矩——调用方只能提供键，提供不了目录。
- 写入走**临时文件 + `fsync` + 原子 rename**（`internal/fsatomic`），
  避免进程崩在写一半时留下半个文件。
- 目录权限 `0755`，文件 `0644`。

#### 3.3.2 `db` —— 数据库

- 字节存 `file_contents(file_id, data, checksum_sha256)`。
- `file_contents.file_id` 是 `files.id` 的外键，`ON DELETE CASCADE`——
  删 `files` 行时字节自动清掉，不会留孤儿。
- 适合小文件（几 MB 以内）与「文件量不大但要求事务一致」的部署。

⚠️ **大文件不要用 db 后端**：它会让数据库膨胀到难以备份与迁移。
基座不设硬上限（上限由部署方自己判断），但设置页对该后端给提示。

#### 3.3.3 `s3` —— 对象存储

S3 兼容：MinIO / 阿里云 OSS / 腾讯云 COS / AWS S3 / Cloudflare R2。

```jsonc
{
  "endpoint": "https://minio.example.com",
  "region": "us-east-1",
  "bucket": "lc-mail-files",
  "path_style": true,       // MinIO 必须 true；S3 通常 false
  "access_key": "",         // 留空 = 走环境变量 LC_S3_ACCESS_KEY
  "secret_key": ""          // 留空 = 走环境变量 LC_S3_SECRET_KEY
}
```

- `secure` 由 endpoint 的 scheme 推导（`https` → true），**不单独配**——
  让用户再填一次就是两处可能打架的配置。
- 对象键 `<yyyy>/<mm>/<dd>/<hex>`，不带扩展名。

### 3.4 HTTP API

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/files` | **管理员** | 上传（multipart，字段名 `file`） |
| `GET /api/v1/files` | **管理员** | 列表（分页） |
| `GET /api/v1/files/{id}` | **管理员** | 元信息 |
| `GET /api/v1/files/{id}/content` | **管理员** | 下载 |
| `DELETE /api/v1/files/{id}` | **管理员** | 删除 |

#### 3.4.1 权限细节

- **文件是管理员的功能**：上传 / 下载 / 列表 / 删除一律要 `admin` 角色。
  普通用户看不到文件入口，接口也直接 403。
- ⚠️ **头像不走这条链路**：头像有自己的端点
  （`POST /api/v1/auth/avatar`、`GET /api/v1/users/{id}/avatar`），
  登录即可，与文件管理无关。
- 上层项目要给普通用户开文件能力时，在自己的 service 层加——
  基座这边不预留「登录即可」的开关。

#### 3.4.2 上传

```
POST /api/v1/files
Content-Type: multipart/form-data

file=<二进制>
```

响应 `201`：

```jsonc
{
  "id": 12,
  "filename": "report.pdf",
  "content_type": "application/pdf",
  "size_bytes": 204800,
  "checksum_sha256": "9f86d0…",
  "backend": "local",
  "created_at": 1795835000,
  "updated_at": 1795835000,
  "created_by": 1,
  "created_by_name": "",
  "updated_by": 1,
  "updated_by_name": ""
}
```

⚠️ 上传响应是 `*domain.File` 的完整 JSON（含四个操作者字段与 `updated_at`）；
`storage_key` 带 `json:"-"`，**永不出 API**。

⚠️ **`created_by_name` / `updated_by_name` 在上传响应里恒为空串**：上传路径直接返回
内存里的行，只有读路径（`GET /api/v1/files` 列表与详情）才 JOIN `users` 带出用户名。
字段集合与 [04-api.md](./04-api.md) §8.1 的列表项一致，**只有这两个取值不同**。

#### 3.4.3 下载

`GET /api/v1/files/{id}/content` 直接返回字节流，
`Content-Disposition: attachment; filename*=UTF-8''<pct-encoded>`（RFC 5987，支持中文名）。

#### 3.4.4 存储键的生成

对象键**永远由服务端生成**（16 字节随机数 hex + 日期分片，形如 `<yyyy>/<mm>/<dd>/<hex>`），
用户提供的文件名只作为**元数据**存在 `files.filename`。
下载时用它作 `Content-Disposition`，不影响存储路径。

#### 3.4.5 重复文件不重复落盘

上传时先算内容的 SHA-256 摘要，再按「上传者 + 文件名 + 内容类型 + 摘要」查有没有现成的 `files` 行。
命中就**复用那一行**：不写字节、不建新行，接口返回的还是原来那个文件的 id。
没命中才建行落盘。

- 复用按**上传者**分界：文件行的属主就是上传者，跨用户复用会让属主与权限判定说不清。
- 复用范围含**文件名与内容类型**：只有同名同类型才算「同一份文件」，
  否则下载时 `Content-Disposition` 里的名字与上传方给的名字会对不上。
- 内容流必须**可回退**（`io.ReadSeeker`）：摘要要读一遍，落盘要再读一遍。
- 头像与站点图标是「上传即替换」：复用命中的往往就是当前引用着的那一行，
  换引用失败时不能把它删掉——删了会留下指向已删文件的 id。

### 3.5 换后端与迁移工具

⚠️ 与镜像仓不同：镜像仓的 blob 存储是**锁定不可改**的（改配置会让已存在的 blob 失联）。
基座允许换后端，代价是**必须把旧文件搬过去**——所以配套一个迁移工具。

#### 3.5.1 两个概念必须分清

| | 含义 |
|---|---|
| `storage.driver` 设置项 | **当前默认后端**，新文件往哪写 |
| `files.backend` 列 | **这个文件实际在哪**，读的时候按它走 |

迁移期间两者会短暂不一致。这正是「读永远按行里的 `backend` 走」的意义：
迁移中途也能正常读到旧文件，不存在「一半文件读不到」的窗口。

#### 3.5.2 迁移端点

```
POST /api/v1/admin/storage/migrate
{
  "target_driver": "s3",
  "s3": {
    "endpoint": "https://…", "region": "…", "bucket": "…", "path_style": true,
    "access_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" },
    "secret_key_envelope": { "kid": "…", "epk": "…", "nonce": "…", "ct": "…" }
  }
}
```

S3 两把钥匙**只收加密信封**（协议与登录口令同一套，见 [03-auth.md](./03-auth.md) §1.5.1），
明文 `access_key` / `secret_key` 出现在请求里直接 `400 invalid_request`。
绑定标识固定为 `storage-migrate:storage.s3.access_key` 与
`storage-migrate:storage.s3.secret_key`（前后端逐字一致）。
两个信封要么都给、要么都不给（都不给 = 走环境变量 / 实例角色）；只给一个 `400 invalid_request`。

迁到 `local` 时界面上的根目录预填 `GET /api/v1/admin/storage/status` 的 `local_root`：
默认根目录是 `<dataDir>/files`，跟着 `LC_DATA_DIR` 走，前端自己算不出来。
当前后端已是 `local` 时迁移没有意义（目标与当前相同会被拒），预填只在从 `s3` / `db` 迁回 `local` 时用得上。

迁到 `s3` 前先测连通性：

```
POST /api/v1/admin/storage/test-target
{ "target_driver": "s3", "s3": { …同 migrate 的 s3 段… } }
```

后端往目标桶里写一个测试对象→读回→删掉。迁移界面要求先测通才放行发起迁移；
参数一改，上一次测试结果就作数（测的是另一组地址与凭据）。
探测失败按错误码分开：`storage_s3_unreachable`（连不上）与 `storage_s3_auth_failed`（钥匙不对），
两者处置方式不同，不能笼统报「迁移失败」。
参数没填全（缺 endpoint 或 bucket、只给一把钥匙）回 `400 invalid_request`。
只有 `s3` 需要这一步：`local` 与 `db` 迁不上去会在第一个文件上直接失败，原因已经清楚。

**两阶段**，顺序不能反：

```
阶段 1（复制，逐个文件）
  在 storage_migration_runs 建一行（status=running，总数=files 表行数）
  按 file_migration_staging 已有的记录跳过（断点续跑）
  遍历 files 表每一行
    ├─ 按行里的 backend 打开源后端，读出字节
    ├─ 算 sha256，与行里的 checksum_sha256 比对
    │   └─ 不一致 → 立即中止（源数据已损坏，不能拿它当迁移源）
    ├─ 写入目标后端（新对象键）
    ├─ 读回目标后端，重新算 sha256
    │   └─ 不一致 → 立即中止（目标写入有问题）
    └─ 写入 file_migration_staging（file_id, run_id, new_storage_key, checksum）

阶段 2（切换，一个数据库事务）
  BEGIN
    UPDATE files SET backend = <target>, storage_key = staging.new_storage_key
      WHERE id IN (SELECT file_id FROM file_migration_staging WHERE run_id = ?)
    UPDATE system_settings SET value = <target_driver> WHERE key = 'storage.driver'
  COMMIT
  UPDATE storage_migration_runs SET status='done', finished_at=? WHERE id = ?
  DELETE FROM file_migration_staging WHERE run_id = ?
```

阶段 2 的两条 UPDATE 必须在**同一个事务**里：切了一半的状态（设置说 s3、行还指着 local）会让
读路径去错误的后端找文件。

提交后还要把当前生效配置同步写回 `application.yaml`（凭据仍按密文落盘，写前自动备份）：
否则表里已经切了后端，配置文件却还指着旧后端，运维看配置或重启前核对都会被误导。
写配置文件失败要返回错误，不能报迁移成功却留下旧配置。

运行记录与暂存的清理在**提交之后**做：它们只是"这次迁移结束了"的记账，不参与那个危险。
放进事务里的话，记账失败就要把已经切好的后端一起回滚——数据没坏，却白搬一遍。

#### 3.5.3 失败处理

- 阶段 1 失败 → **中止**，`files` 表与 `storage.driver` **完全不动**，
  已复制的对象留在目标后端（孤儿，下次迁移会覆盖同键）。
  `storage_migration_runs.status='failed'`，`error` 记第一个失败的文件 id 与原因。
- 阶段 2 失败 → 事务回滚，两处都不动。
- **绝不**在复制过程中就把 `storage.driver` 切过去。

#### 3.5.4 清理旧对象

迁移成功后，旧后端里的对象**不自动删**——删操作不可逆，且旧后端可能还有别的用途。
提供独立的清理端点：

```
POST /api/v1/admin/storage/purge-orphans
```

它扫描**所有已配置后端**（`local`、`db`，以及配了 bucket 的 `s3`）里
**不再被 `files` 表引用**的对象并删除，返回删除清单。

⚠️ **「孤儿」的判定分两种后端，两种不是同一个东西**：

| 后端 | 孤儿判定 | 为什么 |
|---|---|---|
| local / s3（**键式**） | 对象的**键**已不在 `files.storage_key` 里 | 迁移阶段 2 已经把 `files` 行的 `storage_key` 换成新键 → 旧后端里的旧键不再被引用 → 是孤儿 |
| db（**file_id 式**） | `file_contents` 行对应的 `files` 行没了（文件被删），**或**那一行的 `backend` 已经指向别的后端 | db 后端按 `file_id` 持有字节（`file_contents.file_id` 是主键），迁移后 `files.backend` 指向新后端 → 这一行字节不再被 db 后端持有 → 是孤儿 |

⚠️ **键式与 db 的差别不是措辞问题**：
- 键式后端的对象**没有**元数据行，它的身份**就是键** → 键不在表里 = 没人引用它。
- db 后端的字节**有**元数据行（`files`），只是**持有的后端**换了 →
  那一行 `files` 还在，但 db 不再持有它了。
  ⇒ 删的是 `file_contents` 里的**字节**，**不是** `files` 行。

⚠️ 无论哪种后端，**都不删任何仍被 `files` 表引用的对象**。
迁移到别的后端后，`files.backend` 已经指向新后端，`file_contents` 的旧行成了孤儿——
清理端点删掉它们。

#### 3.5.5 备份配置调整页的「迁移数据」

§3.5.2 的迁移工具是**换后端**：复制对象，然后把 `files` 行的键换掉、把默认后端切过去。
备份配置调整页的「迁移数据」是**另一回事**：它不换后端、不动 `files` 表，
只是把文件对象按**同一个键**复制一份到备份配置指向的那个存储里。

| | 换后端（§3.5.2） | 迁移数据（§3.5.5） |
|---|---|---|
| 目标 | 任意后端 | 备份配置里写好的那个 |
| `files` 表 | 换成新键 | **完全不动** |
| `storage.driver` | 切过去 | **不动** |
| 用途 | 把文件搬到新后端 | 回滚到新备份配置后，实例读得到这些文件 |

复制前核对源摘要，写完读回重算摘要：两处对不上就报错。
存储后端是 `db` 时没有独立对象可复制（字节在数据库里，随数据库迁移一起搬）。

端点与字段见 [04-api.md](./04-api.md) §10.7。

### 3.6 存储连通性探测

setup 阶段的「测试连接」：

| 后端 | 测什么 |
|---|---|
| `local` | 根目录存在且**可写**（写一个临时文件再删） |
| `db` | 建一行临时 `files` 记录（拿到 `file_id`）→ 写入 `file_contents` → 读回 → 删掉该行 |
| `s3` | 写一个临时对象 → 读回 → 删掉（桶不存在时写入必然失败，测的仍是「这个后端能不能用」） |

### 3.7 完整性

- 每个文件都存 `checksum_sha256`（内容摘要）。
- **下载时不做摘要校验**——每次下载都算 SHA-256 会把带宽吃光。
  摘要在**迁移时**逐个校验（§3.5.2），那是一次性的、必须准确的时刻。
- 摘要用途：迁移校验、去重判断、给上层项目做「内容是否变化」的判断。

---

## 4. 系统设置

### 4.1 模型

设置项由 `service/settings.AllSettingDefs()` 里的 **`SettingDef` 注册表**定义，这是**唯一真源**——
新增设置项只改这一处。前端与文档都是它的投影。

#### 4.1.1 设置项定义

```go
type SettingDef struct {
    Key         string   // "logging.level"
    Type        string   // bool | int | string | duration | strings
    Default     any
    YAMLPath    []string // 配置文件里的路径，如 ["logging","level"]
    Tier        Tier     // T0 热生效 | T1 需重启
    Editable    bool     // false = 只读
    Min, Max    *int64
    Enum        []string
    MaxItems    int
    Secret      bool     // 密文项：落盘加密，API 响应不给值
    Description string
    Hint        string   // "为什么现在动不了"
}
```

#### 4.1.2 生效级别

| 级别 | 含义 |
|---|---|
| **T0** | **热生效**——改完立即影响运行期行为，不需要重启 |
| **T1** | 需要重启实例才生效（设置页会标「待重启」） |

基座里的设置项绝大多数是 T0。
真 T1 的是只在启动期读一次的那几项：`server.read_header_timeout_seconds` /
`server.idle_timeout_seconds`（要写进 `http.Server` 结构体字段，运行期改字段有数据竞争）、
`logging.*`（日志器在启动时构造一次，运行期不重建写入器）、
`cache.local.max_entries`（进程内缓存在启动时按上限构造，运行期不重建）。
**不许谎标 T0**：页面标了「立即生效」而行为没变，比不提供这项更糟。

#### 4.1.3 四层优先级

```
环境变量  >  system_settings 表  >  /data/config/application.yaml  >  代码内置默认值
```

**运行时读的是内存快照**，不读表也不读文件。
设置页改动 → 写表 → 重建设置快照 → 立即生效。

⚠️ `system_settings.value` 存的是 **JSON 编码**的字符串。
读出来是 `any`：字符串 / 布尔 / 数组照旧，**数字是 `json.Number` 不是 `float64`**
（`json.Decoder` + `UseNumber()`，免得大整数被转成 `float64` 丢精度）。
⚠️ 所以消费方**不能**直接 `v.(float64)`——会 panic。
按 `SettingDef.Type` 声明的类型转（`json.Number` → `int64` / `float64`），
类型由设置项定义说了算，仓储层只管存取、不猜类型。

⚠️ **`LC_DATA_DIR` 的「整体重定位」只作用于代码内置默认值**：
默认路径是 `/data/...`，设了 `LC_DATA_DIR=/opt/lc` 时这些**默认值**跟着走，
但 **YAML / env 里显式写下的路径保持原样**——env 优先级最高，
被重定位改写等于「配了等于没配」。

#### 4.1.4 env 钉死

被环境变量固定的设置项，在设置页和初始化向导里都是**只读**的，
并在 `SettingView.env_var` 里给出钉死它的变量名。

⚠️ 口径必须一致：设置页与向导用**同一份** `envOverrides` 映射（`config.EnvVarFor`）。
两处各写一份必然漂移——漏改一处，设置页就不再显示「这项被 env 钉死」，
改设置还会绕过 env 覆盖（env 优先级最高，改了也不生效）。

⚠️ **`LC_` 是保留前缀**：未在 `envOverrides` 表里的 `LC_` 开头环境变量一律**报错**，
不静默忽略。写错变量名（`LC_LOGGING_LEVL`）如果被忽略，就是「配了等于没配，没人看得出来」。

### 4.2 设置项清单

下表是 `make check-settings-keys` 校验的**三方清单之一**。
新增/删除设置项必须同步：后端 `settings_defs.go`、前端 `SettingsView.vue` 的 `GROUPS`、本表。

| Key | 类型 | 默认值 | 级别 | 可编辑 | 环境变量 | 说明 |
|---|---|---|---|---|---|---|
| `core.system_title` | string | `lc-mail` | T0 | 是 | `LC_SYSTEM_TITLE` | 界面上显示的系统标题（顶栏品牌、浏览器标签页标题）。**非空** |
| `core.public_url` | string | `http://localhost:8082` | T0 | 是 | `LC_PUBLIC_URL` | 外部访问根 URL |
| `core.jwt_ttl_seconds` | int | `21600` | T0 | 是 | `LC_JWT_TTL_SECONDS` | Web 会话 JWT 有效期（秒，默认 6 小时）。范围 300..2592000 |
| `core.jwt_renew_threshold_seconds` | int | `1800` | T0 | 是 | `LC_JWT_RENEW_THRESHOLD_SECONDS` | JWT 剩余有效期低于该值（秒，默认 30 分钟）时，任意请求都会触发续签。必须小于 JWT 有效期 |
| `core.session_cookie_secure` | string | `auto` | T0 | 是 | `LC_SESSION_COOKIE_SECURE` | Cookie 的 Secure 属性。`auto`\|`true`\|`false` |
| `core.user_token_ttl_seconds` | int | `2592000` | T0 | 是 | `LC_USER_TOKEN_TTL_SECONDS` | 用户令牌的**默认**有效期（秒，默认 30 天）。范围 300..2592000 |
| `core.max_upload_bytes` | int | `104857600` | T0 | 是 | `LC_MAX_UPLOAD_BYTES` | 单个上传文件的大小上限（字节，默认 100 MiB）。超出回 `413 文件过大`。范围 1048576..1073741824 |
| `core.max_json_body_bytes` | int | `33554432` | T0 | 是 | `LC_MAX_JSON_BODY_BYTES` | JSON 请求体的上限（字节，默认 32 MiB）。超出回 `413 请求体过大`。范围 65536..1073741824 |
| `server.read_header_timeout_seconds` | int | `15` | **T1** | 是 | `LC_SERVER_READ_HEADER_TIMEOUT_SECONDS` | 请求头的读取时限（秒），挡慢速头攻击。**需重启生效**。范围 1..300 |
| `server.idle_timeout_seconds` | int | `120` | **T1** | 是 | `LC_SERVER_IDLE_TIMEOUT_SECONDS` | 空闲连接的保留时长（秒）。**需重启生效**。范围 1..86400 |
| `server.request_timeout_seconds` | int | `600` | T0 | 是 | `LC_SERVER_REQUEST_TIMEOUT_SECONDS` | 单个请求从进入到响应完成的总时长上限（秒，默认 600）。超时的请求回 `504 请求处理超时`。范围 1..86400 |
| `access.login_fail_limit` | int | `5` | T0 | 是 | `LC_LOGIN_FAIL_LIMIT` | 连续登录失败多少次后开始退避。范围 1..100 |
| `access.login_lock_seconds` | int | `300` | T0 | 是 | `LC_LOGIN_LOCK_SECONDS` | 退避锁定时长的**上限**（秒）。实际锁定时长按失败次数指数增长（60s 起步、每次翻倍），到达上限即封顶。范围 60..86400 |
| `access.allow_multi_session` | bool | `true` | T0 | 是 | `LC_ALLOW_MULTI_SESSION` | 是否允许同一账号多端同时登录。关闭后新登录会把该账号其他已登录会话挤下线 |
| `password_transport.mode` | string | `required` | T0 | 是 | `LC_PASSWORD_MODE` | 口令传输模式。`plaintext`\|`required` |
| `logging.level` | string | `info` | **T1** | 是 | `LC_LOGGING_LEVEL` | 日志级别。`debug`\|`info`\|`warn`\|`warning`\|`error`（`warning` 是 `warn` 的别名） |
| `logging.output` | string | `both` | **T1** | 是 | `LC_LOGGING_OUTPUT` | 日志输出目标。`console`\|`file`\|`both` |
| `logging.file.enabled` | bool | `true` | **T1** | 是 | `LC_LOGGING_FILE_ENABLED` | 是否允许写文件日志。`output` 含 `file` 时必须为 true |
| `logging.file.dir` | string | `/data/logs` | **T1** | 是 | `LC_LOGGING_FILE_DIR` | 日志目录 |
| `logging.file.filename` | string | `lc-mail.log` | **T1** | 是 | `LC_LOGGING_FILE_FILENAME` | 日志文件名。实际落盘带日期后缀 |
| `logging.file.max_size_mb` | int | `64` | **T1** | 是 | `LC_LOGGING_FILE_MAX_SIZE_MB` | 单文件大小上限（MB），超出即滚动。范围 1..4096 |
| `logging.file.rotate` | string | `daily` | **T1** | 是 | `LC_LOGGING_FILE_ROTATE` | 滚动方式。`daily`（按天）\|`size`（只按大小） |
| `logging.file.retain_days` | int | `7` | **T1** | 是 | `LC_LOGGING_FILE_RETAIN_DAYS` | 日志保留天数，超期文件被删除。范围 1..365 |
| `audit.retain_days` | int | `7` | T0 | 是 | `LC_AUDIT_RETAIN_DAYS` | 操作审计事件保留天数，超期记录被删除。范围 1..365 |
| `cache.driver` | string | `local` | T0 | 是 | `LC_CACHE_DRIVER` | 缓存后端。`local`\|`redis`。改它会热切换运行期缓存后端，并搬运口令加密私钥 |
| `cache.local.max_entries` | int | `10000` | **T1** | 是 | `LC_CACHE_LOCAL_MAX_ENTRIES` | 进程内缓存条目上限。范围 100..1000000 |
| `cache.redis.host` | string | `` | T0 | 是 | `LC_REDIS_HOST` | Redis 主机（IP 或域名） |
| `cache.redis.port` | int | `6379` | T0 | 是 | `LC_REDIS_PORT` | Redis 端口。范围 1..65535 |
| `cache.redis.password` | string | `` | T0 | 是 | `LC_REDIS_PASSWORD` | Redis 口令。**密文存储，API 响应不给值**（见 §4.3.3） |
| `cache.redis.db` | int | `0` | T0 | 是 | `LC_REDIS_DB` | Redis 数据库编号。范围 0..1023 |
| `cache.redis.prefix` | string | `lc:` | T0 | 是 | `LC_REDIS_PREFIX` | Redis 键前缀 |
| `cache.redis.pool_size` | int | `0` | T0 | 是 | `LC_REDIS_POOL_SIZE` | Redis 连接池基础连接数（0=跟随 go-redis 默认 10×CPU 核数）。范围 0..10000 |
| `cache.redis.min_idle_conns` | int | `0` | T0 | 是 | `LC_REDIS_MIN_IDLE_CONNS` | Redis 连接池最小空闲连接数。`pool_size>0` 时不得大于它；`max_active_conns>0` 时不得大于它。范围 0..10000 |
| `cache.redis.max_active_conns` | int | `0` | T0 | 是 | `LC_REDIS_MAX_ACTIVE_CONNS` | Redis 连接池最大活跃连接数（硬上限，0=不限制）。范围 0..10000 |
| `cache.redis.pool_timeout_seconds` | int | `3` | T0 | 是 | `LC_REDIS_POOL_TIMEOUT_SECONDS` | 从连接池取连接的等待上限（秒，默认 3）。范围 1..300 |
| `cache.redis.conn_max_lifetime_seconds` | int | `0` | T0 | 是 | `LC_REDIS_CONN_MAX_LIFETIME_SECONDS` | Redis 连接最大存活时间（秒，0=不限制）。范围 0..86400 |
| `cache.redis.conn_max_idle_time_seconds` | int | `3600` | T0 | 是 | `LC_REDIS_CONN_MAX_IDLE_TIME_SECONDS` | Redis 连接最大空闲时间（秒，默认 3600 即 60 分钟，0=不限制）。范围 0..86400 |
| `storage.driver` | string | `local` | T0 | 否 | `LC_STORAGE_DRIVER` | 文件存储后端。`local`\|`db`\|`s3`。**不可编辑**：换后端必须走迁移端点，迁移成功时自动切换 |
| `storage.local.root` | string | `/data/files` | T0 | 是 | `LC_STORAGE_LOCAL_ROOT` | local 后端的根目录 |
| `storage.s3.endpoint` | string | `` | T0 | 是 | `LC_S3_ENDPOINT` | S3 端点。scheme 决定是否走 HTTPS |
| `storage.s3.region` | string | `us-east-1` | T0 | 是 | `LC_S3_REGION` | S3 区域 |
| `storage.s3.bucket` | string | `` | T0 | 是 | `LC_S3_BUCKET` | S3 桶名 |
| `storage.s3.access_key` | string | `` | T0 | 是 | `LC_S3_ACCESS_KEY` | Access Key。**密文存储，API 响应不给值**（见 §4.3.3） |
| `storage.s3.secret_key` | string | `` | T0 | 是 | `LC_S3_SECRET_KEY` | Secret Key。**密文存储，API 响应不给值**（见 §4.3.3） |
| `storage.s3.path_style` | bool | `true` | T0 | 是 | `LC_S3_PATH_STYLE` | MinIO 必须 true；AWS S3 通常 false |
| `ldap.enabled` | bool | `false` | T0 | 是 | `LC_LDAP_ENABLED` | 启用 LDAP 认证。关闭后已有 LDAP 账号将无法登录 |
| `ldap.url` | string | `` | T0 | 是 | `LC_LDAP_URL` | `ldap://host:389` 或 `ldaps://host:636` |
| `ldap.dc` | string | `` | T0 | 是 | `LC_LDAP_DC` | 如 `dc=example,dc=com` |
| `ldap.user_segment` | string | `uid={0},ou=people` | T0 | 是 | `LC_LDAP_USER_SEGMENT` | 必须且只能包含**一个** `{0}` 占位符 |
| `ldap.start_tls` | bool | `false` | T0 | 是 | `LC_LDAP_START_TLS` | `ldap://` 时是否升级 TLS。为 false 且用 `ldap://` 时口令明文传输，由管理员按目录服务器的能力决定 |
| `ldap.allow_create` | bool | `true` | T0 | 是 | `LC_LDAP_ALLOW_CREATE` | 首次 bind 成功是否自动建影子账号 |
| `ldap.timeout_sec` | int | `5` | T0 | 是 | `LC_LDAP_TIMEOUT_SEC` | dial + bind 超时（秒）。范围 1..60 |
| `database.driver` | string | `sqlite` | T0 | **否** | `LC_DB_DRIVER` | 数据库后端。初始化后锁定——换库要走迁移，不是改个设置就能换的 |
| `database.query_timeout_seconds` | int | `60` | T0 | 是 | `LC_DB_QUERY_TIMEOUT_SECONDS` | 单条 SQL 语句的时限（秒，默认 60）。范围 1..3600 |
| `database.tx_timeout_seconds` | int | `600` | T0 | 是 | `LC_DB_TX_TIMEOUT_SECONDS` | 整个事务的时限（秒，默认 600），从 BEGIN 起算。范围 1..86400 |
| `database.max_open_conns` | int | `50` | T0 | 是 | `LC_DB_MAX_OPEN_CONNS` | 连接池最大打开连接数（默认 50；sqlite 强制 1）。范围 1..1000 |
| `database.max_idle_conns` | int | `10` | T0 | 是 | `LC_DB_MAX_IDLE_CONNS` | 连接池最大空闲连接数（默认 10；不得大于 `max_open_conns`；sqlite 强制 1）。范围 0..1000 |
| `database.conn_max_lifetime_seconds` | int | `3600` | T0 | 是 | `LC_DB_CONN_MAX_LIFETIME_SECONDS` | 连接最大存活时间（秒，默认 3600 即 60 分钟，0=不限制）。范围 0..86400 |
| `database.conn_max_idle_time_seconds` | int | `0` | T0 | 是 | `LC_DB_CONN_MAX_IDLE_TIME_SECONDS` | 连接最大空闲时间（秒，0=不限制）。范围 0..86400 |
| `twofactor.mode` | string | `none` | T0 | 是 | `LC_TWOFACTOR_MODE` | 登录二次认证模式。`none`\|`mfa`\|`email`。用户不能自己改——要放行某个人由管理员在用户管理页指定 |
| `twofactor.email_code_ttl_seconds` | int | `300` | T0 | 是 | `LC_TWOFACTOR_EMAIL_CODE_TTL_SECONDS` | 邮件二次认证验证码的有效期（秒，默认 5 分钟）。范围 60..3600 |
| `mail.smtp_host` | string | `` | T0 | 是 | `LC_MAIL_SMTP_HOST` | SMTP 主机（IP 或域名） |
| `mail.smtp_port` | int | `587` | T0 | 是 | `LC_MAIL_SMTP_PORT` | SMTP 端口。范围 1..65535 |
| `mail.smtp_username` | string | `` | T0 | 是 | `LC_MAIL_SMTP_USERNAME` | SMTP 账号。留空表示不做 SMTP 认证 |
| `mail.smtp_password` | string | `` | T0 | 是 | `LC_MAIL_SMTP_PASSWORD` | SMTP 口令。**密文存储，API 响应不给值**（见 §4.3.3） |
| `mail.smtp_security` | string | `starttls` | T0 | 是 | `LC_MAIL_SMTP_SECURITY` | SMTP 传输安全。`none`\|`starttls`\|`tls`（465 隐式 TLS） |
| `mail.from_address` | string | `` | T0 | 是 | `LC_MAIL_FROM_ADDRESS` | 发件人地址 |
| `mail_server.domains` | strings | `` | **T1** | 是 | `LC_MAIL_SERVER_DOMAINS` | 收信域名列表，逗号分隔。留空表示不收信。第一个域名是主域名，`用户名@主域名` 就是站内邮箱地址。**需重启生效** |
| `mail_server.smtp_port` | int | `25` | **T1** | 是 | `LC_MAIL_SERVER_SMTP_PORT` | 收信端口（明文 SMTP，默认 25）。**需重启生效**。范围 1..65535 |
| `mail_server.max_message_bytes` | int | `26214400` | T0 | 是 | `LC_MAIL_SERVER_MAX_MESSAGE_BYTES` | 单封邮件的大小上限（字节，默认 25 MiB）。超出的邮件被拒收。改动即时生效 |
| `mail_server.max_recipients` | int | `50` | T0 | 是 | `LC_MAIL_SERVER_MAX_RECIPIENTS` | 单封邮件的收件人数上限（默认 50）。超出的会话被拒；`0` = 不限制收件人数（邮件体积上限仍然生效）。改动即时生效 |
| `mail_server.ad_keywords` | strings | `广告,推广,促销,优惠码,限时,秒杀,特价,折扣,退订,unsubscribe,promotion,discount,advertisement` | T0 | 是 | `LC_MAIL_SERVER_AD_KEYWORDS` | 广告邮件的判定关键词，逗号分隔。收信的标题或正文命中任一关键词，邮件进「广告箱」而不是收件箱。留空表示不做广告归类。改动即时生效 |
| `mail_server.spam_filter_level` | int | `0` | T0 | 是 | `LC_MAIL_SERVER_SPAM_FILTER_LEVEL` | 垃圾过滤强度。`0` 不过滤；`1` SPF 与 DKIM 均失败时丢弃；`2` SPF 失败时丢弃；`3` DKIM 失败时丢弃。范围 0..3。改动即时生效 |
| `mail_server.outbound_mode` | string | `direct` | T0 | 是 | `LC_MAIL_SERVER_OUTBOUND_MODE` | 外发方式。`direct` = MX 直投；`relay` = 经中继投递。改动即时生效 |
| `mail_server.relay_host` | string | `` | T0 | 是 | `LC_MAIL_SERVER_RELAY_HOST` | 中继主机。`outbound_mode=relay` 时必填 |
| `mail_server.relay_port` | int | `587` | T0 | 是 | `LC_MAIL_SERVER_RELAY_PORT` | 中继端口。范围 1..65535 |
| `mail_server.relay_username` | string | `` | T0 | 是 | `LC_MAIL_SERVER_RELAY_USERNAME` | 中继账号。留空表示不认证 |
| `mail_server.relay_password` | string | `` | T0 | 是 | `LC_MAIL_SERVER_RELAY_PASSWORD` | 中继口令。**密文存储，API 响应不给值**（见 §4.3.3） |
| `mail_server.relay_security` | string | `starttls` | T0 | 是 | `LC_MAIL_SERVER_RELAY_SECURITY` | 中继传输安全。`none`\|`starttls`\|`tls`（465 隐式 TLS） |
| `mail_server.plaintext_fallback` | bool | `true` | T0 | 是 | `LC_MAIL_SERVER_PLAINTEXT_FALLBACK` | 直投时是否允许明文回退。关掉后只走 STARTTLS / 隐式 TLS |
| `mail_server.submission_port` | int | `587` | **T1** | 是 | `LC_MAIL_SERVER_SUBMISSION_PORT` | 提交端口（已认证的发信客户端），默认 587。`0` = 不监听。**需重启生效**。范围 0..65535 |
| `mail_server.smtps_port` | int | `465` | **T1** | 是 | `LC_MAIL_SERVER_SMTPS_PORT` | SMTPS 提交端口（隐式 TLS，已认证的发信客户端），默认 465。`0` = 不监听。**必须配置 tls_cert 与 tls_key**，否则实例起不来。**需重启生效**。范围 0..65535 |
| `mail_server.imap_port` | int | `993` | **T1** | 是 | `LC_MAIL_SERVER_IMAP_PORT` | IMAP 端口（隐式 TLS），默认 993。`0` = 不监听。**必须配置 tls_cert 与 tls_key**，否则实例起不来。**需重启生效**。范围 0..65535 |
| `mail_server.pop3_port` | int | `110` | **T1** | 是 | `LC_MAIL_SERVER_POP3_PORT` | POP3 端口，默认 110（明文口）。`0` = 不监听。配了 tls_cert 与 tls_key 时支持 STLS 升级。**需重启生效**。范围 0..65535 |
| `mail_server.pop3s_port` | int | `995` | **T1** | 是 | `LC_MAIL_SERVER_POP3S_PORT` | POP3S 端口（隐式 TLS），默认 995。`0` = 不监听。**必须配置 tls_cert 与 tls_key**，否则实例起不来。**需重启生效**。范围 0..65535 |
| `mail_server.dkim_selector` | string | `` | T0 | 是 | `LC_MAIL_SERVER_DKIM_SELECTOR` | DKIM 选择器。与私钥同时为空表示不签名 |
| `mail_server.dkim_private_key` | string | `` | T0 | 是 | `LC_MAIL_SERVER_DKIM_PRIVATE_KEY` | DKIM 私钥（PEM，PKCS#8 的 RSA 或 Ed25519）。**密文存储，API 响应不给值**（见 §4.3.3） |
| `mail_server.certificate_mode` | string | `` | T0 | 是 | `LC_MAIL_SERVER_CERTIFICATE_MODE` | 证书取得方式。空串 = 自己放证书（填 tls_cert 与 tls_key）；`http` = 证书快到期时自动用 HTTP-01 挑战续签。首次签发都由管理员在管理端或向导手动发起。续签或重新签发落盘后，运行中的 TLS 端口自动换上新证书，不用重启实例 |
| `mail_server.tls_cert` | string | `` | **T1** | 是 | `LC_MAIL_SERVER_TLS_CERT` | 证书文件路径。用于提交端口与 POP3 的 STARTTLS、IMAP、SMTPS 与 POP3S 的隐式 TLS。留空 = 不提供 STARTTLS。**需重启生效** |
| `mail_server.tls_key` | string | `` | **T1** | 是 | `LC_MAIL_SERVER_TLS_KEY` | 证书对应的私钥文件路径。**需重启生效** |
| `ops.metrics_interval_seconds` | int | `30` | T0 | 是 | `LC_OPS_METRICS_INTERVAL_SECONDS` | 运行指标采样间隔（秒，默认 30）。范围 10..3600 |
| `ops.metrics_retention_days` | int | `7` | T0 | 是 | `LC_OPS_METRICS_RETENTION_DAYS` | 运行指标保留天数，超期记录被删除。范围 1..365 |

#### 4.2.1 二次认证与邮件

`twofactor.mode` 决定登录时要不要过第二道门：

- `none`：不做二次认证（默认）
- `mfa`：TOTP 认证器（用户在登录时绑定密钥）
- `email`：邮件验证码（发到用户的 `email` 字段）

⚠️ `none` 之外的两个模式是**强制**的：所有用户都要过第二道门，
用户自己没有"退出"这个选项——要放行某个人，由管理员在用户管理页
给他指定 `disabled`。登录流程的细节见 [03-auth.md](./03-auth.md) §1.5。

邮件通道的验证码有效期由 `twofactor.email_code_ttl_seconds` 决定（默认 300 秒）。
验证码与它的试错计数用同一个有效期，各自从写入缓存的时刻起算；
重新登录会拿到新码，同时清空试错计数。
邮件正文里写的有效期跟着配置走——写死「5 分钟」而配置不是 5 分钟，
用户会在码到期时以为邮件在骗人。

⚠️ 管理员可以为**单个用户**覆盖这个全局模式（用户管理页的「二次认证」列）：
强制走某个通道、或强制关闭。
这一层**优先于**这里的全局模式，见 [03-auth.md](./03-auth.md) §1.5.1。

⚠️ `mail.*` 这一段配置服务两类邮件，都是**用户主动触发**的：
登录时的邮件二次认证验证码，以及本地用户忘记口令时的重置验证码
（见 [03-auth.md](./03-auth.md)）。
它不负责通知类邮件。重置验证码的有效期与二次认证共用 `twofactor.email_code_ttl_seconds`，
不另设设置项。`mail.*` 配不完整时登录页不显示「忘记口令？」入口。
初始化向导的「邮件服务（可选）」步骤可以配置这六项，
不开启时保留原配置。

#### 4.2.2 只读项

`database.driver` 是**只读**的（`Editable: false`），`Hint` 写明原因：

> 切换数据库后端需要迁移全部数据并停机，本基座不提供数据库切换流程，database.driver 初始化后即锁定。

**只留现状，不留历史**——不要为了「以后也许要改」把它做成可编辑项，
那样用户改了却发现没生效，就是假开关。

#### 4.2.3 两个特殊项：`cache.driver` 与 `storage.driver`

`cache.driver` **可编辑**，但它不是「改了下次重启才生效」的普通设置项：
改它会走**缓存热切换钩子**——运行期换成新的缓存后端，
并把口令加密私钥搬到新的权威源（Redis 模式下缓存是权威源，见 [03-auth.md](./03-auth.md) §1.6）。
不搬的后果是切到 Redis 后重启 → Redis 里没有私钥 → 生成新私钥 → `kid` 变 → 全体登录失败。

`storage.driver` **不可编辑**（`Editable: false`）：文件读写后端在启动时构造一次就固定了，
设置页改它不会切换运行期后端，只会让「设置说的后端」和「实际在用的后端」分叉。
换后端的唯一路径是迁移端点 `POST /api/v1/admin/storage/migrate`，
迁移的阶段 2 会在同一个事务里切 `storage.driver` 与 `files.backend`（见 §3.5）。

⚠️ 环境变量 `LC_STORAGE_DRIVER` 的钉住语义不变：`env > 表`，
运维用 env 指定后端是自己负责迁移，这条路径不经过设置页。

#### 4.2.4 系统标题的作用范围

`core.system_title` 是**唯一**的系统标题来源（语言包里没有对应文案——
标题是「这个实例叫什么」，不是句子，不该被翻译）。

它生效在三处：

| 位置 | 怎么来的 |
|---|---|
| 浏览器标签页标题 | 服务端返回 `index.html` 时把标题写进 `<title>`；前端再按路由追加（`路由名 · 系统标题`） |
| 顶栏品牌 | 前端从 `index.html` 的 `<meta name="system-title">` 读出来 |
| 欢迎页副标题 | 同上，套进 `welcome.subtitle` 的 `{title}` 占位符 |

⚠️ **标题要写进 HTML，不能只交给前端**：未登录时（登录页、初始化向导）
浏览器标签页标题来自这段 HTML，前端脚本此时还没接管——
只在前端赋值 = 未登录页面拿不到标题。

⚠️ **只有一处取值通道**：服务端注入 HTML、前端读 meta。
再加一个公开端点就多一条会漂移的取值路径。

⚠️ 标题是管理员填的自由文本，会进 HTML——服务端注入前必须转义
（`html.EscapeString`），否则就是一处存储型 XSS。

#### 4.2.5 站点图标不是设置项

设置页上的「站点图标」区块**不是设置项**：图标是二进制资源，没有
「默认值 / 环境变量 / 生效级别」那套语义，所以它不进 `system_settings` 表，
也不在上表里——`make check-settings-keys` 校验的是设置项清单，图标不在其中。

图标走独立端点（见 [04-api.md](./04-api.md) §7.1）：

```
GET    /api/v1/site/icon        看当前状态（有没有自定义图标）
POST   /api/v1/site/icon        上传替换
DELETE /api/v1/site/icon        删掉，回到内置默认图标
```

⚠️ 图标必须在**未登录**页面也显示，所以它另有一个公开的读取端点
`GET /site-icon`（以及浏览器自己猜的 `/favicon.svg` / `/favicon.ico`）。

⚠️ **图标字节走文件存储服务**（存在 `files` 表里，后端由 `storage.driver` 决定），
与头像、普通文件同路——所以图标会跟着存储迁移一起搬。

#### 4.2.6 设置页的只读 / 编辑状态

设置页有**只读**与**编辑**两种状态，**默认只读**：

- 只读：设置项控件、图标上传 / 恢复、配置备份 / 回滚全部不可用，
  也不显示「恢复默认」与测试邮件。
- 编辑：点「编辑」进入，出现「保存 / 取消」。保存成功后回到只读；
  取消时有未保存的改动会先确认，确认后丢弃草稿。
- 项本身的 `editable=false`（如 `database.driver`）在编辑状态下仍然不可改。

该状态只在前端，不是权限控制——后端接口照样按角色鉴权（见 §4.3）。

#### 4.2.7 超时与请求体上限

这一节说明 `server.*` 与 `database.*` 六个超时/上限项的语义分层：

| 层 | 设置项 | 管什么 |
|---|---|---|
| HTTP 连接 | `server.read_header_timeout_seconds` / `server.idle_timeout_seconds` | TCP 层面：头读多慢算超时、连接空闲多久回收 |
| 单个请求 | `server.request_timeout_seconds` | 从请求进入到响应完成的总时长 |
| 单条语句 | `database.query_timeout_seconds` | 一条 SQL 的执行时间 |
| 整个事务 | `database.tx_timeout_seconds` | 从 BEGIN 到 COMMIT/ROLLBACK |

请求层与语句层是**叠加的 deadline**：请求中间件给每个请求的 context 套
`request_timeout_seconds` 的总时限，store 层再给每条语句、每个事务叠加各自的时限，
实际生效的是其中较小者——语句跑不完会在自己的时限先失败，
语句时限比请求时限长时由请求时限兜底。

请求超时**不掐断响应**：deadline 只取消下游操作（数据库、缓存等），
已被取消的操作以 `context.DeadlineExceeded` 冒出来，错误映射统一回
`504 请求处理超时`——失败必须可见，不许当 500 糊过去。
大文件上传/下载走同一个总时限（默认 600 秒对 100 MiB 的传输足够宽裕）；
真要更久由管理员调大该项，不为个别端点开豁免口子。

JSON 请求体上限 `core.max_json_body_bytes` 与上传上限 `core.max_upload_bytes`
是两套独立的上限：上传端点用自己的文件上限加 multipart 框架余量包体，
不走 JSON 上限——32 MiB 的 JSON 上限不会把 100 MiB 的上传压到 32 MiB。

两个字节上限项在设置页用「数值 + KB/MB/GB 档位」换算录入：
加载时自动选能整除当前值的最大档（104857600 → 100 MB），换档只改显示不改草稿，
草稿与提交值始终是字节——存储格式与 API 契约不变，单位只是录入辅助。
档位控件不夹取值（换档不能悄悄改限制），越界的字节值由后端范围校验拒绝。

store 层返回 `*sql.Rows` 给调用方流式消费的查询，其语句超时的 context
**不主动 cancel**（cancel 会杀死仍在迭代的行），超时定时器到期自动释放，
代价是每查询暂存一个定时器，这是刻意容忍的取舍；
单语句操作（Exec / QueryRow / Upsert）用完即 cancel。

#### 4.2.8 连接池管理

数据库与 Redis 的连接池参数是可热改设置项（全部 T0）：

- **数据库**（`database.max_open_conns` / `max_idle_conns` / `conn_max_lifetime_seconds` /
  `conn_max_idle_time_seconds`）：默认 50 / 10 / 3600 / 0，对齐旧硬编码行为加宽松水位。
  `max_idle_conns` 不得大于 `max_open_conns`（`config.Validate` 校验，设置页非法组合回 400）。
  sqlite 只能单写者，`maxOpen` / `maxIdle` 仍强制 1（丢弃设置值），lifetime / idle time 照常生效。
  改任一项后通过设置管理器的「快照生效后」回调调用 `sql.DB` 的
  `SetMaxOpenConns` / `SetMaxIdleConns` / `SetConnMaxLifetime` / `SetConnMaxIdleTime` 立即生效；
  `store.DB` 记住池参数，换库 `SwitchTo` 重建连接池时沿用最新值。
- **Redis**（`cache.redis.pool_size` / `min_idle_conns` / `max_active_conns` /
  `pool_timeout_seconds` / `conn_max_lifetime_seconds` / `conn_max_idle_time_seconds`）：
  默认 0（跟随 go-redis 默认 10×CPU 核数）/ 0 / 0（不限制）/ 3 秒 / 0（不限制）/ 3600 秒（60 分钟）。
  `pool_size>0` 时 `min_idle_conns` 不得大于它；`max_active_conns>0` 时也不得大于它。
  `conn_max_idle_time_seconds=0` 表示不限制：go-redis 把 0 当作默认 30 分钟，故映射为 -1 关闭空闲回收。
  改池参数走现有缓存热切换（`CacheConfig.ConnChanged` 纳入池参数），准备段先探活，落库后重建客户端并切换。

设置项的默认值、范围与 `config.Validate` 的跨字段校验在 `config.DatabaseConfig` /
`config.RedisCache` 两处定义，新增池参数只改这两处加 `settings_defs.go` 的注册表——前端按
`database` / `cache` 分组与 int 控件自动渲染，不需要改前端代码。

### 4.3 设置页的 API
| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/settings` | 登录 | 全部设置项视图（含来源、是否可编辑、约束） |
| `GET /api/v1/settings/{key}` | 登录 | 单项 |
| `PATCH /api/v1/settings` | 管理员 | 批量更新 |
| `POST /api/v1/settings/{key}/reset` | 管理员 | 恢复该项的默认值 |

#### 4.3.1 设置项视图

该键在 `system_settings` 表里**有落库行**（`source` 为 `db` 或 `env`）时：

```jsonc
{
  "key": "logging.file.max_size_mb",
  "value": 64,
  "default": 64,
  "source": "db",             // env | db | yaml | default
  "tier": "T0",
  "editable": true,
  "env_var": "LC_LOGGING_FILE_MAX_SIZE_MB", // 该键注册的环境变量名
  "type": "int",
  "constraints": { "min": 1, "max": 4096 },
  "description": "单文件大小上限（MB），超出即滚动",
  "updated_at": 1795835000,
  "updated_by": 1,            // 操作者 user_id
  "updated_by_name": "admin"  // 由仓储层 JOIN users 带出
}
```

该键在表里**没有落库行**时（`source` 为 `env` / `yaml` / `default` 三者之一：
被环境变量钉死且表里无行 → `env`；配置文件改过 → `yaml`；与内置默认值相同 → `default`），
`updated_at` / `updated_by` / `updated_by_name` **三个字段整个不出现**：

```jsonc
{
  "key": "logging.file.max_size_mb",
  "value": 64,
  "default": 64,
  "source": "default",
  "tier": "T0",
  "editable": true,
  "env_var": "LC_LOGGING_FILE_MAX_SIZE_MB",
  "type": "int",
  "constraints": { "min": 1, "max": 4096 },
  "description": "单文件大小上限（MB），超出即滚动"
}
```

⚠️ **`updated_by` 是 user_id**（`system_settings.updated_by` 外键），不是用户名；用户名在 `updated_by_name`。

⚠️ **空值一律是「字段不出现」，不是 `null` / 空串**：`SettingView` 上
`updated_at` / `updated_by` / `updated_by_name` / `env_var` / `type` / `enum` / `constraints` /
`description` / `hint` / `secret` / `configured` 全带 `omitempty`，
nil 指针、0、空串、空切片都会被整个省略。

- `updated_at` / `updated_by` / `updated_by_name`：只在表里有该键的落库行时才填
  （`View()` 里 `if s, ok := rows[def.Key]; ok`）；无操作者时 `updated_by` 是 nil → 字段不出现。
- `env_var`：该键在 `config.EnvVarFor` 里注册的环境变量名，**与是否被 env 钉死无关**；没注册则不出现。
- `enum`：该键的 `SettingDef.Enum` 非空时出现（枚举取值集合，如
  `logging.file.rotate` 的 `["daily","size"]`），空则不出现。
- `hint`：该键的 `SettingDef.Hint` 非空时出现；注册表里只给不可编辑的项填，
  用来说明「为什么现在动不了」。

⚠️ **`source` 是 `env` 时照样可能带 `updated_by`**：`effectiveValue` 的判定顺序是
env > 表 > 配置文件 > 内置默认值，被 env 钉死的键**可以有落库行**，
此时 `source` 是 `env` 而 `updated_*` 仍然出现。
只有 `yaml` / `default` 才保证表里没有落库行。

⚠️ 设置页视图**不返回** `created_at` / `created_by` / `created_by_name`。
`system_settings` 表里**有** `created_at` / `created_by` 列（见 §2.2.5），
`SettingView` 结构体里没有对应字段。

密文项（`Secret: true`）多两个字段，且 `value` 恒为空串：

```jsonc
{
  "key": "storage.s3.secret_key",
  "value": "",               // 密文项永远不给值
  "secret": true,
  "configured": true         // 当前有值
}
```

`source` 让用户看清「这个值现在到底是谁说了算」——
env > db > yaml > default，页面上要把来源标出来。

#### 4.3.2 批量更新的语义

`PATCH /api/v1/settings` 的 body：

```jsonc
{ "logging.file.max_size_mb": 128, "logging.level": "debug" }
```

- **只接受 `SettingDef` 里注册过的键**——未注册的键报 `400`，不静默忽略。
- 值必须过该键的约束（类型 / min / max / enum / maxItems），不合法报 `400` 并说明哪个键不合法。
- **被 env 钉死的键拒绝修改**（`409` + 指出是哪个环境变量）。
- 整个 body 在**一个事务**里落库：要么全成功，要么全不生效。
- 落库后重建设置快照，并让受影响的组件（日志写入器、缓存客户端、存储后端）重建。

#### 4.3.3 密文项

`Secret: true` 的项（`cache.redis.password`、`storage.s3.access_key`、`storage.s3.secret_key`、
`mail.smtp_password`、`mail_server.relay_password`、`mail_server.dkim_private_key`）
加上配置文件专有路径 `database.password`：

- **落盘一律加密**：`system_settings` 表里的行与 `application.yaml` 里的字段都写成
  `enc:v1:<base64(nonce||ciphertext)>`（AES-256-GCM，AAD 绑定位置）。
  运行期内存里始终是明文——它必须能被读回来连接后端。
- **密钥**由初始化时的引导令牌派生（HKDF-SHA256），落在 `<dataDir>/config/secrets.key`（0600）；
  之后进程启动只读这个文件。详见 §1.4.1。
- **API 响应不给值**：`value` 恒为空串，只给 `configured`（当前是否有值）。
- **提交空串 = 不改**。要清空一项凭据用 `POST /api/v1/settings/{key}/reset`。

⚠️ **初始化向导也走同一套**：`password_transport.mode` 这个闸门管的是**所有**口令的传输形态，
不止登录口令。向导的数据库口令、Redis 口令、S3 两把钥匙、LDAP 测试口令
都收「明文字段 / 信封字段」二选一，字段名与绑定标识见
§1.5.1.1 / §1.5.2 / §1.5.3 / §1.5.4.1。

⚠️ **不兼容明文**：凭据字段出现非 `enc:v1:` 的非空值，加载即失败
（配置层 `config.Load` 与设置层读表都会报错，错误信息不含值）。
升级到本版本的实例必须清空数据目录重新初始化。

⚠️ 环境变量提供的凭据保持明文（env 不落盘，不在加密范围内）。

⚠️ **凭据换了怎么办**（数据库 / 缓存 / 存储 / 邮件的用户迁移）：这些字段不接受明文。
运维用**备份配置调整**把新凭据写进**备份配置**——端点见
[04-api.md](./04-api.md) §10。备份配置调整**不碰生效配置**：
口令写错的后果是服务起不来，必须留「先改备份、再回滚切换」这一层保险；
要切换，在 §4.5 的回滚里把那份备份换成当前配置。

⚠️ 新口令在**浏览器里加密成信封**才发出去（同登录口令那套协议，
见 [03-auth.md](./03-auth.md) §1.9.2）：明文不经过网络，也不进服务端日志。

⚠️ **没有「只换一个凭据字段」的操作**：换数据库口令、Redis 口令、
S3 两把钥匙、SMTP 口令，都走备份配置调整里对应的**那一段**——
只填凭据、其余字段留空（留空 = 沿用备份里的现值）即可，
照样是整组提交、写之前一起探测。
单独换字段这条路会死在「用旧口令探测新地址」上。

⚠️ **连接参数不是密文凭据**：`database.username` / `host` / `port` / `name` /
`schema` / `ssl_mode`、`cache.redis.*`、`storage.s3.*`、`mail.*`、`ldap.*`
都是明文配置字段，改它们走备份配置调整对应的端点
（`database-into-backup` / `cache-into-backup` / `storage-into-backup` /
`mail-into-backup` / `ldap-into-backup`，见 [04-api.md](./04-api.md) §10.1–§10.5）：
整段配置一次提交，写之前先校验/探测，测不通就不写（LDAP 校验收参，
真实认证由测试连接端点验证）。
口令与密钥本身仍然是**密文**落盘（`enc:v1:`），只是走同一次写入。

⚠️ **这几类的连接参数同时也是设置项**（`cache.redis.*` / `storage.s3.*` / `mail.*` / `ldap.*`），
而设置表里的值**优先于配置文件**（§4.1.3）：表里已有行的键，写进备份配置的值本来会被表盖住。
回滚会**清掉这五段的表行**（§4.5），所以回滚后备份里的值会生效，代价是设置页里这几段的改动被丢掉。
服务端把"表里已有值"的键列在响应的 `warnings` 里，界面要显示出来——
不说出来就是「回滚时悄悄丢了用户在设置页改过的值」。

⚠️ 设置表里的密文项（`cache.redis.password`、`storage.s3.*`）**不在**备份配置调整里：
表里的值优先级高于配置文件，改了立刻生效；要改表里的值，用设置页（`PATCH /api/v1/settings`）。
回滚到含新凭据的备份时，这些行会被清掉，改用备份里的密文。

⚠️ **改完连接参数还要搬数据**：新目标（新数据库、新存储目录或桶）一开始是空的，
回滚过去实例会对着空库或空目录。备份配置调整页的「迁移数据」把当前实例的真实数据
搬一份到那个新目标（数据库整库复制、存储对象按同一个键复制），**生效实例的数据不动**；
目标库已有数据时要先确认，确认后服务端删掉目标库的所有表重建再同步。
端点见 [04-api.md](./04-api.md) §10.7。

### 4.4 日志设置的具体行为

#### 4.4.1 输出目标

| 值 | 行为 |
|---|---|
| `console` | 仅 stdout。容器日志采集拿得到 |
| `file` | 仅写文件。**长期留存的排障档案** |
| `both`（默认） | 两者都写 |

容器内以 PID 1 直接运行，stdout/stderr 由 docker 日志驱动轮转，
所以文件日志的定位是**长期留存的排障档案**，不是容器日志的替代品。

`output` 含 `file` 而 `file.enabled=false` → **启动失败**（配置自相矛盾，不能默默忽略文件日志）。

#### 4.4.2 轮转

| `rotate` | 文件名形态 |
|---|---|
| `daily`（默认） | `lc-mail.2026-11-28.log`；单日内超出 `max_size_mb` 再按 `.001` / `.002` 序号滚 |
| `size` | `lc-mail.log` 起步，每次触发递增 `.001`、`.002`……（不嵌日期） |

#### 4.4.3 保留期清理

- 判据是**文件名里的日期**（daily 模式），不是文件 mtime——
  容器重建 / 备份恢复都会改 mtime，用 mtime 会把昨天的日志误判成过期。
- size 模式没有日期，退回 mtime 判据。清理只认「去掉扩展名的文件名 + `.`」开头的文件
  （`lc-mail.001`、`lc-mail.002`……）；size 模式的起始文件 `lc-mail.log`（无点号前缀）
  永远不参与清理。
- 解析不出日期的一律判为**未过期**——宁可多留一个文件，也别误删当前在写的。
- 文件名只有日期，保留到当天结束。
- 清理协程每 24 小时跑一次，构造时先跑一次。

#### 4.4.4 生效时机

日志器在实例启动时构造一次（`bootstrap` 读当时的快照建写入器），运行期不重建。
因此 `logging.*` 全部是 T1：改完存进设置表与 `application.yaml`，但要重启实例才真正生效。

| 改的设置项 | 生效方式 |
|---|---|
| 日志级别 | 重启实例时按新级别构造写入器 |
| 日志输出目标 / 文件相关项 | 重启实例时按新目录、新文件名、新滚动与保留期参数构造写入器 |

> ⚠️ 本节刻意**不写设置项键**在第一列：`check-settings-keys.mjs` 按
> 「第一列是 `key` 形式」解析 §4.2 的清单表。第一列写成键名会被误当成清单项。

### 4.5 配置备份与回滚

配置备份与回滚的**界面入口在系统运维页**（`/system/ops`），端点仍是下面这三个。

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /api/v1/config/export` | 管理员 | 把当前生效配置写回 `application.yaml`（写前把原文件存成备份）；系统运维页上这个按钮叫「备份当前配置」 |
| `GET /api/v1/config/backups` | 管理员 | 列出历史备份 |
| `POST /api/v1/config/rollback` | 管理员 | 回滚到某个备份，成功后重启实例 |

回滚**要求系统管理员**：它会覆盖配置文件，等于把运行期配置换回旧值——不是普通用户该有的权限。

回滚做三件事，顺序固定：

1. **先校验再动现状**：备份必须是本配置文件的备份，能严格读回来，并且 `config.Validate` 通过。
   一份起不来的配置不能覆盖现行配置——回滚会重启实例，坏配置就是反复重启。
2. **清空服务段的设置表行**：`database.*` / `cache.*` / `storage.*` / `mail.*` / `ldap.*` 这五段在
   配置文件里也有，而表里的行优先级高于文件（§4.1.3）。不清掉，用户在设置页改过的连接参数会
   盖住回滚进来的值，界面显示"已回滚"却没有一处真正生效。其它分组的行不动（回滚不该改掉用户在
   设置页做过的与这五段无关的修改），初始化标记之类的非配置键也不动。
3. **重启实例**：数据库连接、监听地址、缓存后端实例都按启动时的配置构造，只有重启才会读到
   回滚后的 `application.yaml`。进程用 SIGTERM 走同一条优雅关闭路径，由容器编排
   （`restart: unless-stopped`）重新拉起。响应先写回客户端再发退出信号，否则前端只会看到连接断开。

⚠️ **回滚前要切缓存后端**：`cache.driver` / `cache.redis.*` 变了，私钥必须搬到新权威源
（§4.2.3），所以回滚会走与设置页保存同一套缓存热切换：准备段先探活（探不通就不覆盖配置），
落盘后提交段搬私钥 + 换后端。不搬的话重启后 kid 变化，全体登录失败。

⚠️ **回滚不写回**：与「保存后同步写回 `application.yaml`」相反，回滚**不**把生效配置再写一遍——
写回会把 env 覆盖后的值写进文件，回滚的语义就没了。

设置页保存（`PATCH /api/v1/settings`）与恢复默认（`POST /api/v1/settings/{key}/reset`）
成功后都会把当前生效配置同步写回 `application.yaml`（凭据仍以密文落盘），
保证配置文件不会停留在旧值。写配置文件失败时返回 500：「设置已生效，但写配置文件失败」，不报假成功。

`application.yaml` 每次写之前先备份到 `application.yaml.bak.<年月日时分秒>`，保留最近 10 份。

⚠️ 备份文件名里的时间戳**要人类可读**（`20261211120000`）：运维在文件列表里
要能一眼看出备份是什么时候的。同一秒里的多次备份加序号后缀
（`.2` / `.3` ……）——不加序号会互相覆盖，「保留最近 10 份」就只剩 1 份。

### 4.6 设置项的守门

`make check-settings-keys` 比对三处清单：

1. 后端 `apps/api/internal/service/settings/settings_defs.go` 的 `AllSettingDefs()`
2. 前端 `apps/web/src/views/admin/SettingsView.vue` 的 `GROUPS`
3. 本文档 §4.2 的表格

漏一处 = 设置页上少一个入口（或文档与实现对不上），而**两边都不会报错**。

---

## 5. 系统运维

系统运维页（`/system/ops`）给管理员看的运行状况面板：进程资源占用、配置文件备份与回滚、
日志实时查看与下载、重启实例。

### 5.1 页面

管理员专属，挂在侧边菜单「系统管理」分组里、紧跟「系统设置」之后。

页面分四块，各自独立组件：

| 区块 | 内容 |
|---|---|
| 运行指标 | 当前值卡片（CPU 占用、内存占用、进程运行时长、采样状态）+ 时间范围可切换的折线图（1 小时 / 3 小时 / 6 小时 / 12 小时 / 1 天 / 3 天 / 7 天） |
| 日志 | 「查看日志」按钮（弹窗里实时看 SSE 增量推送）+ 日志文件列表与下载 |
| 配置文件 | 从「系统设置」页迁过来的备份 / 备份列表 / 回滚 |
| 重启实例 | 一个按钮：停掉进程，由容器编排拉起来 |

区块从上到下就是上表的顺序：运行指标 → 日志 → 配置文件 → 重启实例。

### 5.2 运行指标

#### 5.2.1 采集口径

**只采本 Go 进程**，不读宿主机的任何数据：

| 指标 | 来源 | 含义 |
|---|---|---|
| `cpu_percent` | `getrusage(RUSAGE_SELF)` 的用户态 + 内核态时间 | 进程占用的 CPU 时间除以墙钟时间。**以单核为 100%**，多核并行时会超过 100 |
| `mem_bytes` | `runtime/metrics` 的 `/memory/classes/total:bytes` | 进程向操作系统申请的内存总量（含堆、栈、运行时元数据），即 Go 视角下的进程内存占用 |

CPU 占用是两次采样之间的差分：`(cpuSeconds₂ - cpuSeconds₁) / (wall₂ - wall₁) × 100`。
第一次采样没有前值，只作为基准，不落库。

CPU 时间不取 `runtime/metrics` 的 `/cpu/classes/total:cpu-seconds`：那个值是运行时在
停世界时拍的快照，值会成块跳变，算出来的占用率会离谱。`getrusage` 是内核记的累计时间，
单调、可信。没有 `getrusage` 的平台上采集器记错误日志并跳过该轮，不拿假数据顶替。

⚠️ 这两个值是**进程自身**的，不是容器 cgroup 的：容器里还有别的进程时，
面板上的数与 `docker stats` 的容器内存不会相等。

#### 5.2.2 节奏与保留期

- 采样间隔：`ops.metrics_interval_seconds`，默认 30 秒，范围 10..3600。
- 保留期：`ops.metrics_retention_days`，默认 7 天，范围 1..365。

两项都是 T0 热生效：采集循环每轮重新读设置快照，改完下一轮就按新节奏走，
保留期在下一轮清理时生效。

进程启动后立刻采第一帧（当基准，不落库），之后按间隔采：界面上不用等满一个周期才有当前值。

#### 5.2.3 存储

采样写进 `ops_metric_samples` 表（列定义见 §2.2.12）。
清理：后台协程每 6 小时删一次超过保留期的行；启动时先清一次。

#### 5.2.4 查询与聚合

`GET /api/v1/admin/ops/metrics?range=1h|3h|6h|12h|1d|3d|7d` 返回当前值与时间序列。

序列在服务端按范围分桶（前端只画图，不做聚合）：

| 范围 | 桶宽 | 点数 |
|---|---|---|
| `1h` | 30 秒 | 120 |
| `3h` | 1 分钟 | 180 |
| `6h` | 2 分钟 | 180 |
| `12h` | 5 分钟 | 144 |
| `1d` | 10 分钟 | 144 |
| `3d` | 30 分钟 | 144 |
| `7d` | 1 小时 | 168 |

桶内取平均值。取不到数据时返回空数组，**不返回占位值**。

### 5.3 日志

#### 5.3.1 实时查看

页面上只有「查看日志」按钮：点开弹窗才建立 SSE 连接，关掉弹窗就断开——
没人盯着的时候不占着长连接。

`internal/log` 的日志器带一个广播中心（Hub）：每写出一行日志，就给所有订阅者推一份，
带自增序号与固定长度的环形缓冲。

订阅时可以带游标（客户端最后收到的序号）：游标落在环形缓冲内就补齐这段，
落在缓冲外说明有行被挤掉了，响应里带 `missed` 标记——**客户端必须知道自己漏了行**。

序号不连续时客户端能发现缺口，重新用旧游标订阅即可补齐。

界面上每次打开弹窗都从缓冲开头收（日志区先清空），重连重放的旧行按序号丢弃：
用户要看的是"最近发生了什么"，不是上次关窗时的续传位置。

`GET /api/v1/admin/ops/logs/stream` 是 SSE 端点，事件类型：

| 事件 | 数据 | 含义 |
|---|---|---|
| `line` | `{"seq":123,"text":"..."}` | 一行日志 |
| `missed` | `{"missed":true}` | 环形缓冲里已经没有客户端要的那段了 |

环形缓冲 512 行。订阅者消费慢时新行会被丢弃，序号出现跳变——客户端据此重订阅补齐。

#### 5.3.2 文件列表与下载

这两项留在页面上（不随弹窗开关）：文件日志开启时列出历史日志文件供下载。

- `GET /api/v1/admin/ops/logs` — 日志文件列表（文件名、大小、修改时间）。
- `GET /api/v1/admin/ops/logs/download?name=<文件名>` — 下载单个日志文件。

文件列表与下载按**当前设置快照**的 `logging.file.dir` + `logging.file.filename` 匹配，
不接受路径分隔符，不越出日志目录。日志文件输出没开（`logging.output=console`）时，
列表为空并说明原因。

⚠️ 日志写入器在实例启动时构造一次，运行期不重建；而日志项是 T1（见
§4.1.2），所以改了目录或文件名之后、要重启之前，
这两项目录与日志器实际写入的位置并不一致。

### 5.4 配置文件备份与回滚

界面区块从「系统设置」页迁到运维页，后端端点不变（`/api/v1/config/*`），
它们本来就是配置域的接口。回滚会清掉设置表里 `database.*` / `cache.*` /
`storage.*` / `mail.*` / `ldap.*` 的行并重启实例，规则见 §4.5。

### 5.5 重启实例

`POST /api/v1/admin/ops/restart` 让进程给自己发 SIGTERM 优雅退出，
容器编排（`restart: unless-stopped`）再把它拉起来。

跟配置回滚后的重启是同一条路径（`webapp.App.Restart`）：数据库连接、缓存、存储、
邮件这些按启动配置构造的依赖，只有重启才会重建。

响应 `200 {"restarting": true}`；客户端要等实例重新可用（`GET /readyz`）再拉数据，
超时按 `restart_timeout` 报。

⚠️ 重启会中断所有在途请求与进行中的长连接（SSE 日志流会断，浏览器自动重连）。

### 5.6 设置项

运维相关的两个设置项（`ops.metrics_interval_seconds` / `ops.metrics_retention_days`）
以 §4.2 的清单为准。

### 5.7 HTTP 契约

端点契约以 [04-api.md](./04-api.md) §11 为准，这里只列总览：

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/v1/admin/ops/metrics?range=1h\|3h\|6h\|12h\|1d\|3d\|7d` | 管理员 | 当前值 + 分桶后的时间序列 |
| `GET /api/v1/admin/ops/logs` | 管理员 | 日志文件列表 |
| `GET /api/v1/admin/ops/logs/stream` | 管理员 | SSE 实时日志 |
| `GET /api/v1/admin/ops/logs/download?name=` | 管理员 | 下载日志文件 |
| `POST /api/v1/admin/ops/restart` | 管理员 | 重启实例 |

`range` 取值非法回 `400 invalid_request`。`name` 非法（含路径分隔符或穿越）或不在日志文件列表里
回 `400 invalid_request`。
