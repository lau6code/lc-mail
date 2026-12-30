# 05 · 邮件服务

本文是 lc-mail **邮件服务业务域**的权威规格：收信（SMTP）、邮箱（Web 邮箱）、
收信规则、外发（MX 直投 / 中继）、POP3 / IMAP 的数据模型、设置项、HTTP 契约与运行期行为。

来源是 [PMail](https://github.com/Jinnrry/PMail) 的邮件服务实现。**抄的是能力，不是代码**：
数据模型、路由、错误契约、认证方式一律按本仓约定重写，PMail 的 ORM、插件框架、
`HTTP 200 + errorNo` 响应格式一律不引入。

---

## 1. 边界

### 1.1 邮件服务做什么

- 收信：SMTP 25 监听，SPF / DKIM 校验，入库，投递审计；另有 587 / 465 提交端口
  （465 走隐式 TLS）供已认证的客户端发信。
- 邮箱：Web 邮箱（收件箱 / 广告箱 / 发件箱 / 已删除 / 垃圾箱 / 自定义文件夹）、已读未读、
  附件下载、删除、移动。
- 外发：MX 直投（含多 MX 故障转移），或经中继服务器投递。
- 收信规则：按 发件人 / 收件人 / 主题 / 正文 条件匹配，执行 标记已读 / 删除 / 移动 / 转发。
- 拒收规则：管理员维护的实例级全局规则 + 用户自己的个人规则，按 发件域名 / 发件邮箱 / 发件 IP 拒收外来邮件；全局在 `MAIL` 阶段整封拒收，个人在 `RCPT` 阶段只拒对应收件人，对任一收件人取并集（不进任何邮箱）。
- POP3（110，配了证书支持 STLS）、POP3S（995，隐式 TLS）与 IMAP（993，隐式 TLS）：让第三方客户端访问同一个邮箱。

### 1.2 邮件服务不做什么

- 不做邮件账户体系：邮箱归属于**平台用户**（见 §3.2），不另立账号密码。
- 不做插件进程外框架：PMail 的 `hooks/`（Unix socket + 独立进程）不引入。
  当前实现没有邮件处理扩展点（见 §7）。
- 不做 UTF-7 编解码：PMail 的 `utils/utf7` 无任何消费点，是死代码。
- 不做定时发信：PMail 的 `email.cron_send_time` 字段从未被读取。
- 不接管既有 `mail.*` 设置：见 §1.3。

### 1.3 与既有 `mail.*` 通道的分工

既有 `mail.smtp_*`（`internal/service/settings/settings_defs.go` 的 `mailSettingDefs`）是
**系统发信通道**：只服务于二次认证验证码与口令重置码，走单一 SMTP 服务器，无收信能力。

邮件服务域有自己的一组设置（`mail_server.*`，见 §4），包含收信域名、监听端口、
外发策略与 DKIM 私钥。两组设置互不干扰：

| | `mail.*`（既有） | `mail_server.*`（本域） |
|---|---|---|
| 用途 | 2FA 验证码、口令重置码 | 收信、邮箱、外发、DKIM |
| 方向 | 只发不收 | 收 + 发 |
| 数量 | 一个服务器 | 收信域名列表 + 外发策略（直投或中继） |

两者都要能发信时，各自连各自的服务器，互不代替。

---

## 2. 依赖与取舍

新增第三方依赖（全部纯 Go，无 CGO）：

| 库 | 用途 | 取舍 |
|---|---|---|
| `github.com/emersion/go-smtp` | SMTP 服务端框架 | 必须 |
| `github.com/emersion/go-message` | MIME 解析与组装 | 必须 |
| `github.com/emersion/go-msgauth` | DKIM 验证（收信）与签名（外发） | 必须 |
| `github.com/mileusna/spf` | SPF 评估（含 DNS TXT 查询） | 必须 |
| `github.com/microcosm-cc/bluemonday` | HTML 消毒 | 必须：Web 邮箱渲染 HTML 是 XSS 硬需求 |
| `github.com/emersion/go-sasl` | SASL PLAIN / LOGIN 服务端 | 必须（POP3 / IMAP 认证复用） |
| `github.com/emersion/go-imap/v2` | IMAP 服务端框架（`imapserver`） | 必须；**锁定 v2.0.0-beta.5**（beta 版，升级前先看 API 变更） |

**不引入**：`xorm`（本仓用手写 SQL + `database/sql`）、`github.com/Jinnrry/gopop`
（个人库、2023 年停更，POP3 用 `net/textproto` 自实现）、
`github.com/dlclark/regexp2`（规则正则改用标准库 `regexp`，规则语法随之收窄为 RE2）。

**从 PMail 搬过来但必须修掉的两个安全问题**：

- `utils/smtp` 的隐式 TLS 分支用了 `InsecureSkipVerify: true` —— 外发一律校验证书。
- `dto/parsemail` 的 DKIM 验证对测试域直接返回 true —— 这是后门，不搬。

---

## 3. 数据模型

表结构写在 `internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql`（三方言各一份），
迁移在实例启动时自动执行（`store.migrateHandle`）。
新表名必须登记进 `internal/store/tablenames.go` 的 `logicalTables`。

约定：时间戳一律 unix 秒（INTEGER / BIGINT）；布尔在 sqlite / mysql 存 0/1，postgres 用 BOOLEAN。

### 3.1 `mail_messages` —— 邮件本体

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | 邮件 ID |
| `direction` | 整数 | 0 = 收信，1 = 发信 |
| `subject` | 文本 | 主题（已消毒） |
| `from_name` | 文本 | 发件人显示名 |
| `from_address` | 文本 | 发件人地址 |
| `reply_to` | 文本 | 回复地址 |
| `to_address` | 文本 | 收件人（JSON 数组） |
| `cc_address` | 文本 | 抄送（JSON 数组） |
| `bcc_address` | 文本 | 密送（JSON 数组） |
| `text_body` | 文本 | 纯文本正文 |
| `html_body` | 文本 | HTML 正文（已消毒） |
| `size_bytes` | 整数 | 原始报文大小 |
| `message_id` | 文本 | RFC 5322 Message-ID |
| `spf_pass` | 布尔 | SPF 校验结果 |
| `dkim_pass` | 布尔 | DKIM 校验结果 |
| `delivery_error` | 文本 | 外发失败原因；空串 = 没有失败 |
| `received_at` | 整数 | 收信时间 |
| `sent_at` | 整数 | 发信时间 |
| `recalled_at` | 整数 | 撤回时间（unix 秒）；0 = 未撤回。只有发件人的副本会有这个值 |
| `created_at` / `updated_at` | 整数 | 建档 / 更新时间 |
| `created_by` / `updated_by` | 外键 → `users(id)` | 操作者 |

正文与附件**不放这张表**：正文留表里，附件走文件存储服务（§3.5）。

### 3.2 `mail_message_recipients` —— 收件关联

一封邮件对多个收件人各一行。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | |
| `message_id` | 外键 → `mail_messages(id)` | 邮件 ID |
| `user_id` | 外键 → `users(id)` | 收件人（平台用户 ID） |
| `folder` | 文本 | 所在文件夹：`inbox` / `ads` / `sent` / `deleted` / `junk` 或自定义文件夹 ID |
| `is_read` | 布尔 | 已读 |
| `status` | 整数 | 0 = 正常，1 = 已删除，2 = 垃圾 |
| `created_at` | 整数 | 关联创建时间 |

唯一键 `(message_id, user_id)`。

**邮箱归属**：一个平台用户对应一个站内邮箱，地址是 `用户名@主域名`：
主域名取 `mail_server.domains` 里的第一个。归属只看用户名，与 `users.email` 无关。
系统文件夹用固定字符串（`inbox` / `ads` / `sent` / `deleted` / `junk`），
自定义文件夹用 `mail_folders.id` 的十进制字符串 —— 两者用同一个字段，
靠 `folder` 是不是纯数字区分。

### 3.3 `mail_folders` —— 自定义文件夹

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | |
| `user_id` | 外键 → `users(id)` | 归属用户 |
| `name` | 文本 | 文件夹名 |
| `parent_id` | 整数 | 父文件夹；0 = 顶层 |
| `created_at` / `updated_at` | 整数 | |

### 3.4 `mail_rules` —— 收信规则

与 §6.5 的规则能力一起建表（`0001_init.sql`）。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | |
| `user_id` | 外键 → `users(id)` | 归属用户 |
| `name` | 文本 | 规则名 |
| `priority` | 整数 | 数值大者先执行 |
| `enabled` | 布尔 | 是否启用 |
| `conditions` | 文本 | 条件 JSON（见 §6.5） |
| `actions` | 文本 | 动作 JSON（见 §6.5） |
| `forward_fail_count` | 整数 | 转发失败次数，成功转发一次即清零 |
| `forward_last_error` | 文本 | 最近一次转发失败原因；空串 = 没有失败 |
| `forward_last_error_at` | 整数 | 最近一次转发失败时间（unix 秒）；0 = 没有失败 |
| `created_at` / `updated_at` | 整数 | |

转发失败统计三列随规则表一起建（见 `0001_init.sql`）。

### 3.5 `mail_attachments` —— 附件

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | |
| `message_id` | 外键 → `mail_messages(id)` | 所属邮件 |
| `file_id` | 外键 → `files(id)` | 文件存储服务里的文件 ID |
| `filename` | 文本 | 原始文件名 |
| `content_type` | 文本 | MIME 类型 |
| `size_bytes` | 整数 | 大小 |
| `created_at` | 整数 | |

附件二进制存**文件存储服务**（`internal/storage`），邮件表只存引用。
PMail 把附件 base64 塞进 `email.attachments` longtext 的做法不采用：
30MB 邮件会变成 40MB 单行文本，写放大且无法按需读取。

### 3.6 `mail_reject_rules` —— 拒收规则

命中规则的外来邮件在 SMTP 收信阶段被拒收（`550`），不落库、不进任何邮箱。
表结构写在 `internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql`。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | 条目 ID |
| `kind` | 文本 | `domain` / `email` / `ip` |
| `value` | 文本 | 取值：域名 / 邮箱 / IP 或 CIDR。域名与邮箱统一小写存储 |
| `note` | 文本 | 备注 |
| `enabled` | 布尔 | 是否启用 |
| `created_at` / `updated_at` | 整数 | 建档 / 更新时间 |
| `created_by` | 外键 → `users(id)` | 操作者 |

`(kind, value)` 唯一：同类型同取值不重复建，重复建回 `400 mail_reject_rule_invalid`。

### 3.7 `mail_user_reject_rules` —— 个人拒收规则

归属用户本人的拒收规则，命中只在对应收件人的 `RCPT` 阶段拒收。表结构写在
`internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql`。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 主键自增 | 规则 ID |
| `user_id` | 外键 → `users(id)` | 归属用户 |
| `kind` | 文本 | `domain` / `email` / `ip` |
| `value` | 文本 | 取值：域名 / 邮箱 / IP 或 CIDR。域名与邮箱统一小写存储 |
| `note` | 文本 | 备注 |
| `enabled` | 布尔 | 是否启用 |
| `created_at` / `updated_at` | 整数 | 建档 / 更新时间 |

`(user_id, kind, value)` 唯一：同一用户不重复建；不同用户可以建相同取值。重复建回 `400 mail_reject_rule_invalid`。

### 3.8 `mail_user_settings` —— 用户邮件设置

归属用户本人的邮件偏好，与 `users` 一对一。表结构写在
`internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql`。

| 列 | 类型 | 说明 |
|---|---|---|
| `user_id` | 主键，外键 → `users(id)` | 归属用户 |
| `keep_sent_copy` | 布尔 | 发信是否在「已发送」留副本，默认保留 |
| `updated_at` | 整数 | 更新时间（unix 秒） |

库里没有行 = 用户从未配置，各项取默认值；这与查询失败是两回事，后者直接让发信失败。

---

## 4. 设置项

组 `mail_server`，全部在 `internal/service/settings/settings_defs.go` 的 `mailServerSettingDefs()`
注册，并在 `internal/config/types.go`、`default.go`、`env.go`、`validate.go` 补齐对应字段。

| 键 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `mail_server.domains` | strings | `[]` | 收信域名列表。空 = 不收信。第一个域名是主域名 |
| `mail_server.smtp_port` | int | `25` | 收信端口 |
| `mail_server.submission_port` | int | `587` | 提交端口（已认证的发信客户端）；`0` = 不监听 |
| `mail_server.smtps_port` | int | `465` | SMTPS 提交端口（隐式 TLS，已认证的发信客户端）；`0` = 不监听；非 0 时必须配证书 |
| `mail_server.imap_port` | int | `993` | IMAP 端口（隐式 TLS）；`0` = 不监听；非 0 时必须配证书 |
| `mail_server.pop3_port` | int | `110` | POP3 端口（明文口，配了证书支持 STLS）；`0` = 不监听 |
| `mail_server.pop3s_port` | int | `995` | POP3S 端口（隐式 TLS）；`0` = 不监听；非 0 时必须配证书 |
| `mail_server.max_message_bytes` | int | `26214400` | 单封邮件大小上限（字节） |
| `mail_server.max_recipients` | int | `50` | 单封邮件收件人数上限；`0` = 不限制 |
| `mail_server.spam_filter_level` | int | `0` | 0 不过滤；1 SPF+DKIM 均失败丢弃；2 SPF 失败丢弃；3 DKIM 失败丢弃 |
| `mail_server.ad_keywords` | strings | `["广告","推广","促销","优惠码","限时","秒杀","特价","折扣","退订","unsubscribe","promotion","discount","advertisement"]` | 广告邮件的判定关键词；标题或正文命中任一即进广告箱；留空 = 不做广告归类 |
| `mail_server.outbound_mode` | string | `direct` | `direct` = MX 直投；`relay` = 经中继投递 |
| `mail_server.relay_host` | string | `""` | 中继主机；`outbound_mode=relay` 时必填 |
| `mail_server.relay_port` | int | `587` | 中继端口 |
| `mail_server.relay_username` | string | `""` | 中继账号；空 = 不认证 |
| `mail_server.relay_password` | string(密文) | `""` | 中继口令。**密文存储，API 响应打码** |
| `mail_server.relay_security` | string | `starttls` | 中继传输安全：`none` / `starttls` / `tls` |
| `mail_server.plaintext_fallback` | bool | `true` | 直投时是否允许明文回退（关掉后只走 STARTTLS / 隐式 TLS） |
| `mail_server.dkim_selector` | string | `""` | DKIM 选择器；与私钥同时为空 = 不签名 |
| `mail_server.dkim_private_key` | string(密文) | `""` | DKIM 私钥（PEM）。**密文存储，API 响应打码** |
| `mail_server.certificate_mode` | string | `""` | 证书取得方式：空串 = 自己放证书；`http` = 自动签发（HTTP-01 挑战） |
| `mail_server.tls_cert` | string | `""` | 证书文件路径。用于提交端口与 POP3 的 STARTTLS、IMAP、SMTPS 与 POP3S 的隐式 TLS；空 = 不提供 STARTTLS |
| `mail_server.tls_key` | string | `""` | 证书对应的私钥文件路径 |

密文项还要登记进 `internal/config/secrets.go` 的 `credentialPaths`，
否则会明文落进 `application.yaml`。

`certificate_mode` 非空时，证书由 `internal/cert` 用 ACME 签发，落在
`<dataDir>/config/tls/`（证书、私钥、签发机构证书），`tls_cert` / `tls_key` 由服务端写成这两个路径；
自动续签、签发流程与 DNS 记录清单见 [02-platform.md](./02-platform.md) §1.5.6。

`outbound_mode` 的取值范围与 `relay_host` 的必填关系在 `internal/config/validate.go` 校验。
**生效时机**：`domains` / `smtp_port` / `submission_port` / `smtps_port` / `imap_port` / `pop3_port` / `pop3s_port` /
`tls_cert` / `tls_key` 在服务启动时读取，标 `TierRestart`（改动需重启实例）；
`max_message_bytes` / `max_recipients` / `spam_filter_level` 每封信现取快照，
标 `TierHot`。外发参数（`outbound_mode` / `relay_*` / `plaintext_fallback` / `dkim_*`）每封信现取，
标 `TierHot`；`dkim_private_key` / `relay_password` 是密文项。

**设置项按期注册**：设置项在对应能力上线时才注册进
`settings_defs.go`，没有消费点的设置项不提前注册（改了不生效等于假开关）。
上表按期拆分如下：

| 期 | 设置项 |
|---|---|
| 1 | `domains`、`smtp_port`、`max_message_bytes`、`max_recipients`、`spam_filter_level` |
| 2 | `outbound_mode`、`relay_host`、`relay_port`、`relay_username`、`relay_password`、`relay_security`、`plaintext_fallback`、`submission_port`、`smtps_port`、`dkim_selector`、`dkim_private_key`、`tls_cert`、`tls_key` |
| 3 | 无（自定义文件夹与收信规则不引入设置项） |
| 4 | `imap_port`、`pop3_port`、`pop3s_port` |
| 5 | 无（邮件保留期清理未实现） |
| 6 | 无（拒收规则不引入设置项） |
| 7 | 无（转发增强不引入设置项） |
| 8 | `ad_keywords` |

---

## 5. 收信（SMTP）

### 5.1 监听

- `mail_server.smtp_port`：明文 SMTP，接收外部投递。
- `mail_server.submission_port`：提交端口，已认证的发信客户端用它把信交给本实例。
  端口为 `0` 时不监听。
- `mail_server.smtps_port`：SMTPS 提交端口（隐式 TLS），与提交端口同一条链路。
  端口为 `0` 时不监听；非 `0` 时必须配证书，缺了启动失败。
- 只在 `mail_server.domains` 非空时监听。
- 端口占用、监听失败 → **启动失败并报错**，不降级成"不收信"。

### 5.2 会话流程

用 `github.com/emersion/go-smtp`：

1. `NewSession`：记日志 ID 与远端地址。
2. `AuthMechanisms` / `Auth`：仅提交端口（587 / SMTPS 465）要求认证（PLAIN / LOGIN）；
   25 端口不认证（外部投递本来就不认证）。认证规则见 §6.6 客户端认证：
   账号 = `users.username`（或站内邮箱地址形式），凭据 = 登录口令或读写个人令牌。
3. `Mail` / `Rcpt`：记录信封发件人与收件人。收件人数超过 `max_recipients` 直接拒（`452`，`max_recipients` 为 0 时不限人数）。
4. `Data`：读入报文（超过 `max_message_bytes` 拒收），走 §5.3。

一行（正文行与命令行共用同一个计数器）的字节上限是 1 MiB。RFC 5321 规定正文行不超过
1000 字节，但真实邮件常有更长的行（未折行的 JSON 正文、整段没断行的正文），
按 RFC 上限收信会把正常邮件整封拒掉。上限不能取消：取消后未认证的连接能用一条超长行
把服务端内存吃满。超过上限的报文回 `552`（永久失败），不是 `451`——
行过长是报文本身的问题，重试不会变，回 `451` 会让对端一直重试同一封发不进来的信。

一期的 25 端口不做认证，会话一律走收信路径。
提交端口（587 / 465）与「已认证会话发信 = 外发」见 §6.4。
### 5.3 收信处理

```
Data
 ├─ 1. 解析 MIME（go-message）：主题、发件人、收件人、正文、附件
 ├─ 2. 消毒（bluemonday）：主题、发件人名、地址、HTML 正文
 ├─ 3. 拒收判定（§6.7）：信封发件人与远端 IP 命中拒收规则 → 550，不落库
 ├─ 4. SPF 校验（mileusna/spf）：私网来源直接通过
 ├─ 5. DKIM 校验（go-msgauth）：校验失败即视为未通过
 ├─ 6. 伪造判定：发件人域名 ∈ mail_server.domains 且 SPF 未通过 → 强制 dkim_pass=false
 ├─ 7. 收件人解析：地址域名 ∈ mail_server.domains → 本地部分匹配 users.username
 ├─ 8. 未知收件人：按 spam_filter_level 决定丢弃或转交管理员（§5.4）
 ├─ 9. 广告归类：标题或正文命中 ad_keywords → 收件人落在广告箱，否则落在收件箱
 ├─ 10. 入库：mail_messages 一行 + 每个收件人一行 mail_message_recipients
 ├─ 11. 附件写文件存储服务，写 mail_attachments
 └─ 12. 跑收信规则（§6.5）
```

拒收判定实际发生在 `MAIL` 阶段（信封发件人与对端 IP 在那时已确定），在上面的
`Data` 之前就返回 `550`，不读报文。

收信会话的应答码：

| 情形 | 应答 |
|---|---|
| 命中全局拒收规则（`MAIL` 阶段） | `550`「发件方在拒收规则中」 |
| 命中个人拒收规则（`RCPT` 阶段） | `550`「发件方在拒收规则中」，只拒这个收件人 |
| 收件人数超过 `max_recipients` | `452` |
| 报文中有一行超过 1 MiB | `552` 永久失败，不让对端反复重试 |
| 查拒收规则 / 收件人归属失败 | `451` 临时失败，不放行 |
| 收件域名不是本域的收信域名 | `550` |
| 未知收件人且命中丢弃条件 | `550` |
| 未知收件人且找不到管理员可转交 | `550` |
| 解析或落库失败 | `451` 临时失败，让对端重试 |

个人拒收判定发生在 `RCPT` 阶段：把收件人解析成邮箱归属用户后，查该用户启用中的个人规则，
命中则只对这个收件人回 `550`（「发件方在拒收规则中」），同一会话的其他收件人继续；
收件人解析不出归属用户时不判个人规则，照常进入后续未知收件人流程。

### 5.4 未知收件人与投递失败

- 未知收件人且 `spam_filter_level` 命中丢弃条件 → 拒收（`550`），不落库。
- 未知收件人且未命中 → 转交管理员（收件人 = 管理员用户），落库并记审计日志。
- 找不到任何管理员 → 拒收并报错（不静默丢弃）。
- 入库失败 → `451`（临时失败），让对端重试；**不能回成功**。
- 已经落库但后续步骤失败（如附件写盘失败）→ 邮件保留，附件缺失在 `mail_attachments`
  里少一行，并在日志里记错误；不把整封邮件判成收信失败。

### 5.5 广告箱

「广告箱」是系统文件夹（`ads`），所有人的侧栏里默认都有，不可改名、不可删除，
IMAP 里叫 `Ads`。收件关联状态是**正常**——广告信仍是正常邮件，只是不在收件箱，
可以正常标记已读、移动、转发。

收信时按 `mail_server.ad_keywords` 判定：标题或正文（含 HTML 文本）里包含任一关键词
（大小写不敏感的子串）就算广告，该收件人的邮件落在广告箱，否则落在收件箱。
关键词列表留空表示不做广告归类。

边界：

- 只管**收信**。发信、本域内互发、转发出来的副本都不判定。
- 不对既有邮件补跑：改关键词只影响之后收到的信。
- 与未知收件人的处理互不干扰：先按 §5.4 决定丢弃还是转交管理员，判定为广告的邮件
  转交管理员时同样落在管理员的广告箱。
- 判定只有「关键词子串命中」这一条规则，不做广告识别模型或打分。
- 关键词是实例级设置，不做每个用户各自的关键词表。
- 广告箱不做自动清理——邮件保留期清理是整实例统一策略。

### 5.6 投递审计

收信结果进日志（`log/slog`）：远端地址、发件人、收件人、SPF/DKIM 结果、最终去向
（落库 / 丢弃 / 转交管理员）、耗时。不另建审计表 —— 邮件本身与
`operation_audits` 已能覆盖"谁在什么时候收到了什么"。

---

## 6. 外发、规则与客户端访问

### 6.1 外发路径

`outbound_mode=direct`（MX 直投）：

1. 按收件人域名分组，每组一次 SMTP 连接、一次 DATA、多条 RCPT。
2. `net.LookupMX` 查 MX；查不到则退回 `smtp.<domain>:25`，并记录查询错误。
3. 同一域名的多个 MX 按优先级依次尝试；**5xx 永久错误立即停止换 MX**
   （收件人层面拒绝，换主机也不会成功）。
4. 传输顺序：25 STARTTLS → 587 隐式 TLS → 465 隐式 TLS → 25 明文。
   **明文回退必须可关闭**，由 `mail_server.plaintext_fallback` 控制；
   默认允许（很多自建域名的 MX 只有明文 25）。
5. 证书 hostname 不符时，按证书 SAN 重算 SNI 再试一次。

`outbound_mode=relay`（中继投递）：整封邮件一次交给 `relay_host:relay_port`，
按 `relay_security` 决定传输方式。

两条路径都不做"失败后退回另一条"：配置了哪种就只用哪种，投递失败如实报错。

### 6.2 写信（发信入口）

发信有两条入口，**共用同一条投递链路**：

- 写信页（`POST /api/v1/mail/messages`，见 §8.1）。
- 提交端口（`mail_server.submission_port` / `mail_server.smtps_port`）上的已认证 SMTP 会话。

两者的共同约束：

- 发件人**固定取当前用户的站内邮箱地址**（`用户名@主域名`，主域名 = `mail_server.domains` 的第一个），
  客户端不能自选发件人（提交端口忽略报文里的 `From`）。`users.email` 与发信地址无关，
  它只用于系统通知邮件与口令重置邮件。
- 没有配置收信域名 → 拼不出发件人地址，拒绝发信（`mail_from_unusable`）。
- 收件人域名 ∈ `mail_server.domains` → **本地投递**：不外发，直接给收件人落一封
  `direction=0` 的收信记录（发件人 = 发起用户的地址），同时给发起用户留一份
  `direction=1`、文件夹 `sent` 的副本（该用户保留发件副本时）。
- 收件人域名 ∉ `mail_server.domains` → 走 §6.1 的外发链路（直投或中继）。
- 一封邮件可以同时含本地与外部收件人：本地部分落库，外部部分外发；
  外部部分投递失败 → 整封记为投递失败（`delivery_error` 写明失败原因）。
- 收件人上限沿用 `mail_server.max_recipients`（含 cc/bcc），该值为 0 时不限人数。
- 附件：从文件存储服务里取字节拼进 MIME 报文；附件字节不进邮件表（§3.5）。

是否保留发件副本由发件用户的 `mail_user_settings.keep_sent_copy` 决定（默认保留，
见 §3.8）：

- 保留：成功落 `direction=1`、`folder=sent`、`sent_at` 写时间、`delivery_error` 为空；
  失败同样落库，`delivery_error` 写失败原因，HTTP 返回 `502 mail_delivery_failed`。
- 不保留：成功与失败都不落发件副本；失败仍以 `502 mail_delivery_failed`（或提交端口的
  SMTP 错误码）如实报错。提交端口把失败原因写进 SMTP 错误文本回给客户端；Web 写信的
  502 响应只回固定文案与 `details`，失败原因由投递链路记进运行日志留档。

两条发信入口（Web 写信、提交端口）共用这条判定。读取该设置的库查询失败时本次发信直接
失败，不按默认值放行。本域收件人的 `direction=0` 收信记录不受该设置影响。

### 6.3 DKIM 签名

外发时用 `mail_server.dkim_private_key` + `mail_server.dkim_selector` 签名。
私钥或 selector 为空 → 不签名，发信照常进行，并在日志里记明"未签名"，不静默跳过。
私钥是 PEM（PKCS#8 的 RSA 或 Ed25519），解析失败 → 发信失败并报错，
不能当成"没配私钥"悄悄跳过。

本地投递（同域收件人）不签名——报文根本没出网。

### 6.4 提交端口（587 / SMTPS 465）

- `mail_server.submission_port=0` → 不监听；`mail_server.smtps_port=0` → 不监听。
- 两个端口共用同一个提交后端：已认证的发信客户端把信交给本实例，行为完全一致。
- 监听时强制认证：`PLAIN` / `LOGIN`，与 §6.6 同一份客户端认证规则
  （账号 = `users.username` 或 `users.username@收信域名`，凭据 = 登录口令或读写个人令牌）。
- 认证后的会话发信走 §6.2 的同一条链路；未认证就发信 → `530` 拒绝。
- 587 是明文起步 + STARTTLS 升级：`mail_server.tls_cert` 与 `mail_server.tls_key`
  都配置时才提供 STARTTLS，并要求先升级再认证；没配置就是明文 SMTP
  （实例没有别的证书设施，不臆造）。
- SMTPS 465 是隐式 TLS：连接建立即握手 TLS，不广播 STARTTLS，认证无需先升级；
  **必须配置证书**，缺了启动失败（`mail_server_misconfigured`），不存在明文回退。
- 证书换新不用重启：自动续签或重新签发落盘后，这些端口立刻改用新证书（见 §6.6）。
- 提交端口同样受 `max_message_bytes` / `max_recipients` 限制（`max_recipients` 为 0 时不限人数）。

### 6.5 收信规则

规则属于用户本人（`mail_rules.user_id`）。`conditions` 与 `actions` 是 JSON 文本列，形状如下：

```json
{
  "conditions": [
    { "field": "from", "op": "contains", "value": "boss@" },
    { "field": "subject", "op": "regex", "value": "^\\[urgent\\]" }
  ],
  "actions": [
    { "type": "mark_read" },
    { "type": "move", "folder": "12" },
    { "type": "forward", "addresses": ["lau6@example.test", "lc@example.test"], "remove_original": true }
  ]
}
```

**条件**（`conditions` 里的每一项全部满足才命中；至少一条）：

| 字段 `field` | 取值来源 |
|---|---|
| `from` | 发件人地址（`mail_messages.from_address`） |
| `to` | 收件人地址（`to_address` + `cc_address`，逗号拼接） |
| `subject` | 主题 |
| `text` | 纯文本正文 |
| `content` | `text_body` + `html_body` 拼接 |

| 匹配方式 `op` | 行为 |
|---|---|
| `contains` | 大小写不敏感的子串匹配 |
| `equals` | 大小写不敏感的相等匹配（`to` 逐地址比较，命中任一即算） |
| `regex` | 标准库 `regexp`（RE2），不支持回溯类语法；大小写不敏感（`(?i)` 前缀由服务端加） |

`value` 不能为空；`regex` 必须能在保存时编译通过，编译失败 → `400 mail_rule_invalid`。

**动作**（`actions` 里按顺序执行；至少一条）：

| 动作 `type` | 行为 |
|---|---|
| `mark_read` | 把这封邮件标为已读 |
| `delete` | 移入 `deleted` |
| `move` | 移到 `folder` 指定的文件夹（系统文件夹名或本人自定义文件夹 ID）；文件夹必须存在且属于本人 |
| `forward` | 转发到 `addresses` 里的每个地址（外域走 §6.1；本域直接挂到目标用户名下，不外发）；`remove_original` 为 true 时，全部地址投递成功后删掉原件 |

**执行时机与顺序**：

- 邮件落库那一刻同步执行，**不对既有邮件补跑**。
- 只跑 `enabled=true` 的规则；按 `priority` 从大到小，`priority` 相同按 `id` 从小到大。
- **所有命中的规则都执行**（不是命中第一条就停）：每条规则内的动作按 `actions` 的顺序执行。
- 执行对象是「邮件对某个收件人的关联行」：`mark_read` / `delete` / `move` 只改这个收件人的
  `mail_message_recipients` 行，不动别人的。
- 规则执行失败（转发投递失败、自定义文件夹在保存后被删掉）→ 记 **ERROR** 日志并带上规则 ID
  与邮件 ID，**不影响已落库的邮件与收信结果**。不把整封邮件判成收信失败：信已经落库，
  回 451 只会让对端重投、产生重复邮件。
- 规则保存时校验：`name` 非空、`conditions` 与 `actions` 各至少一条、字段与动作类型在枚举内、
  `regex` 能编译、`move` 的目标文件夹属于本人、`forward` 至少有一个目标地址且每个地址格式合法；
  不合法 → `400 mail_rule_invalid`。

**转发的细节**：

- `addresses` 里的地址**逐个独立投递**：本域地址落一封收信记录到目标用户名下，
  外域地址单独拼一封 MIME（含 DKIM 签名）走外发链路。某个地址失败不影响其它地址。
- 转发出来的副本**不触发**目标用户的收信规则，所以 A 转给 B、B 又转给 A 不会成环。
- `remove_original` 为 true 时，**所有地址都投递成功后**才删掉属主这边的收件关联行
  （硬删，回收站不留）；任一地址失败就保留原件——否则会出现信没转出去、原件也没了的情况。
- 转发失败按失败地址数累加到规则的 `forward_fail_count`，并写入 `forward_last_error` 与
  `forward_last_error_at`；一次转发全部成功就把这三个值清零。统计写失败只记 **ERROR** 日志，
  不影响投递结论。规则页展示失败次数、最近失败时间与最近失败原因。
- 库里若留着早期只写单个 `address` 的转发动作，它没有 `addresses`：执行时按转发失败处理
  （记 ERROR 日志并计入失败统计）；规则页把这条规则标红提示「转发动作缺少目标地址」，
  用户改一次即可。

**转发不做的**：

- 不做实例级自动转发（管理员代建、绑定某个账号的全局转发）。规则属于用户本人，
  `admin` 要登录一次把规则建好，之后长期生效。
- 不做转发失败的重试队列与失败通知邮件：失败只记日志与统计，不阻断收信。
- 不做转发报文的重新包装——主题、正文、附件原样转发。
- 不做转发目标的通配符、群发列表、通讯录组。

### 6.6 POP3 / POP3S / IMAP 客户端访问

让第三方邮件客户端读写同一个邮箱。三个端口都在 `domains` 非空时
才监听；端口占用、证书读不出 → **启动失败**（与 SMTP 端口一致，不降级成"不提供"）。

| 端口 | 传输 | 说明 |
|---|---|---|
| `mail_server.imap_port` | 隐式 TLS | `0` = 不监听。**必须**配了 `tls_cert` + `tls_key`，缺了启动失败（`mail_server_misconfigured`） |
| `mail_server.pop3_port` | 明文 + 可选 `STLS` | `0` = 不监听。配了 `tls_cert` + `tls_key` 就提供 `STLS`，并且**要求先 STLS 再认证**；没配证书时允许明文认证 |
| `mail_server.pop3s_port` | 隐式 TLS | `0` = 不监听。**必须**配了 `tls_cert` + `tls_key`，缺了启动失败（`mail_server_misconfigured`）。连接建立即 TLS，不再广播 `STLS` |

提交端口的 STARTTLS、POP3 的 STLS 与 IMAP、SMTPS、POP3S 的隐式 TLS **共用同一份证书**：
自动续签或重新签发落盘后立刻改用新证书，不用重启实例；
已经建好的连接继续用旧证书——换证书不踢已经连上的客户端，这是 TLS 的既有语义。
换不上时报错并记日志，不会只写盘就算换好了。

认证（IMAP / POP3 / 提交端口共用一份，邮件域单一实现 `verifyClientLogin`）：

- 账号 = `users.username`；同时接受站内邮箱地址形式 `users.username@收信域名`，
  域名大小写不敏感。域名不在 `mail_server.domains` 里的不剥，按原样认证，照常失败。
- 凭据二选一：
  - 登录口令：校验走既有 `service/auth`（本地口令 + LDAP），与网页登录同一份；
  - 个人令牌（`lc_` 前缀，Web 用户端令牌页签发）：只接受**读写令牌**，
    只读令牌仅限邮件 HTTP API；令牌属主须与账号一致，否则按凭据错误处理。
- 两种凭据共用同一套按账号的失败退避与锁定（`access.login_fail_limit` /
  `login_lock_seconds`），计数键是剥掉域名后的裸用户名——客户端不管填哪种形态，
  都记在同一个账号的锁定上。

**IMAP**（`github.com/emersion/go-imap/v2` 的 `imapserver`，锁定 v2.0.0-beta.5）：

- 认证：`LOGIN`；不做 `AUTHENTICATE` 系列。
- 邮箱映射（名字按大小写不敏感匹配）：

  | IMAP 邮箱 | 文件夹 |
  |---|---|
  | `INBOX` | `inbox` |
  | `Sent` | `sent` |
  | `Junk` | `junk` |
  | `Trash` | `deleted` |
  | `Ads` | `ads` |
  | 其他名字 | 该用户的自定义文件夹（按 `name` 匹配） |

  五个系统邮箱名是保留名：自定义文件夹不能与它们重名（Web 端与 IMAP 的 `CREATE` / `RENAME` 都拒）。
- `UID` = 该用户在这封邮件上的 `mail_message_recipients.message_id`，也就是 `mail_messages.id`
  （全局单调递增、不复用，不是每用户各自的序号）；序号按 UID 升序排列。
  因为 UID 全局唯一且不复用，`UIDVALIDITY` 固定为 `1`。
- flags：只有 `\Seen` 落库（↔ `is_read`）；`\Deleted` 只在当前会话内有效，`EXPUNGE` 时把标了
  `\Deleted` 的邮件移入 `Trash`，**在 `Trash` 里 `EXPUNGE` 才删掉这封邮件对当前用户的关联行**。
  其余 flag（`\Answered` / `\Flagged` / `\Draft` / 关键字）→ `STORE` 返回 `[CANNOT]` 错误，
  不假装存下来。
- `FETCH`：`UID` / `FLAGS` / `INTERNALDATE` / `RFC822.SIZE` / `ENVELOPE` / `BODY` /
  `BODY[]` / `BODY.PEEK[]` / `BODY[HEADER]` / `BODY[TEXT]` / `BODY[HEADER.FIELDS (...)]` /
  `BODY[...] `（按 MIME 段号取子段）/ `BODYSTRUCTURE`。报文按落库字段重新拼成 MIME
  （与写信同一套拼装，附件从文件存储读），不在库里另存原始报文。
- `SEARCH`：支持 `ALL`、序号 / `UID` 集合、`SEEN` / `UNSEEN`、`DELETED` / `UNDELETED`、
  `SINCE` / `BEFORE` / `ON`、`FROM` / `TO` / `SUBJECT` / `TEXT` / `BODY`（子串、大小写不敏感）。
  其他搜索键 → 返回 tagged `NO`，不假装"没有结果"。
- `LIST` / `LSUB` / `STATUS` / `SELECT` / `EXAMINE` / `CREATE` / `DELETE` / `RENAME` /
  `SUBSCRIBE` / `UNSUBSCRIBE` / `APPEND` / `COPY` / `MOVE` / `NOOP` / `LOGOUT` / `CAPABILITY` / `IDLE`。
  - `CREATE` / `DELETE` / `RENAME` 落 `mail_folders`，校验与 Web 端同一份（重名、保留名、父文件夹）；
    `DELETE` 时里面的邮件移回 `inbox`，不删邮件。系统邮箱不能 `CREATE` / `DELETE` / `RENAME`。
  - `EXAMINE` 打开的邮箱是只读的：`STORE` / `COPY` / `MOVE` 一律回 `[CANNOT]`，`APPEND` 往这个邮箱
    追加也回 `[CANNOT]`；`EXPUNGE` 与 `CLOSE` 不删邮件也不报错（RFC 9051 §6.4.1），
    `PERMANENTFLAGS` 回报为空。只读约束只针对被选中的那个邮箱。
  - `COPY`：复制一封新的 `mail_messages` 行 + 收件关联（附件引用沿用原文件）；`MOVE`：改收件关联的文件夹。
  - `APPEND`：按目标邮箱保存报文（解析 MIME、消毒、附件入文件存储）；存到 `Sent` 时 `direction=1`，其他 `direction=0`。
  - `IDLE`：本服务没有跨连接的变更推送，`IDLE` 一直等到客户端 `DONE`，不发送更新。
- 不做：UTF-7 邮箱名（注册名按 UTF-8 原样）、`CONDSTORE` / `QRESYNC`、ACL、配额。

**POP3**（`net/textproto` 自实现）：

- 命令：`USER` / `PASS`、`CAPA`、`STAT`、`LIST [n]`、`UIDL [n]`、`RETR n`、`TOP n lines`、
  `DELE n`、`RSET`、`NOOP`、`QUIT`、`STLS`（配了证书时）。
- 只看 `inbox` 文件夹。会话开始时按 `message_id` 升序快照，序号从 1 开始；`UIDL` 用 `message_id`。
- `RETR` 返回与 IMAP `BODY[]` 同一份拼装报文；`TOP` 返回全部头 + 正文前 N 行。
- `DELE` 只做会话内标记（`STAT` / `LIST` / 后续 `DELE` 立刻不再计入，但 `RETR` 仍可读）；
  `QUIT` 时把标了删除的邮件移入 `deleted`（Trash），**不永久删除**；`RSET` 清掉标记。
  `QUIT` 时有邮件没能移入已删除，回 `-ERR`（RFC 1939 §6），不回 `+OK`——
  回 `+OK` 会让客户端以为删干净了，下次同步邮件又出现。
- 命令行长度上限 4KB：超限直接断开连接。不限长的话，未认证的连接能用一条超长行把服务端内存吃满。

**POP3S**（995）复用同一套会话实现：连接建立即握手 TLS，`CAPA` 不再广播 `STLS`，
认证前的加密要求照样生效（连接本来就是加密的，直接放行认证）。

---

### 6.7 拒收规则（全局 + 个人）

对任一收件人，生效规则 = 管理员维护的全局规则 ∪ 该用户的个人规则。两类规则都按
发件域名 / 发件邮箱 / 发件 IP 精确匹配，判定顺序都是远端 IP → 信封发件人邮箱 → 信封发件人域名。

**全局规则（`mail_reject_rules`）**：

- 管理员维护，在 SMTP 会话的 `MAIL` 命令阶段判定——此时信封发件人与对端 IP 都已确定，拒收发生在读报文之前。
- 命中 → 整封回 `550`「发件方在拒收规则中」，不落库、不进任何邮箱。
- 每次 `MAIL` 查一次库取启用中的条目；查库失败 → 回 `451` 临时失败并记 ERROR 日志，**不放行**。

**个人规则（`mail_user_reject_rules`）**：

- 用户本人在「拒收规则」页维护，只作用于自己的邮箱；用户没有管理全局规则的能力。
- 在 `RCPT` 阶段判定：把信封收件人解析成邮箱归属用户，查该用户启用中的个人规则；命中 → 只对这个收件人回 `550`「发件方在拒收规则中」，不把该地址加入收件人列表，其他收件人照常。
- 每个 `RCPT` 查一次库取该用户启用中的条目；查库或规则编译失败 → 回 `451` 临时失败并记 ERROR 日志，**不放行**。
- 收件人解析不出归属用户（未知收件人）时不判个人规则，继续既有未知收件人流程（丢弃或转交管理员）；转交管理员时不套用管理员的个人规则。

**共同约束**：

- 域名与邮箱**精确匹配**（`example.com` 不挡 `mail.example.com`）；IP 支持单个 IP 与 CIDR 网段（`1.2.3.0/24`）。
- 命中文案固定「发件方在拒收规则中」，不透露命中哪一条、不回显命中的取值。
- 信封发件人为空（`<>`，退信）时只按 IP 判定。
- 只作用于 25 端口的收信会话。提交端口（587）发件人固定取认证用户的站内邮箱地址，不查任何拒收规则；本域互发与转发副本不查。
- 全局规则的增删改记操作审计（`operation_audits`）；个人规则变更随用户端接口走既有审计中间件；拒收事件记运行日志（远端地址、信封发件人、收件人、命中类型）。

**拒收规则不做的**：

- 不按报文头 `From`、主题、正文判定——那要等 `DATA` 读完报文，是另一套策略。
- 不做子域连带（`example.com` 不挡 `mail.example.com`），域名与邮箱只精确匹配。
- 不做 IP 规则的模糊匹配（如 `1.2.3.*`），只支持单个 IP 与 CIDR 网段。
- 不做规则的独立生效时间与独立匹配表达式：规则只有「类型 + 取值 + 备注 + 启用开关」。
- 用户不能编辑或删除全局规则；管理端也看不到与全局规则无关的其他用户的个人规则。
- 个人规则不作用于本域互发、转发副本与提交端口发信——它们不走 25 端口的收信会话，
  边界与全局规则一致。
- 解析不出归属用户的收件人没有个人规则可判，仍按 `spam_filter_level` 决定丢弃或转交管理员；
  转交管理员时不套用管理员本人的个人规则（规则属于「被投递的收件人」）。

### 6.8 撤回发出去的信

发件人可以撤回自己发出去的信（`POST /api/v1/mail/messages/{id}/recall`）。

- **外发是同步的**：写信用例在返回前就把报文交给了对端 MX，SMTP 层面没有撤回窗口。
  所以撤回只对**站内收件人**成立——他们的收信副本在本实例库里，撤得回来。
- 站内收件人的副本是同一封报文落的那条收信记录（`direction = 0`，与发件人副本靠
  RFC Message-ID 对上）。撤回 = 把那条记录的收件关联行移进已删除，并给发件人的副本
  记下 `recalled_at`。
- 站外收件人撤不回来：结果里逐个收件人说明谁撤回来了、谁没有以及原因
  （`{address, recalled, reason}`）。撤回来了的那条**不带** `reason` 字段（该字段是 `omitempty`）。
- 一个站内收件人都没撤回来时回 `409 mail_recall_not_possible`，`details` 带上同样的
  逐个结果——不能回一句「失败」让调用方猜是哪几个收件人。
- 只能撤回自己的发信邮件：收信邮件按「不是发出去的信」处理，同样回 `409`。
- 用户设置不保留发件副本时，发出的信没有「已发送」记录，也就没有撤回入口。

---

## 7. 扩展点

当前实现**没有**邮件处理扩展点：收信与外发的流程写死在服务层，没有可供外部插入的钩子接口。

不引入 PMail 的进程外插件框架（Unix socket + 独立二进制）：与本仓"单二进制"形态冲突，
且插件接口签名绑定 PMail 的模型类型。

---

## 8. HTTP 契约

路径前缀 `/api/v1/mail`，全部需要登录（`g.Login`），只读端点允许只读令牌
（`g.ReadOnlyToken`），写端点要读写令牌（`g.ReadWriteToken`）。所有端点都要 `g.SetupDone`
（初始化没做完之前，邮件端点一律不开放）。

用令牌调用邮件 API 的完整用法见 §8.2。

### 8.1 端点

| 方法 | 路径 | 说明 | 响应 |
|---|---|---|---|
| GET | `/messages` | 邮件列表。查询参数 `folder`（默认 `inbox`）、`page`、`page_size`、`q`（关键词，匹配主题/发件人/正文） | `{items: [], total, page, page_size}` |

**响应项**：邮件本体（`mail_messages` 的列）+ `is_read`（当前用户在这封邮件上的已读状态）
+ `attachments`（附件元信息数组，没有附件时是 `[]`）。
列表用一次查询取邮件与收件关联（含 `is_read`）、再一次查询批量取这页邮件的附件，不逐条查。
| GET | `/messages/{id}` | 邮件详情（含正文、附件清单） | 邮件对象 |
| POST | `/messages/{id}/read` | 标记已读 / 未读。体 `{read: bool}` | 204 |
| DELETE | `/messages/{id}` | 删除（移到已删除；已在「已删除」里的再删 = 彻底删除） | 204 |
| POST | `/messages/{id}/move` | 移动。体 `{folder: "inbox" \| "<folder_id>"}` | 204 |
| POST | `/messages/{id}/recall` | 撤回自己发出去的信（见 §6.8） | 200 `{recalled_at, recipients: []}` |
| POST | `/messages/batch` | 批量处理。体 `{ids: [1,2], action: "read" \| "unread" \| "move" \| "delete", folder}`；`folder` 只在 `move` 时要。一次最多 200 封 | 200 `{affected: n}` |
| GET | `/messages/{id}/attachments/{attachment_id}` | 下载附件 | 二进制流 |
| GET | `/folders` | 文件夹列表（含系统文件夹） | `[]` |
| GET | `/folders/stats` | 各文件夹的邮件数量、未读数量与占用字节数（空文件夹也返回，数量 0）；父文件夹含子文件夹 | `{folders: [], total_count, total_size_bytes}` |
| POST | `/folders` | 建自定义文件夹。体 `{name, parent_id}`（`parent_id` 默认 0 = 顶层） | 201 文件夹对象 |
| PATCH | `/folders/{id}` | 重命名。体 `{name}` | 200 文件夹对象 |
| DELETE | `/folders/{id}` | 删自定义文件夹；里面的邮件移回 `inbox`，不删邮件；子文件夹提到顶层 | 204 |
| DELETE | `/folders/{id}/messages` | 清空文件夹：删掉该文件夹下本人的全部收件关联行（不可恢复）。`{id}` 可以是系统文件夹名（`inbox` / `ads` / `sent` / `deleted` / `junk`）或自定义文件夹 ID | 204 |
| POST | `/folders/{id}/read-all` | 把该文件夹下本人的邮件全部标为已读。`{id}` 的取值同上 | 204 |
| GET | `/rules` | 收信规则列表（本人的，按 `priority` 降序、`id` 升序） | `[]` |
| POST | `/rules` | 建规则。体见下 | 201 规则对象 |
| PUT | `/rules/{id}` | 整条替换规则（`name` / `priority` / `enabled` / `conditions` / `actions`） | 200 规则对象 |
| DELETE | `/rules/{id}` | 删规则 | 204 |
| POST | `/attachments` | 上传写信附件（multipart，字段名 `file`）。二进制进文件存储服务 | 201 `{file_id, filename, content_type, size_bytes}` |
| POST | `/messages` | 写信（见 §6.2）。体 `{to, cc, bcc, subject, text_body, html_body, reply_to, attachment_file_ids}` | 201 `{id, sent_at, delivery:"sent"}` |
| GET | `/settings` | 读本人发信设置；库里无行时返回默认值 | `{keep_sent_copy: bool}` |
| PUT | `/settings` | 整份写回发信设置。体 `{keep_sent_copy: bool}`，缺字段回 400 | 200 `{keep_sent_copy: bool}` |

**批量操作与文件夹的边界**：

- 批量只针对**当前页**勾选的邮件：翻页、换文件夹或重新加载即清空勾选。
- 不做跨页保留选择（误操作风险高，且要另存一份选中集合）。
- 不做批量转发、批量加规则、批量下载附件。
- 不做「全部邮件」式的整文件夹操作——那是文件夹右键菜单里的「全部标记为已读 / 清空文件夹」。
- 不做拖拽移动文件夹、不做文件夹排序。
- 批量删除与单封删除同语义：已在「已删除」里的邮件逐封彻底删除——只删本人收件关联行，
  邮件本体与别人的关联不动（同 IMAP 在 Trash 里 `EXPUNGE`）；其余邮件移入「已删除」。
- 删文件夹时里面的邮件沿用既有语义移回收件箱，不做「删文件夹时把邮件移到某个指定文件夹」。
- 不做文件夹多选后批量处理。

**规则对象**（`GET /rules` 的数组项，`POST` / `PUT` 的响应）：

```json
{
  "id": 3,
  "user_id": 1,
  "name": "老板的邮件标星",
  "priority": 10,
  "enabled": true,
  "conditions": [{ "field": "from", "op": "contains", "value": "boss@" }],
  "actions": [{ "type": "mark_read" }, { "type": "move", "folder": "12" }],
  "forward_fail_count": 2,
  "forward_last_error": "转发到 \"lc@example.test\": 对端拒绝收信",
  "forward_last_error_at": 1797750123,
  "created_at": 1797750000,
  "updated_at": 1797750000
}
```

`POST /rules` 与 `PUT /rules/{id}` 的请求体：`{name, priority, enabled, conditions, actions}`；
`priority` 缺省 0，`enabled` 缺省 `true`。`conditions` / `actions` 的形状与校验见 §6.5。
转发失败统计三个字段只读，由转发动作在运行时写入。

**文件夹对象**：`{id, user_id, name, parent_id, created_at, updated_at}`。
`GET /folders` 里系统文件夹项是 `{id: "inbox", name: "inbox", system: true}`（没有 `user_id` 等字段），
自定义文件夹项是完整文件夹对象加 `system: false`；界面靠 `system` 区分两类。
同一个人下重名文件夹 → `400 mail_folder_invalid`；删除不存在的文件夹 → `404 mail_folder_not_found`；
系统文件夹不可改名或删除，按 `404 mail_folder_not_found` 处理。
重名按**大小写不敏感**判定（`Foo` 与 `foo` 算重名），判定在存储层一处做完，
Web 端与 IMAP 的 `CREATE` / `RENAME` 共用同一份结果。
`parent_id` 只对自定义文件夹有意义（系统文件夹没有这个字段）：子文件夹在侧栏里按层级缩进显示，
IMAP 侧仍按名字平铺暴露（IMAP 邮箱名按 `name` 匹配，不带层级）。

**文件夹统计**（`GET /folders/stats` 的响应）：

```json
{
  "folders": [
    { "folder": "inbox", "name": "inbox", "path": "inbox", "system": true, "depth": 0, "count": 3, "unread_count": 2, "size_bytes": 4096 },
    { "folder": "7", "name": "test", "path": "test", "system": false, "depth": 0, "count": 5, "unread_count": 1, "size_bytes": 8192 },
    { "folder": "9", "name": "test1", "path": "test/test1", "system": false, "depth": 1, "count": 2, "unread_count": 0, "size_bytes": 4096 }
  ],
  "total_count": 8,
  "total_size_bytes": 12288
}
```

- `folder` 是文件夹键（系统文件夹用名字，自定义文件夹用十进制 ID 字符串），与 `GET /messages` 的
  `folder` 参数同一套取值。
- `path` 是自顶层的显示路径（`test/test1`），`depth` 是层级深度（顶层 0）。`folders` 按父先子后排列。
- `count`、`unread_count` 与 `size_bytes` 含该文件夹**所有子文件夹**：`test` 那一行是 `test` 加 `test/test1` 的合计。
  `unread_count` 数的是本人收件关联里 `is_read` 为未读的行；`size_bytes` 是原始报文大小之和
  （`mail_messages.size_bytes`，含附件）。
- `total_count` / `total_size_bytes` 只累加顶层文件夹（系统文件夹与顶层自定义文件夹），
  避免子文件夹被重复计入。

**写信请求体**：

| 字段 | 类型 | 说明 |
|---|---|---|
| `to` | strings | 收件人；必填，至少一个 |
| `cc` / `bcc` | strings | 抄送 / 密送；默认空数组 |
| `subject` | string | 主题 |
| `text_body` / `html_body` | string | 正文；至少有一个非空 |
| `reply_to` | string | 可选；不给则用发件人地址 |
| `attachment_file_ids` | ids | 附件文件 ID；文件必须由当前用户上传（`files.created_by`） |

成功响应的 `delivery` 只取 `sent`。外部收件人投递失败时 HTTP 返回 `502 mail_delivery_failed`，
**不返回成功**；错误信封的 `details` 带 `{id, delivery}`，`delivery` 取 `partial`
（本域收件人已收到、外部没送到）或 `failed`（整封没送到）。发件人保留发件副本时，
失败的邮件同样落库（`delivery_error` 写明原因），用户在「已发送」里能看到它失败了；
不保留时不落发件副本，`details` 不带 `id`。

- `POST /messages` 成功响应里的 `id` 是「已发送」副本的 ID；发件人设置不保留副本时为 `null`，
  含义是"按你的发信设置未落发件副本"，不是数据缺失。

POP3 / IMAP 不走 HTTP，直接监听 `mail_server.imap_port` / `mail_server.pop3_port` /
`mail_server.pop3s_port`，见 §6.6。

### 8.2 用用户令牌收发邮件

邮件 API 用**平台用户令牌**鉴权（令牌的定义、签发与吊销见 [03-auth.md](./03-auth.md) §1.7）：
HTTP 头带 `Authorization: Bearer lc_xxx`。令牌属主就是邮箱归属人——令牌只能读写
属主自己的邮件与文件夹、规则，看不到别人的。

**令牌从哪来**：用户在 Web 端的令牌页创建，原始令牌只在那一次返回（之后库里只有散列，
取不回来）。创建时必须选权限范围（`readonly` / `readwrite`，建完不能改，只能吊销重建）。

**能力边界**：

| 令牌范围 | 能做什么 |
|---|---|
| `readonly` | 读：列邮件、看邮件详情、下载附件、列文件夹、列收信规则 |
| `readwrite` | 读写：除上面这些，还能写信、上传写信附件、标记已读、移动与删除邮件、建改删文件夹、建改删收信规则 |

写信的约束与网页端完全一致（§6.2）：发件人固定为令牌属主的站内邮箱地址
（`用户名@主域名`），客户端不能自选发件人；附件文件必须由同一个用户上传
（`files.created_by` 是属主本人）。

**示例**（`$TOKEN` 是原始令牌，`$BASE` 是实例地址）：

```bash
# 读收件箱（只读令牌即可）
curl -s -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/v1/mail/messages?folder=inbox&page=1&page_size=20"

# 看一封邮件的详情与附件清单
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/mail/messages/12"

# 下载附件
curl -s -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/v1/mail/messages/12/attachments/3" -o report.pdf

# 写信（要读写令牌）
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"to":["someone@example.com"],"subject":"标题","text_body":"正文"}' \
  "$BASE/api/v1/mail/messages"

# 上传写信用的附件（要读写令牌），拿 file_id 再进 attachment_file_ids
curl -s -X POST -H "Authorization: Bearer $TOKEN" -F "file=@report.pdf" \
  "$BASE/api/v1/mail/attachments"
```

**错误码**：

| 码 | 状态 | 含义 |
|---|---|---|
| `unauthenticated` | 401 | 没带令牌、令牌已吊销或已过期 |
| `token_readonly` | 403 | 只读令牌调了写端点（写信、移动、删除等） |
| `mail_delivery_failed` | 502 | 写信时外发投递失败；`details` 带 `{id, delivery}`，不保留发件副本时不带 `id` |

### 8.3 证书与 DNS 记录（管理员）

路径前缀 `/api/v1/admin/certificate`，要管理员角色；写操作要可写令牌。

| 方法 | 路径 | 说明 | 响应 |
|---|---|---|---|
| GET | `/mail-server/dns` | 收信域名要发布的 DNS 记录清单。查询参数 `ip`（留空则探测本机出网地址）、`domains`、`subdomains`（逗号分隔，显式指定按子域处理的域名；缺省按清单自动判断，传空表示都不按子域） | `{groups: [{domain, zone, records: [{type, host, value, ttl, role}]}]}` |
| POST | `/mail-server/dkim` | 生成一对 DKIM 密钥 | `{private_key, public_record}` |
| POST | `/mail-server/certificate` | 起一个证书签发任务。体 `{contact_email}` | 任务对象 |
| GET | `/mail-server/certificate/{id}` | 签发任务的进度 | 任务对象 |

任务对象：`{id, domains, state, message, info}`；`state` 取
`running` / `succeeded` / `failed`，`info` 是证书信息
（域名、起止时间、剩余天数、签发机构），没有证书时是 `null`。

签发成功即已落盘并换上运行中的 TLS 端口：新的连接立刻用新证书，不用重启实例（见 §6.6）。

ACME 挑战应答走 `GET /.well-known/acme-challenge/{token}`，**公开端点**：
签发机构不带本实例的任何凭证，令牌不在内存里就是 404。

这组端点与向导里的同名端点共用服务层实现（向导端点另加引导令牌校验），
字段与流程见 [02-platform.md](./02-platform.md) §1.5.6。

### 8.4 拒收规则

用户端（登录用户，只管本人的个人规则）：

| 方法 | 路径 | 说明 | 响应 |
|---|---|---|---|
| GET | `/api/v1/mail/reject-rules` | 并集视图：全局规则只读 + 本人个人规则 | `{global: [], personal: []}` |
| POST | `/api/v1/mail/reject-rules` | 建个人规则。体 `{kind, value, note, enabled}`；`enabled` 缺省 true | 201 个人规则对象 |
| PUT | `/api/v1/mail/reject-rules/{id}` | 整条替换本人的个人规则 | 200 个人规则对象 |
| DELETE | `/api/v1/mail/reject-rules/{id}` | 删本人的个人规则 | 204 |

个人规则对象：`{id, user_id, kind, value, note, enabled, created_at, updated_at}`；
别人的规则 ID 按不存在处理（`404 mail_reject_rule_not_found`）。

管理端（管理员，只管全局规则）：路径前缀 `/api/v1/admin/mail-reject-rules`，要管理员角色；写操作要可写令牌。

| 方法 | 路径 | 说明 | 响应 |
|---|---|---|---|
| GET | `/` | 规则列表 | `[]` 规则对象 |
| POST | `/` | 建条目。体 `{kind, value, note, enabled}`；`enabled` 缺省 true | 201 条目对象 |
| PUT | `/{id}` | 整条替换 `{kind, value, note, enabled}` | 200 条目对象 |
| DELETE | `/{id}` | 删条目 | 204 |

条目对象：`{id, kind, value, note, enabled, created_by, created_at, updated_at}`。

`kind` 只取 `domain` / `email` / `ip`；取值不合法（域名带 `@`、邮箱格式错、IP 不是
IP 或 CIDR）或与已有规则重复 → `400 mail_reject_rule_invalid`；规则不存在 →
`404 mail_reject_rule_not_found`。

### 8.5 权限

- 读 / 写自己的邮件：查 `mail_message_recipients` 是否有 `(message_id, user_id)` 记录。
- 邮件不按角色放开：管理员与普通用户一样，只能读写自己的邮件，没有"运维可读全部邮件"的通道。
- 文件夹与规则：只对本人。删别人的文件夹 / 规则按不存在处理（404）。
- 拒收规则：全局规则只有管理员能维护（§8.4）；个人规则只对本人，用户页面只读展示全局规则。
- 写信：任何登录用户都能写，但发件人固定为自己的站内邮箱地址（§6.2）；
  附件文件必须是自己上传的。

### 8.6 错误码

新增到 `internal/server/webapp/errors.go` 的常量块，并在同文件的 `errorResponses`
切片里登记映射（顺序有意义，先匹配先生效）：

| 码 | 状态 | 含义 |
|---|---|---|
| `mail_message_not_found` | 404 | 邮件不存在，或不是本人的邮件 |
| `mail_batch_invalid` | 400 | 批量操作入参非法：没选邮件、动作不在枚举内、邮件数超限 |
| `mail_folder_not_found` | 404 | 文件夹不存在 |
| `mail_rule_not_found` | 404 | 规则不存在 |
| `mail_folder_invalid` | 400 | 文件夹名非法或重名 |
| `mail_rule_invalid` | 400 | 规则内容非法：条件/动作为空、枚举越界、正则编译失败、目标文件夹不存在、转发地址不合法 |
| `mail_reject_rule_not_found` | 404 | 拒收规则不存在 |
| `mail_reject_rule_invalid` | 400 | 拒收规则内容非法：类型越界、取值不是合法的域名/邮箱/IP、或与已有规则重复 |
| `mail_server_misconfigured` | 409 | 邮件服务配置不完整（如启用中继但没填主机） |
| `mail_delivery_failed` | 502 | 外发投递失败 |
| `mail_from_unusable` | 409 | 发件人不可用：实例没有配置收信域名，拼不出站内邮箱地址 |
| `mail_attachment_not_found` | 404 | 附件文件不存在，或不是当前用户上传的 |
| `mail_recall_not_possible` | 409 | 这封信撤不回来：不是发出去的信，或收件人都在站外（`details` 带逐个收件人的结果） |

服务未接线（`Mail` 服务为 nil）回 `503 service_unavailable`。

---

## 9. 前端

- 页面：`apps/web/src/views/mail/` 下 `InboxView.vue`（列表）、`MessageDetailView.vue`（详情）、
  `ComposeView.vue`（写信）、`RulesView.vue`（收信规则）、`RejectRulesView.vue`（个人拒收规则，含全局只读区）。
- 组件：`apps/web/src/components/mail/` 下 `MailTable.vue`、`MailBody.vue`、
  `MailFolderMenu.vue`（侧栏的邮件子菜单，含右键菜单）、`FolderNameDialog.vue`（新建 / 重命名文件夹）、
  `ComposeForm.vue`（写信表单）、`RichTextEditor.vue`（写信正文的富文本编辑器）、`RuleForm.vue`（规则表单）、
`RuleConditionEditor.vue` / `RuleActionEditor.vue`（规则的条件与动作编辑器）；
  通用浮层右键菜单在 `apps/web/src/components/ContextMenu.vue`。
- API 客户端：`apps/web/src/api/mail.ts`、`apps/web/src/api/mailUserRejectRules.ts`。
- 文件夹状态：`apps/web/src/stores/mail.ts`，侧栏菜单、文件夹管理与「移动到」下拉共用这一份。
- 类型：`apps/web/src/types/index.ts` 增 `MailMessage` / `MailFolder` / `MailAttachment`。
- 路由：`/mail`（收件箱）、`/mail/message/{id}`（详情）、`/mail/compose`（写信）、
  `/mail/rules`（收信规则）、`/mail/reject-rules`（个人拒收规则）。`requiresAuth: true`，**不设** `requiresAdmin`。
- 侧栏：「邮件」是子菜单（普通用户可见），菜单项是各文件夹，点击切到 `/mail?folder=<键>`；
  当前文件夹在菜单里高亮。读文件夹失败时在菜单里显示失败原因，不显示成空列表。
  - 未读角标：收件箱与自定义文件夹的菜单项显示该文件夹的未读邮件数（父文件夹含子文件夹），
    未读为 0 不显示，超过 99 显示 `99+`。数量取 `GET /folders/stats` 的 `unread_count`，
    界面里发生标记已读 / 未读、移动、删除、全部已读、清空等改动后跟着刷新；
    统计读取失败时在菜单里显示失败原因，不装作没有未读。
- 文件夹管理：侧栏的邮件子菜单右键操作，不再有邮件页左栏的文件夹管理面板。
  - 「邮件」菜单标题右键 → 新建顶层文件夹。
  - 文件夹项右键 → 新建子文件夹 / 重命名 / 删除文件夹 / 全部标记为已读 / 清空文件夹。
    系统文件夹只有后两项：不能改名删除，也不能有子文件夹。
  - 清空文件夹是硬删（邮件不可恢复），执行前二次确认；子文件夹在侧栏按层级缩进显示。
  - 删掉的正是当前正在看的文件夹时，菜单跳回收件箱。
- 文案：`apps/web/src/locales/{zh-CN,zh-TW,en}.ts` 新增 `mail` 分节，三份键结构必须完全一致。
  后端新增的错误码也要在 `errors` 分节补齐。
- 侧栏「邮件」子菜单里的系统文件夹固定为：收件箱、广告箱、已发送、已删除、垃圾箱；
  广告箱的文案键是 `mail.ads`（zh-CN「广告箱」、zh-TW「廣告信箱」、en「Ads」）。
- 邮件列表（`MailTable.vue`）第一列是勾选框，勾选后 `InboxView.vue` 的工具栏下方出现批量操作条：
  标记已读 / 标记未读 / 移动到文件夹 / 删除。批量只针对**当前页**勾选的邮件，翻页或重新加载即清空勾选。
- 工具栏下方另有三个选择按钮：全选（全选当前页筛选后的邮件）、全不选、反选（勾上的变没勾上的，
  没勾上的勾上）。
- 邮件详情页（`MessageDetailView.vue`）是「工具条 + 信头 + 附件 + 投递状态 + 正文」的单列布局：
  - 工具条：返回 / 回复全部 / 转发 / 标记为 / 移动到 / 删除 / 撤回（只有发出去的信有撤回），
    右侧是上一封与下一封。
  - 打开未读邮件自动标为已读，不必再手动点；用户在详情页里手动标未读后，
    同一页面的状态刷新不再自动标回，下次重新打开这封邮件才按"新查看"标已读。
  - 信头：主题、发件人、收件人、时间；收件人一栏把收件人与抄送人列在一起。
  - 投递状态条只有发出去的信有：投递成功或投递失败（原因取 `delivery_error`），撤回过的信另标「已撤回」。
  - 上一封 / 下一封靠列表页跳转时带的定位信息（文件夹、页码、每页条数、关键词、未读筛选），
    详情页据此在同一批邮件里找前后邻居；到页边时去相邻页找。
- 回复与转发不新建端点：详情页把预填内容放进 `stores/mail.ts` 的草稿，跳到写信页灌进表单。
  引用块按「发件人 / 发送时间 / 收件人 / 抄送 / 主题 / 附件 / 正文」的格式带上原文。
  转发不带附件：附件是文件存储里的对象，转发要复制文件内容。
- 规则页（`RulesView.vue`）的转发动作编辑器支持多个目标地址与「转发成功后移走原件」开关；
  列表里展示每条规则的转发失败次数、最近失败时间与最近失败原因，转发动作缺少目标地址的旧规则
  标红提示。
- 拒收规则页（管理员）：`apps/web/src/views/admin/RejectRulesView.vue`，API 客户端
  `apps/web/src/api/mailRejectRules.ts`，路由 `/system/mail-reject-rules`（`requiresAdmin: true`），
  侧栏「系统」分组入口。
- 文件夹管理面板（`FolderManager.vue`）已删除，功能并入侧栏右键菜单；邮件页左栏不再有文件夹面板。

---

## 10. 分期

| 期 | 内容 | 状态 |
|---|---|---|
| 1 | 设置项、数据模型与迁移、SMTP 收信（SPF/DKIM/入库/审计）、邮箱 HTTP 契约、Web 收件箱与详情页 | 已交付 |
| 2 | 外发（MX 直投 + 故障转移 + DKIM 签名 + 中继模式）、本域投递、写信页、附件上传与下载、提交端口 | 已交付 |
| 3 | 自定义文件夹管理、收信规则（增删改 + 界面） | 已交付 |
| 4 | POP3 / IMAP（第三方客户端访问） | 已交付 |
| 5 | 邮件保留期清理 | 待做 |
| 6 | 拒收规则（发件域名 / 发件邮箱 / 发件 IP，实例级） | 已交付 |
| 7 | 转发多目标地址、转发成功后移走原件、转发失败统计 | 已交付 |
| 8 | 广告箱系统文件夹 + 关键词自动归类（`mail_server.ad_keywords`） | 已交付 |

---

## 11. 验证

- 后端：`make vet`、`make fmt`。
- 前端：`make build-web`（含 `vue-tsc` 类型检查）、`make check-i18n`。
- 设置项：`make check-settings-keys`（后端定义 ≡ 前端分组 ≡ [02-platform.md](./02-platform.md) 清单）。
- 方言：改动涉及 SQL 时在配了 `LC_LIVE_POSTGRES_*` / `LC_LIVE_MYSQL_*` 的机器上跑
  `make test-live`；没配就如实报"未验证"。
- 端到端：`make smoke` + 手工发一封真邮件走一遍收信链路（见 §12）。

## 12. 手工验收清单

1. 填 `mail_server.domains`、重启实例。
2. 用 `swaks` 或任意 SMTP 客户端向该域名发一封信（25 端口，不认证）。
3. Web 邮箱里能看到这封信，SPF/DKIM 结果与实际一致。
4. 发给不存在的收件人：按 `spam_filter_level` 丢弃或转交管理员，两种行为都能观察到。
5. 发一封超过 `max_message_bytes` 的信：被拒收，实例不崩。
6. 停掉实例再启动：`mail_server.*` 配置保留，已收的邮件还在。
7. 建一条拒收规则（域名 / 邮箱 / IP 三类各一条），用命中它的发件人发信：对端收到 `550`，
   邮件不落库；停用条目后重发，正常收信。
8. 用一个没填邮箱的账号在写信页发一封信：发件人是 `用户名@主域名`，本地收件人（另一个账号）
   在收件箱里收到。
9. 建一条命中全部来信的转发规则，目标填两个地址（一个本域账号、一个外部地址）：两个目标都收到，
   原件按 `remove_original` 的开关决定留不留。
10. 把其中一个目标地址换成收不到信的地址再发一封：原件仍在（`remove_original` 为 true 时也还在），
    规则页显示失败次数与失败原因。
11. 发一封标题含「促销」的邮件：收件箱里没有它，它在「广告箱」里；再发一封无关邮件，正常进收件箱。
    把 `mail_server.ad_keywords` 清空后重发：命中词的那封也进收件箱。
12. 侧栏的「邮件」菜单右键 → 新建文件夹；在新建的文件夹上右键 → 新建子文件夹：子文件夹在侧栏里缩进显示。
    对着有邮件的文件夹右键「全部标记为已读」与「清空文件夹」：前者邮件变成已读，后者文件夹清空且不可恢复。
13. 在邮件列表勾选几封邮件 → 批量标记已读 / 标记未读 / 移动到 / 删除都生效，且只影响勾选的那些；
    翻页后勾选清空。
14. 详情页点「回复全部」：写信页已填好收件人、主题（`Re:` 前缀）与带上原文引用块的正文；发出去后对方收到。
15. 详情页点「转发」：写信页带 `Fwd:` 前缀与原文引用块，收件人留空。
16. 给站内账号发一封信，在「已发送」里打开它 → 撤回：站内收件人的收件箱里这封信消失，
    详情页标「已撤回」。同一封信再发一个站外地址后撤回：结果里逐个说明哪个撤回来了、哪个没有。
17. 收件箱里点第 2 封 → 详情页点「下一封」跳到第 3 封、「上一封」跳回第 2 封；到列表头尾时按钮禁用。
18. 侧栏收件箱与自定义文件夹出现未读角标；打开一封未读邮件回到列表，该文件夹角标与列表的
    未读标记同步减一。详情页把刚打开的邮件手动标未读：停在详情页不会自动标回，重新打开才标已读。
    右键「全部标记为已读」后对应角标清零。
