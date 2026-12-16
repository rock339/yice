import SwiftUI
import Foundation
#if canImport(UIKit)
import UIKit
public typealias PlatformImage = UIImage
#elseif canImport(AppKit)
import AppKit
public typealias PlatformImage = NSImage
#endif
import YiceDomain
import YiceProjection

// MARK: - 基础容器

public struct YiceCard<Content: View>: View {
    private let content: Content

    public init(@ViewBuilder content: () -> Content) {
        self.content = content()
    }

    public var body: some View {
        content
            .padding(DS.Layout.cardPadding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(DS.ColorToken.surface)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r3, style: .continuous)
                    .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
            )
    }
}

public struct SectionHeader: View {
    public let title: String
    public var count: Int?
    public var actionTitle: String?
    public var onAction: (() -> Void)?

    public init(title: String, count: Int? = nil, actionTitle: String? = nil, onAction: (() -> Void)? = nil) {
        self.title = title
        self.count = count
        self.actionTitle = actionTitle
        self.onAction = onAction
    }

    public var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: DS.Space.s2) {
            Text(title)
                .font(DS.Font.subtitle)
                .foregroundStyle(DS.ColorToken.textPrimary)
            if let count {
                Text("\(count)")
                    .font(DS.Font.number(12, weight: .semibold))
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .padding(.horizontal, DS.Space.s2)
                    .padding(.vertical, 2)
                    .background(DS.ColorToken.surfaceSubtle)
                    .clipShape(Capsule())
            }
            Spacer(minLength: 0)
            if let actionTitle, let onAction {
                Button(actionTitle, action: onAction)
                    .font(DS.Font.bodyMedium)
                    .foregroundStyle(DS.ColorToken.accent)
                    .frame(minHeight: DS.Hit.min)
            }
        }
        .frame(minHeight: 32)
    }
}

public struct TypeBadge: View {
    public let kind: EntryKind

    public init(kind: EntryKind) {
        self.kind = kind
    }

    public var body: some View {
        HStack(spacing: 3) {
            Image(systemName: kind.symbolName)
                .font(.system(size: 10, weight: .semibold))
            Text(kind.displayName)
                .font(DS.Font.caption)
        }
        .foregroundStyle(kind.tokenColor)
        .padding(.horizontal, DS.Space.s2)
        .padding(.vertical, 2)
        .background(kind.tokenSoftColor)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
    }
}

public struct TagChip: View {
    public let tag: String
    public var selected: Bool = false
    public var onTap: (() -> Void)?

    public init(tag: String, selected: Bool = false, onTap: (() -> Void)? = nil) {
        self.tag = tag
        self.selected = selected
        self.onTap = onTap
    }

    public var body: some View {
        let label = Text("#\(tag)")
            .font(DS.Font.caption)
            .foregroundStyle(selected ? DS.ColorToken.onAccent : DS.ColorToken.textSecondary)
            .padding(.horizontal, DS.Space.s2)
            .frame(minHeight: onTap == nil ? 24 : DS.Hit.min)
            .background(selected ? DS.ColorToken.accent : DS.ColorToken.surfaceSubtle)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r1, style: .continuous))
        if let onTap {
            Button(action: onTap) { label }
                .buttonStyle(.plain)
        } else {
            label
        }
    }
}

public struct EmptyStateView: View {
    public let symbol: String
    public let title: String
    public let message: String?

    public init(symbol: String, title: String, message: String? = nil) {
        self.symbol = symbol
        self.title = title
        self.message = message
    }

    public var body: some View {
        VStack(spacing: DS.Space.s3) {
            Image(systemName: symbol)
                .font(.system(size: 26, weight: .regular))
                .foregroundStyle(DS.ColorToken.textMuted)
            Text(title)
                .font(DS.Font.bodyMedium)
                .foregroundStyle(DS.ColorToken.textPrimary)
            if let message {
                Text(message)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 120)
        .padding(DS.Space.s4)
    }
}

public struct SummaryCard: View {
    public let label: String
    public let value: String
    public var caption: String?
    public var tone: Color = DS.ColorToken.textPrimary

