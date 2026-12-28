import AppKit
import MarkdownUI
import SwiftUI

/// The app's look in one place: a palette that follows light and dark mode,
/// a type scale, spacing, and the small components every view shares. The
/// window draws its own surfaces instead of the system's, so it reads as
/// one product: near-black in dark mode, soft white in light mode, one blue
/// for primary actions, and Lasagna's tomato only for the brand mark.
enum Theme {
    // Spacing.
    static let small: CGFloat = 8
    static let medium: CGFloat = 12
    static let large: CGFloat = 16

    // Layout. The sidebar's and details panel's widths are the user's to
    // drag: see PaneWidth.
    static let chatWidth: CGFloat = 736
    static let topBar: CGFloat = 52

    // Type.
    static var sectionTitle: Font { Font.ui(size: 11, weight: .semibold) }
    static var meta: Font { Font.ui(size: 12) }
    static var mono: Font { Font.ui(size: 12, design: .monospaced) }
    static var body: Font { Font.ui(size: 14) }
    static var title: Font { Font.ui(size: 14, weight: .medium) }

    /// A corner radius under the theme: none for square themes.
    static func r(_ radius: CGFloat) -> CGFloat { ThemeStore.shared.traits.square ? 0 : radius }

    /// Whether the theme gives cards, buttons and the selected row raised
    /// 3D edges.
    static var bevel: Bool { ThemeStore.shared.traits.bevel }
}

extension Font {
    /// The app's UI font at a size: the system font, or the theme's own
    /// family, or monospaced throughout for a monospaced theme. A design
    /// asked for (monospaced code, the rounded badge) is kept.
    static func ui(size: CGFloat, weight: Font.Weight = .regular, design: Font.Design? = nil) -> Font {
        let t = ThemeStore.shared.traits
        if let family = t.family, design != .monospaced {
            return .custom(family, size: size).weight(weight)
        }
        if t.mono, design == nil {
            return .system(size: size, weight: weight, design: .monospaced)
        }
        return .system(size: size, weight: weight, design: design)
    }
}

/// A borderless menu. AppKit draws such a menu's label itself, in the
/// system font, so in a theme with a font of its own SwiftUI draws the
/// label instead, in the theme's font. Lasagna keeps AppKit's.
struct ThemedMenuStyle: ViewModifier {
    func body(content: Content) -> some View {
        let t = ThemeStore.shared.traits
        if t.family != nil || t.mono {
            content.menuStyle(.button).buttonStyle(.plain)
        } else {
            content.menuStyle(.borderlessButton)
        }
    }
}

/// A capsule, or a plain rectangle in a square theme.
struct Pill: InsettableShape {
    var square = ThemeStore.shared.traits.square
    var inset: CGFloat = 0

    func path(in rect: CGRect) -> Path {
        let r = rect.insetBy(dx: inset, dy: inset)
        return square ? Path(r) : Capsule().path(in: r)
    }

    func inset(by amount: CGFloat) -> Pill { Pill(square: square, inset: inset + amount) }
}

/// Windows 95's raised edge: a light line along the top and left, a dark
/// one along the bottom and right.
struct Bevel: View {
    var pressed = false
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let light = scheme == .dark ? Color.white.opacity(0.35) : Color.white
        let dark = scheme == .dark ? Color.black.opacity(0.8) : Color(hex: 0x404040)
        let mid = scheme == .dark ? Color.black.opacity(0.4) : Color(hex: 0x808080)
        let (tl, br) = pressed ? (dark, light) : (light, dark)
        GeometryReader { g in
            let w = g.size.width, h = g.size.height
            Path { p in
                p.move(to: CGPoint(x: 0.5, y: h)); p.addLine(to: CGPoint(x: 0.5, y: 0.5)); p.addLine(to: CGPoint(x: w, y: 0.5))
            }.stroke(tl, lineWidth: 1)
            Path { p in
                p.move(to: CGPoint(x: 0, y: h - 0.5)); p.addLine(to: CGPoint(x: w - 0.5, y: h - 0.5)); p.addLine(to: CGPoint(x: w - 0.5, y: 0))
            }.stroke(br, lineWidth: 1)
            Path { p in
                p.move(to: CGPoint(x: 1, y: h - 1.5)); p.addLine(to: CGPoint(x: w - 1.5, y: h - 1.5)); p.addLine(to: CGPoint(x: w - 1.5, y: 1))
            }.stroke(pressed ? Color.clear : mid, lineWidth: 1)
        }
        .allowsHitTesting(false)
    }
}

