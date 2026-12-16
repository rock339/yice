import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// 日历页内容：月份切换 + 图层开关 + 月网格 + 选中日条目。
/// iOS 日历 Tab、macOS 日历独立窗口共用。
public struct CalendarContent: View {
    @ObservedObject public var model: AppModel
    public var onSelectEntry: (Entry) -> Void
    public var showsMonthTitle: Bool

    @State private var month: MonthKey
    @State private var layers: CalendarLayers = .all
    @State private var selectedDay: DayKey

    public init(
        model: AppModel,
        showsMonthTitle: Bool = true,
        onSelectEntry: @escaping (Entry) -> Void
    ) {
        self.model = model
        self.showsMonthTitle = showsMonthTitle
        self.onSelectEntry = onSelectEntry
        let now = Date()
        let calendar = model.calendar
        _month = State(initialValue: MonthKey(date: now, calendar: calendar))
        _selectedDay = State(initialValue: DayKey(date: now, calendar: calendar))
    }

    private var projection: CalendarMonth {
        CalendarProjection.month(month, entries: model.entries, layers: layers, calendar: model.calendar)
    }

    private var dayEntries: [Entry] {
        CalendarProjection.entries(on: selectedDay, entries: model.entries, layers: layers, calendar: model.calendar)
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DS.Space.s3) {
                monthBar
                layerBar
                CalendarMonthGridView(
                    projection: projection,
                    selectedDay: selectedDay,
                    onSelectDay: { day in
                        selectedDay = day
                    }
                )
                dayPanel
            }
            .padding(DS.Layout.pagePadding)
            .padding(.bottom, DS.Space.s8)
        }
        .background(DS.ColorToken.bgBase)
    }

    private var monthBar: some View {
        HStack(spacing: DS.Space.s2) {
            if showsMonthTitle {
                Text(DateText.monthTitle(month))
                    .font(DS.Font.title)
                    .foregroundStyle(DS.ColorToken.textPrimary)
            }
            Spacer(minLength: 0)
            Button {
                month = month.adding(months: -1)
            } label: {
                Image(systemName: "chevron.left")
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
            }
            .buttonStyle(.plain)
            .foregroundStyle(DS.ColorToken.textPrimary)
            .accessibilityLabel("上个月")
            Button("本月") {
                let now = Date()
                month = MonthKey(date: now, calendar: model.calendar)
                selectedDay = DayKey(date: now, calendar: model.calendar)
            }
            .font(DS.Font.bodyMedium)
            .foregroundStyle(DS.ColorToken.accent)
            .frame(minHeight: DS.Hit.min)
            Button {
                month = month.adding(months: 1)
            } label: {
                Image(systemName: "chevron.right")
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
            }
            .buttonStyle(.plain)
            .foregroundStyle(DS.ColorToken.textPrimary)
            .accessibilityLabel("下个月")
        }
    }

    private var layerBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: DS.Space.s2) {
                Text("图层")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                ForEach(CalendarLayer.allCases, id: \.self) { layer in
                    let isOn = layers.isEnabled(layer)
                    Button {
                        layers.set(layer, enabled: !isOn)
                    } label: {
                        HStack(spacing: 5) {
                            Circle()
                                .fill(isOn ? DS.ColorToken.layer(layer) : DS.ColorToken.borderStrong)
                                .frame(width: 8, height: 8)
                            Text(layer.displayName)
                                .font(DS.Font.caption)
                                .foregroundStyle(isOn ? DS.ColorToken.textPrimary : DS.ColorToken.textMuted)
                        }
                        .padding(.horizontal, DS.Space.s3)
                        .frame(minHeight: DS.Hit.min)
                        .background(isOn ? DS.ColorToken.surface : DS.ColorToken.surfaceSubtle)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous)
                                .stroke(isOn ? DS.ColorToken.layer(layer) : DS.ColorToken.border, lineWidth: DS.Layout.hairline)
                        )
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(layer.displayName)图层\(isOn ? "已开启" : "已关闭")")
                }
            }
        }
    }

    private var dayPanel: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            HStack(alignment: .firstTextBaseline) {
                Text("\(selectedDay.month)月\(selectedDay.day)日")
                    .font(DS.Font.subtitle)
                    .foregroundStyle(DS.ColorToken.textPrimary)
                Text(DateText.weekdayName(selectedDay.date(calendar: model.calendar), calendar: model.calendar))
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                Spacer()
                Text("\(dayEntries.count) 条")
                    .font(DS.Font.number(12))
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
            if dayEntries.isEmpty {
                EmptyStateView(symbol: "calendar", title: "这一天没有安排", message: layers == .all ? "可切换图层或点击其他日期。" : "当前隐藏了部分图层。")
            } else {
                FlowGroupCard(
                    group: FlowGroup(id: selectedDay.isoString, day: selectedDay, title: "", entries: dayEntries),
                    onSelect: onSelectEntry,
                    onToggleComplete: { entry in
                        Task { await model.toggleTodo(id: entry.id) }
                    }
                )
            }
        }
    }
}