    public init(label: String, value: String, caption: String? = nil, tone: Color = DS.ColorToken.textPrimary) {
        self.label = label
        self.value = value
        self.caption = caption
        self.tone = tone
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s1) {
            Text(label)
                .font(DS.Font.caption)
                .foregroundStyle(DS.ColorToken.textSecondary)
            Text(value)
                .font(DS.Font.number(20, weight: .bold))
                .foregroundStyle(tone)
                .lineLimit(1)
                .minimumScaleFactor(0.7)
            if let caption {
                Text(caption)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.textMuted)
            }
        }
        .padding(DS.Space.s3)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(DS.ColorToken.surface)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
        )
    }
}

// MARK: - 搜索高亮文本

public struct HighlightedText: View {
    public let segments: [HighlightSegment]
    public var font: Font
    public var baseColor: Color
    public var lineLimit: Int?

    public init(
        segments: [HighlightSegment],
        font: Font = DS.Font.body,
        baseColor: Color = DS.ColorToken.textPrimary,
        lineLimit: Int? = nil
    ) {
        self.segments = segments
        self.font = font
        self.baseColor = baseColor
        self.lineLimit = lineLimit
    }

    public var body: some View {
        Text(attributed)
            .lineLimit(lineLimit)
    }

    private var attributed: AttributedString {
        var output = AttributedString()
        for segment in segments {
            var part = AttributedString(segment.text)
            part.font = segment.isHighlighted ? font.bold() : font
            part.foregroundColor = segment.isHighlighted ? DS.ColorToken.accentHover : baseColor
            if segment.isHighlighted {
                part.backgroundColor = DS.ColorToken.accentSoft
            }
            output.append(part)
        }
        return output
    }
}

// MARK: - 条目行（流 / 列表共用）

public struct FlowRowView: View {
    public let entry: Entry
    public var showsSelection: Bool = false
    public var isSelected: Bool = false
    public var showTypeBadge: Bool = true
    public var onSelect: (() -> Void)?
    public var onToggleComplete: (() -> Void)?

    public init(
        entry: Entry,
        showsSelection: Bool = false,
        isSelected: Bool = false,
        showTypeBadge: Bool = true,
        onSelect: (() -> Void)? = nil,
        onToggleComplete: (() -> Void)? = nil
    ) {
        self.entry = entry
        self.showsSelection = showsSelection
        self.isSelected = isSelected
        self.showTypeBadge = showTypeBadge
        self.onSelect = onSelect
        self.onToggleComplete = onToggleComplete
    }

