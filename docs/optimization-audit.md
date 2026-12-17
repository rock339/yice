# yice 优化前评估报告（只勘察、不改业务代码）

- 基线提交：`2a828a6`（`fix: harden attachments, sync conflicts, idempotency, restore safety and Apple secrets`）
- 评估分支：`audit/optimization`（仅新增本文件）
- 评估日期：2026-12-17
- 环境：Linux x86_64（4 vCPU / 9.8 GiB）、Go 1.25.1、`modernc.org/sqlite v1.54.0`、`CGO_ENABLED=0`
- 工具：`go vet ./...`、`staticcheck 2026.2.2 (0.8.2)`；Swift 工具链缺失（`swift`/`swiftc` 不存在），Swift 部分为静态审查，未编译/未跑测试
- 所有基准、A/B 原型与 Bug 复现实验都在 `/tmp/yice-audit`、`/tmp/yice-base` 等副本中完成，未改动仓库代码；仓库内唯一新增文件是本报告

---

## 0. 结论先行（对应四个目标）

| 目标 | 实测结论 | 关键证据 |
| --- | --- | --- |
| 性能提升 100 倍 | **单请求路径基本不可能**。列表/搜索/同步拉取/启动快照的真实上限约 **2–5×**；日程投影与提醒的重算路径在修掉 `time.LoadLocation` 每次调用后可达 **5–7×**；日更重复待办的“无投影变化”更新可做到 **30×**（实测 51.3 ms → 1.7 ms）；只有附件解码（跳过完整解码，存在安全取舍）和“长事务期间读请求不被阻塞”（1.23 s → 1.93 ms，636×）能超过 100× | 第 2 节基准、A/B 表 |
| 代码量砍 90% 且功能不减 | **不成立**。生产代码 29,252 行（Go 15,477 + Swift 12,973 + 内嵌 Web 802），按工具和引用扫描可确定“删除后行为不变”的只有 **约 128 行（0.44%）**；即使再移走仅 Preview 使用的 254 行 `DemoSeed.swift` 也只有 1.3%，离 90%（仅留 2,925 行）差两个数量级。要达到 90% 只能砍功能（提醒/订阅/附件/导出备份/管理后台/Apple 端） | 第 1 节 |
| 找出所有潜在 Bug | 已定位并写出可复现测试的 Bug 见第 3 节；**Apple 客户端存在两处会让服务端拒绝几乎全部写入的致命不一致**：本地 ID 用 UUIDv4（服务端只收 UUIDv7）、订阅更新总是携带 `terms`（服务端拒绝） | 3.2 `TestBugClientUUIDv4Rejected`、`TestBugClientSubscriptionUpdateRejected` |
| 顶级工程师标准打磨 | 服务端：500 错误全部无日志、错误信息不可操作、文档版本/契约多处漂移、无版本化迁移、无 CI/打包；客户端：无加载态、无深色模式令牌、Web/Swift 设计令牌不一致、Keychain 写失败静默丢令牌、多个 API 只在客户端存在但无 UI 入口 | 第 4 节 |

---

## 1. 代码构成

### 1.1 生产 / 测试行数

| 层 / 模块 | 生产行数 | 测试行数 |
| --- | ---: | ---: |
| Go `internal/store` | 9,374 | 627 |
| Go `internal/api` | 3,890 | 1,186 |
| Go `internal/export` | 710 | 276 |
| Go `internal/reminder` | 507 | 234 |
| Go `cmd/yice` | 454 | 0 |
| Go `internal/backup` | 367 | 38 |
| Go `internal/auth` | 139 | 0 |
| Go `internal/web` | 36 | 0 |
| **Go 合计** | **15,477**（34 文件） | **2,361**（5 文件） |
| Swift `Sources/YiceUI` | 5,762 | — |
| Swift `Sources/YiceSync` | 3,022 | — |
| Swift `Sources/YiceDomain` | 1,813 | — |
| Swift `Sources/YiceStore` | 1,371 | — |
| Swift `Sources/YiceProjection` | 917 | — |
| Swift `Apps/*` + `Package.swift` | 88 + 72 | — |
| **Swift 生产合计** | **13,045**（46 文件） | **1,635**（4 文件，`Tests/YiceKitTests`） |
| 内嵌管理后台 `internal/web/static`（js/css/html） | 802 | 0 |
| 文档 `docs/api.md` | 500 | — |
| **全部生产代码** | **29,324**（含 72 行 Package.swift 为 29,324；不含为 29,252） | **3,996** |

测试密度：Go 13.2%，Swift 12.5%；`internal/auth`、`internal/web`、`cmd/yice`、`apps/*` 零测试。

### 1.2 重复实现与跨端漂移（可合并/收敛，但不是死代码）

| 类别 | 位置 | 问题与代价 |
| --- | --- | --- |
| 列表 N+1 模板 ×6 | `internal/store/items.go:424-463,585-613,791-830,1060-1088,1317-1371,1725-1760` | 每类都是“COUNT + LIMIT 查询 + 逐条 `loadXxx`（标签/侧表/规则/条款）”，结构约 230 行重复，且产生 152–602 条 SQL；批量方式见 2.4，可收敛为一个通用 hydration 帮助函数 |
| 单条实体装配 ×4 | `internal/store/sync.go:47-190`、`db.go:376-399`、`sync.go:206-428`、`internal/export/export.go:41-101` | `loadEntityForSync` 被 bootstrap / pull / export 各自逐条调用；同一实体在 Bootstrap 中平均被查 3.2 次 |
| 验证/校验错误模板 | `validateTodo/validateEvent/validateLedger/validateSubscription/validateTerm/validateReminder`（`items.go:185-255,836-893,1094-1115,1377-1474`、`reminders.go:21-63`） | 多处重复的默认时区 `"Asia/Shanghai"`、币种长度、日期/时区校验；`validateSubscription` 还用 `in.Terms[i].TZ == "Asia/Shanghai" && in.TZ != "Asia/Shanghai"` 的启发式覆盖（`items.go:1457-1459`），无法区分显式指定与缺省值 |
| 快速输入解析两份实现 | Go：`internal/api/quickinput.go`（295 行）；Swift：`clients/apple/Sources/YiceDomain/QuickInputParser.swift`（719 行） | 语义已漂移：Swift 支持 `#标签`、订阅/周期推断、“下下”、`周期`词；Go v1 不支持标签且时间只认 `HH:MM`（`quickinput.go:15`），而 Swift 占位文案是“明天下午3点 开会”（`QuickInputBar.swift:11`），服务端解析器无法解析。客户端 UI 只用本地解析，`AppModel.parseQuickInputWithServer`（`AppModel.swift:474-483`）无调用点 |
| 设计令牌双份且值不同 | Web：`internal/web/static/assets/app.css:1-37`；Swift：`clients/apple/Sources/YiceUI/DesignTokens.swift:5-38` | 同名语义值不一致：Web `--ds-accent #236154` / `--ds-bg #f6f6f2`，Swift `accent #1688F8` / `bgBase #F6F7F9`；Web 有 `prefers-color-scheme: dark`（app.css:20-37），Swift 全是固定 hex、无深色适配；命名也不对应（`surface-2` vs `surfaceSubtle`、`ok/danger` vs `success/danger`） |
| 版本号分散 4 处 | `internal/api/server.go:22`、`internal/backup/backup.go:27`、`internal/export/export.go:21`、`cmd/yice/main.go:121`（用法写 v0.4）、`SettingsView.swift:145` / `IOSRootView.swift:266`（写 v0.4 骨架） | 实际 `/healthz`、`/setup/status`、备份/导出 manifest 都是 `0.1.0`，UI/CLI/注释/文档却写 v0.4；无单一版本源 |
| 契约/枚举跨端手写两份 | Go `internal/store/models.go:9-59`、`schema.go:162-260`；Swift `YiceDTO.swift:116-145,310-320,522-529`、`EntryKind.swift` | 记录类型（Go 6 种，Swift `EntryKind` 5 种且 diary 合入 memo）、订阅状态（Go `active|paused|ended`，Swift `active|paused|cancelled|archived`，见 3.2）、渠道掩码、错误码表、导出路径均为手写镜像，已出现不一致 |
| Swift 详情/编辑器脚手架 | `DetailSectionRegistry.swift`、`DetailSections.swift`、`TypeEditorRegistry.swift`、`TypeEditors.swift`（合计约 1,300 行） | 设计是“统一外壳 + 类型专属 section/editor”，方向合理；但 5 个编辑器的加载/校验/保存/错误展示代码高度重复，且字段只做了本地模型的一部分（见 3.2） |
| 死字段/死参数 | `sync.go:745` `_ = rev`、`items.go:1471-1472` `_ = ctx/_ = ownerID`、`occurrences.go:109-121` 未使用的 `intersect` 闭包 | 可删，见 1.3 |

### 1.3 死代码（staticcheck + 引用扫描）

**工具限制说明**：按任务要求尝试安装/运行 `deadcode`（`golang.org/x/tools/cmd/deadcode`），但本环境的 Go 模块缓存目录遍历/拷贝出现挂起（`tar`、`python os.walk`、`go install` 均卡在该目录），未能产出 `deadcode` 结果。改用同源能力的两条独立证据：

1. `staticcheck 2026.2.2 (0.8.2)`（含 `U1000` 未使用符号检查），命令：
   `XDG_CACHE_HOME=/tmp/sccache staticcheck ./...`（默认缓存目录存在锁导致首次挂起，换缓存目录后 60 秒内完成）
2. 自写 AST 引用扫描（`/tmp/deadscan.go`，遍历 39 个 Go 文件、581 个函数声明，统计函数体 identifier 引用；与 `U1000` 结果完全吻合，并补出导出但零引用的函数）

`staticcheck` 全部 11 条结果：

```text
internal/api/api_test.go:891:2: this value of status is never used (SA4006)
internal/api/item_handlers.go:12:6: func timeNowDate is unused (U1000)
internal/api/read_handlers.go:235:18: func (*Server).sendResetEmail is unused (U1000)
internal/store/audit.go:149:6: func trimTo is unused (U1000)
internal/store/db.go:249:6: func normalizeTimestamp is unused (U1000)
internal/store/db.go:257:6: func parseTimestamp is unused (U1000)
internal/store/db.go:288:6: func formatMillisPtr is unused (U1000)
internal/store/db.go:341:6: func addMonthsDate is unused (U1000)
internal/store/db.go:357:6: func addYearsDate is unused (U1000)
internal/store/settings.go:403:17: func (*Store).runtimeUpdatedAt is unused (U1000)
internal/store/store_test.go:114:57: should use time.Until instead of t.Sub(time.Now()) (S1024)
```

AST 引用扫描补充的“导出但仓库内零引用”生产函数：

| 位置 | 函数 | 行数 | 结论 |
| --- | --- | ---: | --- |
| `internal/auth/auth.go:73-80` | `RandomToken` | 8 | token 生成已统一走 `store.randomToken`，可删或用它替换后者 |
| `internal/auth/auth.go:82-89` | `NewID` | 8 | 零调用 |
| `internal/store/dicts.go:497-508` | `DeleteList/DeleteAccount/DeleteCategory/DeleteTag` | 12 | 四个仅转发 `ArchiveX` 的包装，零调用 |
| `internal/store/items.go:1853-1855` | `RefreshSubscriptionTimer` | 3 | 空实现 `return nil`，零调用 |
| `internal/store/occurrences.go:965-993` | `RebuildAllOccurrences` | 29 | 文档承诺的可重建入口，但生产代码/现有测试都未调用；应在管理命令或重构后保留，否则属于“契约只在纸面” |

**可确证“删除后功能不减”的行数（仅 Go 生产代码）**：

