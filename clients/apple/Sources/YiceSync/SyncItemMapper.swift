import Foundation
import YiceDomain

/// 客户端统一条目 `Entry` 与一册同步实体 `SyncItemData` 的互转。
/// 只覆盖一册自有模型（待办/备忘/日记/日程/账目/订阅），不涉及任何旧产品字段。
enum SyncItemMapper {
    // MARK: - Entry → SyncItemData

    static func toItemData(entry: Entry, calendar: Calendar = YiceCalendar.calendar) -> SyncItemData {
        let rawID = EntryID(string: entry.id)?.rawValue ?? entry.id
        let createdAt = YiceTimestamp(date: entry.createdAt)
        let updatedAt = YiceTimestamp(date: entry.updatedAt)
        let deletedAt = entry.deletedAt.map { YiceTimestamp(date: $0) }
        let tz = calendar.timeZone.identifier
        var item = SyncItemData(
            id: rawID,
            type: itemType(for: entry),
            title: entry.title,
            bodyMd: "",
            // Entry.tags 保存展示名，服务端 tag_ids 需要标签 UUID；客户端暂无标签 ID 映射，保持 nil 避免误传。
            tagIDs: nil,
            createdAt: createdAt,
            updatedAt: updatedAt,
            deletedAt: deletedAt,
            rev: entry.rev
        )

        switch entry.payload {
        case .todo(let payload):
            item.bodyMd = payload.notes
            let isDateOnly = entry.isAllDay || payload.dueDate.map { isMidnight($0, calendar: calendar) } == true
            let due = payload.dueDate
            item.listID = payload.listID
            if payload.isCanceled == true {
                item.status = "canceled"
            } else {
                item.status = entry.isCompleted ? "done" : "open"
            }
            item.dueDate = isDateOnly ? due.map { DayKey(date: $0, calendar: calendar).isoString } : nil
            item.dueAt = isDateOnly ? nil : due.map { YiceTimestamp(date: $0) }
            item.dueTZ = tz
            item.priority = entry.isImportant ? 1 : 0
            item.completedAt = payload.completedAt.map { YiceTimestamp(date: $0) }
                ?? (entry.isCompleted ? updatedAt : nil)
            item.recurrence = payload.recurrence.map { mapRecurrence($0, tz: tz) }
            return item

        case .memo(let payload):
            item.bodyMd = payload.body
            if item.type == .diary {
                let date = entry.timelineDate ?? entry.createdAt
                item.diaryDate = DayKey(date: date, calendar: calendar).isoString
            }
            return item

        case .event(let payload):
            item.bodyMd = payload.notes
            let startDay = DayKey(date: payload.start, calendar: calendar)
            item.startsAt = payload.isAllDay ? nil : YiceTimestamp(date: payload.start)
            item.endsAt = payload.isAllDay ? nil : payload.end.map { YiceTimestamp(date: $0) }
            if payload.isAllDay {
                // UI payload.end 为「含尾最后一天」；服务端 end_date 为半开区间，需 +1 天。
                let inclusiveEnd = payload.end.map { DayKey(date: $0, calendar: calendar) }
                let exclusiveEnd = max(inclusiveEnd ?? startDay, startDay).adding(days: 1, calendar: calendar)
                item.startDate = startDay.isoString
                item.endDate = exclusiveEnd.isoString
            } else {
                item.startDate = nil
                item.endDate = nil
            }
            item.allDay = payload.isAllDay
            item.tz = tz
            item.location = payload.location
            return item

        case .ledger(let payload):
            item.bodyMd = payload.note
            item.occurredDate = DayKey(date: payload.occurredOn, calendar: calendar).isoString
            // 文档 §4.5 仅支持 expense / income；transfer 暂无对应服务端语义，按 expense 上报避免被拒。
            item.direction = payload.kind == .income ? "income" : "expense"
            item.amountMinor = payload.amountMinor
            item.currency = payload.currencyCode
            item.accountID = payload.accountID
            item.categoryID = payload.categoryID
            item.voidedAt = payload.status == .voided ? updatedAt : nil
            return item

        case .subscription(let payload):
            item.bodyMd = payload.note
            let freq = recurrenceFrequency(for: payload.cycle)
            let effective = DayKey(date: entry.timelineDate ?? entry.createdAt, calendar: calendar).isoString
            let billingDay = calendar.component(.day, from: payload.nextDueDate ?? entry.createdAt)
            item.status = serverSubscriptionStatus(payload.status)
            item.startDate = effective
            item.tz = tz
            // 服务端只允许创建时携带 terms；更新接口拒绝 terms（条款只能版本化新增）。
            if entry.rev == 0 {
                let term = SyncSubscriptionTermData(
                    id: YiceUUID.v7(),
                    subscriptionID: rawID,
                    effectiveFrom: effective,
                    amountMinor: payload.amountMinor,
                    currency: payload.currencyCode,
                    freq: freq,
                    interval: max(1, payload.cycleInterval),
                    billingDay: billingDay,
                    monthEndPolicy: "clamp",
                    tz: tz
                )
                item.terms = [term]
            }
            return item
        }
    }

