import Foundation
import YiceDomain

/// 预览 / 首次启动的无网络示例数据。真实同步接入后由 LocalStore 落盘结果覆盖。
/// 不参与任何单元测试断言（测试用自建 fixture）。
public enum DemoSeed {
    public static func entries(
        now: Date = Date(),
        calendar: Calendar = YiceCalendar.calendar
    ) -> [Entry] {
        let today = DayKey(date: now, calendar: calendar)
        let day0 = today.date(calendar: calendar)
        let day1 = today.adding(days: 1, calendar: calendar).date(calendar: calendar)
        let day2 = today.adding(days: 2, calendar: calendar).date(calendar: calendar)
        let yesterday = today.adding(days: -1, calendar: calendar).date(calendar: calendar)

        func at(_ day: Date, hour: Int, minute: Int = 0) -> Date {
            calendar.date(bySettingHour: hour, minute: minute, second: 0, of: day) ?? day
        }

        var result: [Entry] = []

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-todo-1"),
            kind: .todo,
            source: .yice,
            sourceID: "demo-todo-1",
            title: "确认一册 v0.4 接口边界",
            snippet: "今天到期",
            timelineDate: day0,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-7200),
            updatedAt: now.addingTimeInterval(-3600),
            tags: ["工作"],
            listName: "工作",
            payload: .todo(TodoPayload(listID: "list-work", listName: "工作", dueDate: day0, notes: "一册自有同步契约")),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-todo-2"),
            kind: .todo,
            source: .yice,
            sourceID: "demo-todo-2",
            title: "整理本周账目",
            snippet: "已逾期",
            timelineDate: yesterday,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-86400),
            updatedAt: now.addingTimeInterval(-86400),
            isImportant: true,
            tags: ["生活"],
            listName: "生活",
            payload: .todo(TodoPayload(listID: "list-life", listName: "生活", dueDate: yesterday)),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-event-1"),
            kind: .event,
            source: .yice,
            sourceID: "demo-event-1",
            title: "设计评审：统一投影",
            snippet: "日程",
            timelineDate: at(day0, hour: 14),
            endDate: at(day0, hour: 15),
            isAllDay: false,
            createdAt: now.addingTimeInterval(-3600),
            updatedAt: now.addingTimeInterval(-3600),
            tags: ["工作"],
            payload: .event(EventPayload(
                start: at(day0, hour: 14),
                end: at(day0, hour: 15),
                isAllDay: false,
                location: "线上会议",
                notes: "对齐详情 section 注册表"
            )),
            syncState: .local
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-memo-1"),
            kind: .memo,
            source: .yice,
            sourceID: "demo-memo-1",
            title: "一册设计笔记",
            snippet: "统一的不是页面，而是投影与动作。",
            timelineDate: yesterday,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-90000),
            updatedAt: now.addingTimeInterval(-90000),
            tags: ["工作", "设计"],
            payload: .memo(MemoPayload(
                body: "统一的不是页面，而是投影与动作。\n\n待办、备忘、日程、账目、订阅先归一到 Entry，再由 Projection 生成今日、时间轴、日历与账本。",
                format: .markdown,
                isDiary: false
            )),
            syncState: .local
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-memo-2"),
            kind: .memo,
            source: .yice,
            sourceID: "demo-memo-2",
            title: "今日随记",
            snippet: "天气晴，适合把同步队列清干净。",
            timelineDate: day0,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-1800),
            updatedAt: now.addingTimeInterval(-1800),
            payload: .memo(MemoPayload(body: "天气晴，适合把同步队列清干净。", format: .plain, isDiary: true)),
            syncState: .local
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-tx-1"),
            kind: .ledger,
            source: .yice,
            sourceID: "demo-tx-1",
            title: "午饭",
            snippet: "餐饮",
            timelineDate: day0,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-5400),
            updatedAt: now.addingTimeInterval(-5400),
            tags: ["生活"],
            payload: .ledger(LedgerPayload(
                kind: .expense,
                amountMinor: 3_500,
                currencyCode: "CNY",
                accountID: "acc-default",
                accountName: "默认账户",
                categoryID: "cat-food",
                categoryName: "餐饮",
                payee: "公司楼下",
                note: "午饭",
                status: .posted,
                occurredOn: day0,
                remoteVersion: 1
            )),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-tx-2"),
            kind: .ledger,
            source: .yice,
            sourceID: "demo-tx-2",
            title: "交通",
            snippet: "交通",
            timelineDate: yesterday,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-100000),
            updatedAt: now.addingTimeInterval(-100000),
            payload: .ledger(LedgerPayload(
                kind: .expense,
                amountMinor: 1_200,
                currencyCode: "CNY",
                accountID: "acc-default",
                accountName: "默认账户",
                categoryID: "cat-transit",
                categoryName: "交通",
                payee: "地铁",
                status: .posted,
                occurredOn: yesterday,
                remoteVersion: 1
            )),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-tx-3"),
            kind: .ledger,
            source: .yice,
            sourceID: "demo-tx-3",
            title: "工资",
            snippet: "收入",
            timelineDate: yesterday,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-120000),
            updatedAt: now.addingTimeInterval(-120000),
            payload: .ledger(LedgerPayload(
                kind: .income,
                amountMinor: 2_500_000,
                currencyCode: "CNY",
                accountID: "acc-default",
                accountName: "默认账户",
                categoryID: "cat-salary",
                categoryName: "工资",
                payee: "公司",
                status: .posted,
                occurredOn: yesterday,
                remoteVersion: 1
            )),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-sub-1"),
            kind: .subscription,
            source: .yice,
            sourceID: "demo-sub-1",
            title: "云同步会员",
            snippet: "每月",
            timelineDate: day2,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-200000),
            updatedAt: now.addingTimeInterval(-200000),
            payload: .subscription(SubscriptionPayload(
                vendor: "Acme Cloud",
                amountMinor: 2_800,
                currencyCode: "CNY",
                cycle: .month,
                cycleInterval: 1,
                nextDueDate: day2,
                autoRenew: true,
                status: .active,
                categoryName: "订阅",
                url: "https://example.com",
                remoteVersion: 1
            )),
            syncState: .synced
        ))

        result.append(Entry(
            id: Entry.makeID(service: .yice, rawID: "demo-sub-2"),
            kind: .subscription,
            source: .yice,
            sourceID: "demo-sub-2",
            title: "笔记应用",
            snippet: "每年",
            timelineDate: day1,
            isAllDay: true,
            createdAt: now.addingTimeInterval(-260000),
            updatedAt: now.addingTimeInterval(-260000),
            payload: .subscription(SubscriptionPayload(
                vendor: "Notes Inc.",
                amountMinor: 19_800,
                currencyCode: "CNY",
                cycle: .year,
                cycleInterval: 1,
                nextDueDate: day1,
                autoRenew: false,
                status: .active,
                categoryName: "订阅",
                remoteVersion: 1
            )),
            syncState: .synced
        ))

        return result
    }
}
