import SwiftUI
import Foundation
import YiceDomain
import YiceSync

// MARK: - 待办编辑器

struct TodoEditorView: View {
    let entry: Entry
    @ObservedObject var model: AppModel
    let onDone: () -> Void

    @State private var title: String
    @State private var notes: String
    @State private var important: Bool
    @State private var hasDue: Bool
    @State private var dueDate: Date
    @State private var hasMyDay: Bool
    @State private var myDayDate: Date
    @State private var hasReminder: Bool
    @State private var reminderAt: Date
    @State private var listName: String
    @State private var recurrenceIndex: Int
    @State private var errorText: String?

    private static let recurrenceOptions: [(String, TodoRecurrence?)] = [
        ("不重复", nil),
        ("每天", .preset(.daily)),
        ("每个工作日", .preset(.weekdays)),
        ("每周", .preset(.weekly)),
        ("每月", .preset(.monthly)),
        ("每年", .preset(.yearly)),
    ]

    init(entry: Entry, model: AppModel, onDone: @escaping () -> Void) {
        self.entry = entry
        self.model = model
        self.onDone = onDone
        let payload: TodoPayload = {
            if case .todo(let value) = entry.payload { return value }
            return TodoPayload()
        }()
        _title = State(initialValue: entry.title)
        _notes = State(initialValue: payload.notes)
        _important = State(initialValue: entry.isImportant)
        _hasDue = State(initialValue: payload.dueDate != nil)
        _dueDate = State(initialValue: payload.dueDate ?? entry.timelineDate ?? Date())
        _hasMyDay = State(initialValue: payload.myDayDate != nil)
        _myDayDate = State(initialValue: payload.myDayDate ?? Date())
        _hasReminder = State(initialValue: payload.reminderAt != nil)
        _reminderAt = State(initialValue: payload.reminderAt ?? Date())
        _listName = State(initialValue: payload.listName ?? entry.listName ?? "")
        let index = TodoEditorView.recurrenceOptions.firstIndex { $0.1 == payload.recurrence } ?? 0
        _recurrenceIndex = State(initialValue: index)
    }

    var body: some View {
        EditorScaffold(title: entry.title.isEmpty ? "新建待办" : "编辑待办", onCancel: onDone, onSave: save) {
            EditorField(label: "标题") {
                EditorTextField(placeholder: "要做什么", text: $title)
            }
            Toggle("重要", isOn: $important)
                .frame(minHeight: DS.Hit.min)
            EditorField(label: "清单") {
                EditorTextField(placeholder: "清单名称（可选）", text: $listName)
            }
            Toggle("设置截止日期", isOn: $hasDue)
                .frame(minHeight: DS.Hit.min)
            if hasDue {
                DatePicker("截止日期", selection: $dueDate, displayedComponents: .date)
            }
            Toggle("加入我的一天", isOn: $hasMyDay)
                .frame(minHeight: DS.Hit.min)
            if hasMyDay {
                DatePicker("我的一天", selection: $myDayDate, displayedComponents: .date)
            }
            Toggle("设置提醒", isOn: $hasReminder)
                .frame(minHeight: DS.Hit.min)
            if hasReminder {
                DatePicker("提醒时间", selection: $reminderAt, displayedComponents: [.date, .hourAndMinute])
            }
            EditorField(label: "重复") {
                Picker("重复", selection: $recurrenceIndex) {
                    ForEach(Array(Self.recurrenceOptions.enumerated()), id: \.offset) { index, option in
                        Text(option.0).tag(index)
                    }
                }
                .pickerStyle(.menu)
                .frame(minHeight: DS.Hit.min)
            }
            EditorField(label: "备注") {
                TextEditor(text: $notes)
                    .font(DS.Font.body)
                    .frame(minHeight: 100)
                    .padding(DS.Space.s2)
                    .background(DS.ColorToken.surface)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                            .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
                    )
            }
            if model.entry(id: entry.id) != nil {
                AttachmentGalleryView(
                    attachmentIDs: entry.attachmentIDs,
                    model: model,
                    editable: true,
                    onRemove: { id in Task { await model.removeAttachment(id: id, from: entry.id) } }
                )
                PhotoAttachmentPicker(entryID: entry.id, model: model)
            }
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
        }
    }

    private func save() {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = "请填写标题"
            return
        }
        var updated = entry.applyingCommon(title: trimmed)
        updated.isImportant = important
        var payload: TodoPayload
        if case .todo(let value) = entry.payload { payload = value } else { payload = TodoPayload() }
        payload.notes = notes
        payload.dueDate = hasDue ? dueDate : nil
        payload.myDayDate = hasMyDay ? myDayDate : nil
        payload.reminderAt = hasReminder ? reminderAt : nil
        payload.recurrence = Self.recurrenceOptions[recurrenceIndex].1
        let trimmedList = listName.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedList.isEmpty {
            payload.listName = trimmedList
            updated.listName = trimmedList
        }
        updated.payload = .todo(payload)
        updated.timelineDate = payload.dueDate ?? payload.myDayDate
        updated.isAllDay = updated.timelineDate != nil
        updated.snippet = updated.subtitle
        Task { @MainActor in
            _ = await model.saveDraftEntry(updated)
            onDone()
        }
    }
}

