import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import YiceDomain

/// 一册单一后端（`/api/v1`）的类型化客户端。
/// 契约来源：设计文档 v0.4 §4（API）、§6（账户与会话）、§7（提醒）、§11.2（导出）。
/// 文档只固定了 `/auth/*`、`/me/sessions/*`、`/me/tokens/*`、`/me/reminders/*`、
/// `/me/notification-channels/*` 前缀的地方，子路径按 REST 语义实现，服务端落地时需同版本对齐。
public struct YiceAPIClient: Sendable {
    public let config: YiceServiceConfig
    private let client: APIClient

    public init(config: YiceServiceConfig, transport: HTTPTransport = URLSessionTransport()) {
        self.config = config
        self.client = APIClient(config: config, transport: transport)
    }

    // MARK: - 账户与初始化（§6.3）

    /// `GET /api/v1/setup/status`
    public func setupStatus() async throws -> YiceSetupStatusResponse {
        try await client.get(
            YiceSetupStatusResponse.self,
            path: "/setup/status",
            tokenOverride: ""
        )
    }

    /// `POST /api/v1/setup`：一次性 setup token 初始化 owner 并创建会话。
    public func setup(_ request: YiceSetupRequest) async throws -> YiceAuthSessionResponse {
        var body = request
        if body.clientKind == nil { body.clientKind = config.clientKind }
        if body.deviceName == nil { body.deviceName = config.deviceName }
        return try await client.post(
            YiceAuthSessionResponse.self,
            path: "/setup",
            body: body,
            tokenOverride: ""
        )
    }

    /// `POST /api/v1/auth/login`：用户名或绑定邮箱 + 密码，创建独立会话。
    public func login(
        identifier: String,
        password: String,
        deviceName: String? = nil
    ) async throws -> YiceAuthSessionResponse {
        let trimmed = identifier.trimmingCharacters(in: .whitespacesAndNewlines)
        let request: YiceLoginRequest
        if trimmed.contains("@") {
            request = YiceLoginRequest(
                username: nil,
                email: trimmed,
                password: password,
                clientKind: config.clientKind,
                deviceName: deviceName ?? config.deviceName
            )
        } else {
            request = YiceLoginRequest(
                username: trimmed,
                email: nil,
                password: password,
                clientKind: config.clientKind,
                deviceName: deviceName ?? config.deviceName
            )
        }
        return try await client.post(
            YiceAuthSessionResponse.self,
            path: "/auth/login",
            body: request,
            tokenOverride: ""
        )
    }

    /// `POST /api/v1/auth/logout`：吊销当前会话。
    public func logout() async throws {
        try await client.postNoContent(path: "/auth/logout", body: EmptyBody())
    }

    /// `POST /api/v1/auth/password`：成功后轮换当前会话令牌（返回新 token）。
    public func changePassword(currentPassword: String, newPassword: String) async throws -> YiceAuthSessionResponse {
        try await client.post(
            YiceAuthSessionResponse.self,
            path: "/auth/password",
            body: YiceChangePasswordRequest(currentPassword: currentPassword, newPassword: newPassword)
        )
    }

    /// `POST /api/v1/auth/password/forgot`：无论账号是否存在都返回同样受理结果。
    public func requestPasswordReset(email: String) async throws {
        try await client.postNoContent(
            path: "/auth/password/forgot",
            body: YiceForgotPasswordRequest(email: email),
            tokenOverride: ""
        )
    }

    /// `POST /api/v1/auth/password/reset`：重置成功后服务端吊销全部会话与 API token。
    public func resetPassword(token: String, newPassword: String) async throws {
        try await client.postNoContent(
            path: "/auth/password/reset",
            body: YiceResetPasswordRequest(token: token, newPassword: newPassword),
            tokenOverride: ""
        )
    }

    // MARK: - 会话与 API token（§2.2 / §2.4）

    /// `GET /api/v1/me/sessions`（`{"sessions":[...],"total","limit","offset"}`）。
    public func sessions() async throws -> [YiceSessionDTO] {
        let response: YiceCollection<YiceSessionDTO> = try await client.get(
            YiceCollection<YiceSessionDTO>.self,
            path: "/me/sessions"
        )
        return response.items
    }

    /// `DELETE /api/v1/me/sessions/{id}`
    public func revokeSession(id: String) async throws {
        try await client.delete(path: "/me/sessions/\(escape(id))")
    }

    /// `POST /api/v1/me/sessions/revoke-others`：退出其他设备。
    public func revokeOtherSessions() async throws {
        try await client.postNoContent(path: "/me/sessions/revoke-others", body: EmptyBody())
    }

    /// `GET /api/v1/me/tokens`（`{"tokens":[...],"total","limit","offset"}`）。
    public func apiTokens() async throws -> [YiceAPITokenDTO] {
        let response: YiceCollection<YiceAPITokenDTO> = try await client.get(
            YiceCollection<YiceAPITokenDTO>.self,
            path: "/me/tokens"
        )
        return response.items
    }

