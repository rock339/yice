import Foundation
import YiceDomain

/// 客户端统一条目 `Entry` 与一册同步实体 `SyncItemData` 的互转。
/// 只覆盖一册自有模型（待办/备忘/日记/日程/账目/订阅），不涉及任何旧产品字段。
enum SyncItemMapper {
    // MARK: - Entry → SyncItemData

    static func toItemData(entry: Entry, calendar: Calendar = YiceCalendar.calendar) -> SyncItemData {
        let rawID = EntryID(string: entry.id)?.rawValue ?? entry.id
        let createdAt = millis(entry.createdAt)
        let updatedAt = millis(entry.updatedAt)
        let deletedAt = entry.deletedAt.map { millis($0) }
        let tz = calendar.timeZone.identifier
        let base = SyncItemData(
            id: rawID,
            type: itemType(for: entry),
            title: entry.title,
            bodyMd: "",
            createdAt: createdAt,
            updatedAt: updatedAt,
            deletedAt: deletedAt,
            rev: entry.rev
        )

        switch entry.payload {
        case .todo(let payload):
            var item = base
            item.bodyMd = payload.notes
            let isDateOnly = entry.isAllDay || payload.dueDate.map { isMidnight($0, calendar: calendar) } == true
            let due = payload.dueDate
            let todo = SyncTodoData(
                listID: payload.listID,
                status: entry.isCompleted ? "done" : "open",
                dueDate: isDateOnly ? due.map { DayKey(date: $0, calendar: calendar).isoString } : nil,
                dueAt: isDateOnly ? nil : due.map { millis($0) },
                dueTZ: tz,
                priority: entry.isImportant ? 1 : 0,
                completedAt: payload.completedAt.map { millis($0) } ?? (entry.isCompleted ? updatedAt : nil),
                recurrence: payload.recurrence.map { mapRecurrence($0, itemID: rawID, tz: tz) }
            )
            item.todo = todo
            item.recurrence = todo.recurrence
            return item

        case .memo(let payload):
            var item = base
            item.bodyMd = payload.body
            if item.type == .diary {
                let date = entry.timelineDate ?? entry.createdAt
                item.diary = SyncDiaryData(diaryDate: DayKey(date: date, calendar: calendar).isoString)
            }
            return item

        case .event(let payload):
            var item = base
            item.bodyMd = payload.notes
            let startsAt = millis(payload.start)
            let endsAt = payload.end.map { millis($0) }
            let startDay = DayKey(date: payload.start, calendar: calendar)
            let endDay: DayKey? = payload.end.map { DayKey(date: $0, calendar: calendar) }
            item.event = SyncEventData(
                startsAt: payload.isAllDay ? nil : startsAt,
                endsAt: payload.isAllDay ? nil : endsAt,
                // end_date 为半开区间；界面侧按含尾日期展示。
                startDate: payload.isAllDay ? startDay.isoString : nil,
                endDate: payload.isAllDay ? (endDay ?? startDay.adding(days: 1, calendar: calendar)).isoString : nil,
                allDay: payload.isAllDay,
                tz: tz,
                location: payload.location
            )
            return item

        case .ledger(let payload):
            var item = base
            item.bodyMd = payload.note
            item.ledgerEntry = SyncLedgerEntryData(
                occurredDate: DayKey(date: payload.occurredOn, calendar: calendar).isoString,
                direction: payload.kind.rawValue,
                amountMinor: payload.amountMinor,
                currency: payload.currencyCode,
                accountID: payload.accountID,
                categoryID: payload.categoryID,
                voidedAt: payload.status == .voided ? updatedAt : nil
            )
            return item

        case .subscription(let payload):
            var item = base
            item.bodyMd = payload.note
            let freq = recurrenceFrequency(for: payload.cycle)
            let effective = DayKey(date: entry.timelineDate ?? entry.createdAt, calendar: calendar).isoString
            let billingDay = calendar.component(.day, from: payload.nextDueDate ?? entry.createdAt)
            let term = SyncSubscriptionTermData(
                id: rawID + "-term-1",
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
            item.subscription = SyncSubscriptionData(
                status: payload.status.rawValue,
                tz: tz,
                terms: [term]
            )
            return item
        }
    }

    // MARK: - SyncItemData → Entry

    static func toEntry(item: SyncItemData, calendar: Calendar = YiceCalendar.calendar) -> Entry? {
        let entryID = Entry.makeID(service: .yice, rawID: item.id)
        let createdAt = Date(timeIntervalSince1970: Double(item.createdAt) / 1000)
        let updatedAt = Date(timeIntervalSince1970: Double(item.updatedAt) / 1000)
        let deletedAt = item.deletedAt.map { Date(timeIntervalSince1970: Double($0) / 1000) }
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
            let payload = item.todo ?? SyncTodoData()
            let due = payload.dueDate.flatMap { DayKey(isoString: $0)?.date(calendar: calendar) }
                ?? payload.dueAt.map { Date(timeIntervalSince1970: Double($0) / 1000) }
            let completedAt = payload.completedAt.map { Date(timeIntervalSince1970: Double($0) / 1000) }
            let completed = (payload.status == "done" || payload.status == "completed") || completedAt != nil
            let todoPayload = TodoPayload(
                listID: payload.listID,
                dueDate: due,
                recurrence: (item.recurrence ?? payload.recurrence).map { mapRecurrenceReverse($0) },
                notes: item.bodyMd,
                completedAt: completedAt
            )
            var entry = common
            entry.kind = .todo
            entry.timelineDate = due ?? createdAt
            entry.isAllDay = payload.dueAt == nil
            entry.isCompleted = completed
            entry.isImportant = (payload.priority ?? 0) > 0
            entry.payload = .todo(todoPayload)
            return entry

        case .memo, .diary:
            let diaryDate = item.diary.flatMap { DayKey(isoString: $0.diaryDate) }?.date(calendar: calendar)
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
            let payload = item.event ?? SyncEventData()
            let start = payload.startsAt.map { Date(timeIntervalSince1970: Double($0) / 1000) }
                ?? payload.startDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar)
                ?? createdAt
            let end: Date? = payload.endsAt.map { Date(timeIntervalSince1970: Double($0) / 1000) }
                ?? payload.endDate.flatMap { DayKey(isoString: $0) }?.date(calendar: calendar)
            var entry = common
            entry.kind = .event
            entry.timelineDate = start
            entry.endDate = payload.allDay == true ? nil : end
            entry.isAllDay = payload.allDay ?? (payload.startsAt == nil)
            entry.payload = .event(EventPayload(
                start: start,
                end: payload.allDay == true ? nil : end,
                isAllDay: payload.allDay ?? (payload.startsAt == nil),
                location: payload.location,
                notes: item.bodyMd
            ))
            return entry

        case .ledgerEntry:
            let payload = item.ledgerEntry ?? SyncLedgerEntryData(
                occurredDate: DayKey(date: createdAt, calendar: calendar).isoString,
                direction: "expense",
                amountMinor: 0,
                currency: "CNY"
            )
            let occurred = DayKey(isoString: payload.occurredDate)?.date(calendar: calendar) ?? createdAt
            let kind: TransactionKind
            switch payload.direction {
            case "income": kind = .income
            case "transfer": kind = .transfer
            default: kind = .expense
            }
            let status: TransactionStatus = payload.voidedAt == nil ? .posted : .voided
            let ledger = LedgerPayload(
                kind: kind,
                amountMinor: payload.amountMinor,
                currencyCode: payload.currency,
                accountID: payload.accountID,
                categoryID: payload.categoryID,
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
            let payload = item.subscription ?? SyncSubscriptionData()
            let latestTerm = payload.terms?.last
            let cycle = BillingCycle(recurrenceFreq: latestTerm?.freq ?? "MONTHLY") ?? .month
            let status: SubscriptionStatus
            switch payload.status {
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
            var entry = common
            entry.kind = .subscription
            entry.timelineDate = nil
            entry.isAllDay = true
            entry.payload = .subscription(subscription)
            return entry
        }
    }

    // MARK: - 辅助

    static func itemType(for entry: Entry) -> YiceItemType {
        switch entry.payload {
        case .todo: return .todo
        case .memo(let payload): return payload.isDiary ? .diary : .memo
        case .event: return .event
        case .ledger: return .ledgerEntry
        case .subscription: return .subscription
        }
    }

    private static func millis(_ date: Date) -> Int64 {
        Int64((date.timeIntervalSince1970 * 1000).rounded())
    }

    private static func isMidnight(_ date: Date, calendar: Calendar) -> Bool {
        let parts = calendar.dateComponents([.hour, .minute, .second], from: date)
        return (parts.hour ?? 0) == 0 && (parts.minute ?? 0) == 0 && (parts.second ?? 0) == 0
    }

    private static func mapRecurrence(_ rule: TodoRecurrence, itemID: String, tz: String) -> SyncRecurrenceRuleData {
        switch rule {
        case .preset(let preset):
            switch preset {
            case .daily:
                return SyncRecurrenceRuleData(itemID: itemID, freq: "DAILY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .weekdays:
                return SyncRecurrenceRuleData(itemID: itemID, freq: "WEEKLY", interval: 1, byday: ["MO", "TU", "WE", "TH", "FR"], tz: tz, invalidDatePolicy: "skip")
            case .weekly:
                return SyncRecurrenceRuleData(itemID: itemID, freq: "WEEKLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .monthly:
                return SyncRecurrenceRuleData(itemID: itemID, freq: "MONTHLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            case .yearly:
                return SyncRecurrenceRuleData(itemID: itemID, freq: "YEARLY", interval: 1, tz: tz, invalidDatePolicy: "skip")
            }
        case .custom(let interval, let unit):
            let freq: String
            switch unit {
            case .day: freq = "DAILY"
            case .week: freq = "WEEKLY"
            case .month: freq = "MONTHLY"
            case .year: freq = "YEARLY"
            }
            return SyncRecurrenceRuleData(itemID: itemID, freq: freq, interval: max(1, interval), tz: tz, invalidDatePolicy: "skip")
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
