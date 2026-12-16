import Foundation
import YiceDomain

/// 流页面（时间轴）/ 列表的分组。
public struct FlowGroup: Identifiable, Hashable, Sendable {
    public var id: String
    public var day: DayKey?
    public var title: String
    public var subtitle: String?
    public var entries: [Entry]

    public init(id: String, day: DayKey?, title: String, subtitle: String? = nil, entries: [Entry]) {
        self.id = id
        self.day = day
        self.title = title
        self.subtitle = subtitle
        self.entries = entries
    }
}

/// 今日页投影。
public struct TodayProjection: Sendable {
    public var date: DayKey
    public var overdueTodos: [Entry]
    public var todayTodos: [Entry]
    public var todayEvents: [Entry]
    public var upcomingSubscriptions: [Entry]
    public var todayRecords: [Entry]

    public init(
        date: DayKey,
        overdueTodos: [Entry],
        todayTodos: [Entry],
        todayEvents: [Entry],
        upcomingSubscriptions: [Entry],
        todayRecords: [Entry]
    ) {
        self.date = date
        self.overdueTodos = overdueTodos
        self.todayTodos = todayTodos
        self.todayEvents = todayEvents
        self.upcomingSubscriptions = upcomingSubscriptions
        self.todayRecords = todayRecords
    }

    public var isEmpty: Bool {
        overdueTodos.isEmpty && todayTodos.isEmpty && todayEvents.isEmpty
            && upcomingSubscriptions.isEmpty && todayRecords.isEmpty
    }

    public var totalCount: Int {
        overdueTodos.count + todayTodos.count + todayEvents.count
            + upcomingSubscriptions.count + todayRecords.count
    }
}

/// 时间轴 / 今日 / 智能列表的纯函数投影。
public enum TimelineProjection {
    // MARK: - 日分组时间轴

    public static func groupedByDay(
        entries: [Entry],
        descendingDays: Bool = false,
        calendar: Calendar = YiceCalendar.calendar,
        now: Date = Date()
    ) -> [FlowGroup] {
        let active = entries.filter { $0.deletedAt == nil && !isHiddenForFlow($0) }
        var buckets: [DayKey?: [Entry]] = [:]
        for entry in active {
            if let date = entry.timelineDate {
                buckets[DayKey(date: date, calendar: calendar), default: []].append(entry)
            } else {
                buckets[nil, default: []].append(entry)
            }
        }
        let keys: [DayKey?] = buckets.keys.sorted { lhs, rhs in
            switch (lhs, rhs) {
            case let (l?, r?):
                return descendingDays ? l > r : l < r
            case (nil, _): return false
            case (_, nil): return true
            }
        }
        return keys.map { key in
            let values = (buckets[key] ?? []).sorted { sortWithinDay($0, $1) }
            if let key {
                return FlowGroup(
                    id: key.isoString,
                    day: key,
                    title: DateText.dayTitle(key.date(calendar: calendar), calendar: calendar, today: now),
                    subtitle: DateText.weekdayName(key.date(calendar: calendar), calendar: calendar),
                    entries: values
                )
            }
            return FlowGroup(id: "unscheduled", day: nil, title: "未安排", subtitle: nil, entries: values)
        }
    }

    public static func sortWithinDay(_ lhs: Entry, _ rhs: Entry) -> Bool {
        if lhs.isCompleted != rhs.isCompleted {
            return !lhs.isCompleted
        }
        if lhs.isAllDay != rhs.isAllDay {
            return lhs.isAllDay
        }
        let lhsDate = lhs.timelineDate ?? .distantPast
        let rhsDate = rhs.timelineDate ?? .distantPast
        if lhsDate != rhsDate { return lhsDate < rhsDate }
        if lhs.isImportant != rhs.isImportant { return lhs.isImportant }
        return lhs.title.localizedStandardCompare(rhs.title) == .orderedAscending
    }

    /// 已完成待办在记录流中隐藏（可在「已完成」智能列表查看）；账本作废条目不进流。
    static func isHiddenForFlow(_ entry: Entry) -> Bool {
        if entry.kind == .todo && entry.isCompleted { return true }
        if case .ledger(let payload) = entry.payload, payload.status == .voided { return true }
        return false
    }

    /// 记录 Tab：按类型过滤后的日分组时间轴（日期倒序）。
    public static func recordsFlow(
        entries: [Entry],
        kinds: Set<EntryKind>? = nil,
        tag: String? = nil,
        calendar: Calendar = YiceCalendar.calendar,
        now: Date = Date()
    ) -> [FlowGroup] {
        let filtered = entries.filter { entry in
            if let kinds, !kinds.isEmpty, !kinds.contains(entry.kind) { return false }
            if let tag, !entry.tags.contains(tag) { return false }
            return true
        }
        return groupedByDay(entries: filtered, descendingDays: true, calendar: calendar, now: now)
    }

    // MARK: - 今日

