import Foundation

/// 与具体时区解耦的「本地日」键。时间轴分组、日历格、一册的 `occurred_date` / `diary_date` 都用它。
public struct DayKey: Hashable, Comparable, Codable, Sendable, CustomStringConvertible {
    public let year: Int
    public let month: Int
    public let day: Int

    public init(year: Int, month: Int, day: Int) {
        self.year = year
        self.month = month
        self.day = day
    }

    public init(date: Date, calendar: Calendar = YiceCalendar.calendar) {
        let parts = calendar.dateComponents([.year, .month, .day], from: date)
        self.year = parts.year ?? 1970
        self.month = parts.month ?? 1
        self.day = parts.day ?? 1
    }

    public var description: String {
        String(format: "%04d-%02d-%02d", year, month, day)
    }

    /// 一册 date 形状字段（`occurred_date` / `due_date` / `diary_date`）使用的 `YYYY-MM-DD`。
    public var isoString: String { description }

    public init?(isoString: String) {
        let parts = isoString.split(separator: "-")
        guard parts.count == 3,
              let y = Int(parts[0]), let m = Int(parts[1]), let d = Int(parts[2]),
              (1...12).contains(m), (1...31).contains(d) else {
            return nil
        }
        // Reject impossible calendar dates such as 2026-02-31 (Calendar.date(from:)
        // would otherwise silently normalize them).
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        var comps = DateComponents()
        comps.year = y
        comps.month = m
        comps.day = d
        guard let date = calendar.date(from: comps) else { return nil }
        let check = calendar.dateComponents([.year, .month, .day], from: date)
        guard check.year == y, check.month == m, check.day == d else { return nil }
        self.year = y
        self.month = m
        self.day = d
    }

    public func date(calendar: Calendar = YiceCalendar.calendar) -> Date {
        var components = DateComponents()
        components.year = year
        components.month = month
        components.day = day
        components.hour = 0
        components.minute = 0
        components.second = 0
        return calendar.date(from: components) ?? Date(timeIntervalSince1970: 0)
    }

    public func adding(days: Int, calendar: Calendar = YiceCalendar.calendar) -> DayKey {
        let base = date(calendar: calendar)
        let shifted = calendar.date(byAdding: .day, value: days, to: base) ?? base
        return DayKey(date: shifted, calendar: calendar)
    }

    public func adding(months: Int, calendar: Calendar = YiceCalendar.calendar) -> DayKey {
        let base = date(calendar: calendar)
        let shifted = calendar.date(byAdding: .month, value: months, to: base) ?? base
        return DayKey(date: shifted, calendar: calendar)
    }

    public var monthKey: MonthKey { MonthKey(year: year, month: month) }

    public static func < (lhs: DayKey, rhs: DayKey) -> Bool {
        (lhs.year, lhs.month, lhs.day) < (rhs.year, rhs.month, rhs.day)
    }
}

/// `YYYY-MM`，账本概览与日历翻页的键。
public struct MonthKey: Hashable, Comparable, Codable, Sendable, CustomStringConvertible {
    public let year: Int
    public let month: Int

    public init(year: Int, month: Int) {
        self.year = year
        self.month = month
    }

    public init(date: Date, calendar: Calendar = YiceCalendar.calendar) {
        let parts = calendar.dateComponents([.year, .month], from: date)
        self.year = parts.year ?? 1970
        self.month = parts.month ?? 1
    }

    public init?(isoString: String) {
        let parts = isoString.split(separator: "-")
        guard parts.count >= 2, let y = Int(parts[0]), let m = Int(parts[1]), (1...12).contains(m) else {
            return nil
        }
        self.year = y
        self.month = m
    }

    public var description: String { String(format: "%04d-%02d", year, month) }
    public var isoString: String { description }

    public func adding(months: Int) -> MonthKey {
        let total = year * 12 + (month - 1) + months
        let newYear = total / 12
        let newMonth = total % 12 + 1
        return MonthKey(year: newYear, month: newMonth)
    }

    public func firstDay(calendar: Calendar = YiceCalendar.calendar) -> DayKey {
        DayKey(year: year, month: month, day: 1)
    }

    public func dayCount(calendar: Calendar = YiceCalendar.calendar) -> Int {
        let first = firstDay(calendar: calendar).date(calendar: calendar)
        let nextMonth = adding(months: 1).firstDay(calendar: calendar).date(calendar: calendar)
        return calendar.dateComponents([.day], from: first, to: nextMonth).day ?? 30
    }

    public func lastDay(calendar: Calendar = YiceCalendar.calendar) -> DayKey {
        DayKey(year: year, month: month, day: dayCount(calendar: calendar))
    }

    public var dateRange: ClosedRange<DayKey> {
        firstDay()...lastDay()
    }

    public static func < (lhs: MonthKey, rhs: MonthKey) -> Bool {
        (lhs.year, lhs.month) < (rhs.year, rhs.month)
    }
}

