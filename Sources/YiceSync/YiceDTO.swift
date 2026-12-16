import Foundation
import YiceDomain

// MARK: - 通用分页

/// 游标分页响应（文档 §4 约定游标分页；具体响应包络在服务端落地时对齐）。
public struct YicePage<T: Decodable & Sendable>: Decodable, Sendable {
    public var data: [T]
    public var meta: YicePageMeta?

    private enum CodingKeys: String, CodingKey { case data, meta }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        data = try container.decodeIfPresent([T].self, forKey: .data) ?? []
        meta = try container.decodeIfPresent(YicePageMeta.self, forKey: .meta)
    }

    public init(data: [T], meta: YicePageMeta? = nil) {
        self.data = data
        self.meta = meta
    }
}

public struct YicePageMeta: Codable, Hashable, Sendable {
    public var nextCursor: String
    public var hasMore: Bool

    private enum CodingKeys: String, CodingKey {
        case nextCursor = "next_cursor"
        case hasMore = "has_more"
    }

    public init(nextCursor: String = "", hasMore: Bool = false) {
        self.nextCursor = nextCursor
        self.hasMore = hasMore
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        nextCursor = try container.decodeIfPresent(String.self, forKey: .nextCursor) ?? ""
        hasMore = try container.decodeIfPresent(Bool.self, forKey: .hasMore) ?? false
    }
}

// MARK: - 账户与会话（§6）

public struct YiceSetupStatusResponse: Codable, Hashable, Sendable {
    public var initialized: Bool?
    public var setupRequired: Bool?

    private enum CodingKeys: String, CodingKey {
        case initialized
        case setupRequired = "setup_required"
    }

    public init(initialized: Bool? = nil, setupRequired: Bool? = nil) {
        self.initialized = initialized
        self.setupRequired = setupRequired
    }

    /// 未初始化时所有业务接口返回 `setup_required`；接口不可用时按未初始化处理。
    public var isInitialized: Bool {
        if let initialized { return initialized }
        if let setupRequired { return !setupRequired }
        return false
    }
}

public struct YiceSetupRequest: Codable, Hashable, Sendable {
    public var setupToken: String
    public var username: String
    public var email: String?
    public var password: String

    private enum CodingKeys: String, CodingKey {
        case setupToken = "setup_token"
        case username, email, password
    }

    public init(setupToken: String, username: String, email: String? = nil, password: String) {
        self.setupToken = setupToken
        self.username = username
        self.email = email
        self.password = password
    }
}

public struct YiceLoginRequest: Codable, Hashable, Sendable {
    public var username: String?
    public var email: String?
    public var password: String
    public var clientKind: YiceClientKind
    public var deviceName: String?
    public var userAgent: String?

    private enum CodingKeys: String, CodingKey {
        case username, email, password
        case clientKind = "client_kind"
        case deviceName = "device_name"
        case userAgent = "user_agent"
    }

    public init(
        username: String? = nil,
        email: String? = nil,
        password: String,
        clientKind: YiceClientKind = .ios,
        deviceName: String? = nil,
        userAgent: String? = nil
    ) {
        self.username = username
        self.email = email
        self.password = password
        self.clientKind = clientKind
        self.deviceName = deviceName
        self.userAgent = userAgent
    }
}

public struct YiceUserDTO: Codable, Hashable, Sendable {
    public var id: String
    public var username: String
    public var email: String?
    public var role: String?
    public var status: String?
    public var createdAt: Int64?
    public var updatedAt: Int64?
    public var passwordChangedAt: Int64?
    public var disabledAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case id, username, email, role, status
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case passwordChangedAt = "password_changed_at"
        case disabledAt = "disabled_at"
    }
}

public struct YiceSessionDTO: Codable, Hashable, Sendable {
    public var id: String
    public var userID: String?
    public var clientKind: String?
    public var deviceName: String?
    public var userAgent: String?
    public var ip: String?
    public var createdAt: Int64?
    public var lastSeenAt: Int64?
    public var expiresAt: Int64?
    public var revokedAt: Int64?
    public var revokeReason: String?

    private enum CodingKeys: String, CodingKey {
        case id, ip
        case userID = "user_id"
        case clientKind = "client_kind"
        case deviceName = "device_name"
        case userAgent = "user_agent"
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case expiresAt = "expires_at"
        case revokedAt = "revoked_at"
        case revokeReason = "revoke_reason"
    }
}