    /// `POST /api/v1/me/tokens`：明文只在创建响应出现一次；创建要求 `Idempotency-Key`。
    public func createAPIToken(
        name: String,
        scopes: String = "write",
        expiresInDays: Int = 90,
        idempotencyKey: String = UUID().uuidString.lowercased()
    ) async throws -> YiceCreateAPITokenResponse {
        try await client.post(
            YiceCreateAPITokenResponse.self,
            path: "/me/tokens",
            body: YiceCreateAPITokenRequest(name: name, scopes: scopes, expiresInDays: expiresInDays),
            idempotencyKey: idempotencyKey
        )
    }

    /// `DELETE /api/v1/me/tokens/{id}`：立即吊销个人 API token。
    public func revokeAPIToken(id: String) async throws {
        try await client.delete(path: "/me/tokens/\(escape(id))")
    }

    // MARK: - 同步（§4.2）

    /// `POST /api/v1/sync/push`：逐条返回 applied / conflict / rejected，不阻塞其余变更。
    /// - Parameter idempotencyKey: 创建与批量推送必须携带；同一批次重试复用同一 key。
    public func push(_ request: SyncPushRequest, idempotencyKey: String) async throws -> SyncPushResponse {
        try await client.post(
            SyncPushResponse.self,
            path: "/sync/push",
            body: request,
            idempotencyKey: idempotencyKey
        )
    }

    /// `GET /api/v1/sync/pull?cursor&limit`
    public func pull(cursor: Int64, limit: Int = 200) async throws -> SyncPullResponse {
        try await client.get(
            SyncPullResponse.self,
            path: "/sync/pull",
            query: [
                URLQueryItem(name: "cursor", value: String(cursor)),
                URLQueryItem(name: "limit", value: String(min(500, max(1, limit)))),
            ]
        )
    }

    /// `GET /api/v1/sync/bootstrap`：单事务快照 + 游标重建。
    public func bootstrap() async throws -> SyncBootstrapResponse {
        try await client.get(SyncBootstrapResponse.self, path: "/sync/bootstrap")
    }

    // MARK: - 提醒与通知通道（§7）

    /// `GET /api/v1/me/reminders`（`{"reminders":[...],"total","limit","offset"}`）。
    public func reminders() async throws -> [SyncReminderData] {
        let response: YiceCollection<SyncReminderData> = try await client.get(
            YiceCollection<SyncReminderData>.self,
            path: "/me/reminders"
        )
        return response.items
    }

    /// `POST /api/v1/me/reminders`
    public func createReminder(
        _ request: YiceReminderCreateRequest,
        idempotencyKey: String = UUID().uuidString.lowercased()
    ) async throws -> SyncReminderData {
        try await client.post(
            SyncReminderData.self,
            path: "/me/reminders",
            body: request,
            idempotencyKey: idempotencyKey
        )
    }

    /// `PUT /api/v1/me/reminders/{id}`，必须携带 `If-Match: rev`（§8.1）。
    public func updateReminder(
        id: String,
        request: YiceReminderUpdateRequest,
        ifMatchRev: Int64
    ) async throws -> SyncReminderData {
        try await client.put(
            SyncReminderData.self,
            path: "/me/reminders/\(escape(id))",
            body: request,
            headers: ["If-Match": "\"\(ifMatchRev)\""]
        )
    }

    /// `DELETE /api/v1/me/reminders/{id}`，携带 `If-Match: rev`。
    public func deleteReminder(id: String, ifMatchRev: Int64? = nil) async throws {
        var headers: [String: String] = [:]
        if let ifMatchRev {
            headers["If-Match"] = "\"\(ifMatchRev)\""
        }
        try await client.delete(path: "/me/reminders/\(escape(id))", headers: headers)
    }

    /// 静默时段、默认通道、通知邮箱、时区等（`yice_user_settings` 通知相关字段）。
    /// 文档 §8.3：从 `GET /api/v1/me/notification-channels` 的 `user_settings` 读取。
    public func notificationSettings() async throws -> YiceNotificationSettings {
        let response: YiceNotificationChannelsResponse = try await client.get(
            YiceNotificationChannelsResponse.self,
            path: "/me/notification-channels"
        )
        return response.userSettings ?? YiceNotificationSettings()
    }

    /// `PUT /api/v1/me/notification-channels/settings`
    public func updateNotificationSettings(_ patch: YiceNotificationSettings) async throws -> YiceNotificationSettings {
        try await client.put(
            YiceNotificationSettings.self,
            path: "/me/notification-channels/settings",
            body: patch
        )
    }

