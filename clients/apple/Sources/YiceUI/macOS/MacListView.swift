#if os(macOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// macOS 三栏之中栏：按侧边栏选择渲染分组列表。
public struct MacListView: View {
    @ObservedObject public var model: AppModel
    public let selection: MacSidebarSelection?
    @Binding public var selectedEntryID: String?

    public init(model: AppModel, selection: MacSidebarSelection?, selectedEntryID: Binding<String?>) {
        self.model = model
        self.selection = selection
        self._selectedEntryID = selectedEntryID
    }

    private var data: MacListData {
        MacListProjection.make(selection: selection, entries: model.entries, calendar: model.calendar)
    }

    public var body: some View {
        let current = data
        VStack(alignment: .leading, spacing: 0) {
            header(current)
            if let summary = current.ledgerSummary {
                ledgerSummaryBar(summary)
            }
            if current.groups.isEmpty {
                EmptyStateView(
                    symbol: current.emptySymbol,
                    title: current.emptyTitle,
                    message: current.emptyMessage
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                FlowListView(
                    groups: current.groups,
                    selectedIDs: selectedEntryID.map { [$0] } ?? [],
                    showsSelection: false,
                    emptySymbol: current.emptySymbol,
                    emptyTitle: current.emptyTitle,
                    emptyMessage: current.emptyMessage,
                    onSelect: { entry in
                        selectedEntryID = entry.id
                    },
                    onToggleComplete: { entry in
                        Task { await model.toggleTodo(id: entry.id) }
                    }
                )
            }
        }
        .background(DS.ColorToken.bgBase)
        .frame(minWidth: DS.Layout.listWidth)
    }

    private func header(_ data: MacListData) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: DS.Space.s2) {
            Text(data.title)
                .font(DS.Font.subtitle)
                .foregroundStyle(DS.ColorToken.textPrimary)
            Text("\(data.groups.reduce(0) { $0 + $1.entries.count }) 条")
                .font(DS.Font.number(12))
                .foregroundStyle(DS.ColorToken.textMuted)
            Spacer()
            if let hint = data.hint {
                Text(hint)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
        }
        .padding(.horizontal, DS.Layout.pagePadding)
        .padding(.vertical, DS.Space.s3)
        .background(DS.ColorToken.surface)
    }

    private func ledgerSummaryBar(_ summary: LedgerMonthSummary) -> some View {
        HStack(spacing: DS.Space.s2) {
            summaryCell("收入", MoneyText.format(minor: summary.incomeMinor, currencyCode: summary.currencyCode), DS.ColorToken.success)
            summaryCell("支出", MoneyText.format(minor: summary.expenseMinor, currencyCode: summary.currencyCode), DS.ColorToken.textPrimary)
            summaryCell("结余", MoneyText.format(minor: summary.netMinor, currencyCode: summary.currencyCode, signed: true), summary.netMinor >= 0 ? DS.ColorToken.success : DS.ColorToken.danger)
        }
        .padding(.horizontal, DS.Layout.pagePadding)
        .padding(.vertical, DS.Space.s2)
        .background(DS.ColorToken.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(DS.ColorToken.border).frame(height: DS.Layout.hairline)
        }
    }

    private func summaryCell(_ label: String, _ value: String, _ tone: Color) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textSecondary)
            Text(value)
                .font(DS.Font.number(13, weight: .semibold))
                .foregroundStyle(tone)
                .lineLimit(1)
                .minimumScaleFactor(0.7)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// 中栏数据投影（把侧边栏选择映射为分组列表）。纯函数，便于测试。
struct MacListData {
    var title: String
    var hint: String?
    var groups: [FlowGroup]
    var emptySymbol: String
    var emptyTitle: String
    var emptyMessage: String?
    var ledgerSummary: LedgerMonthSummary?
}

