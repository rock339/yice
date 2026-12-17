import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import YiceDomain

// MARK: - 配置

/// 登录会话在客户端按平台区分（对应 `yice_sessions.client_kind`）。
public enum YiceClientKind: String, Codable, Hashable, Sendable {
    case ios
    case macos
    case web

    public static var current: YiceClientKind {
        #if os(macOS)
        return .macos
        #elseif os(iOS)
        return .ios
        #else
        return .web
        #endif
    }
}

/// 一册单一后端配置。基础路径固定 `/api/v1`，服务端地址可带或不带 `/api/v1` 后缀。
public struct YiceServiceConfig: Codable, Hashable, Sendable {
    public var serverURL: URL?
    /// 登录/setup 返回的会话令牌（原生端存 Keychain，服务端只存哈希）。
    public var sessionToken: String?
    /// 个人 API token（`yice_pat_` 前缀，read/write 范围）；与 session 二选一。
    public var apiToken: String?
    /// Cookie 会话写操作所需的 `X-CSRF-Token`（登录 / me 响应返回）。
    public var csrfToken: String?
    public var clientKind: YiceClientKind
    public var deviceName: String?

    public init(
        serverURL: URL? = nil,
        sessionToken: String? = nil,
        apiToken: String? = nil,
        csrfToken: String? = nil,
        clientKind: YiceClientKind = .current,
        deviceName: String? = nil
    ) {
        self.serverURL = serverURL
        self.sessionToken = sessionToken
        self.apiToken = apiToken
        self.csrfToken = csrfToken
        self.clientKind = clientKind
        self.deviceName = deviceName
    }

    /// 敏感字段（sessionToken / apiToken / csrfToken）必须存 Keychain，不能进入 UserDefaults JSON。
    private enum CodingKeys: String, CodingKey {
        case serverURL
        case clientKind
        case deviceName
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        serverURL = try container.decodeIfPresent(URL.self, forKey: .serverURL)
        clientKind = try container.decodeIfPresent(YiceClientKind.self, forKey: .clientKind) ?? .current
        deviceName = try container.decodeIfPresent(String.self, forKey: .deviceName)
        sessionToken = nil
        apiToken = nil
        csrfToken = nil
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encodeIfPresent(serverURL, forKey: .serverURL)
        try container.encode(clientKind, forKey: .clientKind)
        try container.encodeIfPresent(deviceName, forKey: .deviceName)
    }

    public var bearerToken: String? {
        if let sessionToken, !sessionToken.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return sessionToken
        }
        if let apiToken, !apiToken.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return apiToken
        }
        return nil
    }

    public var isConfigured: Bool {
        serverURL != nil && bearerToken != nil
    }

    /// 解析出 `/api/v1` 基础地址。
    public func apiBaseURL() throws -> URL {
        guard let serverURL else {
            throw YiceAPIError.notConfigured
        }
        guard var components = URLComponents(url: serverURL, resolvingAgainstBaseURL: false) else {
            throw YiceAPIError.invalidURL(serverURL.absoluteString)
        }
        var path = components.path
        while path.hasSuffix("/") { path.removeLast() }
        if !path.hasSuffix("/api/v1") {
            path += "/api/v1"
        }
        components.path = path
        guard let url = components.url else {
            throw YiceAPIError.invalidURL(serverURL.absoluteString)
        }
        return url
    }
}

// MARK: - 错误与业务码