public struct YiceAuthSessionResponse: Codable, Hashable, Sendable {
    public var token: String
    public var user: YiceUserDTO?
    public var session: YiceSessionDTO?

    public init(token: String, user: YiceUserDTO? = nil, session: YiceSessionDTO? = nil) {
        self.token = token
        self.user = user
        self.session = session
    }
}

public struct YiceChangePasswordRequest: Codable, Hashable, Sendable {
    public var currentPassword: String
    public var newPassword: String

    private enum CodingKeys: String, CodingKey {
        case currentPassword = "current_password"
        case newPassword = "new_password"
    }

    public init(currentPassword: String, newPassword: String) {
        self.currentPassword = currentPassword
        self.newPassword = newPassword
    }
}

public struct YiceForgotPasswordRequest: Codable, Hashable, Sendable {
    public var email: String

    public init(email: String) {
        self.email = email
    }
}

public struct YiceResetPasswordRequest: Codable, Hashable, Sendable {
    public var token: String
    public var newPassword: String

    private enum CodingKeys: String, CodingKey {
        case token
        case newPassword = "new_password"
    }

    public init(token: String, newPassword: String) {
        self.token = token
        self.newPassword = newPassword
    }
}

public struct YiceAPITokenDTO: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var tokenPrefix: String?
    public var scopes: [String]
    public var createdAt: Int64?
    public var lastSeenAt: Int64?
    public var expiresAt: Int64?
    public var revokedAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case id, name, scopes
        case tokenPrefix = "token_prefix"
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case expiresAt = "expires_at"
        case revokedAt = "revoked_at"
    }
}

public struct YiceCreateAPITokenRequest: Codable, Hashable, Sendable {
    public var name: String
    /// `read` / `write`
    public var scopes: [String]
    public var expiresAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case name, scopes
        case expiresAt = "expires_at"
    }

    public init(name: String, scopes: [String] = ["read"], expiresAt: Int64? = nil) {
        self.name = name
        self.scopes = scopes
        self.expiresAt = expiresAt
    }
}

public struct YiceCreateAPITokenResponse: Codable, Hashable, Sendable {
    /// 明文只在创建时返回一次，服务端只存哈希与前缀。
    public var token: String
    public var apiToken: YiceAPITokenDTO?

    private enum CodingKeys: String, CodingKey {
        case token
        case apiToken = "api_token"
    }
}

// MARK: - 同步协议（§4.2）

/// 文档把 `op` 定义为字符串字段；客户端仅使用 `upsert` / `delete`，保留 RawRepresentable 便于与服务端对齐。
public struct SyncOp: RawRepresentable, Codable, Hashable, Sendable {
    public let rawValue: String

    public init(rawValue: String) {
        self.rawValue = rawValue
    }

    public static let upsert = SyncOp(rawValue: "upsert")
    public static let delete = SyncOp(rawValue: "delete")
}

/// 可同步实体类型：六类记录挂在 `item`，字典/重复/完成/清单/提醒/附件各自作为同步实体。
public enum SyncEntityKind: String, Codable, Hashable, Sendable, CaseIterable {
    case item
    case list
    case account
    case category
    case tag
    case itemTag = "item_tag"
    case recurrenceRule = "recurrence_rule"
    case recurrenceException = "recurrence_exception"
    case todoCompletion = "todo_completion"
    case todoChecklistItem = "todo_checklist_item"
    case reminder
    case attachment
}

public struct SyncMutation: Codable, Hashable, Sendable {
    public var opID: String
    public var kind: SyncEntityKind
    public var id: String
    public var op: SyncOp
    public var baseRev: Int64?
    public var data: JSONValue?

    private enum CodingKeys: String, CodingKey {
        case kind, id, op, data
        case opID = "op_id"
        case baseRev = "base_rev"
    }

    public init(
        opID: String,
        kind: SyncEntityKind,
        id: String,
        op: SyncOp,
        baseRev: Int64? = nil,
        data: JSONValue? = nil
    ) {
        self.opID = opID
        self.kind = kind
        self.id = id
        self.op = op
        self.baseRev = baseRev
        self.data = data
    }

