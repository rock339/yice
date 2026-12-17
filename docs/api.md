# 一册 / yice HTTP API 与契约说明（对齐 v0.4）

> 设计基线：`yice-design.md`（v0.4；该设计稿不在本仓库内，仓库内以本文档为契约来源）。
> 程序版本：`0.4.0`（对齐设计基线 v0.4；`/healthz`、`/setup/status`、导出/备份 manifest 与 `yice version` 共用 `internal/version.Version` 单一来源）。文末第 13 节列出文档未写清处及本实现的补全原则，第 14 节列出已知残余限制。

- 基础路径：`/api/v1`；健康检查 `GET /healthz`
- 数据格式：JSON（导出/备份除外）；时间戳 JSON 使用 RFC 3339 UTC（`2026-12-17T08:00:00Z`）；日期 `YYYY-MM-DD`
- SQLite 存储：日期字段为 `YYYY-MM-DD`；instant 字段为 UTC 毫秒整数 `INTEGER` + IANA 时区；生命周期时间（`created_at/updated_at/deleted_at` 等）为 UTC RFC 3339 文本
- 金额：整数最小货币单位 `amount_minor`，禁止浮点；ISO 4217 三位大写币种
- 所有表统一 `yice_` 前缀；主表 + 类型侧表；`yice_occurrences` 不存标题/正文，也不存任何提醒状态
- 管理后台：`/admin/*`，内嵌静态资源（`go:embed`），无默认密码

## 1. 统一错误体

```json
{
  "error": {
    "code": "version_conflict",
    "message": "If-Match rev is outdated",
    "details": { "current": { "...": "..." } },
    "request_id": "019...uuidv7"
  }
}
```

- 响应头 `X-Request-ID` 与 `request_id` 一致
- 关键业务错误码与 HTTP 状态：

| HTTP | code | 场景 |
| --- | --- | --- |
| 400 | `validation_failed` | 字段级校验失败；`message` 为可操作原因，`details.field` 指出字段（嵌套项如 `terms[0].amount_minor`） |
| 400 | `invalid_request` / `invalid_json` | 请求结构/范围错误或 JSON 语法错误；`invalid_json` 在 JSON 类型不匹配时给 `details.field`，语法错误时给 `details.offset` |
| 400 | `unsupported_recurrence` | 重复规则超出 v1 子集（如 MONTHLY+BYDAY、COUNT 与 UNTIL 同时出现） |
| 400 | `invalid_setup_token` / `invalid_token` | 一次性令牌无效/过期/已用 |
| 400 | `invalid_password` | 当前密码错误或新密码不合规（10–256 字符） |
| 400 | `idempotency_key_required` | 创建/批量接口缺少 `Idempotency-Key` |
| 400 | `if_match_required` | 更新接口缺少 `If-Match` |
| 400 | `username_mismatch` | 删除账户二次确认用户名不匹配 |
| 401 | `invalid_credentials` / `unauthorized` | 登录失败（不区分用户不存在/密码错）/ 未认证 |
| 401 | `session_revoked` | 会话已吊销 |
| 403 | `setup_required` | 实例尚未初始化（除健康检查、`/setup/status`、`/setup` 外全部接口） |
| 403 | `account_disabled` | 账户已停用 |
| 403 | `forbidden` | 权限不足（只读 token 写操作、API token 访问 admin/安全接口） |
| 403 | `csrf_failed` | Cookie 会话写操作缺少/错误 `X-CSRF-Token`，或跨源 `Origin` |
| 404 | `not_found` | 不存在 / 不属于当前 owner / 已软删除 |
| 409 | `version_conflict` | `If-Match` / `base_rev` 过期；`details.current` 返回当前版本 |
| 409 | `diary_date_taken` | 同一 owner 同日已有未删除日记 |
| 409 | `occurrence_already_settled` | 订阅同一期已结算（未作废） |
| 409 | `cursor_expired` | 游标失效；`details.resync_required=true`，引导走 `/sync/bootstrap` |
| 409 | `already_initialized` / `conflict` / `email_taken` / `idempotency_conflict` | 状态或唯一性冲突（通用 `conflict` 不暴露 SQL 细节） |
| 429 | `account_locked` / `rate_limited` | 登录连续失败锁定或 IP 限速 |
| 500 | `internal_error` / `backup_failed` / `attachment_read_failed` | 服务端内部错误：对外返回稳定 `code` 与通用 `message`（附 `request_id`，可据此关联日志），真实根因只写服务端日志并带 `request_id` |
| 502 | `smtp_error` / `smtp_test_failed` / `bark_test_failed` | 上游通知通道失败；`message` 给出排查方向，详细错误仅进日志（带 `request_id`） |
| 503 | `database_busy` / `database_unavailable` | SQLite 锁竞争或存储故障；`details.retryable=true`，响应带 `Retry-After`，日志含 `request_id` 与根因 |

## 2. 初始化、认证与账户（单 owner）

v1 严格单 owner：`yice_instance` 单行约束唯一 owner；不提供注册、邀请、添加成员或多角色。

### 2.1 初始化

- `GET /api/v1/setup/status`（公开）→ `{"initialized":false,"setup_required":true,"version":"0.4.0","instance_name":"一册"}`
- 首次启动 `yice serve` 生成 32 字节随机 setup token（24h 有效，一次性），打印到日志并写入 `<data-dir>/setup-token`（0600）；丢失时执行 `yice admin setup-token` 重新生成并作废旧 token
- 初始化前除 `/healthz`、`/api/v1/setup/status`、`POST /api/v1/setup` 外所有 API 返回 `403 setup_required`

`POST /api/v1/setup`（公开）：

```json
{
  "token": "setup-token-from-file",
  "username": "owner",
  "email": "owner@example.com",
  "password": "至少10位密码",
  "client_kind": "web",
  "device_name": "Chrome"
}
```

- 成功 `201`：`{"user":{...},"session":{...},"csrf_token":"...","token":"仅非 web 客户端"}`；web 同时下发 Cookie；删除 setup-token 文件；写审计
- 重复初始化 `409 already_initialized`；token 无效 `400 invalid_setup_token`

### 2.2 登录与会话

- 登录用「用户名或绑定邮箱 + 密码」：`POST /api/v1/auth/login`
  - 请求：`{"login":"owner 或 owner@example.com","password":"...","client_kind":"web|ios|macos","device_name":"..."}`（也接受 `username`/`email` 字段）
  - 成功 `200`：`user`、`session`、`csrf_token`；`client_kind=web` 下发 `yice_session` Cookie（`HttpOnly`、`SameSite=Lax`、HTTPS 或 `--cookie-secure` 时 `Secure`），原生客户端返回 `token`（只存哈希，Bearer 使用）
  - 连续失败 5 次后按账号指数退避锁定（5m 起，最长 1h）；同一 IP 10 分钟内 20 次失败锁定 10 分钟
  - 账户停用且凭据正确 → `403 account_disabled`；错误凭据统一 `401 invalid_credentials`