/// 文档 §1 列出的全部业务错误码。
public enum YiceErrorCode: String, Codable, Hashable, Sendable, CaseIterable {
    case invalidRequest = "invalid_request"
    case invalidJSON = "invalid_json"
    case validationFailed = "validation_failed"
    case payloadTooLarge = "payload_too_large"
    case databaseBusy = "database_busy"
    case databaseUnavailable = "database_unavailable"
    case backupFailed = "backup_failed"
    case attachmentReadFailed = "attachment_read_failed"
    case unsupportedRecurrence = "unsupported_recurrence"
    case invalidSetupToken = "invalid_setup_token"
    case invalidToken = "invalid_token"
    case invalidPassword = "invalid_password"
    case idempotencyKeyRequired = "idempotency_key_required"
    case ifMatchRequired = "if_match_required"
    case usernameMismatch = "username_mismatch"
    case invalidCredentials = "invalid_credentials"
    case unauthorized = "unauthorized"
    case sessionRevoked = "session_revoked"
    case setupRequired = "setup_required"
    case accountDisabled = "account_disabled"
    case forbidden = "forbidden"
    case csrfFailed = "csrf_failed"
    case notFound = "not_found"
    case versionConflict = "version_conflict"
    case diaryDateTaken = "diary_date_taken"
    case occurrenceAlreadySettled = "occurrence_already_settled"
    case cursorExpired = "cursor_expired"
    case alreadyInitialized = "already_initialized"
    case conflict = "conflict"
    case emailTaken = "email_taken"
    case idempotencyConflict = "idempotency_conflict"
    case accountLocked = "account_locked"
    case rateLimited = "rate_limited"
    case internalError = "internal_error"
}

public enum YiceAPIError: Error, LocalizedError, Equatable {
    case notConfigured
    case invalidURL(String)
    case unauthorized(code: String?, message: String)
    case forbidden(code: String?, message: String)
    case csrfFailed(message: String)
    case setupRequired
    case sessionRevoked
    case accountDisabled
    case versionConflict(current: JSONValue?, message: String)
    case diaryDateTaken
    case occurrenceAlreadySettled
    /// 文档 §6.1 / §13.5：`409 cursor_expired`，`details.resync_required=true` 引导 `/sync/bootstrap`。
    case cursorExpired(resyncRequired: Bool)
    case unsupportedRecurrence
    case business(code: String, message: String)
    case http(status: Int, code: String?, message: String)
    case decoding(String)
    case transport(String)
    /// 文档定义了契约但服务端仍在开发中；调用点保留清晰边界。
    case notLanded(feature: String, detail: String)
    case invalidArgument(String)

    public var errorDescription: String? {
        switch self {
        case .notConfigured: return "未配置服务器地址或登录令牌"
        case .invalidURL(let value): return "无效地址：\(value)"
        case .unauthorized(let code, let message):
            return "登录已失效" + (code.map { "（\($0)）" } ?? "") + "：\(message)"
        case .forbidden(let code, let message):
            return "无权访问" + (code.map { "（\($0)）" } ?? "") + "：\(message)"
        case .csrfFailed(let message):
            return "CSRF 校验失败：\(message)"
        case .setupRequired: return "实例尚未初始化，请先在管理后台完成 setup"
        case .sessionRevoked: return "会话已被吊销，请重新登录"
        case .accountDisabled: return "账号已停用"
        case .versionConflict(let current, let message):
            return "版本冲突：\(message)" + (current == nil ? "" : "（已返回服务端当前版本）")
        case .diaryDateTaken: return "该日期已有日记"
        case .occurrenceAlreadySettled: return "该期订阅已结算"
        case .cursorExpired(let resyncRequired):
            return resyncRequired ? "同步游标已过期，需要重新 bootstrap" : "同步游标已过期"
        case .unsupportedRecurrence: return "不支持的重复规则"
        case .business(let code, let message): return "\(code)：\(message)"
        case .http(let status, let code, let message):
            return "请求失败（\(status)" + (code.map { " / \($0)" } ?? "") + "）：\(message)"
        case .decoding(let message): return "响应解析失败：\(message)"
        case .transport(let message): return "网络不可用：\(message)"
        case .notLanded(let feature, let detail): return "\(feature) 服务端尚未落地：\(detail)"
        case .invalidArgument(let message): return "参数错误：\(message)"
        }
    }

    public var isResyncRequired: Bool {
        switch self {
        case .cursorExpired(let resyncRequired): return resyncRequired
        default: return false
        }
    }
}

// MARK: - 文档第 13 章待确认 + 服务端未落地边界

public struct YiceOpenQuestion: Identifiable, Hashable, Sendable {
    public let id: String
    public let title: String
    public let detail: String
    public let section: String

