# 发件保留设置 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用户可以配置发件是否保留「已发送」副本；不保留时 Web 写信与提交端口发信（含投递失败）都不落发件副本。

**Architecture:** 新表 `mail_user_settings`（与 users 一对一，无行 = 默认保留）；生效点唯一在 `MailService.dispatch`；新增 `GET/PUT /api/v1/mail/settings` 供本人读写；前端顶栏用户菜单加「发信设置」弹窗，写信成功按响应 `id` 是否为 `null` 决定跳转。

**Tech Stack:** Go 1.26（chi、database/sql 三方言）、Vue 3.5 + TypeScript + Element Plus、vue-i18n（zh-CN/zh-TW/en）。

**Spec:** `docs/superpowers/specs/2026-12-22-keep-sent-copy-design.md`

## Global Constraints

- 禁止兜底：读用户设置失败必须让发信失败（HTTP 5xx / 提交端口 451），不许按默认值悄悄放行。
- 无单测框架：每个任务的验证 = `make vet` / `make build-web` / `make check-i18n` + 手动走查，交付时说明走查了什么。
- 只留现状：不写迁移脚本、兼容层、旧行为分支。迁移文件直接改三份方言的 `0001_init.sql`（校验和机制会要求既有开发库重建，属预期）。
- 注释只写"为什么"，不引用设计文档；不复述改动过程。
- 弹窗必须 `:close-on-click-modal="false"`。
- 界面文案键必须三语言包同步（`make check-i18n` 把关）。
- 用户级设置不进 `AllSettingDefs`，无需 `make check-settings-keys`。
- 提交频率：每个任务收尾一次 commit。

## File Structure

| 动作 | 文件 | 职责 |
|---|---|---|
| Modify | `apps/api/internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql` | `mail_user_settings` 建表（三方言） |
| Modify | `apps/api/internal/store/tablenames.go` | 注册逻辑表名（表前缀改写） |
| Modify | `apps/api/internal/domain/models.go` | `MailUserSettings` 模型 |
| Create | `apps/api/internal/store/repo_mail_user_settings.go` | 读（无行回默认）与 upsert |
| Modify | `apps/api/internal/service/mail/send.go` | dispatch 门控落副本；`SendResult.MessageID *int64` |
| Modify | `apps/api/internal/service/mail/submission.go` | 注释与日志适配 |
| Modify | `apps/api/internal/server/mail/mail.go` | 响应 `id` 可空；502 details 条件带 id |
| Create | `apps/api/internal/service/mail/user_settings.go` | 服务层读写设置 |
| Create | `apps/api/internal/server/mail/user_settings.go` | GET/PUT handler |
| Modify | `apps/api/internal/server/mail/domain.go` | 路由注册 |
| Modify | `apps/web/src/types/index.ts` | `MailSendResult.id` 可空、`MailSettings` |
| Modify | `apps/web/src/api/mail.ts` | `getMailSettings` / `updateMailSettings` |
| Modify | `apps/web/src/components/layout/AppHeader.vue` | 「发信设置」下拉项 + 弹窗 |
| Modify | `apps/web/src/views/mail/ComposeView.vue` | 按 `id` 跳转 |
| Modify | `apps/web/src/locales/{zh-CN,zh-TW,en}.ts` | 新文案键 |
| Modify | `docs/design/05-mail.md` | 文档同步 |

---

### Task 1: 数据层（迁移、表名注册、模型、仓储）

**Files:**
- Modify: `apps/api/internal/store/migrations/sqlite/0001_init.sql`（`mail_user_reject_rules` 建表块之后）
- Modify: `apps/api/internal/store/migrations/postgres/0001_init.sql`（`mail_user_reject_rules` 的 COMMENT 块之后）
- Modify: `apps/api/internal/store/migrations/mysql/0001_init.sql`（`mail_user_reject_rules` 建表块之后）
- Modify: `apps/api/internal/store/tablenames.go:30-36`
- Modify: `apps/api/internal/domain/models.go:281-290` 之后
- Create: `apps/api/internal/store/repo_mail_user_settings.go`

**Interfaces:**
- Consumes: 无（本任务是地基）
- Produces: `domain.MailUserSettings{UserID int64; KeepSentCopy bool; UpdatedAt int64}`；`(*store.DB).GetMailUserSettings(ctx, userID int64) (*domain.MailUserSettings, error)`（无行返回 `KeepSentCopy: true`）；`(*store.DB).UpsertMailUserSettings(ctx, userID int64, keepSentCopy bool) error`