    // MARK: - SyncItemData → Entry

    static func toEntry(item: SyncItemData, calendar: Calendar = YiceCalendar.calendar) -> Entry? {
        let entryID = Entry.makeID(service: .yice, rawID: item.id)
        let createdAt = item.createdAt.date
        let updatedAt = item.updatedAt.date
        let deletedAt = item.deletedAt?.date
        let common = Entry(
            id: entryID,
            kind: .memo,
            source: .yice,
            sourceID: item.id,
            title: item.title,
            snippet: "",
            timelineDate: createdAt,
            isAllDay: true,
            createdAt: createdAt,
            updatedAt: updatedAt,
            payload: .memo(MemoPayload(body: item.bodyMd)),
            deletedAt: deletedAt,
            syncState: .synced,
            rev: item.rev
        )

        switch item.type {
        case .todo:
            let due = item.dueDate.flatMap { DayKey(isoString: $0)?.date(calendar: calendar) }
                ?? item.dueAt?.date
            let completedAt = item.completedAt?.date
            let canceled = item.status == "canceled"
            let completed = !canceled && ((item.status == "done" || item.status == "completed") || completedAt != nil)
            let todoPayload = TodoPayload(
                listID: item.listID,
                dueDate: due,
                recurrence: item.recurrence.map { mapRecurrenceReverse($0) },
                notes: item.bodyMd,
                completedAt: completedAt,
                isCanceled: canceled ? true : nil
            )
            var entry = common
            entry.kind = .todo
            entry.timelineDate = due ?? createdAt
            entry.isAllDay = due != nil && item.dueAt == nil
            entry.isCompleted = completed
            entry.isImportant = (item.priority ?? 0) > 0
            entry.payload = .todo(todoPayload)
            return entry

        case .memo, .diary:
            let diaryDate = item.diaryDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar)
            var entry = common
            entry.kind = .memo
            entry.timelineDate = diaryDate ?? createdAt
            entry.isAllDay = true
            entry.payload = .memo(MemoPayload(
                body: item.bodyMd,
                format: .markdown,
                isDiary: item.type == .diary
            ))
            return entry

        case .event:
            let isAllDay = item.allDay ?? (item.startsAt == nil)
            let start = item.startsAt?.date
                ?? item.startDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar)
                ?? createdAt
            let rawEnd: Date? = item.endsAt?.date
                ?? item.endDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar)
            // 服务端全天 end_date 是半开区间；本地 Entry/EventPayload 使用含尾最后一天。
            let end: Date? = isAllDay ? rawEnd.map { lastDay in
                let exclusiveDay = DayKey(date: lastDay, calendar: calendar)
                let inclusive = exclusiveDay.adding(days: -1, calendar: calendar)
                let startDay = DayKey(date: start, calendar: calendar)
                return max(inclusive, startDay).date(calendar: calendar)
            } : rawEnd
            var entry = common
            entry.kind = .event
            entry.timelineDate = start
            entry.endDate = end
            entry.isAllDay = isAllDay
            entry.payload = .event(EventPayload(
                start: start,
                end: end,
                isAllDay: isAllDay,
                location: item.location,
                notes: item.bodyMd
            ))
            return entry

        case .ledgerEntry:
            let occurred = item.occurredDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar) ?? createdAt
            let kind: TransactionKind
            switch item.direction {
            case "income": kind = .income
            case "transfer": kind = .transfer
            default: kind = .expense
            }
            let status: TransactionStatus = item.voidedAt == nil ? .posted : .voided
            let ledger = LedgerPayload(
                kind: kind,
                amountMinor: item.amountMinor ?? 0,
                currencyCode: item.currency ?? "CNY",
                accountID: item.accountID,
                categoryID: item.categoryID,
                payee: item.title,
                note: item.bodyMd,
                status: status,
                occurredOn: occurred,
                remoteVersion: item.rev
            )
            var entry = common
            entry.kind = .ledger
            entry.timelineDate = occurred
            entry.isAllDay = true
            entry.payload = .ledger(ledger)
            return entry

        case .subscription:
            let latestTerm = item.currentTerm ?? item.terms?.last
            let cycle = BillingCycle(recurrenceFreq: latestTerm?.freq ?? "MONTHLY") ?? .month
            let status: SubscriptionStatus
            switch item.status {
            case "paused": status = .paused
            case "cancelled", "canceled", "ended": status = .cancelled
            case "archived": status = .archived
            default: status = .active
            }
            let subscription = SubscriptionPayload(
                amountMinor: latestTerm?.amountMinor ?? 0,
                currencyCode: latestTerm?.currency ?? "CNY",
                cycle: cycle,
                cycleInterval: latestTerm?.interval ?? 1,
                nextDueDate: nil,
                status: status,
                note: item.bodyMd,
                remoteVersion: item.rev
            )
            // 保留服务端 start_date，避免后续更新被改写为 createdAt 的日期。
            let startDate = item.startDate.flatMap { DayKey(isoString: $0)?.date(calendar: calendar) }
            var entry = common
            entry.kind = .subscription
            entry.timelineDate = startDate ?? createdAt
            entry.isAllDay = true
            entry.payload = .subscription(subscription)
            return entry
        }
    }

    // MARK: - 辅助

    static func serverSubscriptionStatus(_ status: SubscriptionStatus) -> String {
        switch status {
        case .active: return "active"
        case .paused: return "paused"
        case .cancelled, .archived: return "ended"
        }
    }

    static func itemType(for entry: Entry) -> YiceItemType {
        switch entry.payload {
        case .todo: return .todo
        case .memo(let payload): return payload.isDiary ? .diary : .memo
        case .event: return .event
        case .ledger: return .ledgerEntry
        case .subscription: return .subscription
        }
    }

    private static func isMidnight(_ date: Date, calendar: Calendar) -> Bool {
        let parts = calendar.dateComponents([.hour, .minute, .second], from: date)
        return (parts.hour ?? 0) == 0 && (parts.minute ?? 0) == 0 && (parts.second ?? 0) == 0
    }

    private static func mapRecurrence(_ rule: TodoRecurrence, tz: String) -> SyncRecurrenceRuleData {
        switch rule {
        case .preset(let preset):
            switch preset {
            case .daily:
                return SyncRecurrenceRuleData(freq: "DAILY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .weekdays:
                return SyncRecurrenceRuleData(freq: "WEEKLY", interval: 1, byday: ["MO", "TU", "WE", "TH", "FR"], tz: tz, invalidDatePolicy: "skip")
            case .weekly:
                return SyncRecurrenceRuleData(freq: "WEEKLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .monthly:
                return SyncRecurrenceRuleData(freq: "MONTHLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .yearly:
                return SyncRecurrenceRuleData(freq: "YEARLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            }
        case .custom(let interval, let unit):
            let freq: String
            switch unit {
            case .day: freq = "DAILY"
            case .week: freq = "WEEKLY"
            case .month: freq = "MONTHLY"
            case .year: freq = "YEARLY"
            }
            return SyncRecurrenceRuleData(freq: freq, interval: max(1, interval), tz: tz, invalidDatePolicy: "skip")
        }
    }

    private static func mapRecurrenceReverse(_ rule: SyncRecurrenceRuleData) -> TodoRecurrence {
        let interval = max(1, rule.interval)
        if let byday = rule.byday, Set(byday) == Set(["MO", "TU", "WE", "TH", "FR"]) {
            return .preset(.weekdays)
        }
        if interval > 1 {
            let unit: TodoRecurrence.Unit
            switch rule.freq {
            case "DAILY": unit = .day
            case "WEEKLY": unit = .week
            case "MONTHLY": unit = .month
            default: unit = .year
            }
            return .custom(interval: interval, unit: unit)
        }
        switch rule.freq {
        case "DAILY": return .preset(.daily)
        case "WEEKLY": return .preset(.weekly)
        case "MONTHLY": return .preset(.monthly)
        default: return .preset(.yearly)
        }
    }

    private static func recurrenceFrequency(for cycle: BillingCycle) -> String {
        switch cycle {
        case .day: return "DAILY"
        case .week: return "WEEKLY"
        case .month: return "MONTHLY"
        case .year: return "YEARLY"
        }
    }
}

private extension BillingCycle {
    init?(recurrenceFreq: String) {
        switch recurrenceFreq.uppercased() {
        case "DAILY": self = .day
        case "WEEKLY": self = .week
        case "MONTHLY": self = .month
        case "YEARLY": self = .year
        default: return nil
        }
    }
}
