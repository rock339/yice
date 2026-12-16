#if os(macOS)
import SwiftUI
import AppKit
import Carbon.HIToolbox
import YiceDomain
import YiceProjection

/// 菜单栏 / Window 场景使用的快速输入窗口内容。
public struct QuickInputWindowView: View {
    @ObservedObject public var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        QuickInputCard(model: model, text: $text, onClose: { dismiss() })
            .frame(minWidth: 560, minHeight: 200)
            .onExitCommand { dismiss() }
    }
}

/// 浮窗内容：承载 QuickInputCard，⌘↩ 提交由 QuickInputBar 的 onSubmit 处理。
struct QuickInputPanelContent: View {
    @ObservedObject var model: AppModel
    @State private var text = ""
    let onClose: () -> Void

    var body: some View {
        QuickInputCard(model: model, text: $text, onClose: onClose)
            .onExitCommand(perform: onClose)
    }
}

/// 全局快捷键唤起的悬浮输入面板（NSPanel，非激活窗口、置顶、全空间可见）。
@MainActor
public final class QuickInputPanelController {
    public static let shared = QuickInputPanelController()
    private var panel: NSPanel?
    private weak var model: AppModel?

    private init() {}

    public func bind(model: AppModel) {
        self.model = model
    }

    public func toggle() {
        if let panel, panel.isVisible {
            hide()
        } else {
            show()
        }
    }

