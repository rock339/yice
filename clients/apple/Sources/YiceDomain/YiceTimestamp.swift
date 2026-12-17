import Foundation

/// 统一的时间戳解码/编码类型。
/// 契约（docs/api.md §1、§13.3）：HTTP JSON 中的 instant / 生命周期时间统一使用 RFC 3339 UTC 字符串
/// （例如 `2026-12-17T08:00:00Z`）。少数字段（如重复规则的 `until`）允许 `YYYY-MM-DD`，解码时按 UTC 零点处理。
public struct YiceTimestamp: Hashable, Sendable, Comparable, Codable {
    public var date: Date

    public init(date: Date = Date()) {
        self.date = date
    }

    public init?(string: String) {
        guard let parsed = Self.parse(string) else { return nil }
        self.date = parsed
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        let raw = try container.decode(String.self)
        guard let parsed = Self.parse(raw) else {
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "无法解析 RFC 3339 时间戳：\(raw)"
            )
        }
        self.date = parsed
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(Self.format(date))
    }

    public static func < (lhs: YiceTimestamp, rhs: YiceTimestamp) -> Bool {
        lhs.date < rhs.date
    }

    public static func parse(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }

        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: trimmed) {
            return date
        }

        let standard = ISO8601DateFormatter()
        standard.formatOptions = [.withInternetDateTime]
        if let date = standard.date(from: trimmed) {
            return date
        }

        // 兼容 date-only（如 recurrence.until）按 UTC 零点解析。
        if trimmed.count == 10 {
            let formatter = DateFormatter()
            formatter.locale = Locale(identifier: "en_US_POSIX")
            formatter.timeZone = TimeZone(secondsFromGMT: 0)
            formatter.dateFormat = "yyyy-MM-dd"
            return formatter.date(from: trimmed)
        }
        return nil
    }

    public static func format(_ date: Date) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        return formatter.string(from: date)
    }
}
