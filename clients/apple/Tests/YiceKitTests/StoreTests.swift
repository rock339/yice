import XCTest
import Foundation
import YiceDomain
import YiceStore

final class StoreTests: XCTestCase {
    private func tempURL(_ name: String = "store.json") -> URL {
        FileManager.default.temporaryDirectory
            .appendingPathComponent("yice-tests-\(UUID().uuidString)", isDirectory: true)
            .appendingPathComponent(name)
    }

    private func sampleTodo(id: String = "t1", title: String = "写测试") -> Entry {
        Entry(
            id: Entry.makeID(service: .yice, rawID: id),
            kind: .todo,
            source: .yice,
            sourceID: id,
            title: title,
            timelineDate: Date(timeIntervalSince1970: 1_800_000_000),
            payload: .todo(TodoPayload(listID: "l1", listName: "工作"))
        )
    }

    func testCreateQueuesOutboxWithOpIDAndPersists() async throws {
        let url = tempURL()
        let store = LocalStore(fileURL: url)
        let created = try await store.create(sampleTodo())
        XCTAssertEqual(created.syncState, .pending)
        let entries = await store.allEntries()
        XCTAssertEqual(entries.count, 1)
        let outbox = await store.outbox()
        XCTAssertEqual(outbox.count, 1)
        XCTAssertEqual(outbox.first?.operation, .upsert)
        XCTAssertEqual(outbox.first?.entityKind, "item")
        XCTAssertEqual(outbox.first?.entryID, created.id)
        XCTAssertNil(outbox.first?.baseRev)
        XCTAssertFalse(outbox.first?.opID.isEmpty ?? true)
        XCTAssertEqual(outbox.first?.status, .pending)
        XCTAssertTrue(FileManager.default.fileExists(atPath: url.path))

        let reopened = LocalStore(fileURL: url)
        let restored = await reopened.allEntries()
        XCTAssertEqual(restored.map { $0.id }, [created.id])
        let reopenedOutbox = await reopened.outbox()
        XCTAssertEqual(reopenedOutbox.first?.opID, outbox.first?.opID)
    }

    func testUpdateUsesExistingRevAsBaseRev() async throws {
        let store = LocalStore(fileURL: tempURL())
        var seeded = sampleTodo()
        seeded.rev = 4
        _ = try await store.upsert(seeded, fromRemote: true)
        var entry = seeded
        entry.title = "更新后的标题"
        let updated = try await store.upsert(entry)
        XCTAssertEqual(updated.rev, 4, "本地修改不改写服务端 rev，等待 applied 回填")
        let outbox = await store.outbox()
        XCTAssertEqual(outbox.count, 1)
        XCTAssertEqual(outbox.first?.operation, .upsert)
        XCTAssertEqual(outbox.first?.baseRev, 4)
    }

    func testUndoIsSingleStep() async throws {
        let store = LocalStore(fileURL: tempURL())
        _ = try await store.create(sampleTodo(id: "t1"))
        _ = try await store.create(sampleTodo(id: "t2", title: "第二条"))
        let canUndo = await store.canUndo
        XCTAssertTrue(canUndo)
        let undoResult = try await store.undoLast()
        XCTAssertEqual(undoResult.label, "新建待办")
        let after = await store.allEntries()
        XCTAssertEqual(after.count, 1)
        XCTAssertEqual(after.first?.sourceID, "t1")
        let canUndoAgain = await store.canUndo
        XCTAssertFalse(canUndoAgain)
        do {
            _ = try await store.undoLast()
            XCTFail("第二次撤销应失败")
        } catch {
            XCTAssertEqual(error as? LocalStoreError, .emptyUndoStack)
        }
    }

    func testDeleteWritesTombstoneAndUndoRestores() async throws {
        let store = LocalStore(fileURL: tempURL())
        let entry = try await store.create(sampleTodo())
        // 标记为已同步（rev>0）后删除才需要向服务端排队 delete 并写墓碑。
        try await store.applyServerRev(entryID: entry.id, rev: 1)
        try await store.delete(id: entry.id)
        let entries = await store.allEntries()
        XCTAssertTrue(entries.isEmpty)
        let tombstones = await store.tombstones()
        XCTAssertEqual(tombstones.map { $0.sourceID }, ["t1"])
        let outbox = await store.outbox()
        XCTAssertEqual(outbox.first?.operation, .delete)
        XCTAssertEqual(outbox.first?.baseRev, 1)

        _ = try await store.undoLast()
        let restored = await store.allEntries()
        XCTAssertEqual(restored.count, 1)
        let restoredOutbox = await store.outbox()
        XCTAssertEqual(restoredOutbox.first?.operation, .upsert)
    }