- [ ] **Step 1: sqlite 建表**

在 `0001_init.sql` 中 `mail_user_reject_rules` 建表语句（`CONSTRAINT uk_mail_user_reject_rules_user_kind_value ...` 收尾的 `);`）之后追加：

```sql
-- 用户邮件设置：与 users 一对一。约定同全库：布尔存 0/1，时间戳存 unix 秒（INTEGER）。
-- 没有行 = 用户从未配置，各项取默认值（保留发件副本）。

CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, -- 归属用户 ID（同时是主键）
  keep_sent_copy  INTEGER NOT NULL DEFAULT 1 CHECK(keep_sent_copy IN (0,1)),  -- 是否保留发件副本
  updated_at      INTEGER NOT NULL                                            -- 更新时间（unix 秒）
);
```

- [ ] **Step 2: postgres 建表 + 注释**

postgres 版 `0001_init.sql` 前半部分是建表区、后半部分是 COMMENT 区，两处分别插入：

建表——紧跟 `mail_user_reject_rules` 的 `CREATE TABLE ... UNIQUE(user_id, kind, value)\n);` 块之后：

```sql
CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         BIGINT  NOT NULL PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  keep_sent_copy  BOOLEAN NOT NULL DEFAULT true,
  updated_at      BIGINT  NOT NULL
);
```

注释——紧跟 `COMMENT ON COLUMN mail_user_reject_rules.updated_at ...;` 之后：

```sql
COMMENT ON TABLE mail_user_settings IS '用户邮件设置：与 users 一对一，无行 = 各项取默认值';
COMMENT ON COLUMN mail_user_settings.user_id IS '归属用户 ID（同时是主键）';
COMMENT ON COLUMN mail_user_settings.keep_sent_copy IS '是否保留发件副本';
COMMENT ON COLUMN mail_user_settings.updated_at IS '更新时间（unix 秒）';
```

- [ ] **Step 3: mysql 建表**

在 mysql 版 `0001_init.sql` 中 `mail_user_reject_rules` 建表语句（`) ENGINE=InnoDB ... COMMENT='个人拒收规则...'` 收尾）之后追加：

```sql
CREATE TABLE IF NOT EXISTS mail_user_settings (
  user_id         BIGINT  NOT NULL PRIMARY KEY COMMENT '归属用户 ID（同时是主键）',
  keep_sent_copy  TINYINT NOT NULL DEFAULT 1 COMMENT '是否保留发件副本' CHECK(keep_sent_copy IN (0,1)),
  updated_at      BIGINT  NOT NULL COMMENT '更新时间（unix 秒）',
  CONSTRAINT fk_mail_user_settings_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户邮件设置：与 users 一对一，无行 = 各项取默认值';
```

- [ ] **Step 4: 注册逻辑表名**

`tablenames.go` 的 `logicalTables` 里，`"mail_user_reject_rules": true,` 之后加一行：

```go
	"mail_user_settings":     true,
```

- [ ] **Step 5: domain 模型**

`models.go` 中 `MailUserRejectRule` 结构体（281-290 行）之后加：

```go
// 用户邮件设置：与 users 一对一；库里没有行 = 各项取默认值（保留发件副本）。
type MailUserSettings struct {
	UserID       int64 `json:"-"`
	KeepSentCopy bool  `json:"keep_sent_copy"`
	UpdatedAt    int64 `json:"updated_at"`
}
```

- [ ] **Step 6: 仓储文件**

创建 `apps/api/internal/store/repo_mail_user_settings.go`：

