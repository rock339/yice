import Foundation
import YiceDomain

/// 一条待推送的本地变更，对应 `/api/v1/sync/push` 的 mutation。
/// `opID` 持久化，重试时不变；`entityKind == "item"` 的 `data` 在推送时由条目映射生成，
/// 字典/提醒/附件等其它同步实体可直接带 `data` 入队。
public struct OutboxMutation: Codable, Hashable, Sendable {
    public enum Operation: String, Codable, Hashable, Sendable {
        case upsert
        case delete
    }

    public enum Status: String, Codable, Hashable, Sendable {
        case pending
        case conflict
        case rejected
    }

    public var opID: String
    public var entryID: String
    public var entityKind: String
    public var operation: Operation
    public var baseRev: Int64?
    public var entry: Entry?
    public var data: JSONValue?
    public var enqueuedAt: Date
    public var attempts: Int
    public var status: Status
    public var lastError: String?

    public init(
        opID: String = UUID().uuidString.lowercased(),
        entryID: String,
        entityKind: String = "item",
        operation: Operation,
        baseRev: Int64? = nil,
        entry: Entry? = nil,
        data: JSONValue? = nil,
        enqueuedAt: Date = Date(),
        attempts: Int = 0,
        status: Status = .pending,
        lastError: String? = nil
    ) {
        self.opID = opID
        self.entryID = entryID
        self.entityKind = entityKind
        self.operation = operation
        self.baseRev = baseRev
        self.entry = entry
        self.data = data
        self.enqueuedAt = enqueuedAt
        self.attempts = attempts
        self.status = status
        self.lastError = lastError
    }
}

/// 删除墓碑：与一册同步契约一致（`rev` 递增 + 墓碑至少保留 180 天）。
public struct EntryTombstone: Codable, Hashable, Sendable {
    public var sourceID: String
    public var deletedAt: Date

    public init(sourceID: String, deletedAt: Date = Date()) {
        self.sourceID = sourceID
        self.deletedAt = deletedAt
    }

    public var entryID: String {
        Entry.makeID(service: .yice, rawID: sourceID)
    }
}

/// 多选批量操作（客户端先落本地，再通过 `/api/v1/batch` 或同步推送写回）。
public enum BatchOperation: Hashable, Sendable {
    case complete
    case reopen
    case delete
    case addTag(String)
    case removeTag(String)
    case setImportant(Bool)
}

/// 单步撤销结果。
public struct UndoResult: Sendable {
    public let label: String
    public let entries: [Entry]

    public init(label: String, entries: [Entry]) {
        self.label = label
        self.entries = entries
    }
}

public enum LocalStoreError: Error, LocalizedError, Equatable {
    case entryNotFound(String)
    case emptyUndoStack
    case persistFailed(String)

    public var errorDescription: String? {
        switch self {
        case .entryNotFound(let id): return "条目不存在：\(id)"
        case .emptyUndoStack: return "没有可撤销的操作"
        case .persistFailed(let reason): return "本地数据写入失败：\(reason)"
        }
    }
}

/// 服务端同步记录原始缓存：覆盖 item 之外的字典、重复规则/例外、按次完成、提醒、附件等实体。
/// `id` 为服务端实体 ID；`data` 为 `/sync/*` 返回的原始 JSON。
public struct SyncRecord: Codable, Hashable, Sendable {
    public var kind: String
    public var id: String
    public var rev: Int64
    public var deletedAt: YiceTimestamp?
    public var data: JSONValue?

    public init(kind: String, id: String, rev: Int64, deletedAt: YiceTimestamp? = nil, data: JSONValue? = nil) {
        self.kind = kind
        self.id = id
        self.rev = rev
        self.deletedAt = deletedAt
        self.data = data
    }

    public var key: String { "\(kind):\(id)" }
    public var isTombstone: Bool { deletedAt != nil || data?["deleted_at"]?.stringValue != nil }
}