| 组成 | 行数 |
| --- | ---: |
| 9 个未使用内部函数（`timeNowDate` 1、`sendResetEmail` 13、`trimTo` 7、`normalizeTimestamp` 7、`parseTimestamp` 7、`formatMillisPtr` 7、`addMonthsDate` 15、`addYearsDate` 13、`runtimeUpdatedAt` 1） | 71 |
| 4 个未使用导出函数（`RandomToken` 8、`NewID` 8、4 个 `DeleteX` 包装 12） | 28 |
| 未使用空实现 `RefreshSubscriptionTimer` | 3 |
| 纯占位/可删行（`var _ = ...` 8 处，`_ = ctx/ownerID/existing/rev/nowStr/loc/row` 8 处，`_ = intersect` 1 处） | 16 |
| 未使用的 `intersect` 闭包（`occurrences.go:109-120`，不含上面已计的 `_ = intersect` 行） | 12 |
| **合计** | **130 行** |

若把仅用于 Preview/Demo 的 `clients/apple/Sources/YiceStore/DemoSeed.swift`（254 行）移出发布目标，可再加 254 行；全部合计 384 行，占 29,324 生产行的 **1.31%**。
**90% 目标距离**：需要删除 26,392 行且保留全部功能。当前代码里最大的单块是 `internal/store`（9,374 行）与 `Sources/YiceUI`（5,762 行），它们都是功能本体，不存在 90% 可压缩空间；即使把 Go 全部测试（2,361）、Swift 测试（1,635）、文档（500）、内嵌 Web 后台（802）都删掉也只有 5,298 行（18%）。结论：**“砍 90% 且功能不减”不可达成；能做到的是把 6 套列表/同步/校验模板收敛，预计压缩 1,500–2,500 行（5–9%），同时改善可维护性。**

### 1.4 过度抽象/结构性问题

- `internal/store` 以 `dbTX` 接口（`items.go:14-18`）承接 `*sql.DB` 与 `*sql.Tx`，但 `Store.Tx`（`db.go:231-247`）不可重入：单连接下，事务回调里若误调任何用 `s.DB` 的 Store 方法会永久等待直到请求取消（当前代码未发现此类调用，但这是结构性陷阱；`SyncPush` 不包事务，`applyItemMutation` 逐条开启独立事务）。
- `loadLocation`（`db.go:303-311`）每次调用都执行 `time.LoadLocation`，实测 **128.9 µs/次**（见 2.4 的 A/B），是投影、提醒、校验、订阅排期的隐藏热点；这不是过度抽象而是缺少缓存，影响面却横跨所有模块。
- `internal/api/server.go:563-645` 的 `idempotent` 中间件对 `responseCapture` 缓存整个 2xx 响应体（最大 12 MiB 请求体 → 响应无上限），且 `responseCapture` 未实现 `http.Flusher/Hijacker`；当前无流式接口，暂不触发，但抽象契约不完整。
- `internal/web/static/assets/app.js` 644 行手写 SPA，无构建/校验流程；与后端契约无自动生成/类型检查，字段改名只能靠测试发现。

---

## 2. 性能基线（全部实测，非估算）

### 2.1 方法与夹具

- 夹具：1 owner；200 条带截止日期/标签/清单的待办、200 备忘、100 日程、100 账目、50 月付订阅（各有条款）、1 条每日重复待办（滚动窗口内 731 条 occurrence）、1 条提醒。`yice_occurrences` 共 2,581 行。
- SQL 计数：自写 `database/sql/driver` 包装 modernc 驱动，逐条统计 `ExecContext/QueryContext/Stmt.*`（`/tmp/yice-audit/internal/store/audit_count_test.go`）。
- Go benchmark：`go test ./internal/store -bench Benchmark -benchtime=5x`（4 vCPU，WAL，`synchronous=NORMAL`，`MaxOpenConns=1`）。
- HTTP 实测：`/tmp/yice-base/yice-base serve --addr 127.0.0.1:28080 --data-dir /tmp/yice-httpdata`，`/tmp/loadgen.go` 对真实二进制做顺序 12 次 + 4 并发×5 次采样，Bearer API token 走真实鉴权中间件。
- 注：`-race` 不可用，实测报错：`go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`。

### 2.2 Store 层基准（单连接，基线原样）

| 基准 | ns/op | SQL/op | B/op | allocs/op | 说明 |
| --- | ---: | ---: | ---: | ---: | --- |
| `ListTodos(200)` | 8.69 ms | **602** | 896,321 | 24,477 | 1 COUNT + 1 列表 + 200×3（标签/侧表/规则） |
| `ListMemos(200)` | 3.13 ms | **202** | 343,790 | 8,265 | 每行 1 次标签查询 |
| `ListEvents(100)` | 4.13 ms | **302** | 435,812 | 11,764 | 标签+侧表+规则 |
| `ListLedger(100)` | 4.14 ms | **202** | 364,590 | 9,878 | 标签+侧表 |
| `ListSubscriptions(50)` | 3.60 ms | **152** | 276,510 | 7,175 | 标签+侧表+条款 |
| `Search` FTS（“项目报告”20 条） | 2.94 ms | **82** | 140,593 | 3,663 | 2 + 20 条×4 次 `loadEntityForSync` |
| `Search` LIKE（“报”20 条） | 2.55 ms | **82** | 140,628 | 3,666 | 同上 |
| `SyncPull(200)` | 14.30 ms | **779** | 1,267,595 | 32,936 | 每变更 1 次实体加载（平均 3.9 条 SQL/变更） |
| `SyncBootstrap`（660 实体） | 46.24 ms | **2,124** | 4,092,619 | 106,394 | 651 item × ~3.2 次查询 |
| `QueryOccurrences` 30 天窗口（读投影） | 2.65 ms | **2** | 460,896 | 14,109 | 读模型路线正常，但排序在 Go 层 |
| `QueryOccurrences` 窗口外（按需展开） | 118.58 ms | **1,405** | 3,379,382 | 69,669 | 先载入全部 item（不按类型过滤）再逐条展开 |
| `UpdateTodo`（普通待办） | 4.41 ms | **23** | 33,729 | 733 | 含重建该 item 投影 |
| `UpdateTodo`（每日重复待办，title 变更也全量重建） | 240.55 ms | **750** | 3,715,176 | 37,954 | 731 条 occurrence：DELETE 全扫 + 731 次 INSERT |
| `RebuildAllOccurrences` | 1,263.48 ms | **4,389** | 12,492,811 | 182,720 | 2,581 条 occurrence |
| `MaterializeReminderJobs`（1 条提醒） | 23.72 ms | **39** | 354,916 | 3,299 | 每 15 秒一轮；随提醒数线性增长 |
| `ClaimReminderJobs`（20 个任务） | 3.81 ms | **130** | 272,318 | 6,780 | 约 6.5 条 SQL/任务 |
| `AuthenticateSession`（同秒） | 113 µs | 2 | 5,468 | 139 | 跨秒后为 **3 条 SQL（含 UPDATE `yice_sessions`）**，见 3.1 |
| `DetectImageMime` 512×512 PNG（2.2 KB） | 1.54 ms | 0 | **1,108,566** | 22 | 完整解码；分配 ≈ 文件的 500 倍 |
| `CreateAttachment` 512×512 | 2.81 ms | 3 | 1,114,948 | 149 | 完整解码 + 写文件 + 事务 |

### 2.3 HTTP 真实二进制基线（p50 / p95）

| 端点 | 顺序 p50 / p95 | 4 并发 p50 / p95（wall） |
| --- | --- | --- |
| `GET /healthz` | 82 µs / 190 µs | 150 µs / 500 µs（1 ms） |
| `GET /api/v1/auth/me`（API token） | 219 µs / 278 µs | 434 µs / 677 µs（2 ms） |
| `GET /api/v1/auth/me`（会话 token） | 200 µs / 233 µs | 390 µs / 641 µs（3 ms） |
| `GET /api/v1/todos?limit=200` | **11.49 ms / 13.88 ms** | 46.74 ms / 52.46 ms（238 ms） |
| `GET /api/v1/todos?limit=50` | 4.02 ms / 4.55 ms | 16.61 ms / 19.50 ms（83 ms） |
| `GET /api/v1/memos?limit=200` | 5.13 ms / 6.24 ms | 19.32 ms / 24.56 ms（102 ms） |
| `GET /api/v1/events?limit=100` | 5.87 ms / 7.70 ms | 27.26 ms / 30.40 ms（136 ms） |
| `GET /api/v1/ledger/entries?limit=100` | 4.73 ms / 6.93 ms | 20.86 ms / 29.72 ms（117 ms） |
| `GET /api/v1/subscriptions?limit=50` | 4.48 ms / 5.28 ms | 17.02 ms / 19.35 ms（87 ms） |
| `GET /api/v1/search?q=项目报告&limit=20` | 4.15 ms / 4.86 ms | 11.20 ms / 17.38 ms（59 ms） |
| `GET /api/v1/search?q=报&limit=20` | 2.87 ms / 3.73 ms | 12.30 ms / 15.64 ms（64 ms） |
| `GET /api/v1/sync/pull?cursor=0&limit=200` | **14.68 ms / 19.68 ms** | 69.13 ms / 75.74 ms（342 ms） |
| `GET /api/v1/sync/bootstrap` | **38.23 ms / 44.27 ms** | 134.21 ms / 167.44 ms（696 ms） |
| `GET /api/v1/calendar/occurrences`（30 天） | 2.29 ms / 2.70 ms | 6.32 ms / 8.79 ms（36 ms） |
| `GET /api/v1/subscriptions/summary` | **18.34 ms / 22.72 ms** | 63.92 ms / 75.29 ms（323 ms） |
| `PUT /api/v1/todos/{id}`（普通） | **5 ms** | — |
| `PUT /api/v1/todos/{id}`（每日重复待办） | **234 ms** | — |

4 并发 p50 约为顺序的 4 倍、wall 也接近 4×，验证了 **`MaxOpenConns(1)` 下所有请求完全串行**（`internal/store/db.go:63-64`）。

### 2.4 N+1 具体位置与 A/B 原型实测

N+1 清单（按 200 条数据）：

| 位置 | 200 条数据实际 SQL | 组成 |
| --- | ---: | --- |
| `ListTodos` `items.go:424-463` | **602** | COUNT 1 + 列表 1 + 200×(`loadTagIDs` 1 + `yice_todos` 1 + `loadRule` 1) |
| `ListMemos` `items.go:585-613` | **202** | COUNT + 列表 + 200×标签 |
| `ListEvents` `items.go:1060-1088` | **302** | 200×(标签+侧表+规则) |
| `ListLedgerEntries` `items.go:1317-1371` | **202** | 200×(标签+侧表) |
| `ListSubscriptions` `items.go:1725-1760` | **152**（50 条） | 每订阅 3 条 |
| `Search` `search.go:220-243` | **82**（20 条） | 2 + 20×4 |
| `SyncPull` `sync.go:393-422` | **779**（200 变更） | 每条变更 1 次 `loadEntityForSync`（标签/侧表/规则/条款） |
| `SyncBootstrap` `sync.go:206-351` | **2,124**（660 实体） | 每个 item 重复 `loadItemRow` + 侧表 + 标签 + 规则；字典/提醒/例外/完成/附件各自再查 |
| `QueryOccurrences` 窗口外 `occurrences.go:749-768` | **1,405** | 全量 item（含不相关类型）后逐条 `buildItemOccurrences` |
| `UpdateTodo` 每日重复 `occurrences.go:572-597` | **750** | `DELETE yice_occurrences` 全扫 + 731 行逐条 INSERT + 业务写 |
| `RebuildAllOccurrences` `occurrences.go:965-993` | **4,389** | 2,581 行 INSERT + 逐 item 加载 |
| `MaterializeReminderJobs` `reminders.go:376-470` | **39**（1 提醒 30 任务） | 每提醒：SELECT/设置/`buildItemOccurrences`（多条）+ 每 occurrence 1 次 UPSERT |
| `ClaimReminderJobs` `reminders.go:534-647` | **130**（20 任务） | 每任务 6–7 条（更新租约、任务、提醒、item、用户、设置、已发记录） |
| `subscriptions/summary` `item_handlers.go:817-881` | 每订阅 2+ 条 | `ListSubscriptions` 已加载条款，循环里又 `SubscriptionOccurrencesForExport`→`GetSubscription` 重查；50 订阅实测 p50 18.3 ms |

