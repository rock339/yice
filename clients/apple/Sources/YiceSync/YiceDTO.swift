import Foundation
import YiceDomain

// MARK: - 列表包络（{"<plural>":[...],"total","limit","offset"}）

/// 文档 §4 约定：列表响应为 `{"<plural>":[...],"total":N,"limit":..,"offset":..}`。
/// 使用动态键解析具体复数键，不再使用 `data + meta` 游标包络。
public struct YiceCollection<T: Decodable & Sendable>: Decodable, Sendable {
    public var items: [T]
    public var total: Int?
    public var limit: Int?
    public var offset: Int?

    private struct DynamicKey: CodingKey {
        var stringValue: String
        var intValue: Int?

        init?(stringValue: String) { self.stringValue = stringValue }
        init?(intValue: Int) {
            self.intValue = intValue
            self.stringValue = "\(intValue)"
        }
    }

    public init(items: [T], total: Int? = nil, limit: Int? = nil, offset: Int? = nil) {
        self.items = items
        self.total = total
        self.limit = limit
        self.offset = offset
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicKey.self)
        total = try container.decodeIfPresent(Int.self, forKey: DynamicKey(stringValue: "total")!)
        limit = try container.decodeIfPresent(Int.self, forKey: DynamicKey(stringValue: "limit")!)
        offset = try container.decodeIfPresent(Int.self, forKey: DynamicKey(stringValue: "offset")!)

        var decoded: [T] = []
        for key in container.allKeys {
            if key.stringValue == "total" || key.stringValue == "limit" || key.stringValue == "offset" {
                continue
            }
            if let value = try? container.decode([T].self, forKey: key) {
                decoded = value
                break
            }
        }
        items = decoded
    }
}

// MARK: - 账户与会话（§2）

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
    public var token: String
    public var username: String
    public var email: String?
    public var password: String
    public var clientKind: YiceClientKind?
    public var deviceName: String?

    private enum CodingKeys: String, CodingKey {
        case token, username, email, password
        case clientKind = "client_kind"
        case deviceName = "device_name"
    }

    public init(
        token: String,
        username: String,
        email: String? = nil,
        password: String,
        clientKind: YiceClientKind? = nil,
        deviceName: String? = nil
    ) {
        self.token = token
        self.username = username
        self.email = email
        self.password = password
        self.clientKind = clientKind
        self.deviceName = deviceName
    }
}

public struct YiceLoginRequest: Codable, Hashable, Sendable {
    public var username: String?
    public var email: String?
    public var password: String
    public var clientKind: YiceClientKind
    public var deviceName: String?

    private enum CodingKeys: String, CodingKey {
        case username, email, password
        case clientKind = "client_kind"
        case deviceName = "device_name"
    }

    public init(
        username: String? = nil,
        email: String? = nil,
        password: String,
        clientKind: YiceClientKind = .ios,
        deviceName: String? = nil
    ) {
        self.username = username
        self.email = email
        self.password = password
        self.clientKind = clientKind
        self.deviceName = deviceName
    }
}

public struct YiceUserDTO: Codable, Hashable, Sendable {
    public var id: String
    public var username: String
    public var email: String?
    public var role: String?
    public var status: String?
    public var createdAt: YiceTimestamp?
    public var updatedAt: YiceTimestamp?
    public var passwordChangedAt: YiceTimestamp?
    public var disabledAt: YiceTimestamp?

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
    public var csrfToken: String?
    public var current: Bool?
    public var createdAt: YiceTimestamp?
    public var lastSeenAt: YiceTimestamp?
    public var expiresAt: YiceTimestamp?
    public var revokedAt: YiceTimestamp?
    public var revokeReason: String?

    private enum CodingKeys: String, CodingKey {
        case id, ip, current
        case userID = "user_id"
        case clientKind = "client_kind"
        case deviceName = "device_name"
        case userAgent = "user_agent"
        case csrfToken = "csrf_token"
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case expiresAt = "expires_at"
        case revokedAt = "revoked_at"
        case revokeReason = "revoke_reason"
    }
}

public struct YiceAuthSessionResponse: Codable, Hashable, Sendable {
    /// 原生客户端（ios/macos）返回 Bearer token；web 会话通过 Cookie + csrf_token。
    public var token: String?
    public var user: YiceUserDTO?
    public var session: YiceSessionDTO?
    public var csrfToken: String?

    private enum CodingKeys: String, CodingKey {
        case token, user, session
        case csrfToken = "csrf_token"
    }

