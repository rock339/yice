#if os(iOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// iOS「今日」Tab：顶部固定快速输入条（实时类型标签），下方为今日投影分组。
public struct TodayView: View {
    @ObservedObject public var model: AppModel
    public var onAvatarTap: () -> Void

    @State private var quickText = ""
    @State private var route: IOSEntryRoute?
    @State private var showSearch = false

    public init(model: AppModel, onAvatarTap: @escaping () -> Void) {
        self.model = model
        self.onAvatarTap = onAvatarTap
    }

    private var projection: TodayProjection {
        TimelineProjection.today(entries: model.entries, calendar: model.calendar)
    }

    private var todayLabel: String {
        let now = Date()
        let day = DayKey(date: now, calendar: model.calendar)
        return "\(day.month)月\(day.day)日 · \(DateText.weekdayName(now, calendar: model.calendar))"
    }

    public var body: some View {
        VStack(spacing: 0) {
            QuickInputBar(model: model, text: $quickText, autoFocus: false)
            ScrollView {
                VStack(alignment: .leading, spacing: DS.Space.s4) {
                    Text(todayLabel)
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.textSecondary)
                        .padding(.horizontal, DS.Layout.pagePadding)
                        .padding(.top, DS.Space.s2)

                    let data = projection
                    if data.isEmpty {
                        YiceCard {
                            EmptyStateView(
                                symbol: "sun.max",
                                title: "今天还没有安排",
                                message: "在上方快速输入「明天下午3点 开会」或「午饭 35元」试试。"
                            )
                        }
                        .padding(.horizontal, DS.Layout.pagePadding)
                    } else {
                        todayContent(data)
                    }
                }
                .padding(.bottom, DS.Space.s10)
            }
            .background(DS.ColorToken.bgBase)
        }
        .background(DS.ColorToken.bgBase)
        .navigationTitle("今日")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                AvatarButton(action: onAvatarTap)
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button {
                    showSearch = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .accessibilityLabel("全局搜索")
                Button {
                    Task { await model.syncNow() }
                } label: {
                    Image(systemName: model.isSyncing ? "arrow.triangle.2.circlepath" : "arrow.clockwise")
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .disabled(model.isSyncing)
                .accessibilityLabel("同步")
            }
        }
        .navigationDestination(item: $route) { item in
            EntryDetailContainer(entryID: item.id, model: model, onDeleted: { route = nil })
        }
        .sheet(isPresented: $showSearch) {
            SearchSheetContainer(
                model: model,
                onSelect: { entry in
                    showSearch = false
                    route = IOSEntryRoute(id: entry.id)
                },
                onClose: { showSearch = false }
            )
        }
    }

    @ViewBuilder
    private func todayContent(_ data: TodayProjection) -> some View {
        if !data.overdueTodos.isEmpty {
            todaySection(title: "逾期", entries: data.overdueTodos, accent: DS.ColorToken.danger)
        }
        if !data.todayTodos.isEmpty {
            todaySection(title: "今日待办", entries: data.todayTodos)
        }
        if !data.todayEvents.isEmpty {
            todaySection(title: "今日日程", entries: data.todayEvents)
        }
        if !data.upcomingSubscriptions.isEmpty {
            todaySection(title: "订阅到期", entries: data.upcomingSubscriptions)
        }
        if !data.todayRecords.isEmpty {
            todaySection(title: "今日记录", entries: data.todayRecords)
        }
    }

    private func todaySection(title: String, entries: [Entry], accent: Color = DS.ColorToken.textPrimary) -> some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            HStack(spacing: DS.Space.s2) {
                Text(title)
                    .font(DS.Font.subtitle)
                    .foregroundStyle(accent)
                Text("\(entries.count)")
                    .font(DS.Font.number(12))
                    .foregroundStyle(DS.ColorToken.textSecondary)
                Spacer()
            }
            .padding(.horizontal, DS.Layout.pagePadding)
            FlowGroupCard(
                group: FlowGroup(id: title, day: nil, title: title, entries: entries),
                onSelect: { entry in route = IOSEntryRoute(id: entry.id) },
                onToggleComplete: { entry in
                    Task { await model.toggleTodo(id: entry.id) }
                }
            )
            .padding(.horizontal, DS.Layout.pagePadding)
        }
    }
}
#endif
