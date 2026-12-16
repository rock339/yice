import XCTest
import YiceDomain

final class QuickInputParserTests: XCTestCase {
    private var calendar: Calendar!
    private var reference: Date!

    override func setUp() {
        super.setUp()
        var cal = Calendar(identifier: .gregorian)
        cal.locale = Locale(identifier: "zh_Hans_CN")
        cal.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        cal.firstWeekday = 2
        calendar = cal
        // 2026-12-17 10:00（周四）
        var components = DateComponents()
        components.year = 2026
        components.month = 12
        components.day = 17
        components.hour = 10
        components.minute = 0
        reference = cal.date(from: components)!
    }

    private func parse(_ text: String) -> ParsedQuickInput {
        QuickInputParser.parse(text, reference: reference, calendar: calendar)
    }

    private func date(year: Int, month: Int, day: Int, hour: Int, minute: Int) -> Date {
        var components = DateComponents()
        components.year = year
        components.month = month
        components.day = day
        components.hour = hour
        components.minute = minute
        return calendar.date(from: components)!
    }

    func testEmptyInput() {
        let result = parse("   ")
        XCTAssertEqual(result.kind, .todo)
        XCTAssertEqual(result.title, "")
        XCTAssertNil(result.date)
    }

    func testTodoWithRelativeDateAndTimeAndTag() {
        let result = parse("明天下午3点 开会 #工作")
        XCTAssertEqual(result.kind, .todo)
        XCTAssertEqual(result.title, "开会")
        XCTAssertEqual(result.tags, ["工作"])
        XCTAssertTrue(result.hasTime)
        XCTAssertFalse(result.isAllDay)
        // 2026-12-18 15:00
        XCTAssertEqual(result.date, date(year: 2026, month: 12, day: 18, hour: 15, minute: 0))
        XCTAssertEqual(result.typeLabel, "待办")
    }

    func testEventWithTimeRange() {
        let result = parse("日程 明天 14:00-15:30 设计评审")
        XCTAssertEqual(result.kind, .event)
        XCTAssertEqual(result.title, "设计评审")
        XCTAssertEqual(result.date, date(year: 2026, month: 12, day: 18, hour: 14, minute: 0))
        XCTAssertEqual(result.endDate, date(year: 2026, month: 12, day: 18, hour: 15, minute: 30))
        XCTAssertTrue(result.hasTime)
        XCTAssertEqual(result.typeLabel, "日程")
    }

    func testLedgerExpenseWithCurrency() {
        let result = parse("午饭 35元 #生活")
        XCTAssertEqual(result.kind, .ledger)
        XCTAssertEqual(result.title, "午饭")
        XCTAssertEqual(result.amountMinor, 3_500)
        XCTAssertEqual(result.transactionKind, .expense)
        XCTAssertEqual(result.tags, ["生活"])
        XCTAssertEqual(result.currencyCode, "CNY")
    }

    func testLedgerIncomePrefixBareNumber() {
        let result = parse("收入 工资 25000")
        XCTAssertEqual(result.kind, .ledger)
        XCTAssertEqual(result.amountMinor, 2_500_000)
        XCTAssertEqual(result.transactionKind, .income)
        XCTAssertEqual(result.title, "工资")
    }

    func testSubscriptionWithCycle() {
        let result = parse("订阅 云会员 28元 每月")
        XCTAssertEqual(result.kind, .subscription)
        XCTAssertEqual(result.title, "云会员")
        XCTAssertEqual(result.amountMinor, 2_800)
        XCTAssertEqual(result.billingCycle, .month)
    }

    func testNextWeekday() {
        // 参考日为周四（2026-12-17），下周三应为 2026-12-23
        let result = parse("下周三 交报告")
        XCTAssertEqual(result.title, "交报告")
        let day = DayKey(date: result.date!, calendar: calendar)
        XCTAssertEqual(day, DayKey(year: 2026, month: 12, day: 23))
    }

    func testExplicitMonthDay() {
        let result = parse("12月25日 买礼物")
        XCTAssertEqual(result.kind, .todo)
        XCTAssertEqual(result.title, "买礼物")
        XCTAssertTrue(result.isAllDay)
        XCTAssertEqual(DayKey(date: result.date!, calendar: calendar), DayKey(year: 2026, month: 12, day: 25))
    }

    func testPastExplicitMonthDayRollsToNextYear() {
        let result = parse("1月5日 续签")
        XCTAssertEqual(DayKey(date: result.date!, calendar: calendar), DayKey(year: 2027, month: 1, day: 5))
    }

    func testDaysOffset() {
        let result = parse("3天后 回访客户")
        XCTAssertEqual(DayKey(date: result.date!, calendar: calendar), DayKey(year: 2026, month: 12, day: 20))
    }

    func testEveningPeriodConversion() {
        let result = parse("明天晚上8点半 跑步")
        XCTAssertEqual(result.date, date(year: 2026, month: 12, day: 18, hour: 20, minute: 30))
        XCTAssertEqual(result.title, "跑步")
    }

    func testEventWithoutExplicitTimeDefaultsOneHour() {
        let parsed = QuickInputParser.parse("日程 明天 14:00 站立会", reference: reference, calendar: calendar)
        XCTAssertEqual(parsed.kind, .event)
        XCTAssertEqual(parsed.date, date(year: 2026, month: 12, day: 18, hour: 14, minute: 0))
        XCTAssertEqual(parsed.endDate, date(year: 2026, month: 12, day: 18, hour: 15, minute: 0))
    }

    func testMakeEntryRoutesFields() {
        let parsed = parse("记账 午饭 35元 明天")
        let entry = parsed.makeEntry(source: .yice, now: reference, calendar: calendar)
        XCTAssertEqual(entry.kind, .ledger)
        XCTAssertEqual(entry.source, .yice)
        guard case .ledger(let payload) = entry.payload else {
            return XCTFail("应为账目载荷")
        }
        XCTAssertEqual(payload.amountMinor, 3_500)
        XCTAssertEqual(payload.kind, .expense)
        XCTAssertEqual(DayKey(date: payload.occurredOn, calendar: calendar), DayKey(year: 2026, month: 12, day: 18))
    }

    func testMoneyFormattingAndParsing() {
        XCTAssertEqual(MoneyText.format(minor: 123_456, currencyCode: "CNY"), "¥1,234.56")
        XCTAssertEqual(MoneyText.format(minor: -3_500, currencyCode: "CNY"), "-¥35")
        XCTAssertEqual(MoneyText.parseMinor(from: "35元"), 3_500)
        XCTAssertEqual(MoneyText.parseMinor(from: "1,234.56"), 123_456)
        XCTAssertNil(MoneyText.parseMinor(from: "abc"))
    }
}
