#if os(iOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceStore
import YiceProjection

/// iOS「记录」Tab：分段控件切换类型范围，下方是日分组时间轴；支持多选批量操作。
public struct RecordsView: View {
    @ObservedObject public var model: AppModel
    public var onAvatarTap: () -> Void

    @State private var scope: RecordScope = .all
    @State private var route: IOSEntryRoute?
    @State private var isSelecting = false
    @State private var selection: Set<String> = []
    @State private var showTagPrompt = false
    @State private var tagDraft = ""
    @State private var showSearch = false

    public init(model: AppModel, onAvatarTap: @escaping () -> Void) {
        self.model = model
        self.onAvatarTap = onAvatarTap
    }

    private var groups: [FlowGroup] {
        TimelineProjection.recordsFlow(
            entries: model.entries,
            kinds: scope.kinds,
            calendar: model.calendar
        )
    }

    public var body: some View {
        VStack(spacing: 0) {
            Picker("范围", selection: $scope) {
                ForEach(RecordScope.allCases, id: \.self) { item in
                    Text(item.title).tag(item)
                }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, DS.Layout.pagePadding)
            .padding(.vertical, DS.Space.s2)
            .background(DS.ColorToken.surface)

            FlowListView(
                groups: groups,
                selectedIDs: selection,
                showsSelection: isSelecting,
                emptySymbol: "list.bullet.rectangle",
                emptyTitle: scope.emptyTitle,
                emptyMessage: "用快速输入记一条，或在其他页新建。",
                onSelect: { entry in
                    if isSelecting {
                        toggleSelection(entry.id)
                    } else {
                        route = IOSEntryRoute(id: entry.id)
                    }
                },
                onToggleComplete: { entry in
                    Task { await model.toggleTodo(id: entry.id) }
                }
            )
        }
        .background(DS.ColorToken.bgBase)
        .navigationTitle("记录")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                AvatarButton(action: onAvatarTap)
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button {
                    showSearch = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .accessibilityLabel("全局搜索")
                Button(isSelecting ? "完成" : "选择") {
                    isSelecting.toggle()
                    if !isSelecting { selection.removeAll() }
                }
                .frame(minHeight: DS.Hit.min)
            }
        }
        .safeAreaInset(edge: .bottom) {
            if isSelecting {
                MultiSelectBar(
                    count: selection.count,
                    onComplete: { runBatch(.complete) },
                    onDelete: { runBatch(.delete) },
                    onToggleImportant: { runBatch(.setImportant(true)) },
                    onAddTag: { showTagPrompt = true },
                    onCancel: {
                        isSelecting = false
                        selection.removeAll()
                    }
                )
            }
        }
        .alert("批量添加标签", isPresented: $showTagPrompt) {
            TextField("标签名", text: $tagDraft)
            Button("添加") {
                let tag = tagDraft.trimmingCharacters(in: .whitespacesAndNewlines)
                tagDraft = ""
                guard !tag.isEmpty else { return }
                runBatch(.addTag(tag))
            }
            Button("取消", role: .cancel) {
                tagDraft = ""
            }
        }
        .navigationDestination(item: $route) { item in
            EntryDetailContainer(entryID: item.id, model: model, onDeleted: { route = nil })
        }
        .sheet(isPresented: $showSearch) {
            SearchSheetContainer(
                model: model,
                onSelect: { entry in
                    showSearch = false
                    route = IOSEntryRoute(id: entry.id)
                },
                onClose: { showSearch = false }
            )
        }
    }

    private func toggleSelection(_ id: String) {
        if selection.contains(id) {
            selection.remove(id)
        } else {
            selection.insert(id)
        }
    }

    private func runBatch(_ operation: BatchOperation) {
        let ids = Array(selection)
        guard !ids.isEmpty else { return }
        Task { @MainActor in
            await model.applyBatch(ids: ids, operation: operation)
            selection.removeAll()
            if case .delete = operation {
                isSelecting = false
            }
        }
    }
}

enum RecordScope: String, CaseIterable, Hashable {
    case all
    case todo
    case memo
    case event
    case ledger

    var title: String {
        switch self {
        case .all: return "全部"
        case .todo: return "待办"
        case .memo: return "备忘"
        case .event: return "日程"
        case .ledger: return "账务"
        }
    }

    var kinds: Set<EntryKind>? {
        switch self {
        case .all: return nil
        case .todo: return [.todo]
        case .memo: return [.memo]
        case .event: return [.event]
        case .ledger: return [.ledger, .subscription]
        }
    }

    var emptyTitle: String {
        switch self {
        case .all: return "还没有记录"
        case .todo: return "还没有待办"
        case .memo: return "还没有备忘"
        case .event: return "还没有日程"
        case .ledger: return "还没有账目"
        }
    }
}
#endif