    /// 固定输出 §4.2 定义的字段名与 null 形态，便于服务端严格按契约解析。
    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(opID, forKey: .opID)
        try container.encode(kind, forKey: .kind)
        try container.encode(id, forKey: .id)
        try container.encode(op, forKey: .op)
        if let baseRev {
            try container.encode(baseRev, forKey: .baseRev)
        } else {
            try container.encodeNil(forKey: .baseRev)
        }
        if let data {
            try container.encode(data, forKey: .data)
        } else {
            try container.encodeNil(forKey: .data)
        }
    }
}

public struct SyncPushRequest: Codable, Hashable, Sendable {
    public var mutations: [SyncMutation]

    public init(mutations: [SyncMutation]) {
        self.mutations = mutations
    }
}

public enum SyncPushStatus: String, Codable, Hashable, Sendable {
    case applied
    case conflict
    case rejected
}

public struct SyncPushResult: Codable, Hashable, Sendable {
    public var opID: String
    public var status: SyncPushStatus
    public var rev: Int64?
    public var error: String?
    public var current: JSONValue?

    private enum CodingKeys: String, CodingKey {
        case status, rev, error, current
        case opID = "op_id"
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(opID, forKey: .opID)
        try container.encode(status, forKey: .status)
        if let rev {
            try container.encode(rev, forKey: .rev)
        } else {
            try container.encodeNil(forKey: .rev)
        }
        if let error {
            try container.encode(error, forKey: .error)
        } else {
            try container.encodeNil(forKey: .error)
        }
        if let current {
            try container.encode(current, forKey: .current)
        } else {
            try container.encodeNil(forKey: .current)
        }
    }
}

public struct SyncPushResponse: Codable, Hashable, Sendable {
    public var projectionEpoch: Int64
    public var results: [SyncPushResult]

    private enum CodingKeys: String, CodingKey {
        case results
        case projectionEpoch = "projection_epoch"
    }
}

public struct SyncChange: Codable, Hashable, Sendable {
    public var seq: Int64
    public var kind: SyncEntityKind
    public var id: String
    public var rev: Int64
    public var op: SyncOp
    public var changedAt: Int64?
    public var data: JSONValue?

    private enum CodingKeys: String, CodingKey {
        case seq, kind, id, rev, op, data
        case changedAt = "changed_at"
    }

    public init(
        seq: Int64,
        kind: SyncEntityKind,
        id: String,
        rev: Int64,
        op: SyncOp,
        changedAt: Int64? = nil,
        data: JSONValue? = nil
    ) {
        self.seq = seq
        self.kind = kind
        self.id = id
        self.rev = rev
        self.op = op
        self.changedAt = changedAt
        self.data = data
    }
}

public struct SyncPullResponse: Codable, Hashable, Sendable {
    public var changes: [SyncChange]
    /// 下一页游标；仅当客户端提交本地事务后才持久化。
    public var nextCursor: Int64?
    public var projectionEpoch: Int64

    private enum CodingKeys: String, CodingKey {
        case changes
        case nextCursor = "next_cursor"
        case projectionEpoch = "projection_epoch"
    }

    public init(changes: [SyncChange], nextCursor: Int64?, projectionEpoch: Int64) {
        self.changes = changes
        self.nextCursor = nextCursor
        self.projectionEpoch = projectionEpoch
    }
}

public struct SyncBootstrapResponse: Codable, Hashable, Sendable {
    public var cursor: Int64
    public var projectionEpoch: Int64
    /// 单事务快照；形状与 pull 的 changes 一致，包含墓碑与全部可同步实体。
    public var changes: [SyncChange]

    private enum CodingKeys: String, CodingKey {
        case cursor, changes
        case projectionEpoch = "projection_epoch"
    }

    public init(cursor: Int64, projectionEpoch: Int64, changes: [SyncChange]) {
        self.cursor = cursor
        self.projectionEpoch = projectionEpoch
        self.changes = changes
    }
}

// MARK: - 记录类型与类型侧表（§2）

public enum YiceItemType: String, Codable, Hashable, Sendable, CaseIterable {
    case todo
    case memo
    case diary
    case event
    case ledgerEntry = "ledger_entry"
    case subscription
}

public struct SyncRecurrenceRuleData: Codable, Hashable, Sendable {
    public var itemID: String?
    /// DAILY / WEEKLY / MONTHLY / YEARLY
    public var freq: String
    public var interval: Int
    public var byday: [String]?
    public var count: Int?
    public var until: Int64?
    public var tz: String
    /// `skip`（日程/待办）或 `clamp`（订阅钳到月末）
    public var invalidDatePolicy: String?

