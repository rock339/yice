import SwiftUI
import Foundation
import YiceDomain

/// 顶部固定快速输入条：每次键入实时显示解析出的类型标签与摘要。
/// iOS「今日」顶部、macOS 快捷输入浮窗共用。
public struct QuickInputBar: View {
    @ObservedObject public var model: AppModel
    @Binding public var text: String
    public var autoFocus: Bool
    public var placeholder: String = "快速记录：明天下午3点 开会 #工作"
    public var onSubmit: ((String) -> Void)?

    @FocusState private var isFocused: Bool
    @State private var isSubmitting = false

    public init(
        model: AppModel,
        text: Binding<String>,
        autoFocus: Bool = false,
        placeholder: String = "快速记录：明天下午3点 开会 #工作",
        onSubmit: ((String) -> Void)? = nil
    ) {
        self.model = model
        self._text = text
        self.autoFocus = autoFocus
        self.placeholder = placeholder
        self.onSubmit = onSubmit
    }

    private var trimmed: String {
        text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var parsed: ParsedQuickInput {
        QuickInputParser.parse(text, reference: Date(), calendar: model.calendar)
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            HStack(spacing: DS.Space.s2) {
                Image(systemName: "plus.circle")
                    .font(.system(size: 18, weight: .medium))
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .frame(width: DS.Hit.icon, height: DS.Hit.icon)
                TextField(placeholder, text: $text)
                    .textFieldStyle(.plain)
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textPrimary)
                    .focused($isFocused)
                    .onSubmit { submit() }
                    .frame(minHeight: DS.Hit.min)
                    .accessibilityLabel("快速输入")
                if !text.isEmpty {
                    Button {
                        text = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .frame(width: DS.Hit.min, height: DS.Hit.min)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清空输入")
                }
                Button(action: submit) {
                    Text("记下")
                        .font(DS.Font.bodyMedium)
                        .foregroundStyle(DS.ColorToken.onAccent)
                        .padding(.horizontal, DS.Space.s3)
                        .frame(minHeight: DS.Hit.min)
                        .background(trimmed.isEmpty ? DS.ColorToken.borderStrong : DS.ColorToken.accent)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
                }
                .buttonStyle(.plain)
                .disabled(trimmed.isEmpty || isSubmitting)
            }
            .padding(.horizontal, DS.Space.s3)
            .background(DS.ColorToken.surface)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous)
                    .stroke(isFocused ? DS.ColorToken.accent : DS.ColorToken.border, lineWidth: DS.Layout.hairline)
            )

            if !trimmed.isEmpty {
                HStack(spacing: DS.Space.s2) {
                    Text(parsed.typeLabel)
                        .font(DS.Font.caption)
                        .fontWeight(.semibold)
                        .foregroundStyle(parsed.kind.tokenColor)
                        .padding(.horizontal, DS.Space.s2)
                        .padding(.vertical, 2)
                        .background(parsed.kind.tokenSoftColor)
                        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
                        .accessibilityLabel("解析类型：\(parsed.typeLabel)")
                    Text(parsed.summary)
                        .font(DS.Font.caption)
                        .foregroundStyle(DS.ColorToken.textSecondary)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    if !parsed.title.isEmpty {
                        Text("标题：\(parsed.title)")
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .lineLimit(1)
                    }
                }
                .padding(.horizontal, DS.Space.s1)
                .transition(.opacity)
            }
        }
        .padding(.horizontal, DS.Layout.pagePadding)
        .padding(.vertical, DS.Space.s2)
        .background(DS.ColorToken.bgBase)
        .onAppear {
            if autoFocus {
                DispatchQueue.main.async {
                    isFocused = true
                }
            }
        }
    }

    private func submit() {
        let value = trimmed
        guard !value.isEmpty, !isSubmitting else { return }
        isSubmitting = true
        if let onSubmit {
            onSubmit(value)
            text = ""
            isSubmitting = false
            return
        }
        Task { @MainActor in
            _ = await model.submitQuickInput(value)
            text = ""
            isSubmitting = false
        }
    }
}

/// 带边框的独立快速输入卡片（macOS 浮窗 / Sheet 用）。
public struct QuickInputCard: View {
    @ObservedObject public var model: AppModel
    @Binding public var text: String
    public var onClose: (() -> Void)?

    public init(model: AppModel, text: Binding<String>, onClose: (() -> Void)? = nil) {
        self.model = model
        self._text = text
        self.onClose = onClose
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack {
                Text("快速输入")
                    .font(DS.Font.subtitle)
                    .foregroundStyle(DS.ColorToken.textPrimary)
                Spacer()
                Button("关闭") { onClose?() }
                    .font(DS.Font.body)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .frame(minHeight: DS.Hit.min)
            }
            QuickInputBar(model: model, text: $text, autoFocus: true)
                .padding(.horizontal, -DS.Layout.pagePadding)
                .padding(.vertical, -DS.Space.s2)
            Text("支持：待办 / 备忘 / 日程 / 记账 / 订阅；日期：明天、下周三、5月3日、3天后；时间：14:00、下午3点；金额：¥35、35元；标签：#工作")
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textMuted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(DS.Space.s4)
        .frame(minWidth: 520)
        .background(DS.ColorToken.surface)
    }
}