    public init(id: String, title: String, detail: String, section: String) {
        self.id = id
        self.title = title
        self.detail = detail
        self.section = section
    }
}

public struct YiceServerBoundary: Identifiable, Hashable, Sendable {
    public let id: String
    public let area: String
    public let contract: String
    public let note: String
    public let docSection: String

    public init(id: String, area: String, contract: String, note: String, docSection: String) {
        self.id = id
        self.area = area
        self.contract = contract
        self.note = note
        self.docSection = docSection
    }
}

/// 边界说明：
/// - `pendingConfirmations` 只保留设计文档第 13 章列出的待确认项；
/// - `notYetLanded` 列出文档已冻结契约、但服务端仍在开发中的接口，签名以 `YiceAPIClient` 为准。
public enum YiceAggregateBoundary {
    /// 文档第 13 章「待确认」原文对应的 5 项。
    public static let pendingConfirmations: [YiceOpenQuestion] = [
        YiceOpenQuestion(
            id: "ch13-go-module",
            title: "Go module 与仓库托管地址",
            detail: "`github.com/rock339/yice` 是建议值，需替换为实际托管地址。",
            section: "§13.1"
        ),
        YiceOpenQuestion(
            id: "ch13-apple-identifiers",
            title: "Apple 标识",
            detail: "`com.rock339.yice`（bundle id）、`group.com.rock339.yice`（App Group）、`com.rock339.yice.session`（Keychain service）均为建议值，须与团队 Apple Developer 账号前缀一致；发布后 bundle id 不可更改。",
            section: "§13.2"
        ),
        YiceOpenQuestion(
            id: "ch13-multi-calendar",
            title: "「日历」是否多日历",
            detail: "本设计把日历当视图，不建 calendar 表；若 v1 要多日历/颜色，需要增加表并纳入同步。",
            section: "§13.3"
        ),
        YiceOpenQuestion(
            id: "ch13-reminder-scope",
            title: "提醒范围与部署前提",
            detail: "设计假设提醒只挂在待办、日程、订阅，且服务进程常驻、可访问 SMTP 或 Bark；若要给备忘加提醒、要 macOS 本地通知或要服务端不可常驻时的离线兜底，需要另立方案。",
            section: "§13.4"
        ),
        YiceOpenQuestion(
            id: "ch13-backup-secret",
            title: "备份主密钥",
            detail: "备份不含主密钥；需确认团队部署时如何单独保管 `YICE_SECRET_KEY`，以及备份目录是否在数据目录之外。",
            section: "§13.5"
        ),
    ]