extension View {
    /// The theme's title bar behind a header, when it has one.
    @ViewBuilder func titleBar() -> some View {
        if let bg = Palette.titleBG {
            background {
                LinearGradient(colors: [bg, Palette.titleBG2 ?? bg], startPoint: .leading, endPoint: .trailing)
                if Palette.newsprint { Newsprint() }
            }
        } else {
            self
        }
    }
}

extension Color {
    /// A colour with a value for each appearance, resolved when drawn.
    init(light: NSColor, dark: NSColor) {
        self.init(nsColor: NSColor(name: nil) { a in
            a.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? dark : light
        })
    }

    init(hex: UInt32, alpha: CGFloat = 1) {
        self.init(nsColor: NSColor(hex: hex, alpha: alpha))
    }
}

extension NSColor {
    convenience init(hex: UInt32, alpha: CGFloat = 1) {
        self.init(srgbRed: CGFloat((hex >> 16) & 0xff) / 255, green: CGFloat((hex >> 8) & 0xff) / 255,
                  blue: CGFloat(hex & 0xff) / 255, alpha: alpha)
    }
}

/// The palette: the current theme's colours (ThemeStore), each resolving
/// light or dark when drawn. Lasagna's dark values follow T3 Code's tokens
/// (black canvas, a card a step above it, white hairlines at 8%); its light
/// values are zinc. Reading a token in a view's body makes the view redraw
/// when the theme changes.
enum Palette {
    private static var p: ResolvedPalette { ThemeStore.shared.palette }
    static var newsprint: Bool { p.id == "nyc" }
    static var canvas: Color { p.canvas }
    static var sidebar: Color { p.sidebar }
    static var card: Color { p.card }
    static var raised: Color { p.raised }
    static var hover: Color { p.hover }
    static var selected: Color { p.selected }
    static var border: Color { p.border }
    static var input: Color { p.input }
    static var text: Color { p.text }
    static var text2: Color { p.text2 }
    static var muted: Color { p.muted }
    static var faint: Color { p.faint }
    static var primary: Color { p.primary }
    /// Text on a primary fill.
    static var onPrimary: Color { p.onPrimary }
    static var warning: Color { p.warning }
    static var success: Color { p.success }
    static var danger: Color { p.danger }
    static var dangerSurface: Color { p.dangerSurface }
    static var merged: Color { p.merged }
    /// Build boxes: commands that ran on one, and a work building there.
    static var box: Color { p.box }
    static var node: Color { p.node }
    /// A diff's added and removed lines.
    static var addBG: Color { p.addBG }
    static var delBG: Color { p.delBG }
    /// The selected row, and its text when the theme gives it its own.
    static var selBG: Color { p.selBG }
    static var selFG: Color { p.selFG }
    static var customSelection: Bool { p.customSelection }
    /// The theme's title bar, if it has one.
    static var titleBG: Color? { p.titleBG }
    static var titleBG2: Color? { p.titleBG2 }
    static var titleFG: Color? { p.titleFG }
    static var terminal: TerminalLook { p.terminal }
    /// The settings panes' list column, its selection and hover, and its
    /// text: the system's colours in Lasagna, the theme's in the others.
    static var pane: Color { p.id == "lasagna" ? Color(nsColor: .underPageBackgroundColor).opacity(0.5) : p.sidebar }
    static var accent: Color { p.id == "lasagna" ? .accentColor : p.primary }
    static var listHover: Color { p.id == "lasagna" ? Color.primary.opacity(0.05) : p.hover }
    static var label: Color { p.id == "lasagna" ? .primary : p.text }
    static let brand = Color(hex: 0xe2412b)
    /// The middle layer of the Lasagna mark.
    static let pasta = Color(hex: 0xf2b632)