    public static func today(
        entries: [Entry],
        now: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar,
        subscriptionHorizonDays: Int = 7
    ) -> TodayProjection {
        let todayKey = DayKey(date: now, calendar: calendar)
        let horizon = todayKey.adding(days: subscriptionHorizonDays, calendar: calendar)
        let active = entries.filter { $0.deletedAt == nil }

        var overdueTodos: [Entry] = []
        var todayTodos: [Entry] = []
        var todayEvents: [Entry] = []
        var subscriptions: [Entry] = []
        var records: [Entry] = []

        for entry in active {
            switch entry.kind {
            case .todo:
                guard !entry.isCompleted else { continue }
                guard let date = entry.timelineDate else { continue }
                let key = DayKey(date: date, calendar: calendar)
                if key < todayKey {
                    overdueTodos.append(entry)
                } else if key == todayKey {
                    todayTodos.append(entry)
                }
            case .event:
                guard overlaps(entry: entry, day: todayKey, calendar: calendar) else { continue }
                todayEvents.append(entry)
            case .subscription:
                guard case .subscription(let payload) = entry.payload, payload.status == .active else { continue }
                if let next = payload.nextDueDate {
                    let key = DayKey(date: next, calendar: calendar)
                    if key >= todayKey && key <= horizon {
                        subscriptions.append(entry)
                    }
                }
            case .memo:
                if let date = entry.timelineDate, DayKey(date: date, calendar: calendar) == todayKey {
                    records.append(entry)
                }
            case .ledger:
                if case .ledger(let payload) = entry.payload, payload.status == .voided { continue }
                if let date = entry.timelineDate, DayKey(date: date, calendar: calendar) == todayKey {
                    records.append(entry)
                }
            }
        }

        return TodayProjection(
            date: todayKey,
            overdueTodos: overdueTodos.sorted(by: todoSort),
            todayTodos: todayTodos.sorted(by: todoSort),
            todayEvents: todayEvents.sorted { ($0.timelineDate ?? .distantPast) < ($1.timelineDate ?? .distantPast) },
            upcomingSubscriptions: subscriptions.sorted { lhs, rhs in
                let l = lhs.timelineDate ?? .distantFuture
                let r = rhs.timelineDate ?? .distantFuture
                return l < r
            },
            todayRecords: records.sorted { ($0.timelineDate ?? .distantPast) > ($1.timelineDate ?? .distantPast) }
        )
    }

    private static func todoSort(_ lhs: Entry, _ rhs: Entry) -> Bool {
        if lhs.isImportant != rhs.isImportant { return lhs.isImportant }
        let l = lhs.timelineDate ?? .distantFuture
        let r = rhs.timelineDate ?? .distantFuture
        if l != r { return l < r }
        return lhs.createdAt < rhs.createdAt
    }

    // MARK: - 智能列表

    public static func smartList(
        _ list: SmartList,
        entries: [Entry],
        now: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar
    ) -> [Entry] {
        let todayKey = DayKey(date: now, calendar: calendar)
        let weekStart = startOfWeek(day: todayKey, calendar: calendar)
        let weekEnd = weekStart.adding(days: 6, calendar: calendar)
        let active = entries.filter { $0.deletedAt == nil }

        let filtered: [Entry]
        switch list {
        case .today:
            filtered = active.filter { entry in
                if entry.kind == .todo {
                    guard !entry.isCompleted, let date = entry.timelineDate else { return false }
                    return DayKey(date: date, calendar: calendar) == todayKey
                }
                if entry.kind == .event {
                    return overlaps(entry: entry, day: todayKey, calendar: calendar)
                }
                return false
            }
        case .overdue:
            filtered = active.filter { entry in
                guard entry.kind == .todo, !entry.isCompleted, let date = entry.timelineDate else { return false }
                return DayKey(date: date, calendar: calendar) < todayKey
            }
        case .important:
            filtered = active.filter { $0.isImportant && !($0.kind == .todo && $0.isCompleted) }
        case .inbox:
            filtered = active.filter { entry in
                if entry.kind == .todo { return !entry.isCompleted }
                return !isHiddenForFlow(entry)
            }
        case .thisWeek:
            filtered = active.filter { entry in
                guard let date = entry.timelineDate else { return false }
                let key = DayKey(date: date, calendar: calendar)
                return key >= weekStart && key <= weekEnd
            }
        case .completed:
            filtered = active.filter { $0.isCompleted }
        }
        return filtered.sorted { sortWithinDay($0, $1) }
    }

    static func startOfWeek(day: DayKey, calendar: Calendar) -> DayKey {
        let date = day.date(calendar: calendar)
        let weekday = calendar.component(.weekday, from: date) // 1=周日
        // 周一为一周起点：周一(2) -> 0，周日(1) -> 6
        let offset = weekday == 1 ? 6 : weekday - 2
        return day.adding(days: -offset, calendar: calendar)
    }

    static func overlaps(entry: Entry, day: DayKey, calendar: Calendar) -> Bool {
        guard let start = entry.timelineDate else { return false }
        let startKey = DayKey(date: start, calendar: calendar)
        let endKey = DayKey(date: entry.endDate ?? start, calendar: calendar)
        return day >= startKey && day <= max(startKey, endKey)
    }

    /// 标签集合（按出现次数倒序，供侧边栏与筛选条使用）。
    public static func tagSummary(entries: [Entry]) -> [(tag: String, count: Int)] {
        var counts: [String: Int] = [:]
        for entry in entries where entry.deletedAt == nil {
            for tag in entry.tags {
                counts[tag, default: 0] += 1
            }
        }
        return counts
            .map { (tag: $0.key, count: $0.value) }
            .sorted { lhs, rhs in
                if lhs.count != rhs.count { return lhs.count > rhs.count }
                return lhs.tag.localizedStandardCompare(rhs.tag) == .orderedAscending
            }
    }
}
