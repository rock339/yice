import Foundation
import YiceDomain

/// 搜索高亮片段。UI 直接拼接 `Text(segment.text)` 并按 `isHighlighted` 加底色。
public struct HighlightSegment: Hashable, Sendable {
    public var text: String
    public var isHighlighted: Bool

    public init(text: String, isHighlighted: Bool) {
        self.text = text
        self.isHighlighted = isHighlighted
    }
}

/// 搜索筛选条件：关键词 + 类型 + 标签 + 完成状态。
public struct SearchFilter: Hashable, Sendable {
    public var query: String
    public var kinds: Set<EntryKind>
    public var tags: Set<String>
    /// nil = 不限；true = 只看已完成待办；false = 排除已完成待办。
    public var completed: Bool?

    public init(
        query: String = "",
        kinds: Set<EntryKind> = [],
        tags: Set<String> = [],
        completed: Bool? = nil
    ) {
        self.query = query
        self.kinds = kinds
        self.tags = tags
        self.completed = completed
    }

    public var isEmpty: Bool {
        query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && kinds.isEmpty && tags.isEmpty && completed == nil
    }
}

public struct SearchResult: Identifiable, Hashable, Sendable {
    public var entry: Entry
    public var titleSegments: [HighlightSegment]
    public var snippetSegments: [HighlightSegment]
    public var score: Int

    public var id: String { entry.id }

    public init(
        entry: Entry,
        titleSegments: [HighlightSegment],
        snippetSegments: [HighlightSegment],
        score: Int
    ) {
        self.entry = entry
        self.titleSegments = titleSegments
        self.snippetSegments = snippetSegments
        self.score = score
    }
}

/// 本地搜索投影：服务端统一搜索契约为 `GET /api/v1/search`（FTS5 trigram + 短查询降级），
/// 服务端落地前客户端先用本地投影做筛选与高亮。
public enum SearchProjection {
    public static func search(
        entries: [Entry],
        filter: SearchFilter
    ) -> [SearchResult] {
        let terms = tokenize(filter.query)
        var results: [SearchResult] = []

        for entry in entries where entry.deletedAt == nil {
            if !filter.kinds.isEmpty, !filter.kinds.contains(entry.kind) { continue }
            if !filter.tags.isEmpty, !filter.tags.isSubset(of: Set(entry.tags)) { continue }
            if let completed = filter.completed, entry.isCompleted != completed { continue }

            let title = entry.title
            let body = searchableBody(entry)
            let combined = [title, body, entry.snippet, entry.listName ?? "", entry.tags.joined(separator: " ")]
                .joined(separator: "\n")
                .lowercased()

            if !terms.isEmpty {
                guard terms.allSatisfy({ combined.contains($0) }) else { continue }
            }

            var score = 0
            if !terms.isEmpty {
                let titleLower = title.lowercased()
                let bodyLower = body.lowercased()
                for term in terms {
                    if titleLower.contains(term) { score += 10 }
                    if bodyLower.contains(term) { score += 3 }
                    if entry.tags.contains(where: { $0.lowercased().contains(term) }) { score += 5 }
                }
            }
            let titleSegments = highlight(text: title, terms: terms)
            let snippetText = makeSnippet(for: entry, body: body, terms: terms)
            let snippetSegments = highlight(text: snippetText, terms: terms)
            results.append(SearchResult(
                entry: entry,
                titleSegments: titleSegments,
                snippetSegments: snippetSegments,
                score: score
            ))
        }

        if terms.isEmpty {
            return results.sorted { lhs, rhs in
                let l = lhs.entry.timelineDate ?? .distantPast
                let r = rhs.entry.timelineDate ?? .distantPast
                if l != r { return l > r }
                return lhs.entry.updatedAt > rhs.entry.updatedAt
            }
        }
        return results.sorted { lhs, rhs in
            if lhs.score != rhs.score { return lhs.score > rhs.score }
            let l = lhs.entry.timelineDate ?? .distantPast
            let r = rhs.entry.timelineDate ?? .distantPast
            if l != r { return l > r }
            return lhs.entry.updatedAt > rhs.entry.updatedAt
        }
    }

    /// 把查询拆成去重的小写关键词（按空白分隔）。
    public static func tokenize(_ query: String) -> [String] {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !trimmed.isEmpty else { return [] }
        var seen = Set<String>()
        var result: [String] = []
        for part in trimmed.split(whereSeparator: { $0.isWhitespace }) {
            let token = String(part)
            if token.isEmpty || seen.contains(token) { continue }
            seen.insert(token)
            result.append(token)
        }
        return result
    }

