#if os(iOS)
import SwiftUI
import Foundation
import YiceDomain

/// iOS「日历」Tab：月视图 + 图层开关（待办/日程/备忘/账目/订阅）。
public struct CalendarView: View {
    @ObservedObject public var model: AppModel
    public var onAvatarTap: () -> Void
    @State private var route: IOSEntryRoute?
    @State private var showSearch = false

    public init(model: AppModel, onAvatarTap: @escaping () -> Void) {
        self.model = model
        self.onAvatarTap = onAvatarTap
    }

    public var body: some View {
        CalendarContent(
            model: model,
            showsMonthTitle: true,
            onSelectEntry: { entry in
                route = IOSEntryRoute(id: entry.id)
            }
        )
        .navigationTitle("日历")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                AvatarButton(action: onAvatarTap)
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    showSearch = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .accessibilityLabel("全局搜索")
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
#endif
