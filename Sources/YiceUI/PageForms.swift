import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

// MARK: - 形态一：流（日分组时间轴 / 列表）

/// 可滚动日分组流。iOS 记录/今日/搜索与 macOS 中间列表共用。
public struct FlowListView: View {
    public let groups: [FlowGroup]
    public var selectedIDs: Set<String> = []
    public var showsSelection: Bool = false
    public var emptySymbol: String = "tray"
    public var emptyTitle: String = "暂无内容"
    public var emptyMessage: String?
    public var onSelect: (Entry) -> Void
    public var onToggleComplete: ((Entry) -> Void)?

    public init(
        groups: [FlowGroup],
        selectedIDs: Set<String> = [],
        showsSelection: Bool = false,
        emptySymbol: String = "tray",
        emptyTitle: String = "暂无内容",
        emptyMessage: String? = nil,
        onSelect: @escaping (Entry) -> Void,
        onToggleComplete: ((Entry) -> Void)? = nil
    ) {
        self.groups = groups
        self.selectedIDs = selectedIDs
        self.showsSelection = showsSelection
        self.emptySymbol = emptySymbol
        self.emptyTitle = emptyTitle
        self.emptyMessage = emptyMessage
        self.onSelect = onSelect
        self.onToggleComplete = onToggleComplete
    }

    public var body: some View {
        if groups.isEmpty {
            ScrollView {
                EmptyStateView(symbol: emptySymbol, title: emptyTitle, message: emptyMessage)
                    .padding(.top, DS.Space.s12)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(DS.ColorToken.bgBase)
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: DS.Space.s3, pinnedViews: [.sectionHeaders]) {
                    ForEach(groups) { group in
                        Section {
                            FlowGroupCard(
                                group: group,
                                selectedIDs: selectedIDs,
                                showsSelection: showsSelection,
                                onSelect: onSelect,
                                onToggleComplete: onToggleComplete
                            )
                        } header: {
                            FlowDayHeader(group: group)
                        }
                    }
                }
                .padding(.horizontal, DS.Layout.pagePadding)
                .padding(.bottom, DS.Space.s8)
            }
            .background(DS.ColorToken.bgBase)
        }
    }
}

/// 不滚动的分组列表，用于已在外层 ScrollView 的页面（今日 / 账本 / 独立窗口）。
public struct FlowSectionsView: View {
    public let groups: [FlowGroup]
    public var selectedIDs: Set<String> = []
    public var showsSelection: Bool = false
    public var onSelect: (Entry) -> Void
    public var onToggleComplete: ((Entry) -> Void)?

    public init(
        groups: [FlowGroup],
        selectedIDs: Set<String> = [],
        showsSelection: Bool = false,
        onSelect: @escaping (Entry) -> Void,
        onToggleComplete: ((Entry) -> Void)? = nil
    ) {
        self.groups = groups
        self.selectedIDs = selectedIDs
        self.showsSelection = showsSelection
        self.onSelect = onSelect
        self.onToggleComplete = onToggleComplete
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s4) {
            ForEach(groups) { group in
                VStack(alignment: .leading, spacing: DS.Space.s2) {
                    FlowDayHeader(group: group)
                    FlowGroupCard(
                        group: group,
                        selectedIDs: selectedIDs,
                        showsSelection: showsSelection,
                        onSelect: onSelect,
                        onToggleComplete: onToggleComplete
                    )
                }
            }
        }
    }
}

public struct FlowDayHeader: View {
    public let group: FlowGroup

    public init(group: FlowGroup) {
        self.group = group
    }

    public var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: DS.Space.s2) {
            Text(group.title)
                .font(DS.Font.bodyMedium)
                .foregroundStyle(DS.ColorToken.textPrimary)
            if let subtitle = group.subtitle {
                Text(subtitle)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
            Spacer(minLength: 0)
            Text("\(group.entries.count)")
                .font(DS.Font.number(12))
                .foregroundStyle(DS.ColorToken.textMuted)
        }
        .padding(.vertical, 6)
        .padding(.horizontal, 2)
        .background(DS.ColorToken.bgBase)
    }
}

public struct FlowGroupCard: View {
    public let group: FlowGroup
    public var selectedIDs: Set<String> = []
    public var showsSelection: Bool = false
    public var onSelect: (Entry) -> Void
    public var onToggleComplete: ((Entry) -> Void)?

    public init(
        group: FlowGroup,
        selectedIDs: Set<String> = [],
        showsSelection: Bool = false,
        onSelect: @escaping (Entry) -> Void,
        onToggleComplete: ((Entry) -> Void)? = nil
    ) {
        self.group = group
        self.selectedIDs = selectedIDs
        self.showsSelection = showsSelection
        self.onSelect = onSelect
        self.onToggleComplete = onToggleComplete
    }

    public var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(group.entries.enumerated()), id: \.element.id) { index, entry in
                FlowRowView(
                    entry: entry,
                    showsSelection: showsSelection,
                    isSelected: selectedIDs.contains(entry.id),
                    onSelect: { onSelect(entry) },
                    onToggleComplete: onToggleComplete.map { handler in { handler(entry) } }
                )
                if index < group.entries.count - 1 {
                    Rectangle()
                        .fill(DS.ColorToken.border)
                        .frame(height: DS.Layout.hairline)
                        .padding(.leading, DS.Space.s3)
                }
            }
        }
        .background(DS.ColorToken.surface)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous)
                .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
        )
    }
}

