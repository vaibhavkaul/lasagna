import AppKit
import ApplicationServices
import SwiftUI

/// Desktop control is deliberately limited to a disposable AppKit window
/// or the buttons of one user-selected Calculator window. No global input
/// events, window-server screenshots, or system-wide accessibility queries.
struct DesktopTrialLink: View {
    let work: Work
    @State private var trial = DesktopTrial()
    @State private var control = PreviewControl()
    @State private var expanded = false
    @State private var showSetup = false
    @State private var trusted = AXIsProcessTrusted()

    var body: some View {
        DisclosureGroup("Computer Use · Experimental", isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 8) {
                if trial.connected {
                    HStack {
                        Text(trial.name).font(Theme.title)
                        Spacer()
                        Button("Disconnect") { end() }.buttonStyle(LasagnaButton(kind: .quiet))
                    }
                    PreviewControls(work: work, kind: "desktop", name: trial.name,
                                    target: trial.identity, control: control) { step in
                        try trial.perform(step)
                    }
                } else {
                    Text("The test window needs no permissions. The Calculator demo shares button names and positions without a screenshot.")
                        .font(Theme.meta).foregroundStyle(Palette.muted)
                    VStack(alignment: .leading, spacing: 6) {
                        if trusted {
                            Button("Calculator demo") {
                                trusted = AXIsProcessTrusted()
                                if trusted { trial.connectCalculator() } else { showSetup = true }
                            }.buttonStyle(LasagnaButton())
                        } else {
                            Button("Enable Computer Use…") { showSetup = true }
                                .buttonStyle(LasagnaButton(kind: .primary))
                        }
                        Button("Test window") { trial.open() }.buttonStyle(LasagnaButton())
                    }
                    if let message = trial.error { Text(message).font(Theme.meta).foregroundStyle(Palette.warning) }
                }
            }.padding(.top, 6)
        }
        .font(Theme.meta).padding(.horizontal, Theme.medium)
        .sheet(isPresented: $showSetup, onDismiss: { trusted = AXIsProcessTrusted() }) { ComputerUseSetup() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            trusted = AXIsProcessTrusted()
        }
        .onChange(of: expanded) { if !expanded { end() } }
        .onChange(of: trial.connected) { if !trial.connected { control.stop() } }
        .onDisappear { end() }
        .task(id: trial.connected) {
            while trial.connected && !Task.isCancelled {
                if !trial.valid { end(); break }
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }

    private func end() { control.stop(); trial.close() }
}

@MainActor @Observable
final class DesktopTrial: NSObject, NSWindowDelegate {
    private(set) var connected = false
    private(set) var name = ""
    private(set) var identity = ""
    private(set) var error: String?
    @ObservationIgnored private var window: NSWindow?
    @ObservationIgnored private var calculator: CalculatorWindow?
    @ObservationIgnored private let field = NSTextField()
    @ObservationIgnored private let result = NSTextField(labelWithString: "Waiting for a test")
    @ObservationIgnored private lazy var apply = NSButton(title: "Apply", target: self, action: #selector(applyText))

    var valid: Bool {
        guard connected else { return false }
        if let calculator { return calculator.valid }
        return window?.isVisible == true && window?.isMiniaturized == false
    }

    func open() {
        close()
        error = nil
        identity = UUID().uuidString
        name = "Lasagna test window"
        let panel = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 360, height: 148),
                            styleMask: [.titled, .closable], backing: .buffered, defer: false)
        panel.isReleasedWhenClosed = false
        panel.title = name
        panel.delegate = self
        panel.isFloatingPanel = true
        panel.hidesOnDeactivate = false
        let title = NSTextField(labelWithString: "Enter a test label")
        title.frame = NSRect(x: 20, y: 101, width: 320, height: 24)
        title.font = .boldSystemFont(ofSize: 16)
        field.frame = NSRect(x: 20, y: 65, width: 218, height: 26)
        field.placeholderString = "Test label"
        field.stringValue = ""
        apply.frame = NSRect(x: 244, y: 61, width: 96, height: 34)
        result.stringValue = "Waiting for a test"
        result.frame = NSRect(x: 20, y: 20, width: 320, height: 24)
        for item in [title, field, apply, result] { panel.contentView?.addSubview(item) }
        panel.center()
        window = panel
        panel.makeKeyAndOrderFront(nil)
        connected = true
    }

    @objc private func applyText() {
        result.stringValue = "Applied · " + String(field.stringValue.prefix(80))
    }

    func connectCalculator() {
        close()
        error = nil
        guard AXIsProcessTrusted() else {
            error = "Calculator requires Accessibility permission for Lasagna in System Settings. The test window works without it."
            return
        }
        guard let target = CalculatorWindow() else {
            error = "Open Calculator with a single visible window, then select it again."
            return
        }
        identity = UUID().uuidString
        name = "Calculator · Buttons only"
        calculator = target
        connected = true
    }

    func close() {
        connected = false
        window?.delegate = nil
        window?.close()
        window = nil
        calculator = nil
    }

    func windowWillClose(_ notification: Notification) { connected = false }

