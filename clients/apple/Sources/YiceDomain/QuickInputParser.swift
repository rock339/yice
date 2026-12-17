import Foundation

/// 快速输入条每次击键都运行的结果，用于实时显示类型标签与解析摘要。
public struct ParsedQuickInput: Equatable, Sendable {
    public var rawText: String
    public var kind: EntryKind
    public var title: String
    public var date: Date?
    public var endDate: Date?
    public var hasTime: Bool
    public var isAllDay: Bool
    public var amountMinor: Int64?
    public var currencyCode: String?
    public var transactionKind: TransactionKind?
    public var billingCycle: BillingCycle?
    public var tags: [String]
    public var matchedTokens: [String]

    public init(
        rawText: String = "",
        kind: EntryKind = .todo,
        title: String = "",
        date: Date? = nil,
        endDate: Date? = nil,
        hasTime: Bool = false,
        isAllDay: Bool = false,
        amountMinor: Int64? = nil,
        currencyCode: String? = nil,
        transactionKind: TransactionKind? = nil,
        billingCycle: BillingCycle? = nil,
        tags: [String] = [],
        matchedTokens: [String] = []
    ) {
        self.rawText = rawText
        self.kind = kind
        self.title = title
        self.date = date
        self.endDate = endDate
        self.hasTime = hasTime
        self.isAllDay = isAllDay
        self.amountMinor = amountMinor
        self.currencyCode = currencyCode
        self.transactionKind = transactionKind
        self.billingCycle = billingCycle
        self.tags = tags
        self.matchedTokens = matchedTokens
    }

    public var typeLabel: String { kind.displayName }

    /// 快速输入条下方的单行摘要，例如「日程 · 明天 14:00–15:00」。
    public var summary: String {
        var parts: [String] = [kind.displayName]
        if let date {
            if let endDate, hasTime, !isAllDay {
                parts.append(DateText.range(start: date, end: endDate, isAllDay: false))
            } else if hasTime {
                parts.append(DateText.dayAndTime(date, hasTime: true))
            } else {
                parts.append(DateText.dayAndTime(date, hasTime: false))
            }
        }
        if let amountMinor {
            let prefix = transactionKind == .income ? "+" : (kind == .subscription ? "" : "-")
            parts.append(prefix + MoneyText.format(minor: amountMinor, currencyCode: currencyCode ?? "CNY"))
        }
        if let billingCycle, kind == .subscription {
            parts.append(billingCycle.displayName)
        }
        if !tags.isEmpty {
            parts.append(tags.map { "#" + $0 }.joined(separator: " "))
        }
        return parts.joined(separator: " · ")
    }

