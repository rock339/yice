// swift-tools-version: 5.9
// 一册 / yice —— 跨端聚合客户端。
// YiceKit 拆成五个可独立测试的模块：
//   YiceDomain     统一条目模型、日期工具、自然语言快速输入解析
//   YiceStore      本地持久化、单步撤销、多选批量、图片附件
//   YiceSync       按既有服务契约同步（todo / duebook），未落地聚合接口留边界
//   YiceProjection 时间轴 / 今日 / 日历 / 账本 / 搜索投影（纯函数）
//   YiceUI         设计常量、三种页面形态、详情 section 注册表、iOS 与 macOS 视图
// iOS / macOS 各自只是薄 App 壳（Apps/ 下），通过 @main 注入平台专属 Scene。

import PackageDescription

let package = Package(
    name: "YiceKit",
    defaultLocalization: "zh-Hans",
    platforms: [
        .iOS(.v17),
        .macOS(.v14),
    ],
    products: [
        .library(name: "YiceKit", targets: [
            "YiceDomain",
            "YiceStore",
            "YiceSync",
            "YiceProjection",
            "YiceUI",
        ]),
    ],
    targets: [
        .target(
            name: "YiceDomain",
            path: "Sources/YiceDomain"
        ),
        .target(
            name: "YiceStore",
            dependencies: ["YiceDomain"],
            path: "Sources/YiceStore"
        ),
        .target(
            name: "YiceSync",
            dependencies: ["YiceDomain", "YiceStore"],
            path: "Sources/YiceSync"
        ),
        .target(
            name: "YiceProjection",
            dependencies: ["YiceDomain"],
            path: "Sources/YiceProjection"
        ),
        .target(
            name: "YiceUI",
            dependencies: ["YiceDomain", "YiceStore", "YiceSync", "YiceProjection"],
            path: "Sources/YiceUI"
        ),
        .executableTarget(
            name: "YiceIOS",
            dependencies: ["YiceUI", "YiceDomain", "YiceStore", "YiceSync", "YiceProjection"],
            path: "Apps/iOS",
            exclude: ["Info.plist"]
        ),
        .executableTarget(
            name: "YiceMacOS",
            dependencies: ["YiceUI", "YiceDomain", "YiceStore", "YiceSync", "YiceProjection"],
            path: "Apps/macOS",
            exclude: ["Info.plist"]
        ),
        .testTarget(
            name: "YiceKitTests",
            dependencies: ["YiceDomain", "YiceStore", "YiceSync", "YiceProjection"],
            path: "Tests/YiceKitTests"
        ),
    ]
)