// MARK: - 备忘 / 日记 / 长文编辑器

struct MemoEditorView: View {
    let entry: Entry
    @ObservedObject var model: AppModel
    let onDone: () -> Void

    @State private var title: String
    @State private var bodyText: String
    @State private var isDiary: Bool
    @State private var format: MemoFormat
    @State private var mood: String
    @State private var isCompleted: Bool
    @State private var errorText: String?

    init(entry: Entry, model: AppModel, onDone: @escaping () -> Void) {
        self.entry = entry
        self.model = model
        self.onDone = onDone
        let payload: MemoPayload = {
            if case .memo(let value) = entry.payload { return value }
            return MemoPayload(body: "")
        }()
        _title = State(initialValue: entry.title)
        _bodyText = State(initialValue: payload.body)
        _isDiary = State(initialValue: payload.isDiary)
        _format = State(initialValue: payload.format)
        _mood = State(initialValue: payload.mood ?? "")
        _isCompleted = State(initialValue: entry.isCompleted)
    }

    var body: some View {
        EditorScaffold(title: entry.title.isEmpty ? "新建备忘" : "编辑备忘", onCancel: onDone, onSave: save) {
            EditorField(label: "标题") {
                EditorTextField(placeholder: "给这篇内容起个名字", text: $title)
            }
            Toggle("标记为日记", isOn: $isDiary)
                .frame(minHeight: DS.Hit.min)
            EditorField(label: "格式") {
                Picker("格式", selection: $format) {
                    Text("纯文本").tag(MemoFormat.plain)
                    Text("Markdown").tag(MemoFormat.markdown)
                }
                .pickerStyle(.segmented)
                .frame(minHeight: DS.Hit.min)
            }
            if isDiary {
                EditorField(label: "心情") {
                    EditorTextField(placeholder: "例如：平静", text: $mood)
                }
            }
            EditorField(label: "正文") {
                TextEditor(text: $bodyText)
                    .font(DS.Font.body)
                    .frame(minHeight: 220)
                    .padding(DS.Space.s2)
                    .background(DS.ColorToken.surface)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                            .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
                    )
            }
            Toggle("标记完成", isOn: $isCompleted)
                .frame(minHeight: DS.Hit.min)
            if model.entry(id: entry.id) != nil {
                AttachmentGalleryView(
                    attachmentIDs: entry.attachmentIDs,
                    model: model,
                    editable: true,
                    onRemove: { id in Task { await model.removeAttachment(id: id, from: entry.id) } }
                )
                PhotoAttachmentPicker(entryID: entry.id, model: model)
            }
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
            Text("备忘 / 日记作为 item 随 /api/v1/sync/push 同步；服务端仍在开发中。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func save() {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = "请填写标题"
            return
        }
        guard !bodyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            errorText = "请填写正文"
            return
        }
        var updated = entry.applyingCommon(title: trimmed)
        updated.isCompleted = isCompleted
        updated.timelineDate = entry.timelineDate ?? DayKey(date: Date()).date()
        updated.isAllDay = true
        let payload = MemoPayload(
            body: bodyText,
            format: format,
            isDiary: isDiary,
            mood: mood.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : mood.trimmingCharacters(in: .whitespacesAndNewlines)
        )
        updated.payload = .memo(payload)
        updated.snippet = bodyText
        Task { @MainActor in
            _ = await model.saveDraftEntry(updated)
            onDone()
        }
    }
}