A/B 原型结果（均在 `/tmp/yice-audit` 副本、同一夹具上对比）：

| 优化原型 | 基线 | 原型 | 增益 | 代码位置 | 风险/备注 |
| --- | --- | --- | ---: | --- | --- |
| 列表批量 hydration（COUNT+JOIN 列表+2 次 `IN` 取标签/规则） | `ListTodos(200)`: 8.06 ms / **602 SQL** | 3.44 ms / **4 SQL** | **2.3×** | 原型对照 `items.go:424-463` | SQL 减少 150×但墙钟仅 2.3×：剩余成本是行扫描/排序/构建；可推广到 5 类列表 |
| `SyncBootstrap` 批量加载（items+6 侧表+terms+rules+tags 各 1 次、字典/提醒/例外/完成/附件各 1 次） | 47.47 ms / **2,124 SQL** | 11.64 ms / **23 SQL** | **4.1×** | 原型对照 `sync.go:206-351` | 实体数一致（660）；12 条 `IN` 查询覆盖 651 个 ID（需注意 SQLite 变量上限，建议按 500 分块） |
| `SyncPull` 批量加载 item 实体（其它 kind 仍逐条） | 14.73 ms / **779 SQL** | 4.32 ms / **19 SQL** | **3.4×** | 原型对照 `sync.go:355-428` | 非 item 实体也可按 kind 批量；同时可消除数据不一致窗口（当前每条实体单独读取，读到的是“当前状态”而非变更时状态） |
| `time.Location` 缓存（`loadLocation`/`validateTZ` 用 `sync.Map` 缓存） | 见下 | 见下 | **1.3–7.1×** | 直接改 `db.go:303-320` 即可 | 单函数最高 ROI；无行为变化，仅需缓存容量上限（时区名有限） |
| — `UpdateTodo` 每日重复（title 改） | 236.43 ms | 47.95 ms | **4.9×** | — | 原热点是 731 次 `time.LoadLocation`（每次 128.9 µs） |
| — `QueryOccurrences` 窗口外 | 144.68 ms | 21.16 ms | **6.8×** | — | 展开路径每条 occurrence 反复 LoadLocation |
| — `MaterializeReminderJobs` 一轮 | 28.96 ms | 4.07 ms | **7.1×** | — | 每 15 秒一次，直接影响请求尾延迟（单连接） |
| — `RebuildAllOccurrences` | 1.483 s | 0.908 s | **1.6×** | — | 仍被 4,389 条 SQL 主导 |
| — `UpdateTodo` 普通待办 | 5.04 ms | 4.01 ms | **1.3×** | — | — |
| 投影增量：内容签名对比 + 跳过无变化重建（标题/正文/标签变更不改 occurrence；`source_rev` 改由查询 join `i.rev` 提供，不再逐行回写） | `UpdateDailyTodo` title-only：51.33 ms / **750 SQL** | **1.71 ms / 14 SQL** | **30.1×** | 原型对照 `items.go:374-422` + `occurrences.go:572-597` | 需在 `UpdateTodo/UpdateEvent/UpdateSubscription` 中按“投影相关字段是否变化”短路；`source_rev` 语义需在文档明确为“内容版本”或改读 `i.rev` |
| 投影差异 + 变更量大时“整段 DELETE + 100 行/批 INSERT” | due_date 平移：63.40 ms / 749 SQL | 117.34 ms / 28 SQL | **原型失败，未采纳** | — | 改掉逐条 DELETE 后仍慢于逐条 INSERT：71/73 行的多行 VALUES 在 modernc 下绑定开销非线性，SQL 少 26×但墙钟更差（见下一行） |
| 投影写入策略（731 行） | 逐条 `insertOccurrenceTx`：46.7 ms / 732 SQL | 预编译循环 44.5 ms / 732 SQL；多行 10 行/批 **26.9 ms / 75 SQL**；20/50/100 行/批 66.7/46.5/58.3 ms | 最好约 **1.7×** | `occurrences.go:599-610` | modernc 对大 SQL 绑定呈非线性；10 行/批最稳，不能用“SQL 条数少”推断耗时 |
| 单连接 vs 4 连接池（读并发 4×8） | pool=1：157.7 ms，p50 15.34 ms / p95 30.70 ms | pool=4：90.7 ms，p50 11.06 ms / p95 18.34 ms | **1.7×（整体）；小查询 2.5–3.2×** | `db.go:63-64` | 顺序请求无收益；**并发写入 16 个 POST 出现 1 个 500 `internal_error`（`pool=4`）**，且服务端日志无任何错误行；必须配套 busy 重试/单写者串行化 |
| 长写事务期间一个读请求（`RebuildAllOccurrences` 期间 `ListMemos`） | pool=1：**1.230 s** | pool=4：**1.93 ms** | **636×** | `db.go:63-64` | 证明单连接把 1 秒写事务放大成全站 1 秒停顿；HTTP 并发读实测 todos50 16.6→5.1 ms、summary 63.9→25.3 ms（2.5×） |
| 会话/API token `last_seen` 降频为 1 分钟一次 | 基线 `me_session`/`me_api_token` p50 200/219 µs；顺序无差异；SQL 2–3 条/请求（跨秒含 UPDATE） | throttle 变体 p50 266/221 µs；并发 p95 接近 | **≈1×** | `users.go:786-791,961` | 单请求收益噪声级；价值在减少写锁竞争，必须配合多连接或高并发写入才有意义 |
| 附件 `DetectImageMime` 改用 `DecodeConfig` 仅校验头与尺寸 | 512²：1.23 ms / 1.1 MiB；6000×6000 PNG（152 KB）：**162.8 ms / 137.4 MiB 分配** | 512²：3.5 µs / 0；6000²：9.0 µs / ~0 | **350×–18,000×** | `attachments.go:33-67` | **安全取舍**：不再完整解码，无法校验截断/尾部损坏；替代方案是保留完整解码但把 `MaxAttachmentPixels` 降到 25M（≤100 MiB 峰值）+ 全局限流，或异步解码；6000² 实测 `TotalAlloc` 137.4 MiB 是文件体积的约 950 倍 |

**“哪几条热路径有机会做出量级差、最多几倍”**：

1. **`UpdateTodo` 每日重复（标题/正文/标签类更新）**：定位 30×（实测）。条件是区分“投影相关字段”，这是真实可上线的量级差。
2. **`QueryOccurrences` 窗口外 / `RebuildAllOccurrences` / 提醒物化**：`LoadLocation` 缓存单独给出 4.9–7.1×；叠加大批量 hydration（3–4× 同类趋势）和减少重复 build，预计端到端 **5–15×**，但 `Rebuild` 仍受 2,581 条 occurrence 写入约束，实测写入侧最多 ~1.7×，综合 3–6×。
3. **`SyncBootstrap` / `SyncPull`**：批量加载实测 4.1× / 3.4×；受 JSON 编码与行扫描限制，**不可能 100×**。
4. **列表 / 搜索**：N+1 去掉后 2–3×；`Search` 的 82 SQL 可降到 ~6 SQL，预计 2× 左右。
5. **`subscriptions/summary`**：去掉每订阅重复 `GetSubscription`+全量重载，预计 5–10×（原型未单独跑，SQL 条数证据明确）。
6. **附件解码**：唯一天然超过 100× 的点，但代价是削弱恶意图片校验；若保留完整解码，只能通过像素上限+并发限流把最坏内存从 ~400 MiB 降到 ~100 MiB，CPU 仍是百毫秒级。
7. **明确不可能 100× 的路径**：`/healthz`、`/auth/me`（µs 级）；读模型日历 30 天（2 SQL、2.3 ms）；列表/搜索/同步（毫秒级 SQLite 行扫描下限，即使 0 SQL 原型仍需 3.4–11.6 ms）；单条普通写入（5 ms 中事务/校验/审计占比高）。100× 若出现只能来自“绕过完整校验/跳过持久化”这类牺牲安全或一致性的做法。

### 2.5 EXPLAIN QUERY PLAN 关键发现

| 查询 | 计划 | 结论 |
| --- | --- | --- |
| `DELETE FROM yice_occurrences WHERE owner_id=? AND item_id=?` | `SEARCH yice_occurrences USING INDEX idx_occ_owner_starts (owner_id=?)` | **缺 `(owner_id, item_id)` 索引**：每次重建单个 item 都按 owner 扫描全部 2,581 行；应新增索引 |
| 列表待办/备忘/日程/账目/订阅分页 | `idx_items_owner(owner_id,deleted_at)` + `USE TEMP B-TREE FOR ORDER BY` | 缺 `(owner_id, type, deleted_at, updated_at)` 复合索引；数据量大时排序全表 |
| FTS 搜索 | `SEARCH i USING INDEX idx_items_owner(...rowid=?)` + `LIST SUBQUERY` 扫 FTS 虚表 + `TEMP B-TREE ORDER BY` | FTS 未按 owner/过滤裁剪，排序内存化；可接受当前规模 |
| LIKE 搜索 | `idx_items_owner` 过滤后全表 `LIKE`，TEMP B-TREE | 1–2 字查询必然线性扫描（文档已声明降级） |
| `yice_change_log` 增量 | `idx_change_owner_seq(owner_id, seq)` | 正常 |
| `SyncBootstrap` item 列表 | `idx_items_owner` + TEMP B-TREE `ORDER BY created_at` | 可加 `(owner_id, deleted_at, created_at)` 或去掉排序（客户端不依赖） |
| occurrence instant/date 查询 | `idx_occ_owner_starts` / `idx_occ_owner_dates` 范围扫描 + `i` 主键回查 + TEMP B-TREE “last term of order” | 排序尾部在内存；可考虑 `(owner_id,type,time_shape,starts_at)` / `(owner_id,type,time_shape,start_date)` |
| `MaterializeReminderJobs` 提醒扫描 | **`SCAN r`**（`yice_reminders` 全表，仅 join 过滤） | 未按 `enabled/deleted_at/owner_id` 建索引；单 owner 下影响小但随历史墓碑线性增长 |
| `ClaimReminderJobs` | `idx_jobs_due(status,next_attempt_at)` + TEMP B-TREE 尾部排序 | 正常 |
| `yice_attachments` 列表 | **`SCAN yice_attachments`** + TEMP B-TREE | 缺 `(owner_id, deleted_at, created_at)` 索引 |
| `yice_reminders` 列表 | `idx_reminders_owner(owner_id)` + TEMP B-TREE | 规模小可接受 |
| 日记按日期 | `sqlite_autoindex_yice_diaries_2(owner_id, diary_date)` | 正常 |
| 订阅结算查询 | 部分唯一索引 `idx_ledger_settlement` | 正常 |

---

## 3. Bug 清单（每条含触发路径与实证）

> 实证测试位于 `/tmp/yice-audit` 副本（原仓库不新增业务/测试文件）；下表的 `TestBug*` 均可直接 `go test ./internal/... -run TestBug -v` 复现。Swift 部分因无 Swift 工具链，只能给出代码路径与服务端契约反证。

### 3.1 服务端（按严重度）

