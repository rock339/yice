import SwiftUI
import Foundation
import YiceDomain
import YiceStore
import YiceSync
import YiceProjection

/// 详情页默认 section 注册。新增类型只需在这里追加注册，不改详情外壳。
@MainActor
public enum DetailDefaultSections {
    public static func register(into registry: DetailSectionRegistry) {
        // 类型专属
        registry.register(
            DetailSection(id: "todo.status", title: "状态与日期") { context in
                AnyView(TodoDetailSection(context: context))
            },
            for: [.todo]
        )
        registry.register(
            DetailSection(id: "memo.body", title: "正文") { context in
                AnyView(MemoDetailSection(context: context))
            },
            for: [.memo]
        )
        registry.register(
            DetailSection(id: "event.schedule", title: "时间与地点") { context in
                AnyView(EventDetailSection(context: context))
            },
            for: [.event]
        )
        registry.register(
            DetailSection(id: "ledger.detail", title: "账目信息") { context in
                AnyView(LedgerDetailSection(context: context))
            },
            for: [.ledger]
        )
        registry.register(
            DetailSection(id: "subscription.detail", title: "订阅信息") { context in
                AnyView(SubscriptionDetailSection(context: context))
            },
            for: [.subscription]
        )

        // 通用
        registry.register(
            DetailSection(id: "common.tags", title: "标签") { context in
                AnyView(TagsDetailSection(context: context))
            },
            for: EntryKind.allCases
        )
        registry.register(
            DetailSection(id: "common.attachments", title: "图片") { context in
                AnyView(AttachmentsDetailSection(context: context))
            },
            for: EntryKind.allCases
        )
        registry.register(
            DetailSection(id: "common.source", title: "来源与同步") { context in
                AnyView(SourceDetailSection(context: context))
            },
            for: EntryKind.allCases
        )
    }
}

// MARK: - 类型专属 section

struct TodoDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        let payload: TodoPayload = {
            if case .todo(let value) = entry.payload { return value }
            return TodoPayload()
        }()
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack(spacing: DS.Space.s2) {
                Button {
                    Task { await context.model.toggleTodo(id: entry.id) }
                } label: {
                    Label(entry.isCompleted ? "恢复待办" : "标记完成",
                          systemImage: entry.isCompleted ? "arrow.uturn.backward.circle" : "checkmark.circle")
                        .font(DS.Font.bodyMedium)
                        .frame(minHeight: DS.Hit.min)
                        .padding(.horizontal, DS.Space.s3)
                        .background(entry.isCompleted ? DS.ColorToken.surfaceSubtle : DS.ColorToken.accentSoft)
                        .foregroundStyle(entry.isCompleted ? DS.ColorToken.textPrimary : DS.ColorToken.accent)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                }
                .buttonStyle(.plain)
                Button {
                    Task { await context.model.toggleImportant(id: entry.id) }
                } label: {
                    Label(entry.isImportant ? "取消重要" : "标为重要", systemImage: entry.isImportant ? "star.fill" : "star")
                        .font(DS.Font.bodyMedium)
                        .frame(minHeight: DS.Hit.min)
                        .padding(.horizontal, DS.Space.s3)
                        .foregroundStyle(DS.ColorToken.warning)
                        .background(DS.ColorToken.warningSoft)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                }
                .buttonStyle(.plain)
            }
            DetailFieldRow(label: "截止", value: payload.dueDate.map { DateText.dayAndTime($0, hasTime: false) } ?? "未设置")
            DetailFieldRow(label: "我的一天", value: payload.myDayDate.map { DateText.dayAndTime($0, hasTime: false) } ?? "未加入")
            DetailFieldRow(label: "提醒", value: payload.reminderAt.map { DateText.dayAndTime($0, hasTime: true) } ?? "无")
            DetailFieldRow(label: "清单", value: payload.listName ?? entry.listName ?? "未分类")
            DetailFieldRow(label: "重复", value: payload.recurrence?.displayName ?? "不重复")
            if !payload.notes.isEmpty {
                DetailFieldRow(label: "备注", value: payload.notes, multiline: true)
            }
            Text("待办为类型专属编辑器：截止日期、我的一天、提醒与重复规则需按 todo 契约写入。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
        }
    }
}

struct MemoDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        let payload: MemoPayload = {
            if case .memo(let value) = entry.payload { return value }
            return MemoPayload(body: "")
        }()
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack(spacing: DS.Space.s2) {
                Text(payload.isDiary ? "日记" : "备忘")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                Text(payload.format == .markdown ? "Markdown" : "纯文本")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
                if let mood = payload.mood, !mood.isEmpty {
                    Text("心情：\(mood)")
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.textSecondary)
                }
            }
            if payload.body.isEmpty {
                Text("还没有正文，点击右上角编辑。")
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textMuted)
            } else {
                Text(payload.body)
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textPrimary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text("备忘 / 日记 / 长文为类型专属编辑器；服务端同步端点尚未落地（见来源与同步）。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
        }
    }
}

