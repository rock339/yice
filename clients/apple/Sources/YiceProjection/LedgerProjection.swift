import Foundation
import YiceDomain

public struct LedgerMonthSummary: Sendable, Equatable {
    public var month: MonthKey
    public var currencyCode: String
    public var incomeMinor: Int64
    public var expenseMinor: Int64
    public var netMinor: Int64
    public var transactionCount: Int

    public init(
        month: MonthKey,
        currencyCode: String = "CNY",
        incomeMinor: Int64 = 0,
        expenseMinor: Int64 = 0,
        transactionCount: Int = 0
    ) {
        self.month = month
        self.currencyCode = currencyCode
        self.incomeMinor = incomeMinor
        self.expenseMinor = expenseMinor
        self.netMinor = incomeMinor - expenseMinor
        self.transactionCount = transactionCount
    }
}

public struct CategoryStat: Identifiable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var amountMinor: Int64
    public var count: Int
    /// 0...1，UI 画纯色水平条；不画渐变。
    public var share: Double

    public init(id: String, name: String, amountMinor: Int64, count: Int, share: Double) {
        self.id = id
        self.name = name
        self.amountMinor = amountMinor
        self.count = count
        self.share = share
    }
}

public struct UpcomingSubscription: Identifiable, Hashable, Sendable {
    public var entry: Entry
    public var daysUntil: Int
    public var monthlyEquivalentMinor: Int64

    public var id: String { entry.id }

    public init(entry: Entry, daysUntil: Int, monthlyEquivalentMinor: Int64) {
        self.entry = entry
        self.daysUntil = daysUntil
        self.monthlyEquivalentMinor = monthlyEquivalentMinor
    }
}

/// 账本 Tab / macOS 账本独立窗口的纯函数投影。
public enum LedgerProjection {
    /// 本月概览：只统计 posted 的收入与支出，作废/待入账不计入合计。
    public static func monthSummary(
        entries: [Entry],
        month: MonthKey,
        calendar: Calendar = YiceCalendar.calendar
    ) -> LedgerMonthSummary {
        var income: Int64 = 0
        var expense: Int64 = 0
        var count = 0
        var currency = "CNY"
        for entry in entries where entry.deletedAt == nil {
            guard case .ledger(let payload) = entry.payload else { continue }
            guard payload.status == .posted else { continue }
            guard DayKey(date: payload.occurredOn, calendar: calendar).monthKey == month else { continue }
            switch payload.kind {
            case .income:
                income += payload.amountMinor
                count += 1
                currency = payload.currencyCode
            case .expense:
                expense += payload.amountMinor
                count += 1
                currency = payload.currencyCode
            case .transfer:
                continue
            }
        }
        return LedgerMonthSummary(
            month: month,
            currencyCode: currency,
            incomeMinor: income,
            expenseMinor: expense,
            transactionCount: count
        )
    }

    /// 本月流水（按发生日倒序，同日按更新时间倒序）。
    public static func monthTransactions(
        entries: [Entry],
        month: MonthKey,
        calendar: Calendar = YiceCalendar.calendar
    ) -> [Entry] {
        entries
            .filter { entry in
                guard entry.deletedAt == nil,
                      case .ledger(let payload) = entry.payload,
                      payload.status != .voided else { return false }
                return DayKey(date: payload.occurredOn, calendar: calendar).monthKey == month
            }
            .sorted { lhs, rhs in
                let l = lhs.timelineDate ?? .distantPast
                let r = rhs.timelineDate ?? .distantPast
                if l != r { return l > r }
                return lhs.updatedAt > rhs.updatedAt
            }
    }