    public init(
        token: String? = nil,
        user: YiceUserDTO? = nil,
        session: YiceSessionDTO? = nil,
        csrfToken: String? = nil
    ) {
        self.token = token
        self.user = user
        self.session = session
        self.csrfToken = csrfToken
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
    /// 文档 §2.4：范围字符串 `read` 或 `write`。
    public var scopes: String
    public var createdAt: YiceTimestamp?
    public var lastSeenAt: YiceTimestamp?
    public var expiresAt: YiceTimestamp?
    public var revokedAt: YiceTimestamp?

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
    /// 文档 §2.4：`read` 或 `write`，默认 `write`。
    public var scopes: String
    /// 文档 §2.4：默认 90 天，最大 365 天。
    public var expiresInDays: Int

    private enum CodingKeys: String, CodingKey {
        case name, scopes
        case expiresInDays = "expires_in_days"
    }

    public init(name: String, scopes: String = "write", expiresInDays: Int = 90) {
        self.name = name
        self.scopes = scopes
        self.expiresInDays = expiresInDays
    }
}

public struct YiceCreateAPITokenResponse: Codable, Hashable, Sendable {
    /// 文档 §2.4：`201 {"token":{...},"secret":"yice_pat_..."}`。
    public var token: YiceAPITokenDTO
    public var secret: String
}

// MARK: - 同步协议（§6）

/// 文档把 `op` 定义为字符串字段；客户端仅使用 `upsert` / `delete`，保留 RawRepresentable 便于与服务端对齐。
public struct SyncOp: RawRepresentable, Codable, Hashable, Sendable {
    public let rawValue: String

    public init(rawValue: String) {
        self.rawValue = rawValue
    }

    public static let upsert = SyncOp(rawValue: "upsert")
    public static let delete = SyncOp(rawValue: "delete")
}

/// 可同步实体类型：六类记录挂在 `item`，字典/按次完成/例外/提醒/附件各自作为同步实体。
/// 文档 §6：标签、重复规则、订阅条款并入 `item`，不存在独立的 item_tag / recurrence_rule / todo_checklist_item。
public enum SyncEntityKind: String, Codable, Hashable, Sendable, CaseIterable {
    case item
    case list
    case account
    case category
    case tag
    case recurrenceException = "recurrence_exception"
    case todoCompletion = "todo_completion"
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

    /// 固定输出 §6.3 定义的字段名与 null 形态：新建时 `base_rev` 必须为数字 `0`。
    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(opID, forKey: .opID)
        try container.encode(kind, forKey: .kind)
        try container.encode(id, forKey: .id)
        try container.encode(op, forKey: .op)
        try container.encode(baseRev ?? 0, forKey: .baseRev)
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
    public var changedAt: YiceTimestamp?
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
        changedAt: YiceTimestamp? = nil,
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
    public var cursor: Int64
    public var nextCursor: Int64?
    public var hasMore: Bool
    public var projectionEpoch: Int64
    public var changes: [SyncChange]

    private enum CodingKeys: String, CodingKey {
        case cursor, changes
        case nextCursor = "next_cursor"
        case hasMore = "has_more"
        case projectionEpoch = "projection_epoch"
    }

    public init(
        cursor: Int64,
        nextCursor: Int64?,
        hasMore: Bool,
        projectionEpoch: Int64,
        changes: [SyncChange]
    ) {
        self.cursor = cursor
        self.nextCursor = nextCursor
        self.hasMore = hasMore
        self.projectionEpoch = projectionEpoch
        self.changes = changes
    }
}

/// 文档 §6.2 快照实体：`{kind,id,rev,data}`（无 seq/op/changed_at）。
public struct SyncBootstrapEntity: Codable, Hashable, Sendable {
    public var kind: SyncEntityKind
    public var id: String
    public var rev: Int64
    public var data: JSONValue?

    public init(kind: SyncEntityKind, id: String, rev: Int64, data: JSONValue? = nil) {
        self.kind = kind
        self.id = id
        self.rev = rev
        self.data = data
    }
}

public struct SyncBootstrapResponse: Codable, Hashable, Sendable {
    public var cursor: Int64
    public var projectionEpoch: Int64
    public var entities: [SyncBootstrapEntity]

    private enum CodingKeys: String, CodingKey {
        case cursor, entities
        case projectionEpoch = "projection_epoch"
    }