    func testDeleteUnsyncedLocalEntryCancelsPendingCreate() async throws {
        let store = LocalStore(fileURL: tempURL())
        let entry = try await store.create(sampleTodo())
        try await store.delete(id: entry.id)
        let entries = await store.allEntries()
        XCTAssertTrue(entries.isEmpty)
        let outbox = await store.outbox()
        XCTAssertTrue(outbox.isEmpty, "未同步过的本地新建删除不应产生 not_found delete")
        let tombstones = await store.tombstones()
        XCTAssertTrue(tombstones.isEmpty)
    }

    func testResolveConflictClearsPendingPushKey() async throws {
        let store = LocalStore(fileURL: tempURL())
        var seeded = sampleTodo()
        seeded.rev = 2
        _ = try await store.upsert(seeded, fromRemote: true)
        var edit = seeded
        edit.title = "本地修改"
        _ = try await store.upsert(edit)
        let pendingOutbox = await store.pendingOutbox()
        let opID = try XCTUnwrap(pendingOutbox.first?.opID)
        try await store.setPendingPushKey("stale-key")
        try await store.markOutboxConflict(opID: opID, current: nil, message: "version_conflict")
        try await store.setPendingPushKey("stale-key-2")
        try await store.resolveConflict(opID: opID, adoptServer: false)
        let key = await store.pendingPushKey()
        XCTAssertNil(key, "解决冲突后必须清空旧批量幂等键")
    }

    func testBootstrapDoesNotResurrectPendingDelete() async throws {
        let store = LocalStore(fileURL: tempURL())
        var seeded = sampleTodo()
        seeded.rev = 3
        _ = try await store.upsert(seeded, fromRemote: true)
        try await store.delete(id: seeded.id)
        _ = try await store.applyBootstrap(
            entries: [seeded],
            records: [],
            cursor: 5,
            projectionEpoch: 1
        )
        let entries = await store.allEntries()
        XCTAssertTrue(entries.isEmpty, "待推送 delete 的条目不能被 bootstrap 快照复活")
    }

    func testEditDuringPushKeepsPendingAndAdvancesBaseRev() async throws {
        let store = LocalStore(fileURL: tempURL())
        var seeded = sampleTodo()
        seeded.rev = 1
        _ = try await store.upsert(seeded, fromRemote: true)
        var firstEdit = seeded
        firstEdit.title = "第一次编辑"
        _ = try await store.upsert(firstEdit)
        let firstPending = await store.pendingOutbox()
        let firstOp = try XCTUnwrap(firstPending.first?.opID)
        var secondEdit = firstEdit
        secondEdit.title = "推送期间再次编辑"
        _ = try await store.upsert(secondEdit)
        try await store.applyServerRev(entryID: seeded.id, rev: 2)
        try await store.acknowledgeApplied(opIDs: [firstOp])
        let entry = await store.entry(id: seeded.id)
        XCTAssertEqual(entry?.syncState, .pending)
        XCTAssertEqual(entry?.rev, 2)
        let pending = await store.pendingOutbox()
        XCTAssertEqual(pending.count, 1)
        XCTAssertEqual(pending.first?.baseRev, 2, "后续编辑的 baseRev 必须推进到服务端最新 rev")
    }

    func testNoopBatchPreservesUndoSlot() async throws {
        let store = LocalStore(fileURL: tempURL())
        _ = try await store.create(sampleTodo())
        let canUndoBefore = await store.canUndo
        XCTAssertTrue(canUndoBefore)
        let affected = try await store.applyBatch(ids: ["missing"], operation: .complete)
        XCTAssertEqual(affected, 0)
        let canUndoAfter = await store.canUndo
        XCTAssertTrue(canUndoAfter, "无命中批量操作不应清掉上一次撤销")
    }

