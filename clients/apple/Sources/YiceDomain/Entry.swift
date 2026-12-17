import Foundation

/// RFC 9562 UUIDv7 生成器：48 位 Unix 毫秒时间戳 + 随机位，小写带连字符。
/// 服务端实体 ID 只接受 UUIDv7，本地新建必须使用这里而不是 `UUID()`（v4）。
public enum YiceUUID {
    public static func v7() -> String {
        let nowMs = UInt64((Date().timeIntervalSince1970 * 1000).rounded(.down))
        var bytes = [UInt8](repeating: 0, count: 16)
        for i in 0..<6 {
            bytes[i] = UInt8((nowMs >> UInt64(8 * (5 - i))) & 0xFF)
        }
        var rng = SystemRandomNumberGenerator()
        for i in 6..<16 {
            bytes[i] = UInt8.random(in: 0...255, using: &rng)
        }
        bytes[6] = (bytes[6] & 0x0F) | 0x70 // version 7
        bytes[8] = (bytes[8] & 0x3F) | 0x80 // variant 10
        let hex = bytes.map { String(format: "%02x", Int($0)) }.joined()
        let a = hex.prefix(8)
        let b = hex.dropFirst(8).prefix(4)
        let c = hex.dropFirst(12).prefix(4)
        let d = hex.dropFirst(16).prefix(4)
        let e = hex.dropFirst(20)
        return "\(a)-\(b)-\(c)-\(d)-\(e)"
    }
}

/// 统一投影条目。所有来源（待办 / 备忘 / 日程 / 账目 / 订阅）都先归一化成它，
/// 再由 Projection 层生成时间轴、日历、今日与账本视图。
public struct Entry: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var kind: EntryKind
    public var source: SourceService
    public var sourceID: String
    public var title: String
    public var snippet: String
    /// 主锚点：决定条目出现在哪一天的时间轴与日历格子里。
    public var timelineDate: Date?
    /// 多日日程的结束时间；其余类型为空。
    public var endDate: Date?
    public var isAllDay: Bool
    public var createdAt: Date
    public var updatedAt: Date
    public var isCompleted: Bool
    public var isImportant: Bool
    public var tags: [String]
    public var attachmentIDs: [String]
    public var listName: String?
    public var payload: EntryPayload
    public var deletedAt: Date?
    public var syncState: SyncState
    /// 服务端单条版本号（`rev`）；本地新建为 0，服务端 applied 后回填。
    public var rev: Int64

    public init(
        id: String,
        kind: EntryKind,
        source: SourceService,
        sourceID: String,
        title: String,
        snippet: String = "",
        timelineDate: Date? = nil,
        endDate: Date? = nil,
        isAllDay: Bool = false,
        createdAt: Date = Date(),
        updatedAt: Date = Date(),
        isCompleted: Bool = false,
        isImportant: Bool = false,
        tags: [String] = [],
        attachmentIDs: [String] = [],
        listName: String? = nil,
        payload: EntryPayload,
        deletedAt: Date? = nil,
        syncState: SyncState = .local,
        rev: Int64 = 0
    ) {
        self.id = id
        self.kind = kind
        self.source = source
        self.sourceID = sourceID
        self.title = title
        self.snippet = snippet
        self.timelineDate = timelineDate
        self.endDate = endDate
        self.isAllDay = isAllDay
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.isCompleted = isCompleted
        self.isImportant = isImportant
        self.tags = tags
        self.attachmentIDs = attachmentIDs
        self.listName = listName
        self.payload = payload
        self.deletedAt = deletedAt
        self.syncState = syncState
        self.rev = rev
    }

    public static func makeID(service: SourceService, rawID: String) -> String {
        EntryID(service: service, rawValue: rawID).stringValue
    }

    /// 新建本地条目时的默认 ID 前缀（原始部分为 UUIDv7，服务端只接受 UUIDv7）。
    public static func newLocalID(service: SourceService = .yice) -> String {
        makeID(service: service, rawID: YiceUUID.v7())
    }

    public var layer: CalendarLayer { CalendarLayer(kind: kind) }

    /// 面额展示（账目 / 订阅）；分存储，避免浮点误差。
    public var amountMinor: Int64? {
        switch payload {
        case .ledger(let value): return value.amountMinor
        case .subscription(let value): return value.amountMinor
        default: return nil
        }
    }

    public var currencyCode: String? {
        switch payload {
        case .ledger(let value): return value.currencyCode
        case .subscription(let value): return value.currencyCode
        default: return nil
        }
    }

    /// 详情页外壳使用的副标题，避免外壳按类型写分支。
    public var subtitle: String {
        switch payload {
        case .todo(let value):
            if let due = value.dueDate {
                return "截止 " + DateText.dayAndTime(due, hasTime: !isAllDay)
            }
            return value.listName ?? listName ?? "未设置日期"
        case .memo(let value):
            return value.isDiary ? "日记" : "备忘"
        case .event(let value):
            return DateText.range(start: value.start, end: value.end, isAllDay: value.isAllDay)
        case .ledger(let value):
            return value.categoryName ?? value.payee
        case .subscription(let value):
            return value.vendor ?? value.cycle.displayName
        }
    }

    /// 供列表右侧显示的关键属性（金额或时间），由投影层决定格式化。
    public var bodyText: String {
        switch payload {
        case .memo(let value):
            return value.body
        case .todo(let value):
            return value.notes
        case .event(let value):
            return value.location ?? value.notes
        case .ledger(let value):
            return value.note
        case .subscription(let value):
            return value.url
        }
    }
}

