import SwiftUI

/// A doc's mark in the Docs list: small marks drawn here in each service's
/// colour (Claude artifacts, Confluence pages, Google Docs, Sheets and
/// Slides), and a plain link for anything else.
struct DocIcon: View {
    let kind: String?
    let url: String
    var size: CGFloat = 12

    static let claude = Color(red: 0.85, green: 0.47, blue: 0.34)
    static let confluence = Color(red: 0.09, green: 0.41, blue: 0.86)
    static let docs = Color(red: 0.26, green: 0.52, blue: 0.96)
    static let sheets = Color(red: 0.06, green: 0.62, blue: 0.35)
    static let slides = Color(red: 0.96, green: 0.71, blue: 0.0)

    var body: some View {
        Group {
            switch kind {
            case "artifact":
                Starburst().stroke(Self.claude, style: StrokeStyle(lineWidth: size * 0.14, lineCap: .round))
            case "wiki":
                Swooshes().stroke(Self.confluence, style: StrokeStyle(lineWidth: size * 0.2, lineCap: .round))
            case "doc":
                page
            default:
                Image(systemName: "link").font(.ui(size: size * 0.9)).foregroundStyle(Palette.muted)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }

    /// A Google file: a page in the app's colour, with lines, a grid or a
    /// slide on it.
    private var page: some View {
        let colour = url.contains("/spreadsheets/") ? Self.sheets : url.contains("/presentation/") ? Self.slides : Self.docs
        return ZStack {
            RoundedRectangle(cornerRadius: size * 0.14).fill(colour).frame(width: size * 0.78, height: size)
            PageMarks(sheet: url.contains("/spreadsheets/"), slide: url.contains("/presentation/"))
                .stroke(.white, style: StrokeStyle(lineWidth: size * 0.08, lineCap: .round))
                .frame(width: size * 0.78, height: size)
        }
    }
}

/// Rays from a centre, alternately long and short.
struct Starburst: Shape {
    func path(in r: CGRect) -> Path {
        var p = Path()
        let c = CGPoint(x: r.midX, y: r.midY)
        let rays = 10
        for i in 0..<rays {
            let a = Double(i) / Double(rays) * 2 * .pi
            let outer = r.width / 2 * (i.isMultiple(of: 2) ? 0.95 : 0.7)
            let inner = r.width * 0.12
            p.move(to: CGPoint(x: c.x + cos(a) * inner, y: c.y + sin(a) * inner))
            p.addLine(to: CGPoint(x: c.x + cos(a) * outer, y: c.y + sin(a) * outer))
        }
        return p
    }
}

/// Two bands curving past each other.
struct Swooshes: Shape {
    func path(in r: CGRect) -> Path {
        var p = Path()
        let w = r.width, h = r.height
        p.move(to: CGPoint(x: r.minX + w * 0.1, y: r.minY + h * 0.38))
        p.addQuadCurve(to: CGPoint(x: r.minX + w * 0.9, y: r.minY + h * 0.2), control: CGPoint(x: r.minX + w * 0.45, y: r.minY + h * 0.05))
        p.move(to: CGPoint(x: r.minX + w * 0.9, y: r.minY + h * 0.62))
        p.addQuadCurve(to: CGPoint(x: r.minX + w * 0.1, y: r.minY + h * 0.8), control: CGPoint(x: r.minX + w * 0.55, y: r.minY + h * 0.95))
        return p
    }
}

/// What sits on a Google file's page: text lines, a grid, or a slide.
struct PageMarks: Shape {
    let sheet: Bool
    let slide: Bool

    func path(in r: CGRect) -> Path {
        var p = Path()
        let x0 = r.minX + r.width * 0.24, x1 = r.maxX - r.width * 0.24
        if slide {
            p.addRect(CGRect(x: x0, y: r.minY + r.height * 0.36, width: x1 - x0, height: r.height * 0.3))
        } else if sheet {
            p.addRect(CGRect(x: x0, y: r.minY + r.height * 0.3, width: x1 - x0, height: r.height * 0.42))
            p.move(to: CGPoint(x: r.midX, y: r.minY + r.height * 0.3))
            p.addLine(to: CGPoint(x: r.midX, y: r.minY + r.height * 0.72))
            p.move(to: CGPoint(x: x0, y: r.midY))
            p.addLine(to: CGPoint(x: x1, y: r.midY))
        } else {
            for f in [0.32, 0.5, 0.68] {
                p.move(to: CGPoint(x: x0, y: r.minY + r.height * f))
                p.addLine(to: CGPoint(x: f == 0.68 ? r.midX : x1, y: r.minY + r.height * f))
            }
        }
        return p
    }
}