    func testBatchOperationsAndSingleUndo() async throws {
        let store = LocalStore(fileURL: tempURL())
        let a = try await store.create(sampleTodo(id: "a", title: "A"))
        let b = try await store.create(sampleTodo(id: "b", title: "B"))
        let count = try await store.applyBatch(ids: [a.id, b.id], operation: .complete)
        XCTAssertEqual(count, 2)
        var entries = await store.allEntries()
        XCTAssertTrue(entries.allSatisfy { $0.isCompleted })

        _ = try await store.applyBatch(ids: [a.id, b.id], operation: .addTag("批量"))
        entries = await store.allEntries()
        XCTAssertTrue(entries.allSatisfy { $0.tags.contains("批量") })

        _ = try await store.applyBatch(ids: [a.id], operation: .delete)
        entries = await store.allEntries()
        XCTAssertEqual(entries.map { $0.sourceID }, ["b"])

        _ = try await store.undoLast()
        entries = await store.allEntries()
        XCTAssertEqual(entries.count, 2)
        XCTAssertTrue(entries.allSatisfy { $0.isCompleted && $0.tags.contains("批量") })
        let canUndoAfterBatch = await store.canUndo
        XCTAssertFalse(canUndoAfterBatch)
    }

    func testApplySyncPullCommitsEntriesRecordsCursorAndEpochAtomically() async throws {
        let store = LocalStore(fileURL: tempURL())
        let pending = try await store.create(sampleTodo(id: "pending"))
        let remote = sampleTodo(id: "remote", title: "远端")
        var remoteWithRev = remote
        remoteWithRev.rev = 3
        let record = SyncRecord(kind: "reminder", id: "rem-1", rev: 2, data: .object(["enabled": .bool(true)]))
        let result = try await store.applySyncPull(
            entries: [remoteWithRev],
            deletedEntrySourceIDs: [],
            records: [record],
            cursor: 42,
            projectionEpoch: 7
        )
        XCTAssertEqual(result.upserted, 1)
        let entries = await store.allEntries()
        XCTAssertTrue(entries.contains { $0.id == pending.id && $0.syncState == .pending })
        let storedRemote = entries.first { $0.sourceID == "remote" }
        XCTAssertEqual(storedRemote?.syncState, .synced)
        XCTAssertEqual(storedRemote?.rev, 3)
        let cursor = await store.syncCursor()
        XCTAssertEqual(cursor, 42)
        let epoch = await store.projectionEpoch()
        XCTAssertEqual(epoch, 7)
        let savedRecord = await store.syncRecord(kind: "reminder", id: "rem-1")
        XCTAssertEqual(savedRecord?.rev, 2)
        XCTAssertEqual(savedRecord?.data?["enabled"]?.boolValue, true)
    }

    func testApplySyncPullDeletesTombstonedEntry() async throws {
        let store = LocalStore(fileURL: tempURL())
        var entry = sampleTodo(id: "gone")
        _ = try await store.upsert(entry, fromRemote: true)
        entry.title = "ignored"
        let result = try await store.applySyncPull(
            entries: [],
            deletedEntrySourceIDs: ["gone"],
            records: [],
            cursor: 1,
            projectionEpoch: 1
        )
        XCTAssertEqual(result.deleted, 1)
        let remaining = await store.allEntries()
        XCTAssertTrue(remaining.isEmpty)
    }

    func testBootstrapReplacesSnapshotButKeepsLocalDraft() async throws {
        let store = LocalStore(fileURL: tempURL())
        let draft = try await store.create(sampleTodo(id: "draft"))
        let stale = try await store.upsert(sampleTodo(id: "stale"), fromRemote: true)
        XCTAssertNotNil(stale)
        let snapshot = sampleTodo(id: "server", title: "快照条目")
        let result = try await store.applyBootstrap(
            entries: [snapshot],
            records: [SyncRecord(kind: "list", id: "l1", rev: 1)],
            cursor: 99,
            projectionEpoch: 5
        )
        XCTAssertEqual(result.upserted, 1)
        let entries = await store.allEntries()
        XCTAssertEqual(Set(entries.map { $0.sourceID }), Set(["draft", "server"]))
        XCTAssertEqual(entries.first { $0.sourceID == "draft" }?.syncState, .pending)
        XCTAssertEqual(entries.first { $0.sourceID == "draft" }?.id, draft.id)
        let records = await store.syncRecords(kind: "list")
        XCTAssertEqual(records.map { $0.id }, ["l1"])
        let cursor = await store.syncCursor()
        XCTAssertEqual(cursor, 99)
    }

