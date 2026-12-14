import AppKit
import SwiftUI

/// The Quick new work panel's window: a floating, non-activating panel on
/// every Space and over full-screen apps. It becomes key so the summary
/// takes typing, but Lasagna never becomes the active app, so its main
/// window stays where it is and the app in front keeps focus.
final class QuickPanel: NSPanel {
    var onCancel: () -> Void = {}

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }
    override func cancelOperation(_ sender: Any?) { onCancel() }
}

/// A hosting view that takes the first click, so a button works in a
/// panel that isn't key yet (the toast's Open).
final class FirstClickHostingView<Content: View>: NSHostingView<Content> {
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

/// Real glass behind SwiftUI content: the system blur (behind the window)
/// clipped to a rounded rectangle, a big soft shadow under it, and the
/// content on top. The window itself is clear, with room for the shadow.
final class GlassContainer: NSView {
    let margin: NSEdgeInsets
    let radius: CGFloat
    private let shadowView = NSView()
    private let blur = NSVisualEffectView()
    private let content: NSView

    init(content: NSView, radius: CGFloat, margin: NSEdgeInsets, material: NSVisualEffectView.Material = .popover) {
        self.content = content
        self.radius = radius
        self.margin = margin
        super.init(frame: .zero)
        wantsLayer = true
        shadowView.wantsLayer = true
        shadowView.layer?.shadowColor = NSColor.black.cgColor
        shadowView.layer?.shadowOpacity = 0.35
        shadowView.layer?.shadowRadius = 28
        shadowView.layer?.shadowOffset = CGSize(width: 0, height: -14)
        blur.material = material
        blur.blendingMode = .behindWindow
        blur.state = .active
        blur.maskImage = Self.mask(radius: radius)
        for v in [shadowView, blur, content] { addSubview(v) }
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    /// The panel's own rectangle inside the window.
    var panelRect: NSRect {
        NSRect(x: margin.left, y: margin.bottom,
               width: max(0, bounds.width - margin.left - margin.right),
               height: max(0, bounds.height - margin.top - margin.bottom))
    }

    override func layout() {
        super.layout()
        let r = panelRect
        shadowView.frame = r
        shadowView.layer?.shadowPath = CGPath(roundedRect: CGRect(origin: .zero, size: r.size),
                                              cornerWidth: radius, cornerHeight: radius, transform: nil)
        blur.frame = r
        content.frame = r
    }

    /// A stretchable rounded-rectangle mask for the blur.
    static func mask(radius: CGFloat) -> NSImage {
        let side = radius * 2 + 1
        let img = NSImage(size: NSSize(width: side, height: side), flipped: false) { rect in
            NSColor.black.setFill()
            NSBezierPath(roundedRect: rect, xRadius: radius, yRadius: radius).fill()
            return true
        }
        img.capInsets = NSEdgeInsets(top: radius, left: radius, bottom: radius, right: radius)
        img.resizingMode = .stretch
        return img
    }
}

/// Shows and hides the Quick new work panel and the toast after a start.
/// The New work hotkey and Quick New Work… in the menus call toggle().
@MainActor
final class QuickPanelController: NSObject, NSWindowDelegate {
    let model: QuickNewWork
    private weak var store: AppStore?
    private var panel: QuickPanel?
    private var container: GlassContainer?
    /// The app that was in front when the panel opened, to hand focus
    /// back to if Lasagna became active meanwhile.
    private var previous: NSRunningApplication?
    private var clickMonitor: Any?
    private var contentHeight: CGFloat = 200
    private let toasts = ToastController()

    /// Room around the panel for its shadow; clicks there pass through.
    private static let margin = NSEdgeInsets(top: 24, left: 48, bottom: 64, right: 48)

    init(store: AppStore) {
        self.store = store
        model = QuickNewWork(store: store)
        super.init()
        model.hide = { [weak self] in self?.hide() }
        model.toast = { [weak self, weak store] t in
            self?.toasts.show(t, store: store) { store?.reveal(t.workID) }
        }
    }

    var isShown: Bool { panel?.isVisible == true }

    func toggle() { isShown ? hide() : show() }

    func show() {
        guard let store else { return }
        let front = NSWorkspace.shared.frontmostApplication
        previous = front == NSRunningApplication.current ? nil : front
        let p = panel ?? makePanel(store)
        p.setFrame(frame(for: contentHeight, on: Self.activeScreen()), display: false)
        p.makeKeyAndOrderFront(nil)
        model.opened()
        if clickMonitor == nil {
            // Clicks in other apps close it; the panel never sees them.
            clickMonitor = NSEvent.addGlobalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .otherMouseDown]) { [weak self] _ in
                MainActor.assumeIsolated { self?.hide() }
            }
        }
    }