struct EventDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        let payload: EventPayload = {
            if case .event(let value) = entry.payload { return value }
            return EventPayload(start: entry.timelineDate ?? Date())
        }()
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            DetailFieldRow(label: "开始", value: payload.isAllDay
                ? DateText.dayAndTime(payload.start, hasTime: false) + " 全天"
                : DateText.dayAndTime(payload.start, hasTime: true))
            DetailFieldRow(label: "结束", value: payload.end.map { DateText.dayAndTime($0, hasTime: true) } ?? (payload.isAllDay ? "全天" : "未设置"))
            DetailFieldRow(label: "地点", value: payload.location ?? "未填写")
            DetailFieldRow(label: "日历", value: payload.calendarName ?? "默认")
            if !payload.notes.isEmpty {
                DetailFieldRow(label: "备注", value: payload.notes, multiline: true)
            }
        }
    }
}

struct LedgerDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        let payload: LedgerPayload = {
            if case .ledger(let value) = entry.payload { return value }
            return LedgerPayload(kind: .expense, amountMinor: 0, currencyCode: "CNY", occurredOn: entry.timelineDate ?? Date())
        }()
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack(alignment: .firstTextBaseline, spacing: DS.Space.s2) {
                Text(payload.kind.displayName)
                    .font(DS.Font.caption)
                    .foregroundStyle(payload.kind == .income ? DS.ColorToken.success : DS.ColorToken.textSecondary)
                Spacer()
                Text((payload.kind == .income ? "+" : "-") + MoneyText.format(minor: payload.amountMinor, currencyCode: payload.currencyCode))
                    .font(DS.Font.number(24, weight: .bold))
                    .foregroundStyle(payload.kind == .income ? DS.ColorToken.success : DS.ColorToken.textPrimary)
            }
            DetailFieldRow(label: "发生日", value: DateText.dayAndTime(payload.occurredOn, hasTime: false))
            DetailFieldRow(label: "分类", value: payload.categoryName ?? "未分类")
            DetailFieldRow(label: "账户", value: payload.accountName ?? payload.accountID ?? "未指定")
            DetailFieldRow(label: "商户 / 对象", value: payload.payee.isEmpty ? "未填写" : payload.payee)
            DetailFieldRow(label: "状态", value: payload.status == .posted ? "已入账" : (payload.status == .pending ? "待入账" : "已作废"))
            if !payload.note.isEmpty {
                DetailFieldRow(label: "备注", value: payload.note, multiline: true)
            }
        }
    }
}

struct SubscriptionDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        let payload: SubscriptionPayload = {
            if case .subscription(let value) = entry.payload { return value }
            return SubscriptionPayload(amountMinor: 0, currencyCode: "CNY", cycle: .month)
        }()
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack(alignment: .firstTextBaseline) {
                Text(payload.cycle.displayName + (payload.cycleInterval > 1 ? " × \(payload.cycleInterval)" : ""))
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                Spacer()
                Text(MoneyText.format(minor: payload.amountMinor, currencyCode: payload.currencyCode))
                    .font(DS.Font.number(24, weight: .bold))
                    .foregroundStyle(DS.ColorToken.textPrimary)
            }
            DetailFieldRow(label: "下次到期", value: payload.nextDueDate.map { DateText.dayAndTime($0, hasTime: false) } ?? "未设置")
            DetailFieldRow(label: "状态", value: payload.status.displayName)
            DetailFieldRow(label: "自动续费", value: payload.autoRenew ? "是" : "否")
            DetailFieldRow(label: "试用结束", value: payload.trialEndDate.map { DateText.dayAndTime($0, hasTime: false) } ?? "无")
            DetailFieldRow(label: "商户", value: payload.vendor ?? "未填写")
            DetailFieldRow(label: "分类", value: payload.categoryName ?? "未分类")
            if !payload.url.isEmpty {
                DetailFieldRow(label: "网址", value: payload.url)
            }
            if !payload.note.isEmpty {
                DetailFieldRow(label: "备注", value: payload.note, multiline: true)
            }
            Text("订阅是类型专属编辑器：周期与条款按一册 subscription_terms 版本维护，随 /api/v1/sync/push 同步。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
        }
    }
}

// MARK: - 通用 section

struct TagsDetailSection: View {
    let context: DetailContext
    @State private var newTag = ""

