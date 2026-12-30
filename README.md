<div align="center">

# lc-mail

**邮件服务** · 收信（SMTP）/ Web 邮箱 / 外发（MX 直投 / 中继）/ 提交（587）· SMTPS（465）/ POP3 · IMAP

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Vue](https://img.shields.io/badge/Vue-3.5-42b883?style=flat-square&logo=vuedotjs&logoColor=white)](https://vuejs.org/)
[![Element Plus](https://img.shields.io/badge/Element%20Plus-2.9-409EFF?style=flat-square)](https://element-plus.org/)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue?style=flat-square)](./LICENSE)

</div>

**lc-mail 是一个可以直接跑的邮件服务**：SMTP 收信、Web 邮箱、MX 直投或中继外发、
587 提交 / 465 SMTPS 发信、POP3 / IMAP 第三方客户端访问，外加收信规则、拒收规则与证书自动化。

> **本文档基于 lc-base 编写。** lc-mail 的平台底座——初始化向导、用户与角色、系统设置、
> 口令加密传输、邮件重置口令、登录二次认证、个人访问令牌、文件存储与迁移、操作审计、
> 配置备份与「备份配置调整」、LDAP 企业目录、系统运维（指标 / 日志 / 重启）——整体移植自
> [lc-base](https://code.lau6code.com/lau6code/lc-base)，这些能力**全部保留**，行为与 lc-base 一致。
> 其中向导与设置页为邮件域做了扩展（新增「邮件服务」步骤与 `mail_server` 设置分组）。
> 基座功能的细节不在本文逐一重复，请看 lc-base 仓库的 README 与设计文档；**本文只详写邮件服务域**，
> 以及邮件域与基座交界的地方（统一认证、令牌、设置、数据目录）。

```bash
docker compose up -d --build
# 浏览器打开 http://localhost:8082
# 没初始化会自动进入向导；初始化过就进入登录页
```

---

## 目录

- [它包含什么](#它包含什么)
- [几分钟跑起来](#几分钟跑起来)
- [第一次使用：初始化向导](#第一次使用初始化向导)
- [登录之后](#登录之后)
- [邮件服务](#邮件服务)
- [系统设置：邮件相关](#系统设置邮件相关)
- [配置与运行数据](#配置与运行数据)
- [架构与构建](#架构与构建)
- [HTTP API 速查](#http-api-速查)
- [本地开发](#本地开发)
- [常见问题](#常见问题)
- [发布说明](#发布说明)

---

## 它包含什么

### 邮件服务域（lc-mail 自有）

| 能力 | 说明 |
|---|---|
| 收信 | SMTP 25 监听；SPF / DKIM 校验并记录在案；未知收件人按过滤强度丢弃或转交管理员；单封大小与收件人数可限 |
| 拒收规则 | 管理员维护的实例级全局规则（`MAIL` 阶段整封回 550）+ 用户个人规则（`RCPT` 阶段只拒对应收件人），按发件域名 / 邮箱 / IP 匹配 |
| 广告箱 | 标题或正文命中关键词（默认 13 个中英文广告词，可改）的来信自动归入系统「广告箱」文件夹 |
| Web 邮箱 | 收件箱 / 广告箱 / 已发送 / 已删除 / 垃圾箱 + 自定义文件夹树；未读角标、批量操作、回复 / 全部回复 / 转发、前后翻信、撤回、搜索、附件 |
| 发信设置 | 用户可开关「保留发件副本」（不保留时发信不落「已发送」） |
| 外发 | MX 直投（多 MX 故障转移）或经中继投递；本域互发直接落库不出网；DKIM 签名（向导可一键生成密钥对） |
| 提交与 SMTPS | 587 提交（配了证书强制先 STARTTLS 再认证）；465 SMTPS 隐式 TLS |
| POP3 / IMAP | 第三方客户端访问同一个邮箱；IMAP 993 隐式 TLS、支持 `EXAMINE` 只读语义；POP3 110 明文口、配证书后强制 STLS 认证；POP3S 995 隐式 TLS |
| 统一认证 | POP3 / IMAP / SMTP AUTH 共用一个认证入口：账号是 `users.username`，凭据是登录口令（本地 / LDAP）或个人**读写**访问令牌 |
| 证书自动化 | ACME HTTP-01 签发与自动续签；签发后热换运行中的 TLS 端口 |
| DNS 记录清单 | 向导按 DNS 区域分组列出要发布的 A / MX / SPF / DKIM 记录，子域可选按父区域生成 |

### 平台底座（继承自 lc-base，全部保留）

初始化向导 · 用户管理 · 内置角色（`admin` / `user`）· 系统设置（含来源标识）· 口令加密传输
（X25519 + HKDF-SHA256 + AES-256-GCM，口令不明文过网）· 邮件重置口令 · 登录二次认证
（`none` / TOTP / 邮件验证码，可按用户覆盖）· 个人访问令牌 · 文件存储（本地 / 数据库 / S3，在线迁移）·
操作审计 · 配置备份与备份配置调整 · LDAP 企业目录 · 系统运维（资源指标、实时日志流、重启）·
简体中文 / 繁体中文 / 英文 · 浅色 / 深色 / 霓虹主题 · 自定义系统标题与站点图标。

每一项的用法、字段与实现细节见 **lc-base 仓库**；本文只在和邮件域交界的地方展开。

底层依赖与 lc-base 相同，都在初始化时选：

- **数据库**：SQLite（默认，免依赖）、PostgreSQL、MySQL
- **缓存**：进程内（默认）、Redis
- **文件存储**：本地目录、数据库、S3 兼容对象存储

---

## 几分钟跑起来

### 方式一：Docker Compose

```bash
docker compose up -d --build
```

启动完成后打开 **<http://localhost:8082>**。compose 把容器 `8082` 映射到宿主机 `8082`（宿主机被占用时改左侧），
数据绑定挂载在仓库下的 `./data`（容器内是 `/data`）。要当邮件服务器用，还得把邮件端口放出来——
仓库自带的 `docker-compose.yaml` 已映射 `25 / 465 / 587 / 993 / 110 / 995`。

> ⚠️ 必须保留 `restart: unless-stopped`：初始化向导提交后实例会**自己退出发重启**，靠容器编排拉起来；
> 裸跑二进制时退出后不会自动复活，收信 / 提交 / IMAP / POP3 端口就都不监听了。

生产部署记得把 `LC_PUBLIC_URL` 改成实际对外地址：

```yaml
environment:
  LC_PUBLIC_URL: "https://mail.example.com"
```

内网访问不到 Go 官方模块代理时，构建换一个：

```bash
docker compose build --build-arg GOPROXY=https://goproxy.cn,direct
```

### 方式二：本地编译运行

需要 Go 1.26、Node.js 22 和 pnpm。

```bash
make build VERSION=v1.0.0 # 构建前端 → 拷进嵌入目录 → 编译 Go 二进制
./bin/lc-mail           # 默认监听 0.0.0.0:8082，数据目录 /data
```

正式构建会注入版本和构建时间，`lc-mail -version` 查看。不带参数执行就是启动 HTTP 服务；
其它参数一律报错并以非零状态退出。全新未初始化的实例也会正常监听，否则没人能打开向导。

本地开发不想碰 `/data`：

```bash
make run
# 数据写到 .dev-scratch/data，监听 http://localhost:8082
```

也可以自己指定数据目录和监听地址：

```bash
LC_DATA_DIR="$PWD/.dev-scratch/data" LC_LISTEN_ADDR="127.0.0.1:8082" ./bin/lc-mail
```

---

## 第一次使用：初始化向导

浏览器打开根地址后，前端先读 `GET /setup/status`：没初始化自动跳 `/setup` 向导，已初始化直接进登录页。

### 引导令牌

向导顶部的「引导令牌」由浏览器本地生成并存在 `localStorage`，它是"谁能初始化这个实例"的凭据：

- 首次初始化按这个令牌记录摘要；数据库里只存 SHA-256，不存明文
- 令牌同时用来派生配置凭据的加密密钥（数据目录的 `config/secrets.key`）
- **以后清空数据目录重新初始化，必须用同一把令牌**；初始化完成后也别清浏览器本地存储，怕丢可以提前复制

### 七步配置

1. **数据库**：SQLite / MySQL / PostgreSQL；填完先点「测试连接」
2. **缓存**：进程内或 Redis；选 Redis 时数据库编号**必填**（预填 `1`，避免共用别人的 db 0）
3. **文件存储**：本地目录 / 数据库 / 对象存储；测试不通只警告不拦（初始化网络不一定通得到对象存储）
4. **LDAP**（可选）：目录地址、DC、用户名模板（默认 `uid={0},ou=people`，必须且只能有一个 `{0}`）；「测试连接」会真的做一次 bind
5. **发信通道**（可选，`mail.*`）：只用于**系统通知邮件**——登录二次验证码、重置口令码、管理员测试邮件。Web 邮箱的收发走的是下面第 6 步的邮件服务域，两者互不相干
6. **邮件服务**（**必填**，`mail_server.*`）：这一步是 lc-mail 相对 lc-base 新增的
   - 收信域名（第一个是主域名，`用户名@主域名` 就是站内邮箱地址）、六个端口（收信 25 / 提交 587 / SMTPS 465 / IMAP 993 / POP3 110 / POP3S 995，填 `0` 不监听）
   - 外发方式：MX 直投或中继
   - DKIM：可让服务端直接生成一对密钥（私钥进配置、公钥给你发 DNS）
   - 证书取得方式二选一：**自备**（填 `tls_cert` / `tls_key` 路径）、**ACME HTTP-01**（全自动签发续签）
   - 「DNS 记录清单」按区域分组列出 A / MX / SPF / DKIM 记录；子域可逐组选择按父区域生成
   - 没填收信域名提交不了：本项目就是邮件服务，没有"要不要开"这个问题
7. **管理员账号**：用户名、显示名、邮箱和管理员口令（8–72 字节，bcrypt 上限，中文一个字算 3 字节）

每一步都要**先测试通过再往下走**；数据库、缓存、LDAP、发信通道测不通会拦住你。
某个配置项被环境变量钉住时，向导会预填生效值并显示为只读。

### 提交后会自动重启

`POST /setup` 成功后实例自己退出（发 SIGTERM），前端延迟几秒后轮询 `/readyz`，等重启完成自动跳登录页。
所以**必须由容器或进程管理器负责拉起**（见上面 compose 的提醒）。为什么必须重启：收信域名与端口只在
启动期监听一次，数据库 / 缓存连接也是启动期建立的。

---

## 登录之后

管理员登录后的落地页是**欢迎页**：账号信息 + 「邮件空间统计」（各文件夹的邮件数量与占用大小，点击可跳到该文件夹）。

左侧导航（基座页面细节见 lc-base，这里只列 lc-mail 看到的形态）：

- **欢迎** — 所有登录用户
- **邮件** — 所有登录用户：收件箱 / 广告箱 / 已发送 / 已删除 / 垃圾箱 + 自定义文件夹树，文件夹上带**未读角标**；右键菜单新建 / 重命名 / 删除文件夹、全部已读、清空
- **系统管理** — 仅管理员，8 项：用户管理、角色、系统设置、**拒收规则**（全局，lc-mail 新增）、系统运维、操作审计、备份配置调整、文件

普通用户只有「欢迎」和「邮件」。右上角头像菜单可改口令、管令牌、换头像、退出，以及切语言（简中 / 繁中 / 英文）和主题（浅色 / 深色 / 霓虹）。

登录页的「忘记口令？」入口来自基座的邮件重置口令：SMTP 发信通道（第 5 步的 `mail.*`）没配好时不会出现。

---

## 邮件服务

这台实例本身就是一台邮件服务器。邮箱归属于平台用户，地址是 `用户名@主域名`
（主域名 = 收信域名列表的第一个），和用户资料里的邮箱无关——`users.email` 只用于系统通知邮件与口令重置邮件。

### 收信与拒收

- 来信走 SPF / DKIM 校验，结果存在邮件记录上；本域发件人 SPF 不过时 DKIM 结果作废
- 命中**全局拒收规则**（管理员在「系统管理 → 拒收规则」维护）的来信，在 SMTP `MAIL` 阶段整封回 `550`，不落库；规则库读不到时回 `451` 暂拒，不装没看见
- 命中**个人拒收规则**（「邮件 → 我的拒收规则」）的来信，只在 `RCPT` 阶段拒掉对应收件人，同一封信的其他收件人照常收
- 未知收件人：按 `mail_server.spam_filter_level` 决定丢弃还是转交管理员——`0` 不过滤（转交管理员）、`1` SPF 与 DKIM 均失败时丢弃、`2` SPF 失败丢弃、`3` DKIM 失败丢弃；转交时找不到管理员则拒收
- 标题或正文命中 `mail_server.ad_keywords`（逗号分隔，默认含"广告 / 促销 / unsubscribe / discount"等 13 个词）的来信自动落「广告箱」；广告箱是正常邮件不是垃圾；只管收信，发信与转发副本不判定，也不补跑存量
- 单封大小上限默认 25 MiB（`max_message_bytes`）、单封收件人默认最多 50（`max_recipients`，`0` 不限）

### Web 邮箱

- 系统文件夹五个：收件箱 / 广告箱 / 已发送 / 已删除 / 垃圾箱，不可改名删除；自定义文件夹支持层级，右键新建子文件夹 / 重命名 / 删除 / 全部已读 / 清空。删父文件夹时子文件夹自动提到顶层
- **未读角标**：侧栏文件夹显示未读数，数据来自 `GET /mail/folders/stats`（数量 / 未读 / 占用大小），登录后、进邮箱时和操作后刷新；没有服务端推送
- 列表支持勾选批量操作（标记已读 / 未读 / 移动 / 删除），一次最多 200 封，只作用于当前页
- 详情页支持回复 / 全部回复 / 转发（自动带 `Re:` / `Fwd:` 和引用块；转发不带附件）、上一封 / 下一封跨页翻信
- **撤回**：发件人可以撤回自己发出去的信。外发是同步的，SMTP 层面没有撤回窗口，所以撤回只对**站内收件人**成立（他们的副本落到其「已删除」）；逐个收件人给出撤回结果，一个都没撤回来时接口报 `409`
- **彻底删除**：在「已删除」文件夹里再次删除会物理清掉你这条收件关联，不可恢复（相当于 IMAP 在 Trash 里 EXPUNGE）；邮件本体与他人收到的副本不受影响。「清空文件夹」同样是硬删
- **发信设置**：可关闭「保留发件副本」；关闭后发出去的信不落「已发送」，写信页发送成功直接离开

### 外发

- MX 直投（默认）按优先级依次尝试多个 MX，遇到 5xx 永久错误立即停；对端不支持 TLS 时是否明文回退由 `plaintext_fallback` 决定
- 经中继投递时按中继地址 / 端口 / 账号 / 安全模式外发
- 本域互发直接落库不出网
- 配了 `dkim_selector` + `dkim_private_key` 就签名（两个都为空则不签）
- 写信页与提交端口的发件人固定为当前用户的站内地址，客户端不能自选发件人

### 提交与 SMTPS（发信客户端接入）

- **587 提交**：认证后才可发信。配了证书会强制先 STARTTLS 再认证；没配证书允许明文认证（不推荐）
- **465 SMTPS**：隐式 TLS，**必须**配好证书（自备或 ACME），否则实例起不来
- 两者与 Web 邮箱共用同一套投递链路（DKIM、直投 / 中继）

### POP3 / IMAP（第三方客户端）

- **IMAP**：`imap_port`（默认 993，隐式 TLS，无证书不启动）。系统文件夹映射 `INBOX` / `Sent` / `Junk` / `Trash` / `Ads`，自定义文件夹按名字匹配；支持 `EXAMINE` 只读打开；在 Trash 里 EXPUNGE 是物理删自己那条关联
- **POP3**：`pop3_port`（默认 110）。只看收件箱；配了证书后会广播 `STLS` 并**要求认证前先加密**。`QUIT` 时标删的邮件移进「已删除」
- **POP3S**：`pop3s_port`（默认 995，隐式 TLS，无证书不启动）。连接建立即 TLS，不再广播 `STLS`
- 端口填 `0` 不监听；收信域名没配时 POP3 / POP3S / IMAP 都不启动

### 邮件客户端统一认证

IMAP LOGIN / POP3 PASS / SMTP AUTH 走同一个认证入口：

- 账号是 `users.username`，也接受 `用户名@收信域名` 形式（自动剥域）
- 凭据二选一：**登录口令**（本地 bcrypt 口令或 LDAP bind）或 `lc_` 开头的**个人读写访问令牌**
- **只读令牌一律拒绝邮件协议**——它的读写范围只对 HTTP API 生效
- 口令加密传输（信封）只约束 Web 界面；第三方邮件客户端按各协议自己的认证方式提交口令

### 证书自动化

- `certificate_mode` 两档：留空 = 自备证书（`tls_cert` / `tls_key`）；`http` = ACME HTTP-01（`/.well-known/acme-challenge/` 应答）
- 后台每 12 小时检查一次有效期，剩余不足 30 天续签；上一轮换证书失败时这一轮会重试跟上
- 新证书落盘后**热替换**运行中的 SMTPS / IMAP 等 TLS 端口，不用重启
- ACME 机构可用 `LC_ACME_CA_URL` 换成 Let's Encrypt staging 之类做测试
- 初始化完成后，签发任务与 DNS 清单没有管理页面，走管理员 API：`/api/v1/admin/certificate/mail-server/*`

---

## 系统设置：邮件相关

设置页共 14 个分组，其中 **`mail_server`（邮件服务器）是 lc-mail 新增的一组**，其余 13 组（基础、服务器超时、访问控制、口令传输、日志、操作审计、缓存、文件存储、LDAP、数据库、二次认证、邮件发信通道、系统运维）与 lc-base 一致。分组页的通用交互（编辑 / 保存 / 来源标识 / 环境变量只读）也见 lc-base 文档。

`mail_server` 组 23 个键，按用途分五类：

| 类别 | 键 | 生效方式 |
|---|---|---|
| 域名与端口 | `domains`（首个为主域名）、`smtp_port`(25)、`submission_port`(587)、`smtps_port`(465)、`imap_port`(993)、`pop3_port`(110)、`pop3s_port`(995) | **改完需重启实例** |
| TLS | `tls_cert` / `tls_key` | **改完需重启实例** |
| 收信策略 | `max_message_bytes`(25 MiB)、`max_recipients`(50)、`ad_keywords`、`spam_filter_level`(0–3) | 即时生效 |
| 外发与签名 | `outbound_mode`(direct\|relay)、`relay_host/port/username/password/security`、`plaintext_fallback`(true)、`dkim_selector`、`dkim_private_key` | 即时生效 |
| 证书 | `certificate_mode` | 即时生效 |

注意区分两组"邮件"设置：`mail.*` 是**发信通道**（登录验证码、重置口令码、测试邮件等系统通知，配好它登录页才出现「忘记口令？」）；`mail_server.*` 是**邮件服务本身**。互不干扰。

---

## 配置与运行数据

### 配置优先级

```
环境变量  >  system_settings 表（网页设置页）  >  /data/config/application.yaml  >  代码内置默认值
```

- `system_settings` 表是运行期真源；标着「需重启实例后生效」的项要重启
- `application.yaml` 由初始化向导写入、设置页回写
- 环境变量以 `LC_` 开头，全部变量名定义在 `apps/api/internal/config/env.go`（100 余个覆盖变量，另有 `LC_DATA_DIR`、`LC_ACME_CA_URL` 两个特殊变量）；`mail_server` 的 23 个设置项都有对应的 `LC_MAIL_SERVER_*` 变量。**写错变量名或值不合法会直接启动失败**，并一次性列出全部错误
- 被环境变量固定的项，设置页与向导里显示为只读并标出变量名

邮件部署常用的变量示例：

```bash
LC_PUBLIC_URL=https://mail.example.com
LC_MAIL_SERVER_DOMAINS=example.com
LC_MAIL_SERVER_SMTPS_PORT=465
LC_MAIL_SERVER_IMAP_PORT=993
LC_MAIL_SERVER_OUTBOUND_MODE=direct
LC_MAIL_SERVER_CERTIFICATE_MODE=http
LC_ACME_CA_URL=https://acme-staging-v02.api.letsencrypt.org/directory
```

### 运行数据目录

数据目录默认 `/data`，可用 `LC_DATA_DIR` 整体重定位：

```
/data/
├── config/
│   ├── application.yaml        # 配置文件（敏感字段是 enc:v1: 密文）
│   ├── application.yaml.bak.*  # 配置备份/回滚留下的备份（保留最近 10 份）
│   ├── password-key.pem        # 口令加密私钥（0600）
│   ├── secrets.key             # 配置凭据的加密密钥（0600）
│   ├── acme/account.key        # ACME 账户私钥（0600，配了自动签发才有）
│   └── tls/                    # 自动签发的证书与私钥（certificate.pem / private.key / issuer.pem）
├── db/
│   └── lc-mail.db              # SQLite 默认库
├── files/                      # 本地文件存储后端根目录
└── logs/                       # 运行日志
```

**请把整个数据目录当成需要备份的实例数据**；`password-key.pem` 和 `secrets.key` 对应已写出的密文，丢了就解不开。
compose 把本仓库的 `./data` 绑定挂载进容器，清理临时产物时**绝不能删它**。

---

## 架构与构建

整个项目是**一个 Go 二进制 + 一套内嵌前端产物**（与 lc-base 同样的交付形态）：

```
前端构建 (pnpm build)  →  拷进 apps/api/internal/web/dist  →  go build
```

前端文件通过 `go:embed` 在编译期嵌进二进制。构建顺序不能反，`make build` 已串好（前端 → embed → Go）。

请求大致分成四类：

- `/` 及其它前端路由 → 内嵌 SPA
- `/setup/*` → 初始化向导（未初始化时可用，初始化后一律 409）
- `/api/v1/*` → 业务 API（需要登录会话或访问令牌；`/api/v1/system-info` 公开）
- `/healthz`、`/readyz`、`/site-icon`、`/favicon.*`、`/.well-known/acme-challenge/*` → 公开端点

`apps/api/internal/` 中邮件域新增的包（其余包与 lc-base 同源同名）：

```
apps/api/internal/
  cert/                 ACME 签发与续签、DKIM
  dialect/              三方言 SQL 差异
  datacopy/             备份配置的整库 / 对象迁移
  fsatomic/             数据目录文件原子写
  mail/                 系统通知发信客户端（验证码、重置码、测试邮件，走 mail.* 通道）
  service/mail/         邮件域业务：SMTP 收信、提交、SMTPS、外发、投递、
                        规则与拒收、Web 邮箱仓储、IMAP、POP3、统一客户端认证
  server/mail/          邮件 HTTP handler；server/certificate/ 证书管理端点
apps/web/src/
  views/mail/           收件箱、写信、详情、收信规则、个人拒收规则
  components/mail/      文件夹树与未读角标、邮件组件
  components/setup/     向导步骤（含邮件服务步骤 SetupMailServerStep）
```

数据库迁移为每方言一份 `0001_init.sql`（当前完整表结构），实例启动时自动应用。

---

## HTTP API 速查

Web 会话用 HttpOnly Cookie（`lc_session`）；脚本推荐 `Authorization: Bearer lc_...` 个人令牌。
基座端点（auth / users / roles / settings / files / admin / credentials / ops / token 等）的完整形状见
`apps/api/internal/server/` 各子包与 lc-base 文档，这里只列全邮件域。

**邮件域**（需登录；服务未接线时一律 503；GET 端点只读令牌可调，写端点要求读写令牌）：

| 路径 | 说明 |
|---|---|
| `GET /api/v1/mail/messages`、`GET /api/v1/mail/messages/{id}` | 列表 / 详情 |
| `POST /api/v1/mail/messages`、`POST /api/v1/mail/attachments` | 发信 / 上传附件 |
| `POST /api/v1/mail/messages/{id}/read`、`.../move`、`DELETE .../messages/{id}` | 标记已读 / 移动 / 删除 |
| `POST /api/v1/mail/messages/{id}/recall` | 撤回发出去的信（仅站内收件人可撤，逐收件人回结果） |
| `POST /api/v1/mail/messages/batch` | 批量 read / unread / move / delete，一次 ≤200 封 |
| `GET .../messages/{id}/attachments/{attachment_id}` | 下载附件 |
| `GET /api/v1/mail/folders`、`GET /api/v1/mail/folders/stats` | 文件夹列表 / 数量、未读与占用统计 |
| `POST /api/v1/mail/folders`、`PATCH|DELETE /api/v1/mail/folders/{id}` | 自定义文件夹 CRUD |
| `POST /api/v1/mail/folders/{id}/read-all`、`DELETE /api/v1/mail/folders/{id}/messages` | 全部已读 / 清空（硬删本人关联） |
| `GET /api/v1/mail/rules` + `POST` / `PUT` / `DELETE /api/v1/mail/rules/{id}` | 收信规则（转发支持多目标与移走原件） |
| `GET /api/v1/mail/reject-rules` + `POST` / `PUT` / `DELETE /api/v1/mail/reject-rules/{id}` | 个人拒收规则 |
| `GET|PUT /api/v1/mail/settings` | 发信设置（`keep_sent_copy`，默认 true） |
| `/api/v1/admin/mail-reject-rules` | 全局拒收规则（管理员） |

**向导邮件段**（引导令牌，未初始化时可用）：`GET /setup/mail-server`、`GET /setup/mail-server/dns`、
`POST /setup/mail-server/dkim`、`POST /setup/mail-server/certificate`、`GET /setup/mail-server/certificate/{id}`。

**证书管理**（管理员）：`GET /api/v1/admin/certificate/mail-server/dns`、
`POST|GET /api/v1/admin/certificate/mail-server/certificate(/{id})`、`POST /api/v1/admin/certificate/mail-server/dkim`。

所有接口失败都返回对应 HTTP 状态码和 JSON 错误体，不会出现失败还返回 200 的情况。

---

## 本地开发

```bash
make build VERSION=v1.0.0  # 前端 → 嵌入 → 编译单一二进制到 bin/lc-mail
make vet                   # Go 静态检查
make fmt                   # 格式化 Go 代码
make run                   # 本地运行，数据目录 .dev-scratch/data
make smoke                 # 对着已运行实例跑端到端冒烟测试
make test-live             # 实库验证（需配 LC_LIVE_POSTGRES_* / LC_LIVE_MYSQL_*，没配就跳过）
                           # 这组变量只有 go test 读，运行时对该前缀放行，不拦开发机起实例
make test-migrate          # 迁移校验
make clean
```

前端没有单测框架，改动靠类型检查和三个校验脚本守门：

```bash
make build-web             # pnpm install --frozen-lockfile && pnpm run build（含 vue-tsc）
make check-i18n            # 三种语言包键结构一致、引用完整、占位符一致
make check-crypto          # 前后端口令加密协议用同一份共享向量互验
make check-settings-keys   # 后端设置项定义、前端设置页分组、设计文档三处清单一致
```

冒烟测试需要先启动实例并提供管理员口令（口令走应用层信封，不发明文）：

```bash
ADMIN_PASS='你的管理员口令' BASE_URL=http://127.0.0.1:8082 ./scripts/smoke.sh
```

设计文档在 `docs/design/`：`01-architecture` / `02-platform` / `03-auth` / `04-api` / `05-mail`，
接口与数据契约见 `04-api.md`，邮件业务域见 `05-mail.md`。改接口、配置、数据模型前先读对应章节。

---

## 常见问题

**docker compose 起来了，打开哪个地址？**
compose 映射 `8082:8082`，打开 <http://localhost:8082>；本地直接跑二进制或 `make run` 同样是 8082。宿主机 8082 被占用时改 compose 的左侧。

**配了 SMTPS / IMAP / POP3S，端口为什么死活起不来？**
这三个端口是隐式 TLS，**必须**有证书：自备 `tls_cert` + `tls_key`，或让向导 / ACME 签发。没证书实例直接拒绝启动，这是刻意的。

**向导走完停在"正在重启"？**
实例提交后会自己退出等编排拉起。compose 已配 `restart: unless-stopped`；裸跑二进制要自己重启进程。

**第三方邮件客户端用什么账号登录？为什么我的只读令牌不行？**
账号是 `用户名`（也接受 `用户名@收信域名`），凭据是登录口令（本地或 LDAP）或**读写**个人令牌。只读令牌的读写范围只对 HTTP API 生效，邮件协议一律拒绝。

**「已删除」里再删一次提示不可恢复，是真的吗？**
是。第二次删除会物理清掉你这条收件关联；但只影响你自己，别人收到的副本不动。

**登录页没有「忘记口令？」入口？**
邮件重置口令依赖 `mail.*` 发信通道，SMTP 没配好就不显示；LDAP 账号和没绑邮箱的账号本来也不可自助重置。

**设置页里为什么有些项是灰的、改不了？**
一是被 `LC_*` 环境变量固定（页面会标出变量名）；二是本身不直接在页面改，例如数据库后端初始化后锁定、文件存储后端要通过「文件」页迁移。

**改了端口 / 域名 / 证书路径为什么不生效？**
`mail_server` 的域名、五个端口和 `tls_cert` / `tls_key` 标着「需重启实例后生效」，重启才重新监听。

**LDAP 账号为什么不能改口令？**
口令由目录服务器管理，本系统只做 bind（基座行为）；POP3 / IMAP / SMTP 客户端同样用目录口令登录。

---

## 发布说明

会影响到使用者的变化（破坏性改动、升级须知、旧名字清理与核对）记在 [CHANGELOG.md](./CHANGELOG.md)。

---

## License

[Apache License 2.0](./LICENSE)
