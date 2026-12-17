# Apple 客户端（clients/apple）— Xcode / 真机验证清单

本目录是 Swift Package（Swift 5.9，iOS 17+ / macOS 14+）。第三批服务端打磨未改动 Swift 实现；第四批静态深挖**仅修改了不依赖 Apple 框架的 Domain/Store/Sync 文件**（UUIDv7、契约映射、outbox 状态机、日期/金额边界等，详见 git 历史），UI 层只记录未改。当前 Linux 环境没有 `xcodebuild`/`swift`，以下列出必须在 macOS + Xcode 15+ 上收口的验证项，以及静态梳理发现的待确认点。

## 1. 当前环境与编译状态（未验证）

| 项 | 现状 |
| --- | --- |
| 本机工具链 | 无 `swiftc` / `swift` / `xcodebuild`，**未执行任何 Swift 编译、`swift test` 或 Xcode 构建** |
| 源码规模 | 48 个 `.swift` 文件（另有 `Package.swift`），全部未在本环境编译 |
| Target 归属 | `YiceDomain` 7、`YiceStore` 3、`YiceSync` 5、`YiceProjection` 4、`YiceUI` 23、`Apps/iOS` 1、`Apps/macOS` 1、`Tests/YiceKitTests` 4（`Package.swift` 已显式排除两个 `Info.plist`） |
| 测试覆盖边界 | `YiceKitTests` 依赖仅包含 `YiceDomain / YiceStore / YiceSync / YiceProjection`，**不包含 `YiceUI` 与两个 App target**；`YiceUI` 下 23 个视图/状态文件与 `Apps/*` 不会被 `swift test` 编译，必须用 Xcode 构建 `YiceIOS` / `YiceMacOS` scheme 验证 |
| 已存在但未跑过的测试 | `Tests/YiceKitTests/{ProjectionTests,QuickInputParserTests,StoreTests,SyncTests}.swift` 全部未在本环境运行；其中 `SyncTests` 含 `testLocalIDUsesUUIDv7AndCreateMutationAccepted`、`testSubscriptionUpdateOmitsTermsAndMapsStatus`；`StoreTests` 第四批新增 `testDeleteUnsyncedLocalEntryCancelsPendingCreate`、`testResolveConflictClearsPendingPushKey`、`testBootstrapDoesNotResurrectPendingDelete`、`testEditDuringPushKeepsPendingAndAdvancesBaseRev`、`testNoopBatchPreservesUndoSlot`（均待 Xcode/swift test 验证） |
| 仅编译不一定被执行的文件 | `Sources/YiceStore/DemoSeed.swift`（预览/演示数据，属 `YiceStore` target）；`QuickInput` 面板、菜单栏、`Apps/*` 壳代码无自动化测试 |

### 建议的首次构建/测试命令（macOS）

```bash
cd clients/apple
swift build
swift test                     # 只覆盖 Domain/Store/Sync/Projection 单测
open Package.swift             # Xcode 分别构建并运行 YiceIOS、YiceMacOS scheme
# 或：xcodebuild -scheme YiceIOS -destination 'platform=iOS Simulator,name=iPhone 15'
#     xcodebuild -scheme YiceMacOS -destination 'platform=macOS'
```

若使用独立 Xcode 工程打包，还需确认 `Package.swift` 的 executable target 能正确挂载 `Apps/iOS/Info.plist`、`Apps/macOS/Info.plist`（SwiftPM 可执行 target 不会自动生成带 bundle id/版本号的 `.app` 包）。

## 2. Keychain 验证清单（需真机 + 签名/entitlement 环境）

实现位置：`Sources/YiceUI/AppModel.swift` 的 `ServiceConfigStore` / `KeychainTokenStore`。

1. **迁移 v2 → v3 失败会丢令牌**：`load()` 从旧 `yice.service.config.v2` 迁移时先调用 `save(config)`，随后立即 `UserDefaults.removeObject(forKey: legacyKey)`；`KeychainTokenStore.set` 里的 `SecItemAdd/SecItemUpdate` 返回值均被 `_ =` 忽略。需在真机验证：无 Keychain entitlement、设备锁屏、写入受限时，迁移是否会清掉旧 key 且令牌未写入 Keychain。建议先在模拟器/测试机注入 v2 JSON 验证 read-back 成功，再考虑启用真实数据。
2. **Accessibility 仅新增时设置**：`SecItemAdd` 带 `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`，但 `SecItemUpdate` 不更新 accessibility。需确认从旧版本（已有 Keychain item）升级后仍为 `AfterFirstUnlockThisDeviceOnly`、不同步 iCloud Keychain，且锁屏后后台同步能否读取；如果确认旧 item 不可用需在 Xcode 中做一次删除重建路径验证。
3. **Access Group / 签名差异**：未配置 `kSecAttrAccessGroup`，仓库内也无 `.entitlements` 文件；`com.rock339.yice.tokens` 是硬编码 service。需确认 iOS 真机、macOS 签名（sandbox 与非 sandbox、是否启用 Data Protection keychain）下读写均成功且不弹系统钥匙串授权框；如后续复用旧产品 Keychain item，需对齐 Team ID/access group。
4. **Documentation 漂移待改**：`Sources/YiceSync/APIContract.swift` 注释仍写 Keychain service `com.rock339.yice.session`，实际实现使用 `com.rock339.yice.tokens`；`SettingsView.swift` 仍写“正式版令牌应存 Keychain”、`IOSRootView/SettingsView` 关于页写“v0.4 骨架”“服务端导出接口落地后即可下载”（服务端均已实现），需在 Xcode 迭代时统一文案与版本号（程序版本现为 `0.4.0`）。
5. **登出/清除路径**：确认 `save` 传空串/`nil` 时 `SecItemDelete` 清掉 session/api/csrf 三项，且 `Auth` 失败（401/403）时不会残留旧 token 导致死循环。

