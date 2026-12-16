#if os(iOS)
import SwiftUI
import Foundation
import YiceDomain
import YiceProjection

/// iOS 主壳：四个 Tab（今日 / 记录 / 日历 / 账本）+ 顶部头像进入通讯录、设置、搜索。
public struct IOSRootView: View {
    @ObservedObject public var model: AppModel
    @State private var selectedTab: IOSTab = .today
    @State private var showAccountHub = false

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        ZStack(alignment: .bottom) {
            TabView(selection: $selectedTab) {
                NavigationStack {
                    TodayView(model: model, onAvatarTap: { showAccountHub = true })
                }
                .tabItem {
                    Label("今日", systemImage: "sun.max")
                }
                .tag(IOSTab.today)

                NavigationStack {
                    RecordsView(model: model, onAvatarTap: { showAccountHub = true })
                }
                .tabItem {
                    Label("记录", systemImage: "list.bullet.rectangle")
                }
                .tag(IOSTab.records)

                NavigationStack {
                    CalendarView(model: model, onAvatarTap: { showAccountHub = true })
                }
                .tabItem {
                    Label("日历", systemImage: "calendar")
                }
                .tag(IOSTab.calendar)

                NavigationStack {
                    LedgerView(model: model, onAvatarTap: { showAccountHub = true })
                }
                .tabItem {
                    Label("账本", systemImage: "yensign.circle")
                }
                .tag(IOSTab.ledger)
            }
            .tint(DS.ColorToken.accent)

            if let undoLabel = model.undoLabel {
                UndoBannerView(
                    label: undoLabel,
                    onUndo: { Task { await model.undo() } },
                    onDismiss: { Task { await model.clearUndo() } }
                )
                .padding(.horizontal, DS.Layout.pagePadding)
                .padding(.bottom, 64)
                .transition(.opacity)
            }
        }
        .background(DS.ColorToken.bgBase)
        .sheet(isPresented: $showAccountHub) {
            AccountHubView(model: model)
        }
        .alert("提示", isPresented: alertBinding) {
            Button("好", role: .cancel) {
                model.clearAlert()
            }
        } message: {
            Text(model.alertMessage ?? "")
        }
        .task {
            await model.bootstrap()
        }
    }

    private var alertBinding: Binding<Bool> {
        Binding(
            get: { model.alertMessage != nil },
            set: { newValue in
                if !newValue { model.clearAlert() }
            }
        )
    }
}

public enum IOSTab: Hashable {
    case today
    case records
    case calendar
    case ledger
}

struct IOSEntryRoute: Hashable, Identifiable {
    let id: String
}

/// 顶部头像按钮：命中区 44pt。所有主 Tab 统一通过它进入通讯录、设置、搜索。
public struct AvatarButton: View {
    public let action: () -> Void

    public init(action: @escaping () -> Void) {
        self.action = action
    }