    private enum CodingKeys: String, CodingKey {
        case freq, interval, byday, count, until, tz
        case itemID = "item_id"
        case invalidDatePolicy = "invalid_date_policy"
    }

    public init(
        itemID: String? = nil,
        freq: String,
        interval: Int = 1,
        byday: [String]? = nil,
        count: Int? = nil,
        until: Int64? = nil,
        tz: String,
        invalidDatePolicy: String? = nil
    ) {
        self.itemID = itemID
        self.freq = freq
        self.interval = interval
        self.byday = byday
        self.count = count
        self.until = until
        self.tz = tz
        self.invalidDatePolicy = invalidDatePolicy
    }
}

public struct SyncTodoData: Codable, Hashable, Sendable {
    public var listID: String?
    public var status: String?
    public var dueDate: String?
    public var dueAt: Int64?
    public var dueTZ: String?
    public var priority: Int?
    public var completedAt: Int64?
    public var recurrence: SyncRecurrenceRuleData?

    private enum CodingKeys: String, CodingKey {
        case status, priority, recurrence
        case listID = "list_id"
        case dueDate = "due_date"
        case dueAt = "due_at"
        case dueTZ = "due_tz"
        case completedAt = "completed_at"
    }

    public init(
        listID: String? = nil,
        status: String? = nil,
        dueDate: String? = nil,
        dueAt: Int64? = nil,
        dueTZ: String? = nil,
        priority: Int? = nil,
        completedAt: Int64? = nil,
        recurrence: SyncRecurrenceRuleData? = nil
    ) {
        self.listID = listID
        self.status = status
        self.dueDate = dueDate
        self.dueAt = dueAt
        self.dueTZ = dueTZ
        self.priority = priority
        self.completedAt = completedAt
        self.recurrence = recurrence
    }
}

public struct SyncDiaryData: Codable, Hashable, Sendable {
    public var ownerID: String?
    /// 本地日期 `YYYY-MM-DD`，同一 owner 唯一。
    public var diaryDate: String

    private enum CodingKeys: String, CodingKey {
        case ownerID = "owner_id"
        case diaryDate = "diary_date"
    }

    public init(ownerID: String? = nil, diaryDate: String) {
        self.ownerID = ownerID
        self.diaryDate = diaryDate
    }
}

public struct SyncEventData: Codable, Hashable, Sendable {
    public var startsAt: Int64?
    public var endsAt: Int64?
    public var startDate: String?
    public var endDate: String?
    public var allDay: Bool?
    public var tz: String?
    public var location: String?
    public var recurrence: SyncRecurrenceRuleData?

    private enum CodingKeys: String, CodingKey {
        case allDay = "all_day"
        case tz, location, recurrence
        case startsAt = "starts_at"
        case endsAt = "ends_at"
        case startDate = "start_date"
        case endDate = "end_date"
    }

    public init(
        startsAt: Int64? = nil,
        endsAt: Int64? = nil,
        startDate: String? = nil,
        endDate: String? = nil,
        allDay: Bool? = nil,
        tz: String? = nil,
        location: String? = nil,
        recurrence: SyncRecurrenceRuleData? = nil
    ) {
        self.startsAt = startsAt
        self.endsAt = endsAt
        self.startDate = startDate
        self.endDate = endDate
        self.allDay = allDay
        self.tz = tz
        self.location = location
        self.recurrence = recurrence
    }
}

public struct SyncLedgerEntryData: Codable, Hashable, Sendable {
    public var occurredDate: String
    /// `expense` / `income` / `transfer`
    public var direction: String
    public var amountMinor: Int64
    public var currency: String
    public var accountID: String?
    public var toAccountID: String?
    public var categoryID: String?
    public var subscriptionID: String?
    public var periodKey: String?
    public var voidedAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case direction, currency
        case occurredDate = "occurred_date"
        case amountMinor = "amount_minor"
        case accountID = "account_id"
        case toAccountID = "to_account_id"
        case categoryID = "category_id"
        case subscriptionID = "subscription_id"
        case periodKey = "period_key"
        case voidedAt = "voided_at"
    }

    public init(
        occurredDate: String,
        direction: String,
        amountMinor: Int64,
        currency: String,
        accountID: String? = nil,
        toAccountID: String? = nil,
        categoryID: String? = nil,
        subscriptionID: String? = nil,
        periodKey: String? = nil,
        voidedAt: Int64? = nil
    ) {
        self.occurredDate = occurredDate
        self.direction = direction
        self.amountMinor = amountMinor
        self.currency = currency
        self.accountID = accountID
        self.toAccountID = toAccountID
        self.categoryID = categoryID
        self.subscriptionID = subscriptionID
        self.periodKey = periodKey
        self.voidedAt = voidedAt
    }
}

