#if os(iOS)
import SwiftUI
import YiceUI

/// iOS 薄 App 壳：只负责装配 AppModel 与根视图；页面、投影、同步均在 YiceKit 内。
@main
@MainActor
struct YiceIOSApp: App {
    @StateObject private var model = AppModel.live()

    var body: some Scene {
        WindowGroup {
            IOSRootView(model: model)
                .environmentObject(model)
        }
    }
}
#endif