/// 一册统一使用的日历：公历、周一为一周起点、跟随系统时区（可注入以便测试）。
public enum YiceCalendar {
    public static var calendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.locale = Locale(identifier: "zh_Hans_CN")
        calendar.timeZone = .current
        calendar.firstWeekday = 2
        calendar.minimumDaysInFirstWeek = 4
        return calendar
    }

    public static func calendar(timeZone: TimeZone) -> Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.locale = Locale(identifier: "zh_Hans_CN")
        calendar.timeZone = timeZone
        calendar.firstWeekday = 2
        calendar.minimumDaysInFirstWeek = 4
        return calendar
    }
}

/// 视图层统一走这里，保证两端日期文案一致。
public enum DateText {
    private static let locale = Locale(identifier: "zh_Hans_CN")

    public static func dayTitle(_ date: Date, calendar: Calendar = YiceCalendar.calendar, today: Date = Date()) -> String {
        let key = DayKey(date: date, calendar: calendar)
        let todayKey = DayKey(date: today, calendar: calendar)
        if key == todayKey { return "今天" }
        if key == todayKey.adding(days: -1, calendar: calendar) { return "昨天" }
        if key == todayKey.adding(days: 1, calendar: calendar) { return "明天" }
        return "\(key.month)月\(key.day)日"
    }

    public static func weekdayName(_ date: Date, calendar: Calendar = YiceCalendar.calendar) -> String {
        let names = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"]
        let weekday = calendar.component(.weekday, from: date)
        return names[max(0, min(6, weekday - 1))]
    }

    public static func monthTitle(_ month: MonthKey) -> String {
        "\(month.year)年\(month.month)月"
    }

    public static func dayAndTime(_ date: Date, hasTime: Bool = true, calendar: Calendar = YiceCalendar.calendar) -> String {
        let key = DayKey(date: date, calendar: calendar)
        let day = "\(key.month)月\(key.day)日"
        guard hasTime else { return day }
        let parts = calendar.dateComponents([.hour, .minute], from: date)
        return day + String(format: " %02d:%02d", parts.hour ?? 0, parts.minute ?? 0)
    }

    public static func time(_ date: Date, calendar: Calendar = YiceCalendar.calendar) -> String {
        let parts = calendar.dateComponents([.hour, .minute], from: date)
        return String(format: "%02d:%02d", parts.hour ?? 0, parts.minute ?? 0)
    }

    public static func range(start: Date, end: Date?, isAllDay: Bool, calendar: Calendar = YiceCalendar.calendar) -> String {
        if isAllDay { return dayAndTime(start, hasTime: false, calendar: calendar) + " 全天" }
        var text = dayAndTime(start, hasTime: true, calendar: calendar)
        if let end {
            let sameDay = DayKey(date: start, calendar: calendar) == DayKey(date: end, calendar: calendar)
            text += sameDay ? "–" + time(end, calendar: calendar) : " – " + dayAndTime(end, hasTime: true, calendar: calendar)
        }
        return text
    }

    public static func relative(_ date: Date, now: Date = Date(), calendar: Calendar = YiceCalendar.calendar) -> String {
        let key = DayKey(date: date, calendar: calendar)
        let nowKey = DayKey(date: now, calendar: calendar)
        let delta = calendar.dateComponents([.day], from: nowKey.date(calendar: calendar), to: key.date(calendar: calendar)).day ?? 0
        switch delta {
        case 0: return "今天"
        case 1: return "明天"
        case 2: return "后天"
        case -1: return "昨天"
        default:
            if delta > 0 { return "\(delta) 天后" }
            return "\(-delta) 天前"
        }
    }
}

/// 金额格式化：分 → 带千分位的字符串，数字渲染统一配合 `.monospacedDigit()`。
public enum MoneyText {
    public static func format(minor: Int64, currencyCode: String = "CNY", signed: Bool = false) -> String {
        let sign = minor < 0 ? "-" : (signed && minor > 0 ? "+" : "")
        // Use magnitude so Int64.min does not trap in abs().
        let absolute = minor.magnitude
        let whole = absolute / 100
        let fraction = absolute % 100
        let symbol: String
        switch currencyCode {
        case "CNY", "JPY": symbol = "¥"
        case "USD": symbol = "$"
        case "EUR": symbol = "€"
        case "GBP": symbol = "£"
        default: symbol = currencyCode + " "
        }
        let grouped = groupedInteger(whole)
        if fraction == 0 {
            return "\(sign)\(symbol)\(grouped)"
        }
        return "\(sign)\(symbol)\(grouped)." + String(format: "%02d", Int(fraction))
    }

    public static func parseMinor(from text: String) -> Int64? {
        let cleaned = text
            .replacingOccurrences(of: ",", with: "")
            .replacingOccurrences(of: "¥", with: "")
            .replacingOccurrences(of: "￥", with: "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty, let decimal = Decimal(string: cleaned) else { return nil }
        var scaled = decimal * 100
        var rounded = Decimal()
        NSDecimalRound(&rounded, &scaled, 0, .plain)
        return NSDecimalNumber(decimal: rounded).int64Value
    }

    private static func groupedInteger(_ value: UInt64) -> String {
        let digits = String(value)
        var result = ""
        for (index, character) in digits.enumerated() {
            if index > 0 && (digits.count - index) % 3 == 0 {
                result.append(",")
            }
            result.append(character)
        }
        return result
    }
}