    /// 文档已定义契约、服务端仍在开发中的接口边界。
    public static let notYetLanded: [YiceServerBoundary] = [
        YiceServerBoundary(
            id: "server-auth",
            area: "账户与会话",
            contract: "GET /api/v1/setup/status · POST /api/v1/setup · POST /api/v1/auth/login|logout · POST /api/v1/auth/password · POST /api/v1/auth/password/forgot|reset · GET/DELETE /api/v1/me/sessions/* · POST /api/v1/me/sessions/revoke-others · GET/POST/DELETE /api/v1/me/tokens/*",
            note: "文档 §4.1/§6 只固定 `/setup`、`/auth/*`、`/me/sessions/*`、`/me/tokens/*` 前缀；客户端按 REST 语义调用下列子路径，服务端落地时需与客户端同一版本对齐。令牌存 Keychain 的强化待接入。",
            docSection: "§6.3 · §6.5"
        ),
        YiceServerBoundary(
            id: "server-sync",
            area: "同步（墓碑 + 增量 + 批量 + 游标）",
            contract: "POST /api/v1/sync/push（Idempotency-Key，逐条 applied/conflict/rejected）· GET /api/v1/sync/pull?cursor&limit（cursor/next_cursor/has_more）· GET /api/v1/sync/bootstrap（entities）",
            note: "单一 yice 后端契约，覆盖六种记录（待办/备忘/日记/日程/账目/订阅）及字典、重复规则/例外、按次完成、提醒、附件等同步实体；游标为 yice_change_log.seq；冲突不静默覆盖。",
            docSection: "§4.2 · §4.4"
        ),
        YiceServerBoundary(
            id: "server-reminders",
            area: "提醒与通知通道",
            contract: "GET/POST /api/v1/me/reminders · GET/PUT/DELETE /api/v1/me/reminders/{id} · GET /api/v1/me/notification-channels · PUT /api/v1/me/notification-channels/settings · POST /api/v1/me/notification-channels/bark · PUT/DELETE /api/v1/me/notification-channels/bark/{id} · POST /api/v1/me/notification-channels/bark/{id}/test",
            note: "提醒定义随 `/sync/*` 同步；调度任务与投递记录是服务端运行态，不进入同步流。文档只固定 `/me/reminders/*`、`/me/notification-channels/*` 前缀。",
            docSection: "§4.1 · §7"
        ),
        YiceServerBoundary(
            id: "server-export",
            area: "导出",
            contract: "GET /api/v1/export/json · /export/ledger.csv · /export/subscriptions.csv · /export/todos.csv · /export/ical?from&to（范围必填，默认当年，最大 2 年）",
            note: "需要 owner 会话或 read 范围 token，写审计，响应带 Cache-Control: no-store；iCalendar 只导出不导入。",
            docSection: "§11.2"
        ),
        YiceServerBoundary(
            id: "server-quick-input",
            area: "快速输入解析",
            contract: "POST /api/v1/quick-input/parse（原文、客户端 now、时区；返回候选类型/字段/缺失项/置信度/parser_version）",
            note: "纯函数不写库；自由文本实时解析需联网，离线仅支持显式类型前缀（如 `/t`、`¥`）。当前界面本地解析仅作骨架演示，接入后以服务端解析为准。",
            docSection: "§4.3 · §10.3"
        ),
        YiceServerBoundary(
            id: "server-other",
            area: "类型资源 / 搜索 / 日历 / 附件 / 批量",
            contract: "写入按类型分资源 `/todos`、`/memos`、`/diaries`、`/events`、`/ledger/entries`、`/subscriptions` 及字典资源；读取 `GET /api/v1/calendar/occurrences?from&to&tz&layers`、`GET /api/v1/search`、`POST /api/v1/batch`、`/api/v1/attachments`、`/{type}/{id}/restore`",
            note: "这些接口已写入文档契约；客户端骨架的写入走 `/sync/push`，其余接口类型定义保留在边界，待服务端实现后接入。",
            docSection: "§4.1 · §10.4"
        ),
    ]

    /// 兼容设置页的扁平展示：仅第 13 章待确认项。
    public static var all: [YiceOpenQuestion] { pendingConfirmations }
}

// MARK: - 传输与错误解析

public protocol HTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse)
}

public struct URLSessionTransport: HTTPTransport {
    private let session: URLSession

    public init(session: URLSession = .shared) {
        self.session = session
    }

    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        do {
            let (data, response) = try await session.data(for: request)
            guard let http = response as? HTTPURLResponse else {
                throw YiceAPIError.transport("响应类型异常")
            }
            return (data, http)
        } catch let error as YiceAPIError {
            throw error
        } catch {
            throw YiceAPIError.transport(error.localizedDescription)
        }
    }
}

/// 文档 §1 统一错误体：`{"error":{"code","message","details":{...},"request_id"}}`。
struct YiceErrorEnvelope: Decodable {
    struct Details: Decodable {
        var current: JSONValue?
        var resyncRequired: Bool?
        var bootstrap: String?
        var field: String?
        var retryable: Bool?

        private enum CodingKeys: String, CodingKey {
            case current, bootstrap, field, retryable
            case resyncRequired = "resync_required"
        }
    }

    struct Body: Decodable {
        var code: String?
        var message: String?
        var details: Details?
        var requestID: String?

        private enum CodingKeys: String, CodingKey {
            case code, message, details
            case requestID = "request_id"
        }
    }

    var error: Body?