public struct SyncSubscriptionTermData: Codable, Hashable, Sendable {
    public var id: String?
    public var subscriptionID: String?
    public var effectiveFrom: String
    public var amountMinor: Int64
    public var currency: String
    public var freq: String
    public var interval: Int
    public var billingDay: Int?
    public var monthEndPolicy: String?
    public var tz: String?

    private enum CodingKeys: String, CodingKey {
        case id, currency, freq, interval, tz
        case subscriptionID = "subscription_id"
        case effectiveFrom = "effective_from"
        case amountMinor = "amount_minor"
        case billingDay = "billing_day"
        case monthEndPolicy = "month_end_policy"
    }

    public init(
        id: String? = nil,
        subscriptionID: String? = nil,
        effectiveFrom: String,
        amountMinor: Int64,
        currency: String,
        freq: String,
        interval: Int = 1,
        billingDay: Int? = nil,
        monthEndPolicy: String? = nil,
        tz: String? = nil
    ) {
        self.id = id
        self.subscriptionID = subscriptionID
        self.effectiveFrom = effectiveFrom
        self.amountMinor = amountMinor
        self.currency = currency
        self.freq = freq
        self.interval = interval
        self.billingDay = billingDay
        self.monthEndPolicy = monthEndPolicy
        self.tz = tz
    }
}

public struct SyncSubscriptionData: Codable, Hashable, Sendable {
    public var status: String?
    public var startDate: String?
    public var endDate: String?
    public var tz: String?
    public var accountID: String?
    public var categoryID: String?
    public var terms: [SyncSubscriptionTermData]?

    private enum CodingKeys: String, CodingKey {
        case status, tz, terms
        case startDate = "start_date"
        case endDate = "end_date"
        case accountID = "account_id"
        case categoryID = "category_id"
    }

    public init(
        status: String? = nil,
        startDate: String? = nil,
        endDate: String? = nil,
        tz: String? = nil,
        accountID: String? = nil,
        categoryID: String? = nil,
        terms: [SyncSubscriptionTermData]? = nil
    ) {
        self.status = status
        self.startDate = startDate
        self.endDate = endDate
        self.tz = tz
        self.accountID = accountID
        self.categoryID = categoryID
        self.terms = terms
    }
}

/// 同步实体 `kind == item` 的 `data`。共用字段来自 `yice_items`，类型字段来自对应侧表。
public struct SyncItemData: Codable, Hashable, Sendable {
    public var id: String
    public var type: YiceItemType
    public var title: String
    public var bodyMd: String
    public var createdAt: Int64
    public var updatedAt: Int64
    public var deletedAt: Int64?
    public var rev: Int64
    public var todo: SyncTodoData?
    public var diary: SyncDiaryData?
    public var event: SyncEventData?
    public var ledgerEntry: SyncLedgerEntryData?
    public var subscription: SyncSubscriptionData?
    public var recurrence: SyncRecurrenceRuleData?

    private enum CodingKeys: String, CodingKey {
        case id, type, title, rev, todo, diary, event, recurrence
        case bodyMd = "body_md"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case deletedAt = "deleted_at"
        case ledgerEntry = "ledger_entry"
        case subscription
    }

    public init(
        id: String,
        type: YiceItemType,
        title: String,
        bodyMd: String = "",
        createdAt: Int64,
        updatedAt: Int64,
        deletedAt: Int64? = nil,
        rev: Int64 = 0,
        todo: SyncTodoData? = nil,
        diary: SyncDiaryData? = nil,
        event: SyncEventData? = nil,
        ledgerEntry: SyncLedgerEntryData? = nil,
        subscription: SyncSubscriptionData? = nil,
        recurrence: SyncRecurrenceRuleData? = nil
    ) {
        self.id = id
        self.type = type
        self.title = title
        self.bodyMd = bodyMd
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
        self.rev = rev
        self.todo = todo
        self.diary = diary
        self.event = event
        self.ledgerEntry = ledgerEntry
        self.subscription = subscription
        self.recurrence = recurrence
    }
}