enum MacListProjection {
    static func make(
        selection: MacSidebarSelection?,
        entries: [Entry],
        calendar: Calendar,
        now: Date = Date()
    ) -> MacListData {
        let active = entries.filter { $0.deletedAt == nil }
        switch selection {
        case .none:
            let today = TimelineProjection.today(entries: active, now: now, calendar: calendar)
            return todayData(today, calendar: calendar, now: now)
        case .some(.module(let module)):
            switch module {
            case .today:
                let today = TimelineProjection.today(entries: active, now: now, calendar: calendar)
                return todayData(today, calendar: calendar, now: now)
            case .records:
                return MacListData(
                    title: "全部记录",
                    hint: "按日倒序",
                    groups: TimelineProjection.groupedByDay(entries: active, descendingDays: true, calendar: calendar, now: now),
                    emptySymbol: "list.bullet.rectangle",
                    emptyTitle: "还没有记录",
                    emptyMessage: "用快速输入记一条。",
                    ledgerSummary: nil
                )
            case .calendar:
                let month = MonthKey(date: now, calendar: calendar)
                let monthEntries = active.filter { entry in
                    guard let date = entry.timelineDate else { return false }
                    return DayKey(date: date, calendar: calendar).monthKey == month
                }
                return MacListData(
                    title: DateText.monthTitle(month),
                    hint: "完整视图见独立日历窗口",
                    groups: TimelineProjection.groupedByDay(entries: monthEntries, descendingDays: true, calendar: calendar, now: now),
                    emptySymbol: "calendar",
                    emptyTitle: "本月没有条目",
                    emptyMessage: "按 ⌘K 搜索，或在独立日历窗口查看。",
                    ledgerSummary: nil
                )
            case .ledger:
                let month = MonthKey(date: now, calendar: calendar)
                let transactions = LedgerProjection.monthTransactions(entries: active, month: month, calendar: calendar)
                let groups = TimelineProjection.groupedByDay(entries: transactions, descendingDays: true, calendar: calendar, now: now)
                let summary = LedgerProjection.monthSummary(entries: active, month: month, calendar: calendar)
                return MacListData(
                    title: "账本 · " + DateText.monthTitle(month),
                    hint: "完整视图见独立账本窗口",
                    groups: groups,
                    emptySymbol: "yensign.circle",
                    emptyTitle: "本月还没有账目",
                    emptyMessage: "快速输入「午饭 35元」记一笔。",
                    ledgerSummary: summary
                )
            }
        case .some(.smart(let list)):
            let filtered = TimelineProjection.smartList(list, entries: active, now: now, calendar: calendar)
            return MacListData(
                title: list.displayName,
                hint: "智能列表",
                groups: TimelineProjection.groupedByDay(entries: filtered, calendar: calendar, now: now),
                emptySymbol: list.symbolName,
                emptyTitle: "「\(list.displayName)」为空",
                emptyMessage: nil,
                ledgerSummary: nil
            )
        case .some(.tag(let tag)):
            let filtered = active.filter { $0.tags.contains(tag) }
            return MacListData(
                title: "#\(tag)",
                hint: "标签",
                groups: TimelineProjection.groupedByDay(entries: filtered, descendingDays: true, calendar: calendar, now: now),
                emptySymbol: "number",
                emptyTitle: "该标签下没有条目",
                emptyMessage: nil,
                ledgerSummary: nil
            )
        }
    }

    private static func todayData(_ today: TodayProjection, calendar: Calendar, now: Date) -> MacListData {
        var groups: [FlowGroup] = []
        if !today.overdueTodos.isEmpty {
            groups.append(FlowGroup(id: "today-overdue", day: nil, title: "逾期", subtitle: "\(today.overdueTodos.count)", entries: today.overdueTodos))
        }
        if !today.todayTodos.isEmpty {
            groups.append(FlowGroup(id: "today-todos", day: nil, title: "今日待办", subtitle: "\(today.todayTodos.count)", entries: today.todayTodos))
        }
        if !today.todayEvents.isEmpty {
            groups.append(FlowGroup(id: "today-events", day: nil, title: "今日日程", subtitle: "\(today.todayEvents.count)", entries: today.todayEvents))
        }
        if !today.upcomingSubscriptions.isEmpty {
            groups.append(FlowGroup(id: "today-subs", day: nil, title: "订阅到期", subtitle: "\(today.upcomingSubscriptions.count)", entries: today.upcomingSubscriptions))
        }
        if !today.todayRecords.isEmpty {
            groups.append(FlowGroup(id: "today-records", day: nil, title: "今日记录", subtitle: "\(today.todayRecords.count)", entries: today.todayRecords))
        }
        return MacListData(
            title: "今日",
            hint: DateText.dayTitle(now, calendar: calendar),
            groups: groups,
            emptySymbol: "sun.max",
            emptyTitle: "今天还没有安排",
            emptyMessage: "按 ⌘K 搜索，或使用快速输入。",
            ledgerSummary: nil
        )
    }
}
#endif
