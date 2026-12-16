import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// 全局搜索（iOS 搜索页 / macOS Cmd+K 面板共用）：
/// 关键词 + 类型筛选 + 标签筛选，结果标题与摘要带高亮片段。
public struct SearchScreen: View {
    @ObservedObject public var model: AppModel
    public var onSelect: (Entry) -> Void
    public var onClose: (() -> Void)?

    @State private var query = ""
    @State private var selectedKinds: Set<EntryKind> = []
    @State private var selectedTags: Set<String> = []

    public init(model: AppModel, onSelect: @escaping (Entry) -> Void, onClose: (() -> Void)? = nil) {
        self.model = model
        self.onSelect = onSelect
        self.onClose = onClose
    }

    private var filter: SearchFilter {
        SearchFilter(query: query, kinds: selectedKinds, tags: selectedTags)
    }

    private var results: [SearchResult] {
        SearchProjection.search(entries: model.entries, filter: filter)
    }

    private var tagSummary: [(tag: String, count: Int)] {
        TimelineProjection.tagSummary(entries: model.entries)
    }

    public var body: some View {
        VStack(spacing: 0) {
            searchHeader
            filterBar
            Divider().overlay(DS.ColorToken.border)
            if filter.isEmpty {
                EmptyStateView(
                    symbol: "magnifyingglass",
                    title: "搜索一册",
                    message: "按标题、正文、商户、标签搜索；可按类型和标签筛选。"
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(DS.ColorToken.bgBase)
            } else if results.isEmpty {
                EmptyStateView(symbol: "tray", title: "没有匹配的结果", message: "换个关键词或清除筛选条件。")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(DS.ColorToken.bgBase)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(results) { result in
                            SearchResultRow(result: result) {
                                onSelect(result.entry)
                            }
                            Rectangle()
                                .fill(DS.ColorToken.border)
                                .frame(height: DS.Layout.hairline)
                                .padding(.leading, DS.Space.s4)
                        }
                    }
                    .background(DS.ColorToken.surface)
                }
                .background(DS.ColorToken.bgBase)
            }
        }
        .background(DS.ColorToken.bgBase)
        .navigationTitle("搜索")
    }

    private var searchHeader: some View {
        HStack(spacing: DS.Space.s2) {
            Image(systemName: "magnifyingglass")
                .foregroundStyle(DS.ColorToken.textMuted)
                .frame(width: DS.Hit.icon, height: DS.Hit.icon)
            TextField("搜索待办、备忘、日程、账目、订阅", text: $query)
                .textFieldStyle(.plain)
                .font(DS.Font.body)
                .frame(minHeight: DS.Hit.min)
            if !query.isEmpty {
                Button {
                    query = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundStyle(DS.ColorToken.textMuted)
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("清空搜索")
            }
            if let onClose {
                Button("关闭", action: onClose)
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .frame(minHeight: DS.Hit.min)
            }
        }
        .padding(.horizontal, DS.Layout.pagePadding)
        .padding(.vertical, DS.Space.s2)
        .background(DS.ColorToken.surface)
    }

    private var filterBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: DS.Space.s2) {
                ForEach(EntryKind.allCases, id: \.self) { kind in
                    FilterChip(
                        title: kind.displayName,
                        symbol: kind.symbolName,
                        isOn: selectedKinds.contains(kind)
                    ) {
                        toggleKind(kind)
                    }
                }
                if !selectedKinds.isEmpty || !selectedTags.isEmpty {
                    Button("清除筛选") {
                        selectedKinds.removeAll()
                        selectedTags.removeAll()
                    }
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.accent)
                    .frame(minHeight: DS.Hit.min)
                }
                if !tagSummary.isEmpty {
                    Rectangle()
                        .fill(DS.ColorToken.border)
                        .frame(width: 1, height: 24)
                    ForEach(Array(tagSummary.prefix(12).enumerated()), id: \.offset) { _, item in
                        FilterChip(
                            title: "#\(item.tag)",
                            symbol: nil,
                            isOn: selectedTags.contains(item.tag)
                        ) {
                            toggleTag(item.tag)
                        }
                    }
                }
            }
            .padding(.horizontal, DS.Layout.pagePadding)
            .padding(.vertical, DS.Space.s1)
        }
        .background(DS.ColorToken.surface)
    }

    private func toggleKind(_ kind: EntryKind) {
        if selectedKinds.contains(kind) {
            selectedKinds.remove(kind)
        } else {
            selectedKinds.insert(kind)
        }
    }

    private func toggleTag(_ tag: String) {
        if selectedTags.contains(tag) {
            selectedTags.remove(tag)
        } else {
            selectedTags.insert(tag)
        }
    }
}

