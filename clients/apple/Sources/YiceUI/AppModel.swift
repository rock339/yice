import Foundation
import Combine
#if canImport(Security)
import Security
#endif
import YiceDomain
import YiceStore
import YiceSync
import YiceProjection

/// 服务配置的本地持久化：
/// - 非敏感字段（serverURL / clientKind / deviceName）写入 UserDefaults；
/// - sessionToken / apiToken / csrfToken 只写 Keychain，且从配置 JSON 编码中排除。
public enum ServiceConfigStore {
    private static let key = "yice.service.config.v3"
    private static let legacyKey = "yice.service.config.v2"
    private static let keychainService = "com.rock339.yice.tokens"
    private static let sessionAccount = "sessionToken"
    private static let apiAccount = "apiToken"
    private static let csrfAccount = "csrfToken"

    public static func load() -> YiceServiceConfig {
        var config = YiceServiceConfig()
        if let data = UserDefaults.standard.data(forKey: key),
           let stored = try? JSONDecoder().decode(YiceServiceConfig.self, from: data) {
            config = stored
        } else if let data = UserDefaults.standard.data(forKey: legacyKey),
                  let legacy = try? JSONDecoder().decode(LegacyServiceConfig.self, from: data) {
            // 迁移旧版 UserDefaults 中的令牌到 Keychain，并重写不含敏感字段的配置。
            config = YiceServiceConfig(
                serverURL: legacy.serverURL,
                sessionToken: legacy.sessionToken,
                apiToken: legacy.apiToken,
                csrfToken: legacy.csrfToken,
                clientKind: legacy.clientKind ?? .current,
                deviceName: legacy.deviceName
            )
            save(config)
            UserDefaults.standard.removeObject(forKey: legacyKey)
            return config
        }
        config.sessionToken = KeychainTokenStore.string(for: sessionAccount)
        config.apiToken = KeychainTokenStore.string(for: apiAccount)
        config.csrfToken = KeychainTokenStore.string(for: csrfAccount)
        return config
    }

    public static func save(_ config: YiceServiceConfig) {
        if let data = try? JSONEncoder().encode(config) {
            UserDefaults.standard.set(data, forKey: key)
        }
        KeychainTokenStore.set(config.sessionToken, for: sessionAccount)
        KeychainTokenStore.set(config.apiToken, for: apiAccount)
        KeychainTokenStore.set(config.csrfToken, for: csrfAccount)
    }

    private struct LegacyServiceConfig: Decodable {
        var serverURL: URL?
        var sessionToken: String?
        var apiToken: String?
        var csrfToken: String?
        var clientKind: YiceClientKind?
        var deviceName: String?
    }

    private enum KeychainTokenStore {
        static func string(for account: String) -> String? {
            #if canImport(Security)
            let query: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: keychainService,
                kSecAttrAccount as String: account,
                kSecReturnData as String: true,
                kSecMatchLimit as String: kSecMatchLimitOne,
            ]
            var item: CFTypeRef?
            let status = SecItemCopyMatching(query as CFDictionary, &item)
            guard status == errSecSuccess, let data = item as? Data else { return nil }
            return String(data: data, encoding: .utf8)
            #else
            return nil
            #endif
        }

        static func set(_ value: String?, for account: String) {
            #if canImport(Security)
            let baseQuery: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: keychainService,
                kSecAttrAccount as String: account,
            ]
            let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines)
            if let trimmed, !trimmed.isEmpty {
                let data = Data(trimmed.utf8)
                let attributes: [String: Any] = [kSecValueData as String: data]
                let updateStatus = SecItemUpdate(baseQuery as CFDictionary, attributes as CFDictionary)
                if updateStatus == errSecItemNotFound {
                    var addQuery = baseQuery
                    addQuery[kSecValueData as String] = data
                    addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
                    _ = SecItemAdd(addQuery as CFDictionary, nil)
                }
            } else {
                _ = SecItemDelete(baseQuery as CFDictionary)
            }
            #endif
        }
    }
}