// MARK: - 其余可同步实体（§2.2 / §7 / §10.4）

public struct SyncListData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var name: String
    public var position: Int
    public var archivedAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, position, rev
        case ownerID = "owner_id"
        case archivedAt = "archived_at"
        case deletedAt = "deleted_at"
    }
}

public struct SyncAccountData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var name: String
    public var kind: String
    public var currency: String
    public var openingBalanceMinor: Int64
    public var archivedAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, kind, currency, rev
        case ownerID = "owner_id"
        case openingBalanceMinor = "opening_balance_minor"
        case archivedAt = "archived_at"
        case deletedAt = "deleted_at"
    }
}

public struct SyncCategoryData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var name: String
    public var direction: String
    public var parentID: String?
    public var archivedAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, direction, rev
        case ownerID = "owner_id"
        case parentID = "parent_id"
        case archivedAt = "archived_at"
        case deletedAt = "deleted_at"
    }
}

public struct SyncTagData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var name: String
    public var archivedAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, rev
        case ownerID = "owner_id"
        case archivedAt = "archived_at"
        case deletedAt = "deleted_at"
    }
}

public struct SyncItemTagData: Codable, Hashable, Sendable {
    public var itemID: String
    public var tagID: String
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case rev
        case itemID = "item_id"
        case tagID = "tag_id"
    }
}

public struct SyncRecurrenceExceptionData: Codable, Hashable, Sendable {
    public var itemID: String
    public var occurrenceKey: String
    /// `skip` / `override`
    public var action: String
    public var overrideStartsAt: Int64?
    public var overrideEndsAt: Int64?
    public var overrideStartDate: String?
    public var overrideEndDate: String?
    public var overrideAllDay: Bool?
    public var tz: String?
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case action, tz, rev
        case itemID = "item_id"
        case occurrenceKey = "occurrence_key"
        case overrideStartsAt = "override_starts_at"
        case overrideEndsAt = "override_ends_at"
        case overrideStartDate = "override_start_date"
        case overrideEndDate = "override_end_date"
        case overrideAllDay = "override_all_day"
    }
}

public struct SyncTodoCompletionData: Codable, Hashable, Sendable {
    public var itemID: String
    public var occurrenceKey: String
    public var completedAt: Int64
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case rev
        case itemID = "item_id"
        case occurrenceKey = "occurrence_key"
        case completedAt = "completed_at"
    }
}

public struct SyncTodoChecklistItemData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var itemID: String
    public var title: String
    public var done: Bool
    public var position: Int
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, title, done, position, rev
        case ownerID = "owner_id"
        case itemID = "item_id"
        case deletedAt = "deleted_at"
    }
}

/// 提醒定义（`yice_reminders`），可同步实体；`jobs` / `deliveries` 是服务端运行态，不进入同步流。
public struct SyncReminderData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var itemID: String
    /// `relative` / `clock`
    public var triggerType: String
    /// `start` / `end` / `due`
    public var anchor: String
    public var offsetSec: Int?
    public var timeOfDay: String?
    public var channelsMask: Int
    public var enabled: Bool
    public var createdAt: Int64?
    public var updatedAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, anchor, enabled, rev
        case ownerID = "owner_id"
        case itemID = "item_id"
        case triggerType = "trigger_type"
        case offsetSec = "offset_sec"
        case timeOfDay = "time_of_day"
        case channelsMask = "channels_mask"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case deletedAt = "deleted_at"
    }
}

public struct SyncAttachmentData: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var itemID: String
    public var kind: String
    public var fileName: String
    public var mime: String
    public var sizeBytes: Int
    public var sha256: String
    public var storageKey: String?
    public var width: Int?
    public var height: Int?
    public var createdAt: Int64?
    public var deletedAt: Int64?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, kind, mime, width, height, rev
        case ownerID = "owner_id"
        case itemID = "item_id"
        case fileName = "file_name"
        case sizeBytes = "size_bytes"
        case sha256
        case storageKey = "storage_key"
        case createdAt = "created_at"
        case deletedAt = "deleted_at"
    }
}