struct FilterChip: View {
    let title: String
    let symbol: String?
    let isOn: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                if let symbol {
                    Image(systemName: symbol)
                        .font(.system(size: 11, weight: .medium))
                }
                Text(title)
                    .font(DS.Font.caption)
            }
            .foregroundStyle(isOn ? DS.ColorToken.onAccent : DS.ColorToken.textSecondary)
            .padding(.horizontal, DS.Space.s3)
            .frame(minHeight: DS.Hit.min)
            .background(isOn ? DS.ColorToken.accent : DS.ColorToken.surfaceSubtle)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous)
                    .stroke(isOn ? DS.ColorToken.accent : DS.ColorToken.border, lineWidth: DS.Layout.hairline)
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title)\(isOn ? "已选中" : "")")
    }
}

struct SearchResultRow: View {
    let result: SearchResult
    let onTap: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: DS.Space.s3) {
            ZStack {
                RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                    .fill(result.entry.kind.tokenSoftColor)
                Image(systemName: result.entry.kind.symbolName)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(result.entry.kind.tokenColor)
            }
            .frame(width: 32, height: 32)
            VStack(alignment: .leading, spacing: 3) {
                HighlightedText(
                    segments: result.titleSegments,
                    font: DS.Font.bodyMedium,
                    lineLimit: 1
                )
                if !result.snippetSegments.isEmpty {
                    HighlightedText(
                        segments: result.snippetSegments,
                        font: DS.Font.caption,
                        baseColor: DS.ColorToken.textSecondary,
                        lineLimit: 2
                    )
                }
                HStack(spacing: DS.Space.s2) {
                    TypeBadge(kind: result.entry.kind)
                    if let date = result.entry.timelineDate {
                        Text(DateText.dayAndTime(date, hasTime: !result.entry.isAllDay))
                            .font(DS.Font.number(11))
                            .foregroundStyle(DS.ColorToken.textMuted)
                    }
                    if !result.entry.tags.isEmpty {
                        Text(result.entry.tags.map { "#" + $0 }.joined(separator: " "))
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .lineLimit(1)
                    }
                }
            }
            Spacer(minLength: DS.Space.s2)
            if let amount = result.entry.amountMinor {
                Text(MoneyText.format(minor: amount, currencyCode: result.entry.currencyCode ?? "CNY"))
                    .font(DS.Font.number(14, weight: .semibold))
                    .foregroundStyle(DS.ColorToken.textPrimary)
            }
        }
        .padding(.horizontal, DS.Layout.pagePadding)
        .padding(.vertical, DS.Space.s3)
        .frame(minHeight: DS.Hit.rowMin, alignment: .topLeading)
        .contentShape(Rectangle())
        .onTapGesture(perform: onTap)
    }
}

#if os(iOS)
/// iOS 顶部放大镜进入的搜索浮层容器。
public struct SearchSheetContainer: View {
    @ObservedObject public var model: AppModel
    public let onSelect: (Entry) -> Void
    public let onClose: () -> Void

    public init(model: AppModel, onSelect: @escaping (Entry) -> Void, onClose: @escaping () -> Void) {
        self.model = model
        self.onSelect = onSelect
        self.onClose = onClose
    }

    public var body: some View {
        NavigationStack {
            SearchScreen(model: model, onSelect: onSelect, onClose: onClose)
        }
    }
}
#endif