```go
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/domain"
)

// GetMailUserSettings 取用户的邮件设置。库里没有行 = 用户从未配置，
// 返回默认值（保留发件副本）；查询本身失败必须报错，调用方不许拿默认值糊弄过去。
func (d *DB) GetMailUserSettings(ctx context.Context, userID int64) (*domain.MailUserSettings, error) {
	var keep any
	err := d.QueryRow(ctx, `SELECT keep_sent_copy FROM mail_user_settings WHERE user_id = ?`, userID).Scan(&keep)
	if errors.Is(err, sql.ErrNoRows) {
		return &domain.MailUserSettings{UserID: userID, KeepSentCopy: true}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读用户 %d 的邮件设置: %w", userID, err)
	}
	keepSentCopy, err := toBool(keep)
	if err != nil {
		return nil, fmt.Errorf("读用户 %d 的邮件设置: %w", userID, err)
	}
	return &domain.MailUserSettings{UserID: userID, KeepSentCopy: keepSentCopy}, nil
}

// UpsertMailUserSettings 整行写回用户的邮件设置；已有行按 user_id 覆盖。
func (d *DB) UpsertMailUserSettings(ctx context.Context, userID int64, keepSentCopy bool) error {
	now := Now()
	q := d.Dialect().UpsertOverwrite("mail_user_settings", "user_id",
		[]string{"user_id", "keep_sent_copy", "updated_at"},
		[]string{"keep_sent_copy", "updated_at"}, Placeholders(3))
	if _, err := d.Exec(ctx, q, userID, keepSentCopy, now); err != nil {
		return fmt.Errorf("写用户 %d 的邮件设置: %w", userID, err)
	}
	return nil
}
```

（`toBool`、`Now`、`Placeholders`、`Dialect().UpsertOverwrite` 均为 store 包现成辅助，先例见 `repo_mail_user_reject_rules.go` 与 `repo_setting.go:119`。）

- [ ] **Step 7: 验证**

Run: `make vet`
Expected: 通过，无输出错误。

Run: `go build ./...`（在 `apps/api` 下）
Expected: 编译通过。

- [ ] **Step 8: Commit**

```bash
git add apps/api/internal/store/migrations apps/api/internal/store/tablenames.go \
  apps/api/internal/store/repo_mail_user_settings.go apps/api/internal/domain/models.go \
  docs/superpowers
git commit -m "feat(mail): 新增 mail_user_settings 用户邮件设置表与仓储"
```

---

### Task 2: 发送链路生效点（dispatch 门控 + MessageID 可空）

**Files:**
- Modify: `apps/api/internal/service/mail/send.go:44-52,65-125`
- Modify: `apps/api/internal/service/mail/submission.go:157-171`
- Modify: `apps/api/internal/server/mail/mail.go:95-99,569-586`

**Interfaces:**
- Consumes: Task 1 的 `(*store.DB).GetMailUserSettings`
- Produces: `mail.SendResult{MessageID *int64; SentAt int64; Delivery string}`（`MessageID == nil` = 未保留发件副本）；HTTP `POST /mail/messages` 响应 `id` 与 502 details `id` 可为 `null`

- [ ] **Step 1: SendResult 改可空**

`send.go` 中：

```go
// SendResult 是一次写信的结果。
type SendResult struct {
	// MessageID 是发件人「已发送」里那封邮件的 ID；用户设置了不保留发件副本时为 nil。
	MessageID *int64
	// SentAt 是发信时间（unix 秒）。
	SentAt int64
	// Delivery 是投递结果：sent / partial / failed。
	Delivery string
}
```

- [ ] **Step 2: dispatch 读设置并门控落副本**

`dispatch` 开头加设置读取（在任何出网与落库动作之前，读失败就不发这封信）；原 `sentMessageID` 块改为门控；成功日志条件带 `message_id`。改后全文：

```go
// dispatch 把一封写信请求跑完：拼报文、投外部收件人、落本地收件人与发件人副本。
func (s *MailService) dispatch(ctx context.Context, user *domain.User, msg *composeMessage,
	cfg config.MailServerConfig) (*SendResult, error) {
	settings, err := s.db.GetMailUserSettings(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("发信前读取用户 %d 的邮件设置: %w", user.ID, err)
	}
	sentAt := time.Now()
	messageID := newMessageID(mailDomain(msg.From))
	raw, err := buildMIMEMessage(msg, messageID, sentAt)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > int64(cfg.MaxMessageBytes) {
		return nil, fmt.Errorf("%w: 邮件大小 %d 字节超过上限 %d 字节",
			faults.ErrInvalidUserInput, len(raw), cfg.MaxMessageBytes)
	}

	localTargets, external, err := s.splitRecipients(ctx, cfg, msg)
	if err != nil {
		return nil, err
	}

	var deliveryErr error
	if len(external) > 0 {
		signed, err := s.signOutgoing(cfg, raw, mailDomain(msg.From))
		if err != nil {
			return nil, err
		}
		raw = signed
		deliveryErr = s.deliver(ctx, cfg, msg.From, external, raw)
	}

	result := &SendResult{SentAt: sentAt.Unix(), Delivery: deliverySent}
	if deliveryErr != nil {
		if len(localTargets) > 0 {
			result.Delivery = deliveryPartial
		} else {
			result.Delivery = deliveryFailed
		}
	}

	// 不保留发件副本时成功与失败都不落：失败原因只存在于错误响应与运行日志。
	if settings.KeepSentCopy {
		storedID, err := s.storeSentMessage(ctx, user, msg, messageID, raw, result.SentAt, deliveryErr)
		if err != nil {
			return nil, err
		}
		result.MessageID = &storedID
	}

	if len(localTargets) > 0 {
		if err := s.storeLocalDelivery(ctx, msg, messageID, localTargets, sentAt.Unix()); err != nil {
			return nil, err
		}
	}

	if deliveryErr != nil {
		return result, fmt.Errorf("%w: %w", faults.ErrMailDeliveryFailed, deliveryErr)
	}
	logArgs := []any{
		"from", msg.From,
		"recipients", msg.AllRecipients(),
		"local_recipients", len(localTargets),
		"external_recipients", len(external),
	}
	if result.MessageID != nil {
		logArgs = append(logArgs, "message_id", *result.MessageID)
	}
	s.logger.Info("邮件已发出", logArgs...)
	return result, nil
}
```