    /// 大小写/变音不敏感的子串高亮，返回可直接渲染的片段序列。
    public static func highlight(text: String, terms: [String]) -> [HighlightSegment] {
        guard !text.isEmpty else { return [] }
        let tokens = terms.filter { !$0.isEmpty }
        guard !tokens.isEmpty else {
            return [HighlightSegment(text: text, isHighlighted: false)]
        }
        var ranges: [NSRange] = []
        let ns = text as NSString
        for term in tokens {
            var searchStart = 0
            while searchStart < ns.length {
                let remaining = NSRange(location: searchStart, length: ns.length - searchStart)
                let found = ns.range(of: term, options: [.caseInsensitive, .diacriticInsensitive], range: remaining)
                if found.location == NSNotFound || found.length == 0 { break }
                ranges.append(found)
                searchStart = found.location + found.length
            }
        }
        guard !ranges.isEmpty else {
            return [HighlightSegment(text: text, isHighlighted: false)]
        }
        ranges.sort { lhs, rhs in
            if lhs.location != rhs.location { return lhs.location < rhs.location }
            return lhs.length > rhs.length
        }
        // 合并重叠区间
        var merged: [NSRange] = []
        for range in ranges {
            if let last = merged.last, range.location <= last.location + last.length {
                let end = max(last.location + last.length, range.location + range.length)
                merged[merged.count - 1] = NSRange(location: last.location, length: end - last.location)
            } else {
                merged.append(range)
            }
        }
        var segments: [HighlightSegment] = []
        var cursor = 0
        for range in merged {
            if range.location > cursor {
                segments.append(HighlightSegment(
                    text: ns.substring(with: NSRange(location: cursor, length: range.location - cursor)),
                    isHighlighted: false
                ))
            }
            segments.append(HighlightSegment(
                text: ns.substring(with: range),
                isHighlighted: true
            ))
            cursor = range.location + range.length
        }
        if cursor < ns.length {
            segments.append(HighlightSegment(
                text: ns.substring(with: NSRange(location: cursor, length: ns.length - cursor)),
                isHighlighted: false
            ))
        }
        return segments
    }

    static func searchableBody(_ entry: Entry) -> String {
        switch entry.payload {
        case .todo(let payload):
            return [payload.notes, payload.listName ?? entry.listName ?? ""].joined(separator: " ")
        case .memo(let payload):
            return payload.body
        case .event(let payload):
            return [payload.location ?? "", payload.notes, payload.calendarName ?? ""].joined(separator: " ")
        case .ledger(let payload):
            return [payload.payee, payload.note, payload.categoryName ?? "", payload.accountName ?? ""].joined(separator: " ")
        case .subscription(let payload):
            return [payload.vendor ?? "", payload.url, payload.note, payload.categoryName ?? ""].joined(separator: " ")
        }
    }

    static func makeSnippet(for entry: Entry, body: String, terms: [String], maxLength: Int = 90) -> String {
        let trimmedBody = body.trimmingCharacters(in: .whitespacesAndNewlines)
        let base: String
        if entry.kind == .ledger, case .ledger(let payload) = entry.payload {
            let amount = MoneyText.format(minor: payload.amountMinor, currencyCode: payload.currencyCode)
            let category = payload.categoryName ?? "账目"
            base = [category, amount, payload.note].filter { !$0.isEmpty }.joined(separator: " · ")
        } else if entry.kind == .subscription, case .subscription(let payload) = entry.payload {
            let amount = MoneyText.format(minor: payload.amountMinor, currencyCode: payload.currencyCode)
            base = [payload.cycle.displayName, amount, payload.vendor ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
        } else if trimmedBody.isEmpty {
            base = entry.subtitle.isEmpty ? entry.kind.displayName : entry.subtitle
        } else {
            base = trimmedBody
        }
        guard base.count > maxLength else { return base }
        if let term = terms.first(where: { !$0.isEmpty }),
           let match = base.range(of: term, options: [.caseInsensitive, .diacriticInsensitive]) {
            let matchOffset = base.distance(from: base.startIndex, to: match.lowerBound)
            let startOffset = max(0, matchOffset - 30)
            let endOffset = min(base.count, startOffset + maxLength)
            let start = base.index(base.startIndex, offsetBy: startOffset)
            let end = base.index(base.startIndex, offsetBy: endOffset)
            let prefix = startOffset > 0 ? "…" : ""
            let suffix = endOffset < base.count ? "…" : ""
            return prefix + String(base[start..<end]) + suffix
        }
        let end = base.index(base.startIndex, offsetBy: maxLength)
        return String(base[..<end]) + "…"
    }
}