    /// 按分类汇总（默认支出），按金额倒序。
    public static func categoryStats(
        entries: [Entry],
        month: MonthKey,
        kind: TransactionKind = .expense,
        calendar: Calendar = YiceCalendar.calendar
    ) -> [CategoryStat] {
        var totals: [String: (name: String, amount: Int64, count: Int)] = [:]
        var grandTotal: Int64 = 0
        for entry in entries where entry.deletedAt == nil {
            guard case .ledger(let payload) = entry.payload else { continue }
            guard payload.status == .posted, payload.kind == kind else { continue }
            guard DayKey(date: payload.occurredOn, calendar: calendar).monthKey == month else { continue }
            let key = payload.categoryID ?? payload.categoryName ?? "uncategorized"
            let name = payload.categoryName ?? (payload.categoryID == nil ? "未分类" : (payload.categoryID ?? "未分类"))
            var bucket = totals[key] ?? (name: name, amount: 0, count: 0)
            bucket.amount += payload.amountMinor
            bucket.count += 1
            totals[key] = bucket
            grandTotal += payload.amountMinor
        }
        return totals
            .map { key, value in
                CategoryStat(
                    id: key,
                    name: value.name,
                    amountMinor: value.amount,
                    count: value.count,
                    share: grandTotal > 0 ? Double(value.amount) / Double(grandTotal) : 0
                )
            }
            .sorted { lhs, rhs in
                if lhs.amountMinor != rhs.amountMinor { return lhs.amountMinor > rhs.amountMinor }
                return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
            }
    }

    /// 订阅月均折算（分）。按天/周/月/年折算到每月，仅用于概览排序展示，不替代服务端 `/subscriptions/summary` 的权威汇总。
    public static func monthlyEquivalentMinor(for payload: SubscriptionPayload) -> Int64 {
        let interval = max(1, payload.cycleInterval)
        let amount = payload.amountMinor
        switch payload.cycle {
        case .day: return amount * 30 / Int64(interval)
        case .week: return amount * 52 / 12 / Int64(interval)
        case .month: return amount / Int64(interval)
        case .year: return amount / 12 / Int64(interval)
        }
    }

    /// 即将到期订阅（默认未来 30 天内，含今天），按到期日升序。
    public static func upcomingSubscriptions(
        entries: [Entry],
        now: Date = Date(),
        withinDays: Int = 30,
        calendar: Calendar = YiceCalendar.calendar
    ) -> [UpcomingSubscription] {
        let today = DayKey(date: now, calendar: calendar)
        let horizon = today.adding(days: withinDays, calendar: calendar)
        var result: [UpcomingSubscription] = []
        for entry in entries where entry.deletedAt == nil {
            guard case .subscription(let payload) = entry.payload else { continue }
            guard payload.status == .active, let due = payload.nextDueDate else { continue }
            let dueDay = DayKey(date: due, calendar: calendar)
            guard dueDay >= today, dueDay <= horizon else { continue }
            let days = calendar.dateComponents(
                [.day],
                from: today.date(calendar: calendar),
                to: dueDay.date(calendar: calendar)
            ).day ?? 0
            result.append(UpcomingSubscription(
                entry: entry,
                daysUntil: max(0, days),
                monthlyEquivalentMinor: monthlyEquivalentMinor(for: payload)
            ))
        }
        return result.sorted { lhs, rhs in
            let l = lhs.entry.timelineDate ?? .distantFuture
            let r = rhs.entry.timelineDate ?? .distantFuture
            if l != r { return l < r }
            return lhs.entry.title.localizedStandardCompare(rhs.entry.title) == .orderedAscending
        }
    }

    /// 全部订阅（含已暂停），用于订阅入口列表。
    public static func allSubscriptions(entries: [Entry]) -> [Entry] {
        entries
            .filter { entry in
                guard entry.deletedAt == nil, case .subscription = entry.payload else { return false }
                return true
            }
            .sorted { lhs, rhs in
                let l = lhs.timelineDate ?? .distantFuture
                let r = rhs.timelineDate ?? .distantFuture
                if l != r { return l < r }
                return lhs.title.localizedStandardCompare(rhs.title) == .orderedAscending
            }
    }
}