    func testAcknowledgeAppliedClearsOutboxAndUpdatesRev() async throws {
        let store = LocalStore(fileURL: tempURL())
        let entry = try await store.create(sampleTodo())
        let pending = await store.pendingOutbox()
        let opID = pending[0].opID
        try await store.applyServerRev(entryID: entry.id, rev: 9)
        try await store.acknowledgeApplied(opIDs: [opID])
        let outbox = await store.outbox()
        XCTAssertTrue(outbox.isEmpty)
        let stored = await store.entry(id: entry.id)
        XCTAssertEqual(stored?.syncState, .synced)
        XCTAssertEqual(stored?.rev, 9)
        let key = await store.pendingPushKey()
        XCTAssertNil(key)
    }

    func testConflictAndRejectedStates() async throws {
        let store = LocalStore(fileURL: tempURL())
        let a = try await store.create(sampleTodo(id: "a"))
        let b = try await store.create(sampleTodo(id: "b"))
        let pending = await store.pendingOutbox()
        guard let opA = pending.first(where: { $0.entryID == a.id })?.opID,
              let opB = pending.first(where: { $0.entryID == b.id })?.opID else {
            return XCTFail("缺少 outbox")
        }
        try await store.markOutboxConflict(opID: opA, current: .object(["title": .string("服务端")]), message: "version_conflict")
        try await store.markOutboxRejected(opID: opB, error: "diary_date_taken")

        let outbox = await store.outbox()
        XCTAssertEqual(outbox.first { $0.opID == opA }?.status, .conflict)
        XCTAssertEqual(outbox.first { $0.opID == opB }?.status, .rejected)
        let remainingPending = await store.pendingOutbox()
        XCTAssertTrue(remainingPending.isEmpty)
        let conflicts = await store.conflicts()
        XCTAssertEqual(conflicts.map { $0.opID }, [opA])
        let entryA = await store.entry(id: a.id)
        let entryB = await store.entry(id: b.id)
        XCTAssertEqual(entryA?.syncState, .conflict)
        XCTAssertEqual(entryB?.syncState, .failed)
    }

    func testRawMutationAndTransportFailureKeepPending() async throws {
        let store = LocalStore(fileURL: tempURL())
        let raw = try await store.enqueueRawMutation(
            entityKind: "reminder",
            entityID: "rem-1",
            operation: .upsert,
            baseRev: 2,
            data: .object(["item_id": .string("item-1")])
        )
        XCTAssertEqual(raw.entityKind, "reminder")
        XCTAssertEqual(raw.baseRev, 2)
        try await store.markOutboxTransportFailure(opIDs: [raw.opID], error: "offline")
        let pending = await store.pendingOutbox()
        XCTAssertEqual(pending.count, 1)
        XCTAssertEqual(pending[0].attempts, 1)
        XCTAssertEqual(pending[0].lastError, "offline")
    }

    func testTagsAreIdempotent() async throws {
        let store = LocalStore(fileURL: tempURL())
        let first = try await store.addTag(name: "工作")
        let second = try await store.addTag(name: "工作")
        XCTAssertEqual(first.id, second.id)
        let tags = await store.tags()
        XCTAssertEqual(tags.count, 1)
    }

