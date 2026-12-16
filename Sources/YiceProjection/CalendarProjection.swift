import Foundation
import YiceDomain

/// 日历图层开关状态。
public struct CalendarLayers: Codable, Hashable, Sendable {
    public var todo: Bool
    public var event: Bool
    public var memo: Bool
    public var ledger: Bool
    public var subscription: Bool

    public init(
        todo: Bool = true,
        event: Bool = true,
        memo: Bool = true,
        ledger: Bool = true,
        subscription: Bool = true
    ) {
        self.todo = todo
        self.event = event
        self.memo = memo
        self.ledger = ledger
        self.subscription = subscription
    }

    public func isEnabled(_ layer: CalendarLayer) -> Bool {
        switch layer {
        case .todo: return todo
        case .event: return event
        case .memo: return memo
        case .ledger: return ledger
        case .subscription: return subscription
        }
    }

    public mutating func set(_ layer: CalendarLayer, enabled: Bool) {
        switch layer {
        case .todo: todo = enabled
        case .event: event = enabled
        case .memo: memo = enabled
        case .ledger: ledger = enabled
        case .subscription: subscription = enabled
        }
    }

    public static let all = CalendarLayers()

    public var enabledLayers: [CalendarLayer] {
        CalendarLayer.allCases.filter { isEnabled($0) }
    }
}

public struct CalendarCell: Identifiable, Hashable, Sendable {
    public var day: DayKey
    public var isInMonth: Bool
    public var isToday: Bool
    public var entries: [Entry]
    public var countByLayer: [CalendarLayer: Int]

    public var id: String { day.isoString }

    public init(
        day: DayKey,
        isInMonth: Bool,
        isToday: Bool,
        entries: [Entry],
        countByLayer: [CalendarLayer: Int]
    ) {
        self.day = day
        self.isInMonth = isInMonth
        self.isToday = isToday
        self.entries = entries
        self.countByLayer = countByLayer
    }
}

public struct CalendarMonth: Sendable {
    public var month: MonthKey
    /// 周一为第一列（与 `YiceCalendar` 一致）。
    public var weekdaySymbols: [String]
    public var cells: [CalendarCell]

    public init(month: MonthKey, weekdaySymbols: [String], cells: [CalendarCell]) {
        self.month = month
        self.weekdaySymbols = weekdaySymbols
        self.cells = cells
    }

    public func cell(for day: DayKey) -> CalendarCell? {
        cells.first { $0.day == day }
    }
}

/// 日历月视图投影：每格聚合多图层条目，不丢失类型（顶部用图层色点区分）。
public enum CalendarProjection {
    public static let weekdaySymbols = ["一", "二", "三", "四", "五", "六", "日"]

    public static func month(
        _ month: MonthKey,
        entries: [Entry],
        layers: CalendarLayers = .all,
        now: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar
    ) -> CalendarMonth {
        let today = DayKey(date: now, calendar: calendar)
        let first = month.firstDay(calendar: calendar)
        let firstDate = first.date(calendar: calendar)
        let weekday = calendar.component(.weekday, from: firstDate)
        let leading = weekday == 1 ? 6 : weekday - 2
        let gridStart = first.adding(days: -leading, calendar: calendar)
        let totalDays = month.dayCount(calendar: calendar)
        let cellCount = Int(ceil(Double(leading + totalDays) / 7.0)) * 7
        let active = entries.filter { $0.deletedAt == nil }

        var cells: [CalendarCell] = []
        cells.reserveCapacity(cellCount)
        for offset in 0..<cellCount {
            let day = gridStart.adding(days: offset, calendar: calendar)
            let dayEntries = CalendarProjection.entries(
                on: day,
                entries: active,
                layers: layers,
                calendar: calendar
            )
            var counts: [CalendarLayer: Int] = [:]
            for entry in dayEntries {
                counts[entry.layer, default: 0] += 1
            }
            cells.append(CalendarCell(
                day: day,
                isInMonth: day.monthKey == month,
                isToday: day == today,
                entries: dayEntries,
                countByLayer: counts
            ))
        }
        return CalendarMonth(month: month, weekdaySymbols: weekdaySymbols, cells: cells)
    }

    public static func entries(
        on day: DayKey,
        entries: [Entry],
        layers: CalendarLayers = .all,
        calendar: Calendar = YiceCalendar.calendar
    ) -> [Entry] {
        entries.filter { entry in
            guard layers.isEnabled(entry.layer) else { return false }
            if case .ledger(let payload) = entry.payload, payload.status == .voided { return false }
            if entry.kind == .todo && entry.isCompleted { return false }
            switch entry.kind {
            case .todo:
                guard let date = entry.timelineDate else { return false }
                return DayKey(date: date, calendar: calendar) == day
            case .event:
                return TimelineProjection.overlaps(entry: entry, day: day, calendar: calendar)
            case .memo, .ledger:
                guard let date = entry.timelineDate else { return false }
                return DayKey(date: date, calendar: calendar) == day
            case .subscription:
                guard case .subscription(let payload) = entry.payload, payload.status == .active else { return false }
                guard let due = payload.nextDueDate else { return false }
                return DayKey(date: due, calendar: calendar) == day
            }
        }
        .sorted(by: TimelineProjection.sortWithinDay)
    }
}