    /// `GET /api/v1/me/notification-channels`：返回 Bark 设备列表（SMTP/用户设置在同响应的其它字段）。
    public func notificationChannels() async throws -> [YiceBarkDeviceDTO] {
        let response: YiceNotificationChannelsResponse = try await client.get(
            YiceNotificationChannelsResponse.self,
            path: "/me/notification-channels"
        )
        return response.barkDevices
    }

    /// `POST /api/v1/me/notification-channels/bark`
    public func createBarkDevice(
        _ request: YiceBarkDeviceCreateRequest,
        idempotencyKey: String = UUID().uuidString.lowercased()
    ) async throws -> YiceBarkDeviceDTO {
        try await client.post(
            YiceBarkDeviceDTO.self,
            path: "/me/notification-channels/bark",
            body: request,
            idempotencyKey: idempotencyKey
        )
    }

    /// `PUT /api/v1/me/notification-channels/bark/{id}`
    public func updateBarkDevice(
        id: String,
        request: YiceBarkDeviceUpdateRequest
    ) async throws -> YiceBarkDeviceDTO {
        try await client.put(
            YiceBarkDeviceDTO.self,
            path: "/me/notification-channels/bark/\(escape(id))",
            body: request
        )
    }

    /// `DELETE /api/v1/me/notification-channels/bark/{id}`
    public func deleteBarkDevice(id: String) async throws {
        try await client.delete(path: "/me/notification-channels/bark/\(escape(id))")
    }

    /// `POST /api/v1/me/notification-channels/bark/{id}/test`：发送测试通知，错误写 last_error_code，不回显密钥。
    public func testBarkDevice(id: String) async throws {
        try await client.postNoContent(
            path: "/me/notification-channels/bark/\(escape(id))/test",
            body: EmptyBody()
        )
    }

    // MARK: - 快速输入解析（§4.3）

    /// `POST /api/v1/quick-input/parse`：纯函数，不写库；相对日期按客户端 `now`/`tz` 解析。
    public func parseQuickInput(_ request: QuickInputParseRequest) async throws -> QuickInputParseResponse {
        try await client.post(
            QuickInputParseResponse.self,
            path: "/quick-input/parse",
            body: request
        )
    }

    // MARK: - 导出（§11.2）

    /// `GET /api/v1/export/json|ledger.csv|subscriptions.csv|todos.csv|ical?from&to`
    /// iCalendar 必须给范围（默认当年，最大 2 年）；响应 `Cache-Control: no-store`。
    public func export(
        kind: YiceExportKind,
        from: DayKey? = nil,
        to: DayKey? = nil,
        includeDeleted: Bool? = nil
    ) async throws -> YiceExportFile {
        var query: [URLQueryItem] = []
        switch kind {
        case .ical:
            let calendar = YiceCalendar.calendar
            let today = DayKey(date: Date(), calendar: calendar)
            let start = from ?? DayKey(year: today.year, month: 1, day: 1)
            let end = to ?? DayKey(year: today.year, month: 12, day: 31)
            guard start <= end else {
                throw YiceAPIError.invalidArgument("iCalendar 导出范围 from 不能晚于 to")
            }
            let startDate = start.date(calendar: calendar)
            let endDate = end.date(calendar: calendar)
            if let maxEnd = calendar.date(byAdding: .year, value: 2, to: startDate), endDate > maxEnd {
                throw YiceAPIError.invalidArgument("iCalendar 导出范围最大 2 年")
            }
            query = [
                URLQueryItem(name: "from", value: start.isoString),
                URLQueryItem(name: "to", value: end.isoString),
            ]
        case .json:
            if includeDeleted == true {
                query.append(URLQueryItem(name: "include_deleted", value: "1"))
            }
        case .ledgerCSV, .subscriptionsCSV, .todosCSV:
            break
        }
        let (data, response) = try await client.getData(path: kind.path, query: query)
        let contentType = response.value(forHTTPHeaderField: "Content-Type") ?? kind.contentType
        let cacheControl = response.value(forHTTPHeaderField: "Cache-Control")
        let filename = Self.filename(from: response.value(forHTTPHeaderField: "Content-Disposition"), fallback: kind.defaultFilename)
        return YiceExportFile(
            kind: kind,
            data: data,
            contentType: contentType,
            cacheControl: cacheControl,
            suggestedFilename: filename
        )
    }

    // MARK: - 私有

    private func escape(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? value
    }

    private static func filename(from contentDisposition: String?, fallback: String) -> String {
        guard let contentDisposition else { return fallback }
        for part in contentDisposition.split(separator: ";") {
            let trimmed = part.trimmingCharacters(in: .whitespaces)
            if trimmed.lowercased().hasPrefix("filename=") {
                let value = trimmed.dropFirst("filename=".count)
                return value.trimmingCharacters(in: CharacterSet(charactersIn: "\""))
            }
        }
        return fallback
    }
}

struct EmptyBody: Encodable, Sendable {}