/// 同步冲突记录（G5）：保留本地草稿与当前服务端版本，不静默覆盖。
public struct SyncConflict: Codable, Hashable, Sendable {
    public var opID: String
    public var entityKind: String
    public var entityID: String
    public var current: JSONValue?
    public var message: String?
    public var detectedAt: Date

    public init(
        opID: String,
        entityKind: String,
        entityID: String,
        current: JSONValue? = nil,
        message: String? = nil,
        detectedAt: Date = Date()
    ) {
        self.opID = opID
        self.entityKind = entityKind
        self.entityID = entityID
        self.current = current
        self.message = message
        self.detectedAt = detectedAt
    }
}

public struct StorePersistedState: Codable, Sendable {
    public var entries: [Entry] = []
    public var tombstones: [EntryTombstone] = []
    public var outbox: [OutboxMutation] = []
    public var tags: [YiceTag] = []
    public var syncRecords: [String: SyncRecord] = [:]
    public var conflicts: [SyncConflict] = []
    /// 已应用到本地并提交的同步游标（`yice_change_log.seq`）。
    public var syncCursorValue: Int64?
    /// 服务端投影版本；变化时客户端应丢弃已缓存的日历范围。
    public var projectionEpoch: Int64 = 0
    /// 当前批量推送的 Idempotency-Key；同批次重试复用，outbox 内容变化时清空。
    public var pendingPushIdempotencyKey: String?

    public init(
        entries: [Entry] = [],
        tombstones: [EntryTombstone] = [],
        outbox: [OutboxMutation] = [],
        tags: [YiceTag] = [],
        syncRecords: [String: SyncRecord] = [:],
        conflicts: [SyncConflict] = [],
        syncCursorValue: Int64? = nil,
        projectionEpoch: Int64 = 0,
        pendingPushIdempotencyKey: String? = nil
    ) {
        self.entries = entries
        self.tombstones = tombstones
        self.outbox = outbox
        self.tags = tags
        self.syncRecords = syncRecords
        self.conflicts = conflicts
        self.syncCursorValue = syncCursorValue
        self.projectionEpoch = projectionEpoch
        self.pendingPushIdempotencyKey = pendingPushIdempotencyKey
    }

    private enum CodingKeys: String, CodingKey {
        case entries, tombstones, outbox, tags, syncRecords, conflicts
        case syncCursorValue, projectionEpoch, pendingPushIdempotencyKey
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        entries = try container.decodeIfPresent([Entry].self, forKey: .entries) ?? []
        tombstones = try container.decodeIfPresent([EntryTombstone].self, forKey: .tombstones) ?? []
        outbox = try container.decodeIfPresent([OutboxMutation].self, forKey: .outbox) ?? []
        tags = try container.decodeIfPresent([YiceTag].self, forKey: .tags) ?? []
        syncRecords = try container.decodeIfPresent([String: SyncRecord].self, forKey: .syncRecords) ?? [:]
        conflicts = try container.decodeIfPresent([SyncConflict].self, forKey: .conflicts) ?? []
        syncCursorValue = try container.decodeIfPresent(Int64.self, forKey: .syncCursorValue)
        projectionEpoch = try container.decodeIfPresent(Int64.self, forKey: .projectionEpoch) ?? 0
        pendingPushIdempotencyKey = try container.decodeIfPresent(String.self, forKey: .pendingPushIdempotencyKey)
    }
}