| # | 严重度 | 位置 | 触发路径与后果 | 实证 |
| --- | --- | --- | --- | --- |
| S1 | 高 | `internal/store/items.go:1943`、`internal/api/server.go:160-162` | 订阅某期已结算→作废→再结算生成新账目→对旧作废账目调用 `POST /ledger/entries/{id}/restore`：`UPDATE yice_ledger_entries SET voided_at=NULL` 触发部分唯一索引冲突，错误未映射为 409，返回 **500 `internal_error`** 且日志无任何记录 | `TestBugRestoreLedgerUniqueViolation`、`TestBugRestoreLedgerReturns500`（HTTP 500 实证） |
| S2 | 高 | `internal/store/items.go:1933-1969` | 同上路径即使不冲突：`RestoreItem` 只刷新该账目自身投影，不调用 `refreshSubscriptionForLedgerTx`（对比作废路径 `items.go:1295`），订阅 occurrence 永久停留在 `unsettled`，与账目实际状态不一致 | `TestBugRestoreLedgerSubProjectionStale`（settled→unsettled→restore 后仍 unsettled） |
| S3 | 高 | `internal/store/sync.go:991-1010` | `/sync/push` 的 `todo_completion` 变更完全忽略 `base_rev`（upsert/delete 都直接 applied）；delete 还编造 `Rev: m.BaseRev+1` 返回给客户端 | `TestBugCompletionIgnoresBaseRev`（`base_rev=999` 仍 applied；delete 返回 `Rev=12346`） |
| S4 | 高（客户端联动） | `internal/store/items.go:64-72`、`clients/apple/Sources/YiceDomain/Entry.swift:79-80` | 客户端本地新建 ID 使用 `UUID().uuidString`（v4），服务端 `validateItemID` 只接受 UUIDv7 → 所有本地新建条目被 `/sync/push` 拒绝 `invalid input: id must be a UUIDv7` | `TestBugClientUUIDv4Rejected`（HTTP 200, `status:"rejected"`） |
| S5 | 高（客户端联动） | `internal/store/items.go:1633-1635`、`clients/apple/Sources/YiceSync/SyncItemMapper.swift:83-98,95` | 客户端每次把订阅映射为带 `terms` 的 upsert，服务端 `UpdateSubscription` 一律拒绝 `terms are versioned; use POST /subscriptions/{id}/terms`；且客户端状态 `cancelled/archived` 不在服务端 CHECK（`active|paused|ended`）内 | `TestBugClientSubscriptionUpdateRejected`（HTTP 200 rejected） |
| S6 | 高 | `internal/api/item_handlers.go:857-873` | `amount_minor` 无上限校验；`subscriptions/summary` 用 `int64` 做 `monthly*12` 与 `len(dates)*amount` 溢出，实测 1e18/月得到 `yearly_minor=-6.446e18`；另外活跃订阅固定只取前 500（`item_handlers.go:819`），`CurrentTerm` 按 UTC 今天而非请求 `date` 计算（`items.go:1539`） | `TestBugSubscriptionSummaryOverflow`（HTTP 200，`yearly_minor` 为负） |
| S7 | 高 | `internal/store/attachments.go:24,33-67`；`internal/api/attachment_handlers.go:26-47` | 10 MiB 限制 + 100,000,000 像素上限 + **完整解码到内存**：152 KB 的 6000×6000 纯色 PNG 实测一次校验 `TotalAlloc=137.4 MiB`、耗时 163 ms；100M 像素最坏约 400 MiB/请求；上传同时经 `ParseMultipartForm(11 MiB)` 内存缓冲 + `io.ReadAll` 再复制，未调用 `MultipartForm.RemoveAll`。并发上传可打爆内存 | `TestDetectImageLargeMemory`、`TestABImageDecode` |
| S8 | 中 | `internal/store/reminders.go:376-470` | 每 15 秒物化一轮：扫描所有提醒、逐条查提醒/item/设置、逐条 `buildItemOccurrences`、逐 occurrence UPSERT，全部在一个事务里占住唯一连接；1 条提醒实测 39 SQL/24 ms（修时区缓存前），提醒与 occurrence 数线性放大，期间所有 HTTP 请求排队 | `BenchmarkMaterializeReminderJobs`、`TestABLocationCache`、`TestABConnectionPool`（读延迟 1.23 s） |
| S9 | 中 | `internal/store/users.go:786-791,961` | 会话/API token 每个请求都写 `last_seen_at`（会话跨秒还会写 `expires_at`）；单连接下每个已鉴权请求至少 4 条 SQL（IsInitialized + 鉴权 + 取用户 + UPDATE），跨秒实测 `sql=3` 含 UPDATE；高频读也放大写锁 | `TestBugAuthenticateSessionWritesEverySecond` |
| S10 | 中 | `internal/store/sync.go:359-361` | `SyncPull` 对 `limit>500` 不是截断到 500，而是重置为 200：`limit=600` 返回 200 条，`limit=501` 也返回 200；与文档“最大 500”不一致 | `TestBugSyncPullLimitOver500` |
| S11 | 中 | `internal/api/quickinput.go:13,20-35,99-107` | `reISODate` 不校验真实日期：`"2026-02-31"` 返回 `due_date:"2026-02-31"`、`"2026-13-01"` 原样返回；`2月31日` 被 `time.Date` 静默归一化成 `2026-03-03`；`parseMinor("92233720368547759")` 溢出为负数 `-9223372036854775716` 仍返回 ok=true | `TestBugQuickInputInvalidDate`、`TestBugParseMinorOverflow` |
| S12 | 中 | `internal/store/reminders.go:65-74,266-272` | `validHHMM` 用 `fmt.Sscanf("%02d:%02d")`，接受 `"12:3a"`、`"00:0x"`、`"12:3:"` 为合法；`hhmmToMin` 同逻辑解析为 12:03，存储值与显示不一致 | `TestBugValidHHMM` |
| S13 | 中 | `internal/store/search.go:58-124,174-177` | `ToLower` 改变字节长度（如 `İ` 2 字节→`i` 1 字节）后仍用原串字节偏移构造高亮区间：`findRuneHighlights("İİabc","abc")` 返回 rune 区间 `{1,3}` 而正确是 `{2,5}`；`snippetAround` 同源偏移问题；搜索日期过滤对 `starts_at/due_at` 用 `date(ms/1000,'unixepoch')`（UTC 日期），跨时区条目会落到错误日期 | `TestBugSearchHighlightWrongRunes` |
| S14 | 中 | `internal/api/server.go:713-736` | `fmt.Sscanf` 接受数字前缀加垃圾：`limit=10abc`→10、`offset=2xyz`→2、`If-Match: 3abc`→rev 3；列表处理器还把客户端传入的 `limit=99999, offset=-5` 原样回显（实际内部截到 500，负 offset 由 SQLite 当 0） | `TestBugQueryIntAndIfMatchPrefix`、`TestBugListLimitEchoUnclamped` |
| S15 | 中 | `internal/api/item_handlers.go:142` | `POST /todos/{id}/complete` 用 `r.ContentLength != 0` 判断是否有 body；chunked 空请求（ContentLength=-1）被当作有 body 解析，返回 `400 invalid_request: request body is required`，违反“body 可空” | `TestBugCompleteChunkedEmptyBody` |
| S16 | 中 | `internal/store/audit.go:92-111`、`internal/api/admin_handlers.go:522-535` | 审计导出走 `ListAuditAsc`，该函数只过滤 `action/from/to`，忽略 `actor_id/target_type/result`（分页查询 `ListAudit` 支持）；文档要求“同筛选导出” | `TestBugAuditExportFiltersIgnored` |
| S17 | 中 | `internal/store/reminders.go:376-470`、`items.go:185-255` | 允许为无 `due_date/due_at` 的待办创建提醒（创建成功），物化时 `buildItemOccurrences` 直接返回空，提醒永远不触发也不报错；`POST /me/reminders` 无对应校验 | `TestBugReminderOnUndatedTodoNeverFires`（0 个任务） |
| S18 | 中 | `internal/store/reminders.go:379-384`、`occurrences.go:94,840`、`items.go:1539` | 多处“今天”取 `time.Now().UTC()` 而非订阅/用户/查看者时区：订阅“今天”边界、暂停/结束截断、下一到期日、`current_term` 选择在非 UTC 时区（如 Asia/Shanghai 00:00–08:00）会按前一天计算；`QueryOccurrences` 窗口边界也基于 UTC 滚动窗口（`occurrences.go:560-568,697-701`） | 代码路径 + 逻辑证据；与文档“本地日期/源时区”冲突；建议注入 clock 后补测试 |
| S19 | 中 | `internal/reminder/channels.go:80-158`；`internal/api/auth_handlers.go:213-242` | `sendSMTPMail` 只有拨号 10s 超时，连接建立后无读写 deadline，也不响应 ctx 取消；SMTP 卡住会永久阻塞调度 goroutine（单循环顺序 dispatch）。找回密码在 HTTP 请求内同步发信、无速率限制、每次生成新 token 且不作废旧 token（可被用于邮件轰炸/定时枚举） | 代码路径；`handleForgotPassword` 行 224-237 |
| S20 | 中（安全/备份） | `internal/store/settings.go:204-246,367-401`；`internal/reminder/channels.go:183-223` | Bark `server_url` 仅做字符串级 `scheme://host` 校验，允许 `http://127.0.0.1`/内网地址，且 `http.Client` 跟随重定向 → 服务端 SSRF；`GetSMTP`/`scanBark` 解密失败静默置空无日志；`YICE_SECRET_KEY` 任意口令仅 SHA-256 派生（无 KDF/盐） | 代码路径；`validHTTPURL`/`parseURL` 位置 |
| S21 | 中 | `internal/backup/backup.go:69-72,108,262,144-146`；`cmd/yice/main.go:202-215` | 备份把整库 `os.ReadFile` 读入内存再 `strings.NewReader(string(dbBytes))` 二次复制（1 GB 库 ≈ 2 GB 内存）；恢复 `io.ReadAll(rc)` 不设上限（zip 炸弹/OOM）；附件解压逐文件写且不清理旧附件；同秒两次备份同名 `os.Rename` 直接覆盖；自动备份 goroutine 用 `time.NewTicker(24h)`，进程每天重启就永远不会自动备份；`VACUUM INTO` 占用唯一连接阻塞全站 | 代码路径；`backup.go:48-164,230-316` |
| S22 | 低 | `internal/store/items.go:1933-1969` | `RestoreItem` 不检查是否真的被删除/作废：对正常条目调用也会 `rev+1` 并写 change_log；对账目恢复也不检查 `voided_at` 是否存在 | 代码路径：`row.DeletedAt` 未参与判断，SQL 直接 `deleted_at=NULL, rev=rev+1` |
| S23 | 低 | `internal/store/sync.go:534-552,529-532` | `applyItemMutation` 删除时若 `base_rev=0` 会跳过入口检查再被 `DeleteItem` 以 `baseRev<=0` 拒绝（结果正确但语义绕）；`applyDictMutation` 更新前用 `GetX` 重复查询 2 次（先查存在、再查 rev），存在 nil 解引用风险（若并发删除，单连接下概率低） | 原型测试 `TestBugItemDeleteBaseRevZeroBypass` 返回 conflict（确认非绕过，但可清理） |
| S24 | 低 | `internal/store/db.go:86-117` | 迁移只做 `CREATE TABLE IF NOT EXISTS` + 忽略错误的 `ALTER TABLE yice_idempotency ADD COLUMN ...`，`yice_schema_migrations` 固定写 version 1；老库缺列不会补、FTS 触发器创建失败被忽略、无迁移前备份 | 代码路径 |
| S25 | 低 | `internal/api/attachment_handlers.go:38-46`；`internal/api/server.go:178-199` | 上传 `ParseMultipartForm` 内存阈值 11 MiB 等同整包读内存且未 `RemoveAll`；`decodeJSONBody` 不检查 `Content-Type`（`text/plain` 也可解析 JSON），使公开的 `/auth/login`、`/auth/password/forgot`、`/auth/password/reset` 可被跨站简单请求触发（无 CSRF/限速）；`sameOrigin` 只比 Host 忽略 scheme | 代码路径 |
| S26 | 低 | `internal/api/server.go:674-711` | 登录 IP 限速表 `ipFails` 仅在成功登录或同 IP 再次检查超 10 分钟时删除，随机源地址攻击/长时间运行会缓慢增长；无大小上限 | 代码路径 |
| S27 | 低 | `internal/api/read_handlers.go:61-65`；`item_handlers.go:46,188,340,438,602,704` | `/calendar/occurrences` 响应回显请求里的 `tz`（未传时返回 `""`，实际按 `Asia/Shanghai` 计算）；列表响应回显未截断的 `limit/offset` | `TestBugListLimitEchoUnclamped`、代码路径 |
| S28 | 低 | `internal/store/reminders.go:593-595,604,611`；`internal/reminder/scheduler.go:114-127` | 认领租约 `UPDATE ... WHERE id=? AND status='pending'` 忽略 `RowsAffected`（多进程/并发 Tick 时可能重复投递）；取消缺失提醒/已删条目时 `_, _ = tx.Exec` 吞错；`ClaimReminderJobs` 恢复过期租约与认领非原子于同一事务但只靠单进程假设 | 代码路径（锁/并发审查） |
| S29 | 低 | `internal/reminder/scheduler.go:151-279`；`internal/api/server.go:537-556` | 调度 dispatch 串行执行 20 个任务且 SMTP/Bark 网络调用在主循环里；投递记录/状态更新错误多数被 `_ =` 吞掉；`RecordBarkResult` 每次发送多 2 条 UPDATE | 代码路径 |
| S30 | 低 | `internal/export/export.go:41-123`、`internal/api/export_handlers.go:17-89`、`internal/api/admin_handlers.go:531-560` | 导出先写审计后输出、响应头已写后错误只记日志（客户端拿到截断 200）；JSON 导出两次序列化（一次 `json.Marshal` 算校验和、一次缩进 Encode），全部数据驻留内存；CSV/ICS 多处 `_, _ =` 忽略字典查询错误；ICS 每个事件/订阅 N+1 与 VTIMEZONE 按小时扫描两年 | 代码路径 |