/// 跨端共享的应用状态容器：持有 LocalStore / AttachmentStore / SyncEngine，
/// 把异步 Store 操作收敛为 UI 可直接观察的 @Published 状态。
@MainActor
public final class AppModel: ObservableObject {
    @Published public private(set) var entries: [Entry] = []
    @Published public private(set) var tags: [YiceTag] = []
    @Published public private(set) var attachments: [Attachment] = []
    @Published public private(set) var undoLabel: String?
    @Published public private(set) var syncReport: SyncReport?
    @Published public private(set) var isSyncing = false
    @Published public private(set) var config: YiceServiceConfig
    @Published public var alertMessage: String?
    /// macOS 由菜单命令控制；iOS 不使用。
    @Published public var isSearchPresented = false

    public let store: LocalStore
    public let attachmentStore: AttachmentStore
    public let syncEngine: SyncEngine
    public let calendar: Calendar

    public init(
        store: LocalStore,
        attachmentStore: AttachmentStore = AttachmentStore(),
        config: YiceServiceConfig = YiceServiceConfig(),
        transport: HTTPTransport = URLSessionTransport(),
        calendar: Calendar = YiceCalendar.calendar
    ) {
        self.store = store
        self.attachmentStore = attachmentStore
        self.config = config
        self.calendar = calendar
        self.syncEngine = SyncEngine(store: store, config: config, transport: transport, calendar: calendar)
    }

    /// 正式运行的模型：读取本地持久化与保存的服务配置。
    public static func live() -> AppModel {
        let config = ServiceConfigStore.load()
        let attachments = AttachmentStore()
        let model = AppModel(
            store: LocalStore(fileURL: LocalStore.defaultFileURL()),
            attachmentStore: attachments,
            config: config
        )
        return model
    }

    /// SwiftUI Preview / 演示用模型：使用临时目录 + DemoSeed，不触碰用户真实数据。
    public static func preview(config: YiceServiceConfig = YiceServiceConfig()) -> AppModel {
        let base = FileManager.default.temporaryDirectory
            .appendingPathComponent("yice-preview-\(UUID().uuidString)", isDirectory: true)
        let store = LocalStore(
            fileURL: base.appendingPathComponent("store.json"),
            seed: DemoSeed.entries()
        )
        let attachmentStore = AttachmentStore(directoryURL: base.appendingPathComponent("attachments", isDirectory: true))
        return AppModel(store: store, attachmentStore: attachmentStore, config: config)
    }

    // MARK: - 生命周期

    public func bootstrap() async {
        await refresh()
    }

    public func refresh() async {
        entries = await store.allEntries()
        tags = await store.tags()
        attachments = await attachmentStore.all()
        undoLabel = await store.undoLabel()
    }

    public func entry(id: String) -> Entry? {
        entries.first { $0.id == id }
    }

    public func resolvedAttachments(for ids: [String]) -> [Attachment] {
        let wanted = Set(ids)
        return attachments.filter { wanted.contains($0.id) }
    }

    public func imageData(for attachmentID: String) async -> Data? {
        try? await attachmentStore.data(for: attachmentID)
    }

    // MARK: - 快速输入与写入

    /// 一册是单一自建后端，所有条目统一使用 `yice` 来源。
    /// 快速输入的创建确认走 `/sync/push`；服务端落地 `/quick-input/parse` 后，
    /// 实时解析按文档 §4.3 改为联网调用，离线仅保留显式类型前缀。
    public func source(for kind: EntryKind) -> SourceService {
        .yice
    }

    @discardableResult
    public func submitQuickInput(_ text: String) async -> Entry? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let parsed = QuickInputParser.parse(trimmed, reference: Date(), calendar: calendar)
        var entry = parsed.makeEntry(source: source(for: parsed.kind), now: Date(), calendar: calendar)