// MARK: - 提醒 API DTO（§7）

public struct YiceReminderCreateRequest: Codable, Hashable, Sendable {
    public var itemID: String
    public var triggerType: String
    public var anchor: String
    public var offsetSec: Int?
    public var timeOfDay: String?
    public var channelsMask: Int
    public var enabled: Bool

    private enum CodingKeys: String, CodingKey {
        case anchor, enabled
        case itemID = "item_id"
        case triggerType = "trigger_type"
        case offsetSec = "offset_sec"
        case timeOfDay = "time_of_day"
        case channelsMask = "channels_mask"
    }

    public init(
        itemID: String,
        triggerType: String,
        anchor: String,
        offsetSec: Int? = nil,
        timeOfDay: String? = nil,
        channelsMask: Int = 0,
        enabled: Bool = true
    ) {
        self.itemID = itemID
        self.triggerType = triggerType
        self.anchor = anchor
        self.offsetSec = offsetSec
        self.timeOfDay = timeOfDay
        self.channelsMask = channelsMask
        self.enabled = enabled
    }
}

public struct YiceReminderUpdateRequest: Codable, Hashable, Sendable {
    public var triggerType: String?
    public var anchor: String?
    public var offsetSec: Int?
    public var timeOfDay: String?
    public var channelsMask: Int?
    public var enabled: Bool?

    private enum CodingKeys: String, CodingKey {
        case anchor, enabled
        case triggerType = "trigger_type"
        case offsetSec = "offset_sec"
        case timeOfDay = "time_of_day"
        case channelsMask = "channels_mask"
    }

    public init(
        triggerType: String? = nil,
        anchor: String? = nil,
        offsetSec: Int? = nil,
        timeOfDay: String? = nil,
        channelsMask: Int? = nil,
        enabled: Bool? = nil
    ) {
        self.triggerType = triggerType
        self.anchor = anchor
        self.offsetSec = offsetSec
        self.timeOfDay = timeOfDay
        self.channelsMask = channelsMask
        self.enabled = enabled
    }
}

/// `yice_user_settings` 中与通知/静默/时区相关的字段。
public struct YiceNotificationSettings: Codable, Hashable, Sendable {
    public var timezone: String?
    public var locale: String?
    public var notifyEmail: String?
    public var quietHoursEnabled: Bool?
    public var quietStartMin: Int?
    public var quietEndMin: Int?
    public var defaultChannelsMask: Int?
    public var includeContent: Bool?
    public var updatedAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case timezone, locale
        case notifyEmail = "notify_email"
        case quietHoursEnabled = "quiet_hours_enabled"
        case quietStartMin = "quiet_start_min"
        case quietEndMin = "quiet_end_min"
        case defaultChannelsMask = "default_channels_mask"
        case includeContent = "include_content"
        case updatedAt = "updated_at"
    }

    public init(
        timezone: String? = nil,
        locale: String? = nil,
        notifyEmail: String? = nil,
        quietHoursEnabled: Bool? = nil,
        quietStartMin: Int? = nil,
        quietEndMin: Int? = nil,
        defaultChannelsMask: Int? = nil,
        includeContent: Bool? = nil,
        updatedAt: Int64? = nil
    ) {
        self.timezone = timezone
        self.locale = locale
        self.notifyEmail = notifyEmail
        self.quietHoursEnabled = quietHoursEnabled
        self.quietStartMin = quietStartMin
        self.quietEndMin = quietEndMin
        self.defaultChannelsMask = defaultChannelsMask
        self.includeContent = includeContent
        self.updatedAt = updatedAt
    }
}

public struct YiceBarkDeviceDTO: Codable, Hashable, Sendable {
    public var id: String
    public var ownerID: String?
    public var label: String
    public var serverURL: String?
    public var enabled: Bool
    public var lastOKAt: Int64?
    public var lastErrorCode: String?
    public var createdAt: Int64?
    public var updatedAt: Int64?

    private enum CodingKeys: String, CodingKey {
        case id, label, enabled
        case ownerID = "owner_id"
        case serverURL = "server_url"
        case lastOKAt = "last_ok_at"
        case lastErrorCode = "last_error_code"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }
}