/// 月网格（周一为第一列）。每格用纯色圆点表示图层占用，不画渐变。
public struct CalendarMonthGridView: View {
    public let projection: CalendarMonth
    public let selectedDay: DayKey
    public let onSelectDay: (DayKey) -> Void

    public init(projection: CalendarMonth, selectedDay: DayKey, onSelectDay: @escaping (DayKey) -> Void) {
        self.projection = projection
        self.selectedDay = selectedDay
        self.onSelectDay = onSelectDay
    }

    private let columns = Array(repeating: GridItem(.flexible(), spacing: 2), count: 7)

    public var body: some View {
        VStack(spacing: DS.Space.s1) {
            LazyVGrid(columns: columns, spacing: 2) {
                ForEach(projection.weekdaySymbols, id: \.self) { symbol in
                    Text(symbol)
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.textMuted)
                        .frame(maxWidth: .infinity, minHeight: 24)
                }
                ForEach(projection.cells) { cell in
                    CalendarDayCell(
                        cell: cell,
                        isSelected: cell.day == selectedDay,
                        onTap: { onSelectDay(cell.day) }
                    )
                }
            }
        }
        .padding(DS.Space.s2)
        .background(DS.ColorToken.surface)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous)
                .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
        )
    }
}

public struct CalendarDayCell: View {
    public let cell: CalendarCell
    public let isSelected: Bool
    public let onTap: () -> Void

    public init(cell: CalendarCell, isSelected: Bool, onTap: @escaping () -> Void) {
        self.cell = cell
        self.isSelected = isSelected
        self.onTap = onTap
    }

    public var body: some View {
        Button(action: onTap) {
            VStack(spacing: 3) {
                Text("\(cell.day.day)")
                    .font(DS.Font.number(13, weight: cell.isToday ? .bold : .regular))
                    .foregroundStyle(textColor)
                    .frame(width: 26, height: 22)
                    .background(cell.isToday ? DS.ColorToken.accentSoft : Color.clear)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
                HStack(spacing: 2) {
                    ForEach(CalendarLayer.allCases, id: \.self) { layer in
                        if (cell.countByLayer[layer] ?? 0) > 0 {
                            Circle()
                                .fill(DS.ColorToken.layer(layer))
                                .frame(width: 5, height: 5)
                        }
                    }
                }
                .frame(height: 6)
            }
            .frame(maxWidth: .infinity, minHeight: DS.Hit.min)
            .background(isSelected ? DS.ColorToken.accentSoft : Color.clear)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                    .stroke(isSelected ? DS.ColorToken.accent : Color.clear, lineWidth: DS.Layout.hairline)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(cell.day.month)月\(cell.day.day)日，\(cell.entries.count) 条")
    }

    private var textColor: Color {
        if cell.isToday { return DS.ColorToken.accentHover }
        if !cell.isInMonth { return DS.ColorToken.textMuted.opacity(0.5) }
        return DS.ColorToken.textPrimary
    }
}
