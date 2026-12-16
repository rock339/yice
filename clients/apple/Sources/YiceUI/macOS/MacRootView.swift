#if os(macOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// macOS 主窗口：三栏（侧边栏 | 中间列表 | 右侧详情）。
public struct MacRootView: View {
    @ObservedObject public var model: AppModel
    @State private var selection: MacSidebarSelection? = .module(.today)
    @State private var selectedEntryID: String?
    @State private var columnVisibility: NavigationSplitViewVisibility = .all
    @Environment(\.openWindow) private var openWindow

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        NavigationSplitView(columnVisibility: $columnVisibility) {
            MacSidebarView(model: model, selection: $selection)
                .navigationSplitViewColumnWidth(min: 220, ideal: DS.Layout.sidebarWidth, max: 280)
        } content: {
            MacListView(model: model, selection: selection, selectedEntryID: $selectedEntryID)
                .navigationSplitViewColumnWidth(min: 320, ideal: DS.Layout.listWidth, max: 460)
        } detail: {
            detailColumn
                .navigationSplitViewColumnWidth(min: 360, ideal: DS.Layout.detailWidth)
        }
        .navigationSplitViewStyle(.balanced)
        .frame(minWidth: 1020, minHeight: 640)
        .background(DS.ColorToken.bgBase)
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                Button {
                    QuickInputPanelController.shared.show()
                } label: {
                    Label("快速输入", systemImage: "plus.circle")
                        .frame(minHeight: DS.Hit.min)
                }
                .help("快速输入（全局快捷键 ⌥Space）")
                Button {
                    model.isSearchPresented = true
                } label: {
                    Label("搜索", systemImage: "magnifyingglass")
                        .frame(minHeight: DS.Hit.min)
                }
                .help("全局搜索（⌘K）")
                Button {
                    Task { await model.syncNow() }
                } label: {
                    Label(model.isSyncing ? "同步中" : "同步", systemImage: "arrow.triangle.2.circlepath")
                        .frame(minHeight: DS.Hit.min)
                }
                .disabled(model.isSyncing)
            }
        }
        .sheet(isPresented: $model.isSearchPresented) {
            MacSearchView(model: model, selectedEntryID: $selectedEntryID)
        }
        .overlay(alignment: .bottom) {
            if let undoLabel = model.undoLabel {
                UndoBannerView(
                    label: undoLabel,
                    onUndo: { Task { await model.undo() } },
                    onDismiss: { Task { await model.clearUndo() } }
                )
                .padding(.horizontal, DS.Space.s6)
                .padding(.bottom, DS.Space.s4)
            }
        }
        .task {
            QuickInputPanelController.shared.bind(model: model)
            GlobalHotKeyController.shared.registerDefault()
            await model.bootstrap()
        }
        .onChange(of: model.entries.map { $0.id }) { _, ids in
            if let selectedEntryID, !ids.contains(selectedEntryID) {
                self.selectedEntryID = nil
            }
        }
    }

    @ViewBuilder
    private var detailColumn: some View {
        if let selectedEntryID {
            EntryDetailContainer(
                entryID: selectedEntryID,
                model: model,
                onDeleted: { self.selectedEntryID = nil }
            )
            .id(selectedEntryID)
        } else {
            VStack(spacing: DS.Space.s3) {
                EmptyStateView(
                    symbol: "square.stack.3d.up",
                    title: "选择一条内容查看详情",
                    message: "详情页由通用外壳 + 按类型注册的 section 组成；⌘K 全局搜索，⌥Space 快速输入。"
                )
                HStack(spacing: DS.Space.s2) {
                    Button("打开日历窗口") {
                        openWindow(id: "calendar")
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(DS.ColorToken.accent)
                    .frame(minHeight: DS.Hit.min)
                    Button("打开账本窗口") {
                        openWindow(id: "ledger")
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(DS.ColorToken.accent)
                    .frame(minHeight: DS.Hit.min)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(DS.ColorToken.bgBase)
        }
    }
}

/// 搜索面板：Cmd+K 唤起，选中结果后写入主窗口的 selectedEntryID 并关闭。
public struct MacSearchView: View {
    @ObservedObject public var model: AppModel
    @Binding public var selectedEntryID: String?
    @Environment(\.dismiss) private var dismiss

    public init(model: AppModel, selectedEntryID: Binding<String?>) {
        self.model = model
        self._selectedEntryID = selectedEntryID
    }

    public var body: some View {
        SearchScreen(
            model: model,
            onSelect: { entry in
                selectedEntryID = entry.id
                model.isSearchPresented = false
                dismiss()
            },
            onClose: {
                model.isSearchPresented = false
                dismiss()
            }
        )
        .frame(minWidth: 640, minHeight: 540)
    }
}
#endif