- [ ] **Step 3: 提交端口适配**

`submission.go` 中把投递失败注释与成功日志改为：

```go
	result, err := s.dispatch(context.Background(), sess.user, msg, cfg)
	if err != nil {
		if errors.Is(err, faults.ErrMailDeliveryFailed) {
			// 失败副本留不留由发件用户的设置决定，错误码都与投递结果对应，
			// 对端据错误码决定要不要重试。
			return smtpError(smtpCodeForDelivery(err), err.Error())
		}
		return smtpError(451, err.Error())
	}
	logArgs := []any{"remote", sess.remoteAddr, "username", sess.user.Username, "recipients", sess.recipients}
	if result.MessageID != nil {
		logArgs = append(logArgs, "message_id", *result.MessageID)
	}
	s.logger.Info("提交端口发出一封邮件", logArgs...)
	return nil
```

- [ ] **Step 4: HTTP handler 适配**

`mail.go` 中 `SendMessageResponse` 改为：

```go
type SendMessageResponse struct {
	// ID 为 null = 发件人设置了不保留发件副本，「已发送」里没有这条记录。
	ID       *int64 `json:"id"`
	SentAt   int64  `json:"sent_at"`
	Delivery string `json:"delivery"`
}
```

502 分支的 details 条件带 `id`：

```go
		if errors.Is(err, faults.ErrMailDeliveryFailed) && result != nil {
			// 本域收件人已收到、外部收件人没送到时要说清区别：
			// 「本地已送达，外部失败」与「全部失败」对用户是两件事。
			message := "邮件投递失败"
			if result.Delivery == "partial" {
				message = "本域收件人已收到，外部收件人投递失败"
			}
			details := map[string]any{"delivery": result.Delivery}
			if result.MessageID != nil {
				details["id"] = *result.MessageID
			}
			webapp.WriteErrorDetails(w, http.StatusBadGateway, webapp.ErrCodeMailDeliveryFailed,
				message, details)
			return
		}
```

成功分支 `ID: result.MessageID` 写法不变（类型已随结构体改为指针）。

- [ ] **Step 5: 验证**

Run: `make vet`
Expected: 通过。

走查（需本地实例，地址按环境替换，下同）：用一个登录会话发一封只含本域收件人的信，确认响应 `id` 非空、`GET /api/v1/mail/messages?folder=sent` 能看到（现状回归——本任务后默认仍保留）。

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/service/mail/send.go apps/api/internal/service/mail/submission.go \
  apps/api/internal/server/mail/mail.go
git commit -m "feat(mail): 发件副本按用户邮件设置落库，SendResult.MessageID 改可空"
```

---

### Task 3: 发信设置服务层与 HTTP 端点

**Files:**
- Create: `apps/api/internal/service/mail/user_settings.go`
- Create: `apps/api/internal/server/mail/user_settings.go`
- Modify: `apps/api/internal/server/mail/domain.go:51-56`（个人拒收规则注册块之后）

**Interfaces:**
- Consumes: Task 1 的 `GetMailUserSettings` / `UpsertMailUserSettings`
- Produces: `(*MailService).GetMailSettings(ctx, userID int64) (MailSettingsResult, error)`；`(*MailService).UpdateMailSettings(ctx, userID int64, keepSentCopy *bool) (MailSettingsResult, error)`；`GET/PUT /api/v1/mail/settings`，请求/响应体 `{"keep_sent_copy": bool}`

- [ ] **Step 1: 服务层**

创建 `apps/api/internal/service/mail/user_settings.go`：

```go
package mail

