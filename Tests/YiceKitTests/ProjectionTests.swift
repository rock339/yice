import XCTest
import Foundation
import YiceDomain
import YiceProjection

final class ProjectionTests: XCTestCase {
    private var calendar: Calendar!
    private var now: Date!

    override func setUp() {
        super.setUp()
        var cal = Calendar(identifier: .gregorian)
        cal.locale = Locale(identifier: "zh_Hans_CN")
        cal.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        cal.firstWeekday = 2
        calendar = cal
        now = cal.date(from: DateComponents(year: 2026, month: 12, day: 17, hour: 10, minute: 0))!
    }

    private func date(_ y: Int, _ m: Int, _ d: Int, _ h: Int = 9, _ min: Int = 0) -> Date {
        calendar.date(from: DateComponents(year: y, month: m, day: d, hour: h, minute: min))!
    }

    private func fixture() -> [Entry] {
        [
            Entry(
                id: "yice:overdue", kind: .todo, source: .yice, sourceID: "overdue",
                title: "逾期任务", timelineDate: date(2026, 12, 16), isAllDay: true,
                isImportant: true, tags: ["工作"],
                payload: .todo(TodoPayload(dueDate: date(2026, 12, 16)))
            ),
            Entry(
                id: "yice:today", kind: .todo, source: .yice, sourceID: "today",
                title: "今日任务", timelineDate: date(2026, 12, 17), isAllDay: true,
                payload: .todo(TodoPayload(dueDate: date(2026, 12, 17)))
            ),
            Entry(
                id: "yice:done", kind: .todo, source: .yice, sourceID: "done",
                title: "已完成", timelineDate: date(2026, 12, 17), isAllDay: true,
                isCompleted: true,
                payload: .todo(TodoPayload(dueDate: date(2026, 12, 17)))
            ),
            Entry(
                id: "yice:event", kind: .event, source: .yice, sourceID: "event",
                title: "评审", timelineDate: date(2026, 12, 17, 14), endDate: date(2026, 12, 17, 15),
                payload: .event(EventPayload(start: date(2026, 12, 17, 14), end: date(2026, 12, 17, 15)))
            ),
            Entry(
                id: "yice:memo", kind: .memo, source: .yice, sourceID: "memo",
                title: "设计笔记", timelineDate: date(2026, 12, 17), isAllDay: true,
                tags: ["工作", "设计"],
                payload: .memo(MemoPayload(body: "统一投影与动作。"))
            ),
            Entry(
                id: "yice:tx1", kind: .ledger, source: .yice, sourceID: "tx1",
                title: "午饭", timelineDate: date(2026, 12, 17), isAllDay: true,
                payload: .ledger(LedgerPayload(
                    kind: .expense, amountMinor: 3_500, currencyCode: "CNY",
                    categoryID: "food", categoryName: "餐饮", payee: "午饭",
                    occurredOn: date(2026, 12, 17)
                ))
            ),
            Entry(
                id: "yice:tx2", kind: .ledger, source: .yice, sourceID: "tx2",
                title: "交通", timelineDate: date(2026, 12, 16), isAllDay: true,
                payload: .ledger(LedgerPayload(
                    kind: .expense, amountMinor: 1_500, currencyCode: "CNY",
                    categoryID: "transit", categoryName: "交通", payee: "地铁",
                    occurredOn: date(2026, 12, 16)
                ))
            ),
            Entry(
                id: "yice:tx3", kind: .ledger, source: .yice, sourceID: "tx3",
                title: "工资", timelineDate: date(2026, 12, 16), isAllDay: true,
                payload: .ledger(LedgerPayload(
                    kind: .income, amountMinor: 2_000_000, currencyCode: "CNY",
                    categoryID: "salary", categoryName: "工资", payee: "公司",
                    occurredOn: date(2026, 12, 16)
                ))
            ),
            Entry(
                id: "yice:sub1", kind: .subscription, source: .yice, sourceID: "sub1",
                title: "云会员", timelineDate: date(2026, 12, 20), isAllDay: true,
                payload: .subscription(SubscriptionPayload(
                    amountMinor: 2_800, currencyCode: "CNY", cycle: .month,
                    nextDueDate: date(2026, 12, 20), status: .active
                ))
            ),
        ]
    }

    func testTodayProjection() {
        let projected = TimelineProjection.today(entries: fixture(), now: now, calendar: calendar)
        XCTAssertEqual(projected.date, DayKey(year: 2026, month: 12, day: 17))
        XCTAssertEqual(projected.overdueTodos.map { $0.sourceID }, ["overdue"])
        XCTAssertEqual(projected.todayTodos.map { $0.sourceID }, ["today"])
        XCTAssertEqual(projected.todayEvents.map { $0.sourceID }, ["event"])
        XCTAssertEqual(projected.upcomingSubscriptions.map { $0.sourceID }, ["sub1"])
        XCTAssertEqual(Set(projected.todayRecords.map { $0.sourceID }), Set(["memo", "tx1"]))
    }