// MARK: - 日程编辑器

struct EventEditorView: View {
    let entry: Entry
    @ObservedObject var model: AppModel
    let onDone: () -> Void

    @State private var title: String
    @State private var location: String
    @State private var notes: String
    @State private var isAllDay: Bool
    @State private var start: Date
    @State private var end: Date
    @State private var errorText: String?

    init(entry: Entry, model: AppModel, onDone: @escaping () -> Void) {
        self.entry = entry
        self.model = model
        self.onDone = onDone
        let payload: EventPayload = {
            if case .event(let value) = entry.payload { return value }
            return EventPayload(start: entry.timelineDate ?? Date())
        }()
        _title = State(initialValue: entry.title)
        _location = State(initialValue: payload.location ?? "")
        _notes = State(initialValue: payload.notes)
        _isAllDay = State(initialValue: payload.isAllDay)
        _start = State(initialValue: payload.start)
        _end = State(initialValue: payload.end ?? payload.start.addingTimeInterval(3600))
    }

    var body: some View {
        EditorScaffold(title: entry.title.isEmpty ? "新建日程" : "编辑日程", onCancel: onDone, onSave: save) {
            EditorField(label: "标题") {
                EditorTextField(placeholder: "日程名称", text: $title)
            }
            Toggle("全天", isOn: $isAllDay)
                .frame(minHeight: DS.Hit.min)
            DatePicker("开始", selection: $start, displayedComponents: isAllDay ? .date : [.date, .hourAndMinute])
            if !isAllDay {
                DatePicker("结束", selection: $end, displayedComponents: [.date, .hourAndMinute])
            }
            EditorField(label: "地点") {
                EditorTextField(placeholder: "可选", text: $location)
            }
            EditorField(label: "备注") {
                TextEditor(text: $notes)
                    .font(DS.Font.body)
                    .frame(minHeight: 100)
                    .padding(DS.Space.s2)
                    .background(DS.ColorToken.surface)
                    .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                            .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
                    )
            }
            if model.entry(id: entry.id) != nil {
                PhotoAttachmentPicker(entryID: entry.id, model: model)
            }
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
        }
    }

    private func save() {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = "请填写标题"
            return
        }
        if !isAllDay && end < start {
            errorText = "结束时间不能早于开始时间"
            return
        }
        var updated = entry.applyingCommon(title: trimmed)
        updated.timelineDate = start
        updated.endDate = isAllDay ? nil : end
        updated.isAllDay = isAllDay
        let calendarName: String? = {
            if case .event(let payload) = entry.payload { return payload.calendarName }
            return nil
        }()
        updated.payload = .event(EventPayload(
            start: start,
            end: isAllDay ? nil : end,
            isAllDay: isAllDay,
            location: location.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : location.trimmingCharacters(in: .whitespacesAndNewlines),
            notes: notes,
            calendarName: calendarName
        ))
        updated.snippet = updated.subtitle
        Task { @MainActor in
            _ = await model.saveDraftEntry(updated)
            onDone()
        }
    }
}

// MARK: - 账目编辑器

struct LedgerEditorView: View {
    let entry: Entry
    @ObservedObject var model: AppModel
    let onDone: () -> Void

    @State private var title: String
    @State private var amountText: String
    @State private var kind: TransactionKind
    @State private var categoryName: String
    @State private var accountName: String
    @State private var occurredOn: Date
    @State private var note: String
    @State private var errorText: String?