- 有效期：原生会话 30 天滑动续期、绝对上限 90 天；web 后台会话 12 小时空闲、绝对上限 24 小时
- `GET /api/v1/auth/me` → `user`、`auth`（`type: session|token`、`session_id`、`token_id`、`scopes`）、`session`（若会话认证）、`csrf_token`
- `POST /api/v1/auth/logout` → 吊销当前会话、清 Cookie
- `GET /api/v1/me/sessions?status=active|expired|revoked&client_kind=&limit=`
- `DELETE /api/v1/me/sessions/{id}`（吊销当前会话会清 Cookie）
- `POST /api/v1/me/sessions/revoke-others`

Cookie 会话写操作必须携带 `X-CSRF-Token`（值来自登录/me 响应）；`Origin` 头存在时还必须与站点或 `base_url` 同源。Bearer 会话/API token 不走 CSRF。

### 2.3 改密、找回与停用删除

- `POST /api/v1/auth/password`（仅 owner 会话，API token 禁止）：`{"current_password":"...","new_password":"..."}`
  - 成功后轮换当前会话令牌（Cookie 同步更新；Bearer 客户端在响应 `token` 拿到新令牌）、吊销其他所有会话、作废未使用的找回令牌；**不自动吊销 API token**
- `POST /api/v1/auth/password/forgot`：`{"email":"..."}`，无论邮箱是否存在均 `202 {"ok":true}`；存在且启用时生成 15 分钟找回令牌，配置 SMTP 时发送链接 `<base_url>/admin/login?token=...`
- `POST /api/v1/auth/password/reset`：`{"token":"...","new_password":"..."}`；成功后吊销全部会话与 API token
- 停用/删除在管理端进行（第 10 节）：停用需重新输入密码并吊销全部会话与 token，登录拒绝；仅宿主机 `yice admin enable` 可恢复；删除需重新输入密码并输入用户名，清理全部业务数据/字典/投影/提醒/同步日志/幂等/设置/账号与附件文件，保留一条无内容 `account_deleted` 审计，返回未初始化状态并重新生成 setup-token 文件

### 2.4 个人 API token

- 范围 `read` 或 `write`；过期天数默认 90，最大 365；前缀 `yice_pat_`；明文仅创建时返回一次
- `GET /api/v1/me/tokens`
- `POST /api/v1/me/tokens`：`{"name":"cli","scopes":"write","expires_in_days":90}` → `201 {"token":{...},"secret":"yice_pat_..."}`
- `DELETE /api/v1/me/tokens/{id}`
- API token 不能访问 `/api/v1/admin/*`、`/api/v1/me/sessions*`、`/api/v1/me/tokens*`、`/api/v1/auth/password`；`read` token 发起任何写请求返回 `403 forbidden`

## 3. 数据模型（对齐 v0.4）

六种记录类型（**七种能力不是七种记录类型**，日历是投影视图）：

`todo` / `memo` / `diary` / `event` / `ledger_entry` / `subscription`

主表 `yice_items`：`id(UUIDv7) · owner_id · type · title · body_md · created_at · updated_at · deleted_at · rev`

类型侧表与字典（字段与 v0.4 §2.1/2.2 一致）：

- `yice_todos(item_id, list_id, status, due_date, due_at, due_tz, priority, completed_at)`
- `yice_diaries(item_id, owner_id, diary_date, UNIQUE(owner_id, diary_date))`
- `yice_events(item_id, starts_at, ends_at, start_date, end_date, all_day, tz, location)`
- `yice_ledger_entries(item_id, occurred_date, direction, amount_minor, currency, account_id, to_account_id, category_id, subscription_id, period_key, voided_at)` + 部分唯一索引 `UNIQUE(subscription_id, period_key) WHERE subscription_id IS NOT NULL AND period_key IS NOT NULL AND voided_at IS NULL`
- `yice_subscriptions(item_id, status, start_date, end_date, tz, account_id, category_id)`
- `yice_subscription_terms(id, subscription_id, effective_from, amount_minor, currency, freq, interval, billing_day, month_end_policy, tz)`（改价/改周期新增版本，不改写历史）
- `yice_recurrence_rules(item_id, freq, interval, byday, count, until, tz, invalid_date_policy)`
- `yice_recurrence_exceptions(item_id, occurrence_key, action, override_starts_at, override_ends_at, override_start_date, override_end_date)`
- `yice_todo_completions(item_id, occurrence_key, completed_at)`
- `yice_lists` / `yice_accounts` / `yice_categories` / `yice_tags` / `yice_item_tags`
- `yice_change_log(seq, owner_id, entity_kind, entity_id, rev, op, changed_at)`、`yice_idempotency`、`yice_schema_migrations`、`yice_instance`、`yice_setup_tokens`、`yice_recovery_tokens`、`yice_users`、`yice_sessions`、`yice_api_tokens`、`yice_audit_log`
- 提醒/通知：`yice_reminders`、`yice_reminder_jobs`、`yice_reminder_deliveries`、`yice_smtp_settings`、`yice_bark_devices`、`yice_user_settings`
- 附件（v1 Top5 M7）：`yice_attachments`
- 实现补充列（文档未列但需要）：`yice_sessions.csrf_token`；字典/条款/例外/完成/规则的 `rev`；`yice_instance.projection_epoch`；`yice_reminder_jobs.created_at/updated_at`；`yice_runtime_settings`（运行时设置，见第 10 节）

约束语义：

- 金额无浮点；统计按币种分别汇总
- 日记同日唯一；删除为墓碑，同日重建复活原 item（同一 id）
- 账目不做物理删除：DELETE 写 `voided_at` 并从统计/投影排除；作废后解除该期结算唯一约束；支持 `/restore` 撤销作废
- 所有可同步实体变更（含删除）递增 `rev` 并写入 `yice_change_log`
- UUIDv7：创建时可省略由服务端生成；若显式提供必须是合法 UUIDv7，否则 `400 invalid_request`

## 4. 类型资源 API（不做通用 `/items`）

除 GET/删除外，创建实体接口**必须**带 `Idempotency-Key` 请求头（按 owner + key + route + 请求体哈希缓存 2xx 响应 30 天；同 key 不同请求体返回 `409 idempotency_conflict`；重放响应带 `X-Idempotency-Replayed: true`）。