    public var body: some View {
        HStack(alignment: .center, spacing: DS.Space.s3) {
            leadingControl
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: DS.Space.s2) {
                    Text(entry.title.isEmpty ? "未命名\(entry.kind.displayName)" : entry.title)
                        .font(DS.Font.bodyMedium)
                        .foregroundStyle(entry.isCompleted ? DS.ColorToken.textMuted : DS.ColorToken.textPrimary)
                        .strikethrough(entry.isCompleted, color: DS.ColorToken.textMuted)
                        .lineLimit(1)
                    if entry.isImportant {
                        Image(systemName: "star.fill")
                            .font(.system(size: 10))
                            .foregroundStyle(DS.ColorToken.warning)
                    }
                }
                HStack(spacing: DS.Space.s2) {
                    if let time = timelineLabel {
                        Text(time)
                            .font(DS.Font.number(12))
                            .foregroundStyle(DS.ColorToken.textSecondary)
                    }
                    if let secondary = secondaryText {
                        Text(secondary)
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textSecondary)
                            .lineLimit(1)
                    }
                    if !entry.tags.isEmpty {
                        Text(entry.tags.map { "#" + $0 }.joined(separator: " "))
                            .font(DS.Font.caption)
                            .foregroundStyle(DS.ColorToken.textMuted)
                            .lineLimit(1)
                    }
                }
                if showTypeBadge {
                    TypeBadge(kind: entry.kind)
                }
            }
            Spacer(minLength: DS.Space.s2)
            trailingContent
        }
        .padding(.horizontal, DS.Space.s3)
        .padding(.vertical, DS.Space.s2)
        .frame(minHeight: DS.Hit.rowMin)
        .background(isSelected ? DS.ColorToken.accentSoft : DS.ColorToken.surface)
        .contentShape(Rectangle())
        .onTapGesture {
            onSelect?()
        }
    }

    @ViewBuilder
    private var leadingControl: some View {
        if showsSelection {
            Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                .font(.system(size: 22))
                .foregroundStyle(isSelected ? DS.ColorToken.accent : DS.ColorToken.borderStrong)
                .frame(width: DS.Hit.min, height: DS.Hit.min)
        } else if entry.kind == .todo, let onToggleComplete {
            Button(action: onToggleComplete) {
                Image(systemName: entry.isCompleted ? "checkmark.circle.fill" : "circle")
                    .font(.system(size: 22))
                    .foregroundStyle(entry.isCompleted ? DS.ColorToken.accent : DS.ColorToken.borderStrong)
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(entry.isCompleted ? "恢复待办" : "完成待办")
        } else {
            ZStack {
                RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                    .fill(entry.kind.tokenSoftColor)
                Image(systemName: entry.kind.symbolName)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(entry.kind.tokenColor)
            }
            .frame(width: 32, height: 32)
        }
    }

    @ViewBuilder
    private var trailingContent: some View {
        if let amount = entry.amountMinor {
            let signed = entry.kind == .ledger
            let payloadKind: TransactionKind? = {
                if case .ledger(let payload) = entry.payload { return payload.kind }
                return nil
            }()
            let prefix = payloadKind == .income ? "+" : (payloadKind == .expense ? "-" : "")
            Text(prefix + MoneyText.format(minor: amount, currencyCode: entry.currencyCode ?? "CNY"))
                .font(DS.Font.number(14, weight: .semibold))
                .foregroundStyle(payloadKind == .income ? DS.ColorToken.success : (signed ? DS.ColorToken.textPrimary : DS.ColorToken.textPrimary))
                .lineLimit(1)
        } else if let date = entry.timelineDate, entry.kind == .event {
            Text(DateText.time(date))
                .font(DS.Font.number(12, weight: .medium))
                .foregroundStyle(DS.ColorToken.textSecondary)
        }
    }

    private var timelineLabel: String? {
        guard let date = entry.timelineDate else { return nil }
        switch entry.kind {
        case .event:
            return DateText.time(date)
        case .todo:
            return DateText.relative(date)
        case .subscription:
            let key = DayKey(date: date)
            return "\(key.month)月\(key.day)日"
        default:
            return nil
        }
    }

    private var secondaryText: String? {
        switch entry.payload {
        case .todo(let payload):
            return payload.listName ?? entry.listName
        case .memo(let payload):
            return payload.body.isEmpty ? nil : payload.body
        case .event(let payload):
            return payload.location
        case .ledger(let payload):
            return payload.categoryName ?? payload.payee
        case .subscription(let payload):
            return payload.vendor ?? payload.cycle.displayName
        }
    }
}

// MARK: - 撤销条

public struct UndoBannerView: View {
    public let label: String
    public let onUndo: () -> Void
    public let onDismiss: () -> Void

    public init(label: String, onUndo: @escaping () -> Void, onDismiss: @escaping () -> Void) {
        self.label = label
        self.onUndo = onUndo
        self.onDismiss = onDismiss
    }

    public var body: some View {
        HStack(spacing: DS.Space.s3) {
            Text(label)
                .font(DS.Font.body)
                .foregroundStyle(DS.ColorToken.textPrimary)
                .lineLimit(1)
            Spacer(minLength: 0)
            Button("撤销", action: onUndo)
                .font(DS.Font.bodyMedium)
                .foregroundStyle(DS.ColorToken.accent)
                .frame(minWidth: DS.Hit.min, minHeight: DS.Hit.min)
            Button(action: onDismiss) {
                Image(systemName: "xmark")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(DS.ColorToken.textSecondary)
                    .frame(width: DS.Hit.min, height: DS.Hit.min)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("关闭撤销提示")
        }
        .padding(.leading, DS.Space.s4)
        .background(DS.ColorToken.surface)
        .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                .stroke(DS.ColorToken.borderStrong, lineWidth: DS.Layout.hairline)
        )
    }
}

// MARK: - 图片展示

extension Image {
    init?(platformImage: PlatformImage) {
        #if canImport(UIKit)
        self.init(uiImage: platformImage)
        #elseif canImport(AppKit)
        self.init(nsImage: platformImage)
        #else
        return nil
        #endif
    }
}

public struct AttachmentGalleryView: View {
    public let attachmentIDs: [String]
    @ObservedObject public var model: AppModel
    public var editable: Bool = false
    public var onRemove: ((String) -> Void)?

    public init(
        attachmentIDs: [String],
        model: AppModel,
        editable: Bool = false,
        onRemove: ((String) -> Void)? = nil
    ) {
        self.attachmentIDs = attachmentIDs
        self.model = model
        self.editable = editable
        self.onRemove = onRemove
    }