**并发与锁顺序**：`Store.DB` 只有 1 条连接（`db.go:63-64`），所有数据库操作形成全序；因此不存在 SQLite 层锁顺序死锁，但代价是**任何长事务/慢查询都是全局阻塞**（实测 Rebuild 期间读请求 1.23 s，636×）。`Store.Tx` 不可重入且没有“事务内误用 `s.DB`”的编译期约束，是潜在自死锁点（单连接下 `BeginTx` 持有连接后，回调里 `s.DB` 永远等不到连接）。`Store.Tx` 对 panic 做了 rollback（`db.go:236-241`）。内存态并发：`Server.rateMu` 保护 `ipFails`、`Scheduler.mu` 保护统计、`LocalStore`/`SyncEngine`/`AttachmentStore` 为 Swift actor；未发现 Go map 无锁并发访问。`ClaimReminderJobs` 的 `RowsAffected` 忽略是唯一的“假设单调度器”并发缺口。Go 侧无 `-race` 证据（环境无 C 编译器），需在 CI/macOS 或带 gcc 环境补跑。

**事务边界与错误吞噬**（除上表外补充 grep 可见点）：
- `internal/api/server.go:553-555` 审计写失败只打日志；`533/591/634` 等处部分错误兜底。
- `internal/store/users.go:421,428` 登录失败计数/清零 UPDATE 错误被忽略；`961` token last_seen 忽略；`788` 会话续期忽略。
- `internal/store/settings.go:93,190` SMTP/Bark 解密失败静默。
- `internal/store/audit.go:40` `GetIdempotency` 删除过期记录忽略错误。
- `internal/api/attachment_handlers.go:80` 打开文件非 NotFound 错误用 `writeStoreErr` → 500 无日志。
- `internal/api/admin_handlers.go:567-585` 备份创建错误直接作为 500 `backup_failed` 回显 `err.Error()`（可能暴露路径），而普通存储错误又不回显。
- `internal/store/items.go:1170,1236,1698,1826` 用 `strings.Contains(strings.ToLower(err.Error()), "unique")` 判断唯一约束，脆弱；且 `CreateLedgerEntry` 任何 unique 冲突都映射为 `occurrence_already_settled`（例如未来新增唯一约束会误报）。

### 3.2 Apple 客户端（静态审查；本机无 Swift 工具链）

> 标“已反证”的是用服务端测试对客户端实际请求体形状做了契约验证；其余为代码路径证据。

| # | 严重度 | 位置 | 触发路径与后果 |
| --- | --- | --- | --- |
| C1 | 致命（已反证） | `Sources/YiceDomain/Entry.swift:79-80`、`Sources/YiceUI/AppModel.swift:250-295` | `newLocalID` 生成 UUIDv4；经 `SyncEngine.makeMutation` 推到 `/sync/push`，服务端 `validateItemID` 只收 UUIDv7 → 所有本地新建条目被 rejected（`TestBugClientUUIDv4Rejected`）。同时 `makeDraftEntry` 把 `sourceID` 设为带 `yice:` 前缀的复合 ID（`AppModel.swift:255,260,268,285,295`），与远端同步条目的裸 UUID 不一致，tombstone/删除映射会错位 |
| C2 | 致命（已反证） | `Sources/YiceSync/SyncItemMapper.swift:83-98,95` | 订阅 upsert 每次都带 `terms: [term]`，服务端更新一律拒绝（`TestBugClientSubscriptionUpdateRejected`）；`item.status = payload.status.rawValue` 会发送 `cancelled/archived`，服务端 CHECK 只允许 `active|paused|ended`；条款 ID 为 `rawID+"-term-1"` 非 UUIDv7（创建时服务端未校验，但不符合全局 ID 约定） |
| C3 | 高 | `Sources/YiceSync/SyncItemMapper.swift:161-179,224` | `toEntry` 对全天日程把 `endDate` 与 `EventPayload.end` 都置 `nil`（第 170、174 行），多日全天日程同步后被压成单日；订阅 `nextDueDate: nil`（第 224 行），`LedgerProjection.upcomingSubscriptions`/`TodayProjection` 依赖该字段，同步来的订阅永远不会出现在“即将到期/订阅到期” |
| C4 | 高 | `Sources/YiceSync/SyncEngine.swift:175-246` | `pushPending` 不按服务端 500 mutations/12 MiB 限制分批：outbox >500 时整批 400；`catch let transportError` 把 **所有**错误（400/401/403/409/429/5xx）都记为传输失败，保留 pending 和同一 `Idempotency-Key` 下次原样重试，无退避上限/死信，坏批次会永久卡住推送。`pending.map { try makeMutation($0) }` 在 `do/catch` 之外，任一毒变更（缺 entry、未知 kind）直接抛错阻断整个同步（连 pull 都不执行） |
| C5 | 高 | `Sources/YiceStore/LocalStore.swift:790-827`、`Sources/YiceSync/SyncEngine.swift:175-246` | `resolveConflict(adoptServer:)` 移除 outbox 后没有清空 `pendingPushIdempotencyKey`（对比 `enqueue`/`acknowledgeApplied` 会清）；下一次请求体已变化却复用旧 key → 服务端 `409 idempotency_conflict` → 被当作传输失败永久重试。`resolveConflict` 分支保留本地版本时也未清理 key |
| C6 | 高 | `Sources/YiceStore/LocalStore.swift:669-682,646-666`、`Sources/YiceSync/SyncEngine.swift:226-233` | 推送进行中用户编辑同一条目：新 outbox mutation 的 `baseRev` 仍是旧 rev；响应回来后 `applyServerRev` 无条件 `rev = serverRev; syncState = .synced`，覆盖更新 mutation 的本地状态；下次推送 baseRev 过期产生冲突，且 UI 在仍有 pending 时显示“已同步” |
| C7 | 高 | `Sources/YiceStore/LocalStore.swift:369-392`、`Sources/YiceSync/SyncItemMapper.swift:20-21` | 本地新建后未同步即删除：`delete` 仍 enqueue `delete`（`baseRev=0`），服务端 `not_found` rejected，outbox 永久留一条 rejected（无清理/重试语义）；标签 `tagIDs` 恒为 `nil`，UI 本地标签（`DetailSections.swift:307-318`）永不进服务端；服务端 `tag` 同步记录只存 `syncRecords`，`LocalStore.tags()` 只返回本地 `state.tags`，两端标签彻底不互通 |
| C8 | 高 | `Sources/YiceStore/AttachmentStore.swift:29,44-73,123-133`；`Sources/YiceUI/AppModel.swift:409-438` | 附件纯本地闭环：不上传/下载服务端附件（服务端 `/attachments` 已实现），`attachmentIDs` 不进入 `SyncItemData`；客户端允许 20 MiB、`image/heic|heif|gif`，仅判断 `mediaType` 前缀不做魔数校验；服务端只接受 PNG/JPEG/WebP ≤10 MiB 且完整解码——iOS 相机 HEIC 或 >10 MiB 照片无法同步且当前没有上传路径。`persistIndex` 吞错（索引丢/文件孤儿） |
| C9 | 中 | `Sources/YiceUI/AppModel.swift:205-244,409-438`；`SyncItemMapper.swift:29-99` | Todo 编辑器的“清单名称/加入我的一天/设置提醒”只写本地 Payload/Entry，不同步（映射只发 `listID`，本地偏好多为 `nil`；`reminderAt/myDayDate` 未映射）；提醒无 UI、`YiceAPIClient` 的 reminders/notification API 无调用；订阅 vendor/url/nextDue 丢失；账目 `transfer` 被压成 `expense`；`voided` 通过 upsert 发送 `voided_at`，而服务端 `UpdateLedgerEntry` 会把 `in.VoidedAt` 强制清空（`items.go:1225`），作废不可同步；定时待办恰在 00:00 会被 `isMidnight` 判为日期型（丢失时刻） |
| C10 | 中 | `Sources/YiceUI/AppModel.swift:14-109` | Keychain：从 `yice.service.config.v2` 迁移时先 `save(config)`（`SecItemAdd/Update` 的 OSStatus 全被 `_ =` 忽略）再删除旧 UserDefaults key → Keychain 写失败（无 entitlement、锁屏/写入受限）会永久丢令牌；已有 item 不更新 `kSecAttrAccessible`（仅新增时设置），无 access group，无失败提示；`YiceServiceConfig` 的 JSON 编码已正确排除敏感字段（`APIContract.swift:54-76`），这点符合预期 |
| C11 | 中 | `Sources/YiceStore/LocalStore.swift:919-951` | 本地存储是单个 JSON 文件：`loadIfNeeded` 把损坏文件静默改名为 `store.corrupt-<ts>.json` 后以空状态继续（用户看到“没有记录”，无错误）；每次写入在 actor 上 `prettyPrinted, sortedKeys` 全量编码整库并 `data.write(.atomic)`，O(N) 写放大与阻塞（1000+ 条目会明显卡顿）；`undoSlot` 只在内存，重启后不可撤销 |
| C12 | 中 | `Sources/YiceSync/SyncEngine.swift:302-337` | 游标推进本身正确：`applySyncPull` 在 `LocalStore` 内把 entries/records/cursor/projectionEpoch 一次 `persist`，失败回滚（`LocalStore.swift:554-578`）；bootstrap 也持久化 cursor。但 `pullChanges` 固定 `maxPages=50` 后静默停止（无 truncated 标记）；`applyBootstrap` 会清空 `conflicts/tombstones/syncRecords`（设计如此）却保留 rejected outbox；`projectionEpoch` 全仓库无消费点（客户端日历用本地投影） |
| C13 | 中 | `Sources/YiceSync/YiceAPIClient.swift:239-243,318-360`、`YiceSync/APIContract.swift:279-322`；`SettingsView.swift:105-128`、`IOSRootView.swift:236-259` | 大量“已实现但不可达”的能力：登录 `login/requestPasswordReset/resetPassword`、导出 `export`、服务端搜索、服务端快速输入解析 `parseQuickInputWithServer`、提醒/通知通道 API 均无 UI 调用；设置页只有手工粘贴 token，没有登录表单；设置/关于仍显示“服务端未落地契约”“v0.4 骨架”“正式版令牌应存 Keychain”；`ExportInfoView` 宣称“接口落地后即可下载”但服务端已实现且无下载按钮。`YiceAggregateBoundary.notYetLanded` 已整体过时 |
| C14 | 中 | `Sources/YiceSync/APIContract.swift:399-410,460-515` | `APIClient` 被标记 `Sendable` 但持有 `JSONDecoder/JSONEncoder`（非 Sendable 引用类型），Swift 6 严格并发会报错/不安全；`mapError` 对 `setup_required` 等按 code 映射为特定 case 后丢失原始 code/message（如 `forbidden` 保留，`account_disabled` 映射为 `.accountDisabled` 丢失 message；`cursor_expired` 默认 `resyncRequired=true` 即使服务端未给 details）；`YiceServiceConfig.login` 按是否含 `@` 二选一字段，含 `@` 的用户名无法登录（服务端支持 `login` 字段） |
| C15 | 中 | `Sources/YiceDomain/QuickInputParser.swift` vs `internal/api/quickinput.go` | 两套解析器语法/推断/输出字段不一致（标签、周期、下下周、金额/订阅推断），客户端只用本地结果，服务端 `/quick-input/parse` 与客户端结果不会一致；`QuickInputBar.swift:11` 占位示例“明天下午3点”含“点”而服务端正则只认 `HH:MM`，一旦接服务端解析会解析失败 |
| C16 | 低 | `Sources/YiceUI/AppModel.swift:475`、`Sources/YiceSync/SyncEngine.swift:66-88` | `parseQuickInputWithServer` 自行 `YiceAPIClient(config:)` 未使用注入的 transport（测试不可 mock）；`SyncEngine` 为 actor，`syncNow` 内串行 await 网络请求；`AppModel.refresh` 每次编辑重新取全量 entries 并在主线程做投影计算/排序 |