import (
	"context"
	"fmt"

	"github.com/lau6code/lc-mail/apps/api/internal/service/faults"
)

// MailSettingsResult 是发信设置的读写返回体。
type MailSettingsResult struct {
	KeepSentCopy bool `json:"keep_sent_copy"`
}

// GetMailSettings 取本人邮件设置；库里无行时返回默认值（保留发件副本）。
func (s *MailService) GetMailSettings(ctx context.Context, userID int64) (MailSettingsResult, error) {
	settings, err := s.db.GetMailUserSettings(ctx, userID)
	if err != nil {
		return MailSettingsResult{}, err
	}
	return MailSettingsResult{KeepSentCopy: settings.KeepSentCopy}, nil
}

// UpdateMailSettings 整份写回本人邮件设置。缺 keep_sent_copy 字段按非法输入拒绝：
// 当成 false 会静默改掉用户没打算改的行为。
func (s *MailService) UpdateMailSettings(ctx context.Context, userID int64, keepSentCopy *bool) (MailSettingsResult, error) {
	if keepSentCopy == nil {
		return MailSettingsResult{}, fmt.Errorf("%w: 缺少 keep_sent_copy 字段", faults.ErrInvalidUserInput)
	}
	if err := s.db.UpsertMailUserSettings(ctx, userID, *keepSentCopy); err != nil {
		return MailSettingsResult{}, err
	}
	return MailSettingsResult{KeepSentCopy: *keepSentCopy}, nil
}
```

- [ ] **Step 2: HTTP handler**

创建 `apps/api/internal/server/mail/user_settings.go`：

```go
package mail

import (
	"net/http"

	"github.com/lau6code/lc-mail/apps/api/internal/server/webapp"
)

// MailSettingsRequest 是发信设置的请求体。指针使「没传字段」与「传了 false」可区分，
// 没传按非法输入拒绝，不按默认值处理。
type MailSettingsRequest struct {
	KeepSentCopy *bool `json:"keep_sent_copy"`
}

func (h *Handlers) handleGetMailSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	settings, err := h.Mail.GetMailSettings(r.Context(), u.ID)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, settings)
}

func (h *Handlers) handleUpdateMailSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requireMail(w) {
		return
	}
	u, ok := h.RequestUser(w, r)
	if !ok {
		return
	}
	var req MailSettingsRequest
	if err := h.DecodeJSON(w, r, &req); err != nil {
		h.WriteDecodeError(w, r, err)
		return
	}
	settings, err := h.Mail.UpdateMailSettings(r.Context(), u.ID, req.KeepSentCopy)
	if err != nil {
		h.WriteErrorFor(w, r, err)
		return
	}
	webapp.WriteJSON(w, http.StatusOK, settings)
}
```

- [ ] **Step 3: 路由注册**

`domain.go` 的个人拒收规则注册块之后加：

```go
	// 发信设置：只对本人；库里无设置行时 GET 返回默认值（保留发件副本）。
	r.With(g.Login, g.ReadOnlyToken, g.SetupDone).Get("/mail/settings", h.handleGetMailSettings)
	r.With(g.Login, g.ReadWriteToken, g.SetupDone).Put("/mail/settings", h.handleUpdateMailSettings)
```

（设置变更审计不用写代码：`WithAudit` 包裹整个 `/api/v1` 路由组，见 `server/routes.go`。）

- [ ] **Step 4: 验证**

Run: `make vet`
Expected: 通过。

手动走查（本地实例登录会话的 Cookie/令牌记为 `$AUTH`）：

```bash
curl -s -b "$AUTH" http://localhost:8080/api/v1/mail/settings
# 期望 {"keep_sent_copy":true}
curl -s -b "$AUTH" -X PUT -H 'Content-Type: application/json' -d '{"keep_sent_copy":false}' \
  http://localhost:8080/api/v1/mail/settings
# 期望 {"keep_sent_copy":false}；再 GET 应回 false
curl -s -b "$AUTH" -X PUT -H 'Content-Type: application/json' -d '{}' \
  http://localhost:8080/api/v1/mail/settings
