import XCTest
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import YiceDomain
import YiceStore
import YiceSync

final class SyncTests: XCTestCase {
    // MARK: - Fixtures

    private func tempStoreURL() -> URL {
        FileManager.default.temporaryDirectory
            .appendingPathComponent("yice-sync-tests-\(UUID().uuidString)", isDirectory: true)
            .appendingPathComponent("store.json")
    }

    private func config(token: String? = "session-token") -> YiceServiceConfig {
        YiceServiceConfig(
            serverURL: URL(string: "https://yice.example.com")!,
            sessionToken: token,
            clientKind: .ios,
            deviceName: "Test Device"
        )
    }

    private func stub(status: Int = 200, json: Any, headers: [String: String] = [:]) -> MockTransport.Stub {
        let data: Data
        if JSONSerialization.isValidJSONObject(json) {
            data = (try? JSONSerialization.data(withJSONObject: json)) ?? Data()
        } else {
            data = Data()
        }
        return MockTransport.Stub(status: status, data: data, headers: headers)
    }

    private func stub(status: Int, raw: String, headers: [String: String] = [:]) -> MockTransport.Stub {
        MockTransport.Stub(status: status, data: Data(raw.utf8), headers: headers)
    }

    private func stubNoContent() -> MockTransport.Stub {
        MockTransport.Stub(status: 204, data: Data(), headers: [:])
    }

    private func todoItemData(
        id: String,
        title: String,
        rev: Int,
        createdAt: String = "2023-11-14T22:13:20Z",
        updatedAt: String = "2023-11-14T22:15:00Z",
        deletedAt: String? = nil,
        dueDate: String? = "2026-12-20"
    ) -> [String: Any] {
        var data: [String: Any] = [
            "id": id,
            "type": "todo",
            "title": title,
            "body_md": "",
            "tag_ids": [],
            "created_at": createdAt,
            "updated_at": updatedAt,
            "rev": rev,
            "status": "open",
            "priority": 0,
        ]
        if let dueDate { data["due_date"] = dueDate }
        if let deletedAt { data["deleted_at"] = deletedAt }
        return data
    }

    private func memoItemData(id: String, title: String, body: String = "", rev: Int) -> [String: Any] {
        [
            "id": id,
            "type": "memo",
            "title": title,
            "body_md": body,
            "tag_ids": [],
            "created_at": "2023-11-14T22:13:20Z",
            "updated_at": "2023-11-14T22:15:00Z",
            "rev": rev,
        ]
    }

    private func change(
        seq: Int,
        kind: String = "item",
        id: String,
        rev: Int,
        op: String = "upsert",
        data: Any? = nil,
        changedAt: String = "2023-11-14T22:16:40Z"
    ) -> [String: Any] {
        var value: [String: Any] = [
            "seq": seq,
            "kind": kind,
            "id": id,
            "rev": rev,
            "op": op,
            "changed_at": changedAt,
        ]
        if let data { value["data"] = data }
        return value
    }

    private func localTodo(id: String = "local-1", title: String = "本地任务") -> Entry {
        Entry(
            id: Entry.makeID(service: .yice, rawID: id),
            kind: .todo,
            source: .yice,
            sourceID: id,
            title: title,
            timelineDate: Date(timeIntervalSince1970: 1_797_465_600), // 2026-12-17 UTC+8 00:00
            isAllDay: true,
            createdAt: Date(timeIntervalSince1970: 1_700_000_000),
            updatedAt: Date(timeIntervalSince1970: 1_700_000_000),
            payload: .todo(TodoPayload(listID: "l1", dueDate: Date(timeIntervalSince1970: 1_797_465_600), notes: "本地备注"))
        )
    }

    // MARK: - 同步协议

    func testSyncBootstrapPushPullWireContract() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        let created = try await store.create(localTodo())
        let pending = await store.pendingOutbox()
        let opID = pending[0].opID

        let bootstrap: [String: Any] = [
            "cursor": 10,
            "projection_epoch": 3,
            "entities": [
                ["kind": "item", "id": "remote-1", "rev": 1, "data": todoItemData(id: "remote-1", title: "远端1", rev: 1)],
            ],
        ]
        let push: [String: Any] = [
            "projection_epoch": 4,
            "results": [["op_id": opID, "status": "applied", "rev": 7]],
        ]
        let pull1: [String: Any] = [
            "cursor": 12,
            "next_cursor": 12,
            "has_more": true,
            "projection_epoch": 4,
            "changes": [
                change(seq: 11, id: "remote-1", rev: 2, op: "delete", data: ["deleted_at": "2023-11-14T22:16:40Z"]),
                change(seq: 12, id: "remote-2", rev: 1, data: memoItemData(id: "remote-2", title: "远端备忘", body: "正文", rev: 1)),
                change(seq: 13, kind: "reminder", id: "rem-1", rev: 1, data: ["item_id": "remote-2", "enabled": true]),
            ],
        ]
        let pull2: [String: Any] = [
            "cursor": 12,
            "next_cursor": 12,
            "has_more": false,
            "projection_epoch": 4,
            "changes": [],
        ]
        let transport = MockTransport([
            stub(json: bootstrap), stub(json: push), stub(json: pull1), stub(json: pull2),
        ])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        let report = try await engine.syncNow()

        XCTAssertTrue(report.didBootstrap)
        XCTAssertEqual(report.pushed, 1)
        XCTAssertEqual(report.applied, 1)
        XCTAssertEqual(report.conflicts, 0)
        XCTAssertEqual(report.rejected, 0)
        XCTAssertEqual(report.pulled, 2)
        XCTAssertEqual(report.deleted, 1)
        XCTAssertEqual(report.cursor, 12)
        XCTAssertEqual(report.projectionEpoch, 4)
        XCTAssertEqual(report.pending, 0)

