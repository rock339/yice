import Foundation
import YiceDomain
import YiceStore

/// 一次同步的汇总报告（单一 yice 后端）。
public struct SyncReport: Sendable {
    public var syncedAt: Date
    /// 本次推送的 mutation 数量。
    public var pushed: Int
    /// 服务端逐条 applied 数量。
    public var applied: Int
    /// 本次推送返回 conflict 的数量。
    public var conflicts: Int
    /// 本次推送返回 rejected 的数量。
    public var rejected: Int
    /// 本次拉取/快照应用到的条目数量。
    public var pulled: Int
    /// 本次拉取/快照处理到的墓碑数量。
    public var deleted: Int
    public var cursor: Int64?
    public var projectionEpoch: Int64
    public var didBootstrap: Bool
    /// 同步结束后仍待推送的数量（含未解决的冲突/被拒绝项之外的 pending）。
    public var pending: Int
    public var conflictDetails: [SyncConflict]
    public var message: String?

    public init(
        syncedAt: Date = Date(),
        pushed: Int = 0,
        applied: Int = 0,
        conflicts: Int = 0,
        rejected: Int = 0,
        pulled: Int = 0,
        deleted: Int = 0,
        cursor: Int64? = nil,
        projectionEpoch: Int64 = 0,
        didBootstrap: Bool = false,
        pending: Int = 0,
        conflictDetails: [SyncConflict] = [],
        message: String? = nil
    ) {
        self.syncedAt = syncedAt
        self.pushed = pushed
        self.applied = applied
        self.conflicts = conflicts
        self.rejected = rejected
        self.pulled = pulled
        self.deleted = deleted
        self.cursor = cursor
        self.projectionEpoch = projectionEpoch
        self.didBootstrap = didBootstrap
        self.pending = pending
        self.conflictDetails = conflictDetails
        self.message = message
    }

    public var ok: Bool { conflicts == 0 && rejected == 0 }
}

