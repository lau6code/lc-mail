# 用户可配置发件是否保留 —— 设计文档

日期：2026-12-22
状态：已评审通过，待实施
范围：邮件服务域（写信链路、用户级设置、Web 邮箱前端）

## 1. 背景与目标

现状：写信的两条入口——Web 写信（`POST /api/v1/mail/messages`）与提交端口 587/465 的已认证 SMTP——共用
`MailService.dispatch`，无条件给发件人落一份 `direction=1`、文件夹 `sent` 的副本；外发投递失败也落库，
失败原因写进 `delivery_error`，用户在「已发送」里能看到这封没送到。

目标：用户可以自行配置**发件是否保留副本**。配置后，选择不保留的用户发出的信不再出现在「已发送」。

已与需求方确认的行为边界：

1. **两条发信入口都生效**：Web 写信与提交端口发信都按该用户的设置决定是否留副本。
2. **失败也不留**：选择不保留时，成功与失败的投递都不落发件副本；失败仍以
   `502 mail_delivery_failed`（HTTP）或对应 SMTP 错误码（提交端口）如实报错，失败原因只存在于
   错误响应与运行日志。
3. **不保留 = 不能撤回**：撤回以「已发送」里的副本为入口，没有副本就没有撤回入口。接受该后果，
   设置弹窗文案写明。

## 2. 方案选型

| 方案 | 说明 | 结论 |
|---|---|---|
| A. `users` 表加列 | 仿 `twofa_policy` 先例，一个布尔列 + 邮件域接口 + 顶栏弹窗 | 改动最小，但把邮件域偏好堆进账号表 |
| B. 独立 `mail_user_settings` 表 | 用户级邮件设置单独建表，接口与界面同 A | **选定**（需求方拍板） |
| C. 实例级管理员设置 | 进 `settings_defs` 统一配置 | 与"用户配置"需求冲突，排除 |

## 3. 数据模型

新表 `mail_user_settings`，与 `users` 一对一（命名沿用 `mail_*` 家族）：

```sql
CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  keep_sent_copy  INTEGER NOT NULL DEFAULT 1 CHECK(keep_sent_copy IN (0,1)),
  updated_at      INTEGER NOT NULL
);
```

- 时间戳存 unix 秒（INTEGER）、布尔存 0/1 整数，与全库约定一致。
- 三方言迁移脚本 `apps/api/internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql` 各加同构表；
  `apps/api/internal/store/tablenames.go` 的 `logicalTables` 注册 `mail_user_settings`。
- **没有设置行 = 保留**（新用户默认维持现状）。无行是"未配置"的正常状态；读库失败是故障，
  必须报错（见 §4），两者不混淆。
- 首次 PUT 插入行，之后按 `user_id` upsert。

## 4. 服务端生效点

- `internal/domain/models.go` 加 `MailUserSettings` 模型。
- 新仓储文件 `internal/store/repo_mail_user_settings.go`（仿 `repo_mail_user_reject_rules.go` 的
  三方言写法）：`GetMailUserSettings`（无行返回默认"保留"）与 `UpsertMailUserSettings`。
- 唯一生效点在 `dispatch()`（`internal/service/mail/send.go`）：调用
  `storeSentMessage` 之前查发件人的设置。查询失败直接让本次发信失败——HTTP 返回 5xx、
  提交端口回 `451`——绝不按默认值悄悄放行。
- `keep_sent_copy = true`：行为与现状逐字一致（含失败落库 `delivery_error`、可撤回）。
- `keep_sent_copy = false`：跳过 `storeSentMessage`，成功与失败都不落副本；本域收件人的
  `direction=0` 收信记录不受影响。
- `SendResult.MessageID` 改为 `*int64`：不落副本时为 `nil`。相应调整：
  - `submission.go` 成功日志只在有副本 ID 时带 `message_id`；其中"投递失败已经落库"的注释
    按新行为改写。
  - `server/mail/mail.go` 的 502 错误 details 只在有副本时带 `id`。
- IMAP `APPEND` 到 Sent 不受影响（客户端主动保存，不是本服务的发信链路）。
- 撤回（`Recall`）不做代码改动：入口是「已发送」里的记录，无记录自然无入口。

## 5. API 契约

新端点注册在 `internal/server/mail/domain.go`，沿用 `/mail/*` 个人端点守卫模式：

| 方法 | 路径 | 守卫 | 说明 |
|---|---|---|---|
| GET | `/api/v1/mail/settings` | Login + ReadOnlyToken + SetupDone | 返回 `{keep_sent_copy: bool}`；无设置行返回默认 `true` |
| PUT | `/api/v1/mail/settings` | Login + ReadWriteToken + SetupDone | 体 `{keep_sent_copy: bool}`，upsert 后原样返回 |

既有契约变化：

- `POST /api/v1/mail/messages` 成功响应与 502 details 中的 `id`：未保留副本时为 `null`。
  文档写明 `null` 的含义是"按你的发信设置未保留副本"，不是数据缺失故障。
- 用户令牌走提交端口的发信同样受该用户设置约束（与 Web 共用 `dispatch`）。
- 设置变更自动进操作审计：`WithAudit` 包裹整个 `/api/v1` 路由组（`server/routes.go`），
  新端点与个人拒收规则走同一机制，不新增审计代码。

## 6. 前端

- **设置入口**：`AppHeader.vue` 用户下拉新增「发信设置」项（排在「个人令牌」旁），打开
  `ElDialog`（`:close-on-click-modal="false"`）：一个 `ElSwitch`（保留发件副本）+ 说明文案，
  文案写明"不保留时，发出的邮件不会出现在「已发送」，也不能撤回"。弹窗打开时 GET 现值，
  切换即 PUT，PUT 失败回滚开关并提示用户。
- **写信页**：`ComposeView.vue` 成功后按响应 `id` 跳转——非空跳「已发送」（现状），
  `null` 跳收件箱。502 错误提示逻辑不变。
- `apps/web/src/api/mail.ts` 增加 `getMailSettings` / `updateMailSettings`；类型上
  `SendMessageResponse.id` 改为可空。
- 三语言包（zh-CN / zh-TW / en）同步加键。

## 7. 文档同步

`docs/design/05-mail.md`：

- §6.2「投递结果落库」改写：是否落发件副本由发件用户的 `mail_user_settings.keep_sent_copy`
  决定，默认保留；不保留时成功与失败都不落副本。
- §6.6 或数据模型节加 `mail_user_settings` 表说明。
- §8.1 邮件接口表加 `GET/PUT /mail/settings` 两行；`POST /messages` 响应的 `id` 标注可空。
- 撤回节写明：未保留发件副本的邮件没有撤回入口。

## 8. 验证

无单测框架，交付时按下述走查并如实报告已验/未验：

- `make vet`、`make build-web`（含 vue-tsc）、`make check-i18n`。
- 本设置是用户级，不进 `AllSettingDefs`，无需 `make check-settings-keys`。
- 手动走查矩阵：设置开/关 × Web 写信/提交端口 × 投递成功/失败，共 8 个组合，核对落库、
  响应 `id`/`delivery`、错误码与日志；另核对：新用户默认保留、撤回入口仅在有副本时存在、
  IMAP APPEND 到 Sent 不受影响、设置读写仅本人可见可改。

## 9. 明确不做

- 管理员代改或查看他人该设置。
- 每封信单独勾选保留与否。
- 不保留时临时落库以支持撤回。
- 存量数据迁移或回填（新表，无存量；无行为回滚开关）。