    public func show() {
        guard let model else { return }
        if panel == nil {
            createPanel(model: model)
        }
        panel?.center()
        panel?.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    public func hide() {
        panel?.orderOut(nil)
    }

    private func createPanel(model: AppModel) {
        let rect = NSRect(x: 0, y: 0, width: 620, height: 230)
        let panel = NSPanel(
            contentRect: rect,
            styleMask: [.titled, .closable, .nonactivatingPanel, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        panel.title = "快速输入"
        panel.titleVisibility = .hidden
        panel.titlebarAppearsTransparent = true
        panel.isMovableByWindowBackground = true
        panel.isFloatingPanel = true
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.isReleasedWhenClosed = false
        panel.standardWindowButton(.closeButton)?.isHidden = true
        panel.standardWindowButton(.miniaturizeButton)?.isHidden = true
        panel.standardWindowButton(.zoomButton)?.isHidden = true
        let root = QuickInputPanelContent(model: model, onClose: { [weak self] in
            self?.hide()
        })
        let host = NSHostingView(rootView: root)
        host.frame = rect
        host.autoresizingMask = [.width, .height]
        panel.contentView = host
        self.panel = panel
    }
}

/// 全局快捷键（默认 ⌥Space）。
/// 说明：使用 Carbon RegisterEventHotKey，需在 Xcode 真机上验证签名与冲突；
/// 未申请辅助功能权限，不依赖 NSEvent 全局监听。
@MainActor
public final class GlobalHotKeyController {
    public static let shared = GlobalHotKeyController()
    private var hotKeyRef: EventHotKeyRef?
    private var handlerRef: EventHandlerRef?
    private var registered = false
    private static let signature: OSType = 0x59494345 // 'YICE'

    private init() {}

    public func registerDefault() {
        guard !registered else { return }
        registered = true
        var eventType = EventTypeSpec(
            eventClass: OSType(kEventClassKeyboard),
            eventKind: UInt32(kEventHotKeyPressed)
        )
        let pointer = Unmanaged.passUnretained(self).toOpaque()
        InstallEventHandler(
            GetApplicationEventTarget(),
            { _, event, userData -> OSStatus in
                guard let event, let userData else { return noErr }
                var hotKeyID = EventHotKeyID()
                let status = GetEventParameter(
                    event,
                    EventParamName(kEventParamDirectObject),
                    EventParamType(typeEventHotKeyID),
                    nil,
                    MemoryLayout<EventHotKeyID>.size,
                    nil,
                    &hotKeyID
                )
                guard status == noErr else { return status }
                let controller = Unmanaged<GlobalHotKeyController>.fromOpaque(userData).takeUnretainedValue()
                DispatchQueue.main.async {
                    Task { @MainActor in
                        controller.handleHotKey()
                    }
                }
                return noErr
            },
            1,
            &eventType,
            pointer,
            &handlerRef
        )
        var hotKeyID = EventHotKeyID()
        hotKeyID.signature = Self.signature
        hotKeyID.id = 1
        RegisterEventHotKey(
            UInt32(kVK_Space),
            UInt32(optionKey),
            hotKeyID,
            GetApplicationEventTarget(),
            0,
            &hotKeyRef
        )
    }

    private func handleHotKey() {
        QuickInputPanelController.shared.toggle()
    }
}

/// 菜单栏常驻入口。
public struct MacMenuBarView: View {
    @ObservedObject public var model: AppModel
    @Environment(\.openWindow) private var openWindow

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        let today = TimelineProjection.today(entries: model.entries, calendar: model.calendar)
        VStack(alignment: .leading, spacing: 4) {
            Text("今日 \(today.todayTodos.count) 待办 · \(today.todayEvents.count) 日程 · \(today.overdueTodos.count) 逾期")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textSecondary)
            Divider()
            Button("快速输入…") {
                QuickInputPanelController.shared.show()
            }
            Button("打开主窗口") {
                openWindow(id: "main")
            }
            Button("日历窗口") {
                openWindow(id: "calendar")
            }
            Button("账本窗口") {
                openWindow(id: "ledger")
            }
            Divider()
            Button(model.isSyncing ? "同步中…" : "立即同步") {
                Task { await model.syncNow() }
            }
            .disabled(model.isSyncing)
            Divider()
            Button("退出一册") {
                NSApp.terminate(nil)
            }
        }
        .padding(8)
        .frame(minWidth: 220)
    }
}

/// 日历与账本的独立窗口。
public struct MacCalendarWindowView: View {
    @ObservedObject public var model: AppModel
    @State private var selectedEntryID: String?

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        HStack(spacing: 0) {
            CalendarContent(
                model: model,
                showsMonthTitle: true,
                onSelectEntry: { entry in selectedEntryID = entry.id }
            )
            .frame(minWidth: 560, maxWidth: .infinity)

            Rectangle()
                .fill(DS.ColorToken.border)
                .frame(width: DS.Layout.hairline)

            if let selectedEntryID, model.entry(id: selectedEntryID) != nil {
                NavigationStack {
                    EntryDetailContainer(
                        entryID: selectedEntryID,
                        model: model,
                        onDeleted: { self.selectedEntryID = nil }
                    )
                }
                .frame(minWidth: 340, idealWidth: DS.Layout.detailWidth, maxWidth: 460)
            } else {
                EmptyStateView(symbol: "calendar", title: "选择一天中的条目查看详情")
                    .frame(minWidth: 340, idealWidth: DS.Layout.detailWidth, maxWidth: 460)
                    .background(DS.ColorToken.bgBase)
            }
        }
        .frame(minWidth: 940, minHeight: 620)
        .background(DS.ColorToken.bgBase)
        .navigationTitle("日历")
    }
}

public struct MacLedgerWindowView: View {
    @ObservedObject public var model: AppModel
    @State private var selectedEntryID: String?

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        HStack(spacing: 0) {
            LedgerContent(
                model: model,
                showsPageTitle: true,
                onSelectEntry: { entry in selectedEntryID = entry.id }
            )
            .frame(minWidth: 620, maxWidth: .infinity)

            Rectangle()
                .fill(DS.ColorToken.border)
                .frame(width: DS.Layout.hairline)

            if let selectedEntryID, model.entry(id: selectedEntryID) != nil {
                NavigationStack {
                    EntryDetailContainer(
                        entryID: selectedEntryID,
                        model: model,
                        onDeleted: { self.selectedEntryID = nil }
                    )
                }
                .frame(minWidth: 340, idealWidth: DS.Layout.detailWidth, maxWidth: 460)
            } else {
                EmptyStateView(symbol: "yensign.circle", title: "选择一笔账目或订阅查看详情")
                    .frame(minWidth: 340, idealWidth: DS.Layout.detailWidth, maxWidth: 460)
                    .background(DS.ColorToken.bgBase)
            }
        }
        .frame(minWidth: 1040, minHeight: 680)
        .background(DS.ColorToken.bgBase)
        .navigationTitle("账本")
    }
}
#endif