    /// A repo badge's colour, steady for each repo name.
    static func repo(_ name: String) -> Color {
        let hues: [UInt32] = [0x2dd4bf, 0x818cf8, 0xf472b6, 0xfbbf24, 0x60a5fa, 0xa3e635, 0xfb923c]
        let sum = name.unicodeScalars.reduce(0) { $0 &+ Int($1.value) }
        return Color(hex: hues[sum % hues.count])
    }
}

/// A rounded surface with a hairline: cards, groups and the composer.
struct Surface: ViewModifier {
    var fill: Color = Palette.card
    var radius: CGFloat = 12
    var stroke: Color = Palette.border

    func body(content: Content) -> some View {
        let r = Theme.r(radius)
        content
            .background(fill, in: RoundedRectangle(cornerRadius: r, style: .continuous))
            .overlay {
                if Theme.bevel {
                    Bevel()
                } else {
                    RoundedRectangle(cornerRadius: r, style: .continuous).strokeBorder(stroke)
                }
            }
    }
}

extension View {
    func surface(_ fill: Color = Palette.card, radius: CGFloat = 12, stroke: Color = Palette.border) -> some View {
        modifier(Surface(fill: fill, radius: radius, stroke: stroke))
    }

    /// The old card call: a raised surface with padding.
    func card(_ tint: Color = Palette.warning) -> some View {
        padding(Theme.medium).surface(Palette.card, radius: 14)
    }
}

/// A repo's two-letter mark, in a colour of its own.
struct RepoBadge: View {
    let name: String
    var size: CGFloat = 16

    var body: some View {
        Text(WorkRow.initials(name))
            .font(.ui(size: size * 0.5, weight: .bold, design: .rounded))
            .foregroundStyle(Palette.repo(name))
            .frame(width: size, height: size)
            .background(Palette.repo(name).opacity(0.16), in: RoundedRectangle(cornerRadius: Theme.r(4), style: .continuous))
    }
}

/// A borderless icon button with a hover fill.
struct IconButton: View {
    let symbol: String
    let help: String
    var active = false
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.ui(size: 13, weight: .medium))
                .foregroundStyle(active ? Palette.text : Palette.muted)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
                .background(hovering || active ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(7)))
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(help)
        .accessibilityLabel(help)
    }
}

/// Buttons in the app's own style.
struct LasagnaButton: ButtonStyle {
    enum Kind { case primary, secondary, danger, quiet }
    var kind: Kind = .secondary
    var full = false

    func makeBody(configuration: Configuration) -> some View {
        Styled(style: self, configuration: configuration)
    }

    /// A view, so it can read whether the button is enabled: a disabled
    /// one is dimmed.
    private struct Styled: View {
        let style: LasagnaButton
        let configuration: Configuration
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            style.label(configuration).opacity(enabled ? 1 : 0.45)
        }
    }

    private func label(_ configuration: Configuration) -> some View {
        configuration.label
            .font(.ui(size: 13, weight: .semibold))
            .lineLimit(1)
            .padding(.horizontal, 14)
            .frame(height: 32)
            .frame(maxWidth: full ? .infinity : nil)
            .foregroundStyle(foreground)
            .background(background.opacity(configuration.isPressed ? 0.8 : 1),
                        in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
            .overlay {
                if Theme.bevel, kind != .quiet {
                    Bevel(pressed: configuration.isPressed)
                } else if kind == .secondary {
                    RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous).strokeBorder(Palette.input)
                }
            }
            .contentShape(Rectangle())
    }

    private var foreground: Color {
        switch kind {
        case .primary: Palette.onPrimary
        case .secondary: Palette.text
        case .danger: Palette.danger
        case .quiet: Palette.muted
        }
    }

    private var background: Color {
        switch kind {
        case .primary: Palette.primary
        case .secondary: Palette.card
        case .danger: Palette.dangerSurface
        case .quiet: .clear
        }
    }
}

/// A small label above a group: "Pull requests".
struct SectionLabel: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.ui(size: 12, weight: .medium))
            .foregroundStyle(Palette.muted)
    }
}