public struct YiceBarkDeviceCreateRequest: Codable, Hashable, Sendable {
    public var label: String
    public var serverURL: String?
    public var deviceKey: String
    public var enabled: Bool

    private enum CodingKeys: String, CodingKey {
        case label, enabled
        case serverURL = "server_url"
        case deviceKey = "device_key"
    }

    public init(label: String, serverURL: String? = nil, deviceKey: String, enabled: Bool = true) {
        self.label = label
        self.serverURL = serverURL
        self.deviceKey = deviceKey
        self.enabled = enabled
    }
}

public struct YiceBarkDeviceUpdateRequest: Codable, Hashable, Sendable {
    public var label: String?
    public var serverURL: String?
    public var deviceKey: String?
    public var enabled: Bool?

    private enum CodingKeys: String, CodingKey {
        case label, enabled
        case serverURL = "server_url"
        case deviceKey = "device_key"
    }

    public init(
        label: String? = nil,
        serverURL: String? = nil,
        deviceKey: String? = nil,
        enabled: Bool? = nil
    ) {
        self.label = label
        self.serverURL = serverURL
        self.deviceKey = deviceKey
        self.enabled = enabled
    }
}

// MARK: - 快速输入解析（§4.3）

public struct QuickInputParseRequest: Codable, Hashable, Sendable {
    public var text: String
    /// 客户端当前时刻（UTC 毫秒），相对日期按客户端时间解析。
    public var now: Int64
    /// IANA 时区标识。
    public var tz: String

    public init(text: String, now: Int64, tz: String) {
        self.text = text
        self.now = now
        self.tz = tz
    }
}

public struct QuickInputRRule: Codable, Hashable, Sendable {
    public var freq: String
    public var interval: Int?
    public var byday: [String]?
    public var count: Int?
    public var until: Int64?
}

public struct QuickInputCandidate: Codable, Hashable, Sendable {
    public var type: YiceItemType?
    public var title: String?
    public var date: String?
    public var time: String?
    public var dateTime: Int64?
    public var allDay: Bool?
    public var tz: String?
    public var rrule: QuickInputRRule?
    public var amountMinor: Int64?
    public var currency: String?
    public var direction: String?
    public var fields: JSONValue?
    public var missing: [String]?
    public var confidence: Double?

    private enum CodingKeys: String, CodingKey {
        case type, title, date, time, tz, rrule, currency, direction, fields, missing, confidence
        case dateTime = "date_time"
        case allDay = "all_day"
        case amountMinor = "amount_minor"
    }
}

public struct QuickInputParseResponse: Codable, Hashable, Sendable {
    public var candidates: [QuickInputCandidate]
    public var missing: [String]
    public var confidence: Double
    public var parserVersion: String

    private enum CodingKeys: String, CodingKey {
        case candidates, missing, confidence
        case parserVersion = "parser_version"
    }
}

// MARK: - 导出（§11.2）

public enum YiceExportKind: String, CaseIterable, Hashable, Sendable {
    case json
    case ledgerCSV
    case subscriptionsCSV
    case todosCSV
    case ical

    public var path: String {
        switch self {
        case .json: return "/export/json"
        case .ledgerCSV: return "/export/ledger.csv"
        case .subscriptionsCSV: return "/export/subscriptions.csv"
        case .todosCSV: return "/export/todos.csv"
        case .ical: return "/export/ical"
        }
    }

    public var defaultFilename: String {
        switch self {
        case .json: return "yice-export.json"
        case .ledgerCSV: return "ledger_entries.csv"
        case .subscriptionsCSV: return "subscriptions.csv"
        case .todosCSV: return "todos.csv"
        case .ical: return "yice.ics"
        }
    }

    public var contentType: String {
        switch self {
        case .json: return "application/json"
        case .ledgerCSV, .subscriptionsCSV, .todosCSV: return "text/csv"
        case .ical: return "text/calendar"
        }
    }
}

public struct YiceExportFile: Hashable, Sendable {
    public let kind: YiceExportKind
    public let data: Data
    public let contentType: String
    public let cacheControl: String?
    public let suggestedFilename: String

    public init(kind: YiceExportKind, data: Data, contentType: String, cacheControl: String?, suggestedFilename: String) {
        self.kind = kind
        self.data = data
        self.contentType = contentType
        self.cacheControl = cacheControl
        self.suggestedFilename = suggestedFilename
    }
}
