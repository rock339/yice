import Foundation

/// 聚合客户端统一处理的五类条目。
/// 一册统一记录类型：待办、备忘（含日记/长文）、日程、账目、订阅。
/// 日历是投影视图，不是记录类型；日记在同步层以独立 `diary` item 类型传输。
public enum EntryKind: String, Codable, CaseIterable, Hashable, Sendable {
    case todo
    case memo
    case event
    case ledger
    case subscription

    /// 快速输入条的实时类型标签，也是列表里的类型徽标文案。
    public var displayName: String {
        switch self {
        case .todo: return "待办"
        case .memo: return "备忘"
        case .event: return "日程"
        case .ledger: return "账目"
        case .subscription: return "订阅"
        }
    }

    public var symbolName: String {
        switch self {
        case .todo: return "checkmark.circle"
        case .memo: return "note.text"
        case .event: return "calendar"
        case .ledger: return "yensign.circle"
        case .subscription: return "arrow.triangle.2.circlepath"
        }
    }

    /// 类型是否必须保留专属编辑器（无法用通用键值编辑器替代）。
    /// 流 / 概览 / 详情三种页面形态共用外壳，编辑器按类型注册进 `TypeEditorRegistry`。
    public var requiresTypeSpecificEditor: Bool {
        switch self {
        case .todo: return true
        case .memo: return true
        case .event: return true
        case .ledger: return true
        case .subscription: return true
        }
    }
}

/// 单一后端来源。一册是自建后端，不兼容旧产品，因此只保留 `yice`。
/// 保留该枚举是为了让条目 ID（`yice:<uuid>`）与同步 tombstone 的键稳定。
public enum SourceService: String, Codable, CaseIterable, Hashable, Sendable {
    case yice

    public var displayName: String { "一册" }
}

/// 稳定条目 ID：`服务:原始ID`，避免不同后端的 ID 冲突。
public struct EntryID: Hashable, Codable, Sendable, CustomStringConvertible {
    public let service: SourceService
    public let rawValue: String

    public init(service: SourceService, rawValue: String) {
        self.service = service
        self.rawValue = rawValue
    }

    public init?(string: String) {
        let parts = string.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
        guard parts.count == 2, let service = SourceService(rawValue: String(parts[0])) else {
            return nil
        }
        self.service = service
        self.rawValue = String(parts[1])
    }

    public var stringValue: String { "\(service.rawValue):\(rawValue)" }
    public var description: String { stringValue }
}

/// 条目本地同步状态。只描述本地队列，不替代各服务的游标。
public enum SyncState: String, Codable, Hashable, Sendable {
    case local
    case synced
    case pending
    case failed
    case conflict
}

/// 日历视图的图层开关；每类条目最多归属一个图层。
public enum CalendarLayer: String, Codable, CaseIterable, Hashable, Sendable {
    case todo
    case event
    case memo
    case ledger
    case subscription

    public var displayName: String {
        switch self {
        case .todo: return "待办"
        case .event: return "日程"
        case .memo: return "备忘"
        case .ledger: return "账目"
        case .subscription: return "订阅"
        }
    }

    public var symbolName: String {
        switch self {
        case .todo: return "checkmark.circle"
        case .event: return "calendar"
        case .memo: return "note.text"
        case .ledger: return "yensign.circle"
        case .subscription: return "arrow.triangle.2.circlepath"
        }
    }

    public init(kind: EntryKind) {
        switch kind {
        case .todo: self = .todo
        case .memo: self = .memo
        case .event: self = .event
        case .ledger: self = .ledger
        case .subscription: self = .subscription
        }
    }
}

/// macOS 侧边栏的智能列表。谓词在 Projection 层实现，避免 Domain 依赖日期投影。
public enum SmartList: String, Codable, CaseIterable, Hashable, Sendable {
    case today
    case overdue
    case important
    case inbox
    case thisWeek
    case completed

    public var displayName: String {
        switch self {
        case .today: return "今日"
        case .overdue: return "逾期"
        case .important: return "重要"
        case .inbox: return "未完成"
        case .thisWeek: return "本周"
        case .completed: return "已完成"
        }
    }

    public var symbolName: String {
        switch self {
        case .today: return "sun.max"
        case .overdue: return "exclamationmark.circle"
        case .important: return "star"
        case .inbox: return "tray"
        case .thisWeek: return "calendar.badge.clock"
        case .completed: return "checkmark.circle"
        }
    }
}