所有需要 JSON 请求体的端点要求 `Content-Type: application/json`（允许带 `charset` 参数或 `+json` 后缀），否则返回 `415 unsupported_media_type`。

更新接口（PUT）**必须**带 `If-Match: <rev>`（也接受带引号 `"<rev>"`）；rev 不匹配返回 `409 version_conflict` 且 `details.current` 为当前实体。删除接口 `If-Match` 可选；不带时使用当前 rev，重复删除幂等返回墓碑。

常用响应包装：列表返回 `{"<plural>":[...],"total":N,"limit":..,"offset":..}`，单个实体直接返回实体 JSON。

### 4.1 待办 `/api/v1/todos`

- `GET /todos?status=&list_id=&limit=&offset=`
- `POST /todos`：`title, body_md, tag_ids[], list_id?, status("open"|"done"|"canceled", 默认 open), due_date? 或 due_at?（互斥）, due_tz, priority(0–3), recurrence?`
- `GET /todos/{id}` / `PUT /todos/{id}`（If-Match）/ `DELETE /todos/{id}`
- `POST /todos/{id}/complete`：body 可空或 `{"occurrence_key":"..."}`；非重复待办直接置 done，重复待办按次写入 `yice_todo_completions`（重复待办必须提供 occurrence_key）
- `DELETE /todos/{id}/complete?occurrence_key=...`：撤销按次完成
- `POST /todos/{id}/restore`

`recurrence` 对象：

```json
{"freq":"WEEKLY","interval":1,"byday":["MO","WE"],"count":3,"until":null,"tz":"Asia/Shanghai","invalid_date_policy":"skip"}
```

- `freq`: `DAILY|WEEKLY|MONTHLY|YEARLY`；`COUNT` 与 `UNTIL` 互斥；`BYDAY` 仅 `WEEKLY` 支持且不支持“第 N 个星期几”；超出返回 `unsupported_recurrence`
- 重复待办必须提供 `due_date` 或 `due_at`；按计划日期推进，不支持“完成后 N 天”

### 4.2 备忘 `/api/v1/memos`

- `GET/POST /memos`、`GET/PUT/DELETE /memos/{id}`、`POST /memos/{id}/restore`
- 字段仅主表 `title/body_md/tag_ids`（不建侧表）

### 4.3 日记 `/api/v1/diaries`

- `GET /diaries?from=&to=&limit=&offset=`、`POST /diaries`、`GET /diaries/{id}`、`GET /diaries/by-date/{YYYY-MM-DD}`、`PUT /diaries/{id}`、`DELETE /diaries/{id}`、`POST /diaries/{id}/restore`
- 字段：`title, body_md, tag_ids, diary_date`
- 同日已有未删除日记 → `409 diary_date_taken`；删除后同日新建复活原 item（id 不变）

### 4.4 日程 `/api/v1/events`

- `GET/POST /events`、`GET/PUT/DELETE /events/{id}`、`POST /events/{id}/restore`
- 字段：`title, body_md, tag_ids, all_day, tz, location, recurrence?`
  - 定时：必须 `starts_at` + `ends_at`（ends_at > starts_at）
  - 全天：必须 `start_date`，`end_date` 为半开区间 `[start, end)`，缺省为次日
- 单次例外：
  - `PUT /events/{id}/occurrences/{occurrence_key}`：覆盖本次起止（定时事件传 `starts_at/ends_at`，全天传 `start_date/end_date`）
  - `POST /events/{id}/occurrences/{occurrence_key}/skip`
  - `DELETE /events/{id}/occurrences/{occurrence_key}/skip`（也支持 `DELETE /events/{id}/exceptions/{occurrence_key}`）

### 4.5 账目 `/api/v1/ledger/entries`

- `GET /ledger/entries?from=&to=&direction=&account_id=&category_id=&include_void=1&limit=&offset=`
- `POST /ledger/entries`、`GET /ledger/entries/{id}`、`PUT /ledger/entries/{id}`（If-Match）
- `DELETE /ledger/entries/{id}`（或 `POST .../void`）：写 `voided_at`；重复作废幂等返回当前记录
- `POST /ledger/entries/{id}/restore`：清除 `voided_at`
- 字段：`title, body_md, tag_ids, occurred_date, direction(expense|income), amount_minor, currency, account_id, to_account_id, category_id, subscription_id, period_key, voided_at`
- 已作废条目不可编辑（`409 conflict`）

### 4.6 订阅 `/api/v1/subscriptions`

- `GET /subscriptions?status=&limit=&offset=`、`POST /subscriptions`、`GET/PUT/DELETE /subscriptions/{id}`、`POST /subscriptions/{id}/restore`
- 字段：`title, body_md, tag_ids, status(active|paused|ended), start_date, end_date?, tz, account_id?, category_id?, terms[]`
  - 创建必须提供至少一个 `terms`；`PUT` 只改基础字段，提供 `terms` 返回 `400`（条款只能版本化新增）
  - `terms[]`：`{effective_from, amount_minor, currency, freq(DAILY|WEEKLY|MONTHLY|YEARLY), interval, billing_day?, month_end_policy(clamp|skip), tz}`；`effective_from` 唯一
  - 响应包含 `terms` 与 `current_term`（当前生效版本）
- `GET /subscriptions/{id}/terms`、`POST /subscriptions/{id}/terms`（新增生效版本，不改历史）
- `POST /subscriptions/{id}/settle`：`{"period_key":"YYYY-MM-DD","occurred_date?","note?","account_id?","category_id?"}`
  - 按该期生效条款生成/关联 `ledger_entry`（`subscription_id`+`period_key`），返回 ledger entry
  - 同一期已有未作废结算 → `409 occurrence_already_settled`；作废该账目后恢复未结算
- 单次跳过：`POST /subscriptions/{id}/occurrences/{occurrence_key}/skip` / `DELETE .../skip`
- `GET /subscriptions/summary?date&tz`：按币种汇总月/年等值支出与未来 30 天到期额（只统计 active 订阅；当前条款按请求 `date` 选取，缺省为请求 `tz` 的今天；单次最多统计前 500 条 active 订阅）

### 4.7 字典 `/api/v1/lists` `/accounts` `/categories` `/tags`