    public var body: some View {
        let items = attachmentIDs.compactMap { id in model.attachments.first { $0.id == id } }
        if !items.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: DS.Space.s2) {
                    ForEach(items) { attachment in
                        AttachmentThumbnailView(attachment: attachment, model: model, editable: editable, onRemove: onRemove)
                    }
                }
            }
        }
    }
}

public struct AttachmentThumbnailView: View {
    public let attachment: Attachment
    @ObservedObject public var model: AppModel
    public var editable: Bool
    public var onRemove: ((String) -> Void)?
    @State private var imageData: Data?

    public init(
        attachment: Attachment,
        model: AppModel,
        editable: Bool = false,
        onRemove: ((String) -> Void)? = nil
    ) {
        self.attachment = attachment
        self.model = model
        self.editable = editable
        self.onRemove = onRemove
    }

    public var body: some View {
        ZStack(alignment: .topTrailing) {
            Group {
                if let imageData, let platform = PlatformImage(data: imageData), let image = Image(platformImage: platform) {
                    image
                        .resizable()
                        .scaledToFill()
                } else {
                    Rectangle()
                        .fill(DS.ColorToken.surfaceSubtle)
                        .overlay(
                            Image(systemName: "photo")
                                .foregroundStyle(DS.ColorToken.textMuted)
                        )
                }
            }
            .frame(width: 88, height: 88)
            .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous)
                    .stroke(DS.ColorToken.border, lineWidth: DS.Layout.hairline)
            )
            if editable, let onRemove {
                Button {
                    onRemove(attachment.id)
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 18))
                        .foregroundStyle(DS.ColorToken.textSecondary)
                        .background(DS.ColorToken.surface.clipShape(Circle()))
                        .frame(width: DS.Hit.min, height: DS.Hit.min)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("移除图片")
            }
        }
        .task(id: attachment.id) {
            imageData = await model.imageData(for: attachment.id)
        }
    }
}

// MARK: - 批量操作条

public struct MultiSelectBar: View {
    public let count: Int
    public var onComplete: () -> Void
    public var onDelete: () -> Void
    public var onToggleImportant: () -> Void
    public var onAddTag: () -> Void
    public var onCancel: () -> Void

    public init(
        count: Int,
        onComplete: @escaping () -> Void,
        onDelete: @escaping () -> Void,
        onToggleImportant: @escaping () -> Void,
        onAddTag: @escaping () -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.count = count
        self.onComplete = onComplete
        self.onDelete = onDelete
        self.onToggleImportant = onToggleImportant
        self.onAddTag = onAddTag
        self.onCancel = onCancel
    }

    public var body: some View {
        HStack(spacing: DS.Space.s2) {
            Text("已选 \(count) 项")
                .font(DS.Font.number(14, weight: .semibold))
                .foregroundStyle(DS.ColorToken.textPrimary)
            Spacer(minLength: 0)
            batchButton("完成", icon: "checkmark.circle", action: onComplete)
            batchButton("重要", icon: "star", action: onToggleImportant)
            batchButton("标签", icon: "tag", action: onAddTag)
            batchButton("删除", icon: "trash", action: onDelete, destructive: true)
            Button("取消", action: onCancel)
                .font(DS.Font.body)
                .foregroundStyle(DS.ColorToken.textSecondary)
                .frame(minHeight: DS.Hit.min)
        }
        .padding(.horizontal, DS.Space.s4)
        .padding(.vertical, DS.Space.s2)
        .background(DS.ColorToken.surface)
        .overlay(alignment: .top) {
            Rectangle()
                .fill(DS.ColorToken.border)
                .frame(height: DS.Layout.hairline)
        }
        .disabled(count == 0)
    }

    private func batchButton(_ title: String, icon: String, action: @escaping () -> Void, destructive: Bool = false) -> some View {
        Button(action: action) {
            HStack(spacing: 4) {
                Image(systemName: icon)
                    .font(.system(size: 12, weight: .semibold))
                Text(title)
                    .font(DS.Font.body)
            }
            .foregroundStyle(destructive ? DS.ColorToken.danger : DS.ColorToken.textPrimary)
            .padding(.horizontal, DS.Space.s2)
            .frame(minHeight: DS.Hit.min)
        }
        .buttonStyle(.plain)
    }
}