    private enum CodingKeys: String, CodingKey {
        case error
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        error = try? container.decodeIfPresent(Body.self, forKey: .error)
    }

    var resolvedCode: String? { error?.code }
    var resolvedMessage: String? { error?.message }
    var resolvedCurrent: JSONValue? { error?.details?.current }
    var resolvedResyncRequired: Bool? { error?.details?.resyncRequired }
    var resolvedField: String? { error?.details?.field }
}

/// 薄 HTTP 客户端：负责 `/api/v1` 基址、Bearer 鉴权、幂等键、错误码映射。
struct APIClient: Sendable {
    let config: YiceServiceConfig
    let transport: HTTPTransport
    let decoder: JSONDecoder
    let encoder: JSONEncoder

    init(config: YiceServiceConfig, transport: HTTPTransport = URLSessionTransport()) {
        self.config = config
        self.transport = transport
        self.decoder = JSONDecoder()
        self.encoder = JSONEncoder()
    }

    func makeRequest(
        path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        body: Data? = nil,
        headers: [String: String] = [:],
        tokenOverride: String? = nil
    ) throws -> URLRequest {
        let baseURL = try config.apiBaseURL()
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            throw YiceAPIError.invalidURL(baseURL.absoluteString)
        }
        let basePath = components.path.hasSuffix("/") ? String(components.path.dropLast()) : components.path
        components.path = basePath + (path.hasPrefix("/") ? path : "/" + path)
        if !query.isEmpty {
            components.queryItems = query
        }
        guard let url = components.url else {
            throw YiceAPIError.invalidURL(baseURL.absoluteString + path)
        }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let body {
            request.httpBody = body
            request.setValue("application/json; charset=utf-8", forHTTPHeaderField: "Content-Type")
        }
        let token = tokenOverride ?? config.bearerToken
        if let token, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        if method != "GET", let csrfToken = config.csrfToken, !csrfToken.isEmpty {
            request.setValue(csrfToken, forHTTPHeaderField: "X-CSRF-Token")
        }
        for (key, value) in headers {
            request.setValue(value, forHTTPHeaderField: key)
        }
        return request
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (data, response) = try await transport.send(request)
        guard (200..<300).contains(response.statusCode) else {
            throw Self.mapError(status: response.statusCode, data: data)
        }
        return (data, response)
    }

    static func mapError(status: Int, data: Data) -> YiceAPIError {
        let envelope = try? JSONDecoder().decode(YiceErrorEnvelope.self, from: data)
        let code = envelope?.resolvedCode
        let message = envelope?.resolvedMessage ?? "HTTP \(status)"
        let current = envelope?.resolvedCurrent
        let resyncRequired = envelope?.resolvedResyncRequired ?? true
        let field = envelope?.resolvedField
        let fieldMessage = field.map { message.isEmpty ? $0 : "\(message)（字段：\($0)）" } ?? message

        if let code {
            switch code {
            case YiceErrorCode.setupRequired.rawValue:
                return .setupRequired
            case YiceErrorCode.sessionRevoked.rawValue:
                return .sessionRevoked
            case YiceErrorCode.accountDisabled.rawValue:
                return .accountDisabled
            case YiceErrorCode.diaryDateTaken.rawValue:
                return .diaryDateTaken
            case YiceErrorCode.occurrenceAlreadySettled.rawValue:
                return .occurrenceAlreadySettled
            case YiceErrorCode.unsupportedRecurrence.rawValue:
                return .unsupportedRecurrence
            case YiceErrorCode.cursorExpired.rawValue:
                return .cursorExpired(resyncRequired: resyncRequired)
            case YiceErrorCode.versionConflict.rawValue:
                return .versionConflict(current: current, message: message)
            case YiceErrorCode.forbidden.rawValue:
                return .forbidden(code: code, message: message)
            case YiceErrorCode.csrfFailed.rawValue:
                return .csrfFailed(message: message)
            default:
                break
            }
        }
        switch status {
        case 401:
            return .unauthorized(code: code, message: message)
        case 403:
            if code == YiceErrorCode.forbidden.rawValue {
                return .forbidden(code: code, message: message)
            }
            if code == YiceErrorCode.csrfFailed.rawValue {
                return .csrfFailed(message: message)
            }
            return .forbidden(code: code, message: message)
        case 409:
            if let code {
                return .business(code: code, message: message)
            }
            return .http(status: status, code: code, message: message)
        default:
            if let code, YiceErrorCode(rawValue: code) != nil {
                return .business(code: code, message: fieldMessage)
            }
            return .http(status: status, code: code, message: message)
        }
    }

    func get<T: Decodable>(
        _ type: T.Type,
        path: String,
        query: [URLQueryItem] = [],
        headers: [String: String] = [:],
        tokenOverride: String? = nil
    ) async throws -> T {
        let request = try makeRequest(path: path, method: "GET", query: query, headers: headers, tokenOverride: tokenOverride)
        let (data, _) = try await send(request)
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw YiceAPIError.decoding(String(describing: error))
        }
    }

    func getData(
        path: String,
        query: [URLQueryItem] = [],
        headers: [String: String] = [:],
        tokenOverride: String? = nil
    ) async throws -> (Data, HTTPURLResponse) {
        let request = try makeRequest(path: path, method: "GET", query: query, headers: headers, tokenOverride: tokenOverride)
        return try await send(request)
    }

    func post<Body: Encodable, T: Decodable>(
        _ type: T.Type,
        path: String,
        body: Body,
        headers: [String: String] = [:],
        idempotencyKey: String? = nil,
        tokenOverride: String? = nil
    ) async throws -> T {
        let payload: Data
        do {
            payload = try encoder.encode(body)
        } catch {
            throw YiceAPIError.decoding("请求体编码失败：\(error)")
        }
        var allHeaders = headers
        if let idempotencyKey {
            allHeaders["Idempotency-Key"] = idempotencyKey
        }
        let request = try makeRequest(path: path, method: "POST", body: payload, headers: allHeaders, tokenOverride: tokenOverride)
        let (data, _) = try await send(request)
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw YiceAPIError.decoding(String(describing: error))
        }
    }

    func postNoContent<Body: Encodable>(
        path: String,
        body: Body,
        headers: [String: String] = [:],
        idempotencyKey: String? = nil,
        tokenOverride: String? = nil
    ) async throws {
        let payload: Data
        do {
            payload = try encoder.encode(body)
        } catch {
            throw YiceAPIError.decoding("请求体编码失败：\(error)")
        }
        var allHeaders = headers
        if let idempotencyKey {
            allHeaders["Idempotency-Key"] = idempotencyKey
        }
        let request = try makeRequest(path: path, method: "POST", body: payload, headers: allHeaders, tokenOverride: tokenOverride)
        _ = try await send(request)
    }

    func put<Body: Encodable, T: Decodable>(
        _ type: T.Type,
        path: String,
        body: Body,
        headers: [String: String] = [:]
    ) async throws -> T {
        let payload: Data
        do {
            payload = try encoder.encode(body)
        } catch {
            throw YiceAPIError.decoding("请求体编码失败：\(error)")
        }
        let request = try makeRequest(path: path, method: "PUT", body: payload, headers: headers)
        let (data, _) = try await send(request)
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw YiceAPIError.decoding(String(describing: error))
        }
    }

    func patch<Body: Encodable, T: Decodable>(
        _ type: T.Type,
        path: String,
        body: Body,
        headers: [String: String] = [:]
    ) async throws -> T {
        let payload: Data
        do {
            payload = try encoder.encode(body)
        } catch {
            throw YiceAPIError.decoding("请求体编码失败：\(error)")
        }
        let request = try makeRequest(path: path, method: "PATCH", body: payload, headers: headers)
        let (data, _) = try await send(request)
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw YiceAPIError.decoding(String(describing: error))
        }
    }

    func delete(path: String, headers: [String: String] = [:]) async throws {
        let request = try makeRequest(path: path, method: "DELETE", headers: headers)
        _ = try await send(request)
    }
}
