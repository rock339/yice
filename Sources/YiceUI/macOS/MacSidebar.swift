#if os(macOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

public enum MacModule: String, CaseIterable, Hashable, Identifiable {
    case today
    case records
    case calendar
    case ledger

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .today: return "今日"
        case .records: return "记录"
        case .calendar: return "日历"
        case .ledger: return "账本"
        }
    }

    public var symbolName: String {
        switch self {
        case .today: return "sun.max"
        case .records: return "list.bullet.rectangle"
        case .calendar: return "calendar"
        case .ledger: return "yensign.circle"
        }
    }
}

public enum MacSidebarSelection: Hashable {
    case module(MacModule)
    case smart(SmartList)
    case tag(String)
}

/// macOS 三栏之左栏：模块 + 智能列表 + 标签 + 独立窗口入口。
public struct MacSidebarView: View {
    @ObservedObject public var model: AppModel
    @Binding public var selection: MacSidebarSelection?
    @Environment(\.openWindow) private var openWindow

    public init(model: AppModel, selection: Binding<MacSidebarSelection?>) {
        self.model = model
        self._selection = selection
    }

    public var body: some View {
        List(selection: $selection) {
            Section("模块") {
                ForEach(MacModule.allCases) { module in
                    Label(module.title, systemImage: module.symbolName)
                        .tag(MacSidebarSelection.module(module))
                        .frame(minHeight: DS.Hit.min)
                }
            }

            Section("智能列表") {
                ForEach(SmartList.allCases, id: \.self) { list in
                    HStack {
                        Label(list.displayName, systemImage: list.symbolName)
                        Spacer()
                        let count = TimelineProjection.smartList(list, entries: model.entries, calendar: model.calendar).count
                        if count > 0 {
                            Text("\(count)")
                                .font(DS.Font.number(11))
                                .foregroundStyle(DS.ColorToken.textMuted)
                        }
                    }
                    .tag(MacSidebarSelection.smart(list))
                    .frame(minHeight: DS.Hit.min)
                }
            }

            let tagSummary = TimelineProjection.tagSummary(entries: model.entries)
            if !tagSummary.isEmpty {
                Section("标签") {
                    ForEach(Array(tagSummary.enumerated()), id: \.offset) { _, item in
                        HStack {
                            Image(systemName: "number")
                                .font(.system(size: 11))
                                .foregroundStyle(DS.ColorToken.textMuted)
                            Text(item.tag)
                            Spacer()
                            Text("\(item.count)")
                                .font(DS.Font.number(11))
                                .foregroundStyle(DS.ColorToken.textMuted)
                        }
                        .tag(MacSidebarSelection.tag(item.tag))
                        .frame(minHeight: DS.Hit.min)
                    }
                }
            }

            Section("独立窗口") {
                Button {
                    openWindow(id: "calendar")
                } label: {
                    Label("日历窗口", systemImage: "calendar")
                        .frame(minHeight: DS.Hit.min)
                }
                .buttonStyle(.plain)
                Button {
                    openWindow(id: "ledger")
                } label: {
                    Label("账本窗口", systemImage: "yensign.circle")
                        .frame(minHeight: DS.Hit.min)
                }
                .buttonStyle(.plain)
                Button {
                    openWindow(id: "quick-input")
                } label: {
                    Label("快速输入浮窗", systemImage: "plus.circle")
                        .frame(minHeight: DS.Hit.min)
                }
                .buttonStyle(.plain)
            }
        }
        .listStyle(.sidebar)
        .navigationTitle("一册")
        .frame(minWidth: DS.Layout.sidebarWidth)
    }
}
#endif