        // 账目补全默认账户（若本地已有账户信息），否则 service 校验时需补 account_id。
        if case .ledger(var payload) = entry.payload, payload.accountID == nil {
            if let existing = entries.first(where: { entry in
                if case .ledger(let p) = entry.payload, p.accountID != nil { return true }
                return false
            }), case .ledger(let sourcePayload) = existing.payload {
                payload.accountID = sourcePayload.accountID
                payload.accountName = sourcePayload.accountName
                entry.payload = .ledger(payload)
            }
        }

        // 待办沿用已有清单，避免新建任务落在不存在的 list。
        if case .todo(var payload) = entry.payload, payload.listID == nil {
            if let existing = entries.first(where: { entry in
                if case .todo(let p) = entry.payload, p.listID != nil { return true }
                return false
            }), case .todo(let sourcePayload) = existing.payload {
                payload.listID = sourcePayload.listID
                payload.listName = sourcePayload.listName
                entry.payload = .todo(payload)
                entry.listName = sourcePayload.listName
            }
        }

        do {
            let stored = try await store.create(entry)
            await refresh()
            return stored
        } catch {
            alertMessage = error.localizedDescription
            return nil
        }
    }

    /// 生成空白草稿，交给类型专属编辑器填写后保存。
    public func makeDraftEntry(kind: EntryKind) -> Entry {
        let now = Date()
        let today = DayKey(date: now, calendar: calendar).date(calendar: calendar)
        let source = source(for: kind)
        let rawID = YiceUUID.v7()
        let id = Entry.makeID(service: source, rawID: rawID)
        switch kind {
        case .todo:
            return Entry(
                id: id, kind: .todo, source: source, sourceID: rawID,
                title: "", payload: .todo(TodoPayload()), syncState: .local
            )
        case .memo:
            return Entry(
                id: id, kind: .memo, source: source, sourceID: rawID,
                title: "", timelineDate: today, isAllDay: true,
                payload: .memo(MemoPayload(body: "")), syncState: .local
            )
        case .event:
            let start = calendar.date(bySettingHour: 9, minute: 0, second: 0, of: today) ?? now
            let end = calendar.date(byAdding: .hour, value: 1, to: start) ?? now
            return Entry(
                id: id, kind: .event, source: source, sourceID: rawID,
                title: "", timelineDate: start, endDate: end,
                payload: .event(EventPayload(start: start, end: end)), syncState: .local
            )
        case .ledger:
            var accountID: String?
            var accountName: String?
            var currency = "CNY"
            if let existing = entries.first(where: { entry in
                if case .ledger(let p) = entry.payload, p.accountID != nil { return true }
                return false
            }), case .ledger(let p) = existing.payload {
                accountID = p.accountID
                accountName = p.accountName
                currency = p.currencyCode
            }
            return Entry(
                id: id, kind: .ledger, source: source, sourceID: rawID,
                title: "", timelineDate: today, isAllDay: true,
                payload: .ledger(LedgerPayload(
                    kind: .expense, amountMinor: 0, currencyCode: currency,
                    accountID: accountID, accountName: accountName, occurredOn: today
                )),
                syncState: .local
            )
        case .subscription:
            return Entry(
                id: id, kind: .subscription, source: source, sourceID: rawID,
                title: "", timelineDate: today, isAllDay: true,
                payload: .subscription(SubscriptionPayload(
                    amountMinor: 0, currencyCode: "CNY", cycle: .month, nextDueDate: today
                )),
                syncState: .local
            )
        }
    }

    @discardableResult
    public func saveDraftEntry(_ entry: Entry) async -> Entry? {
        do {
            let exists = (await store.entry(id: entry.id)) != nil
            let stored: Entry
            if exists {
                stored = try await store.upsert(entry)
            } else {
                stored = try await store.create(entry)
            }
            await refresh()
            return stored
        } catch {
            alertMessage = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    public func createEntry(_ entry: Entry) async -> Entry? {
        await saveDraftEntry(entry)
    }

    public func updateEntry(_ entry: Entry) async {
        do {
            _ = try await store.upsert(entry)
            await refresh()
        } catch {
            alertMessage = error.localizedDescription
        }
    }

    public func deleteEntry(id: String) async {
        do {
            try await store.delete(id: id)
            await refresh()
        } catch {
            alertMessage = error.localizedDescription
        }
    }

    public func toggleTodo(id: String) async {
        guard var entry = entry(id: id), entry.kind == .todo else { return }
        entry.isCompleted.toggle()
        entry.updatedAt = Date()
        if case .todo(var payload) = entry.payload {
            payload.completedAt = entry.isCompleted ? Date() : nil
            entry.payload = .todo(payload)
        }
        await updateEntry(entry)
    }

    public func toggleImportant(id: String) async {
        guard var entry = entry(id: id) else { return }
        entry.isImportant.toggle()
        entry.updatedAt = Date()
        await updateEntry(entry)
    }

    // MARK: - 多选批量与撤销

    public func applyBatch(ids: [String], operation: BatchOperation) async {
        guard !ids.isEmpty else { return }
        do {
            _ = try await store.applyBatch(ids: ids, operation: operation)
            await refresh()
        } catch {
            alertMessage = error.localizedDescription
        }
    }

    public func undo() async {
        do {
            _ = try await store.undoLast()
            await refresh()
        } catch {
            alertMessage = error.localizedDescription
        }
    }

    public func clearUndo() async {
        await store.clearUndo()
        undoLabel = nil
    }

    // MARK: - 标签

    @discardableResult
    public func addTag(name: String) async -> YiceTag? {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        do {
            let tag = try await store.addTag(name: trimmed)
            await refresh()
            return tag
        } catch {
            alertMessage = error.localizedDescription
            return nil
        }
    }

    // MARK: - 图片附件

    @discardableResult
    public func attachImage(
        data: Data,
        filename: String,
        mediaType: String,
        to entryID: String
    ) async -> Attachment? {
        guard var entry = entry(id: entryID) else { return nil }
        do {
            let attachment = try await attachmentStore.save(data: data, filename: filename, mediaType: mediaType)
            if !entry.attachmentIDs.contains(attachment.id) {
                entry.attachmentIDs.append(attachment.id)
                entry.updatedAt = Date()
                _ = try await store.upsert(entry, undoLabel: "添加图片")
            }
            await refresh()
            return attachment
        } catch {
            alertMessage = error.localizedDescription
            return nil
        }
    }

    public func removeAttachment(id: String, from entryID: String) async {
        guard var entry = entry(id: entryID) else { return }
        entry.attachmentIDs.removeAll { $0 == id }
        entry.updatedAt = Date()
        await updateEntry(entry)
        try? await attachmentStore.delete(id: id)
        await refresh()
    }

    // MARK: - 同步与配置

    public func updateConfig(_ newConfig: YiceServiceConfig) async {
        config = newConfig
        ServiceConfigStore.save(newConfig)
        await syncEngine.updateConfig(newConfig)
    }

    public func syncNow() async {
        guard !isSyncing else { return }
        isSyncing = true
        do {
            syncReport = try await syncEngine.syncNow()
        } catch {
            alertMessage = (error as? LocalizedError)?.errorDescription ?? String(describing: error)
        }
        isSyncing = false
        await refresh()
    }

    /// 手动走 `/api/v1/sync/bootstrap` 重建快照与游标。
    public func bootstrapSync() async {
        guard !isSyncing else { return }
        isSyncing = true
        do {
            syncReport = try await syncEngine.bootstrapNow()
        } catch {
            alertMessage = (error as? LocalizedError)?.errorDescription ?? String(describing: error)
        }
        isSyncing = false
        await refresh()
    }

    /// 服务端快速输入解析（文档 §4.3）。未配置/未落地时返回 nil，界面回退到本地显式前缀演示。
    public func parseQuickInputWithServer(_ text: String) async -> QuickInputParseResponse? {
        guard config.isConfigured else { return nil }
        let client = YiceAPIClient(config: config)
        let request = QuickInputParseRequest(
            text: text,
            now: Date(),
            tz: calendar.timeZone.identifier
        )
        return try? await client.parseQuickInput(request)
    }

    public func clearAlert() {
        alertMessage = nil
    }
}