    /// 转成可落库的统一条目。`id` 与时间戳由 Store 补全，这里只负责字段映射。
    public func makeEntry(
        source: SourceService = .yice,
        now: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar
    ) -> Entry {
        let rawID = YiceUUID.v7()
        let id = Entry.makeID(service: source, rawID: rawID)
        let titleText = title.isEmpty ? "新\(kind.displayName)" : title
        let base = Entry(
            id: id,
            kind: kind,
            source: source,
            sourceID: rawID,
            title: titleText,
            snippet: summary,
            timelineDate: date,
            endDate: endDate,
            isAllDay: isAllDay,
            createdAt: now,
            updatedAt: now,
            tags: tags,
            payload: .todo(TodoPayload(dueDate: date))
        )
        switch kind {
        case .todo:
            var entry = base
            entry.timelineDate = date ?? DayKey(date: now, calendar: calendar).date(calendar: calendar)
            entry.payload = .todo(TodoPayload(dueDate: date, notes: ""))
            return entry
        case .memo:
            var entry = base
            let memoDate = date ?? now
            entry.timelineDate = memoDate
            entry.endDate = nil
            entry.isAllDay = true
            entry.payload = .memo(MemoPayload(body: "", format: .plain, isDiary: rawText.contains("日记")))
            return entry
        case .event:
            var entry = base
            let start = date ?? now
            var end = endDate
            if !isAllDay && end == nil {
                end = calendar.date(byAdding: .hour, value: 1, to: start)
            }
            entry.timelineDate = start
            entry.endDate = end
            entry.payload = .event(EventPayload(start: start, end: isAllDay ? nil : end, isAllDay: isAllDay))
            return entry
        case .ledger:
            var entry = base
            let day = DayKey(date: date ?? now, calendar: calendar).date(calendar: calendar)
            entry.timelineDate = day
            entry.endDate = nil
            entry.isAllDay = true
            entry.payload = .ledger(LedgerPayload(
                kind: transactionKind ?? .expense,
                amountMinor: amountMinor ?? 0,
                currencyCode: currencyCode ?? "CNY",
                payee: titleText,
                occurredOn: day
            ))
            return entry
        case .subscription:
            var entry = base
            entry.endDate = nil
            entry.isAllDay = true
            entry.payload = .subscription(SubscriptionPayload(
                amountMinor: amountMinor ?? 0,
                currencyCode: currencyCode ?? "CNY",
                cycle: billingCycle ?? .month,
                nextDueDate: date
            ))
            return entry
        }
    }
}