# 期望 400 invalid_request（faults.ErrInvalidUserInput 的既有对外映射），不是默默保存 false
```

设置关断后发信走查：`POST /mail/messages`（本域收件人）→ 201 且 `"id": null`，`GET /mail/messages?folder=sent` 看不到这封；本域收件人收件箱能看到。

- [ ] **Step 5: Commit**

```bash
git add apps/api/internal/service/mail/user_settings.go apps/api/internal/server/mail/user_settings.go \
  apps/api/internal/server/mail/domain.go
git commit -m "feat(mail): 新增 GET/PUT /mail/settings 发信设置端点"
```

---

### Task 4: 前端（类型、API、发信设置弹窗、写信页跳转、三语言包）

**Files:**
- Modify: `apps/web/src/types/index.ts:296-301`
- Modify: `apps/web/src/api/mail.ts`（`sendMessage` 附近）
- Modify: `apps/web/src/components/layout/AppHeader.vue`
- Modify: `apps/web/src/views/mail/ComposeView.vue:44-52`
- Modify: `apps/web/src/locales/zh-CN.ts`、`zh-TW.ts`、`en.ts`（`header` 块与新的 `mailSettings` 块）

**Interfaces:**
- Consumes: Task 3 的 `GET/PUT /api/v1/mail/settings`；Task 2 的可空 `id`
- Produces: `getMailSettings(): Promise<MailSettings>`、`updateMailSettings(settings: MailSettings): Promise<MailSettings>`、`MailSettings { keep_sent_copy: boolean }`、`MailSendResult.id: Id | null`

- [ ] **Step 1: 类型**

`types/index.ts` 中 `MailSendResult` 改为：

```ts
export interface MailSendResult {
  /** null = 发件人设置了不保留发件副本，「已发送」里没有这条记录。 */
  id: Id | null
  /** unix 秒 */
  sent_at: number
  delivery: MailDelivery
}
```

同文件加：

```ts
/** 本人发信设置，与后端 MailSettingsResult 逐字一致。 */
export interface MailSettings {
  keep_sent_copy: boolean
}
```

- [ ] **Step 2: API 函数**

`api/mail.ts` 的 `sendMessage` 之后加（`get`/`put` 已在该文件 import；`MailSettings` 加入 `@/types` 的 import 列表）：

```ts
/** 读本人的发信设置；后端在库里没有设置行时返回默认值。 */
export function getMailSettings(): Promise<MailSettings> {
  return get<MailSettings>('/api/v1/mail/settings')
}

/** 整份写回发信设置，后端回落库后的值。 */
export function updateMailSettings(settings: MailSettings): Promise<MailSettings> {
  return put<MailSettings>('/api/v1/mail/settings', settings)
}
```

- [ ] **Step 3: 顶栏「发信设置」弹窗**

`AppHeader.vue`：

icon import 行加 `Promotion`；element-plus import 加 `ElSwitch`；新增 import：

```ts
import { getMailSettings, updateMailSettings } from '@/api/mail'
```

script 中 `const tokensVisible = ref(false)` 之后加：

```ts
const mailSettingsVisible = ref(false)
const mailSettingsLoading = ref(false)
const mailSettingsSaving = ref(false)
const keepSentCopy = ref(true)

watch(mailSettingsVisible, async (open) => {
  if (!open) return
  mailSettingsLoading.value = true
  try {
    keepSentCopy.value = (await getMailSettings()).keep_sent_copy
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
    mailSettingsVisible.value = false
  } finally {
    mailSettingsLoading.value = false
  }
})

/** 切换即保存：后端报错时回滚开关并提示，不让界面停在没生效的状态。 */
async function onKeepSentCopyChange(value: string | number | boolean) {
  const next = Boolean(value)
  mailSettingsSaving.value = true
  try {
    const saved = await updateMailSettings({ keep_sent_copy: next })
    keepSentCopy.value = saved.keep_sent_copy
    ElMessage.success(t('mailSettings.saved'))
  } catch (err) {
    keepSentCopy.value = !next
    ElMessage.error(errorMessageFrom(err))
  } finally {
    mailSettingsSaving.value = false
  }
}
```

模板：用户下拉里「个人令牌」项之前加一项：

```html
            <ElDropdownItem :icon="Promotion" @click="mailSettingsVisible = true">
              {{ t('header.mailSettings') }}
            </ElDropdownItem>
