#if os(macOS)
import SwiftUI
import AppKit
import YiceUI

/// macOS 薄 App 壳：主窗口三栏、日历/账本独立窗口、快速输入浮窗、菜单栏常驻。
@main
@MainActor
struct YiceMacApp: App {
    @StateObject private var model = AppModel.live()

    var body: some Scene {
        WindowGroup(id: "main") {
            MacRootView(model: model)
                .environmentObject(model)
        }
        .defaultSize(width: 1180, height: 740)
        .commands {
            CommandGroup(replacing: .undoRedo) {
                Button("撤销上一步") {
                    Task { await model.undo() }
                }
                .keyboardShortcut("z", modifiers: .command)
                .disabled(model.undoLabel == nil)
            }
            CommandMenu("一册") {
                Button("全局搜索") {
                    model.isSearchPresented = true
                }
                .keyboardShortcut("k", modifiers: .command)

                Button("快速输入") {
                    QuickInputPanelController.shared.show()
                }
                .keyboardShortcut("n", modifiers: [.command, .shift])

                Button("立即同步") {
                    Task { await model.syncNow() }
                }
                .disabled(model.isSyncing)
            }
        }

        Window("日历", id: "calendar") {
            MacCalendarWindowView(model: model)
                .environmentObject(model)
        }
        .defaultSize(width: 960, height: 640)

        Window("账本", id: "ledger") {
            MacLedgerWindowView(model: model)
                .environmentObject(model)
        }
        .defaultSize(width: 1060, height: 700)

        Window("快速输入", id: "quick-input") {
            QuickInputWindowView(model: model)
                .environmentObject(model)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 600, height: 220)

        MenuBarExtra("一册", systemImage: "square.stack.3d.up") {
            MacMenuBarView(model: model)
                .environmentObject(model)
        }
        .menuBarExtraStyle(.menu)
    }
}
#endif