/// 类型专属载荷。统一投影只读通用字段，详情页 section 再按载荷取细节。
public enum EntryPayload: Codable, Hashable, Sendable {
    case todo(TodoPayload)
    case memo(MemoPayload)
    case event(EventPayload)
    case ledger(LedgerPayload)
    case subscription(SubscriptionPayload)
}

public struct TodoPayload: Codable, Hashable, Sendable {
    public var listID: String?
    public var listName: String?
    public var dueDate: Date?
    public var myDayDate: Date?
    public var reminderAt: Date?
    public var recurrence: TodoRecurrence?
    public var notes: String
    public var completedAt: Date?
    /// 服务端 todo status 可为 canceled；可选字段保证旧本地 JSON 兼容解码。
    public var isCanceled: Bool?

    public init(
        listID: String? = nil,
        listName: String? = nil,
        dueDate: Date? = nil,
        myDayDate: Date? = nil,
        reminderAt: Date? = nil,
        recurrence: TodoRecurrence? = nil,
        notes: String = "",
        completedAt: Date? = nil,
        isCanceled: Bool? = nil
    ) {
        self.listID = listID
        self.listName = listName
        self.dueDate = dueDate
        self.myDayDate = myDayDate
        self.reminderAt = reminderAt
        self.recurrence = recurrence
        self.notes = notes
        self.completedAt = completedAt
        self.isCanceled = isCanceled
    }
}

/// 与 todo 服务 `recurrence` JSON 完全对齐：
/// `{ "kind": "daily|weekdays|weekly|monthly|yearly" }`
/// 或 `{ "kind": "custom", "interval": 3, "unit": "day|week|month|year" }`。
public enum TodoRecurrence: Codable, Hashable, Sendable {
    case preset(Preset)
    case custom(interval: Int, unit: Unit)

    public enum Preset: String, Codable, Hashable, Sendable {
        case daily, weekdays, weekly, monthly, yearly
    }

    public enum Unit: String, Codable, Hashable, Sendable {
        case day, week, month, year
    }

    private enum CodingKeys: String, CodingKey {
        case kind, interval, unit
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let kind = try container.decode(String.self, forKey: .kind)
        switch kind {
        case "custom":
            let interval = try container.decode(Int.self, forKey: .interval)
            let unit = try container.decode(Unit.self, forKey: .unit)
            self = .custom(interval: interval, unit: unit)
        default:
            guard let preset = Preset(rawValue: kind) else {
                throw DecodingError.dataCorruptedError(
                    forKey: .kind, in: container, debugDescription: "未知重复规则 \(kind)"
                )
            }
            self = .preset(preset)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .preset(let preset):
            try container.encode(preset.rawValue, forKey: .kind)
        case .custom(let interval, let unit):
            try container.encode("custom", forKey: .kind)
            try container.encode(interval, forKey: .interval)
            try container.encode(unit.rawValue, forKey: .unit)
        }
    }

    public var displayName: String {
        switch self {
        case .preset(let preset):
            switch preset {
            case .daily: return "每天"
            case .weekdays: return "每个工作日"
            case .weekly: return "每周"
            case .monthly: return "每月"
            case .yearly: return "每年"
            }
        case .custom(let interval, let unit):
            let unitName: String
            switch unit {
            case .day: unitName = "天"
            case .week: unitName = "周"
            case .month: unitName = "月"
            case .year: unitName = "年"
            }
            return "每 \(interval) \(unitName)"
        }
    }
}

public enum MemoFormat: String, Codable, Hashable, Sendable {
    case plain
    case markdown
}

public struct MemoPayload: Codable, Hashable, Sendable {
    public var body: String
    public var format: MemoFormat
    public var isDiary: Bool
    public var mood: String?

    public init(body: String, format: MemoFormat = .plain, isDiary: Bool = false, mood: String? = nil) {
        self.body = body
        self.format = format
        self.isDiary = isDiary
        self.mood = mood
    }
}

public struct EventPayload: Codable, Hashable, Sendable {
    public var start: Date
    public var end: Date?
    public var isAllDay: Bool
    public var location: String?
    public var notes: String
    public var calendarName: String?