- 各自 `GET`（`?include_archived=1`）、`POST`、`GET/{id}`、`PUT/{id}`（If-Match）、`DELETE/{id}`
- `DELETE` 采用归档（写 `archived_at`，递增 rev，写同步变更），不做物理删除/硬删（对应 v0.4 “有引用时只能归档”；本实现统一归档）
- 字段：lists `{name,position}`；accounts `{name,kind,currency,opening_balance_minor}`；categories `{name,direction(expense|income),parent_id?}`；tags `{name}`

### 4.8 附件（v1 Top5 M7）

- `GET /attachments?item_id=`、`GET /attachments/{id}`、`GET /attachments/{id}/file`（原图流）
- `POST /attachments`：`multipart/form-data`，字段 `item_id`、`file`（≤10 MiB）；服务端按真实文件内容完整解码校验，仅接受 PNG/JPEG/WebP，拒绝 SVG 与无法确定类型的文件；`mime` 与 `width`/`height` 存服务端检测值，不信任客户端声明；文件按 sha256 去重存入 `<data-dir>/attachments/`，元数据写 `yice_attachments` 并进 change_log
- `GET /attachments/{id}/file` 响应头固定带 `Content-Disposition: attachment`、`Content-Security-Policy: default-src 'none'; sandbox`、`X-Content-Type-Options: nosniff`，`Content-Type` 为服务端检测出的真实类型
- `DELETE /attachments/{id}`（软删元数据，文件按 sha256 保留）

## 5. 日历投影 `yice_occurrences`

`GET /api/v1/calendar/occurrences?from=<RFC3339>&to=<RFC3339>&tz=<IANA>&layers=event,todo,subscription,occurred`

- `from`、`to` 必填；单次范围 ≤ 1 年（否则 `400`）
- `layers` 默认 `event,todo,subscription`；`occurred`（账目/备忘/日记）默认关闭，可显式请求
- 响应：`{"from":"...","to":"...","tz":"...","projection_epoch":N,"occurrences":[...]}`

`yice_occurrences` 字段：`occurrence_key(PK) · owner_id · item_id · type · anchor_kind · time_shape('date'|'instant') · start_date · end_date · starts_at · ends_at · tz · state · source_rev`（**不存 title/body，不存提醒状态或 `fired_at`**）。查询时关联 `yice_items` 返回只读 `title`。

投影语义：

- `anchor_kind`：待办 `due`，日程 `plan`，订阅 `derived`，账目/日记/备忘 `occurred`
- `time_shape`：全天日程、待办 `due_date`、日记、账目、订阅扣费为 `date`（`end_date` 为半开区间：单日点 = 次日）；定时日程与备忘为 `instant`（UTC 毫秒存储，JSON 为 RFC3339）
- `state`：待办 `open|done|canceled`（重复待办按 `yice_todo_completions` 按次判定），订阅 `unsettled|settled|skipped`，日程 `normal`（覆盖后仍为该次正常实例；跳过的不生成），其余 `normal`
- 重复仅在服务端展开；无效日期策略：日程/待办 `skip`，订阅 `clamp`（按条款 `month_end_policy`）；`occurrence_key` 由源时区本地日期/日期时间生成（实现为 `{localKey}:{item_id}`，客户端视为不透明字符串）
- 写操作在同一事务内只重算该 item 在滚动窗口（过去 1 年、未来 2 年）内的实例，并递增 `projection_epoch`；查询窗口超出滚动窗口时按需展开、不落库
- 排序由 Go 层按查看者时区合并：先按本地日期；同日先日期型带，再定时项按时间；同刻按 `plan > due > derived > occurred`，再按 item id / occurrence_key
- 账目作废、待办完成、订阅结算/跳过、日程例外变化都会刷新投影并递增 epoch
- 整表可重建：`store.RebuildAllOccurrences(ownerID)`（删除全部该 owner 投影后重算，结果一致）

## 6. 同步（墓碑 + 增量 + 批量）

游标使用 `yice_change_log.seq`（不用 `updated_at`）。所有可同步实体进入同一日志：`item`（含类型侧表/标签/订阅条款/重复规则）、`list/account/category/tag`、`reminder`、`recurrence_exception`、`todo_completion`、`attachment`（元数据）；`jobs/deliveries/occurrences` 不参与同步。

### 6.1 增量拉取 `GET /api/v1/sync/pull?cursor=<seq>&limit=`

```json
{
  "cursor": 12,
  "next_cursor": 12,
  "has_more": false,
  "projection_epoch": 7,
  "changes": [
    {"seq":11,"kind":"item","id":"...","rev":2,"op":"upsert","changed_at":"...","data":{...}},
    {"seq":12,"kind":"item","id":"...","rev":3,"op":"delete","changed_at":"...","data":{...完整墓碑...}}
  ]
}
```

- 返回 `seq > cursor` 的变更，按 `seq ASC`；`limit` 默认 200（`<=0` 按默认值），最大 500；`limit > 500` 返回 `400 invalid_request`
- **游标推进规则**：客户端按序应用变更并提交本地事务后才把本地游标更新为 `next_cursor`；服务端不维护客户端游标
- 墓碑至少保留 180 天；默认在 180 天后由后台清理（运行时设置 `tombstone_retention_days` 或环境变量 `YICE_TOMBSTONE_RETENTION_DAYS` 可调，最小 180，0 表示不清理），清理会同步删除对应变更日志并记录水位；游标早于清理水位或大于最大 seq（如恢复备份/重置后）返回 `409 cursor_expired`，`details.resync_required=true` 并引导 `/sync/bootstrap`

### 6.2 快照 `GET /api/v1/sync/bootstrap`

单事务一致性快照：`{"cursor":N,"projection_epoch":E,"entities":[{"kind","id","rev","data"}, ...]}`，包含全部未删除实体（items、字典、reminders、exceptions、completions、attachments），用于新设备或游标过期重建。

### 6.3 批量推送 `POST /api/v1/sync/push` 与 `POST /api/v1/batch`

必须带 `Idempotency-Key`（整批请求幂等）；单批 ≤500 mutations：

```json
{
  "mutations": [
    {"op_id":"uuid","kind":"item","id":"UUIDv7","op":"upsert","base_rev":2,"data":{...}},
    {"op_id":"uuid2","kind":"item","id":"UUIDv7","op":"delete","base_rev":3}
  ]
}
```

响应 `200`：

```json
{
  "projection_epoch": 9,
  "results": [
    {"op_id":"uuid","status":"applied","rev":3},
    {"op_id":"uuid2","status":"conflict","error":"version_conflict","current":{...}},
    {"op_id":"uuid3","status":"rejected","error":"unsupported_recurrence"}
  ]
}
```