/// 本地条目与同步队列的唯一写入口。
public actor LocalStore {
    private let fileURL: URL
    private var state: StorePersistedState
    private var loaded = false
    private var undoSlot: (label: String, state: StorePersistedState)?

    public init(fileURL: URL = LocalStore.defaultFileURL(), seed: [Entry] = []) {
        self.fileURL = fileURL
        self.state = StorePersistedState(entries: seed)
    }

    public static func defaultFileURL() -> URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory())
        return base.appendingPathComponent("Yice", isDirectory: true).appendingPathComponent("store.json")
    }

    // MARK: - 读取

    public func allEntries() -> [Entry] {
        loadIfNeeded()
        return state.entries.filter { $0.deletedAt == nil }
    }

    public func entry(id: String) -> Entry? {
        loadIfNeeded()
        return state.entries.first { $0.id == id && $0.deletedAt == nil }
    }

    public func tags() -> [YiceTag] {
        loadIfNeeded()
        return state.tags
    }

    public func tombstones() -> [EntryTombstone] {
        loadIfNeeded()
        return state.tombstones
    }

    public func outbox() -> [OutboxMutation] {
        loadIfNeeded()
        return state.outbox
    }

    public func pendingOutbox() -> [OutboxMutation] {
        loadIfNeeded()
        return state.outbox.filter { $0.status == .pending }
    }

    public func conflicts() -> [SyncConflict] {
        loadIfNeeded()
        return state.conflicts
    }

    public func syncCursor() -> Int64? {
        loadIfNeeded()
        return state.syncCursorValue
    }

    public func projectionEpoch() -> Int64 {
        loadIfNeeded()
        return state.projectionEpoch
    }

    public func pendingPushKey() -> String? {
        loadIfNeeded()
        return state.pendingPushIdempotencyKey
    }

    public func syncRecord(kind: String, id: String) -> SyncRecord? {
        loadIfNeeded()
        return state.syncRecords["\(kind):\(id)"]
    }

    public func syncRecords(kind: String? = nil) -> [SyncRecord] {
        loadIfNeeded()
        if let kind {
            return state.syncRecords.values.filter { $0.kind == kind }
        }
        return Array(state.syncRecords.values)
    }

    public var canUndo: Bool {
        loadIfNeeded()
        return undoSlot != nil
    }

    public func undoLabel() -> String? {
        loadIfNeeded()
        return undoSlot?.label
    }

    // MARK: - 本地写入

    @discardableResult
    public func create(_ entry: Entry, undoLabel: String? = nil) throws -> Entry {
        loadIfNeeded()
        let previous = state
        pushUndo(label: undoLabel ?? "新建\(entry.kind.displayName)")
        var stored = entry
        stored.updatedAt = stored.updatedAt > stored.createdAt ? stored.updatedAt : stored.createdAt
        stored.syncState = .pending
        state.entries.removeAll { $0.id == stored.id }
        state.entries.append(stored)
        enqueue(
            .upsert,
            entityKind: "item",
            entityID: stored.id,
            entry: stored,
            baseRev: nil,
            data: nil
        )
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return stored
    }

    @discardableResult
    public func upsert(_ entry: Entry, undoLabel: String? = nil, fromRemote: Bool = false) throws -> Entry {
        loadIfNeeded()
        if !fromRemote {
            pushUndo(label: undoLabel ?? "更新\(entry.kind.displayName)")
        }
        let existing = state.entries.first { $0.id == entry.id && $0.deletedAt == nil }
        let previous = state
        var stored = entry
        if fromRemote {
            stored.syncState = .synced
        } else {
            stored.syncState = .pending
            stored.updatedAt = Date()
            stored.rev = existing?.rev ?? entry.rev
            enqueue(
                .upsert,
                entityKind: "item",
                entityID: stored.id,
                entry: stored,
                baseRev: existing?.rev,
                data: nil
            )
        }
        state.entries.removeAll { $0.id == stored.id }
        state.entries.append(stored)
        if !fromRemote {
            do {
                try persist()
            } catch {
                state = previous
                throw error
            }
        }
        return stored
    }

    public func delete(id: String, undoLabel: String? = nil) throws {
        loadIfNeeded()
        guard let existing = state.entries.first(where: { $0.id == id }) else {
            throw LocalStoreError.entryNotFound(id)
        }
        let previous = state
        pushUndo(label: undoLabel ?? "删除\(existing.kind.displayName)")
        removeEntryForDeletion(existing, at: Date())
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    @discardableResult
    public func applyBatch(ids: [String], operation: BatchOperation) throws -> Int {
        loadIfNeeded()
        let idSet = Set(ids)
        let targets = state.entries.filter { idSet.contains($0.id) && $0.deletedAt == nil }
        guard !targets.isEmpty else { return 0 }
        let previous = state
        let previousUndo = undoSlot
        pushUndo(label: batchLabel(operation, count: targets.count))
        let now = Date()
        var affected = 0
        for entry in targets {
            switch operation {
            case .complete:
                guard !entry.isCompleted else { continue }
                var updated = entry
                updated.isCompleted = true
                updated.updatedAt = now
                updated.syncState = .pending
                if case .todo(var payload) = updated.payload {
                    payload.completedAt = now
                    updated.payload = .todo(payload)
                }
                replace(updated)
                enqueue(.upsert, entityKind: "item", entityID: updated.id, entry: updated, baseRev: entry.rev, data: nil)
                affected += 1
            case .reopen:
                guard entry.isCompleted else { continue }
                var updated = entry
                updated.isCompleted = false
                updated.updatedAt = now
                updated.syncState = .pending
                if case .todo(var payload) = updated.payload {
                    payload.completedAt = nil
                    updated.payload = .todo(payload)
                }
                replace(updated)
                enqueue(.upsert, entityKind: "item", entityID: updated.id, entry: updated, baseRev: entry.rev, data: nil)
                affected += 1
            case .delete:
                removeEntryForDeletion(entry, at: now)
                affected += 1
            case .addTag(let tag):
                guard !entry.tags.contains(tag) else { continue }
                var updated = entry
                updated.tags.append(tag)
                updated.updatedAt = now
                updated.syncState = .pending
                replace(updated)
                enqueue(.upsert, entityKind: "item", entityID: updated.id, entry: updated, baseRev: entry.rev, data: nil)
                affected += 1
            case .removeTag(let tag):
                guard entry.tags.contains(tag) else { continue }
                var updated = entry
                updated.tags.removeAll { $0 == tag }
                updated.updatedAt = now
                updated.syncState = .pending
                replace(updated)
                enqueue(.upsert, entityKind: "item", entityID: updated.id, entry: updated, baseRev: entry.rev, data: nil)
                affected += 1
            case .setImportant(let important):
                guard entry.isImportant != important else { continue }
                var updated = entry
                updated.isImportant = important
                updated.updatedAt = now
                updated.syncState = .pending
                replace(updated)
                enqueue(.upsert, entityKind: "item", entityID: updated.id, entry: updated, baseRev: entry.rev, data: nil)
                affected += 1
            }
        }
        if affected > 0 {
            do {
                try persist()
            } catch {
                state = previous
                throw error
            }
        } else {
            // No-op batch must not erase the previous undoable action.
            undoSlot = previousUndo
        }
        return affected
    }

    /// v1 单步撤销：只保留最近一次写入的完整前态，撤销后清空撤销槽。
    @discardableResult
    public func undoLast() throws -> UndoResult {
        loadIfNeeded()
        guard let slot = undoSlot else {
            throw LocalStoreError.emptyUndoStack
        }
        let previous = state
        state = slot.state
        undoSlot = nil
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return UndoResult(label: slot.label, entries: allEntries())
    }

    public func clearUndo() {
        undoSlot = nil
    }

    @discardableResult
    public func addTag(name: String, colorHex: String = "#1688f8") throws -> YiceTag {
        loadIfNeeded()
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if let existing = state.tags.first(where: { $0.name == trimmed }) {
            return existing
        }
        let previous = state
        let tag = YiceTag(name: trimmed, colorHex: colorHex)
        state.tags.append(tag)
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return tag
    }

    /// 非 item 实体入队（清单、账户、分类、标签、重复规则、提醒、附件等）。
    @discardableResult
    public func enqueueRawMutation(
        entityKind: String,
        entityID: String,
        operation: OutboxMutation.Operation,
        baseRev: Int64? = nil,
        data: JSONValue? = nil
    ) throws -> OutboxMutation {
        loadIfNeeded()
        let previous = state
        let mutation = enqueue(
            operation,
            entityKind: entityKind,
            entityID: entityID,
            entry: nil,
            baseRev: baseRev,
            data: data
        )
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return mutation
    }

    // MARK: - 同步提交

    /// 应用增量拉取结果：条目、墓碑、原始同步记录、游标与 projection_epoch 在一次调用内提交。
    /// 只有落盘成功才推进游标；写入失败会回滚内存状态并抛出错误。
    @discardableResult
    public func applySyncPull(
        entries remoteEntries: [Entry],
        deletedEntrySourceIDs: [String],
        records: [SyncRecord],
        cursor: Int64,
        projectionEpoch: Int64
    ) throws -> (upserted: Int, deleted: Int) {
        loadIfNeeded()
        let previous = state
        let result = applyEntries(remoteEntries, deletedSourceIDs: deletedEntrySourceIDs)
        for record in records {
            state.syncRecords[record.key] = record
        }
        state.syncCursorValue = cursor
        if projectionEpoch != state.projectionEpoch {
            state.projectionEpoch = projectionEpoch
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return result
    }

    /// 仅用于兼容调用（非原子地应用条目）。
    @discardableResult
    public func applyRemoteChanges(
        entries remoteEntries: [Entry],
        deletedSourceIDs: [String]
    ) throws -> (upserted: Int, deleted: Int) {
        loadIfNeeded()
        let previous = state
        let result = applyEntries(remoteEntries, deletedSourceIDs: deletedSourceIDs)
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return result
    }

    /// `/sync/bootstrap`：快照重建。保留本地未同步条目与待推送队列，再叠加服务端快照。
    @discardableResult
    public func applyBootstrap(
        entries remoteEntries: [Entry],
        records: [SyncRecord],
        cursor: Int64,
        projectionEpoch: Int64
    ) throws -> (upserted: Int, deleted: Int) {
        loadIfNeeded()
        let previous = state
        let pendingIDs = Set(state.outbox.map { $0.entryID })
        let pendingDeleteIDs = Set(state.outbox.filter { $0.entityKind == "item" && $0.operation == .delete }.map { $0.entryID })
        let localDrafts = state.entries.filter { pendingIDs.contains($0.id) }
        let draftByID = Dictionary(uniqueKeysWithValues: localDrafts.map { ($0.id, $0) })
        // 服务端快照是新的基线；本地待推送/冲突草稿保留并覆盖同名条目。
        state.entries = []
        state.syncRecords = [:]
        state.tombstones = []
        state.conflicts = []
        var upserted = 0
        for remote in remoteEntries {
            // 本地已删除但尚未推送成功的条目不能被快照复活。
            if pendingDeleteIDs.contains(remote.id) { continue }
            var stored = remote
            stored.syncState = .synced
            if let draft = draftByID[stored.id] {
                state.entries.append(draft)
            } else {
                state.entries.append(stored)
                upserted += 1
            }
        }
        let snapshotIDs = Set(remoteEntries.map { $0.id })
        for draft in localDrafts where !snapshotIDs.contains(draft.id) {
            state.entries.append(draft)
        }
        for record in records {
            state.syncRecords[record.key] = record
        }
        state.syncCursorValue = cursor
        state.projectionEpoch = projectionEpoch
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
        return (upserted, 0)
    }

    /// 推送结果 applied：移除 outbox 并回填 rev、标记已同步。
    public func acknowledgeApplied(opIDs: Set<String>) throws {
        loadIfNeeded()
        let previous = state
        let applied = state.outbox.filter { opIDs.contains($0.opID) }
        let appliedEntryIDs = Set(applied.compactMap { $0.entryID.isEmpty ? nil : $0.entryID })
        state.outbox.removeAll { opIDs.contains($0.opID) }
        for index in state.entries.indices where appliedEntryIDs.contains(state.entries[index].id) {
            if let remaining = state.outbox.first(where: { $0.entityKind == "item" && $0.entryID == state.entries[index].id }) {
                // 推送期间用户继续编辑生成了新的 pending mutation：保持 pending，等待下一批。
                switch remaining.status {
                case .pending: state.entries[index].syncState = .pending
                case .conflict: state.entries[index].syncState = .conflict
                case .rejected: state.entries[index].syncState = .failed
                }
            } else if state.entries[index].syncState != .conflict {
                state.entries[index].syncState = .synced
            }
        }
        if state.outbox.allSatisfy({ $0.status != .pending }) {
            state.pendingPushIdempotencyKey = nil
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    /// 用服务端返回的 rev 更新本地条目（applied 结果里带 `rev`）。
    public func applyServerRev(entryID: String, rev: Int64) throws {
        loadIfNeeded()
        let previous = state
        if let index = state.entries.firstIndex(where: { $0.id == entryID }) {
            state.entries[index].rev = rev
            if let pendingIndex = state.outbox.firstIndex(where: {
                $0.entityKind == "item" && $0.entryID == entryID && $0.status == .pending
            }) {
                // 推送期间产生的后续编辑：其 baseRev 需推进到服务端最新 rev，
                // 不能用旧 base_rev 触发必然冲突。
                state.outbox[pendingIndex].baseRev = rev
                state.entries[index].syncState = .pending
            } else {
                state.entries[index].syncState = .synced
            }
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func markOutboxConflict(opID: String, current: JSONValue?, message: String?) throws {
        loadIfNeeded()
        guard let index = state.outbox.firstIndex(where: { $0.opID == opID }) else { return }
        let previous = state
        state.outbox[index].status = .conflict
        state.outbox[index].lastError = message
        // 该批次请求体已变化（pending 集合缩小），下次重试必须使用新的幂等键。
        state.pendingPushIdempotencyKey = nil
        let mutation = state.outbox[index]
        if mutation.entityKind == "item" {
            if let entryIndex = state.entries.firstIndex(where: { $0.id == mutation.entryID }) {
                state.entries[entryIndex].syncState = .conflict
            }
        }
        if let existing = state.conflicts.firstIndex(where: { $0.opID == opID }) {
            state.conflicts[existing] = SyncConflict(
                opID: opID,
                entityKind: mutation.entityKind,
                entityID: mutation.entryID,
                current: current,
                message: message
            )
        } else {
            state.conflicts.append(SyncConflict(
                opID: opID,
                entityKind: mutation.entityKind,
                entityID: mutation.entryID,
                current: current,
                message: message
            ))
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func markOutboxRejected(opID: String, error: String) throws {
        loadIfNeeded()
        guard let index = state.outbox.firstIndex(where: { $0.opID == opID }) else { return }
        let previous = state
        state.outbox[index].status = .rejected
        state.outbox[index].lastError = error
        state.pendingPushIdempotencyKey = nil
        let mutation = state.outbox[index]
        if mutation.entityKind == "item",
           let entryIndex = state.entries.firstIndex(where: { $0.id == mutation.entryID }) {
            state.entries[entryIndex].syncState = .failed
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    /// 传输/HTTP 层失败：保留 pending 以便重试，记录尝试次数与错误。
    public func markOutboxTransportFailure(opIDs: Set<String>, error: String) throws {
        loadIfNeeded()
        let previous = state
        for index in state.outbox.indices where opIDs.contains(state.outbox[index].opID) {
            state.outbox[index].attempts += 1
            state.outbox[index].lastError = error
        }
        let affectedEntries = Set(state.outbox.filter { opIDs.contains($0.opID) }.map { $0.entryID })
        for index in state.entries.indices where affectedEntries.contains(state.entries[index].id) {
            if state.entries[index].syncState != .conflict {
                state.entries[index].syncState = .failed
            }
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func setPendingPushKey(_ key: String?) throws {
        loadIfNeeded()
        let previous = state
        state.pendingPushIdempotencyKey = key
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func setProjectionEpoch(_ epoch: Int64) throws {
        loadIfNeeded()
        guard epoch != state.projectionEpoch else { return }
        let previous = state
        state.projectionEpoch = epoch
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func resolveConflict(opID: String, adoptServer: Bool) throws {
        loadIfNeeded()
        guard let conflictIndex = state.conflicts.firstIndex(where: { $0.opID == opID }) else { return }
        let previous = state
        let conflict = state.conflicts.remove(at: conflictIndex)
        // 解决冲突后待推送集合/请求体已变化，旧幂等键不得复用。
        state.pendingPushIdempotencyKey = nil
        if adoptServer {
            // 明确选择服务端版本：放弃本地草稿与 outbox 保护，允许后续远端更新覆盖。
            state.outbox.removeAll { $0.opID == opID }
            if conflict.entityKind == "item" {
                state.entries.removeAll { $0.id == conflict.entityID }
            }
        } else if let mutationIndex = state.outbox.firstIndex(where: { $0.opID == opID }) {
            // 保留本地版本：从 mutation 快照恢复本地条目，再恢复为 pending 等待重推。
            let mutation = state.outbox[mutationIndex]
            if mutation.entityKind == "item" {
                if mutation.operation == .delete {
                    state.entries.removeAll { $0.id == mutation.entryID }
                } else if let snapshot = mutation.entry {
                    state.entries.removeAll { $0.id == snapshot.id }
                    var restored = snapshot
                    restored.syncState = .pending
                    state.entries.append(restored)
                } else if let index = state.entries.firstIndex(where: { $0.id == mutation.entryID }) {
                    state.entries[index].syncState = .pending
                }
            }
            state.outbox[mutationIndex].status = .pending
            state.outbox[mutationIndex].lastError = nil
        } else if let index = state.entries.firstIndex(where: { $0.id == conflict.entityID }) {
            state.entries[index].syncState = .pending
        }
        do {
            try persist()
        } catch {
            state = previous
            throw error
        }
    }

    public func snapshot() -> StorePersistedState {
        loadIfNeeded()
        return state
    }

    // MARK: - 私有

    private func applyEntries(_ remoteEntries: [Entry], deletedSourceIDs: [String]) -> (upserted: Int, deleted: Int) {
        // 所有未确认 applied 的 outbox 变更（pending / conflict / rejected）都保护本地草稿，
        // 只有 resolveConflict(adoptServer: true) 移除 outbox 后才允许远端覆盖。
        let protectedIDs = Set(state.outbox.map { $0.entryID })
        var upserted = 0
        for remote in remoteEntries {
            if protectedIDs.contains(remote.id) { continue }
            var stored = remote
            stored.syncState = .synced
            if let index = state.entries.firstIndex(where: { $0.id == stored.id }) {
                state.entries[index] = stored
            } else {
                state.entries.append(stored)
            }
            upserted += 1
        }
        var deleted = 0
        for sourceID in Set(deletedSourceIDs) {
            let entryID = Entry.makeID(service: .yice, rawID: sourceID)
            if protectedIDs.contains(entryID) { continue }
            if let index = state.entries.firstIndex(where: { $0.id == entryID }) {
                let removed = state.entries.remove(at: index)
                if !state.tombstones.contains(where: { $0.sourceID == removed.sourceID }) {
                    state.tombstones.append(EntryTombstone(sourceID: removed.sourceID))
                }
                deleted += 1
            }
        }
        return (upserted, deleted)
    }

    private func replace(_ entry: Entry) {
        if let index = state.entries.firstIndex(where: { $0.id == entry.id }) {
            state.entries[index] = entry
        } else {
            state.entries.append(entry)
        }
    }

    /// 删除条目：已同步条目生成墓碑并排队 delete；本地新建但从未同步成功的
    /// 条目直接撤销其 pending upsert，避免服务端以 not_found 永久拒绝。
    private func removeEntryForDeletion(_ entry: Entry, at date: Date) {
        let isLocalOnly = entry.rev == 0 && state.syncRecords["item:\(entry.sourceID)"] == nil
        state.entries.removeAll { $0.id == entry.id }
        if isLocalOnly {
            state.outbox.removeAll { $0.entityKind == "item" && $0.entryID == entry.id }
            state.pendingPushIdempotencyKey = nil
        } else {
            recordTombstone(for: entry, at: date)
            enqueue(.delete, entityKind: "item", entityID: entry.id, entry: entry, baseRev: entry.rev, data: nil)
        }
    }

    private func recordTombstone(for entry: Entry, at date: Date) {
        state.tombstones.removeAll { $0.sourceID == entry.sourceID }
        state.tombstones.append(EntryTombstone(sourceID: entry.sourceID, deletedAt: date))
    }

    @discardableResult
    private func enqueue(
        _ operation: OutboxMutation.Operation,
        entityKind: String,
        entityID: String,
        entry: Entry?,
        baseRev: Int64?,
        data: JSONValue?
    ) -> OutboxMutation {
        let mutation = OutboxMutation(
            entryID: entityID,
            entityKind: entityKind,
            operation: operation,
            baseRev: baseRev,
            entry: entry,
            data: data
        )
        state.outbox.removeAll { $0.entryID == entityID && $0.entityKind == entityKind }
        state.outbox.append(mutation)
        // outbox 内容变化后，旧批量幂等键不再代表同一请求体。
        state.pendingPushIdempotencyKey = nil
        return mutation
    }

    private func pushUndo(label: String) {
        undoSlot = (label: label, state: state)
    }

    private func batchLabel(_ operation: BatchOperation, count: Int) -> String {
        switch operation {
        case .complete: return "批量完成 \(count) 项"
        case .reopen: return "批量恢复 \(count) 项"
        case .delete: return "批量删除 \(count) 项"
        case .addTag(let tag): return "批量添加标签 #\(tag)"
        case .removeTag(let tag): return "批量移除标签 #\(tag)"
        case .setImportant(let important): return important ? "批量标为重要" : "批量取消重要"
        }
    }

    private func loadIfNeeded() {
        guard !loaded else { return }
        loaded = true
        let fm = FileManager.default
        if fm.fileExists(atPath: fileURL.path) {
            do {
                let data = try Data(contentsOf: fileURL)
                state = try JSONDecoder().decode(StorePersistedState.self, from: data)
            } catch {
                let backup = fileURL.deletingLastPathComponent()
                    .appendingPathComponent("store.corrupt-\(Int(Date().timeIntervalSince1970)).json")
                try? fm.moveItem(at: fileURL, to: backup)
            }
        } else if !state.entries.isEmpty {
            try? persist()
        }
    }

    private func persist() throws {
        let fm = FileManager.default
        let directory = fileURL.deletingLastPathComponent()
        do {
            try fm.createDirectory(at: directory, withIntermediateDirectories: true)
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
            let data = try encoder.encode(state)
            try data.write(to: fileURL, options: .atomic)
            Self.applyDataProtection(to: fileURL)
            Self.applyDataProtection(to: directory)
        } catch {
            throw LocalStoreError.persistFailed(error.localizedDescription)
        }
    }

    private static func applyDataProtection(to url: URL) {
        #if canImport(Darwin)
        try? FileManager.default.setAttributes(
            [.protectionKey: FileProtectionType.complete],
            ofItemAtPath: url.path
        )
        #endif
    }
}