## 3. FileProtection / 本地数据保护验证清单（需真机）

实现位置：`Sources/YiceStore/LocalStore.swift`（`persist()` / `applyDataProtection`）、`Sources/YiceStore/AttachmentStore.swift`（`persistIndex()` / `applyDataProtection`）。

1. **模拟器不执行 Data Protection**：两处都把文件和目录设为 `FileProtectionType.complete`（`try?` 静默吞错）。必须在带密码的真机验证：设备锁屏后后台同步/通知/扩展（若后续添加）读本地库会失败；确认是否需要在锁屏时访问（若需要应评估 `completeUntilFirstUserAuthentication` 的取舍）。
2. **属性是否落地到已有文件/目录**：`persist()` 每次写文件后设置文件与目录属性，但历史文件在未再次写入前可能仍是旧保护级别；需在真机用 Xcode 查看文件保护属性，并验证首次创建目录、原子替换（`.atomic` 生成的临时文件）后的最终文件属性。
3. **持久化失败与损坏恢复**：`LocalStore.loadIfNeeded()` 遇到损坏 JSON 会静默改名为 `store.corrupt-<ts>.json` 并以空状态继续（无 UI 提示）；`AttachmentStore.persistIndex()` 写失败被吞掉仅注释“下次重试”。需在 Xcode 验证磁盘满/权限错误/损坏场景的用户提示与数据恢复路径。
4. **照片附件**：`AttachmentStore` 只做 `mediaType` 前缀校验，未对齐服务端 PNG/JPEG/WebP + 10 MiB + 像素上限（`MaxAttachmentPixels=25,000,000`）；真机验证 HEIC/GIF 被拒绝或上传 400 时的错误回显与 `NSPhotoLibraryUsageDescription` 权限弹窗（Info.plist 已配置）。
5. **本地库规模**：每次写入全量 JSON 编码（prettyPrinted+sortedKeys）并在 actor 上阻塞；真机/大库（1000+ 条目）验证卡顿与后台恢复。

## 4. 其它必须在 Xcode / 真机确认的项

- **网络与 ATS**：两处 `Info.plist` 均未配置 `NSAppTransportSecurity`；自定义服务器为 `http://`（局域网/自建）时 iOS 会被 ATS 拦截，需确认生产仅用 HTTPS，或按需增加作用域最小的 ATS 例外/本地网络权限；macOS 若开启 App Sandbox 还需 `com.apple.security.network.client` entitlement（当前仓库无 entitlements 文件）。
- **Bundle / 签名配置**：`Info.plist` 使用 `$(PRODUCT_BUNDLE_IDENTIFIER)`、`CFBundleShortVersionString=0.4.0`；仓库无 `.xcodeproj`/签名配置/App Group entitlement，`APIContract.swift` 提到的 `com.rock339.yice`、`group.com.rock339.yice` 需与 Developer 账号对齐并补齐（如启用）。
- **macOS 快速输入全局热键**：`MacQuickInputPanel.swift` 使用 Carbon `RegisterEventHotKey`（未申请辅助功能权限）；需在签名后的 macOS App 验证热键注册成功、冲突处理、菜单栏常驻与多窗口（主窗/日历/账本/快速输入）焦点切换。
- **UI 三态/可访问性**：`YiceUI` 无自动化测试；需在 Xcode Preview/真机逐页确认空/加载/错误三态、键盘导航与焦点、44pt 命中区、`--ds-*` 令牌与 `tabular-nums`（静态审查问题见 `docs/optimization-audit.md` 第 4.5 节）。
- **与服务端契约回归**：服务端错误码本批新增 `validation_failed`（`details.field`）并统一 500/502/503 文案；客户端 `YiceAPIClient` 的业务错误映射需在 Xcode 中对着新错误体重跑 `SyncTests` 与真机联调（特别是 400 校验错误、409 冲突、503 重试语义）。