    public init(cursor: Int64, projectionEpoch: Int64, entities: [SyncBootstrapEntity]) {
        self.cursor = cursor
        self.projectionEpoch = projectionEpoch
        self.entities = entities
    }
}

// MARK: - 记录类型与类型侧表（§3）

public enum YiceItemType: String, Codable, Hashable, Sendable, CaseIterable {
    case todo
    case memo
    case diary
    case event
    case ledgerEntry = "ledger_entry"
    case subscription
}

public struct SyncRecurrenceRuleData: Codable, Hashable, Sendable {
    /// DAILY / WEEKLY / MONTHLY / YEARLY
    public var freq: String
    public var interval: Int
    public var byday: [String]?
    public var count: Int?
    /// 文档 §13.8：接受日期或 RFC 3339 时间戳。
    public var until: YiceTimestamp?
    public var tz: String
    /// `skip`（日程/待办）或 `clamp`（订阅钳到月末）
    public var invalidDatePolicy: String?

    private enum CodingKeys: String, CodingKey {
        case freq, interval, byday, count, until, tz
        case invalidDatePolicy = "invalid_date_policy"
    }

    public init(
        freq: String,
        interval: Int = 1,
        byday: [String]? = nil,
        count: Int? = nil,
        until: YiceTimestamp? = nil,
        tz: String,
        invalidDatePolicy: String? = nil
    ) {
        self.freq = freq
        self.interval = interval
        self.byday = byday
        self.count = count
        self.until = until
        self.tz = tz
        self.invalidDatePolicy = invalidDatePolicy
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
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case id, currency, freq, interval, tz, rev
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
        tz: String? = nil,
        rev: Int64? = nil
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
        self.rev = rev
    }
}

/// 同步实体 `kind == item` 的 `data`。
/// 与服务端 `ItemCommon` + 类型侧表一致：公共字段与类型字段都扁平展开在同一个对象上，
/// 标签通过 `tag_ids`、重复规则通过 `recurrence` 并入 item。
public struct SyncItemData: Codable, Hashable, Sendable {
    // 公共字段（yice_items）
    public var id: String
    public var type: YiceItemType
    public var title: String
    public var bodyMd: String
    public var tagIDs: [String]?
    public var createdAt: YiceTimestamp
    public var updatedAt: YiceTimestamp
    public var deletedAt: YiceTimestamp?
    public var rev: Int64

    // todo 侧表
    public var listID: String?
    public var status: String?
    public var dueDate: String?
    public var dueAt: YiceTimestamp?
    public var dueTZ: String?
    public var priority: Int?
    public var completedAt: YiceTimestamp?

    // diary 侧表
    public var diaryDate: String?

    // event / subscription 共用日期与状态字段
    public var startsAt: YiceTimestamp?
    public var endsAt: YiceTimestamp?
    public var startDate: String?
    public var endDate: String?
    public var allDay: Bool?
    public var tz: String?
    public var location: String?

    // ledger_entry 侧表
    public var occurredDate: String?
    /// `expense` / `income`
    public var direction: String?
    public var amountMinor: Int64?
    public var currency: String?
    public var accountID: String?
    public var toAccountID: String?
    public var categoryID: String?
    public var subscriptionID: String?
    public var periodKey: String?
    public var voidedAt: YiceTimestamp?

    // subscription 侧表
    public var terms: [SyncSubscriptionTermData]?
    public var currentTerm: SyncSubscriptionTermData?

    // 重复规则（待办/日程）
    public var recurrence: SyncRecurrenceRuleData?

    private enum CodingKeys: String, CodingKey {
        case id, type, title, rev, status, priority, tz, location, currency, direction, terms, recurrence
        case bodyMd = "body_md"
        case tagIDs = "tag_ids"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case deletedAt = "deleted_at"
        case listID = "list_id"
        case dueDate = "due_date"
        case dueAt = "due_at"
        case dueTZ = "due_tz"
        case completedAt = "completed_at"
        case diaryDate = "diary_date"
        case startsAt = "starts_at"
        case endsAt = "ends_at"
        case startDate = "start_date"
        case endDate = "end_date"
        case allDay = "all_day"
        case occurredDate = "occurred_date"
        case amountMinor = "amount_minor"
        case accountID = "account_id"
        case toAccountID = "to_account_id"
        case categoryID = "category_id"
        case subscriptionID = "subscription_id"
        case periodKey = "period_key"
        case voidedAt = "voided_at"
        case currentTerm = "current_term"
    }