---

## 4. 打磨清单

### 4.1 服务端错误信息可操作性（哪些 500 掩盖了真实原因）

| 位置 | 问题 | 具体影响 |
| --- | --- | --- |
| `internal/api/server.go:128-163` | `writeStoreErr` default 分支固定 `500 internal_error: internal server error`，**不记录日志、不带 request_id 到日志、不区分可重试/约束冲突** | 实测 `pool=4` 并发写入 1/16 次返回 500 时，`/tmp/yice-w4.log` 只有启动行，完全查不到原因（SQLite busy/唯一约束/文件错误都一样） |
| `server.go:160-162` 与 `internal/store/items.go:1943` | 唯一约束冲突（恢复旧结算）变 500，用户无法知道“该期已有另一笔有效结算，请先作废” | 对应 S1；应映射 409 `occurrence_already_settled`/`version_conflict` 并带 `details.current` |
| `internal/store/db.go` 事务/提交错误、`VACUUM INTO`、附件文件打开错误 | 全部进入 500 且无 code；附件磁盘缺失已有 404，但权限/IO 错误仍 500 无原因 | 管理员/用户无法区分磁盘满、权限、锁冲突 |
| `internal/store/attachments.go:39,46` 等 `ErrInvalid` 文案较可操作（如 unsupported/corrupt），但 `settings.go:93,190` 解密失败无任何日志 | SMTP/Bark 配置看似 enabled 实际静默失效 | 排查成本高 |
| `internal/api/attachment_handlers.go:28,34`、`server.go:192` | 解析 JSON/multipart 失败把底层 `err.Error()` 直接回给客户端（`invalid JSON body: ...` 暴露内部类型名，但业务错误又过于笼统） | 统一为可操作的 field/position 信息，同时服务端记录详情 |
| `admin_handlers.go:579-581` | 备份失败把 `err.Error()`（可能含绝对路径）返回给浏览器，而普通 500 又完全隐藏 | 披露口径不一致 |

**建议**：
1. 在 `writeStoreErr` 增加 `s.Logger.Printf("request_id=%s method=%s path=%s err=%v", ...)`，区分 `sqlite busy/unique/io` 并映射为 409/423/503 + `Retry-After`；保留 500 时也记录堆栈/根因。
2. 全局访问日志（方法、路径、状态、耗时、request_id、actor_id），支持结构化 JSON 输出。
3. 给错误体补 `details.field`/`retryable`；对客户端公开的 message 做稳定文案，内部错误详情只进日志。

### 4.2 日志与审计完整性

- 无访问日志/慢请求日志；无进程启动配置摘要（除监听地址/DB 路径）；迁移结果、FTS 可用性、后台备份失败只临时打印或静默（`backup.go` 日备 goroutine 记日志，清理任务失败忽略）。
- 审计覆盖缺口/顺序：导出先写 `export.*` 审计再输出，失败也记 success；`/sync/push`/`/batch` 只记条数不记 op_id/结果分布；登录失败记录 IP 但 `handleSetup` 失败审计 Actor 为空；`backup restore` 的 `reason_code` 用 `stringHex(manifest.Checksum)` 只取前 16 字符（`main.go:449-454`）；`AddAudit` 的 detail 200 rune 截断在服务端做了，但未脱敏字段（IP/UA/目标 ID 之外，调用方传入的 detail 可能含文件名等）；`ListAuditAsc` 过滤缺失（S16）；`yice_audit_log` 180 天清理在 `scheduler.Run` 与 `main.go:189-201` 重复各跑一份。
- 密钥日志：启动日志打印 setup token（文档声明，可接受但生产环境应提示只输出一次/避免 CI 日志长期保留）；SMTP/Bark 解密失败无日志（4.1）。

### 4.3 文档漂移

| 文档位置 | 不一致处 | 实现位置 |
| --- | --- | --- |
| `docs/api.md:1`（对齐 v0.4） vs `api/server.go:22`、`backup.go:27`、`export.go:21`、`main.go:121`、`SettingsView.swift:145`、`IOSRootView.swift:266` | 版本文案 0.1.0 与 v0.4 混用；CLI `help` 打 v0.4，`version` 打 0.1.0；Swift 关于页写“v0.4 骨架” | 建议统一为单一 `Version` 注入，并更新文档版本 |
| `docs/api.md:157`（complete body 可空） | chunked 空 body 被拒 400 | `item_handlers.go:142`（S15） |
| `docs/api.md:268`（pull limit 最大 500） | >500 重置为 200 | `sync.go:359-361`（S10） |
| `docs/api.md:303`（base_rev 必须等于当前 rev） | `todo_completion` 变更忽略 base_rev；完成/例外删除返编造 rev | `sync.go:991-1010`（S3） |
| `docs/api.md:213`（summary 按 date 与币种） | `CurrentTerm` 用 UTC 今天而非 `date`；>500 active 订阅截断；int64 溢出；客户端还把多币种加总（`LedgerContent.swift:48-53`） | `item_handlers.go:819-873`、`items.go:1539`（S6） |
| `docs/api.md:236`（occurrence 字段含 `source_rev`） | 但无任何重建入口可被运维触发；`RebuildAllOccurrences` 零调用 | `occurrences.go:965` |
| `docs/api.md:242`（全过程 `invalid_date_policy`） | 时区“今天”多处用 UTC；订阅暂停/结束截断与窗口边界不一致风险 | 3.1 S18 |
| `docs/api.md:320`（search highlight 为 rune 下标） | 大小写折叠后高亮偏移错误；日期过滤用 UTC 日期 | `search.go:58-124,174-177`（S13） |
| `docs/api.md:339`（quick-input v1 子集） | 服务端接受不存在的日期、2月31日被归一化、金额溢出；Swift 占位文案/语法超出 v1 | `quickinput.go:13,20-35,99-107`（S11/S12/C15） |
| `docs/api.md:345,358`（提醒字段/仅三类） | 允许挂在无日期待办上但永不触发；`validHHMM` 接受非法时间 | `reminders.go:65-74,376-470`（S12/S17） |
| `docs/api.md:372`（至少一次/SMTP Message-ID） | 实现符合；但 SMTP 无超时可能永不返回，`ClaimReminderJobs` 忽略 RowsAffected 在并发 Tick/多进程下重复投递风险 | `channels.go:80-158`、`reminders.go:593-595`（S19/S28） |
| `docs/api.md:395`（CSV 公式注入 `= + - @` 开头） | `csvSafe` 只看首字节；未覆盖前导空白/制表符等常见绕过；`WriteLedgerCSV` 等对部分字段未调用 | `export.go:138-143,236-239` |
| `docs/api.md:401`（iCal 待办 VTODO） | 无截止日期且无重复的待办被跳过，不导出；有重复的待办导出 RRULE 但无 EXDATE/RECURRENCE-ID 处理（仅事件处理例外） | `export.go:595-637` |
| `docs/api.md:434`（审计导出同筛选） | 导出忽略 actor_id/target_type/result | `audit.go:92-111`、`admin_handlers.go:522-535`（S16） |
| `docs/api.md:411`（恢复后启动执行结构升级） | 无结构升级步骤，只有 `CREATE IF NOT EXISTS` + 恒 version=1 | `db.go:86-117`（S24） |
| `docs/api.md:6` 引用 `/trae/shared/.../yice-design.md` | 该路径在仓库环境不可访问，契约基线不可复核 | 文档头 |
| `README.md:35-45`（`swift test`） | 当前环境无 Swift；且包面向 iOS 17+/macOS 14+，Linux 无法执行；未注明需 macOS/Xcode 15 | README |
| `clients/apple/Sources/YiceSync/APIContract.swift:279-322`、`SettingsView.swift:33,105-128`、`IOSRootView.swift:235-259` | 大量“服务端未落地/令牌存 Keychain 待接入/导出未落地”描述已过时 | 4.3 客户端 |

### 4.4 迁移、CI 与打包

- **迁移机制**：`schema.go` 是一次性建表脚本；`db.go:92` 有一条带忽略错误的 `ALTER TABLE`；`yice_schema_migrations` 仅 `INSERT OR IGNORE version=1`。没有编号迁移、没有升级前备份、没有降级策略、没有 schema 校验测试（只在空库跑）；`yice_items_fts` 与触发器创建失败被静默忽略（`db.go:94-105`），`Store.FTS5` 状态只在进程内。
- **CI/打包缺口**：仓库根无 `.github/`、无 `Makefile`/`Dockerfile`/systemd unit/发布脚本、无 lint 配置（golangci/staticcheck 未接入）、无 `-ldflags` 版本注入、无 coverage/race 工作流；`go.mod` 固定 `go 1.25.1` 而 README 写“Go 1.25+”；Swift 无 `Package.resolved`/Xcode 工程/签名或 App Group entitlement 文件（`Info.plist` 仅 36/30 行）；`build`/`test` 命令只写在 README；管理后台静态资源 `Cache-Control: no-store` 且无 CSP 头（`web/embed.go:24-34`），`/admin/assets/` 使用 `http.FileServer` 会暴露目录列表（虽当前仅 2 文件）。

### 4.5 客户端逐页 UI / 可访问性检查

全局（按 `--ds-*` 令牌纪律、44pt、等宽数字、三态、键盘/焦点）：

