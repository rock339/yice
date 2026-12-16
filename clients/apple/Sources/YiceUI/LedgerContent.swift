import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// 账本页内容：本月概览 + 流水 + 统计 + 订阅入口。
/// iOS 账本 Tab、macOS 账本独立窗口共用。
public struct LedgerContent: View {
    @ObservedObject public var model: AppModel
    public var onSelectEntry: (Entry) -> Void
    public var showsPageTitle: Bool

    @State private var month: MonthKey
    @State private var draftEntry: Entry?

    public init(model: AppModel, showsPageTitle: Bool = true, onSelectEntry: @escaping (Entry) -> Void) {
        self.model = model
        self.showsPageTitle = showsPageTitle
        self.onSelectEntry = onSelectEntry
        let now = Date()
        _month = State(initialValue: MonthKey(date: now, calendar: model.calendar))
    }

    private var summary: LedgerMonthSummary {
        LedgerProjection.monthSummary(entries: model.entries, month: month, calendar: model.calendar)
    }

    private var transactions: [Entry] {
        LedgerProjection.monthTransactions(entries: model.entries, month: month, calendar: model.calendar)
    }

    private var groups: [FlowGroup] {
        TimelineProjection.groupedByDay(entries: transactions, descendingDays: true, calendar: model.calendar)
    }

    private var stats: [CategoryStat] {
        LedgerProjection.categoryStats(entries: model.entries, month: month, kind: .expense, calendar: model.calendar)
    }

    private var subscriptions: [Entry] {
        LedgerProjection.allSubscriptions(entries: model.entries)
    }

    private var upcoming: [UpcomingSubscription] {
        LedgerProjection.upcomingSubscriptions(entries: model.entries, withinDays: 60, calendar: model.calendar)
    }

    private var monthlySubscriptionTotal: Int64 {
        subscriptions.reduce(Int64(0)) { partial, entry in
            guard case .subscription(let payload) = entry.payload, payload.status == .active else { return partial }
            return partial + LedgerProjection.monthlyEquivalentMinor(for: payload)
        }
    }

    public var body: some View {
        OverviewPage(
            title: showsPageTitle ? "账本" : "",
            subtitle: DateText.monthTitle(month) + " · 金额单位为分存储、按格式化展示",
            cards: [
                SummaryCard(
                    label: "本月收入",
                    value: MoneyText.format(minor: summary.incomeMinor, currencyCode: summary.currencyCode),
                    tone: DS.ColorToken.success
                ),
                SummaryCard(
                    label: "本月支出",
                    value: MoneyText.format(minor: summary.expenseMinor, currencyCode: summary.currencyCode),
                    tone: DS.ColorToken.textPrimary
                ),
                SummaryCard(
                    label: "本月结余",
                    value: MoneyText.format(minor: summary.netMinor, currencyCode: summary.currencyCode, signed: true),
                    caption: "\(summary.transactionCount) 笔",
                    tone: summary.netMinor >= 0 ? DS.ColorToken.success : DS.ColorToken.danger
                ),
            ]
        ) {
            monthBar
            transactionsSection
            statsSection
            subscriptionsSection
        }
        .sheet(item: $draftEntry) { entry in
            TypeEditorHost(entry: entry, model: model)
        }
    }