```

`<AvatarDialog ... />` 之后加弹窗：

```html
  <ElDialog
    v-model="mailSettingsVisible"
    :title="t('mailSettings.title')"
    width="420px"
    :close-on-click-modal="false"
  >
    <div class="mail-settings">
      <div class="mail-settings__row">
        <span>{{ t('mailSettings.keepSentCopy') }}</span>
        <ElSwitch :model-value="keepSentCopy" :disabled="mailSettingsLoading || mailSettingsSaving"
          @update:model-value="onKeepSentCopyChange" />
      </div>
      <p class="mail-settings__hint">{{ t('mailSettings.hint') }}</p>
    </div>
  </ElDialog>
```

scoped style 加：

```css
.mail-settings__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.mail-settings__hint {
  margin-top: 12px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
  line-height: 1.6;
}
```

- [ ] **Step 4: 写信页跳转**

`ComposeView.vue` 的 `onSubmit` 改为：

```ts
async function onSubmit(request: MailSendRequest) {
  sending.value = true
  try {
    const result = await sendMessage(request)
    ElMessage.success(t('mail.sendSuccess'))
    // id 为 null = 按发信设置没留副本，跳「已发送」只会看到空列表，回收件箱。
    if (result.id === null) {
      await router.push({ name: 'mail-inbox' })
    } else {
      await router.push({ name: 'mail-inbox', query: { folder: 'sent' } })
    }
  } catch (err) {
    ElMessage.error(sendFailureText(err))
  } finally {
    sending.value = false
  }
}
```

- [ ] **Step 5: 三语言包**

`zh-CN.ts`：`header` 块内 `tokens:` 之前加 `mailSettings: '发信设置',`；`header` 块之后加：

```ts
  mailSettings: {
    title: '发信设置',
    keepSentCopy: '在「发件箱」保留发件副本',
    hint: '关闭后，发出的邮件不会出现在「发件箱」，也无法撤回。投递失败时仍会当场报错。',
    saved: '发信设置已保存',
  },
```

`zh-TW.ts`：对应加 `mailSettings: '發信設置',` 与：

```ts
  mailSettings: {
    title: '發信設置',
    keepSentCopy: '在「寄件匣」保留寄件副本',
    hint: '關閉後，發出的郵件不會出現在「寄件匣」，也無法撤回。投遞失敗時仍會當場報錯。',
    saved: '發信設置已儲存',
  },
```

`en.ts`：对应加 `mailSettings: 'Sending settings',` 与：

```ts
  mailSettings: {
    title: 'Sending Settings',
    keepSentCopy: 'Keep a copy of sent messages in Sent',
    hint: 'When off, sent messages do not appear in the Sent folder and cannot be recalled. Delivery failures are still reported immediately.',
    saved: 'Sending settings saved',
  },
```

（「发件箱 / 寄件匣 / Sent」措辞与 `mail.sent` 现有键一致。）

- [ ] **Step 6: 验证**

Run: `make check-i18n`
Expected: 通过（三语言键结构一致、代码引用键存在）。

Run: `make build-web`
Expected: vue-tsc 类型检查 + 构建通过。

手动走查：顶栏菜单出现「发信设置」→ 打开显示当前值 → 关断（成功提示）→ 关断后写信：成功提示 + 跳到收件箱、发件箱里没有这封 → 打开弹窗切回保留 → 写信跳「发件箱」。

- [ ] **Step 7: Commit**

```bash
git add apps/web/src
git commit -m "feat(web): 发信设置弹窗与不保留副本时的写信页跳转"
```

---

### Task 5: 设计文档同步与整体验收

**Files:**
- Modify: `docs/design/05-mail.md`（§3 数据模型、§6.2、§6.4 相关句、§6.8、§8.1）

**Interfaces:**
- Consumes: Task 1-4 的全部产出
- Produces: 文档与实现同一份说法

- [ ] **Step 1: 数据模型节加 §3.8**

§3.7 之后加（格式对齐 §3.7）：

```markdown
### 3.8 `mail_user_settings` —— 用户邮件设置

归属用户本人的邮件偏好，与 `users` 一对一。表结构写在
`internal/store/migrations/{sqlite,postgres,mysql}/0001_init.sql`。

| 列 | 类型 | 说明 |
|---|---|---|
| `user_id` | 主键，外键 → `users(id)` | 归属用户 |
| `keep_sent_copy` | 布尔 | 发信是否在「已发送」留副本，默认保留 |
| `updated_at` | 整数 | 更新时间（unix 秒） |