| 检查项 | 结果 | 证据 |
| --- | --- | --- |
| 禁止渐变/玻璃拟态/3D | **通过**：`grep -riE "gradient|material|rotation3d|blur\("` SwiftUI + web 静态资源命中 0 | — |
| `--ds-*` 令牌一致性 | **不通过**：Web CSS 与 Swift `DS.ColorToken` 值/命名不同，Swift 无深色模式；16 处 `.font(.system(size:` 绕过 `DS.Font`（`AttachmentViews.swift:25`、`DetailSections.swift:277`、`Components.swift:84,138,335`、`TypeEditors.swift` 等） | `DesignTokens.swift:5-38` vs `app.css:1-37` |
| 44pt 命中区 | **基本通过**：主要按钮/输入/行均 `minHeight: DS.Hit.min`；例外/待复核：`Components.swift:70` SectionHeader 行 32（内部按钮 44）、`Components.swift:112` 非点击 TagChip 24（可接受）、`DetailSections.swift:279` 标签删除按钮 44、日历格 44（`CalendarContent.swift:233`）；`Components.swift:308`、`SearchScreen.swift:250` 使用 `onTapGesture` 的行/结果未显式 `contentShape`/44pt 命中区（需真机核对） | 扫 `frame(minHeight/minWidth/width/height)` |
| 数字等宽 | **基本通过**：金额/计数/日期 50 处使用 `DS.Font.number`（`.monospacedDigit()`）；`MoneyText` 与 `DateText` 负责格式化；少数直接 `.font(.system(size:` 的数字徽标（`Components.swift:84` 类型图标非数字、`DetailSections.swift:277` 是 xmark）影响小；Web 管理后台 `tabular-nums` 已用于 `.stat .value`、`td.num/.mono`，但概览页“最近处理 N 个任务”（app.js:324）等内联计数未加等宽类 | `DesignTokens.swift:67-69` |
| 空/加载/错误三态 | **部分通过**：空态覆盖较全（`PageForms.swift:40-46,124-153`、`LedgerContent.swift:141-144` 等）；**无全局加载态**：`AppModel` 没有 `isLoading`，`bootstrap()` 异步完成前各页直接渲染空态（首屏闪现“今天还没有安排/还没有记录”）；本地存储损坏被静默清空（C11）；错误态只在编辑器字段校验（`TypeEditors.swift:112` 等）和全局 alert（`IOSRootView.swift:69-75`）/设置页 inline 提示，搜索、详情、账本无重试/错误占位；同步失败只弹 alert 无持续状态条 | `AppModel.swift:171-180`、`PageForms.swift:39-47` |
| 键盘与焦点 | **部分通过**：`QuickInputBar` 有 `@FocusState` + `onSubmit` + autoFocus（`QuickInputBar.swift:14,50-52,115-121`）；macOS 有 ⌘Z/⌘K/⌘⇧N/⌥Space 菜单快捷键（`Apps/macOS/YiceMacApp.swift:18-40`）；**编辑器、搜索框、标签输入、设置表单均无 `@FocusState`/默认焦点/提交快捷键/键盘收起管理**（`TypeEditors.swift`、`SearchScreen.swift:79`、`DetailSections.swift:291`、`SettingsView.swift:23-32`）；mac 搜索面板 `SearchScreen` 打开后无自动聚焦；iOS 搜索无取消按钮语义（关闭在 sheet 外层） | grep `FocusState` 仅 1 处 |
| 可访问性标签 | **不足**：`accessibilityLabel` 共 21 处 vs Button/NavigationLink/onTapGesture 85 处；图标按钮多数已加（头像/搜索/同步/上下月/清空/移除标签），但 `FlowGroupCard` 行点击（`Components.swift:308`）、搜索结果行（`SearchScreen.swift:250`）、部分编辑器按钮/开关仅依赖内文或缺失标签；无动态字体/对比度检查 | grep 统计 |
| iOS 4 Tab + 全局入口 | **符合**：`IOSRootView.swift:19-51` 今日/记录/日历/账本；头像 44pt 进设置/导入导出/管理后台/关于（`:103-126`） | — |
| macOS 三栏 | **符合**：`MacRootView.swift:20-29` `NavigationSplitView` 侧边栏/列表/详情，宽度 220/320/360 | — |
| 逐页备注 | 今日：461 行 `.task await model.bootstrap()`，空态闪现已述；快速输入占位语法与服务端不一致。记录：范围枚举没有单独“订阅”筛选（`RecordsView.swift:165-173` 账务含订阅）；多选删除无二次确认。日历：月格 44pt 通过；图层开关 44pt；数据来自本地 `CalendarProjection`，未接服务端 `yice_occurrences`；全天日程多日显示受 C3 影响。账本：`monthlySubscriptionTotal` 多币种直接相加（`LedgerContent.swift:48-53`）；统计图 `width:44` 等无问题；同步订阅 `nextDueDate` 为 nil 导致“订阅到期/即将到期”缺失。搜索：纯本地 `SearchProjection`，未调用服务端 FTS/LIKE 搜索，结果高亮与服务端 rune 高亮实现重复。详情：标签区本地增删但不同步（C7）；删除/完成操作无撤销提示（只有全局 undo banner）。编辑器：Todo 的清单名/我的一天/提醒本地字段不参与同步（C9）；Memo 编辑器写 `body`，服务端备注类型区分 diary 依赖隐藏标记；事件/账目/订阅字段基本齐全但账目 transfer 与作废同步语义错误（C9）；`EditorScaffold` 保存按钮未做异步禁用，重复点击可能重复 enqueue（`TypeEditorRegistry.swift:72-76`）。设置：只有手工令牌输入，无登录/导出/通知配置入口；过时文案见 4.3。QuickInput 面板：`QuickInputPanelController` 全局热键；提交后 `onSubmit` 回调与 `isSubmitting` 重置（`QuickInputBar.swift:124-138`）基本正确。附件视图：`PhotoAttachmentPicker` 只存本地并校验 mediaType 前缀，无格式/大小对齐服务端与失败回显可操作提示（`AttachmentStore.swift`）。Web 管理后台：`--ds-*`、44px、tabular-nums 基本符合；无加载骨架/错误重试仅 alert；概览页“立即备份”成功后整页重绘导致成功提示丢失（`app.js:305-310`）；无键盘焦点管理/路由焦点转移；`audit` 导出使用 `window.location` 走 GET（导出本身有审计写入副作用），前端筛选对导出缺少 actor/target 输入（且后端忽略）。 | 对应文件行 |

---

## 5. 按投入产出比排序的修复顺序

> 环境可验证性：**本机可验证**=Go 单测/基准/HTTP 压测可在本 Linux 沙箱完成（无 `-race`）；**需外部环境**=Swift 编译/测试需 macOS/Xcode，真实 SMTP/Bark 网络需可达外网/凭据，`-race` 需带 C 编译器环境。

| 顺序 | 修复项 | 预期收益 / 风险 | 验证环境 | 位置 |
| --- | --- | --- | --- | --- |
| 1 | **修客户端写入阻断**：本地 ID 改 UUIDv7（或留空由服务端生成并回填）、订阅更新不携带 `terms` / 状态映射 `ended`、全天日程保留 end、订阅 `nextDueDate` 映射、`sourceID` 统一裸 UUID | 解除“客户端写入几乎全部被拒”的致命问题；改动集中、可单测 | Swift 编译/单测需 macOS；请求体契约已在本机用 Go HTTP 测试反证 | `Entry.swift:79-80`、`SyncItemMapper.swift:9-98,161-178,224`、`AppModel.swift:250-295` |
| 2 | **服务端正确性止血**：RestoreItem 唯一冲突映射 409 + 刷新订阅投影；completion 校验 base_rev/真实 rev；summary 溢出上限+500 截断+`date` 参数；QuickInput 日期/金额校验、`validHHMM`；`queryInt/If-Match` 严格解析与 limit 截断；complete 空 body 判断；500 日志与请求 ID | 消除 500 误导与安全边界问题；全部可写回归测试 | **本机可验证**（已写复现测试） | 3.1 S1–S3、S6、S10–S16 |
| 3 | **`loadLocation`/`validateTZ` 缓存**（约 20 行） | 实测提醒物化 7.1×、窗口外日历 6.8×、日更待办 4.9×、重建 1.6×；风险极低 | **本机可验证**（已做 A/B） | `db.go:303-320` |
| 4 | **投影维护短路 + 增量 + 索引**：按投影相关字段判断是否实际变化；查询用 `i.rev` 作 `source_rev`；新增 `(owner_id,item_id)`、`(owner_id,type,deleted_at,updated_at)`、attachments/reminders 索引；`UpdateDailyTodo` 标题类更新从 51 ms/750 SQL → ~1.7 ms/14 SQL（30×）；日常构建任务可批量插入（10 行/批最优 ~1.7×） | 最大单点性能收益；需注意 `source_rev` 语义变化与一致性测试 | **本机可验证**（A/B 已做） | `occurrences.go:572-597`、`items.go:374-422`、`schema.go:173,340-341` |
| 5 | **列表/同步批量 hydration**（列表 6 类、bootstrap、pull） | 列表 SQL 602→4（2.3×）、bootstrap 2,124→23（4.1×）、pull 779→19（3.4×）；逻辑重构量中等，注意 IN 分块与字段一致性测试 | **本机可验证**（A/B 已做） | 2.4 表与原型代码 |
| 6 | **提醒调度重构**：只物化相关 owner/提醒、按窗口增量生成（ON CONFLICT 已有）、把只读构建拆出全局事务、限制每轮预算、SMTP/Bark 加读写 deadline/ctx 取消、Claim 检查 RowsAffected | 消除每 15 秒写锁停顿与潜在永久挂起；收益随提醒数放大 | **本机可验证**（周期/租约测试已有）；SMTP/Bark 真实链路需外网 | `reminders.go:376-470,534-647`、`channels.go:80-158`、`scheduler.go:109-137` |
| 7 | **附件解码与上传内存**：把 `MaxAttachmentPixels` 降到 25M 并加全局并发信号量；评估 `DecodeConfig` + 异步/抽样完整校验；上传用流式/临时文件并 `RemoveAll`，避免 11 MiB 内存缓冲 | 最坏分配 137 MiB（实测 950× 文件）→ ≤100 MiB；config-only 可 350×–18,000× 但削弱校验，需安全评审；**唯一可能突破 100× 的点** | **本机可验证**（内存/基准已测） | `attachments.go:24,33-67`、`attachment_handlers.go:26-47` |
| 8 | **连接池策略（谨慎）**：不要直接把 `MaxOpenConns` 改成 4——实测并发写 1/16 500；先用“写连接串行化 + 读连接池 + busy 重试/超时”，再启用读并发；或保持单连接但缩短事务（配合 4/6） | 读并发 1.7–3.2×、长写期间读延迟 636×；正确性风险最高，需压力与并发测试 | **本机可验证**（无 `-race`，上线前需带 C 编译器/CI 跑 race + 并发写压测） | `db.go:59-64,231-247` |
| 9 | **客户端 outbox 状态机健壮性**：分批 ≤500/≤10 MiB、错误分类（4xx 非重试/冲突单列/退避上限/死信）、resolveConflict 清幂等键、推送中编辑保护、未同步条目删除本地取消、标签/提醒/附件/导出/登录 UI 补齐或明确下线 | 防止同步永久卡死；补齐功能闭环 | Swift 侧需 macOS/Xcode；协议层可用本机 Go 契约测试驱动 | `SyncEngine.swift:175-337`、`LocalStore.swift:369-392,646-827`、`AppModel.swift` |
| 10 | **打磨收口**：500 根因日志、访问日志、文档/版本单一来源、迁移版本化、备份流式+启动补备+唯一文件名+恢复大小上限、Bark SSRF 白名单/禁重定向、公开接口 Content-Type/限速、审计导出筛选、CSRF scheme、Swift 深色令牌/加载态/焦点/可访问性、CI（go vet/staticcheck/单测/race/bench 阈值 + macOS swift test） | 可维护性与可运维性；避免后续回归 | Go 部分**本机可验证**；Swift/CI 需 macOS，打包/部署验证需相应环境 | 第 4 节全部 |

**不做/缓做**：追求 100× 的“大改架构”（如引入缓存层/换存储引擎）投入大且受 SQLite 单机行扫描与 JSON 序列化下限约束；追求 90% 删减代码不成立，应改为“收敛 6 套列表/同步模板 + 删 130 行确定死代码 + 拆分 UI 重复脚手架”的 5–10% 减量目标。

