import AppKit
import SwiftUI

/// Moves a zoomable sheet from its buttons, and says how far in it is.
@MainActor @Observable
final class ZoomControl {
    @ObservationIgnored fileprivate weak var scroll: SheetScroll?
    fileprivate(set) var zoom: CGFloat = 1

    /// Zooms about the middle of what's in view.
    func zoom(by factor: CGFloat) {
        guard let scroll else { return }
        let b = scroll.contentView.bounds
        NSAnimationContext.runAnimationGroup { $0.duration = 0.18
            scroll.animator().setMagnification(SheetScroll.clamp(scroll.magnification * factor), centeredAt: NSPoint(x: b.midX, y: b.midY))
        }
    }

    /// The whole sheet in view.
    func fit() { scroll?.fit() }
}

/// A sheet you move around with the trackpad: two fingers pan it, a pinch
/// zooms where the pointer is, a two-finger double tap goes in and out.
/// It opens on `focus`.
struct ZoomCanvas<Content: View>: NSViewRepresentable {
    let size: CGSize
    let focus: CGRect?
    let control: ZoomControl
    @ViewBuilder var content: Content

    func makeNSView(context: Context) -> SheetScroll {
        let v = SheetScroll()
        v.documentView = SheetHost(AnyView(content))
        v.focus = focus
        v.moved = { [weak control] z in Task { @MainActor in if control?.zoom != z { control?.zoom = z } } }
        control.scroll = v
        return v
    }

    func updateNSView(_ v: SheetScroll, context: Context) {
        (v.documentView as? SheetHost)?.content = AnyView(content)
        if v.documentView?.frame.size != size { v.documentView?.setFrameSize(size) }
    }
}

/// The sheet's content. The scroll view stretches the sheet; the content is
/// shrunk back by as much and zoomed by SwiftUI itself, which draws words
/// sharp and, unlike when it's stretched, puts clicks where they were made.
final class SheetHost: NSView {
    private let host: NSHostingView<AnyView>
    private let shrunk = Flipped()
    var content: AnyView { didSet { show() } }
    var zoom: CGFloat = 1 { didSet { if zoom != oldValue { show() } } }

    init(_ content: AnyView) {
        self.content = content
        host = NSHostingView(rootView: content)
        super.init(frame: .zero)
        host.sizingOptions = []
        addSubview(shrunk)
        shrunk.addSubview(host)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override var isFlipped: Bool { true }
    override func setFrameSize(_ s: NSSize) { super.setFrameSize(s); show() }

    private func show() {
        host.rootView = AnyView(content
            .frame(width: frame.width, height: frame.height, alignment: .topLeading)
            .scaleEffect(zoom, anchor: .topLeading)
            .frame(width: frame.width * zoom, height: frame.height * zoom, alignment: .topLeading))
        let zoomed = CGRect(x: 0, y: 0, width: frame.width * zoom, height: frame.height * zoom)
        shrunk.frame = bounds
        shrunk.bounds = zoomed
        host.frame = zoomed
    }

    private final class Flipped: NSView { override var isFlipped: Bool { true } }
}

final class SheetScroll: NSScrollView {
    fileprivate var focus: CGRect?
    fileprivate var moved: ((CGFloat) -> Void)?
    private var opened = false
    private var settling: Task<Void, Never>?

    static let range: ClosedRange<CGFloat> = 0.2...3
    static func clamp(_ z: CGFloat) -> CGFloat { min(max(z, range.lowerBound), range.upperBound) }

    /// How far out the whole sheet fits, never blown up past its own size.
    static func fitting(_ sheet: CGSize, in space: CGSize) -> CGFloat {
        guard sheet.width > 0, sheet.height > 0 else { return 1 }
        return clamp(min(space.width / sheet.width, space.height / sheet.height, 1))
    }

    init() {
        super.init(frame: .zero)
        contentView = SheetPaper()
        hasVerticalScroller = true
        hasHorizontalScroller = true
        autohidesScrollers = true
        scrollerStyle = .overlay
        usesPredominantAxisScrolling = false
        allowsMagnification = true
        minMagnification = Self.range.lowerBound
        maxMagnification = Self.range.upperBound
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func layout() {
        super.layout()
        guard !opened, let doc = documentView, doc.frame.width > 0, contentSize.height > 1 else { return }
        opened = true
        // Small sheets open whole; a big one opens readable, on the work.
        let z = max(Self.fitting(doc.frame.size, in: contentSize), 0.8)
        magnification = z
        let b = contentView.bounds.size
        let to = focus.map { NSPoint(x: $0.midX - b.width / 2, y: $0.midY - b.height / 2) } ?? .zero
        contentView.scroll(to: contentView.constrainBoundsRect(NSRect(origin: to, size: b)).origin)
        reflectScrolledClipView(contentView)
    }

    override func reflectScrolledClipView(_ v: NSClipView) {
        super.reflectScrolledClipView(v)
        moved?(magnification)
        // Once the zoom rests, not at every step of a pinch.
        guard let host = documentView as? SheetHost, host.zoom != magnification else { return }
        settling?.cancel()
        settling = Task { [weak self, weak host] in
            try? await Task.sleep(for: .milliseconds(80))
            guard !Task.isCancelled, let self else { return }
            host?.zoom = magnification
        }
    }

    func fit() {
        guard let doc = documentView else { return }
        NSAnimationContext.runAnimationGroup { $0.duration = 0.22; animator().magnify(toFit: doc.frame) }
    }
}

/// Blueprint paper without an edge: its lines move and zoom with the sheet,
/// and a sheet smaller than the view sits in the middle.
private final class SheetPaper: NSClipView {
    init() {
        super.init(frame: .zero)
        drawsBackground = false
        wantsLayer = true
        layerContentsRedrawPolicy = .onSetNeedsDisplay
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override var isFlipped: Bool { true }
    override var bounds: NSRect { didSet { needsDisplay = true } }
    override func setBoundsOrigin(_ p: NSPoint) { super.setBoundsOrigin(p); needsDisplay = true }
    override func setBoundsSize(_ s: NSSize) { super.setBoundsSize(s); needsDisplay = true }

    override func constrainBoundsRect(_ proposed: NSRect) -> NSRect {
        var r = super.constrainBoundsRect(proposed)
        guard let doc = documentView?.frame else { return r }
        if r.width > doc.width { r.origin.x = (doc.width - r.width) / 2 }
        if r.height > doc.height { r.origin.y = (doc.height - r.height) / 2 }
        return r
    }

    override func draw(_ dirty: NSRect) {
        NSColor(Shop.paper).setFill()
        bounds.fill()
        // Far out, fewer lines, so they stay lines.
        let step: CGFloat = bounds.width > frame.width * 1.8 ? 64 : bounds.width > frame.width * 1.1 ? 32 : 16
        let lines = NSBezierPath()
        lines.lineWidth = bounds.width / max(frame.width, 1)
        for x in stride(from: (bounds.minX / step).rounded(.up) * step, through: bounds.maxX, by: step) {
            lines.move(to: NSPoint(x: x, y: bounds.minY)); lines.line(to: NSPoint(x: x, y: bounds.maxY))
        }
        for y in stride(from: (bounds.minY / step).rounded(.up) * step, through: bounds.maxY, by: step) {
            lines.move(to: NSPoint(x: bounds.minX, y: y)); lines.line(to: NSPoint(x: bounds.maxX, y: y))
        }
        NSColor(Shop.paperLine).setStroke()
        lines.stroke()
    }
}