/// 单一 yice 后端的同步编排器：
/// - bootstrap（无游标或 `cursor_expired` + `details.resync_required`）：单事务快照 + 游标重建
/// - push：`POST /api/v1/sync/push`，`Idempotency-Key` 复用，逐条 applied/conflict/rejected
/// - pull：`GET /api/v1/sync/pull?cursor&limit`，按序应用并提交本地事务后才推进游标
/// - `projection_epoch` 变化写入本地，供日历缓存失效
public actor SyncEngine {
    private let store: LocalStore
    private var config: YiceServiceConfig
    private let transport: HTTPTransport
    private let calendar: Calendar

    public init(
        store: LocalStore,
        config: YiceServiceConfig,
        transport: HTTPTransport = URLSessionTransport(),
        calendar: Calendar = YiceCalendar.calendar
    ) {
        self.store = store
        self.config = config
        self.transport = transport
        self.calendar = calendar
    }

    public func updateConfig(_ config: YiceServiceConfig) {
        self.config = config
    }

    public var currentConfig: YiceServiceConfig { config }

    /// 完整同步：必要时 bootstrap → 推送 pending outbox → 增量拉取直到游标追平。
    public func syncNow() async throws -> SyncReport {
        guard config.isConfigured else {
            throw YiceAPIError.notConfigured
        }
        let client = YiceAPIClient(config: config, transport: transport)
        var report = SyncReport()

        if await store.syncCursor() == nil {
            try await bootstrap(client: client, report: &report)
        }

        let pending = await store.pendingOutbox()
        if !pending.isEmpty {
            try await pushPending(client: client, report: &report)
        }

        try await pullChanges(client: client, report: &report)

        report.syncedAt = Date()
        report.cursor = await store.syncCursor()
        report.projectionEpoch = await store.projectionEpoch()
        report.pending = await store.pendingOutbox().count
        report.conflictDetails = await store.conflicts()
        if report.conflicts > 0 || report.rejected > 0 {
            let parts = [
                report.conflicts > 0 ? "冲突 \(report.conflicts) 条（已保留本地草稿）" : nil,
                report.rejected > 0 ? "被拒绝 \(report.rejected) 条" : nil,
            ].compactMap { $0 }
            report.message = parts.joined(separator: "；")
        }
        return report
    }

    /// 仅拉取，不推送本地 outbox。用于手动刷新。
    public func pullOnly() async throws -> SyncReport {
        guard config.isConfigured else { throw YiceAPIError.notConfigured }
        let client = YiceAPIClient(config: config, transport: transport)
        var report = SyncReport()
        if await store.syncCursor() == nil {
            try await bootstrap(client: client, report: &report)
        }
        try await pullChanges(client: client, report: &report)
        report.syncedAt = Date()
        report.cursor = await store.syncCursor()
        report.projectionEpoch = await store.projectionEpoch()
        report.pending = await store.pendingOutbox().count
        report.conflictDetails = await store.conflicts()
        return report
    }

    /// 手动重建快照。
    public func bootstrapNow() async throws -> SyncReport {
        guard config.isConfigured else { throw YiceAPIError.notConfigured }
        let client = YiceAPIClient(config: config, transport: transport)
        var report = SyncReport()
        try await bootstrap(client: client, report: &report)
        report.syncedAt = Date()
        report.cursor = await store.syncCursor()
        report.projectionEpoch = await store.projectionEpoch()
        report.pending = await store.pendingOutbox().count
        report.conflictDetails = await store.conflicts()
        return report
    }

    // MARK: - Bootstrap

    private func bootstrap(client: YiceAPIClient, report: inout SyncReport) async throws {
        let response = try await client.bootstrap()
        let mapped = mapBootstrapEntities(response.entities)
        let result = try await store.applyBootstrap(
            entries: mapped.entries,
            records: mapped.records,
            cursor: response.cursor,
            projectionEpoch: response.projectionEpoch
        )
        report.didBootstrap = true
        report.pulled += result.upserted
        report.deleted += mapped.deletedCount
        report.cursor = response.cursor
        report.projectionEpoch = response.projectionEpoch
    }

    // MARK: - Push

    private func pushPending(client: YiceAPIClient, report: inout SyncReport) async throws {
        let encoder = JSONEncoder()
        while true {
            let allPending = await store.pendingOutbox()
            if allPending.isEmpty { return }
            var batch: [OutboxMutation] = []
            var mutations: [SyncMutation] = []
            var estimatedBytes = 64
            for mutation in allPending {
                let built = try makeMutation(mutation)
                let size = (try? encoder.encode(built).count) ?? 0
                // 服务端限制单批 ≤500 mutations / 12 MiB；客户端按 8 MiB 保守切批。
                if !batch.isEmpty && (batch.count >= 500 || estimatedBytes + size + 1 > 8 * 1024 * 1024) {
                    break
                }
                batch.append(mutation)
                mutations.append(built)
                estimatedBytes += size + 1
            }
            let hadMore = batch.count < allPending.count
            let shouldContinue = try await pushBatch(batch, mutations: mutations, client: client, report: &report)
            if !shouldContinue || !hadMore { return }
        }
    }

    /// 返回 false 表示本批有缺失结果/已中断，本轮不再继续下一批。
    private func pushBatch(
        _ pending: [OutboxMutation],
        mutations: [SyncMutation],
        client: YiceAPIClient,
        report: inout SyncReport
    ) async throws -> Bool {
        let key: String
        if let storedKey = await store.pendingPushKey() {
            key = storedKey
        } else {
            key = "yice-push-" + UUID().uuidString.lowercased()
            try await store.setPendingPushKey(key)
        }
        report.pushed += mutations.count

        let response: SyncPushResponse
        do {
            response = try await client.push(SyncPushRequest(mutations: mutations), idempotencyKey: key)
        } catch let error as YiceAPIError {
            let message = error.errorDescription ?? String(describing: error)
            let opIDs = Set(pending.map { $0.opID })
            switch error {
            case .transport(_), .decoding(_):
                try await store.markOutboxTransportFailure(opIDs: opIDs, error: message)
                throw error
            case .unauthorized(_, _), .forbidden(_, _), .csrfFailed(_), .setupRequired, .sessionRevoked, .accountDisabled, .notConfigured, .invalidURL(_):
                // 认证/配置问题：保持 pending 原样，修复配置或重新登录后可重试。
                throw error
            case .http(let status, let code, _):
                if status >= 500 || status == 429 || status == 408 {
                    try await store.markOutboxTransportFailure(opIDs: opIDs, error: message)
                    throw error
                }
                if status == 409 && code == YiceErrorCode.idempotencyConflict.rawValue {
                    try await store.setPendingPushKey(nil)
                    throw error
                }
                // 其余请求级 4xx（非法请求/载荷过大等）原样重试必然再次失败，
                // 标记 rejected 暴露给用户，避免 outbox 永久卡死。
                for item in pending {
                    try await store.markOutboxRejected(opID: item.opID, error: message)
                }
                report.rejected += pending.count
                throw error
            default:
                try await store.markOutboxTransportFailure(opIDs: opIDs, error: message)
                throw error
            }
        } catch {
            let message = (error as? LocalizedError)?.errorDescription ?? String(describing: error)
            try await store.markOutboxTransportFailure(opIDs: Set(pending.map { $0.opID }), error: message)
            throw error
        }

        try await store.setProjectionEpoch(response.projectionEpoch)
        report.projectionEpoch = response.projectionEpoch

        let byOpID = Dictionary(uniqueKeysWithValues: pending.map { ($0.opID, $0) })
        var seen = Set<String>()
        var handled: [(opID: String, entryID: String, rev: Int64?)] = []

        for result in response.results {
            seen.insert(result.opID)
            guard let mutation = byOpID[result.opID] else { continue }
            switch result.status {
            case .applied:
                handled.append((result.opID, mutation.entryID, result.rev))
                report.applied += 1
            case .conflict:
                try await store.markOutboxConflict(
                    opID: result.opID,
                    current: result.current,
                    message: result.error ?? YiceErrorCode.versionConflict.rawValue
                )
                report.conflicts += 1
            case .rejected:
                try await store.markOutboxRejected(
                    opID: result.opID,
                    error: result.error ?? "rejected"
                )
                report.rejected += 1
            }
        }

        // applied 的条目先回填 rev，再统一清理 outbox。
        for item in handled {
            if mutationKind(pending, opID: item.opID) == "item", let rev = item.rev {
                try await store.applyServerRev(entryID: item.entryID, rev: rev)
            }
        }
        if !handled.isEmpty {
            try await store.acknowledgeApplied(opIDs: Set(handled.map { $0.opID }))
        }

        // 服务端漏返回结果的 op 按传输失败处理，保留 pending 等待下次重试。
        let missing = pending.map { $0.opID }.filter { !seen.contains($0) }
        if !missing.isEmpty {
            try await store.markOutboxTransportFailure(
                opIDs: Set(missing),
                error: "服务端未返回该 op_id 的结果"
            )
            // 本批已处理项可能已移出 outbox，下一批请求体不同，必须换新的幂等键。
            try await store.setPendingPushKey(nil)
            return false
        }
        // 无论后面是否还有下一批，本批结束后下一请求体都会变化，清空批量幂等键。
        try await store.setPendingPushKey(nil)
        return true
    }

    private func mutationKind(_ pending: [OutboxMutation], opID: String) -> String? {
        pending.first { $0.opID == opID }?.entityKind
    }

    private func makeMutation(_ mutation: OutboxMutation) throws -> SyncMutation {
        let rawID: String
        if mutation.entityKind == "item" {
            rawID = EntryID(string: mutation.entryID)?.rawValue ?? mutation.entryID
        } else {
            rawID = mutation.entryID
        }
        let op: SyncOp = mutation.operation == .delete ? .delete : .upsert

        if mutation.entityKind == "item" {
            if mutation.operation == .delete {
                return SyncMutation(
                    opID: mutation.opID,
                    kind: .item,
                    id: rawID,
                    op: .delete,
                    baseRev: mutation.baseRev,
                    data: nil
                )
            }
            guard let entry = mutation.entry else {
                throw YiceAPIError.invalidArgument("item 变更缺少条目快照 \(mutation.entryID)")
            }
            let item = SyncItemMapper.toItemData(entry: entry, calendar: calendar)
            let data = try JSONValue.fromEncodable(item)
            return SyncMutation(
                opID: mutation.opID,
                kind: .item,
                id: rawID,
                op: .upsert,
                baseRev: mutation.baseRev,
                data: data
            )
        }

        guard let kind = SyncEntityKind(rawValue: mutation.entityKind) else {
            throw YiceAPIError.invalidArgument("未知同步实体类型 \(mutation.entityKind)")
        }
        return SyncMutation(
            opID: mutation.opID,
            kind: kind,
            id: rawID,
            op: op,
            baseRev: mutation.baseRev,
            data: mutation.data
        )
    }

    // MARK: - Pull

    private func pullChanges(client: YiceAPIClient, report: inout SyncReport) async throws {
        var pages = 0
        let maxPages = 50
        while pages < maxPages {
            let cursor = await store.syncCursor() ?? 0
            let response: SyncPullResponse
            do {
                response = try await client.pull(cursor: cursor, limit: 200)
            } catch let error as YiceAPIError where error.isResyncRequired {
                try await bootstrap(client: client, report: &report)
                return
            }

            let mapped = mapChanges(response.changes)
            let nextCursor = response.nextCursor ?? cursor
            let applied = try await store.applySyncPull(
                entries: mapped.entries,
                deletedEntrySourceIDs: mapped.deletedEntrySourceIDs,
                records: mapped.records,
                cursor: nextCursor,
                projectionEpoch: response.projectionEpoch
            )
            report.pulled += applied.upserted
            report.deleted += applied.deleted
            report.cursor = nextCursor
            report.projectionEpoch = response.projectionEpoch
            pages += 1

            // 只有服务端给出更靠后的游标且 has_more 才继续翻页；空页或重复游标即停止。
            guard response.hasMore,
                  let returnedNext = response.nextCursor,
                  returnedNext > cursor else {
                break
            }
        }
    }

    // MARK: - 映射

    private struct MappedChanges {
        var entries: [Entry] = []
        var deletedEntrySourceIDs: [String] = []
        var records: [SyncRecord] = []
        var deletedCount: Int { deletedEntrySourceIDs.count }
    }

    private func mapBootstrapEntities(_ entities: [SyncBootstrapEntity]) -> MappedChanges {
        var mapped = MappedChanges()
        for entity in entities {
            let deletedAt = deletedTimestamp(in: entity.data)
            mapped.records.append(SyncRecord(
                kind: entity.kind.rawValue,
                id: entity.id,
                rev: entity.rev,
                deletedAt: deletedAt,
                data: entity.data
            ))
            guard entity.kind == .item else { continue }
            if deletedAt != nil {
                mapped.deletedEntrySourceIDs.append(entity.id)
                continue
            }
            guard let data = entity.data,
                  let item = try? data.decode(SyncItemData.self),
                  let entry = SyncItemMapper.toEntry(item: item, calendar: calendar) else {
                continue
            }
            var stored = entry
            stored.rev = entity.rev
            mapped.entries.append(stored)
        }
        return mapped
    }

    private func mapChanges(_ changes: [SyncChange]) -> MappedChanges {
        var mapped = MappedChanges()
        for change in changes {
            let dataDeletedAt = deletedTimestamp(in: change.data)
            let deletedAt: YiceTimestamp? = dataDeletedAt
                ?? (change.op == .delete ? (change.changedAt ?? YiceTimestamp(date: Date(timeIntervalSince1970: 0))) : nil)
            mapped.records.append(SyncRecord(
                kind: change.kind.rawValue,
                id: change.id,
                rev: change.rev,
                deletedAt: deletedAt,
                data: change.data
            ))
            guard change.kind == .item else { continue }
            if change.op == .delete || deletedAt != nil {
                mapped.deletedEntrySourceIDs.append(change.id)
                continue
            }
            guard let data = change.data,
                  let item = try? data.decode(SyncItemData.self),
                  let entry = SyncItemMapper.toEntry(item: item, calendar: calendar) else {
                continue
            }
            var stored = entry
            stored.rev = change.rev
            mapped.entries.append(stored)
        }
        return mapped
    }

    private func deletedTimestamp(in data: JSONValue?) -> YiceTimestamp? {
        guard let raw = data?["deleted_at"]?.stringValue else { return nil }
        return YiceTimestamp(string: raw)
    }
}