extension MarkdownUI.Theme {
    /// Agent replies: the app's type and colours, hairline tables, quiet
    /// code. No backgrounds of its own, so it sits on the canvas.
    /// Built once per look: it is the same for every reply until the
    /// theme changes. Reading the palette here keeps views that use it
    /// redrawing when it does.
    @MainActor static var lasagna: MarkdownUI.Theme {
        let key = LasagnaMarkdown.Key(palette: ThemeStore.shared.palette, traits: ThemeStore.shared.traits)
        if let (k, theme) = LasagnaMarkdown.cached, k == key { return theme }
        let theme = buildLasagna()
        LasagnaMarkdown.cached = (key, theme)
        return theme
    }

    private static func buildLasagna() -> MarkdownUI.Theme { MarkdownUI.Theme()
        .text {
            ForegroundColor(Palette.text)
            FontSize(14)
        }
        .code {
            FontFamilyVariant(.monospaced)
            FontSize(.em(0.88))
            ForegroundColor(Palette.text2)
            BackgroundColor(Palette.raised)
        }
        .strong { FontWeight(.semibold) }
        .link { ForegroundColor(Palette.primary) }
        .heading1 { c in c.label.textSelection(.enabled).markdownMargin(top: 18, bottom: 8).markdownTextStyle { FontWeight(.semibold); FontSize(.em(1.3)) } }
        .heading2 { c in c.label.textSelection(.enabled).markdownMargin(top: 16, bottom: 8).markdownTextStyle { FontWeight(.semibold); FontSize(.em(1.15)) } }
        .heading3 { c in c.label.textSelection(.enabled).markdownMargin(top: 14, bottom: 6).markdownTextStyle { FontWeight(.semibold) } }
        // Text is selectable block by block, not as a whole message: on macOS
        // a selectable container takes clicks meant for buttons inside it,
        // such as a code block's copy button. SwiftUI can't select across
        // blocks either way.
        .paragraph { c in
            c.label
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .relativeLineSpacing(.em(0.3))
                .markdownMargin(top: 0, bottom: 12)
        }
        .listItem { c in c.label.markdownMargin(top: .em(0.3)) }
        .blockquote { c in
            HStack(spacing: 0) {
                RoundedRectangle(cornerRadius: Theme.r(2)).fill(Palette.border).frame(width: 3)
                c.label.markdownTextStyle { ForegroundColor(Palette.muted) }.padding(.leading, 12)
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .codeBlock { c in CodeBlockView(configuration: c) }
        .table { c in
            c.label
                .fixedSize(horizontal: false, vertical: true)
                .markdownTableBorderStyle(.init(.horizontalBorders, color: Palette.border))
                .markdownTableBackgroundStyle(.alternatingRows(Color.clear, Color.clear))
                .markdownMargin(top: 4, bottom: 14)
        }
        .tableCell { c in
            c.label
                .textSelection(.enabled)
                .markdownTextStyle {
                    if c.row == 0 {
                        FontWeight(.semibold)
                        ForegroundColor(Palette.text)
                    } else {
                        ForegroundColor(Palette.text2)
                    }
                    BackgroundColor(nil)
                }
                .fixedSize(horizontal: false, vertical: true)
                .padding(.vertical, 9)
                .padding(.trailing, 24)
                .relativeLineSpacing(.em(0.2))
        }
    }
}

/// The cached Markdown theme and the look it was built for.
@MainActor
enum LasagnaMarkdown {
    struct Key: Equatable {
        var palette: ResolvedPalette
        var traits: ThemeTraits
    }

    static var cached: (Key, MarkdownUI.Theme)?
}

/// An action's error, in red, selectable so it can be copied.
struct ErrorText: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text)
            .font(.ui(size: 12))
            .foregroundStyle(Palette.danger)
            .textSelection(.enabled)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// A small filled circle telling a state by its colour.
struct StatusDot: View {
    let color: Color
    var size: CGFloat = 7

    var body: some View {
        Circle().fill(color).frame(width: size, height: size)
    }
}
