import SwiftUI
import YiceDomain

/// 类型专属编辑器默认注册。详情页/新建入口通过 `TypeEditorRegistry` 取视图，不写类型分支。
@MainActor
public enum TypeEditorDefaults {
    public static func register(into registry: TypeEditorRegistry) {
        registry.register(kind: .todo) { entry, model, onDone in
            AnyView(TodoEditorView(entry: entry, model: model, onDone: onDone))
        }
        registry.register(kind: .memo) { entry, model, onDone in
            AnyView(MemoEditorView(entry: entry, model: model, onDone: onDone))
        }
        registry.register(kind: .event) { entry, model, onDone in
            AnyView(EventEditorView(entry: entry, model: model, onDone: onDone))
        }
        registry.register(kind: .ledger) { entry, model, onDone in
            AnyView(LedgerEditorView(entry: entry, model: model, onDone: onDone))
        }
        registry.register(kind: .subscription) { entry, model, onDone in
            AnyView(SubscriptionEditorView(entry: entry, model: model, onDone: onDone))
        }
    }
}

public struct TypeEditorHost: View {
    public let entry: Entry
    @ObservedObject public var model: AppModel
    @Environment(\.dismiss) private var dismiss

    public init(entry: Entry, model: AppModel) {
        self.entry = entry
        self.model = model
    }

    public var body: some View {
        TypeEditorRegistry.shared.view(entry: entry, model: model) {
            dismiss()
        }
    }
}

/// 编辑器统一外壳：标题栏 + 取消/保存 + 滚动表单。
struct EditorScaffold<Content: View>: View {
    let title: String
    let onCancel: () -> Void
    let onSave: () -> Void
    let content: Content

    init(title: String, onCancel: @escaping () -> Void, onSave: @escaping () -> Void, @ViewBuilder content: () -> Content) {
        self.title = title
        self.onCancel = onCancel
        self.onSave = onSave
        self.content = content()
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: DS.Space.s4) {
                    content
                }
                .padding(DS.Layout.pagePadding)
            }
            .background(DS.ColorToken.bgBase)
            .navigationTitle(title)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消", action: onCancel)
                        .frame(minHeight: DS.Hit.min)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存", action: onSave)
                        .font(DS.Font.bodyMedium)
                        .frame(minHeight: DS.Hit.min)
                }
            }
        }
    }
}

struct EditorField<Content: View>: View {
    let label: String
    let content: Content

    init(label: String, @ViewBuilder content: () -> Content) {
        self.label = label
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s1) {
            Text(label)
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textSecondary)
            content
        }
    }
}

struct EditorTextField: View {
    let placeholder: String
    @Binding var text: String

    var body: some View {
        TextField(placeholder, text: $text)
            .textFieldStyle(.plain)
            .font(DS.Font.body)
            .padding(.horizontal, DS.Space.s3)
            .frame(minHeight: DS.Hit.min)
            .background(DS.ColorToken.surface)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                    .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
            )
    }
}

extension Entry {
    /// 编辑器保存时统一刷新通用字段，避免各类编辑器遗漏。
    func applyingCommon(title: String, tags: [String]? = nil) -> Entry {
        var copy = self
        copy.title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if let tags { copy.tags = tags }
        copy.updatedAt = Date()
        copy.snippet = ""
        return copy
    }
}
