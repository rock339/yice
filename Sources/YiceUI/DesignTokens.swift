import SwiftUI

/// `--ds-*` 设计变量到 SwiftUI 常量的唯一映射点。
/// 约束：禁止渐变 / 玻璃拟态 / 3D；所有可点击控件命中区 ≥ 44pt；数字使用等宽数字。
public enum DS {
    public enum ColorToken {
        public static let bgBase = Color(hex: 0xF6F7F9)
        public static let surface = Color(hex: 0xFFFFFF)
        public static let surfaceSubtle = Color(hex: 0xF9FAFB)
        public static let surfaceHover = Color(hex: 0xF2F4F7)
        public static let textPrimary = Color(hex: 0x171A1F)
        public static let textSecondary = Color(hex: 0x5F6672)
        public static let textMuted = Color(hex: 0x8A919D)
        public static let border = Color(hex: 0xE3E6EA)
        public static let borderStrong = Color(hex: 0xD4D8DE)
        public static let accent = Color(hex: 0x1688F8)
        public static let accentHover = Color(hex: 0x0877E6)
        public static let accentSoft = Color(hex: 0xEAF4FF)
        public static let onAccent = Color(hex: 0xFFFFFF)
        public static let danger = Color(hex: 0xA4262C)
        public static let dangerSoft = Color(hex: 0xFDEAEA)
        public static let dangerHover = Color(hex: 0x8E1F24)
        public static let warning = Color(hex: 0x986F0B)
        public static let warningSoft = Color(hex: 0xFFF8E6)
        public static let success = Color(hex: 0x2F7D32)
        public static let successSoft = Color(hex: 0xE8F5E9)

        /// 日历 / 图层的纯色标识（取自现有语义色，不引入新色板）。
        public static func layer(_ layer: CalendarLayer) -> Color {
            switch layer {
            case .todo: return accent
            case .event: return warning
            case .memo: return textSecondary
            case .ledger: return success
            case .subscription: return danger
            }
        }
    }

    public enum Space {
        public static let s1: CGFloat = 4
        public static let s2: CGFloat = 8
        public static let s3: CGFloat = 12
        public static let s4: CGFloat = 16
        public static let s6: CGFloat = 24
        public static let s8: CGFloat = 32
        public static let s10: CGFloat = 40
        public static let s12: CGFloat = 48
    }

    public enum Radius {
        public static let r1: CGFloat = 4
        public static let r2: CGFloat = 8
        public static let r3: CGFloat = 12
        public static let r4: CGFloat = 16
    }

    public enum Font {
        public static let caption: SwiftUI.Font = .system(size: 12, weight: .regular)
        public static let body: SwiftUI.Font = .system(size: 14, weight: .regular)
        public static let bodyMedium: SwiftUI.Font = .system(size: 14, weight: .medium)
        public static let subtitle: SwiftUI.Font = .system(size: 16, weight: .semibold)
        public static let title: SwiftUI.Font = .system(size: 20, weight: .bold)
        public static let display: SwiftUI.Font = .system(size: 32, weight: .bold)

        /// 金额 / 计数等数字统一等宽。
        public static func number(_ size: CGFloat = 14, weight: SwiftUI.Font.Weight = .medium) -> SwiftUI.Font {
            SwiftUI.Font.system(size: size, weight: weight).monospacedDigit()
        }
    }

    public enum Hit {
        public static let min: CGFloat = 44
        public static let topBarControl: CGFloat = 44
        public static let rowMin: CGFloat = 52
        public static let icon: CGFloat = 24
    }

    public enum Layout {
        public static let pagePadding: CGFloat = 16
        public static let cardPadding: CGFloat = 16
        public static let sidebarWidth: CGFloat = 240
        public static let listWidth: CGFloat = 360
        public static let detailWidth: CGFloat = 420
        public static let hairline: CGFloat = 1
    }
}

extension Color {
    /// 由 `--ds-*` 的十六进制色值初始化。
    public init(hex: UInt32, opacity: Double = 1) {
        let red = Double((hex >> 16) & 0xFF) / 255.0
        let green = Double((hex >> 8) & 0xFF) / 255.0
        let blue = Double(hex & 0xFF) / 255.0
        self.init(.sRGB, red: red, green: green, blue: blue, opacity: opacity)
    }

    public init?(hexString: String) {
        var value = hexString.trimmingCharacters(in: .whitespacesAndNewlines)
        if value.hasPrefix("#") { value.removeFirst() }
        guard value.count == 6, let hex = UInt32(value, radix: 16) else { return nil }
        self.init(hex: hex)
    }
}

extension View {
    /// 跨平台关闭自动首字母大写/纠错（iOS 有 textInputAutocapitalization，macOS 没有）。
    public func yicePlainInput() -> some View {
        #if os(iOS)
        return self
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
        #else
        return self.autocorrectionDisabled()
        #endif
    }
}

extension EntryKind {
    public var tokenColor: Color {
        switch self {
        case .todo: return DS.ColorToken.accent
        case .memo: return DS.ColorToken.textSecondary
        case .event: return DS.ColorToken.warning
        case .ledger: return DS.ColorToken.success
        case .subscription: return DS.ColorToken.danger
        }
    }

    public var tokenSoftColor: Color {
        switch self {
        case .todo: return DS.ColorToken.accentSoft
        case .memo: return DS.ColorToken.surfaceSubtle
        case .event: return DS.ColorToken.warningSoft
        case .ledger: return DS.ColorToken.successSoft
        case .subscription: return DS.ColorToken.dangerSoft
        }
    }
}
