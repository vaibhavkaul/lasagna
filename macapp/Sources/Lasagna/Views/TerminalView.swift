import AppKit
import SwiftTerm
import SwiftUI

/// One frame of the agent's pane on GET /works/{id}/screen.
struct ScreenFrame: Codable, Equatable {
    var t: String?
    var cols: Int
    var rows: Int
    var lines: [String]
    var cx: Int
    var cy: Int
    var cursor: Bool
    var fitted: Bool?
    /// Scrolled back through the pane's history (tmux copy mode), and by
    /// how many lines.
    var scrolled: Bool?
    var back: Int?

    /// The escape sequences that draw the frame over the whole terminal,
    /// without scrolling: each line from the top, the rest cleared, then
    /// the cursor.
    var drawing: String {
        var s = "\u{1b}[?25l\u{1b}[H"
        for (i, l) in lines.enumerated() {
            s += "\u{1b}[0m" + l + "\u{1b}[0m\u{1b}[K"
            if i < lines.count - 1 { s += "\r\n" }
        }
        s += "\u{1b}[0m\u{1b}[J\u{1b}[\(cy + 1);\(cx + 1)H"
        if cursor { s += "\u{1b}[?25h" }
        return s
    }
}

/// The work's agent pane, live: frames down, keys up. While it shows, the
/// work's window is fitted to it through the screen stream's fit, and given
/// back (unfit, then the stream closed) when it hides, so the daemon's
/// viewer counting lets the window follow its tmux clients again.
struct TerminalPane: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let recover: (Bool) -> Void
    @State private var ended: String?
    @State private var scrolledBack = false
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        ZStack(alignment: .top) {
            if work.isOffline {
                EmptyNote(symbol: "wifi.slash", title: "\(work.node ?? "That machine") is offline",
                          detail: "Its terminal comes back when it reconnects.")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if work.status == Status.queued {
                VStack(spacing: 12) {
                    EmptyNote(symbol: "hourglass", title: "Queued · not started",
                              detail: "There's no agent yet, so no terminal. It starts when you press Start.")
                    Button("Start") { store.start(work.id) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if !work.hasClaudeControls && work.status == Status.ended {
                VStack(spacing: 12) {
                    EmptyNote(symbol: "terminal", title: "The agent has ended",
                              detail: work.hasSavedConversation
                                ? "Resume the saved conversation or start a new conversation in this work."
                                : "Start a new conversation in this work.")
                    if let error = work.error.nonEmpty {
                        ErrorText(error).textSelection(.enabled)
                    }
                    Button(work.hasSavedConversation ? "Resume" : "Start Fresh…") { recover(false) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .accessibilityLabel(work.hasSavedConversation ? "Resume saved conversation" : "Start fresh")
                    if work.hasSavedConversation {
                        Button("Start Fresh…") { recover(true) }
                            .buttonStyle(.plain)
                            .foregroundStyle(Palette.muted)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                TerminalRepresentable(client: store.client, workID: work.id, remote: work.isRemote,
                                      ended: $ended, scrolledBack: $scrolledBack,
                                      look: Palette.terminal, dark: scheme == .dark,
                                      openLink: { store.openWorkLink($0, for: work) })
                    .id(work.id)
                    .padding(10)
            }
            if scrolledBack, ended == nil {
                ScrolledBackChip()
                    .padding(14)
            }
            if let ended {
                Text(ended)
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
                    .padding(.horizontal, 10)
                    .frame(height: 26)
                    .surface(Palette.raised, radius: 13)
                    .padding(10)
            }
        }
        .surface(Palette.card, radius: 14)
    }
}

extension TerminalLook {
    /// SwiftTerm's palette for light or dark: the theme's, or SwiftTerm's
    /// own default when the theme keeps the terminal's.
    func ansi(dark: Bool) -> [SwiftTerm.Color] {
        guard let hex = dark ? ansiDark : ansiLight,
              case let colors = hex.compactMap(NSColor.init(hexString:)), colors.count == 16 else {
            return SwiftTerm.Color.terminalAppColors
        }
        return colors.map { c in
            let s = c.usingColorSpace(.sRGB) ?? c
            return SwiftTerm.Color(red8: UInt16((s.redComponent * 255).rounded()), green8: UInt16((s.greenComponent * 255).rounded()),
                                   blue8: UInt16((s.blueComponent * 255).rounded()))
        }
    }
}

/// Shown while the terminal is scrolled back through the agent's history.
struct ScrolledBackChip: View {
    var body: some View {
        Text("Scrolled back · type or press Esc to return")
            .font(.ui(size: 12))
            .foregroundStyle(Palette.text2)
            .padding(.horizontal, 10)
            .frame(height: 26)
            .surface(Palette.raised, radius: 13)
            .allowsHitTesting(false)
    }
}

struct TerminalRepresentable: NSViewRepresentable {
    let client: DaemonClient
    let workID: String
    /// The work runs on another machine: its output can't use this Mac's
    /// clipboard.
    var remote = false
    @Binding var ended: String?
    @Binding var scrolledBack: Bool
    /// The theme's terminal colours, and whether they're drawn dark: the
    /// 16 ANSI colours are fixed values, picked again when either changes.
    var look: TerminalLook = .lasagna
    var dark = false

    let openLink: (String) -> Void

    func makeCoordinator() -> ScreenStream {
        let stream = ScreenStream(client: client, workID: workID, remote: remote) { why in
            DispatchQueue.main.async { ended = why }
        }
        stream.onOpenLink = openLink
        stream.onScrolled = { back in
            DispatchQueue.main.async { if scrolledBack != back { scrolledBack = back } }
        }
        return stream
    }

    func makeNSView(context: Context) -> SwiftTerm.TerminalView {
        let view = FocusingTerminalView(frame: NSRect(x: 0, y: 0, width: 640, height: 400))
        view.terminalDelegate = context.coordinator
        let stream = context.coordinator
        view.onWheel = { [weak view] event in
            let cell = view.map { $0.font.boundingRectForFont.height } ?? 14
            stream.wheel(deltaY: event.scrollingDeltaY, precise: event.hasPreciseScrollingDeltas, cellHeight: cell)
        }
        view.onKey = { event in stream.key(event) }
        view.font = NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
        // The theme's colours, so it reads in light and dark mode.
        apply(to: view, coordinator: context.coordinator)
        context.coordinator.attach(view)
        // Showing the terminal puts the keyboard in it.
        DispatchQueue.main.async { view.window?.makeFirstResponder(view) }
        return view
    }

    func updateNSView(_ nsView: SwiftTerm.TerminalView, context: Context) {
        apply(to: nsView, coordinator: context.coordinator)
    }

    /// Colours the terminal for the theme, once per theme and mode. A theme
    /// without its own palette (Lasagna) keeps SwiftTerm's defaults.
    private func apply(to view: SwiftTerm.TerminalView, coordinator: ScreenStream) {
        let key = look.id + (dark ? "/dark" : "/light")
        guard coordinator.lookKey != key else { return }
        let first = coordinator.lookKey == nil
        coordinator.lookKey = key
        view.nativeBackgroundColor = look.background
        view.nativeForegroundColor = look.foreground
        if let caret = look.caret {
            view.caretColor = caret
        } else if !first {
            view.caretColor = .selectedControlColor
        }
        if let sel = look.selection {
            view.selectedTextBackgroundColor = sel
        } else if !first {
            view.selectedTextBackgroundColor = NSColor(srgbRed: 0, green: 166.0 / 255.0, blue: 178.0 / 255.0, alpha: 1)
        }
        if look.ansiLight != nil || look.ansiDark != nil || !first {
            view.installColors(look.ansi(dark: dark))
        }
        view.needsDisplay = true
    }

    static func dismantleNSView(_ nsView: SwiftTerm.TerminalView, coordinator: ScreenStream) {
        coordinator.close()
    }
}

/// The screen stream of one work, drawn into a SwiftTerm view.
@MainActor
final class ScreenStream: NSObject, TerminalViewDelegate {
    private let client: DaemonClient
    private let workID: String
    /// Runs on another machine: OSC 52 can't write or read the clipboard.
    private let remote: Bool
    private let onEnd: (String?) -> Void
    private var task: URLSessionWebSocketTask?
    private var receiving: Task<Void, Never>?
    private weak var view: SwiftTerm.TerminalView?
    private var size: (cols: Int, rows: Int) = (0, 0)
    private var closed = false
    /// The theme and mode the view was last coloured for.
    var lookKey: String?
    /// Told whether the pane is scrolled back, when that changes.
    var onScrolled: ((Bool) -> Void)?
    /// Scrolled back, as the last frame said (or Esc assumed since).
    private(set) var scrolledBack = false
    /// What the stream sends; tests catch it here instead of a socket.
    var sink: (([String: Any]) -> Void)?
    private lazy var wheelLines = WheelCoalescer { [weak self] lines in
        self?.write(["t": "scroll", "lines": lines])
    }

    init(client: DaemonClient, workID: String, remote: Bool = false, onEnd: @escaping (String?) -> Void) {
        self.client = client
        self.workID = workID
        self.remote = remote
        self.onEnd = onEnd
    }

    /// A wheel or trackpad scroll over the terminal: the agent's pane
    /// scrolls its history, as tmux's own wheel does, and the agent doesn't
    /// get mouse keys for it.
    func wheel(deltaY: CGFloat, precise: Bool, cellHeight: CGFloat) {
        wheelLines.add(deltaY: deltaY, precise: precise, cellHeight: cellHeight)
    }

    /// A key typed into the terminal. Esc while scrolled back goes back to
    /// live and isn't typed; it returns true when it took the key.
    func key(_ event: NSEvent) -> Bool {
        escape(keyCode: event.keyCode, modifiers: event.modifierFlags)
    }

    func escape(keyCode: UInt16, modifiers: NSEvent.ModifierFlags) -> Bool {
        let esc: UInt16 = 53
        guard scrolledBack, keyCode == esc,
              modifiers.intersection([.command, .control, .option, .shift]).isEmpty else { return false }
        write(["t": "live"])
        setScrolled(false)
        return true
    }

    /// What a frame says about scrolling back.
    func saw(_ frame: ScreenFrame) {
        setScrolled(frame.scrolled ?? false)
    }

    private func setScrolled(_ on: Bool) {
        guard on != scrolledBack else { return }
        scrolledBack = on
        onScrolled?(on)
    }

    func attach(_ view: SwiftTerm.TerminalView) {
        self.view = view
        let t = client.webSocket(client.work(workID) + "/screen")
        t.maximumMessageSize = 16 << 20
        task = t
        t.resume()
        // The view's size comes with its first layout, in sizeChanged.
        fit()
        receive()
    }

    /// Reads frames until the socket fails or closes. Decoding is off the
    /// main actor; drawing is on it.
    private func receive() {
        guard let t = task else { return }
        receiving = Task { [weak self] in
            while let msg = try? await t.receive() {
                guard let frame = await Self.decode(msg) else { continue }
                guard let self else { return }
                self.saw(frame)
                self.view?.feed(text: frame.drawing)
            }
            guard let self, !self.closed else { return }
            let why = t.closeReason.flatMap { String(data: $0, encoding: .utf8) }
            self.onEnd(why.nonEmpty ?? "The terminal stream ended")
        }
    }

    nonisolated private static func decode(_ msg: URLSessionWebSocketTask.Message) async -> ScreenFrame? {
        let data: Data
        switch msg {
        case .string(let s): data = Data(s.utf8)
        case .data(let d): data = d
        @unknown default: return nil
        }
        return try? JSONDecoder().decode(ScreenFrame.self, from: data)
    }

    private func write(_ obj: [String: Any]) {
        if let sink {
            sink(obj)
            return
        }
        guard let task, let data = try? JSONSerialization.data(withJSONObject: obj),
              let s = String(data: data, encoding: .utf8) else { return }
        task.send(.string(s)) { _ in }
    }

    private func fit() {
        guard size.cols >= 20, size.rows >= 5 else { return }
        write(["t": "fit", "cols": size.cols, "rows": size.rows])
    }

    /// Gives the window back and closes the stream.
    func close() {
        guard !closed else { return }
        closed = true
        write(["t": "unfit"])
        let t = task
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
            t?.cancel(with: .normalClosure, reason: nil)
        }
    }

    // MARK: TerminalViewDelegate

    func sizeChanged(source: SwiftTerm.TerminalView, newCols: Int, newRows: Int) {
        size = (newCols, newRows)
        fit()
    }

    func send(source: SwiftTerm.TerminalView, data: ArraySlice<UInt8>) {
        write(["t": "input", "data": String(decoding: Array(data), as: UTF8.self)])
    }

    func clipboardCopy(source: SwiftTerm.TerminalView, content: Data) {
        guard !remote, let s = String(data: content, encoding: .utf8) else { return }
        Pasteboard.copy(s)
    }

    func clipboardRead(source: SwiftTerm.TerminalView) -> Data? {
        guard !remote else { return nil }
        return NSPasteboard.general.string(forType: .string).map { Data($0.utf8) }
    }

    var onOpenLink: ((String) -> Void)?

    func requestOpenLink(source: SwiftTerm.TerminalView, link: String, params: [String: String]) {
        onOpenLink?(link)
    }

    func setTerminalTitle(source: SwiftTerm.TerminalView, title: String) {}
    func hostCurrentDirectoryUpdate(source: SwiftTerm.TerminalView, directory: String?) {}
    func scrolled(source: SwiftTerm.TerminalView, position: Double) {}
    func bell(source: SwiftTerm.TerminalView) {}
    func iTermContent(source: SwiftTerm.TerminalView, content: ArraySlice<UInt8>) {}
    func rangeChanged(source: SwiftTerm.TerminalView, startY: Int, endY: Int) {}
}

/// SwiftTerm's view, taking the keyboard when clicked: SwiftTerm's own
/// mouseDown hands the click to the program (tmux) without making the view
/// first responder, so typing after a click went elsewhere.
///
/// It also hands the wheel to onWheel instead of SwiftTerm, which would
/// turn it into mouse keys for the agent, and lets onKey take a key first.
/// SwiftTerm's scrollWheel and keyDown aren't open, so a local event
/// monitor catches them while the view is in a window.
final class FocusingTerminalView: SwiftTerm.TerminalView {
    var onWheel: ((NSEvent) -> Void)?
    var onKey: ((NSEvent) -> Bool)?
    private var monitor: Any?

    override func mouseDown(with event: NSEvent) {
        if window?.firstResponder !== self { window?.makeFirstResponder(self) }
        super.mouseDown(with: event)
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        guard window != nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.scrollWheel, .keyDown]) { [weak self] event in
            guard let self, let window = self.window, event.window === window else { return event }
            switch event.type {
            case .scrollWheel:
                let at = self.convert(event.locationInWindow, from: nil)
                guard self.bounds.contains(at), let onWheel = self.onWheel else { return event }
                onWheel(event)
                return nil
            case .keyDown:
                guard window.firstResponder === self, self.onKey?(event) == true else { return event }
                return nil
            default:
                return event
            }
        }
    }

    deinit {
        if let monitor { NSEvent.removeMonitor(monitor) }
    }
}

/// Turns wheel and trackpad deltas into whole lines to scroll the agent's
/// pane by (negative is back through its history), and sends them at most
/// once per tick: a fast flick makes one scroll message, not dozens. A
/// trackpad's pixel deltas add up across events, so slow scrolling still
/// moves; a mouse wheel's notches move three lines each, as in Terminal.
final class WheelCoalescer {
    private let send: (Int) -> Void
    private let schedule: (@escaping () -> Void) -> Void
    private var rest: CGFloat = 0
    private(set) var pending = 0
    private var scheduled = false

    init(schedule: @escaping (@escaping () -> Void) -> Void = { f in
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(16), execute: f)
    }, send: @escaping (Int) -> Void) {
        self.schedule = schedule
        self.send = send
    }

    /// deltaY is NSEvent's scrollingDeltaY: positive scrolls up (back).
    func add(deltaY: CGFloat, precise: Bool, cellHeight: CGFloat) {
        guard deltaY != 0 else { return }
        if precise {
            rest += deltaY / max(cellHeight, 1)
        } else {
            rest += deltaY.sign == .minus ? min(deltaY * 3, -1) : max(deltaY * 3, 1)
        }
        let whole = Int(rest.rounded(.towardZero))
        guard whole != 0 else { return }
        rest -= CGFloat(whole)
        pending -= whole
        guard !scheduled else { return }
        scheduled = true
        schedule { [weak self] in self?.flush() }
    }

    func flush() {
        scheduled = false
        let n = pending
        pending = 0
        if n != 0 { send(n) }
    }
}