库里没有行 = 用户从未配置，各项取默认值；这与查询失败是两回事，后者直接让发信失败。
```

- [ ] **Step 2: 改 §6.2 落库规则**

「投递结果落库」一段改为：

```markdown
是否保留发件副本由发件用户的 `mail_user_settings.keep_sent_copy` 决定（默认保留，
见 §3.8）：

- 保留：成功落 `direction=1`、`folder=sent`、`sent_at` 写时间、`delivery_error` 为空；
  失败同样落库，`delivery_error` 写失败原因，HTTP 返回 `502 mail_delivery_failed`。
- 不保留：成功与失败都不落发件副本；失败仍以 `502 mail_delivery_failed`（或提交端口的
  SMTP 错误码）如实报错，失败原因只存在于错误响应与运行日志。

两条发信入口（Web 写信、提交端口）共用这条判定。读取该设置的库查询失败时本次发信直接
失败，不按默认值放行。本域收件人的 `direction=0` 收信记录不受该设置影响。
```

§6.2 共同约束里"同时给发起用户留一份 `direction=1`、文件夹 `sent` 的副本"一句补上"（该用户保留发件副本时）"。

- [ ] **Step 3: 改 §6.8 撤回边界**

撤回节末尾加一句：

```markdown
- 用户设置不保留发件副本时，发出的信没有「已发送」记录，也就没有撤回入口。
```

- [ ] **Step 4: 改 §8.1 端点表**

`POST /messages` 行的响应改为 `201 {id, sent_at, delivery:"sent"}`，并在表后说明补一行：

```markdown
- `POST /messages` 响应与投递失败 details 里的 `id`：发件人设置不保留副本时为 `null`，含义是"按你的发信设置未落发件副本"，不是数据缺失。
```

个人拒收规则行之后加两行：

```markdown
| GET | `/settings` | 读本人发信设置；库里无行时返回默认值 | `{keep_sent_copy: bool}` |
| PUT | `/settings` | 整份写回发信设置。体 `{keep_sent_copy: bool}`，缺字段回 400 | 200 `{keep_sent_copy: bool}` |
```

- [ ] **Step 5: 全文一致性检查**

Run: `grep -n "留一份\|发件副本\|已发送" docs/design/05-mail.md`
Expected: 除本任务写入的新表述外，无遗留"无条件落副本"的旧说法；§6.4 提交端口一节如有与此矛盾的表述一并改（当前提交端口节描述共用投递链路，无需另改）。

- [ ] **Step 6: 整体验收**

依次 Run：`make vet`、`make build-web`、`make check-i18n`。

手动走查矩阵（设置开/关 × Web 写信/提交端口 × 本域成功/外发失败）：

- [ ] 默认（新用户）：Web 写信成功 → `id` 非空、发件箱可见、可撤回。
- [ ] 关断后：Web 写信成功 → `id` 为 `null`、发件箱无此信、收件人（本域）收到。
- [ ] 关断后：外发失败（可临时把 `mail_server.relay_host` 指向不可达端口制造失败）→ 502 且 details 无 `id`、发件箱无记录、运行日志有失败原因。
- [ ] 开断后：外发失败 → 502 且 details 带 `id`、发件箱可见失败记录（现状回归）。
- [ ] 提交端口：Thunderbird 或 `swaks`/openssl s_client 走 587 各发一封（开/断），核对上述行为；`APPEND` 到 IMAP Sent 不受设置影响。
- [ ] 只读令牌 GET `/mail/settings` 可；只读令牌 PUT 回令牌权限错误；他人无法读写本人设置。
- [ ] 弹窗不能点遮罩关闭；PUT 失败时开关回滚并有错误提示。

- [ ] **Step 7: Commit**

```bash
git add docs/design/05-mail.md
git commit -m "docs: 发件保留设置写入设计文档"
```

---

## Self-Review 记录

1. Spec 覆盖：§3 数据模型 → Task 1；§4 生效点 → Task 2；§5 API → Task 3；§6 前端 → Task 4；§7 文档 + §8 验证 → Task 5。无遗漏。
2. 类型一致：`MailSettingsResult`/`MailSettings`/`keep_sent_copy` 字段名 Go 与 TS 逐字一致；`SendResult.MessageID *int64` 与 `SendMessageResponse.ID *int64`、前端 `Id | null` 对齐。
3. 占位符：无 TBD/待定；所有走查命令给出期望输出。