    func perform(_ step: PreviewStep) throws -> PreviewResult {
        guard valid else { throw URLError(.cancelled) }
        if let calculator { return try calculator.perform(step) }
        guard let view = window?.contentView else { throw URLError(.cancelled) }
        if step.action == "observe" {
            guard let image = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { throw URLError(.cannotDecodeContentData) }
            view.cacheDisplay(in: view.bounds, to: image)
            let targets = [PreviewResult.Target(label: "Test label", x: Int(field.frame.midX), y: Int(view.bounds.height - field.frame.midY)),
                           PreviewResult.Target(label: "Apply", x: Int(apply.frame.midX), y: Int(view.bounds.height - apply.frame.midY))]
            return PreviewResult(message: result.stringValue, width: Int(view.bounds.width), height: Int(view.bounds.height),
                                 targets: targets, screenshot: image.representation(using: .png, properties: [:]))
        }
        guard let x = step.x, let y = step.y else { throw URLError(.unsupportedURL) }
        let point = NSPoint(x: CGFloat(x), y: view.bounds.height - CGFloat(y))
        if step.action == "type", let value = step.text, field.frame.contains(point) {
            window?.makeFirstResponder(nil)
            field.stringValue = value
            return PreviewResult(message: "Test label updated.")
        }
        if step.action == "click", apply.frame.contains(point) {
            apply.performClick(nil)
            return PreviewResult(message: "Applied test label.")
        }
        return PreviewResult(message: "Choose the test label field or Apply button.")
    }
}

/// Bind to a single app instance and window. Require an observation before
/// pressing a button and refuse any changed element, frame or window.
@MainActor
private final class CalculatorWindow {
    private let owner: NSRunningApplication
    private let app: AXUIElement
    private let window: AXUIElement
    private var buttons: [(AXUIElement, CGRect, String)] = []

    private static func value(_ item: AXUIElement, _ key: String) -> CFTypeRef? {
        var out: CFTypeRef?
        guard AXUIElementCopyAttributeValue(item, key as CFString, &out) == .success else { return nil }
        return out
    }

    private static func visibleWindow(_ app: AXUIElement) -> AXUIElement? {
        guard let windows = value(app, kAXWindowsAttribute) as? [AXUIElement], windows.count == 1,
              let window = windows.first, value(window, kAXMinimizedAttribute) as? Bool == false,
              (value(window, "AXSheets") as? [AXUIElement] ?? []).isEmpty else { return nil }
        return window
    }

    init?() {
        guard let owner = NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.calculator").first,
              owner.bundleURL?.path == "/System/Applications/Calculator.app", !owner.isHidden else { return nil }
        let app = AXUIElementCreateApplication(owner.processIdentifier)
        AXUIElementSetMessagingTimeout(app, 0.2)
        guard let window = Self.visibleWindow(app) else { return nil }
        self.owner = owner
        self.app = app
        self.window = window
    }

    var valid: Bool {
        guard !owner.isTerminated, !owner.isHidden, AXIsProcessTrusted(),
              let current = Self.visibleWindow(app) else { return false }
        return CFEqual(window, current)
    }

    private static func frame(_ item: AXUIElement) -> CGRect? {
        var origin = CGPoint.zero
        var size = CGSize.zero
        guard let p = value(item, kAXPositionAttribute), CFGetTypeID(p) == AXValueGetTypeID(),
              let s = value(item, kAXSizeAttribute), CFGetTypeID(s) == AXValueGetTypeID(),
              AXValueGetValue(p as! AXValue, .cgPoint, &origin),
              AXValueGetValue(s as! AXValue, .cgSize, &size) else { return nil }
        return CGRect(origin: origin, size: size)
    }

    func perform(_ step: PreviewStep) throws -> PreviewResult {
        guard valid, let bounds = Self.frame(window), bounds.width > 0, bounds.height > 0,
              bounds.width < 16384, bounds.height < 16384 else { throw URLError(.cancelled) }
        var queue = [window], current: [(AXUIElement, CGRect, String)] = []
        for _ in 0..<256 {
            guard let element = queue.popLast() else { break }
            let role = Self.value(element, kAXRoleAttribute) as? String
            if role == kAXButtonRole, let rect = Self.frame(element), bounds.contains(rect),
               Self.value(element, kAXEnabledAttribute) as? Bool == true,
               Self.value(element, kAXSubroleAttribute) == nil,
               let label = (Self.value(element, kAXDescriptionAttribute) as? String).nonEmpty
                        ?? (Self.value(element, kAXTitleAttribute) as? String).nonEmpty {
                current.append((element, rect.offsetBy(dx: -bounds.minX, dy: -bounds.minY), String(label.prefix(64))))
            } else if role == kAXGroupRole || role == kAXWindowRole || role == kAXSplitGroupRole {
                queue.append(contentsOf: (Self.value(element, kAXChildrenAttribute) as? [AXUIElement] ?? []).prefix(128))
            }
        }
        if step.action == "observe" {
            buttons = Array(current.prefix(100))
            return PreviewResult(message: "Calculator buttons only. No screen image shared.",
                                 width: Int(bounds.width), height: Int(bounds.height),
                                 targets: buttons.map { .init(label: $0.2, x: Int($0.1.midX), y: Int($0.1.midY)) })
        }
        guard step.action == "click", let x = step.x, let y = step.y,
              let button = buttons.first(where: { $0.1.contains(CGPoint(x: x, y: y)) }),
              current.contains(where: { CFEqual($0.0, button.0) && $0.1 == button.1 && $0.2 == button.2 }),
              valid else { return PreviewResult(message: "Observe the window and choose a visible Calculator button.") }
        buttons = []
        guard AXUIElementPerformAction(button.0, kAXPressAction as CFString) == .success else { throw URLError(.cannotLoadFromNetwork) }
        return PreviewResult(message: "Pressed " + button.2)
    }
}