    public init(
        start: Date,
        end: Date? = nil,
        isAllDay: Bool = false,
        location: String? = nil,
        notes: String = "",
        calendarName: String? = nil
    ) {
        self.start = start
        self.end = end
        self.isAllDay = isAllDay
        self.location = location
        self.notes = notes
        self.calendarName = calendarName
    }
}

public enum TransactionKind: String, Codable, Hashable, Sendable {
    case expense
    case income
    case transfer

    public var displayName: String {
        switch self {
        case .expense: return "支出"
        case .income: return "收入"
        case .transfer: return "转账"
        }
    }
}

public enum TransactionStatus: String, Codable, Hashable, Sendable {
    case posted
    case pending
    case voided
}

public struct LedgerPayload: Codable, Hashable, Sendable {
    public var kind: TransactionKind
    /// 金额为「分」，正数；方向由 `kind` 决定。
    public var amountMinor: Int64
    public var currencyCode: String
    public var accountID: String?
    public var accountName: String?
    public var categoryID: String?
    public var categoryName: String?
    public var payee: String
    public var note: String
    public var status: TransactionStatus
    public var occurredOn: Date
    /// 服务端单条版本（即同步 `rev`），用于 REST 更新/删除的 If-Match；本地新建为空。
    public var remoteVersion: Int64?

    public init(
        kind: TransactionKind,
        amountMinor: Int64,
        currencyCode: String,
        accountID: String? = nil,
        accountName: String? = nil,
        categoryID: String? = nil,
        categoryName: String? = nil,
        payee: String = "",
        note: String = "",
        status: TransactionStatus = .posted,
        occurredOn: Date,
        remoteVersion: Int64? = nil
    ) {
        self.kind = kind
        self.amountMinor = amountMinor
        self.currencyCode = currencyCode
        self.accountID = accountID
        self.accountName = accountName
        self.categoryID = categoryID
        self.categoryName = categoryName
        self.payee = payee
        self.note = note
        self.status = status
        self.occurredOn = occurredOn
        self.remoteVersion = remoteVersion
    }
}

public enum BillingCycle: String, Codable, Hashable, Sendable {
    case day
    case week
    case month
    case year

    public var displayName: String {
        switch self {
        case .day: return "每天"
        case .week: return "每周"
        case .month: return "每月"
        case .year: return "每年"
        }
    }

    public var unitLabel: String {
        switch self {
        case .day: return "天"
        case .week: return "周"
        case .month: return "月"
        case .year: return "年"
        }
    }

    /// 订阅条款的规范频率字符串（与重复规则 FREQ 语义一致）。
    public var recurrenceFrequency: String {
        switch self {
        case .day: return "DAILY"
        case .week: return "WEEKLY"
        case .month: return "MONTHLY"
        case .year: return "YEARLY"
        }
    }
}

public enum SubscriptionStatus: String, Codable, Hashable, Sendable {
    case active
    case paused
    case cancelled
    case archived

    public var displayName: String {
        switch self {
        case .active: return "生效中"
        case .paused: return "已暂停"
        case .cancelled: return "已取消"
        case .archived: return "已归档"
        }
    }
}

public struct SubscriptionPayload: Codable, Hashable, Sendable {
    public var vendor: String?
    public var amountMinor: Int64
    public var currencyCode: String
    public var cycle: BillingCycle
    public var cycleInterval: Int
    public var nextDueDate: Date?
    public var trialEndDate: Date?
    public var autoRenew: Bool
    public var status: SubscriptionStatus
    public var categoryName: String?
    public var url: String
    public var note: String
    public var remoteVersion: Int64?

    public init(
        vendor: String? = nil,
        amountMinor: Int64,
        currencyCode: String,
        cycle: BillingCycle,
        cycleInterval: Int = 1,
        nextDueDate: Date? = nil,
        trialEndDate: Date? = nil,
        autoRenew: Bool = true,
        status: SubscriptionStatus = .active,
        categoryName: String? = nil,
        url: String = "",
        note: String = "",
        remoteVersion: Int64? = nil
    ) {
        self.vendor = vendor
        self.amountMinor = amountMinor
        self.currencyCode = currencyCode
        self.cycle = cycle
        self.cycleInterval = cycleInterval
        self.nextDueDate = nextDueDate
        self.trialEndDate = trialEndDate
        self.autoRenew = autoRenew
        self.status = status
        self.categoryName = categoryName
        self.url = url
        self.note = note
        self.remoteVersion = remoteVersion
    }
}

/// 用户标签。颜色沿用 `--ds-*` 之外的业务色板（受限于无渐变规范）。
public struct YiceTag: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var colorHex: String

    public init(id: String = YiceUUID.v7(), name: String, colorHex: String = "#1688f8") {
        self.id = id
        self.name = name
        self.colorHex = colorHex
    }
}