    func testRecordsFlowGroupsByDayAndHidesCompleted() {
        let groups = TimelineProjection.recordsFlow(entries: fixture(), calendar: calendar, now: now)
        XCTAssertEqual(groups.first?.day, DayKey(year: 2026, month: 12, day: 17))
        let todayIDs = groups.first?.entries.map { $0.sourceID } ?? []
        XCTAssertFalse(todayIDs.contains("done"))
        XCTAssertTrue(todayIDs.contains("today"))
    }

    func testRecordsFlowFiltersKinds() {
        let groups = TimelineProjection.recordsFlow(entries: fixture(), kinds: [.ledger], calendar: calendar, now: now)
        let ids = groups.flatMap { $0.entries.map { $0.sourceID } }
        XCTAssertEqual(Set(ids), Set(["tx1", "tx2", "tx3"]))
    }

    func testSmartLists() {
        let overdue = TimelineProjection.smartList(.overdue, entries: fixture(), now: now, calendar: calendar)
        XCTAssertEqual(overdue.map { $0.sourceID }, ["overdue"])
        let important = TimelineProjection.smartList(.important, entries: fixture(), now: now, calendar: calendar)
        XCTAssertEqual(important.map { $0.sourceID }, ["overdue"])
        let completed = TimelineProjection.smartList(.completed, entries: fixture(), now: now, calendar: calendar)
        XCTAssertEqual(completed.map { $0.sourceID }, ["done"])
    }

    func testCalendarMonthGridAndLayers() {
        let all = CalendarProjection.month(MonthKey(year: 2026, month: 12), entries: fixture(), now: now, calendar: calendar)
        XCTAssertEqual(all.weekdaySymbols.first, "一")
        // 2026-12-01 是周二，周一为第一列 → 前面 1 个占位日
        XCTAssertEqual(all.cells.first?.day, DayKey(year: 2026, month: 11, day: 30))
        XCTAssertEqual(all.cells.count % 7, 0)
        let day17 = all.cell(for: DayKey(year: 2026, month: 12, day: 17))
        XCTAssertEqual(Set(day17?.entries.map { $0.kind } ?? []), Set([.todo, .event, .memo, .ledger]))

        let noLedger = CalendarProjection.month(
            MonthKey(year: 2026, month: 12), entries: fixture(),
            layers: CalendarLayers(ledger: false), now: now, calendar: calendar
        )
        let day17Filtered = noLedger.cell(for: DayKey(year: 2026, month: 12, day: 17))
        XCTAssertFalse(day17Filtered?.entries.contains { $0.kind == .ledger } ?? true)
        XCTAssertTrue(day17Filtered?.entries.contains { $0.kind == .memo } ?? false)
    }

    func testLedgerSummaryAndStats() {
        let month = MonthKey(year: 2026, month: 12)
        let summary = LedgerProjection.monthSummary(entries: fixture(), month: month, calendar: calendar)
        XCTAssertEqual(summary.incomeMinor, 2_000_000)
        XCTAssertEqual(summary.expenseMinor, 5_000)
        XCTAssertEqual(summary.netMinor, 1_995_000)
        XCTAssertEqual(summary.transactionCount, 3)

        let stats = LedgerProjection.categoryStats(entries: fixture(), month: month, kind: .expense, calendar: calendar)
        XCTAssertEqual(stats.map { $0.name }, ["餐饮", "交通"])
        XCTAssertEqual(stats.first?.amountMinor, 3_500)
        XCTAssertEqual(stats.first?.share ?? 0, 0.7, accuracy: 0.0001)
    }

    func testUpcomingSubscriptions() {
        let upcoming = LedgerProjection.upcomingSubscriptions(entries: fixture(), now: now, withinDays: 30, calendar: calendar)
        XCTAssertEqual(upcoming.map { $0.entry.sourceID }, ["sub1"])
        XCTAssertEqual(upcoming.first?.daysUntil, 3)
        XCTAssertEqual(upcoming.first?.monthlyEquivalentMinor, 2_800)
    }

    func testSearchHighlightsAndFilters() {
        let results = SearchProjection.search(entries: fixture(), filter: SearchFilter(query: "设计"))
        XCTAssertEqual(results.map { $0.entry.sourceID }, ["memo"])
        let segments = results.first?.titleSegments ?? []
        XCTAssertTrue(segments.contains { $0.isHighlighted && $0.text == "设计" })
        XCTAssertEqual(segments.map { $0.text }.joined(), "设计笔记")

        let ledgerResults = SearchProjection.search(entries: fixture(), filter: SearchFilter(query: "午饭", kinds: [.ledger]))
        XCTAssertEqual(ledgerResults.map { $0.entry.sourceID }, ["tx1"])

        let tagResults = SearchProjection.search(entries: fixture(), filter: SearchFilter(tags: ["设计"]))
        XCTAssertEqual(tagResults.map { $0.entry.sourceID }, ["memo"])
    }

    func testSearchHighlightMultipleTermsAndMerge() {
        let segments = SearchProjection.highlight(text: "统一投影与统一动作", terms: ["统一", "投影"])
        XCTAssertEqual(segments.map { $0.text }.joined(), "统一投影与统一动作")
        XCTAssertTrue(segments.contains { $0.isHighlighted && $0.text == "统一" })
        XCTAssertTrue(segments.contains { $0.isHighlighted && $0.text == "投影" })
    }
}