/// 本地快速输入解析器（骨架演示与离线显式类型前缀兜底）。
/// 文档 §4.3 规定：实时自由文本解析由 `POST /api/v1/quick-input/parse` 提供（纯函数、返回候选/缺失/置信度/parser_version），
/// 离线仅支持显式类型前缀；本解析器在服务端落地前用于界面预览与离线前缀，不替代服务端解析。
/// 本地语法约定：
///   - 类型前缀：待办/todo、备忘/日记/note、日程/event、记账/账目/ledger、订阅/sub
///   - 日期：今天/明天/后天/大后天/昨天/前天、周三/下周一、5月3日、下月3号、3天后、本周末、月底
///   - 时间：14:00、下午3点、上午9点半、14:00-15:00
///   - 金额：¥35、35元、记账 35 午饭；收入/工资 等词推断为收入
///   - 标签：#工作 #家
public enum QuickInputParser {
    public static func parse(
        _ raw: String,
        reference: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar
    ) -> ParsedQuickInput {
        let original = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !original.isEmpty else {
            return ParsedQuickInput(rawText: raw)
        }

        var working = original as NSString
        var matched: [String] = []

        // 1. 标签
        let tags = extractTags(from: &working)
        let withoutTags = working as String

        // 2. 显式类型前缀
        var kind: EntryKind?
        var explicitLedgerKind: TransactionKind?
        if let prefix = extractKindPrefix(from: &working) {
            kind = prefix.kind
            explicitLedgerKind = prefix.transactionKind
            matched.append(prefix.token)
        }

        // 3. 日期与时间（先提取，避免被金额规则误吃）
        let dateInfo = extractDate(from: &working, reference: reference, calendar: calendar)
        if let token = dateInfo.matched { matched.append(token) }
        let timeInfo = extractTime(from: &working, calendar: calendar)
        if let token = timeInfo?.matched { matched.append(token) }

        // 4. 金额
        let amountInfo = extractAmount(from: &working, explicitKind: kind)
        _ = withoutTags
        if let token = amountInfo.matched { matched.append(token) }

        // 5. 类型推断
        if kind == nil {
            kind = inferKind(
                original: original,
                text: working as String,
                hasTime: timeInfo != nil,
                hasDate: dateInfo.day != nil,
                hasAmount: amountInfo.amountMinor != nil
            )
        }
        let resolvedKind = kind ?? .todo

        // 6. 订阅周期
        var cycle: BillingCycle?
        if resolvedKind == .subscription {
            if let extracted = extractCycle(from: &working) {
                cycle = extracted.cycle
                matched.append(extracted.token)
            } else {
                cycle = .month
            }
        }

        // 7. 标题
        let title = cleanTitle(working as String, kind: resolvedKind)

        // 8. 组合日期时间
        var date: Date?
        var endDate: Date?
        var hasTime = false
        var isAllDay = false

        let baseDay: DayKey? = dateInfo.day ?? (timeInfo != nil ? DayKey(date: reference, calendar: calendar) : nil)
        if let baseDay {
            if let timeInfo {
                hasTime = true
                isAllDay = false
                let startDay = baseDay.date(calendar: calendar)
                date = calendar.date(bySettingHour: timeInfo.hour, minute: timeInfo.minute, second: 0, of: startDay)
                if let endHour = timeInfo.endHour {
                    let minute = timeInfo.endMinute ?? 0
                    if var end = calendar.date(bySettingHour: endHour, minute: minute, second: 0, of: startDay) {
                        if let start = date, end <= start {
                            end = calendar.date(byAdding: .day, value: 1, to: end) ?? end
                        }
                        endDate = end
                    }
                }
            } else {
                isAllDay = true
                hasTime = false
                date = baseDay.date(calendar: calendar)
            }
        } else if resolvedKind == .ledger || resolvedKind == .memo {
            let day = DayKey(date: reference, calendar: calendar)
            date = day.date(calendar: calendar)
            isAllDay = true
        }

        // 事件没有结束时间时默认 1 小时（全天事件除外）
        if resolvedKind == .event, let start = date, !isAllDay, endDate == nil {
            endDate = calendar.date(byAdding: .hour, value: 1, to: start)
        }
        // 非事件类型保持结束时间为空
        if resolvedKind != .event {
            endDate = nil
        }

        // 账目 / 订阅的默认值
        if resolvedKind == .ledger, date == nil {
            date = DayKey(date: reference, calendar: calendar).date(calendar: calendar)
            isAllDay = true
        }

        var transactionKind: TransactionKind? = explicitLedgerKind
        if resolvedKind == .ledger {
            if transactionKind == nil {
                transactionKind = inferTransactionKind(original: original)
            }
        } else {
            transactionKind = nil
        }

        let resolvedCycle: BillingCycle? = resolvedKind == .subscription ? (cycle ?? .month) : nil
        let currency: String? = (amountInfo.amountMinor != nil || resolvedKind == .ledger || resolvedKind == .subscription) ? "CNY" : nil

        return ParsedQuickInput(
            rawText: raw,
            kind: resolvedKind,
            title: title,
            date: date,
            endDate: endDate,
            hasTime: hasTime,
            isAllDay: isAllDay,
            amountMinor: amountInfo.amountMinor,
            currencyCode: currency,
            transactionKind: transactionKind,
            billingCycle: resolvedCycle,
            tags: tags,
            matchedTokens: matched
        )
    }

    // MARK: - 类型前缀

    private struct KindPrefix {
        let token: String
        let kind: EntryKind
        let transactionKind: TransactionKind?
    }

    private static let prefixes: [KindPrefix] = [
        KindPrefix(token: "记账", kind: .ledger, transactionKind: nil),
        KindPrefix(token: "账目", kind: .ledger, transactionKind: nil),
        KindPrefix(token: "支出", kind: .ledger, transactionKind: .expense),
        KindPrefix(token: "收入", kind: .ledger, transactionKind: .income),
        KindPrefix(token: "ledger", kind: .ledger, transactionKind: nil),
        KindPrefix(token: "订阅", kind: .subscription, transactionKind: nil),
        KindPrefix(token: "subscription", kind: .subscription, transactionKind: nil),
        KindPrefix(token: "sub", kind: .subscription, transactionKind: nil),
        KindPrefix(token: "日程", kind: .event, transactionKind: nil),
        KindPrefix(token: "event", kind: .event, transactionKind: nil),
        KindPrefix(token: "备忘", kind: .memo, transactionKind: nil),
        KindPrefix(token: "日记", kind: .memo, transactionKind: nil),
        KindPrefix(token: "笔记", kind: .memo, transactionKind: nil),
        KindPrefix(token: "memo", kind: .memo, transactionKind: nil),
        KindPrefix(token: "note", kind: .memo, transactionKind: nil),
        KindPrefix(token: "待办", kind: .todo, transactionKind: nil),
        KindPrefix(token: "todo", kind: .todo, transactionKind: nil),
    ]