    /// Hides the panel, keeping the draft for next time.
    func hide() {
        if let clickMonitor { NSEvent.removeMonitor(clickMonitor) }
        clickMonitor = nil
        guard let p = panel, p.isVisible else { return }
        p.orderOut(nil)
        model.editingSpace = false
        // The panel doesn't activate Lasagna, so the app in front still is.
        // If Lasagna became active anyway, hand focus back.
        if NSApp.isActive, let prev = previous, !prev.isTerminated {
            prev.activate(from: .current, options: [])
        }
        previous = nil
    }

    func windowDidResignKey(_ notification: Notification) {
        // A click in another window, or another app came forward.
        hide()
    }

    private func makePanel(_ store: AppStore) -> QuickPanel {
        let p = QuickPanel(contentRect: NSRect(x: 0, y: 0, width: 700, height: 300),
                           styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        p.isFloatingPanel = true
        p.level = .floating
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        p.hidesOnDeactivate = false
        p.becomesKeyOnlyIfNeeded = false
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = false
        p.isReleasedWhenClosed = false
        p.animationBehavior = .utilityWindow
        p.delegate = self
        p.onCancel = { [weak self] in self?.model.perform(.close) }
        let root = QuickNewWorkView(model: model) { [weak self] h in
            self?.fit(height: h)
        }
        .environment(store)
        let host = FirstClickHostingView(rootView: AnyView(root))
        host.sizingOptions = []
        let c = GlassContainer(content: host, radius: QuickMetrics.radius, margin: Self.margin)
        p.contentView = c
        container = c
        panel = p
        return p
    }

    /// Fits the panel to its content, keeping its top edge where it is.
    private func fit(height: CGFloat) {
        guard height > 0, abs(height - contentHeight) > 0.5 else { return }
        contentHeight = height
        guard let p = panel, let screen = p.screen ?? Self.activeScreen() else { return }
        var f = frame(for: height, on: screen)
        if p.isVisible { f.origin.y = p.frame.maxY - f.height }
        p.setFrame(f, display: true)
    }

    /// Centred across the screen, its top a fifth of the way down.
    private func frame(for height: CGFloat, on screen: NSScreen?) -> NSRect {
        let m = Self.margin
        let size = NSSize(width: QuickMetrics.width + m.left + m.right, height: height + m.top + m.bottom)
        guard let v = screen?.visibleFrame else { return NSRect(origin: .zero, size: size) }
        let top = v.maxY - v.height * 0.2 + m.top
        return NSRect(x: v.midX - size.width / 2, y: top - size.height, width: size.width, height: size.height)
    }

    /// The screen the pointer is on: the one the user is looking at.
    static func activeScreen() -> NSScreen? {
        let at = NSEvent.mouseLocation
        return NSScreen.screens.first { NSMouseInRect(at, $0.frame, false) } ?? NSScreen.main
    }
}

/// The small glass note at the top right after a work starts. It never
/// becomes key, and fades after a few seconds.
@MainActor
final class ToastController {
    private var panel: NSPanel?
    private var fade: DispatchWorkItem?
    private static let margin = NSEdgeInsets(top: 12, left: 32, bottom: 40, right: 32)

    func show(_ toast: WorkStartedToast, store: AppStore?, open: @escaping () -> Void) {
        guard let store else { return }
        panel?.orderOut(nil)
        let view = WorkStartedToastView(toast: toast) { [weak self] in
            self?.dismiss(animated: false)
            open()
        }
        .environment(store)
        let host = FirstClickHostingView(rootView: AnyView(view))
        host.sizingOptions = []
        let size = host.fittingSize
        let m = Self.margin
        let p = NSPanel(contentRect: NSRect(x: 0, y: 0, width: size.width + m.left + m.right, height: size.height + m.top + m.bottom),
                        styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        p.level = .floating
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        p.hidesOnDeactivate = false
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = false
        p.isReleasedWhenClosed = false
        p.contentView = GlassContainer(content: host, radius: ToastMetrics.radius, margin: m)
        if let v = QuickPanelController.activeScreen()?.visibleFrame {
            p.setFrameTopLeftPoint(NSPoint(x: v.maxX - p.frame.width + m.right - 16, y: v.maxY + m.top - 10))
        }
        p.alphaValue = 0
        p.orderFrontRegardless()
        NSAnimationContext.runAnimationGroup { $0.duration = 0.18; p.animator().alphaValue = 1 }
        panel = p
        let item = DispatchWorkItem { [weak self] in self?.dismiss(animated: true) }
        fade?.cancel()
        fade = item
        DispatchQueue.main.asyncAfter(deadline: .now() + ToastMetrics.seconds, execute: item)
    }

    func dismiss(animated: Bool) {
        fade?.cancel()
        fade = nil
        guard let p = panel else { return }
        panel = nil
        guard animated else {
            p.orderOut(nil)
            return
        }
        NSAnimationContext.runAnimationGroup({ $0.duration = 0.35; p.animator().alphaValue = 0 }) {
            p.orderOut(nil)
        }
    }
}