---

## 6. 环境限制、复现与产物说明

- 无 Xcode、无 Swift 编译器（`which swift swiftc` 为空）：Swift 未做 typecheck/编译/运行测试；报告中的 Swift 结论均标注为静态审查或由 Go 侧契约测试反证。
- 无 C 编译器 / `CGO_ENABLED=0`：`go test -race` 返回 `go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`，未获得 race 证据；并发安全依赖代码审查与串行连接行为测试。
- `go vet ./...`：无输出、退出 0。
- `staticcheck 2026.2.2`：默认缓存目录存在残留锁，首次运行挂起；指定 `XDG_CACHE_HOME=/tmp/sccache` 后正常完成，结果 11 条（见 1.3）。
- `deadcode`：按任务尝试安装/编译 `golang.org/x/tools/cmd/deadcode`，因本环境 Go 模块缓存目录遍历挂起未能产出结果；用 `staticcheck U1000` + 独立 AST 引用扫描替代，两者对 9 个内部未使用函数结论一致，并额外列出 8 个导出零引用函数（6 个可删、1 个空实现、`RebuildAllOccurrences` 为文档契约入口）。
- 压测/A/B 脚本与测试均在副本中：
  - `/tmp/yice-audit`：基线基准（`internal/store/audit_*_test.go`）、Bug 复现、A/B 原型（批量 hydration、连接池、时区缓存、投影短路、插入策略、图片解码）。
  - `/tmp/yice-base`、`/tmp/yice-pool4`、`/tmp/yice-throttle`：真实二进制基线及两个变体（`pool=4`、会话/令牌 last_seen 降频）。
  - `/tmp/loadgen.go`、`/tmp/writeconc.go`：HTTP 顺序/并发与并发写压测。
  - 关键实测输出保存在 `/tmp/bench_store.txt`、`/tmp/http-baseline.txt`、`/tmp/http-pool4.txt`、`/tmp/http-throttle.txt`。
- 复现命令（示例）：
  ```bash
  cd /tmp/yice-audit && go test ./internal/store -run 'TestBug' -v -count=1
  cd /tmp/yice-audit && go test ./internal/store -run 'TestAB' -v -count=1
  cd /workspace/yice-g3o6nr7a && XDG_CACHE_HOME=/tmp/sccache /tmp/sc-latest/staticcheck/staticcheck ./...
  ```

### 附：本报告用到的关键结论速查

- N+1 最大点：`ListTodos(200)=602 SQL`、`SyncBootstrap=2,124 SQL`、`UpdateDailyTodo=750 SQL`、`RebuildAllOccurrences=4,389 SQL`、`QueryOccurrences` 窗口外=1,405 SQL。
- 唯一“量级差”的原型增益：投影短路 30.1×（51.3→1.7 ms）、长写事务读取消阻塞 636×（1.23 s→1.93 ms）、附件校验跳过解码 350×–18,000×（有安全取舍）。
- 最危险的未发现型 Bug：客户端 UUIDv4 导致全部新建被拒、订阅更新恒定被拒、恢复旧结算 500、完成变更忽略 base_rev、并发连接池写入静默 500、图片解压 152 KB→137 MiB。
- 90% 代码删减：不可行；确定可删 130 行 Go（0.44%），收敛重复模板最多再省约 5–9%。

---

## 7. 第二批性能优化附表（实施与实测）

- 基线：第一批提交 `bd85f8e`（before） → 本批提交（after）
- 环境：同机 AMD EPYC 9Y24（4 vCPU 限额）、Go 1.25.1、`modernc.org/sqlite v1.54.0`、`CGO_ENABLED=0`、夹具与第 2.1 节一致（200 待办/200 备忘/100 日程/100 账目/50 订阅/1 条每日重复待办 731 条 occurrence/1 条提醒）
- 命令：`go test ./internal/store -run '^$' -bench 'BenchmarkPerf' -benchtime=10x -count=3`（每个 benchmark 跑 3 次，取 3 次中位数；benchmark 源码为临时 harness，未入仓库）
- 说明：before/after 使用同一份 benchmark 文件、同一夹具生成逻辑；`UpdateTodoTitle` 的 after 收益是“投影短路（跳过 731 行重建与展开）”，其中仅时区缓存在“锚点变更仍需重建”的 `UpdateTodoAnchorShift` 上单独可见。

### 7.1 Before / After 实测表

| 场景 | 对应优化 | Before 3 次（ms/op） | Before 中位 | After 3 次（ms/op） | After 中位 | 增益（中位） | B/op（前→后） | allocs/op（前→后） |
| --- | --- | --- | ---: | --- | ---: | ---: | ---: | ---: |
| `UpdateTodo` 改标题/正文/标签（每日重复待办，731 occurrence） | 1 投影短路 | 232.60 / 224.96 / 233.37 | **232.60 ms** | 1.657 / 1.942 / 1.768 | **1.768 ms** | **131.6×** | 3,479,456 → 14,356 | 36,451 → 424 |
| `UpdateTodo` 改 `due_date` 时间锚点（必须重建） | 2 时区缓存（短路不触发） | 211.38 / 217.54 / 244.46 | **217.54 ms** | 56.80 / 53.64 / 52.72 | **53.64 ms** | **4.06×** | 3,402,135 → 1,432,768 | 35,591 → 21,308 |
| `MaterializeReminderJobs` 一轮（1 条提醒、31 天窗口） | 2 时区缓存 | 24.72 / 25.79 / 23.01 | **24.72 ms** | 1.781 / 2.336 / 1.968 | **1.968 ms** | **12.56×** | 322,966 → 62,936 | 3,219 → 1,329 |
| `QueryOccurrences` 滚动窗口外按需展开 | 2 时区缓存 | 143.65 / 141.02 / 119.58 | **141.02 ms** | 18.03 / 21.24 / 19.29 | **19.29 ms** | **7.31×** | 3,038,729 → 1,863,851 | 66,856 → 58,306 |
| `ListTodos(200)` | 4 批量 IN hydration | 9.68 / 11.67 / 8.42 | **9.68 ms** | 3.087 / 3.010 / 3.298 | **3.087 ms** | **3.14×** | 746,950 → 453,481 | 23,270 → 9,427 |
| `Search` FTS（“项目报告”，20 条） | 4 批量 IN hydration | 3.491 / 2.671 / 2.654 | **2.671 ms** | 2.082 / 1.746 / 1.728 | **1.746 ms** | **1.53×** | 115,992 → 56,784 | 3,497 → 1,165 |
| `SyncBootstrap`（660 实体） | 4 批量 IN hydration + bootstrap 批量扫描 | 36.37 / 38.88 / 36.67 | **36.67 ms** | 5.915 / 6.363 / 6.695 | **6.363 ms** | **5.76×** | 3,573,764 → 1,429,582 | 102,156 → 26,977 |

补充判断：
- **投影短路**：相对“仅时区缓存的同路径重建”（53.64 ms）仍再降 30.3× 到 1.768 ms；如果基线已经含时区缓存，短路自身约 **30×**，与报告原型一致。改动只消除 731 行 DELETE/INSERT 与 `ExpandRule`，仍按文档契约在每次写入递增 `projection_epoch` 与 item `rev`。
- **时区缓存**：单次 `time.LoadLocation("Asia/Shanghai")` 129 µs 是提醒物化/窗口外日历/锚点重建的共同热点；缓存后 `Materialize` 12.56×、窗口外日历 7.31×、锚点重建 4.06×（重建剩余成本主要是 731 行 occurrence 写入）。缓存上限 256、RWMutex 保护、不缓存错误，避免任意非法时区名造成内存增长。
- **N+1 批量查询**：`ListTodos` 3.14×（SQL 从 602 降到 5：COUNT+列表+标签 IN+规则 IN+侧表 IN），`SyncBootstrap` 5.76×，`Search` 1.53×（20 条场景绝对耗时已到 1.7 ms，收益主要分配/allocs 降 67%）。每批 400 个变量，405 条待办的回归测试覆盖跨批边界。
- **长写事务放行读（第 3 项）— 评估后放弃，未改生产连接数**：
  - 评估 harness（`openWithConns` 副本、3 次调用×每次 3 轮取中位）：`RebuildAllOccurrences` 期间裸 `ListMemos` 等待池 1 = 823.6 / 1018.4 / 955.1 ms（中位 **955.1 ms**）；池 4 = 1.87 / 2.07 / 2.63 ms（中位 **2.07 ms**），裸读延迟改善约 **461×**。
  - 但**真实请求都会被鉴权写放大**：同一写事务期间 `AuthenticateAPIToken`（每次请求都会 `UPDATE yice_api_tokens.last_seen_at`；会话路径每跨秒也会 `UPDATE yice_sessions`）在池 4 下仍耗时 931.1 / 830.4 / 1131.8 ms（中位 **931.1 ms**），几乎等到写事务结束。
  - 取舍：只把 `MaxOpenConns` 调大不能给已鉴权请求带来收益，还需把 `last_seen_at`/会话续期改为节流或异步（改变“每次请求刷新活跃时间”的语义）、并处理大量非事务直写（审计/会话/令牌）在长写事务下的 busy 等待/503 与 `Store.DB` 导出后的并发模型变化；这超出“只动有量级差且不引入一致性/语义风险”的范围。已在评估后回退（仓库保持 `MaxOpenConns(1)`，本批未提交任何连接池改动）。

### 7.2 判据与回归测试

- **投影短路判据**（仅比较进入 `buildItemOccurrences/ExpandRule` 的字段；标题、正文、标签、清单/账户/分类关联、优先级、地点等不影响时间锚点）：
  | 类型 | 触发重建的字段 | 不重建的更新 |
  | --- | --- | --- |
  | 待办 | `status`、`due_date`、`due_at`、`due_tz`、`recurrence`（freq/interval/byday/count/until/tz/policy） | 标题/正文/标签/priority/list_id/completed_at 等 |
  | 日程 | `all_day`、`starts_at`、`ends_at`、`start_date`、`end_date`、`tz`、`recurrence` | 标题/正文/标签/location 等 |
  | 订阅 | `status`、`start_date`、`end_date`、`tz`（更新接口禁止改 terms；`AddSubscriptionTerm` 仍全量重建） | 标题/正文/标签/account/category 等 |
  | 日记 | `diary_date` | 标题/正文/标签 |
  | 账目 | `occurred_date`（作废/恢复走原有重建路径） | 标题/正文/标签/金额/分类等 |
  | 备忘 | 无（occurrence 只由不可变 `created_at` 推导） | 全部元数据更新 |
  - 不重建时仍写 item `rev` + change_log，并递增 `projection_epoch`（保持 `docs/api.md` 契约）；`yice_occurrences` 行不删除不插入；`QueryOccurrences` 的 `source_rev` 改为读取 join 的 `i.rev`，保证返回值始终为最新条目版本。
  - 回归测试：`TestProjectionShortCircuitPolicy`（逐类型验证“改标题/标签不重建行、改锚点必重建；item rev 与 source_rev 正确”）。
- **时区缓存**：`TestLocationCacheConcurrentAndBounded`（16 goroutine 并发、同一时区指针一致、非法时区报错/回退、容量上限 256 与淘汰）。
- **批量 IN**：`TestBulkHydrationMatchesSingleLoad`（405 条待办跨 400 分批边界；6 类列表与单条 `Get*` JSON 全等；Search 结果与 `loadEntityForSync` JSON 全等；SyncBootstrap 全量实体与 `loadEntityForSync` 的 Data/Rev 全等，包含字典/提醒/例外/完成实体）。
- 全量校验：`go build ./...`、`go test ./... -count=1`、`go vet ./...` 均通过；未改 `docs/api.md`；无新增依赖。
