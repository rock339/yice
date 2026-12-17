# 一册 / yice

一册（yice）由两部分组成，同仓维护：

- **Go 服务端**：位于仓库根目录，单二进制 + SQLite（`modernc.org/sqlite`，CGO-free），提供 HTTP API、管理后台、提醒调度、导出与备份。
- **Apple 客户端**：位于 [`clients/apple/`](clients/apple/)，Swift Package（Swift 5.9，iOS 17+ / macOS 14+），包含统一领域模型、本地存储、同步层、投影层与 iOS / macOS 视图。

接口契约以 [`docs/api.md`](docs/api.md) 为准。

优化前评估报告（代码构成、性能基线、Bug 与打磨清单）：[`docs/optimization-audit.md`](docs/optimization-audit.md)。

## 服务端

要求 Go 1.25+。

```bash
# 构建管理后台（React + Vite，产物写入 internal/web/static 供 go:embed 内嵌）
cd web/admin && npm ci && npm run build
cd ../..
# 或在仓库根目录执行 make admin（等价于 cd web/admin && npm ci && npm run build）

# 构建
go build ./...
go build -o yice ./cmd/yice

# 运行（默认监听 :8080，数据目录 ~/.local/share/yice）
./yice serve --addr :8080 --data-dir ./data

# 首次初始化：启动日志会打印一次性 setup token，也可重新生成
./yice admin setup-token --data-dir ./data

# 测试
go test ./... -count=1
```

常用环境变量：`YICE_ADDR`、`YICE_DATA_DIR`、`YICE_DB`、`YICE_COOKIE_SECURE=1`。

启动后：

- API 基础路径：`http://localhost:8080/api/v1`
- 健康检查：`GET /healthz`
- 管理后台：`http://localhost:8080/admin/`
- 首次使用先调用 `/api/v1/setup/status` 与 `/api/v1/setup` 完成单 owner 初始化，详见 `docs/api.md` 第 2 节。

其他 CLI 子命令见 `./yice help`（`admin reset-password`、`admin enable`、`backup create`、`backup restore`、`version`）。

## Apple 客户端

要求 macOS 14+、Xcode 15+（Swift 5.9）。客户端不是独立可执行目录，需从 `clients/apple/` 打开 Swift Package：

```bash
cd clients/apple

# 在 Xcode 中打开 Package.swift，选择 YiceIOS 或 YiceMacOS scheme 运行
open Package.swift

# 仅跑单元测试（YiceDomain / YiceStore / YiceSync / YiceProjection）
swift test
```

模块划分：

- `Sources/YiceDomain`：统一条目模型、日期工具、快速输入解析
- `Sources/YiceStore`：本地持久化、单步撤销、批量操作、图片附件
- `Sources/YiceSync`：后端契约、API 客户端、DTO、同步引擎
- `Sources/YiceProjection`：今日 / 时间轴 / 日历 / 账本 / 搜索投影
- `Sources/YiceUI`：设计常量、页面形态、详情与类型编辑器、iOS / macOS 视图
- `Apps/iOS`、`Apps/macOS`：平台 App 壳
- `Tests/YiceKitTests`：单元测试

`Package.swift` 中的 `path` 均相对包根目录，移动目录后无需改动路径配置。