    init(entry: Entry, model: AppModel, onDone: @escaping () -> Void) {
        self.entry = entry
        self.model = model
        self.onDone = onDone
        let payload: LedgerPayload = {
            if case .ledger(let value) = entry.payload { return value }
            return LedgerPayload(kind: .expense, amountMinor: 0, currencyCode: "CNY", occurredOn: entry.timelineDate ?? Date())
        }()
        _title = State(initialValue: entry.title)
        _amountText = State(initialValue: payload.amountMinor > 0 ? String(format: "%.2f", Double(payload.amountMinor) / 100) : "")
        _kind = State(initialValue: payload.kind == .transfer ? .expense : payload.kind)
        _categoryName = State(initialValue: payload.categoryName ?? "")
        _accountName = State(initialValue: payload.accountName ?? "")
        _occurredOn = State(initialValue: payload.occurredOn)
        _note = State(initialValue: payload.note)
    }

    var body: some View {
        let ledgerPayload: LedgerPayload? = {
            if case .ledger(let value) = entry.payload { return value }
            return nil
        }()
        EditorScaffold(title: entry.title.isEmpty ? "记一笔" : "编辑账目", onCancel: onDone, onSave: save) {
            EditorField(label: "类型") {
                Picker("类型", selection: $kind) {
                    Text("支出").tag(TransactionKind.expense)
                    Text("收入").tag(TransactionKind.income)
                }
                .pickerStyle(.segmented)
                .frame(minHeight: DS.Hit.min)
            }
            EditorField(label: "金额（元）") {
                EditorTextField(placeholder: "0.00", text: $amountText)
                    .font(DS.Font.number(20, weight: .semibold))
            }
            EditorField(label: "商户 / 对象") {
                EditorTextField(placeholder: "例如：午饭", text: $title)
            }
            DatePicker("发生日", selection: $occurredOn, displayedComponents: .date)
            EditorField(label: "分类") {
                EditorTextField(placeholder: "例如：餐饮", text: $categoryName)
            }
            EditorField(label: "账户") {
                EditorTextField(placeholder: ledgerPayload?.accountID == nil ? "未绑定账户（同步时需要账户）" : "账户名称", text: $accountName)
            }
            EditorField(label: "备注") {
                EditorTextField(placeholder: "可选", text: $note)
            }
            if model.entry(id: entry.id) != nil {
                PhotoAttachmentPicker(entryID: entry.id, model: model)
            }
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
            if ledgerPayload?.remoteVersion != nil {
                Text("编辑已同步账目会以 base_rev 走 /api/v1/sync/push；服务端返回 conflict 时保留本地草稿等待处理。")
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.warning)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func save() {
        guard let minor = MoneyText.parseMinor(from: amountText), minor > 0 else {
            errorText = "请输入有效金额"
            return
        }
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTitle.isEmpty else {
            errorText = "请填写商户或标题"
            return
        }
        var updated = entry.applyingCommon(title: trimmedTitle)
        let existing: LedgerPayload? = {
            if case .ledger(let value) = entry.payload { return value }
            return nil
        }()
        let payload = LedgerPayload(
            kind: kind,
            amountMinor: minor,
            currencyCode: existing?.currencyCode ?? "CNY",
            accountID: existing?.accountID,
            accountName: accountName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? existing?.accountName : accountName.trimmingCharacters(in: .whitespacesAndNewlines),
            categoryID: existing?.categoryID,
            categoryName: categoryName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : categoryName.trimmingCharacters(in: .whitespacesAndNewlines),
            payee: trimmedTitle,
            note: note,
            status: existing?.status ?? .posted,
            occurredOn: occurredOn,
            remoteVersion: existing?.remoteVersion
        )
        updated.timelineDate = DayKey(date: occurredOn).date()
        updated.isAllDay = true
        updated.payload = .ledger(payload)
        updated.snippet = payload.categoryName ?? ""
        Task { @MainActor in
            _ = await model.saveDraftEntry(updated)
            onDone()
        }
    }
}

// MARK: - 订阅编辑器

struct SubscriptionEditorView: View {
    let entry: Entry
    @ObservedObject var model: AppModel
    let onDone: () -> Void

    @State private var title: String
    @State private var vendor: String
    @State private var amountText: String
    @State private var cycle: BillingCycle
    @State private var nextDue: Date
    @State private var autoRenew: Bool
    @State private var status: SubscriptionStatus
    @State private var urlText: String
    @State private var note: String
    @State private var errorText: String?

    init(entry: Entry, model: AppModel, onDone: @escaping () -> Void) {
        self.entry = entry
        self.model = model
        self.onDone = onDone
        let payload: SubscriptionPayload = {
            if case .subscription(let value) = entry.payload { return value }
            return SubscriptionPayload(amountMinor: 0, currencyCode: "CNY", cycle: .month)
        }()
        _title = State(initialValue: entry.title)
        _vendor = State(initialValue: payload.vendor ?? "")
        _amountText = State(initialValue: payload.amountMinor > 0 ? String(format: "%.2f", Double(payload.amountMinor) / 100) : "")
        _cycle = State(initialValue: payload.cycle)
        _nextDue = State(initialValue: payload.nextDueDate ?? entry.timelineDate ?? Date())
        _autoRenew = State(initialValue: payload.autoRenew)
        _status = State(initialValue: payload.status)
        _urlText = State(initialValue: payload.url)
        _note = State(initialValue: payload.note)
    }

    var body: some View {
        EditorScaffold(title: entry.title.isEmpty ? "新建订阅" : "编辑订阅", onCancel: onDone, onSave: save) {
            EditorField(label: "名称") {
                EditorTextField(placeholder: "例如：云同步会员", text: $title)
            }
            EditorField(label: "商户") {
                EditorTextField(placeholder: "可选", text: $vendor)
            }
            EditorField(label: "金额（元）") {
                EditorTextField(placeholder: "0.00", text: $amountText)
                    .font(DS.Font.number(20, weight: .semibold))
            }
            EditorField(label: "周期") {
                Picker("周期", selection: $cycle) {
                    ForEach([BillingCycle.day, .week, .month, .year], id: \.self) { item in
                        Text(item.displayName).tag(item)
                    }
                }
                .pickerStyle(.menu)
                .frame(minHeight: DS.Hit.min)
            }
            DatePicker("下次到期", selection: $nextDue, displayedComponents: .date)
            Toggle("自动续费", isOn: $autoRenew)
                .frame(minHeight: DS.Hit.min)
            EditorField(label: "状态") {
                Picker("状态", selection: $status) {
                    Text("生效中").tag(SubscriptionStatus.active)
                    Text("已暂停").tag(SubscriptionStatus.paused)
                    Text("已取消").tag(SubscriptionStatus.cancelled)
                    Text("已归档").tag(SubscriptionStatus.archived)
                }
                .pickerStyle(.menu)
                .frame(minHeight: DS.Hit.min)
            }
            EditorField(label: "网址") {
                EditorTextField(placeholder: "可选", text: $urlText)
            }
            EditorField(label: "备注") {
                EditorTextField(placeholder: "可选", text: $note)
            }
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
            Text("订阅及条款版本随 /api/v1/sync/push 同步；服务端仍在开发中。")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.warning)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func save() {
        guard let minor = MoneyText.parseMinor(from: amountText), minor > 0 else {
            errorText = "请输入有效金额"
            return
        }
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            errorText = "请填写订阅名称"
            return
        }
        var updated = entry.applyingCommon(title: trimmed)
        let existing: SubscriptionPayload? = {
            if case .subscription(let value) = entry.payload { return value }
            return nil
        }()
        let payload = SubscriptionPayload(
            vendor: vendor.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : vendor.trimmingCharacters(in: .whitespacesAndNewlines),
            amountMinor: minor,
            currencyCode: existing?.currencyCode ?? "CNY",
            cycle: cycle,
            cycleInterval: existing?.cycleInterval ?? 1,
            nextDueDate: nextDue,
            trialEndDate: existing?.trialEndDate,
            autoRenew: autoRenew,
            status: status,
            categoryName: existing?.categoryName,
            url: urlText,
            note: note,
            remoteVersion: existing?.remoteVersion
        )
        updated.timelineDate = nextDue
        updated.isAllDay = true
        updated.payload = .subscription(payload)
        updated.snippet = cycle.displayName
        Task { @MainActor in
            _ = await model.saveDraftEntry(updated)
            onDone()
        }
    }
}