        let entries = await store.allEntries()
        XCTAssertFalse(entries.contains { $0.sourceID == "remote-1" })
        let remoteMemo = entries.first { $0.sourceID == "remote-2" }
        XCTAssertEqual(remoteMemo?.kind, .memo)
        XCTAssertEqual(remoteMemo?.syncState, .synced)
        XCTAssertEqual(remoteMemo?.rev, 1)
        let localAfter = entries.first { $0.id == created.id }
        XCTAssertEqual(localAfter?.syncState, .synced)
        XCTAssertEqual(localAfter?.rev, 7)
        let cursor = await store.syncCursor()
        XCTAssertEqual(cursor, 12)
        let epoch = await store.projectionEpoch()
        XCTAssertEqual(epoch, 4)
        let reminderRecord = await store.syncRecord(kind: "reminder", id: "rem-1")
        XCTAssertEqual(reminderRecord?.rev, 1)
        let outbox = await store.outbox()
        XCTAssertTrue(outbox.isEmpty)
        let key = await store.pendingPushKey()
        XCTAssertNil(key)

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.map { $0.url?.path }, [
            "/api/v1/sync/bootstrap",
            "/api/v1/sync/push",
            "/api/v1/sync/pull",
            "/api/v1/sync/pull",
        ])
        XCTAssertEqual(requests.map { $0.httpMethod }, ["GET", "POST", "GET", "GET"])
        for request in requests {
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer session-token")
        }
        XCTAssertEqual(requests[2].url?.query, "cursor=10&limit=200")
        XCTAssertEqual(requests[3].url?.query, "cursor=12&limit=200")

        // 推送请求体严格遵循 §4.2 字段名
        let idempotencyKey = requests[1].value(forHTTPHeaderField: "Idempotency-Key")
        XCTAssertFalse((idempotencyKey ?? "").isEmpty)
        let pushBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[1].httpBody ?? Data()) as? [String: Any])
        let mutations = try XCTUnwrap(pushBody["mutations"] as? [[String: Any]])
        XCTAssertEqual(mutations.count, 1)
        XCTAssertEqual(mutations[0]["op_id"] as? String, opID)
        XCTAssertEqual(mutations[0]["kind"] as? String, "item")
        XCTAssertEqual(mutations[0]["id"] as? String, "local-1")
        XCTAssertEqual(mutations[0]["op"] as? String, "upsert")
        XCTAssertEqual(mutations[0]["base_rev"] as? Int, 0)
        let data = try XCTUnwrap(mutations[0]["data"] as? [String: Any])
        XCTAssertEqual(data["type"] as? String, "todo")
        XCTAssertEqual(data["title"] as? String, "本地任务")
        XCTAssertEqual(data["body_md"] as? String, "本地备注")
        XCTAssertEqual(data["list_id"] as? String, "l1")
        XCTAssertEqual(data["due_date"] as? String, "2026-12-17")
        XCTAssertEqual(data["status"] as? String, "open")
        XCTAssertNotNil(data["created_at"] as? String)
        XCTAssertNotNil(data["updated_at"] as? String)
    }

    func testConflictAndRejectedDoNotBlockOtherMutations() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        let a = try await store.create(localTodo(id: "a", title: "A"))
        let b = try await store.create(localTodo(id: "b", title: "B"))
        let c = try await store.create(localTodo(id: "c", title: "C"))
        let pending = await store.pendingOutbox()
        let opA = pending.first { $0.entryID == a.id }!.opID
        let opB = pending.first { $0.entryID == b.id }!.opID
        let opC = pending.first { $0.entryID == c.id }!.opID

        let bootstrap: [String: Any] = ["cursor": 1, "projection_epoch": 1, "entities": []]
        let push: [String: Any] = [
            "projection_epoch": 2,
            "results": [
                ["op_id": opA, "status": "applied", "rev": 2],
                ["op_id": opB, "status": "conflict", "error": "version_conflict", "current": ["title": "服务端版本"]],
                ["op_id": opC, "status": "rejected", "error": "diary_date_taken"],
            ],
        ]
        let pull: [String: Any] = ["cursor": 1, "next_cursor": 1, "has_more": false, "projection_epoch": 2, "changes": []]
        let transport = MockTransport([stub(json: bootstrap), stub(json: push), stub(json: pull)])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        let report = try await engine.syncNow()

        XCTAssertEqual(report.pushed, 3)
        XCTAssertEqual(report.applied, 1)
        XCTAssertEqual(report.conflicts, 1)
        XCTAssertEqual(report.rejected, 1)
        XCTAssertFalse(report.ok)
        XCTAssertEqual(report.conflictDetails.map { $0.opID }, [opB])
        XCTAssertEqual(report.conflictDetails.first?.current?["title"]?.stringValue, "服务端版本")

        let entries = await store.allEntries()
        XCTAssertEqual(entries.first { $0.sourceID == "a" }?.syncState, .synced)
        XCTAssertEqual(entries.first { $0.sourceID == "a" }?.rev, 2)
        XCTAssertEqual(entries.first { $0.sourceID == "b" }?.syncState, .conflict)
        XCTAssertEqual(entries.first { $0.sourceID == "c" }?.syncState, .failed)
        let outbox = await store.outbox()
        XCTAssertEqual(outbox.first { $0.opID == opB }?.status, .conflict)
        XCTAssertEqual(outbox.first { $0.opID == opC }?.status, .rejected)
        let remainingPending = await store.pendingOutbox()
        XCTAssertTrue(remainingPending.isEmpty)
    }

    func testResyncRequiredTriggersBootstrap() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        _ = try await store.applySyncPull(entries: [], deletedEntrySourceIDs: [], records: [], cursor: 5, projectionEpoch: 1)

        let resyncError: [String: Any] = [
            "error": [
                "code": "cursor_expired",
                "message": "cursor expired",
                "details": ["resync_required": true, "bootstrap": "/api/v1/sync/bootstrap"],
            ],
        ]
        let bootstrap: [String: Any] = [
            "cursor": 20,
            "projection_epoch": 5,
            "entities": [
                ["kind": "item", "id": "remote-x", "rev": 1, "data": memoItemData(id: "remote-x", title: "快照备忘", rev: 1)],
            ],
        ]
        let transport = MockTransport([
            stub(status: 409, json: resyncError),
            stub(json: bootstrap),
        ])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        let report = try await engine.syncNow()

        XCTAssertTrue(report.didBootstrap)
        XCTAssertEqual(report.cursor, 20)
        XCTAssertEqual(report.projectionEpoch, 5)
        let entries = await store.allEntries()
        XCTAssertEqual(entries.map { $0.sourceID }, ["remote-x"])
        let cursor = await store.syncCursor()
        XCTAssertEqual(cursor, 20)
        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.map { $0.url?.path }, ["/api/v1/sync/pull", "/api/v1/sync/bootstrap"])
    }

    func testPushTransportFailureReusesIdempotencyKeyAndOpIDOnRetry() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        _ = try await store.create(localTodo(id: "retry-1"))
        let pending = await store.pendingOutbox()
        let opID = pending[0].opID

        let bootstrap: [String: Any] = ["cursor": 1, "projection_epoch": 1, "entities": []]
        let pushOK: [String: Any] = [
            "projection_epoch": 1,
            "results": [["op_id": opID, "status": "applied", "rev": 3]],
        ]
        let pull: [String: Any] = ["cursor": 1, "next_cursor": 1, "has_more": false, "projection_epoch": 1, "changes": []]
        let transport = MockTransport([
            stub(json: bootstrap),
            stub(status: 500, raw: "{\"error\":\"boom\"}"),
            stub(json: pushOK),
            stub(json: pull),
        ])
        let engine = SyncEngine(store: store, config: config(), transport: transport)

        do {
            _ = try await engine.syncNow()
            XCTFail("第一次同步应因 500 失败")
        } catch {
            // 预期失败
        }
        let outboxAfterFailure = await store.outbox()
        XCTAssertEqual(outboxAfterFailure.count, 1)
        XCTAssertEqual(outboxAfterFailure[0].attempts, 1)
        XCTAssertEqual(outboxAfterFailure[0].status, .pending)
        let storedKey = await store.pendingPushKey()
        XCTAssertNotNil(storedKey)

        let report = try await engine.syncNow()
        XCTAssertEqual(report.applied, 1)
        XCTAssertEqual(report.pushed, 1)
        let after = await store.entry(id: Entry.makeID(service: .yice, rawID: "retry-1"))
        XCTAssertEqual(after?.syncState, .synced)
        XCTAssertEqual(after?.rev, 3)

        let requests = await transport.capturedRequests()
        let pushRequests = requests.filter { $0.url?.path == "/api/v1/sync/push" }
        XCTAssertEqual(pushRequests.count, 2)
        XCTAssertEqual(
            pushRequests[0].value(forHTTPHeaderField: "Idempotency-Key"),
            pushRequests[1].value(forHTTPHeaderField: "Idempotency-Key")
        )
        for request in pushRequests {
            let body = try XCTUnwrap(JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: Any])
            let mutations = try XCTUnwrap(body["mutations"] as? [[String: Any]])
            XCTAssertEqual(mutations.first?["op_id"] as? String, opID)
        }
    }

    func testPushPayloadsCoverDiaryEventLedgerSubscription() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        let day = Date(timeIntervalSince1970: 1_797_465_600)
        _ = try await store.create(Entry(
            id: Entry.makeID(service: .yice, rawID: "diary-1"),
            kind: .memo, source: .yice, sourceID: "diary-1",
            title: "今日日记", timelineDate: day, isAllDay: true,
            payload: .memo(MemoPayload(body: "今天很好", format: .markdown, isDiary: true))
        ))
        _ = try await store.create(Entry(
            id: Entry.makeID(service: .yice, rawID: "event-1"),
            kind: .event, source: .yice, sourceID: "event-1",
            title: "评审", timelineDate: day, isAllDay: true,
            payload: .event(EventPayload(start: day, end: day.addingTimeInterval(3600), isAllDay: true, location: "线上"))
        ))
        _ = try await store.create(Entry(
            id: Entry.makeID(service: .yice, rawID: "ledger-1"),
            kind: .ledger, source: .yice, sourceID: "ledger-1",
            title: "午饭", timelineDate: day, isAllDay: true,
            payload: .ledger(LedgerPayload(
                kind: .expense, amountMinor: 3_500, currencyCode: "CNY",
                accountID: "acc-1", categoryID: "cat-1", payee: "午饭",
                occurredOn: day
            ))
        ))
        _ = try await store.create(Entry(
            id: Entry.makeID(service: .yice, rawID: "sub-1"),
            kind: .subscription, source: .yice, sourceID: "sub-1",
            title: "云会员", timelineDate: day, isAllDay: true,
            payload: .subscription(SubscriptionPayload(
                amountMinor: 2_800, currencyCode: "CNY", cycle: .month, cycleInterval: 1, nextDueDate: day
            ))
        ))
        let pending = await store.pendingOutbox()
        let bootstrap: [String: Any] = ["cursor": 0, "projection_epoch": 0, "entities": []]
        let results = pending.map { ["op_id": $0.opID, "status": "applied", "rev": 1] as [String: Any] }
        let push: [String: Any] = ["projection_epoch": 1, "results": results]
        let pull: [String: Any] = ["cursor": 0, "next_cursor": 0, "has_more": false, "projection_epoch": 1, "changes": []]
        let transport = MockTransport([stub(json: bootstrap), stub(json: push), stub(json: pull)])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        let report = try await engine.syncNow()
        XCTAssertEqual(report.applied, 4)

        let requests = await transport.capturedRequests()
        let pushRequest = try XCTUnwrap(requests.first { $0.url?.path == "/api/v1/sync/push" })
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: pushRequest.httpBody ?? Data()) as? [String: Any])
        let mutations = try XCTUnwrap(body["mutations"] as? [[String: Any]])
        var byType: [String: [String: Any]] = [:]
        for mutation in mutations {
            let data = try XCTUnwrap(mutation["data"] as? [String: Any])
            let type = try XCTUnwrap(data["type"] as? String)
            byType[type] = data
        }
        XCTAssertEqual(Set(byType.keys), Set(["diary", "event", "ledger_entry", "subscription"]))
        XCTAssertEqual(byType["diary"]?["diary_date"] as? String, DayKey(date: day).isoString)
        XCTAssertEqual(byType["event"]?["all_day"] as? Bool, true)
        let ledger = try XCTUnwrap(byType["ledger_entry"])
        XCTAssertEqual(ledger["direction"] as? String, "expense")
        XCTAssertEqual(ledger["amount_minor"] as? Int, 3_500)
        XCTAssertEqual(ledger["occurred_date"] as? String, DayKey(date: day).isoString)
        let subscription = try XCTUnwrap(byType["subscription"])
        let terms = try XCTUnwrap(subscription["terms"] as? [[String: Any]])
        XCTAssertEqual(terms.first?["freq"] as? String, "MONTHLY")
        XCTAssertEqual(terms.first?["amount_minor"] as? Int, 2_800)
        XCTAssertEqual(terms.first?["month_end_policy"] as? String, "clamp")
    }

    // MARK: - 配置编码与敏感字段

    func testServiceConfigEncodingExcludesSensitiveTokens() throws {
        let config = YiceServiceConfig(
            serverURL: URL(string: "https://yice.example.com"),
            sessionToken: "sess-secret",
            apiToken: "yice_pat_secret",
            csrfToken: "csrf-secret",
            clientKind: .ios,
            deviceName: "iPhone"
        )
        let data = try JSONEncoder().encode(config)
        let json = String(data: data, encoding: .utf8) ?? ""
        XCTAssertFalse(json.contains("sess-secret"))
        XCTAssertFalse(json.contains("yice_pat_secret"))
        XCTAssertFalse(json.contains("csrf-secret"))
        XCTAssertFalse(json.contains("sessionToken"))
        XCTAssertFalse(json.contains("apiToken"))
        XCTAssertFalse(json.contains("csrfToken"))
        XCTAssertTrue(json.contains("https://yice.example.com"))

        let decoded = try JSONDecoder().decode(YiceServiceConfig.self, from: data)
        XCTAssertEqual(decoded.serverURL?.absoluteString, "https://yice.example.com")
        XCTAssertEqual(decoded.clientKind, .ios)
        XCTAssertEqual(decoded.deviceName, "iPhone")
        XCTAssertNil(decoded.sessionToken)
        XCTAssertNil(decoded.apiToken)
        XCTAssertNil(decoded.csrfToken)

        // 旧版 JSON 即使带敏感字段，解码后也不保留在配置对象中。
        let legacy = Data("""
        {"serverURL":"https://yice.example.com","sessionToken":"old","apiToken":"old-api","csrfToken":"old-csrf","clientKind":"macos"}
        """.utf8)
        let migrated = try JSONDecoder().decode(YiceServiceConfig.self, from: legacy)
        XCTAssertNil(migrated.sessionToken)
        XCTAssertNil(migrated.apiToken)
        XCTAssertNil(migrated.csrfToken)
        XCTAssertEqual(migrated.clientKind, .macos)
    }

    // MARK: - 账户与会话（§6）

    func testSetupAuthChangePasswordAndSessions() async throws {
        let authConfig = config(token: "sess-1")
        let transport = MockTransport([
            stub(json: ["token": "t0", "session": ["id": "s0", "client_kind": "ios"], "csrf_token": "c0"]),
            stub(json: ["token": "t1"]),
            stub(json: ["token": "t2"]),
            stub(json: ["token": "t3", "csrf_token": "c3"]),
            stub(json: [
                "sessions": [[
                    "id": "s1", "client_kind": "ios", "device_name": "iPhone",
                    "created_at": "2023-11-14T22:13:20Z", "expires_at": "2023-11-14T22:13:22Z",
                ]],
                "total": 1, "limit": 200, "offset": 0,
            ]),
            stub(json: ["revoked": true]),
            stub(json: ["revoked": true]),
            stubNoContent(),
        ])
        let client = YiceAPIClient(config: authConfig, transport: transport)

        let statusMock = MockTransport([stub(json: ["initialized": false, "setup_required": true])])
        let statusClient = YiceAPIClient(config: config(token: nil), transport: statusMock)
        let status = try await statusClient.setupStatus()
        XCTAssertFalse(status.isInitialized)

        let session = try await client.setup(YiceSetupRequest(token: "setup-tok", username: "owner", email: "o@example.com", password: "secret"))
        XCTAssertEqual(session.token, "t0")
        XCTAssertEqual(session.csrfToken, "c0")

        let emailLogin = try await client.login(identifier: "o@example.com", password: "secret", deviceName: "iPhone")
        XCTAssertEqual(emailLogin.token, "t1")
        let userLogin = try await client.login(identifier: "owner", password: "secret")
        XCTAssertEqual(userLogin.token, "t2")

        let changed = try await client.changePassword(currentPassword: "secret", newPassword: "new-secret")
        XCTAssertEqual(changed.token, "t3")

        let sessions = try await client.sessions()
        XCTAssertEqual(sessions.map { $0.id }, ["s1"])
        try await client.revokeSession(id: "s1")
        try await client.revokeOtherSessions()
        try await client.logout()

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.map { $0.url?.path }, [
            "/api/v1/setup",
            "/api/v1/auth/login",
            "/api/v1/auth/login",
            "/api/v1/auth/password",
            "/api/v1/me/sessions",
            "/api/v1/me/sessions/s1",
            "/api/v1/me/sessions/revoke-others",
            "/api/v1/auth/logout",
        ])
        XCTAssertEqual(requests[0].httpMethod, "POST")
        XCTAssertNil(requests[0].value(forHTTPHeaderField: "Authorization"))
        let setupBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[0].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(setupBody["token"] as? String, "setup-tok")
        XCTAssertEqual(setupBody["username"] as? String, "owner")
        XCTAssertEqual(setupBody["password"] as? String, "secret")
        XCTAssertEqual(setupBody["client_kind"] as? String, "ios")
        XCTAssertEqual(setupBody["device_name"] as? String, "Test Device")

        let emailLoginBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[1].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(emailLoginBody["email"] as? String, "o@example.com")
        XCTAssertNil(emailLoginBody["username"])
        XCTAssertEqual(emailLoginBody["client_kind"] as? String, "ios")
        XCTAssertNil(requests[1].value(forHTTPHeaderField: "Authorization"))

        let usernameLoginBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[2].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(usernameLoginBody["username"] as? String, "owner")
        XCTAssertNil(usernameLoginBody["email"])

        let passwordBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[3].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(passwordBody["current_password"] as? String, "secret")
        XCTAssertEqual(passwordBody["new_password"] as? String, "new-secret")
        XCTAssertEqual(requests[3].value(forHTTPHeaderField: "Authorization"), "Bearer sess-1")

        XCTAssertEqual(requests[4].httpMethod, "GET")
        XCTAssertEqual(requests[4].value(forHTTPHeaderField: "Authorization"), "Bearer sess-1")
        XCTAssertEqual(requests[5].httpMethod, "DELETE")
        XCTAssertEqual(requests[6].httpMethod, "POST")
        XCTAssertEqual(requests[7].url?.path, "/api/v1/auth/logout")
        XCTAssertEqual(requests[7].httpMethod, "POST")

        let statusRequests = await statusMock.capturedRequests()
        XCTAssertEqual(statusRequests.first?.url?.path, "/api/v1/setup/status")
        XCTAssertEqual(statusRequests.first?.httpMethod, "GET")
    }

    func testAPITokenEndpoints() async throws {
        let transport = MockTransport([
            stub(json: [
                "tokens": [[
                    "id": "tok0", "name": "readonly", "token_prefix": "yice_pat_",
                    "scopes": "read", "created_at": "2023-11-14T22:13:20Z",
                ]],
                "total": 1, "limit": 50, "offset": 0,
            ]),
            stub(json: [
                "token": [
                    "id": "tok1", "name": "export", "token_prefix": "yice_pat_",
                    "scopes": "read", "created_at": "2023-11-14T22:13:22Z",
                ],
                "secret": "yice_pat_secret_once",
            ]),
            stubNoContent(),
        ])
        let client = YiceAPIClient(config: config(token: "sess-1"), transport: transport)
        let tokens = try await client.apiTokens()
        XCTAssertEqual(tokens.map { $0.id }, ["tok0"])
        XCTAssertEqual(tokens.first?.scopes, "read")
        let created = try await client.createAPIToken(name: "export", scopes: "read", expiresInDays: 30, idempotencyKey: "idem-1")
        XCTAssertEqual(created.token.id, "tok1")
        XCTAssertEqual(created.secret, "yice_pat_secret_once")
        try await client.revokeAPIToken(id: "tok1")

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.map { $0.url?.path }, ["/api/v1/me/tokens", "/api/v1/me/tokens", "/api/v1/me/tokens/tok1"])
        XCTAssertEqual(requests[1].httpMethod, "POST")
        XCTAssertEqual(requests[1].value(forHTTPHeaderField: "Idempotency-Key"), "idem-1")
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[1].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(body["name"] as? String, "export")
        XCTAssertEqual(body["scopes"] as? String, "read")
        XCTAssertEqual(body["expires_in_days"] as? Int, 30)
        XCTAssertEqual(requests[2].httpMethod, "DELETE")
    }

    // MARK: - 提醒与通知通道（§7）

    func testReminderAndChannelEndpoints() async throws {
        let reminderJSON: [String: Any] = [
            "id": "rem-1", "item_id": "item-1", "trigger_type": "relative", "anchor": "due",
            "offset_sec": -600, "channels_mask": 3, "enabled": true, "rev": 3,
            "created_at": "2023-11-14T22:13:20Z", "updated_at": "2023-11-14T22:13:20Z",
        ]
        let settingsJSON: [String: Any] = [
            "timezone": "Asia/Shanghai", "notify_email": "o@example.com",
            "quiet_hours_enabled": true, "quiet_start_min": 1320, "quiet_end_min": 420,
            "default_channels_mask": 1, "include_content": false,
            "updated_at": "2023-11-14T22:13:20Z",
        ]
        let barkJSON: [String: Any] = [
            "id": "bark-1", "label": "iPhone", "server_url": "https://api.day.app",
            "enabled": true, "device_key_set": true,
            "last_ok_at": "2023-11-14T22:13:20Z",
            "created_at": "2023-11-14T22:13:20Z", "updated_at": "2023-11-14T22:13:20Z",
        ]
        let channelsJSON: [String: Any] = [
            "smtp": ["configured": true, "enabled": true, "from_address": "noreply@example.com", "password_set": true],
            "bark_devices": [barkJSON],
            "user_settings": settingsJSON,
        ]
        let transport = MockTransport([
            stub(json: ["reminders": [reminderJSON], "total": 1, "limit": 200, "offset": 0]),
            stub(json: reminderJSON),
            stub(json: reminderJSON),
            stubNoContent(),
            stub(json: channelsJSON),
            stub(json: settingsJSON),
            stub(json: channelsJSON),
            stub(json: barkJSON),
            stub(json: barkJSON),
            stubNoContent(),
            stubNoContent(),
        ])
        let client = YiceAPIClient(config: config(token: "sess-1"), transport: transport)

        let reminders = try await client.reminders()
        XCTAssertEqual(reminders.map { $0.id }, ["rem-1"])
        XCTAssertEqual(reminders.first?.offsetSec, -600)

        let created = try await client.createReminder(YiceReminderCreateRequest(
            itemID: "item-1", triggerType: "relative", anchor: "due", offsetSec: -600, channelsMask: 3, enabled: true
        ))
        XCTAssertEqual(created.id, "rem-1")

        _ = try await client.updateReminder(
            id: "rem-1",
            request: YiceReminderUpdateRequest(enabled: false),
            ifMatchRev: 3
        )
        try await client.deleteReminder(id: "rem-1", ifMatchRev: 4)

        let settings = try await client.notificationSettings()
        XCTAssertEqual(settings.timezone, "Asia/Shanghai")
        _ = try await client.updateNotificationSettings(YiceNotificationSettings(quietHoursEnabled: true, includeContent: true))

        let channels = try await client.notificationChannels()
        XCTAssertEqual(channels.map { $0.id }, ["bark-1"])
        _ = try await client.createBarkDevice(YiceBarkDeviceCreateRequest(label: "iPhone", serverURL: "https://api.day.app", deviceKey: "key-1"))
        _ = try await client.updateBarkDevice(id: "bark-1", request: YiceBarkDeviceUpdateRequest(enabled: false))
        try await client.testBarkDevice(id: "bark-1")
        try await client.deleteBarkDevice(id: "bark-1")

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.map { $0.url?.path }, [
            "/api/v1/me/reminders",
            "/api/v1/me/reminders",
            "/api/v1/me/reminders/rem-1",
            "/api/v1/me/reminders/rem-1",
            "/api/v1/me/notification-channels",
            "/api/v1/me/notification-channels/settings",
            "/api/v1/me/notification-channels",
            "/api/v1/me/notification-channels/bark",
            "/api/v1/me/notification-channels/bark/bark-1",
            "/api/v1/me/notification-channels/bark/bark-1/test",
            "/api/v1/me/notification-channels/bark/bark-1",
        ])
        XCTAssertEqual(requests.map { $0.httpMethod }, [
            "GET", "POST", "PUT", "DELETE",
            "GET", "PUT",
            "GET", "POST", "PUT", "POST", "DELETE",
        ])
        XCTAssertEqual(requests[2].value(forHTTPHeaderField: "If-Match"), "\"3\"")
        XCTAssertEqual(requests[3].value(forHTTPHeaderField: "If-Match"), "\"4\"")
        XCTAssertNotNil(requests[1].value(forHTTPHeaderField: "Idempotency-Key"))
        XCTAssertNotNil(requests[7].value(forHTTPHeaderField: "Idempotency-Key"))

        let createReminderBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[1].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(createReminderBody["item_id"] as? String, "item-1")
        XCTAssertEqual(createReminderBody["trigger_type"] as? String, "relative")
        XCTAssertEqual(createReminderBody["offset_sec"] as? Int, -600)
        XCTAssertEqual(createReminderBody["channels_mask"] as? Int, 3)

        let updateReminderBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[2].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(updateReminderBody["enabled"] as? Bool, false)

        let settingsBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[5].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(settingsBody["include_content"] as? Bool, true)

        let barkBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[7].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(barkBody["label"] as? String, "iPhone")
        XCTAssertEqual(barkBody["device_key"] as? String, "key-1")
    }

    // MARK: - 导出（§11.2）

    func testExportEndpointsAndICalendarRangeValidation() async throws {
        let jsonBody = Data("{\"items\":[]}".utf8)
        let csvBody = Data("date,direction\n2026-12-17,expense\n".utf8)
        let icsBody = Data("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n".utf8)
        let transport = MockTransport([
            MockTransport.Stub(status: 200, data: jsonBody, headers: [
                "Content-Type": "application/json",
                "Cache-Control": "no-store",
                "Content-Disposition": "attachment; filename=\"yice-export.json\"",
            ]),
            MockTransport.Stub(status: 200, data: csvBody, headers: [
                "Content-Type": "text/csv; charset=utf-8",
                "Cache-Control": "no-store",
            ]),
            MockTransport.Stub(status: 200, data: icsBody, headers: [
                "Content-Type": "text/calendar; charset=utf-8",
                "Cache-Control": "no-store",
                "Content-Disposition": "attachment; filename=\"yice-2026.ics\"",
            ]),
            MockTransport.Stub(status: 200, data: jsonBody, headers: ["Content-Type": "application/json"]),
        ])
        let client = YiceAPIClient(config: config(token: "yice_pat_readonly"), transport: transport)

        let json = try await client.export(kind: .json, includeDeleted: true)
        XCTAssertEqual(json.data, jsonBody)
        XCTAssertEqual(json.cacheControl, "no-store")
        XCTAssertEqual(json.suggestedFilename, "yice-export.json")
        XCTAssertEqual(json.contentType, "application/json")

        let csv = try await client.export(kind: .ledgerCSV)
        XCTAssertEqual(csv.data, csvBody)
        XCTAssertEqual(csv.suggestedFilename, "ledger_entries.csv")

        let ics = try await client.export(
            kind: .ical,
            from: DayKey(year: 2026, month: 1, day: 1),
            to: DayKey(year: 2026, month: 12, day: 31)
        )
        XCTAssertEqual(ics.data, icsBody)
        XCTAssertEqual(ics.suggestedFilename, "yice-2026.ics")
        XCTAssertEqual(ics.contentType, "text/calendar; charset=utf-8")

        let plain = try await client.export(kind: .json)
        XCTAssertEqual(plain.data, jsonBody)

        // 超过 2 年：本地直接拒绝，不发起请求
        do {
            _ = try await client.export(
                kind: .ical,
                from: DayKey(year: 2026, month: 1, day: 1),
                to: DayKey(year: 2028, month: 1, day: 2)
            )
            XCTFail("超过 2 年应拒绝")
        } catch let error as YiceAPIError {
            XCTAssertEqual(error, .invalidArgument("iCalendar 导出范围最大 2 年"))
        }

        // from > to 同样拒绝
        do {
            _ = try await client.export(
                kind: .ical,
                from: DayKey(year: 2026, month: 12, day: 31),
                to: DayKey(year: 2026, month: 1, day: 1)
            )
            XCTFail("from > to 应拒绝")
        } catch let error as YiceAPIError {
            XCTAssertEqual(error, .invalidArgument("iCalendar 导出范围 from 不能晚于 to"))
        }

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests.count, 4)
        XCTAssertEqual(requests[0].url?.path, "/api/v1/export/json")
        XCTAssertEqual(requests[0].url?.query, "include_deleted=1")
        XCTAssertEqual(requests[1].url?.path, "/api/v1/export/ledger.csv")
        XCTAssertEqual(requests[2].url?.path, "/api/v1/export/ical")
        let icsQuery = URLComponents(url: try XCTUnwrap(requests[2].url), resolvingAgainstBaseURL: false)?.queryItems ?? []
        XCTAssertEqual(icsQuery.first { $0.name == "from" }?.value, "2026-01-01")
        XCTAssertEqual(icsQuery.first { $0.name == "to" }?.value, "2026-12-31")
        XCTAssertEqual(requests[3].url?.path, "/api/v1/export/json")
        XCTAssertNil(requests[3].url?.query)
        for request in requests {
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer yice_pat_readonly")
        }
    }

    // MARK: - 快速输入解析与错误映射

    func testQuickInputParseEndpointAndBusinessErrorMapping() async throws {
        let parseJSON: [String: Any] = [
            "parser_version": "2026-12-01",
            "candidates": [[
                "type": "event",
                "confidence": 0.92,
                "fields": [
                    "type": "event",
                    "title": "评审",
                    "date": "2026-12-18",
                    "time": "14:00",
                    "all_day": false,
                    "rrule": ["freq": "WEEKLY", "interval": 1],
                ],
                "missing": [],
                "remaining_text": "评审",
            ]],
        ]
        let conflictError: [String: Any] = [
            "error": [
                "code": "version_conflict",
                "message": "stale",
                "details": ["current": ["rev": 9]],
            ],
        ]
        let setupRequired: [String: Any] = [
            "error": ["code": "setup_required", "message": "setup first"],
        ]
        let transport = MockTransport([
            stub(json: parseJSON),
            stub(status: 409, json: conflictError),
            stub(status: 403, json: setupRequired),
        ])
        let client = YiceAPIClient(config: config(token: "sess-1"), transport: transport)

        let parsed = try await client.parseQuickInput(QuickInputParseRequest(
            text: "日程 明天 14:00 评审",
            now: Date(timeIntervalSince1970: 1_797_465_600),
            tz: "Asia/Shanghai"
        ))
        XCTAssertEqual(parsed.parserVersion, "2026-12-01")
        XCTAssertEqual(parsed.candidates.first?.type, .event)
        XCTAssertEqual(parsed.candidates.first?.fields?["rrule"]?["freq"]?.stringValue, "WEEKLY")
        XCTAssertEqual(parsed.candidates.first?.remainingText, "评审")

        do {
            _ = try await client.updateReminder(id: "rem-1", request: YiceReminderUpdateRequest(enabled: false), ifMatchRev: 1)
            XCTFail("应映射版本冲突")
        } catch let error as YiceAPIError {
            guard case .versionConflict(let current, let message) = error else {
                return XCTFail("应为 versionConflict，实际 \(error)")
            }
            XCTAssertEqual(current?["rev"]?.intValue, 9)
            XCTAssertEqual(message, "stale")
        }

        do {
            _ = try await client.setupStatus()
            XCTFail("应映射 setup_required")
        } catch let error as YiceAPIError {
            XCTAssertEqual(error, .setupRequired)
        }

        let requests = await transport.capturedRequests()
        XCTAssertEqual(requests[0].url?.path, "/api/v1/quick-input/parse")
        let parseBody = try XCTUnwrap(JSONSerialization.jsonObject(with: requests[0].httpBody ?? Data()) as? [String: Any])
        XCTAssertEqual(parseBody["text"] as? String, "日程 明天 14:00 评审")
        let nowString = try XCTUnwrap(parseBody["now"] as? String)
        XCTAssertNotNil(YiceTimestamp(string: nowString))
        XCTAssertEqual(parseBody["tz"] as? String, "Asia/Shanghai")
    }

    func testLocalIDUsesUUIDv7AndCreateMutationAccepted() async throws {
        let uuidV7Pattern = "^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$"
        let generated = YiceUUID.v7()
        XCTAssertNotNil(generated.range(of: uuidV7Pattern, options: .regularExpression))

        let composite = Entry.newLocalID(service: .yice)
        let rawID = try XCTUnwrap(EntryID(string: composite)?.rawValue)
        XCTAssertNotNil(rawID.range(of: uuidV7Pattern, options: .regularExpression))

        let store = LocalStore(fileURL: tempStoreURL())
        let entry = Entry(id: composite, kind: .todo, source: .yice, sourceID: rawID, title: "新建待办")
        let created = try await store.create(entry)
        XCTAssertEqual(created.sourceID, rawID)

        let pending = await store.pendingOutbox()
        let results = pending.map { ["op_id": $0.opID, "status": "applied", "rev": 1] as [String: Any] }
        let bootstrap: [String: Any] = ["cursor": 0, "projection_epoch": 0, "entities": []]
        let push: [String: Any] = ["projection_epoch": 1, "results": results]
        let pull: [String: Any] = ["cursor": 0, "next_cursor": 0, "has_more": false, "projection_epoch": 1, "changes": []]
        let transport = MockTransport([stub(json: bootstrap), stub(json: push), stub(json: pull)])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        _ = try await engine.syncNow()

        let requests = await transport.capturedRequests()
        let pushRequest = try XCTUnwrap(requests.first { $0.url?.path == "/api/v1/sync/push" })
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: pushRequest.httpBody ?? Data()) as? [String: Any])
        let mutations = try XCTUnwrap(body["mutations"] as? [[String: Any]])
        XCTAssertEqual(mutations.count, 1)
        let mutationID = try XCTUnwrap(mutations[0]["id"] as? String)
        XCTAssertEqual(mutationID, rawID)
        XCTAssertNotNil(mutationID.range(of: uuidV7Pattern, options: .regularExpression))
        XCTAssertEqual(mutations[0]["base_rev"] as? Int, 0)
        let data = try XCTUnwrap(mutations[0]["data"] as? [String: Any])
        XCTAssertEqual(data["id"] as? String, rawID)
    }

    func testSubscriptionUpdateOmitsTermsAndMapsStatus() async throws {
        let store = LocalStore(fileURL: tempStoreURL())
        let day = Date(timeIntervalSince1970: 1_797_465_600)
        let rawID = YiceUUID.v7()
        let id = Entry.makeID(service: .yice, rawID: rawID)
        let base = Entry(
            id: id, kind: .subscription, source: .yice, sourceID: rawID,
            title: "云会员", timelineDate: day, isAllDay: true,
            payload: .subscription(SubscriptionPayload(
                amountMinor: 2_800, currencyCode: "CNY", cycle: .month, cycleInterval: 1,
                status: .active, remoteVersion: 1
            )),
            syncState: .synced,
            rev: 1
        )
        _ = try await store.upsert(base, fromRemote: true)
        var updated = base
        if case .subscription(var payload) = updated.payload {
            payload.status = .cancelled
            payload.amountMinor = 3_000
            updated.payload = .subscription(payload)
        }
        _ = try await store.upsert(updated)

        let pending = await store.pendingOutbox()
        let results = pending.map { ["op_id": $0.opID, "status": "applied", "rev": 2] as [String: Any] }
        let bootstrap: [String: Any] = ["cursor": 0, "projection_epoch": 0, "entities": []]
        let push: [String: Any] = ["projection_epoch": 1, "results": results]
        let pull: [String: Any] = ["cursor": 0, "next_cursor": 0, "has_more": false, "projection_epoch": 1, "changes": []]
        let transport = MockTransport([stub(json: bootstrap), stub(json: push), stub(json: pull)])
        let engine = SyncEngine(store: store, config: config(), transport: transport)
        _ = try await engine.syncNow()

        let requests = await transport.capturedRequests()
        let pushRequest = try XCTUnwrap(requests.first { $0.url?.path == "/api/v1/sync/push" })
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: pushRequest.httpBody ?? Data()) as? [String: Any])
        let mutations = try XCTUnwrap(body["mutations"] as? [[String: Any]])
        XCTAssertEqual(mutations.count, 1)
        XCTAssertEqual(mutations[0]["base_rev"] as? Int, 1)
        let data = try XCTUnwrap(mutations[0]["data"] as? [String: Any])
        XCTAssertEqual(data["type"] as? String, "subscription")
        XCTAssertEqual(data["status"] as? String, "ended")
        XCTAssertEqual(data["start_date"] as? String, DayKey(date: day).isoString)
        XCTAssertNil(data["terms"])
    }
}