    public var body: some View {
        Button(action: action) {
            ZStack {
                Circle()
                    .fill(DS.ColorToken.accentSoft)
                Text("一")
                    .font(DS.Font.number(15, weight: .bold))
                    .foregroundStyle(DS.ColorToken.accentHover)
            }
            .frame(width: 32, height: 32)
            .frame(width: DS.Hit.min, height: DS.Hit.min)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("账户与设置")
    }
}

/// 头像菜单（文档 §9.1）：只放设置、导入导出、管理后台链接、关于，不预留通讯录。
public struct AccountHubView: View {
    @ObservedObject public var model: AppModel
    @Environment(\.dismiss) private var dismiss

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: DS.Space.s3) {
                        ZStack {
                            Circle().fill(DS.ColorToken.accentSoft)
                            Text("一")
                                .font(DS.Font.number(22, weight: .bold))
                                .foregroundStyle(DS.ColorToken.accentHover)
                        }
                        .frame(width: 52, height: 52)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("一册")
                                .font(DS.Font.subtitle)
                                .foregroundStyle(DS.ColorToken.textPrimary)
                            Text(connectionSummary)
                                .font(DS.Font.caption)
                                .foregroundStyle(DS.ColorToken.textSecondary)
                        }
                    }
                    .padding(.vertical, DS.Space.s1)
                }

                Section("入口") {
                    NavigationLink {
                        SettingsView(model: model)
                    } label: {
                        Label("设置", systemImage: "gearshape")
                            .frame(minHeight: DS.Hit.min)
                    }
                    NavigationLink {
                        ExportInfoView(model: model)
                    } label: {
                        Label("导入导出", systemImage: "square.and.arrow.up")
                            .frame(minHeight: DS.Hit.min)
                    }
                    if let adminURL = adminPanelURL {
                        Link(destination: adminURL) {
                            Label("管理后台", systemImage: "safari")
                                .frame(minHeight: DS.Hit.min)
                        }
                    } else {
                        Label("管理后台（配置服务器后可用）", systemImage: "safari")
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .frame(minHeight: DS.Hit.min)
                    }
                    NavigationLink {
                        AboutView()
                    } label: {
                        Label("关于", systemImage: "info.circle")
                            .frame(minHeight: DS.Hit.min)
                    }
                }

                Section("同步") {
                    Button {
                        Task { await model.syncNow() }
                    } label: {
                        HStack {
                            Label("立即同步", systemImage: "arrow.triangle.2.circlepath")
                            Spacer()
                            if model.isSyncing {
                                ProgressView()
                            }
                        }
                        .frame(minHeight: DS.Hit.min)
                    }
                    .disabled(model.isSyncing || !model.config.isConfigured)
                    if let report = model.syncReport {
                        SyncReportView(report: report)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("一册")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                        .frame(minHeight: DS.Hit.min)
                }
            }
        }
    }

    private var adminPanelURL: URL? {
        guard let base = model.config.serverURL else { return nil }
        return base.appendingPathComponent("admin")
    }

    private var connectionSummary: String {
        if model.config.isConfigured {
            return "已连接 " + (model.config.serverURL?.host ?? "一册服务器")
        }
        return "未配置服务器与会话，请在设置中填写"
    }
}

/// 导入导出说明（§11.2）：接口实现见 YiceAPIClient.export。
struct ExportInfoView: View {
    @ObservedObject var model: AppModel

    var body: some View {
        List {
            Section("导出格式") {
                Text("JSON：六类记录、类型字段、标签、清单、账户、分类、重复规则/例外、提醒定义；可选含已删除；不含密码、会话、token、SMTP/Bark 密钥和审计。")
                    .font(DS.Font.caption)
                Text("CSV：ledger_entries.csv / subscriptions.csv / todos.csv，UTF-8，RFC 4180，金额精确十进制，备注做公式注入转义。")
                    .font(DS.Font.caption)
                Text("iCalendar：仅日历导出，范围必填（默认当年，最大 2 年）；只导出不导入。")
                    .font(DS.Font.caption)
            }
            Section("接口") {
                Text("GET /api/v1/export/json\nGET /api/v1/export/ledger.csv\nGET /api/v1/export/subscriptions.csv\nGET /api/v1/export/todos.csv\nGET /api/v1/export/ical?from&to")
                    .font(DS.Font.number(12))
                    .textSelection(.enabled)
                Text(model.config.isConfigured ? "已配置服务器，服务端导出接口落地后即可下载。" : "请先在设置中配置服务器与会话/只读 API token。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
        }
        .navigationTitle("导入导出")
    }
}

struct AboutView: View {
    var body: some View {
        List {
            Section("一册 / yice") {
                Text("版本：v0.4 骨架")
                Text("七种能力不是七种记录类型：日历是投影视图；统一记录为待办、备忘、日记、日程、账目、订阅。")
                    .font(DS.Font.caption)
                Text("一册使用自有数据模型与同步契约，不读取 todo/duebook 旧库，不提供迁移路径。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
            }
        }
        .navigationTitle("关于")
    }
}
#endif