    var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            if context.entry.tags.isEmpty {
                Text("暂无标签")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            } else {
                FlowLayout(spacing: DS.Space.s2) {
                    ForEach(context.entry.tags, id: \.self) { tag in
                        HStack(spacing: 2) {
                            Text("#\(tag)")
                                .font(DS.Font.caption)
                                .foregroundStyle(DS.ColorToken.textSecondary)
                            Button {
                                removeTag(tag)
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.system(size: 9, weight: .semibold))
                                    .foregroundStyle(DS.ColorToken.textMuted)
                                    .frame(width: DS.Hit.min, height: DS.Hit.min)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("移除标签 \(tag)")
                        }
                        .padding(.leading, DS.Space.s2)
                        .background(DS.ColorToken.surfaceSubtle)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
                    }
                }
            }
            HStack(spacing: DS.Space.s2) {
                TextField("添加标签", text: $newTag)
                    .textFieldStyle(.plain)
                    .font(DS.Font.body)
                    .frame(minHeight: DS.Hit.min)
                    .padding(.horizontal, DS.Space.s2)
                    .background(DS.ColorToken.surfaceSubtle)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                Button("添加") { addTag() }
                    .font(DS.Font.bodyMedium)
                    .foregroundStyle(DS.ColorToken.accent)
                    .frame(minWidth: DS.Hit.min, minHeight: DS.Hit.min)
                    .disabled(newTag.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private func addTag() {
        let tag = newTag.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tag.isEmpty, !context.entry.tags.contains(tag) else { return }
        newTag = ""
        var updated = context.entry
        updated.tags.append(tag)
        updated.updatedAt = Date()
        Task { @MainActor in
            _ = await context.model.addTag(name: tag)
            await context.model.updateEntry(updated)
        }
    }

    private func removeTag(_ tag: String) {
        var updated = context.entry
        updated.tags.removeAll { $0 == tag }
        updated.updatedAt = Date()
        Task { @MainActor in
            await context.model.updateEntry(updated)
        }
    }
}

struct AttachmentsDetailSection: View {
    let context: DetailContext

    var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            if context.entry.attachmentIDs.isEmpty {
                Text("暂无图片")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            } else {
                AttachmentGalleryView(
                    attachmentIDs: context.entry.attachmentIDs,
                    model: context.model,
                    editable: true,
                    onRemove: { attachmentID in
                        Task { await context.model.removeAttachment(id: attachmentID, from: context.entry.id) }
                    }
                )
            }
            PhotoAttachmentPicker(entryID: context.entry.id, model: context.model)
            Text("图片元数据随 /api/v1/sync/* 同步，文件经 /api/v1/attachments 上传/下载；服务端仍在开发中，当前仅本机沙盒缓存。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

struct SourceDetailSection: View {
    let context: DetailContext

    var body: some View {
        let entry = context.entry
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            DetailFieldRow(label: "来源", value: entry.source.displayName)
            DetailFieldRow(label: "同步状态", value: syncLabel(entry.syncState))
            DetailFieldRow(label: "条目 ID", value: entry.id)
            DetailFieldRow(label: "创建时间", value: DateText.dayAndTime(entry.createdAt, hasTime: true))
            DetailFieldRow(label: "更新时间", value: DateText.dayAndTime(entry.updatedAt, hasTime: true))
            if entry.source == .yice {
                Text("一册同步契约见 /api/v1/sync/push|pull|bootstrap；服务端仍在开发中。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.warning)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func syncLabel(_ state: SyncState) -> String {
        switch state {
        case .local: return "仅本机（尚无远端契约）"
        case .synced: return "已同步"
        case .pending: return "待同步"
        case .failed: return "同步失败（可在设置查看原因）"
        case .conflict: return "冲突待处理"
        }
    }
}

// MARK: - 通用小视图

public struct DetailFieldRow: View {
    public let label: String
    public let value: String
    public var multiline: Bool

    public init(label: String, value: String, multiline: Bool = false) {
        self.label = label
        self.value = value
        self.multiline = multiline
    }

    public var body: some View {
        HStack(alignment: .top, spacing: DS.Space.s3) {
            Text(label)
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textSecondary)
                .frame(width: 78, alignment: .leading)
            Text(value)
                .font(DS.Font.body)
                .foregroundStyle(DS.ColorToken.textPrimary)
                .lineLimit(multiline ? nil : 1)
                .fixedSize(horizontal: false, vertical: multiline)
            Spacer(minLength: 0)
        }
    }
}

/// 简单换行布局（标签等短元素），用系统 Layout 避免手写 GeometryReader。
public struct FlowLayout: Layout {
    public var spacing: CGFloat

    public init(spacing: CGFloat = 8) {
        self.spacing = spacing
    }

    public func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var rowHeight: CGFloat = 0
        var maxX: CGFloat = 0
        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX + size.width > maxWidth && currentX > 0 {
                currentX = 0
                currentY += rowHeight + spacing
                rowHeight = 0
            }
            currentX += size.width + spacing
            rowHeight = max(rowHeight, size.height)
            maxX = max(maxX, currentX - spacing)
        }
        return CGSize(width: min(maxX, maxWidth == .infinity ? maxX : maxWidth), height: currentY + rowHeight)
    }

    public func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let maxWidth = bounds.width
        var currentX = bounds.minX
        var currentY = bounds.minY
        var rowHeight: CGFloat = 0
        for subview in subviews {
            let size = subview.sizeThatFits(.unspecified)
            if currentX + size.width > bounds.maxX && currentX > bounds.minX {
                currentX = bounds.minX
                currentY += rowHeight + spacing
                rowHeight = 0
            }
            subview.place(
                at: CGPoint(x: currentX, y: currentY),
                proposal: ProposedViewSize(width: min(size.width, maxWidth), height: size.height)
            )
            currentX += size.width + spacing
            rowHeight = max(rowHeight, size.height)
        }
    }
}
