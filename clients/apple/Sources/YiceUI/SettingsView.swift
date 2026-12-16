import SwiftUI
import Foundation
import YiceDomain
import YiceSync

/// 设置页：单一 yice 服务器配置、同步健康度、第 13 章待确认项与服务端未落地边界。
public struct SettingsView: View {
    @ObservedObject public var model: AppModel

    @State private var serverURLText: String = ""
    @State private var sessionToken: String = ""
    @State private var apiToken: String = ""
    @State private var deviceName: String = ""
    @State private var savedNotice: String?

    public init(model: AppModel) {
        self.model = model
    }

    public var body: some View {
        Form {
            Section {
                TextField("服务器地址，例如 https://yice.example.com（自动补 /api/v1）", text: $serverURLText)
                    .yicePlainInput()
                    .frame(minHeight: DS.Hit.min)
                SecureField("会话令牌（setup / 登录返回，Bearer）", text: $sessionToken)
                    .frame(minHeight: DS.Hit.min)
                SecureField("个人 API Token（可选，yice_pat_…，只读导出用）", text: $apiToken)
                    .frame(minHeight: DS.Hit.min)
                TextField("设备名称（会话列表显示）", text: $deviceName)
                    .yicePlainInput()
                    .frame(minHeight: DS.Hit.min)
                Text("单一 yice 后端，无旧产品兼容层。登录走 POST /api/v1/auth/login，会话按设备独立；正式版令牌应存 Keychain。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
            } header: {
                Text("服务器与账户（§6）")
            }

            Section {
                Button {
                    save()
                } label: {
                    HStack {
                        Text("保存配置")
                        Spacer()
                        if let savedNotice {
                            Text(savedNotice)
                                .font(DS.Font.caption)
                                .foregroundStyle(DS.ColorToken.success)
                        }
                    }
                    .frame(minHeight: DS.Hit.min)
                }

                Button {
                    Task { await model.syncNow() }
                } label: {
                    HStack {
                        Text(model.isSyncing ? "同步中…" : "立即同步（bootstrap / push / pull）")
                        Spacer()
                        if model.isSyncing { ProgressView() }
                    }
                    .frame(minHeight: DS.Hit.min)
                }
                .disabled(model.isSyncing || !model.config.isConfigured)

                Button {
                    Task { await model.bootstrapSync() }
                } label: {
                    Text("重新拉取快照（bootstrap）")
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .frame(minHeight: DS.Hit.min)
                }
                .disabled(model.isSyncing || !model.config.isConfigured)

                if let report = model.syncReport {
                    SyncReportView(report: report, currentCursor: model.syncReport?.cursor)
                }
            } header: {
                Text("同步（§4.2，墓碑 + 增量 + 批量 + 游标）")
            }

            Section("文档第 13 章待确认") {
                ForEach(YiceAggregateBoundary.pendingConfirmations) { item in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(item.title)
                                .font(DS.Font.bodyMedium)
                                .foregroundStyle(DS.ColorToken.textPrimary)
                            Spacer()
                            Text(item.section)
                                .font(DS.Font.number(11))
                                .foregroundStyle(DS.ColorToken.textMuted)
                        }
                        Text(item.detail)
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.vertical, 2)
                }
            }

            Section("服务端未落地契约（签名见 YiceAPIClient）") {
                ForEach(YiceAggregateBoundary.notYetLanded) { item in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(item.area)
                                .font(DS.Font.bodyMedium)
                                .foregroundStyle(DS.ColorToken.textPrimary)
                            Spacer()
                            Text(item.docSection)
                                .font(DS.Font.number(11))
                                .foregroundStyle(DS.ColorToken.textMuted)
                        }
                        Text(item.contract)
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(item.note)
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.vertical, 2)
                }
            }

            Section("导出（§11.2）") {
                Text("客户端已实现：JSON、ledger.csv、subscriptions.csv、todos.csv、iCalendar（范围必填，默认当年，最大 2 年；仅导出不导入）。需要 owner 会话或 read 范围 token，响应 Cache-Control: no-store。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                if let adminURL = adminPanelURL {
                    Link("打开管理后台", destination: adminURL)
                        .frame(minHeight: DS.Hit.min)
                }
            }

            Section("关于") {
                HStack {
                    Text("一册 / yice")
                    Spacer()
                    Text("v0.4 骨架")
                        .font(DS.Font.number(12))
                        .foregroundStyle(DS.ColorToken.textSecondary)
                }
                Text("设计变量由 --ds-* 映射；禁止渐变 / 玻璃拟态 / 3D；命中区 ≥44pt；数字等宽。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                Text("客户端不使用 client secret；原生端通过独立会话 Bearer 令牌访问。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
        }
        .navigationTitle("设置")
        .onAppear {
            loadFromModel()
        }
    }

    private var adminPanelURL: URL? {
        guard let base = model.config.serverURL else { return nil }
        return base.appendingPathComponent("admin")
    }

    private func loadFromModel() {
        serverURLText = model.config.serverURL?.absoluteString ?? ""
        sessionToken = model.config.sessionToken ?? ""
        apiToken = model.config.apiToken ?? ""
        deviceName = model.config.deviceName ?? ""
    }

    private func save() {
        let trimmedURL = serverURLText.trimmingCharacters(in: .whitespacesAndNewlines)
        let config = YiceServiceConfig(
            serverURL: trimmedURL.isEmpty ? nil : URL(string: trimmedURL),
            sessionToken: sessionToken.trimmingCharacters(in: .whitespacesAndNewlines),
            apiToken: apiToken.trimmingCharacters(in: .whitespacesAndNewlines),
            clientKind: YiceClientKind.current,
            deviceName: deviceName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : deviceName
        )
        Task { @MainActor in
            await model.updateConfig(config)
            savedNotice = "已保存"
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            savedNotice = nil
        }
    }
}

struct SyncReportView: View {
    let report: SyncReport
    var currentCursor: Int64?

    var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            HStack {
                Text(report.ok ? "同步完成" : "同步存在待处理项")
                    .font(DS.Font.bodyMedium)
                    .foregroundStyle(report.ok ? DS.ColorToken.success : DS.ColorToken.warning)
                Spacer()
                Text(DateText.dayAndTime(report.syncedAt, hasTime: true))
                    .font(DS.Font.number(11))
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
            Text("推送 \(report.pushed) · 应用 \(report.applied) · 冲突 \(report.conflicts) · 拒绝 \(report.rejected)")
                .font(DS.Font.number(12))
                .foregroundStyle(DS.ColorToken.textSecondary)
            Text("拉取 \(report.pulled) · 删除 \(report.deleted) · 游标 \(cursorText) · epoch \(report.projectionEpoch) · 待推送 \(report.pending)")
                .font(DS.Font.number(12))
                .foregroundStyle(DS.ColorToken.textSecondary)
            if report.didBootstrap {
                Text("本次执行了 bootstrap 快照重建。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
            }
            if let message = report.message, !message.isEmpty {
                Text(message)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.warning)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !report.conflictDetails.isEmpty {
                Text("冲突记录 \(report.conflictDetails.count) 条：保留本地草稿，等待 G5 冲突处理。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
            }
        }
        .padding(.vertical, 2)
    }

    private var cursorText: String {
        if let cursor = report.cursor { return String(cursor) }
        if let currentCursor { return String(currentCursor) }
        return "—"
    }
}