    public init(
        id: String,
        type: YiceItemType,
        title: String,
        bodyMd: String = "",
        tagIDs: [String]? = nil,
        createdAt: YiceTimestamp,
        updatedAt: YiceTimestamp,
        deletedAt: YiceTimestamp? = nil,
        rev: Int64 = 0,
        listID: String? = nil,
        status: String? = nil,
        dueDate: String? = nil,
        dueAt: YiceTimestamp? = nil,
        dueTZ: String? = nil,
        priority: Int? = nil,
        completedAt: YiceTimestamp? = nil,
        diaryDate: String? = nil,
        startsAt: YiceTimestamp? = nil,
        endsAt: YiceTimestamp? = nil,
        startDate: String? = nil,
        endDate: String? = nil,
        allDay: Bool? = nil,
        tz: String? = nil,
        location: String? = nil,
        occurredDate: String? = nil,
        direction: String? = nil,
        amountMinor: Int64? = nil,
        currency: String? = nil,
        accountID: String? = nil,
        toAccountID: String? = nil,
        categoryID: String? = nil,
        subscriptionID: String? = nil,
        periodKey: String? = nil,
        voidedAt: YiceTimestamp? = nil,
        terms: [SyncSubscriptionTermData]? = nil,
        currentTerm: SyncSubscriptionTermData? = nil,
        recurrence: SyncRecurrenceRuleData? = nil
    ) {
        self.id = id
        self.type = type
        self.title = title
        self.bodyMd = bodyMd
        self.tagIDs = tagIDs
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
        self.rev = rev
        self.listID = listID
        self.status = status
        self.dueDate = dueDate
        self.dueAt = dueAt
        self.dueTZ = dueTZ
        self.priority = priority
        self.completedAt = completedAt
        self.diaryDate = diaryDate
        self.startsAt = startsAt
        self.endsAt = endsAt
        self.startDate = startDate
        self.endDate = endDate
        self.allDay = allDay
        self.tz = tz
        self.location = location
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
        self.terms = terms
        self.currentTerm = currentTerm
        self.recurrence = recurrence
    }
}

// MARK: - 其余可同步实体（§3 / §8 / §4.8）

public struct SyncListData: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var position: Int
    public var archivedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, position, rev
        case archivedAt = "archived_at"
    }
}

public struct SyncAccountData: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var kind: String
    public var currency: String
    public var openingBalanceMinor: Int64
    public var archivedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, kind, currency, rev
        case openingBalanceMinor = "opening_balance_minor"
        case archivedAt = "archived_at"
    }
}

public struct SyncCategoryData: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var direction: String
    public var parentID: String?
    public var archivedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, direction, rev
        case parentID = "parent_id"
        case archivedAt = "archived_at"
    }
}

public struct SyncTagData: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var archivedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, name, rev
        case archivedAt = "archived_at"
    }
}

public struct SyncRecurrenceExceptionData: Codable, Hashable, Sendable {
    public var itemID: String
    public var occurrenceKey: String
    /// `skip` / `override`
    public var action: String
    public var overrideStartsAt: YiceTimestamp?
    public var overrideEndsAt: YiceTimestamp?
    public var overrideStartDate: String?
    public var overrideEndDate: String?
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case action, rev
        case itemID = "item_id"
        case occurrenceKey = "occurrence_key"
        case overrideStartsAt = "override_starts_at"
        case overrideEndsAt = "override_ends_at"
        case overrideStartDate = "override_start_date"
        case overrideEndDate = "override_end_date"
    }
}

public struct SyncTodoCompletionData: Codable, Hashable, Sendable {
    public var itemID: String
    public var occurrenceKey: String
    public var completedAt: YiceTimestamp
    public var rev: Int64?

    private enum CodingKeys: String, CodingKey {
        case rev
        case itemID = "item_id"
        case occurrenceKey = "occurrence_key"
        case completedAt = "completed_at"
    }
}

/// 提醒定义（`yice_reminders`），可同步实体；`jobs` / `deliveries` 是服务端运行态，不进入同步流。
public struct SyncReminderData: Codable, Hashable, Sendable {
    public var id: String
    public var itemID: String
    /// `relative` / `clock`
    public var triggerType: String
    /// `start` / `end` / `due`
    public var anchor: String
    public var offsetSec: Int?
    public var timeOfDay: String?
    public var channelsMask: Int
    public var enabled: Bool
    public var createdAt: YiceTimestamp?
    public var updatedAt: YiceTimestamp?
    public var deletedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, anchor, enabled, rev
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
    public var itemID: String
    public var kind: String
    public var fileName: String
    public var mime: String
    public var sizeBytes: Int
    public var sha256: String
    public var storageKey: String?
    public var width: Int?
    public var height: Int?
    public var createdAt: YiceTimestamp?
    public var deletedAt: YiceTimestamp?
    public var rev: Int64