    func testConflictDraftProtectedFromRemoteUpdateAndRestoredFromSnapshot() async throws {
        let store = LocalStore(fileURL: tempURL())
        let local = try await store.create(sampleTodo(id: "conflict-1", title: "本地草稿"))
        let pending = await store.pendingOutbox()
        let opID = pending[0].opID
        try await store.markOutboxConflict(
            opID: opID,
            current: .object(["rev": .int(5), "title": .string("服务端版本")]),
            message: "version_conflict"
        )

        var remote = sampleTodo(id: "conflict-1", title: "远端更新")
        remote.rev = 5
        _ = try await store.applySyncPull(
            entries: [remote],
            deletedEntrySourceIDs: [],
            records: [],
            cursor: 10,
            projectionEpoch: 2
        )

        // 冲突草稿必须保留，不能被远端更新覆盖。
        let afterPull = await store.entry(id: local.id)
        XCTAssertEqual(afterPull?.title, "本地草稿")
        XCTAssertEqual(afterPull?.syncState, .conflict)

        // 选择保留本地：从 mutation 快照恢复本地条目并恢复 pending。
        try await store.resolveConflict(opID: opID, adoptServer: false)
        let restored = await store.entry(id: local.id)
        XCTAssertEqual(restored?.title, "本地草稿")
        XCTAssertEqual(restored?.syncState, .pending)
        let pendingOutbox = await store.pendingOutbox()
        XCTAssertEqual(pendingOutbox.first?.opID, opID)

        // 再次冲突后明确选择采用服务端版本，才允许后续远端更新覆盖本地。
        try await store.markOutboxConflict(opID: opID, current: .object(["rev": .int(6)]), message: "version_conflict")
        try await store.resolveConflict(opID: opID, adoptServer: true)
        let clearedOutbox = await store.outbox()
        XCTAssertTrue(clearedOutbox.isEmpty)
        remote.rev = 6
        _ = try await store.applySyncPull(
            entries: [remote],
            deletedEntrySourceIDs: [],
            records: [],
            cursor: 11,
            projectionEpoch: 2
        )
        let serverWins = await store.entry(id: local.id)
        XCTAssertEqual(serverWins?.title, "远端更新")
        XCTAssertEqual(serverWins?.syncState, .synced)
    }

    func testPersistFailurePropagatesAndDoesNotAdvanceCursor() async throws {
        let base = FileManager.default.temporaryDirectory
            .appendingPathComponent("yice-persist-fail-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: base, withIntermediateDirectories: true)
        let blocker = base.appendingPathComponent("not-a-directory")
        try Data("blocker".utf8).write(to: blocker)
        let store = LocalStore(fileURL: blocker.appendingPathComponent("store.json"))

        do {
            _ = try await store.create(sampleTodo())
            XCTFail("落盘失败应向上抛出")
        } catch let error as LocalStoreError {
            guard case .persistFailed = error else {
                return XCTFail("应为 persistFailed，实际 \(error)")
            }
        }

        do {
            _ = try await store.applySyncPull(
                entries: [sampleTodo(id: "remote-1")],
                deletedEntrySourceIDs: [],
                records: [],
                cursor: 42,
                projectionEpoch: 1
            )
            XCTFail("落盘失败时 applySyncPull 应抛出")
        } catch is LocalStoreError {
            // expected
        }
        let cursor = await store.syncCursor()
        XCTAssertNil(cursor, "落盘失败不得推进同步游标")
        let entries = await store.allEntries()
        XCTAssertTrue(entries.isEmpty, "落盘失败应回滚内存状态")
    }

    func testAttachmentStoreSavesLoadsAndRejectsNonImage() async throws {
        let dir = tempURL().deletingLastPathComponent().appendingPathComponent("attachments", isDirectory: true)
        let store = AttachmentStore(directoryURL: dir)
        let png = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01])
        let attachment = try await store.save(data: png, filename: "sample.png", mediaType: "image/png")
        XCTAssertEqual(attachment.mediaType, "image/png")
        XCTAssertEqual(attachment.byteSize, png.count)
        XCTAssertTrue(attachment.isImage)
        let loaded = try await store.data(for: attachment.id)
        XCTAssertEqual(loaded, png)

        let reloaded = AttachmentStore(directoryURL: dir)
        let all = await reloaded.all()
        XCTAssertEqual(all.map { $0.id }, [attachment.id])

        do {
            _ = try await store.save(data: Data("text".utf8), filename: "a.txt", mediaType: "text/plain")
            XCTFail("应拒绝非图片")
        } catch {
            XCTAssertEqual(error as? AttachmentStoreError, .notImage("text/plain"))
        }
        try await store.delete(id: attachment.id)
        let afterDelete = await store.all()
        XCTAssertTrue(afterDelete.isEmpty)
    }
}
