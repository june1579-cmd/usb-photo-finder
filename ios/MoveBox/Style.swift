import SwiftUI

/// 화면마다 하나뿐인 으뜸 단추.
struct Main: ButtonStyle {
    var quiet = false
    @Environment(\.theme) private var theme
    @Environment(\.isEnabled) private var on
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.headline).frame(maxWidth: .infinity).padding(.vertical, 14)
            .foregroundStyle(quiet ? theme.strong : theme.onMain)
            .background(quiet ? AnyShapeStyle(theme.wash) : AnyShapeStyle(theme.main), in: RoundedRectangle(cornerRadius: 10))
            .opacity(!on ? 0.45 : configuration.isPressed ? 0.8 : 1)
    }
}

/// 전체 가운데 얼마나 했는지 보이는 막대.
struct Tank: View {
    var parts: [(Double, Color)]
    var back: Color
    var height: CGFloat = 10
    var body: some View {
        GeometryReader { g in
            HStack(spacing: 0) { ForEach(parts.indices, id: \.self) { i in parts[i].1.frame(width: g.size.width * min(1, max(0, parts[i].0))) }; Spacer(minLength: 0) }.background(back)
        }
        .frame(height: height).clipShape(RoundedRectangle(cornerRadius: 2)).accessibilityHidden(true)
    }
}