    private enum CodingKeys: String, CodingKey {
        case id, kind, mime, width, height, rev
        case itemID = "item_id"
        case fileName = "file_name"
        case sizeBytes = "size_bytes"
        case sha256
        case storageKey = "storage_key"
        case createdAt = "created_at"
        case deletedAt = "deleted_at"
    }
}

// MARK: - 提醒 API DTO（§8）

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
    public var updatedAt: YiceTimestamp?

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
        updatedAt: YiceTimestamp? = nil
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

public struct YiceSMTPStatus: Codable, Hashable, Sendable {
    public var configured: Bool?
    public var enabled: Bool?
    public var fromAddress: String?
    public var passwordSet: Bool?

    private enum CodingKeys: String, CodingKey {
        case configured, enabled
        case fromAddress = "from_address"
        case passwordSet = "password_set"
    }
}

/// 文档 §8.3：`GET /me/notification-channels` 返回对象而非数组。
public struct YiceNotificationChannelsResponse: Codable, Hashable, Sendable {
    public var smtp: YiceSMTPStatus?
    public var barkDevices: [YiceBarkDeviceDTO]
    public var userSettings: YiceNotificationSettings?

    private enum CodingKeys: String, CodingKey {
        case smtp
        case barkDevices = "bark_devices"
        case userSettings = "user_settings"
    }

    public init(
        smtp: YiceSMTPStatus? = nil,
        barkDevices: [YiceBarkDeviceDTO] = [],
        userSettings: YiceNotificationSettings? = nil
    ) {
        self.smtp = smtp
        self.barkDevices = barkDevices
        self.userSettings = userSettings
    }
}

public struct YiceBarkDeviceDTO: Codable, Hashable, Sendable {
    public var id: String
    public var label: String
    public var serverURL: String?
    public var enabled: Bool
    public var deviceKeySet: Bool?
    public var lastOKAt: YiceTimestamp?
    public var lastErrorCode: String?
    public var createdAt: YiceTimestamp?
    public var updatedAt: YiceTimestamp?

    private enum CodingKeys: String, CodingKey {
        case id, label, enabled
        case serverURL = "server_url"
        case deviceKeySet = "device_key_set"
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

// MARK: - 快速输入解析（§7.2）

public struct QuickInputParseRequest: Codable, Hashable, Sendable {
    public var text: String
    /// 客户端当前时刻（RFC 3339 UTC）。
    public var now: YiceTimestamp
    /// IANA 时区标识。
    public var tz: String

    public init(text: String, now: YiceTimestamp, tz: String) {
        self.text = text
        self.now = now
        self.tz = tz
    }

    public init(text: String, now: Date, tz: String) {
        self.text = text
        self.now = YiceTimestamp(date: now)
        self.tz = tz
    }
}

/// 文档 §7.2 候选形状：`{type, confidence, fields, missing, remaining_text}`。
public struct QuickInputCandidate: Codable, Hashable, Sendable {
    public var type: YiceItemType?
    public var confidence: Double?
    public var fields: JSONValue?
    public var missing: [String]?
    public var remainingText: String?

    private enum CodingKeys: String, CodingKey {
        case type, confidence, fields, missing
        case remainingText = "remaining_text"
    }

    public init(
        type: YiceItemType? = nil,
        confidence: Double? = nil,
        fields: JSONValue? = nil,
        missing: [String]? = nil,
        remainingText: String? = nil
    ) {
        self.type = type
        self.confidence = confidence
        self.fields = fields
        self.missing = missing
        self.remainingText = remainingText
    }
}

public struct QuickInputParseResponse: Codable, Hashable, Sendable {
    public var candidates: [QuickInputCandidate]
    public var parserVersion: String

    private enum CodingKeys: String, CodingKey {
        case candidates
        case parserVersion = "parser_version"
    }

    public init(candidates: [QuickInputCandidate], parserVersion: String) {
        self.candidates = candidates
        self.parserVersion = parserVersion
    }
}

// MARK: - 导出（§9.1）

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