- `status`：`applied | conflict | rejected`；逐条独立执行，一条失败不阻塞其余记录
- `base_rev` 必须等于当前 `rev`（新建为 0）；过期返回 `conflict` 与 `current`（**不做静默覆盖**）
- `op_id` 持久化在 `yice_idempotency`：同 `op_id` 同请求体重试返回原结果；同 `op_id` 不同请求体返回 `rejected: op_id_reused`
- 删除写墓碑并递增 rev；重复删除幂等返回当前墓碑
- `/batch` 与 `/sync/push` 共用 mutation 形状与逐条结果

### 6.4 幂等与 If-Match 总结

- 创建实体（六类型、字典、提醒）与 `/sync/push`、`/batch` 必须 `Idempotency-Key`；按「owner + key + route + 请求哈希」保存 30 天，同 key 不同请求体 `409 idempotency_conflict`
- 更新用 `If-Match: rev`；删除写墓碑递增 rev（重复删除幂等）；资源更新冲突返回 `409 version_conflict`，批量推送以结果 `status:"conflict"` 表达

## 7. 搜索与快速输入

### 7.1 搜索 `GET /api/v1/search`

参数：`q`、`types`（逗号分隔）、`from`/`to`（日期）、`tag`、`status`、`direction`、`amount_min`、`amount_max`、`limit`（默认 20，最大 100）、`offset`

- 已实测 modernc.org/sqlite v1.54.0 支持 FTS5 trigram：查询 ≥3 个字符（rune）走 FTS5 trigram（`backend:"fts5_trigram"`）；1–2 个汉字等短查询自动降级为受限 `LIKE`（`backend:"like"`）
- 响应：`{"query","total","backend","results":[{"id","type","title","body_md","snippet","highlights":[{"field":"title|body_md","start":runeStart,"end":runeEnd}],"rev","updated_at","data"}],"limit","offset"}`；`start/end` 为 rune 下标

### 7.2 快速输入解析 `POST /api/v1/quick-input/parse`

纯函数、不写库；入参 `{"text","now":"RFC3339(客户端时间)","tz":"IANA"}`；响应：

```json
{
  "parser_version": "1",
  "candidates": [{
    "type": "todo",
    "confidence": 0.95,
    "fields": {"type":"todo","title":"交报告","due_at":"2026-12-18T02:00:00Z","due_tz":"Asia/Shanghai","status":"open"},
    "missing": [],
    "remaining_text": "交报告"
  }]
}
```

v1 解析子集：显式类型前缀 `/t /m /d /e /l`（及 `/todo` 等）、货币符号 `¥/￥/$`、中文相对日期（今天/明天/后天/大后天/昨天、下周X/周X/星期X）、`YYYY-MM-DD`、`M月D日`、`HH:MM`（上午/下午/晚上）、重复关键词（每天/每周/每月/每年/工作日）、金额；显式前缀优先于文本推断；`fields` 覆盖日期/时刻/时区/全天/RRULE 子集/缺失项/置信度；确认后仍应调用对应类型创建接口

## 8. 提醒与通知通道

### 8.1 提醒配置（同步实体）

端点：`GET/POST /api/v1/me/reminders`、`GET/PUT/DELETE /api/v1/me/reminders/{id}`（PUT 需 `If-Match`；创建需 `Idempotency-Key`；列表支持 `?item_id=&include_deleted=1`）。仅支持挂在 `todo` / `event` / `subscription` 上（v0.4 §13.4 假设）。

字段：

```json
{
  "id":"UUIDv7","item_id":"UUIDv7","trigger_type":"relative|clock",
  "anchor":"start|end|due","offset_sec":600,"time_of_day":null,
  "channels_mask":2,"enabled":true,"created_at":"...","updated_at":"...","deleted_at":null,"rev":1
}
```

- `channels_mask` 位掩码：bit0=SMTP(1)，bit1=Bark(2)；`0` 时使用 `yice_user_settings.default_channels_mask`
- `trigger_type=relative`：`scheduled_at = anchor 时刻 - offset_sec*1000`；`anchor` 对 event 取起/止，对 todo/subscription 的 `due/start` 取 due/扣费日；日期型锚点使用源时区当日零点
- `trigger_type=clock`：必须 `time_of_day:"HH:MM"`，在 occurrence 的本地日期上按该时区的该时刻排程
- 删除为软删除墓碑；更新/禁用/时间变化会取消该提醒未发送的 pending 任务

### 8.2 三张表的职责

- `yice_reminders`：提醒定义（同步实体，含 `deleted_at`/`rev`）
- `yice_reminder_jobs`：`{id,owner_id,reminder_id,item_id,occurrence_key,scheduled_at,timezone,status,attempts,next_attempt_at,fired_at,last_error_code}`，`UNIQUE(reminder_id, occurrence_key)`；`status` 为 `pending|sending|done|partial|failed|missed|canceled`
- `yice_reminder_deliveries`：`{id,job_id,channel,target_id,attempt_no,attempted_at,status,provider_message_id,error_code}`，`UNIQUE(job_id,channel,target_id,attempt_no)`，`status` 仅 `sent|failed`
- **`yice_occurrences` 不存任何提醒字段**；重建投影不会抹掉已发送历史

调度语义（实现对齐 v0.4 §7.4）：

- 进程内调度器每 15 秒轮询（`--tick` 可调）；为待办/日程/订阅在滚动 30 天窗口生成任务；已完成待办、已结算/跳过订阅、被跳过日程不生成或取消未发送任务
- 认领：事务内把 pending 置为 `sending`、`attempts+1`、用 `next_attempt_at` 存 5 分钟租约；过期租约恢复；崩溃窗口可能重复投递 → **至少一次**（SMTP 使用确定性 `Message-ID: <yice-{job_id}-{attempt}@yice.local>` 帮助去重；Bark 无恰好一次保证）
- 失败重试 3 次（总尝试 4 次），退避 1m / 5m / 15m；全部成功 `done`；部分成功且耗尽为 `partial`；均失败为 `failed`；`fired_at` 记首次成功投递时间
- 错过补发：定时刻提醒超过计划时间 2 小时、日期型提醒超过该日当地 24:00 仍未投递 → `missed`（`last_error_code:"missed"`），不再补发；启动与每轮都会检查
- 静默时段：按 `yice_user_settings.timezone` 计算；落入静默区间的提醒延后到静默结束；若日程在静默结束前已结束则直接标记 `missed`（`quiet_hours`）；待办/订阅日期提醒延后到静默结束
- 通道未配置：任务到点记失败码 `no_channel` / `smtp_not_configured` / `bark_not_configured` / `no_notify_email`
- 内容隐私：`yice_user_settings.include_content` 默认 `false`，通知只含类型 + 时间；开启后才带标题/正文摘要（200 rune 截断）
- 密钥：SMTP 密码与 Bark device key 使用服务端主密钥 AES-256-GCM 加密存 `password_enc`/`device_key_enc`（前缀 `enc:v1:`）；主密钥来自 `YICE_SECRET_KEY` 或 `<data-dir>/secret.key`（0600），**不进数据库、不进备份、不回显接口或日志**