/// 可编程 HTTP 桩：记录请求并按顺序返回预设响应。
actor MockTransport: HTTPTransport {
    struct Stub: Sendable {
        let status: Int
        let data: Data
        let headers: [String: String]

        init(status: Int = 200, data: Data = Data(), headers: [String: String] = [:]) {
            self.status = status
            self.data = data
            self.headers = headers
        }
    }

    private var stubs: [Stub]
    private var requests: [URLRequest] = []

    init(_ stubs: [Stub]) {
        self.stubs = stubs
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        requests.append(request)
        guard !stubs.isEmpty else {
            throw YiceAPIError.transport("MockTransport 没有更多预设响应：\(request.url?.absoluteString ?? "")")
        }
        let stub = stubs.removeFirst()
        guard let url = request.url else {
            throw YiceAPIError.invalidURL("")
        }
        var headers = stub.headers
        if headers["Content-Type"] == nil, !stub.data.isEmpty {
            headers["Content-Type"] = "application/json"
        }
        guard let response = HTTPURLResponse(
            url: url,
            statusCode: stub.status,
            httpVersion: "HTTP/1.1",
            headerFields: headers
        ) else {
            throw YiceAPIError.invalidURL(url.absoluteString)
        }
        return (stub.data, response)
    }

    func capturedRequests() -> [URLRequest] {
        requests
    }
}
