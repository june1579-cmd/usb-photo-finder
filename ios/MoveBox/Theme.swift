import SwiftUI
import UIKit

/// 고를 수 있는 다섯 가지 색상. PC 의 무브박스와 같은 색이다. phone 은 아직 아이폰에만 있는 것, drive 는 안전하게 보관한 것.
struct Theme: Equatable {
    let deep, deepLine, deepDim, other, todo, done, drive, strong, wash, phone, phoneWash, page, panel, line, ink, dim, bad, main, onMain: Color

    private static func c(_ light: UInt32, _ dark: UInt32) -> Color {
        func u(_ v: UInt32) -> UIColor { UIColor(red: CGFloat(v >> 16) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1) }
        return Color(uiColor: UIColor { $0.userInterfaceStyle == .dark ? u(dark) : u(light) })
    }

    static let names = ["sea", "night", "forest", "plum", "mono"]
    static let all: [String: Theme] = [
        "sea": Theme(
            deep: c(0x073B40, 0x052A2E), deepLine: c(0x2B6469, 0x245257), deepDim: c(0xA9CBCA, 0x96BCBB), other: c(0x55807F, 0x5F8587),
            todo: c(0xF0A43A, 0xF0A43A), done: c(0x2FBCAC, 0x2FBCAC), drive: c(0x0F9184, 0x2BB5A5), strong: c(0x00685F, 0x35C4B3),
            wash: c(0xDCEFEC, 0x12403F), phone: c(0xD98410, 0xE79A2C), phoneWash: c(0xFBE9CB, 0x453313), page: c(0xFFFFFF, 0x0D2023),
            panel: c(0xF1F6F5, 0x142C2F), line: c(0xD3DFDD, 0x2A4649), ink: c(0x0F2A2D, 0xE6F1F0), dim: c(0x516A6C, 0x9DB7B7),
            bad: c(0xB3261E, 0xFF9A90), main: c(0x00685F, 0x0B7A70), onMain: c(0xFFFFFF, 0xFFFFFF)),
        "night": Theme(
            deep: c(0x181E54, 0x12163F), deepLine: c(0x454D92, 0x3A4183), deepDim: c(0xBCC2EA, 0xA9B0DC), other: c(0x646CA8, 0x6A72AB),
            todo: c(0xFFC93D, 0xFFC93D), done: c(0x829DFF, 0x829DFF), drive: c(0x4A63E0, 0x8098FF), strong: c(0x3348C0, 0x9AACFF),
            wash: c(0xE4E8FB, 0x272F66), phone: c(0xC98A00, 0xE6B43A), phoneWash: c(0xFCEFC6, 0x44380F), page: c(0xFFFFFF, 0x0F1124),
            panel: c(0xF3F4FB, 0x171A33), line: c(0xD6D9EC, 0x30355B), ink: c(0x161A3D, 0xEAECFA), dim: c(0x585E85, 0xA5AACE),
            bad: c(0xB3261E, 0xFF9A90), main: c(0x3348C0, 0x4257D6), onMain: c(0xFFFFFF, 0xFFFFFF)),
        "forest": Theme(
            deep: c(0x183D26, 0x0F2B19), deepLine: c(0x426F51, 0x335C40), deepDim: c(0xB6D2BD, 0xA3C4AC), other: c(0x5F8A6E, 0x628A6F),
            todo: c(0xFFA3BA, 0xFFA3BA), done: c(0x5CC07A, 0x5CC07A), drive: c(0x23803F, 0x4FB86D), strong: c(0x1B6632, 0x6FD08A),
            wash: c(0xDFF0E3, 0x1A4128), phone: c(0xDE7596, 0xF29AB3), phoneWash: c(0xFBE3EA, 0x4C2432), page: c(0xFFFFFF, 0x0D1911),
            panel: c(0xF2F7F3, 0x14251A), line: c(0xD3E0D6, 0x2A4332), ink: c(0x12291A, 0xE8F3EA), dim: c(0x4F6B57, 0xA0B8A6),
            bad: c(0xB3261E, 0xFF9A90), main: c(0x1B6632, 0x22783C), onMain: c(0xFFFFFF, 0xFFFFFF)),
        "plum": Theme(
            deep: c(0x4A163E, 0x36102D), deepLine: c(0x7D4270, 0x68375C), deepDim: c(0xE2BFD8, 0xD3AAC8), other: c(0x8D5F80, 0x7A4F6E),
            todo: c(0xFFBE6B, 0xFFBE6B), done: c(0xDF6FBD, 0xDF6FBD), drive: c(0xA52A83, 0xD766B5), strong: c(0x861D69, 0xEC9AD3),
            wash: c(0xF8E2F1, 0x4D2042), phone: c(0xDC8A1C, 0xF0A850), phoneWash: c(0xFDECD3, 0x493310), page: c(0xFFFFFF, 0x1C0E18),
            panel: c(0xFAF4F8, 0x291724), line: c(0xE6D5E0, 0x4A3043), ink: c(0x32102A, 0xF6EAF2), dim: c(0x755A6D, 0xC1A4B7),
            bad: c(0xB3261E, 0xFF9A90), main: c(0x861D69, 0x9C2F7E), onMain: c(0xFFFFFF, 0xFFFFFF)),
        "mono": Theme(
            deep: c(0x222222, 0x0A0A0A), deepLine: c(0x5A5A5A, 0x4A4A4A), deepDim: c(0xC6C6C6, 0xB8B8B8), other: c(0x666666, 0x5C5C5C),
            todo: c(0xFFFFFF, 0xFFFFFF), done: c(0xA6A6A6, 0xA0A0A0), drive: c(0x454545, 0xD6D6D6), strong: c(0x1F1F1F, 0xECECEC),
            wash: c(0xE6E6E6, 0x3B3B3B), phone: c(0x979797, 0x858585), phoneWash: c(0xECECEC, 0x2E2E2E), page: c(0xFFFFFF, 0x161616),
            panel: c(0xF4F4F4, 0x202020), line: c(0xD9D9D9, 0x3A3A3A), ink: c(0x161616, 0xF0F0F0), dim: c(0x5C5C5C, 0xABABAB),
            bad: c(0xB3261E, 0xFF9A90), main: c(0x1F1F1F, 0xECECEC), onMain: c(0xFFFFFF, 0x141414)),
    ]
    static func called(_ n: String) -> Theme { all[n] ?? all["sea"]! }
    static func title(_ n: String) -> String {
        switch n {
        case "night": return t("밤하늘", "Night")
        case "forest": return t("숲", "Forest")
        case "plum": return t("자두", "Plum")
        case "mono": return t("흑백", "Mono")
        default: return t("바다", "Sea")
        }
    }
}

private struct ThemeKey: EnvironmentKey { static let defaultValue = Theme.called("sea") }
extension EnvironmentValues { var theme: Theme { get { self[ThemeKey.self] } set { self[ThemeKey.self] = newValue } } }