### 8.3 通知通道配置

- `GET /api/v1/me/notification-channels` → `{"smtp":{"configured","enabled","from_address","password_set"},"bark_devices":[...],"user_settings":{...}}`（密钥不回显）
- `PUT /api/v1/me/notification-channels/settings`：`timezone, locale, notify_email, quiet_hours_enabled, quiet_start_min, quiet_end_min, default_channels_mask, include_content`
- `POST /api/v1/me/notification-channels/bark`：`{label, server_url?, device_key, enabled?}`（server_url 缺省用管理员设置的 Bark 默认地址）
- `PUT /api/v1/me/notification-channels/bark/{id}`、`DELETE .../bark/{id}`、`POST .../bark/{id}/test`
- 管理员可配置 SMTP 与 Bark 默认服务地址（第 10 节）；Bark 多设备按设备逐条投递并记录 `last_ok_at/last_error_code`

## 9. 导出与备份

### 9.1 用户导出（owner 会话或 `read` scope token；写审计；`Cache-Control: no-store`）

- `GET /api/v1/export/json?include_deleted=1`
  - `{"manifest":{"format":"yice.export.v1","version":"0.4.0","exported_at","include_deleted","counts":{...},"checksums":{"data_sha256":"..."}},"data":{...}}`
  - `data`：六类记录（含类型字段、标签、订阅条款、重复规则）、`lists/accounts/categories/tags/item_tags`、`reminders`、`recurrence_exceptions`、`todo_completions`、`attachments`（元数据）；**不含密码、会话、token、SMTP/Bark 密钥、主密钥与审计**
- `GET /api/v1/export/ledger.csv`：`occurred_date,direction,amount,currency,account,category,note,subscription,period_key,voided_at`；金额精确十进制字符串（`3500` → `35.00`）；RFC 4180 转义；以 `= + - @` 开头的文本前置 `'` 防公式注入；含已作废记录及 `voided_at`
- `GET /api/v1/export/subscriptions.csv`：`title,amount,currency,cycle,next_due,status`
- `GET /api/v1/export/todos.csv`：`title,list,status,due,priority,tags,completed_at`
- `GET /api/v1/export/ical?from=YYYY-MM-DD&to=YYYY-MM-DD`
  - 必选范围默认当年；最大 2 年（超出 `400`）；`to` 为含尾日期
  - 日程：`VEVENT`，系列 UID `{item_id}@yice`，带 `RRULE`、`EXDATE`（跳过）、`RECURRENCE-ID`（单次覆盖）、`SEQUENCE=rev`、`TZID`+`VTIMEZONE`、全天 `VALUE=DATE`
  - 待办：`VTODO`（带 `DUE`、`STATUS`、`PRIORITY`）
  - 订阅：在范围内逐个展开为独立全天 `VEVENT`，UID `{item_id}-{date}@yice`（对应文档 `{item_id}-{occurrence_key}`，此处 occurrence_key 的本地日期为 `YYYY-MM-DD`）
  - 不含账目/日记/备忘正文

### 9.2 整实例备份

- CLI：`yice backup create --to <dir>`；`yice backup restore <file>`（先停服务）
- 后台：`POST /api/v1/admin/backups` 创建；`GET /api/v1/admin/backups` 列出（显示目录、保留数、大小、时间）；服务进程内每日自动备份一次（启动时检测补跑，之后每小时检查，避免进程频繁重启错过备份），默认保留 7 份
- 容器格式（文档未规定）：`.yicebak` zip，包含 `yice.db`（`VACUUM INTO` 一致性快照）、`manifest.json`（`schema_version` 当前为 `3`、`program_version` 为 `0.4.0`、`created_at, checksum(sha256 of yice.db), contains_credentials, has_attachments`）与 `attachments/`
- 备份包含用户密码哈希、会话、API token 哈希、加密后的 SMTP/Bark 密钥、审计；**不包含主密钥、环境变量与启动配置**
- 恢复：校验 manifest 与 sha256 → 替换 DB（清理 WAL/SHM）→ 恢复附件 → 打开数据库时按 `yice_schema_migrations` 顺序执行未应用迁移（当前版本 3）→ 吊销全部会话与 API token → 写 `backup.restored` 审计；若缺少原主密钥，SMTP/Bark 密钥无法解密，需要重配
- 删除账号不会清理历史备份；数据库文件页需 `VACUUM` 回收

## 10. 管理后台（`/admin/*`）

### 10.1 页面（内嵌 SPA + `--ds-*` 变量，禁止渐变/玻璃拟态/3D，命中区 ≥44px，`tabular-nums`）

- `/admin/setup`（仅未初始化）、`/admin/login`（含 `?token=` 重置页/忘记密码入口）
- `/admin` 概览：版本、DB 大小、projection_epoch、调度器最近心跳与错误、通知失败/错过/待处理计数、最近备份、最近审计；只读概览 + 立即备份
- `/admin/users` 用户：单 owner 卡片（用户名/邮箱/状态/创建/改密/停用时间），修改邮箱、发送重置邮件、停用（重输密码）、删除（重输密码 + 用户名）；不显示添加用户
- `/admin/sessions` 会话与令牌：会话表（状态/客户端筛选、当前会话可吊销并立即登出、退出其他设备）；API token 表与吊销
- `/admin/settings` 设置：SMTP、Bark 默认地址、重置基础 URL、备份目录/保留数、测试 SMTP/Bark、只读启动配置；密钥只写不回显
- `/admin/audit` 审计：筛选动作/结果/操作者、分页加载更早、导出 CSV/JSON
- 静态资源 `/admin/assets/app.js`、`/admin/assets/app.css`；所有页面路径均返回 SPA 入口

### 10.2 管理 API（仅 owner 会话；API token 全部 `403`；Cookie 写操作需 CSRF token）

