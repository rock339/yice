import SwiftUI
import YiceDomain

/// 详情页 section 的上下文：当前条目快照 + 可写模型。
@MainActor
public struct DetailContext {
    public let entry: Entry
    public let model: AppModel

    public init(entry: Entry, model: AppModel) {
        self.entry = entry
        self.model = model
    }
}

/// 按类型注册的详情 section 描述符。
@MainActor
public struct DetailSection: Identifiable {
    public let id: String
    public let title: String?
    public let content: (DetailContext) -> AnyView

    public init(id: String, title: String? = nil, content: @escaping (DetailContext) -> AnyView) {
        self.id = id
        self.title = title
        self.content = content
    }
}

/// 详情 section 注册表：`DetailPage` 只负责外壳，不按类型写分支。
/// 类型专属展示与该类型的专属编辑入口都作为 section 注册进来。
@MainActor
public final class DetailSectionRegistry {
    public static let shared = DetailSectionRegistry()

    private var sectionsByKind: [EntryKind: [DetailSection]] = [:]
    private var defaultsRegistered = false

    public init() {}

    public func register(_ section: DetailSection, for kinds: [EntryKind]) {
        for kind in kinds {
            var list = sectionsByKind[kind] ?? []
            if let index = list.firstIndex(where: { $0.id == section.id }) {
                list[index] = section
            } else {
                list.append(section)
            }
            sectionsByKind[kind] = list
        }
    }

    public func sections(for kind: EntryKind) -> [DetailSection] {
        ensureDefaultsRegistered()
        return sectionsByKind[kind] ?? []
    }

    public func ensureDefaultsRegistered() {
        guard !defaultsRegistered else { return }
        defaultsRegistered = true
        DetailDefaultSections.register(into: self)
    }

    /// 仅测试/预览重置使用。
    public func resetForTesting() {
        sectionsByKind = [:]
        defaultsRegistered = false
    }
}

/// 类型专属编辑器注册表：从详情页「编辑」或新建入口按类型取编辑器，避免页面分支。
@MainActor
public final class TypeEditorRegistry {
    public static let shared = TypeEditorRegistry()

    public typealias Builder = @MainActor (Entry, AppModel, @escaping () -> Void) -> AnyView

    private var builders: [EntryKind: Builder] = [:]
    private var defaultsRegistered = false

    public init() {}

    public func register(kind: EntryKind, builder: @escaping Builder) {
        builders[kind] = builder
    }

    public func view(entry: Entry, model: AppModel, onDone: @escaping () -> Void) -> AnyView {
        ensureDefaultsRegistered()
        if let builder = builders[entry.kind] {
            return builder(entry, model, onDone)
        }
        return AnyView(EmptyStateView(symbol: "square.and.pencil", title: "暂无该类型的编辑器"))
    }

    public func ensureDefaultsRegistered() {
        guard !defaultsRegistered else { return }
        defaultsRegistered = true
        TypeEditorDefaults.register(into: self)
    }
}