/// 详情容器：按 ID 读取最新条目（编辑/同步后自动刷新）。
struct EntryDetailContainer: View {
    let entryID: String
    @ObservedObject var model: AppModel
    var onDeleted: (() -> Void)?

    var body: some View {
        if let entry = model.entry(id: entryID) {
            DetailPage(entry: entry, model: model, onDeleted: onDeleted)
        } else {
            EmptyStateView(symbol: "trash", title: "条目已删除", message: "可返回上一页。")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(DS.ColorToken.bgBase)
        }
    }
}

// MARK: - 形态二：概览

/// 标题 + 汇总卡片 + 自定义内容区。账本 Tab / 独立账本窗口共用。
public struct OverviewPage<Content: View>: View {
    public let title: String
    public var subtitle: String?
    public let cards: [SummaryCard]
    private let content: Content

    public init(
        title: String,
        subtitle: String? = nil,
        cards: [SummaryCard] = [],
        @ViewBuilder content: () -> Content
    ) {
        self.title = title
        self.subtitle = subtitle
        self.cards = cards
        self.content = content()
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DS.Space.s4) {
                if !title.isEmpty || subtitle != nil {
                    VStack(alignment: .leading, spacing: DS.Space.s1) {
                        if !title.isEmpty {
                            Text(title)
                                .font(DS.Font.title)
                                .foregroundStyle(DS.ColorToken.textPrimary)
                        }
                        if let subtitle {
                            Text(subtitle)
                                .font(DS.Font.caption)
                                .foregroundStyle(DS.ColorToken.textSecondary)
                        }
                    }
                }
                if !cards.isEmpty {
                    LazyVGrid(
                        columns: [GridItem(.flexible(), spacing: DS.Space.s2),
                                  GridItem(.flexible(), spacing: DS.Space.s2),
                                  GridItem(.flexible(), spacing: DS.Space.s2)],
                        spacing: DS.Space.s2
                    ) {
                        ForEach(Array(cards.enumerated()), id: \.offset) { _, card in
                            card
                        }
                    }
                }
                content
            }
            .padding(DS.Layout.pagePadding)
            .padding(.bottom, DS.Space.s8)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(DS.ColorToken.bgBase)
    }
}

// MARK: - 形态三：详情外壳（按类型注册 section）

public struct DetailPage: View {
    public let entry: Entry
    @ObservedObject public var model: AppModel
    public var onDeleted: (() -> Void)?
    @State private var editingEntry: Entry?
    @State private var confirmDelete = false

    public init(entry: Entry, model: AppModel, onDeleted: (() -> Void)? = nil) {
        self.entry = entry
        self.model = model
        self.onDeleted = onDeleted
    }

    public var body: some View {
        let registry = DetailSectionRegistry.shared
        let sections = registry.sections(for: entry.kind)
        ScrollView {
            VStack(alignment: .leading, spacing: DS.Space.s4) {
                header
                ForEach(sections) { section in
                    YiceCard {
                        VStack(alignment: .leading, spacing: DS.Space.s3) {
                            if let title = section.title {
                                Text(title)
                                    .font(DS.Font.bodyMedium)
                                    .foregroundStyle(DS.ColorToken.textSecondary)
                            }
                            section.content(DetailContext(entry: entry, model: model))
                        }
                    }
                }
                deleteButton
            }
            .padding(DS.Layout.pagePadding)
            .padding(.bottom, DS.Space.s8)
        }
        .background(DS.ColorToken.bgBase)
        .navigationTitle(entry.kind.displayName)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    editingEntry = entry
                } label: {
                    Label("编辑", systemImage: "square.and.pencil")
                        .frame(minWidth: DS.Hit.min, minHeight: DS.Hit.min)
                }
            }
        }
        .sheet(item: $editingEntry) { current in
            TypeEditorHost(entry: current, model: model)
        }
        .confirmationDialog("删除这条\(entry.kind.displayName)？", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("删除", role: .destructive) {
                Task {
                    await model.deleteEntry(id: entry.id)
                    onDeleted?()
                }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("可在提示条中单步撤销。")
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            HStack(spacing: DS.Space.s2) {
                TypeBadge(kind: entry.kind)
                if entry.isCompleted {
                    Text("已完成")
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.success)
                        .padding(.horizontal, DS.Space.s2)
                        .padding(.vertical, 2)
                        .background(DS.ColorToken.successSoft)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
                }
                if entry.isImportant {
                    Label("重要", systemImage: "star.fill")
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.warning)
                }
                Spacer(minLength: 0)
            }
            Text(entry.title.isEmpty ? "未命名\(entry.kind.displayName)" : entry.title)
                .font(DS.Font.title)
                .foregroundStyle(DS.ColorToken.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
            if !entry.subtitle.isEmpty {
                Text(entry.subtitle)
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textSecondary)
            }
        }
    }

    private var deleteButton: some View {
        Button(role: .destructive) {
            confirmDelete = true
        } label: {
            Label("删除这条\(entry.kind.displayName)", systemImage: "trash")
                .font(DS.Font.body)
                .frame(maxWidth: .infinity, minHeight: DS.Hit.min)
        }
        .buttonStyle(.plain)
        .foregroundStyle(DS.ColorToken.danger)
        .background(DS.ColorToken.dangerSoft)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
    }
}