- `GET /api/v1/admin/overview`
- `GET /api/v1/admin/users` → 单 owner 数组；`PATCH /api/v1/admin/users/{id}` `{"email":"..."}`；`POST /api/v1/admin/users/{id}/send-reset`（未配 SMTP 返回 `accepted:true, smtp_configured:false, cli_hint`）；`POST .../disable` `{"password"}`；`DELETE .../{id}` `{"password","username"}`（成功后清数据、返回 `setup_required:true` 与 `setup_token_file`，不向浏览器返回明文 token）
- `GET /api/v1/admin/sessions?status=&client_kind=&limit=`；`DELETE /api/v1/admin/sessions/{id}`（可吊销当前会话并清 Cookie）；`POST /api/v1/admin/sessions/revoke-others`
- `GET /api/v1/admin/tokens`；`DELETE /api/v1/admin/tokens/{id}`
- `GET/PUT /api/v1/admin/settings`：运行时设置 `instance.base_url`、`smtp`、`bark.default_server_url`、`backup.{dir,retention}`、只读 `startup`；SMTP 密码只写不读（`clear_password` 清除）；校验 URL/端口/保留数
- `POST /api/v1/admin/settings/test-smtp` `{to?}`；`POST /api/v1/admin/settings/test-bark` `{device_id?}`
- `GET /api/v1/admin/audit?action=&actor_id=&target_type=&result=&from=&to=&before_id=&limit=`；`GET /api/v1/admin/audit/export?format=csv|json`（同筛选，`Cache-Control: no-store`）
- `GET /api/v1/admin/backups`；`POST /api/v1/admin/backups`
- 审计表 `yice_audit_log`：`actor_type('user'|'token'|'system'|'cli') · actor_id · action · target_type · target_id · result('success'|'failure'|'denied') · reason_code · ip · user_agent · detail(≤200 字，脱敏) · created_at`；默认保留 180 天，由后台任务清理（`PurgeAudit`）

## 11. CLI 与启动配置

```bash
cd /workspace/yice
CGO_ENABLED=0 go build -o yice ./cmd/yice

# 启动（默认数据目录 $XDG_DATA_HOME/yice 或 ~/.local/share/yice）
./yice serve --addr :8080 --data-dir /var/lib/yice [--db PATH] [--tick 15s] [--cookie-secure]
```

- 环境变量：`YICE_ADDR`、`YICE_DATA_DIR`、`YICE_DB`、`YICE_COOKIE_SECURE=1`、`YICE_SECRET_KEY`（32 字节 base64/hex 或口令派生；未设置则生成 `<data-dir>/secret.key` 0600）
- `yice admin setup-token [--data-dir DIR]`：仅未初始化时生成新 setup token，写入 0600 `setup-token` 文件并打印
- `yice admin reset-password --username NAME [--password NEW]`（或 `--email`）：宿主机兜底；未给密码则生成随机密码并打印；吊销全部会话与 API token；写 CLI 审计
- `yice admin enable --username NAME`：恢复已停用 owner
- `yice backup create --to DIR` / `yice backup restore FILE`
- `yice version` / `yice help`
- 兼容别名：`yice setup-token` → `admin setup-token`；`yice reset-token` → `admin reset-password`

启动配置（监听地址、数据目录、DB 路径、管理路径）只读展示在后台，不热改；运行时设置存 DB（`yice_runtime_settings` 与各配置表）。

## 12. 表一览（按 v0.4 对齐）

| 表 | 说明 |
| --- | --- |
| `yice_instance` | 单行；`owner_id` 约束单 owner；`projection_epoch` |
| `yice_setup_tokens` / `yice_recovery_tokens` | 一次性初始化/找回令牌（仅存 hash） |
| `yice_users` | 单 owner；argon2id；失败计数/锁定；改密时间 |
| `yice_sessions` | 会话（仅存 token hash；`client_kind`；`csrf_token`） |
| `yice_api_tokens` | 个人 token（`scopes read|write`、前缀、哈希、过期/吊销） |
| `yice_runtime_settings` | 运行时设置（实现补充表） |
| `yice_smtp_settings` / `yice_bark_devices` / `yice_user_settings` | 加密密钥与通知/静默/隐私设置 |
| `yice_lists/accounts/categories/tags/item_tags` | 字典与标签关系 |
| `yice_items` + `yice_todos/diaries/events/ledger_entries/subscriptions` | 共享主表 + 类型侧表（备忘无侧表） |
| `yice_subscription_terms` | 订阅条款版本（历史不可改写） |
| `yice_recurrence_rules/exceptions` / `yice_todo_completions` | 重复规则、单次例外、按次完成 |
| `yice_change_log` / `yice_idempotency` / `yice_schema_migrations` | 同步日志、幂等、顺序迁移版本表（v1 初始结构；v2 补 `yice_idempotency.status`；v3 补投影/列表/附件/提醒查询索引） |
| `yice_occurrences` | 可重建日历读模型（不存正文/提醒状态） |
| `yice_reminders` / `yice_reminder_jobs` / `yice_reminder_deliveries` | 提醒定义 / 任务 / 逐通道投递 |
| `yice_audit_log` | 审计（180 天保留清理） |
| `yice_attachments` | 图片附件元数据（文件在 `<data-dir>/attachments/sha256`） |

## 13. 文档未写清处与本实现的补全原则

