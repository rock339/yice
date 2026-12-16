#if os(iOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// iOS「账本」Tab：本月概览 + 流水 + 统计 + 订阅入口。
public struct LedgerView: View {
    @ObservedObject public var model: AppModel
    public var onAvatarTap: () -> Void
    @State private var route: IOSEntryRoute?
    @State private var showSearch = false

    public init(model: AppModel, onAvatarTap: @escaping () -> Void) {
        self.model = model
        self.onAvatarTap = onAvatarTap
    }

    public var body: some View {
        LedgerContent(
            model: model,
            showsPageTitle: false,
            onSelectEntry: { entry in
                route = IOSEntryRoute(id: entry.id)
            }
        )
        .navigationTitle("账本")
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
                NavigationLink {
                    SubscriptionsListView(model: model)
                } label: {
                    Label("订阅", systemImage: "arrow.triangle.2.circlepath")
                        .frame(minWidth: DS.Hit.min, minHeight: DS.Hit.min)
                }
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
}

/// 订阅入口列表：全部订阅，按到期排序。
struct SubscriptionsListView: View {
    @ObservedObject var model: AppModel
    @State private var route: IOSEntryRoute?

    private var groups: [FlowGroup] {
        let entries = LedgerProjection.allSubscriptions(entries: model.entries)
        return TimelineProjection.groupedByDay(entries: entries, calendar: model.calendar)
    }

    var body: some View {
        FlowListView(
            groups: groups,
            emptySymbol: "arrow.triangle.2.circlepath",
            emptyTitle: "还没有订阅",
            emptyMessage: "订阅及条款版本通过 /api/v1/sync/push 同步；服务端仍在开发中。",
            onSelect: { entry in route = IOSEntryRoute(id: entry.id) }
        )
        .navigationTitle("订阅")
        .navigationDestination(item: $route) { item in
            EntryDetailContainer(entryID: item.id, model: model, onDeleted: { route = nil })
        }
    }
}
#endif