    private static func extractKindPrefix(from working: inout NSString) -> KindPrefix? {
        let current = working as String
        let lowered = current.lowercased()
        for prefix in prefixes {
            let lowerToken = prefix.token.lowercased()
            guard lowered.hasPrefix(lowerToken) else { continue }
            // 英文前缀要求后面是分隔符或空格，避免 "subway" 误判
            let tokenLength = lowerToken.count
            let endIndex = current.index(current.startIndex, offsetBy: tokenLength)
            let remainder = current[endIndex...]
            if prefix.token.allSatisfy({ $0.isASCII }) {
                if let first = remainder.first, first.isLetter || first.isNumber {
                    continue
                }
            }
            var cut = tokenLength
            let remainderString = String(remainder)
            let trimmed = remainderString.drop { $0 == " " || $0 == ":" || $0 == "：" || $0 == "·" || $0 == "-" }
            cut += remainderString.count - trimmed.count
            working = String(current.dropFirst(cut)) as NSString
            return KindPrefix(token: prefix.token, kind: prefix.kind, transactionKind: prefix.transactionKind)
        }
        return nil
    }

    // MARK: - 标签

    private static func extractTags(from working: inout NSString) -> [String] {
        let pattern = "#([^\\s#]+)"
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return [] }
        let matches = regex.matches(in: working as String, range: NSRange(location: 0, length: working.length))
        var tags: [String] = []
        for match in matches.reversed() {
            guard match.numberOfRanges > 1 else { continue }
            let value = working.substring(with: match.range(at: 1))
            if !value.isEmpty { tags.insert(value, at: 0) }
            working = working.replacingCharacters(in: match.range, with: "") as NSString
        }
        return tags
    }

    // MARK: - 日期

    private struct DateExtraction {
        let day: DayKey?
        let matched: String?
    }

    private static func extractDate(
        from working: inout NSString,
        reference: Date,
        calendar: Calendar
    ) -> DateExtraction {
        let today = DayKey(date: reference, calendar: calendar)

        // 相对日
        let relativeDays: [(String, Int)] = [
            ("大后天", 3), ("后天", 2), ("明天", 1), ("明日", 1),
            ("今天", 0), ("今日", 0), ("昨天", -1), ("前天", -2),
        ]
        for (token, offset) in relativeDays {
            if let range = (working as String).range(of: token) {
                working = working.replacingCharacters(
                    in: NSRange(range, in: working as String), with: ""
                ) as NSString
                return DateExtraction(day: today.adding(days: offset, calendar: calendar), matched: token)
            }
        }

        // 周几 / 下周几 / 下下周几
        if let match = firstMatch(pattern: "(下下|下|本|这)?(?:周|星期|礼拜)([一二三四五六日天])", in: working as String),
           match.groups.count >= 3 {
            let prefix = match.groups[1]
            let weekdayChar = match.groups[2]
            if let targetWeekday = weekdayIndex(weekdayChar) {
                let currentWeekday = calendar.component(.weekday, from: reference) // 1=周日
                let delta: Int
                if prefix == "下" {
                    delta = 7 - currentWeekday + targetWeekday
                } else if prefix == "下下" {
                    delta = 14 - currentWeekday + targetWeekday
                } else if prefix == "本" || prefix == "这" {
                    delta = targetWeekday - currentWeekday
                } else {
                    // 未写前缀：取最近的未来（含今天）
                    let raw = targetWeekday - currentWeekday
                    delta = raw < 0 ? raw + 7 : raw
                }
                let day = today.adding(days: delta, calendar: calendar)
                remove(match: match, from: &working)
                return DateExtraction(day: day, matched: match.full)
            }
        }

        // 下个月 N 号
        if let match = firstMatch(pattern: "下个?月(\\d{1,2})[日号]", in: working as String),
           match.groups.count >= 2, let dayNumber = Int(match.groups[1]) {
            let nextMonth = today.monthKey.adding(months: 1)
            let clamped = min(max(1, dayNumber), nextMonth.dayCount(calendar: calendar))
            let day = DayKey(year: nextMonth.year, month: nextMonth.month, day: clamped)
            remove(match: match, from: &working)
            return DateExtraction(day: day, matched: match.full)
        }

        // N 月 N 日
        if let match = firstMatch(pattern: "(?:(\\d{4})年)?(\\d{1,2})月(\\d{1,2})[日号]?", in: working as String),
           match.groups.count >= 4 {
            let year = Int(match.groups[1]) ?? today.year
            if let month = Int(match.groups[2]), let day = Int(match.groups[3]),
               (1...12).contains(month), (1...31).contains(day) {
                var candidate = DayKey(year: year, month: month, day: min(day, MonthKey(year: year, month: month).dayCount(calendar: calendar)))
                let explicitYear = !match.groups[1].isEmpty
                if !explicitYear && candidate < today {
                    candidate = DayKey(year: year + 1, month: month, day: candidate.day)
                }
                remove(match: match, from: &working)
                return DateExtraction(day: candidate, matched: match.full)
            }
        }

        // N 天后 / N 周后 / N 个月后
        let offsetPatterns: [(String, (Int) -> Int)] = [
            ("(\\d+)\\s*天后", { $0 }),
            ("(\\d+)\\s*(?:周|星期)后", { $0 * 7 }),
            ("(\\d+)\\s*个?月后", { $0 * 30 }),
        ]
        for (pattern, transform) in offsetPatterns {
            if let match = firstMatch(pattern: pattern, in: working as String),
               match.groups.count >= 2, let value = Int(match.groups[1]) {
                let day = today.adding(days: transform(value), calendar: calendar)
                remove(match: match, from: &working)
                return DateExtraction(day: day, matched: match.full)
            }
        }

        // 本周末 / 周末
        if let match = firstMatch(pattern: "(?:本|这个)?周末", in: working as String) {
            let currentWeekday = calendar.component(.weekday, from: reference)
            let saturdayWeekday = 7
            var delta = saturdayWeekday - currentWeekday
            if delta < 0 { delta += 7 }
            let day = today.adding(days: delta, calendar: calendar)
            remove(match: match, from: &working)
            return DateExtraction(day: day, matched: match.full)
        }

        // 月底
        if let match = firstMatch(pattern: "(?:本|这个)?月底", in: working as String) {
            remove(match: match, from: &working)
            return DateExtraction(day: today.monthKey.lastDay(calendar: calendar), matched: match.full)
        }

        return DateExtraction(day: nil, matched: nil)
    }

    private static func weekdayIndex(_ character: String) -> Int? {
        switch character {
        case "日", "天": return 1
        case "一": return 2
        case "二": return 3
        case "三": return 4
        case "四": return 5
        case "五": return 6
        case "六": return 7
        default: return nil
        }
    }

    // MARK: - 时间

    private struct TimeExtraction {
        let hour: Int
        let minute: Int
        let endHour: Int?
        let endMinute: Int?
        let matched: String
    }

    private static func extractTime(from working: inout NSString, calendar: Calendar) -> TimeExtraction? {
        let period = "(上午|早上|早晨|清晨|中午|下午|傍晚|晚上|夜里)?"
        let clock = "(\\d{1,2})(?:[:：](\\d{2})|点(半|(\\d{1,2}))?分?)"
        let pattern = period + "\\s*" + clock + "(?:\\s*(?:-|~|～|到|至)\\s*" + period + "\\s*" + clock + ")?"
        guard let match = firstMatch(pattern: pattern, in: working as String) else { return nil }
        // groups: 1 period1, 2 hour1, 3 minute-colon, 4 半, 5 minute-after-dian, 6 period2, 7 hour2, 8 minute-colon2, 9 半2, 10 minute-after-dian2
        let groups = match.groups
        guard groups.count >= 6, let startHourRaw = Int(groups[2]) else { return nil }
        let startPeriod = groups[1]
        let startMinute: Int
        if !groups[3].isEmpty, let value = Int(groups[3]) {
            startMinute = value
        } else if groups[4] == "半" {
            startMinute = 30
        } else if !groups[5].isEmpty, let value = Int(groups[5]) {
            startMinute = value
        } else {
            startMinute = 0
        }
        let startHour = convertHour(startHourRaw, period: startPeriod)

        var endHour: Int?
        var endMinute: Int?
        if groups.count >= 10, !groups[7].isEmpty, let endHourRaw = Int(groups[7]) {
            let period2 = groups[6]
            let minute2: Int
            if !groups[8].isEmpty, let value = Int(groups[8]) {
                minute2 = value
            } else if groups[9] == "半" {
                minute2 = 30
            } else if !groups[10].isEmpty, let value = Int(groups[10]) {
                minute2 = value
            } else {
                minute2 = 0
            }
            var convertedEnd = period2.isEmpty ? endHourRaw : convertHour(endHourRaw, period: period2)
            if endHourRaw < startHour && startHour >= 12 && period2.isEmpty {
                convertedEnd = endHourRaw + 12
            }
            endHour = convertedEnd
            endMinute = minute2
        }

        remove(match: match, from: &working)
        return TimeExtraction(
            hour: startHour,
            minute: startMinute,
            endHour: endHour,
            endMinute: endMinute,
            matched: match.full
        )
    }

    private static func convertHour(_ hour: Int, period: String) -> Int {
        switch period {
        case "下午", "傍晚", "晚上", "夜里":
            return hour < 12 ? hour + 12 : hour
        case "中午":
            return hour < 11 ? hour + 12 : hour
        case "上午", "早上", "早晨", "清晨":
            return hour == 12 ? 0 : hour
        default:
            return hour
        }
    }

    // MARK: - 金额

    private struct AmountExtraction {
        let amountMinor: Int64?
        let matched: String?
    }

    private static func extractAmount(
        from working: inout NSString,
        explicitKind: EntryKind?
    ) -> AmountExtraction {
        let patterns = [
            "[¥￥$]\\s*(\\d+(?:,\\d{3})*(?:\\.\\d{1,2})?)",
            "(\\d+(?:,\\d{3})*(?:\\.\\d{1,2})?)\\s*(?:元|块|块钱|RMB|CNY)",
            "(?:花了|花|付了|付|支出|收入|收到|赚了)\\s*(\\d+(?:\\.\\d{1,2})?)",
        ]
        for pattern in patterns {
            if let match = firstMatch(pattern: pattern, in: working as String),
               match.groups.count >= 2,
               let minor = MoneyText.parseMinor(from: match.groups[1]) {
                remove(match: match, from: &working)
                return AmountExtraction(amountMinor: minor, matched: match.full)
            }
        }
        // 已声明为记账但只写了裸数字
        if explicitKind == .ledger {
            if let match = firstMatch(pattern: "(?<![\\d.:：])(\\d+(?:\\.\\d{1,2})?)(?![\\d.:：])", in: working as String),
               match.groups.count >= 2,
               let minor = MoneyText.parseMinor(from: match.groups[1]) {
                remove(match: match, from: &working)
                return AmountExtraction(amountMinor: minor, matched: match.full)
            }
        }
        return AmountExtraction(amountMinor: nil, matched: nil)
    }

    // MARK: - 订阅周期

    private static func extractCycle(from working: inout NSString) -> (cycle: BillingCycle, token: String)? {
        let mapping: [(String, BillingCycle)] = [
            ("每天", .day), ("每日", .day), ("按天", .day),
            ("每周", .week), ("每星期", .week), ("按周", .week),
            ("每年", .year), ("按年", .year), ("年付", .year),
            ("每月", .month), ("每个月", .month), ("月付", .month), ("包月", .month),
        ]
        for (token, cycle) in mapping {
            if let range = (working as String).range(of: token) {
                working = working.replacingCharacters(in: NSRange(range, in: working as String), with: "") as NSString
                return (cycle, token)
            }
        }
        return nil
    }

    // MARK: - 类型推断

    private static func inferKind(
        original: String,
        text: String,
        hasTime: Bool,
        hasDate: Bool,
        hasAmount: Bool
    ) -> EntryKind {
        // 记账/订阅的金额语义优先
        if hasAmount && (original.contains("订阅") || original.contains("续费") || original.contains("会员")) {
            return .subscription
        }
        let ledgerWords = ["支出", "收入", "工资", "报销", "午饭", "晚饭", "早饭", "打车", "地铁", "买了", "花了", "付款", "支付", "账单", "购物", "消费"]
        if hasAmount || ledgerWords.contains(where: { original.contains($0) }) {
            // 「买 牛奶 明天」没有金额时不算记账
            if hasAmount {
                return .ledger
            }
        }
        if original.contains("订阅") && (original.contains("每月") || original.contains("每年") || original.contains("到期")) {
            return .subscription
        }
        if hasTime && (original.contains("会议") || original.contains("开会") || original.contains("日程") || original.contains("约") || original.contains("预约")) {
            return .event
        }
        if original.hasPrefix("记事") || original.contains("备忘") || original.contains("日记") {
            return .memo
        }
        return .todo
    }

    private static func inferTransactionKind(original: String) -> TransactionKind {
        let incomeWords = ["收入", "工资", "报销", "入账", "收到", "赚", "奖金", "退款"]
        return incomeWords.contains(where: { original.contains($0) }) ? .income : .expense
    }

    // MARK: - 标题清理

    private static func cleanTitle(_ text: String, kind: EntryKind) -> String {
        var title = text
            .replacingOccurrences(of: "\\s+", with: " ", options: .regularExpression)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let trimSet = CharacterSet(charactersIn: " ,，.。:：;；-—~～、")
        while let first = title.first, let scalar = first.unicodeScalars.first, trimSet.contains(scalar) {
            title.removeFirst()
        }
        while let last = title.last, let scalar = last.unicodeScalars.first, trimSet.contains(scalar) {
            title.removeLast()
        }
        if title.isEmpty {
            switch kind {
            case .ledger: return "未命名账目"
            case .subscription: return "未命名订阅"
            default: return ""
            }
        }
        return title
    }

    // MARK: - 正则工具

    private struct RegexMatch {
        let full: String
        let groups: [String]
        let range: NSRange
    }

    private static func firstMatch(pattern: String, in text: String) -> RegexMatch? {
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return nil }
        let ns = text as NSString
        guard let result = regex.firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) else {
            return nil
        }
        var groups: [String] = [""]
        for index in 0..<result.numberOfRanges {
            let range = result.range(at: index)
            if range.location == NSNotFound {
                groups.append("")
            } else {
                groups.append(ns.substring(with: range))
            }
        }
        return RegexMatch(full: groups[0], groups: groups, range: result.range)
    }

    private static func remove(match: RegexMatch, from working: inout NSString) {
        guard match.range.location != NSNotFound else { return }
        working = working.replacingCharacters(in: match.range, with: "") as NSString
    }
}