    private var monthBar: some View {
        HStack(spacing: DS.Space.s2) {
            Button {
                month = month.adding(months: -1)
            } label: {
                Image(systemName: "chevron.left")
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
            }
            .buttonStyle(.plain)
            .foregroundStyle(DS.ColorToken.textPrimary)
            .accessibilityLabel("上个月")

            Text(DateText.monthTitle(month))
                .font(DS.Font.subtitle)
                .foregroundStyle(DS.ColorToken.textPrimary)

            Button {
                month = month.adding(months: 1)
            } label: {
                Image(systemName: "chevron.right")
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
            }
            .buttonStyle(.plain)
            .foregroundStyle(DS.ColorToken.textPrimary)
            .accessibilityLabel("下个月")

            if month != MonthKey(date: Date(), calendar: model.calendar) {
                Button("回到本月") {
                    month = MonthKey(date: Date(), calendar: model.calendar)
                }
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.accent)
                .frame(minHeight: DS.Hit.min)
            }
            Spacer(minLength: 0)
            Button {
                draftEntry = model.makeDraftEntry(kind: .ledger)
            } label: {
                Label("记一笔", systemImage: "plus")
                    .font(DS.Font.bodyMedium)
                    .foregroundStyle(DS.ColorToken.onAccent)
                    .padding(.horizontal, DS.Space.s3)
                    .frame(minHeight: DS.Hit.min)
                    .background(DS.ColorToken.accent)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
            }
            .buttonStyle(.plain)
        }
    }

    private var transactionsSection: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            SectionHeader(title: "流水", count: transactions.count)
            if groups.isEmpty {
                YiceCard {
                    EmptyStateView(symbol: "yensign.circle", title: "本月还没有账目", message: "用顶部快速输入「午饭 35元」或点「记一笔」。")
                }
            } else {
                FlowSectionsView(
                    groups: groups,
                    onSelect: onSelectEntry,
                    onToggleComplete: nil
                )
            }
        }
    }

    private var statsSection: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            SectionHeader(title: "支出统计", count: stats.count)
            YiceCard {
                if stats.isEmpty {
                    Text("本月暂无支出可统计")
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.textMuted)
                } else {
                    VStack(alignment: .leading, spacing: DS.Space.s3) {
                        ForEach(stats) { stat in
                            VStack(alignment: .leading, spacing: DS.Space.s1) {
                                HStack(alignment: .firstTextBaseline) {
                                    Text(stat.name)
                                        .font(DS.Font.body)
                                        .foregroundStyle(DS.ColorToken.textPrimary)
                                    Text("\(stat.count) 笔")
                                        .font(DS.Font.caption)
                                        .foregroundStyle(DS.ColorToken.textMuted)
                                    Spacer()
                                    Text(MoneyText.format(minor: stat.amountMinor, currencyCode: summary.currencyCode))
                                        .font(DS.Font.number(14, weight: .semibold))
                                        .foregroundStyle(DS.ColorToken.textPrimary)
                                    Text(String(format: "%.0f%%", stat.share * 100))
                                        .font(DS.Font.number(12))
                                        .foregroundStyle(DS.ColorToken.textSecondary)
                                        .frame(width: 44, alignment: .trailing)
                                }
                                GeometryReader { geometry in
                                    ZStack(alignment: .leading) {
                                        RoundedRectangle(cornerRadius: 2)
                                            .fill(DS.ColorToken.surfaceSubtle)
                                        RoundedRectangle(cornerRadius: 2)
                                            .fill(DS.ColorToken.accent)
                                            .frame(width: max(2, geometry.size.width * CGFloat(stat.share)))
                                    }
                                }
                                .frame(height: 8)
                            }
                        }
                    }
                }
            }
        }
    }

    private var subscriptionsSection: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            SectionHeader(title: "订阅", count: subscriptions.count)
            YiceCard {
                VStack(alignment: .leading, spacing: DS.Space.s3) {
                    HStack {
                        Text("月均订阅支出")
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textSecondary)
                        Spacer()
                        Text(MoneyText.format(minor: monthlySubscriptionTotal, currencyCode: summary.currencyCode))
                            .font(DS.Font.number(16, weight: .semibold))
                            .foregroundStyle(DS.ColorToken.textPrimary)
                    }
                    if subscriptions.isEmpty {
                        Text("还没有订阅。可用快速输入「订阅 云会员 28元 每月」。")
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textMuted)
                    } else {
                        if !upcoming.isEmpty {
                            VStack(alignment: .leading, spacing: DS.Space.s1) {
                                Text("60 天内到期")
                                    .font(DS.Font.caption)
                                    .foregroundStyle(DS.ColorToken.textMuted)
                                ForEach(upcoming) { item in
                                    Button {
                                        onSelectEntry(item.entry)
                                    } label: {
                                        HStack(spacing: DS.Space.s2) {
                                            Image(systemName: "arrow.triangle.2.circlepath")
                                                .font(.system(size: 12))
                                                .foregroundStyle(DS.ColorToken.danger)
                                            Text(item.entry.title)
                                                .font(DS.Font.body)
                                                .foregroundStyle(DS.ColorToken.textPrimary)
                                            Spacer()
                                            Text(item.daysUntil == 0 ? "今天到期" : "\(item.daysUntil) 天后")
                                                .font(DS.Font.number(12))
                                                .foregroundStyle(item.daysUntil <= 3 ? DS.ColorToken.danger : DS.ColorToken.textSecondary)
                                            Text(MoneyText.format(minor: item.monthlyEquivalentMinor, currencyCode: item.entry.currencyCode ?? "CNY") + "/月")
                                                .font(DS.Font.number(12))
                                                .foregroundStyle(DS.ColorToken.textSecondary)
                                        }
                                        .frame(minHeight: DS.Hit.min)
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                            Rectangle()
                                .fill(DS.ColorToken.border)
                                .frame(height: DS.Layout.hairline)
                        }
                        VStack(spacing: 0) {
                            ForEach(subscriptions) { entry in
                                FlowRowView(
                                    entry: entry,
                                    onSelect: { onSelectEntry(entry) }
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