1. **记录类型数量**：v0.4 明确「七种能力不是七种记录类型」，记录只有六种（todo/memo/diary/event/ledger_entry/subscription），日历为投影；因此实现移除独立 `article` 类型（长文/笔记归入 memo 的 `body_md` + 标签）。早期任务描述中的「七种类型」按 v0.4 更正为六种记录 + 日历投影。
2. **`occurrence_key` 单列主键与跨 item 冲突**：文档写 `occurrence_key(PK)`，但又说明其由源时区本地日期/时间生成；不同 item 同一时刻会碰撞。实现生成全局唯一的不透明键 `{localKey}:{item_id}`（`localKey` 为 `YYYY-MM-DD` 或本地 `YYYY-MM-DDTHH:MM:SS`），同时满足单列 PK 与客户端不透明约定。
3. **instant 的存储与传输**：数据库严格按文档使用 UTC 毫秒整数 + IANA 时区；HTTP JSON 使用 RFC 3339 UTC 字符串便于调试与前端消费，服务端在边界转换。
4. **批量推送冲突的 HTTP 状态**：文档同时要求「推送逐条返回结果」与「base_rev 过期返回 409 和当前版本」。批量请求无法同时返回多个 HTTP 状态，因此 `/sync/push`、`/batch` 返回 200 + 每条 `status:"conflict"`/`error:"version_conflict"`/`current`；单资源 `PUT/DELETE` 冲突返回 409 `version_conflict` + `details.current`。
5. **`cursor_expired` 与 `resync_required`**：统一返回 409，`code:"cursor_expired"`，`details:{"resync_required":true,"bootstrap":"/api/v1/sync/bootstrap"}`。墓碑默认保留至少 180 天后由后台清理；游标早于清理水位或大于当前最大 seq（如恢复备份/重置）时触发，`/sync/bootstrap` 返回的 cursor 已包含清理水位。
6. **`occurrence.state` 枚举**：文档只给出语义描述，未给字符串值；实现固定为待办 `open|done|canceled`、订阅 `unsettled|settled|skipped`、其余 `normal`。
7. **全天/日期与定时的字段形状**：全天日程使用 `start_date`/`end_date`（半开区间）且 `starts_at/ends_at` 为 null；定时使用 `starts_at/ends_at` 且日期字段为 null。待办 `due_date` 与 `due_at` 互斥。
8. **重复规则细节**：`until` 接受日期或 RFC3339 时间戳，统一存为日期或 UTC RFC3339 文本；`COUNT`/`UNTIL` 互斥；`BYDAY` 只允许 `WEEKLY` 且拒绝 `1MO`/`-1MO` 形式。`invalid_date_policy` 待办/日程默认 `skip`，订阅条款使用 `month_end_policy`（默认 `clamp`）。
9. **订阅条款排期**：`freq` 取值沿用同一规则语义 `DAILY|WEEKLY|MONTHLY|YEARLY` + `interval`（季度=`MONTHLY` interval=3）；`billing_day` 用于月/年周期；条款只在 `[effective_from, next effective_from)` 区间生效，新版本从生效日起重新排期，历史条款不改写；`paused` 停止生成今天之后的实例，`ended` 截断到 `end_date`（未设置则今天）。
10. **提醒范围**：按 v0.4 §13.4 假设仅支持 todo/event/subscription；`clock` 触发语义文档未定，实现为「occurrence 本地日期的 `time_of_day`」；日期型 `relative` 锚点使用源时区当天零点；定时刻 missed 宽限 2 小时、日期型到当地 24:00。
11. **提醒任务/投递细节**：`yice_reminder_jobs` 额外保留 `created_at/updated_at`（运行时审计需要，文档字段集为子集）；租约复用 `next_attempt_at`（5 分钟）以避免新增文档未列列；重试 3 次对应总尝试 4 次（`1m/5m/15m`）；未配置通道不硬失败，按重试节奏写失败码并最终 `failed/partial`。
12. **会话与 CSRF**：文档要求后台 Cookie 配 CSRF token 但表结构未列列；实现加 `yice_sessions.csrf_token`，通过登录/`me` 返回，写请求使用 `X-CSRF-Token`。web 会话 12h/24h、原生 30d/90d 按文档实现滑动/绝对上限。API token 默认范围 `write`、默认 90 天、最长 1 年。
13. **字典与 rev**：文档字典表只列 `archived_at`，但 §2.1 又说可同步记录都有版本；实现为字典/条款/例外/完成/规则增加 `rev`，删除字典统一走归档并记 upsert 变更（不做物理删除），文档 D7 的「有引用时只能归档」实现为全部归档。
14. **运行时设置与主密钥**：文档 §8.3 声明运行时设置存 DB 但未定义表；实现新增 `yice_runtime_settings`。主密钥按 §11.1 单独存 `YICE_SECRET_KEY` 或 `<data-dir>/secret.key`，备份不含。
15. **管理后台 API 路径**：文档只规定页面路径 `/admin/setup|login|users|sessions|settings|audit` 与管理能力，未定义管理 REST 路径；实现页面按这些路径提供 SPA，管理数据接口置于 `/api/v1/admin/*`，全部要求 owner 会话（API token 拒绝）。
16. **备份容器格式**：文档要求「SQLite 快照 + manifest.json」但未规定打包格式；实现为 `.yicebak` zip（含 `yice.db`、`manifest.json`、附件目录）；`restore` 要求先停服务，恢复后强制吊销全部会话与 API token 并写 CLI 审计。
17. **搜索与快速输入**：FTS5 trigram 已实测可用；1–2 字符降级 LIKE；高亮返回 rune 区间而非 HTML 标签，避免注入与展示耦合。快速输入 v1 实现中文相对日期/时间/货币/重复关键词与显式前缀的纯函数解析，返回单主候选，`parser_version:"1"`；更复杂的自然语言语法属于后续迭代。
18. **附件与同步**：按 v0.4 M7 实现图片附件上传/下载/软删与备份包含；元数据进入 `change_log` 并随 bootstrap/pull 下发，但附件实体本身不在 `/sync/push` 中上传（通过 HTTP 接口上传，批量推送返回 `attachment_upload_via_api`）。
19. **幂等范围**：`Idempotency-Key` 强制用于实体创建、字典/提醒创建、`/sync/push`、`/batch`；`settle`/`terms` 等动作依赖唯一约束或 `If-Match`（未强制 Idempotency-Key，文档未逐一列出）。
20. **未单独实现的文档周边项**：管理后台「公开访问限制」未做独立配置（由反代/监听配置承担）；审计清理周期固定 180 天未暴露可调配置；快速输入解析只覆盖上述 v1 子集。

## 14. 已知残余限制（截至 0.4.0）

以下条目经 `docs/optimization-audit.md` 实测确认，本批仅做文档对齐/打磨，尚未修复代码，客户端对接时需知悉：

- **搜索高亮与日期过滤**：`highlights` 的 `start/end` 为对原文的 rune 下标，但当前实现按大小写折叠后的字符串计算偏移；遇到折叠后长度变化的字符（如 `İ`）会偏移。搜索 `from/to` 对 `starts_at/due_at` 采用 UTC 日期。
- **快速输入解析 v1**：不校验日历存在性（如不存在的日期可被接受、2 月 31 日归一化），金额边界未完全收紧；仅覆盖第 7.2 节列出的词法子集。
- **提醒挂载**：允许在无日期待办上创建提醒，但不会触发（无 occurrence 可展开）。
- **导出边界**：CSV 公式注入防护仅检查字段首字符是否为 `= + - @`（前导空白/制表符未覆盖）；iCal 中无截止日期且无重复的待办不导出 `VTODO`，重复待办的例外（跳过/覆盖）目前只在日程上导出。
- **备份/密钥**：备份不含主密钥；缺少原 `secret.key`/`YICE_SECRET_KEY` 时，恢复后的 SMTP/Bark 密文无法解密，需要重配。
- **Apple 客户端**：需在 macOS/Xcode 真机上完成的编译、测试与 Keychain/FileProtection 验证清单见 [`clients/apple/README.md`](../clients/apple/README.md)。
