import AppKit

/// The key held on its own to talk (Settings > Voice). Only Lasagna sees
/// it, while it's in front: no global hotkey and no extra permission.
enum HoldKey: String, CaseIterable, Identifiable {
    case rightOption, rightCommand, fn, off

    var id: String { rawValue }

    var label: String {
        switch self {
        case .rightOption: return "Right Option"
        case .rightCommand: return "Right Command"
        case .fn: return "Fn (Globe)"
        case .off: return "Off"
        }
    }

    /// The key's code on a flagsChanged event.
    var keyCode: UInt16? {
        switch self {
        case .rightOption: return 61
        case .rightCommand: return 54
        case .fn: return 63
        case .off: return nil
        }
    }

    /// Whether the key is down, from the event's flags. Right Option and
    /// Right Command have flag bits of their own, apart from the left keys.
    func isDown(_ flags: NSEvent.ModifierFlags) -> Bool {
        switch self {
        case .rightOption: return flags.rawValue & 0x40 != 0 // NX_DEVICERALTKEYMASK
        case .rightCommand: return flags.rawValue & 0x10 != 0 // NX_DEVICERCMDKEYMASK
        case .fn: return flags.contains(.function)
        case .off: return false
        }
    }
}

/// When a held key records, without the events: the key held for
/// `delay` starts a recording, letting go stops it, and a quick tap does
/// nothing. Another key or a click while it's held means it's being used
/// as a modifier, so the hold is called off.
struct HoldTalk: Equatable {
    enum Action: Equatable { case none, arm(Int), start, stop, cancel }
    static let delay: TimeInterval = 0.25

    private(set) var down = false
    private(set) var recording = false
    private var spoiled = false
    /// Counts presses, so the timer of an earlier press does nothing.
    private var press = 0

    /// The key went down or up.
    mutating func key(down isDown: Bool) -> Action {
        if isDown {
            if down { return .none }
            down = true
            spoiled = false
            press += 1
            return .arm(press)
        }
        down = false
        if recording {
            recording = false
            return .stop
        }
        return .none
    }

    /// The delay after press n passed.
    mutating func held(_ n: Int) -> Action {
        guard n == press, down, !spoiled, !recording else { return .none }
        recording = true
        return .start
    }

    /// Another key or a click.
    mutating func other() -> Action {
        guard down else { return .none }
        spoiled = true
        if recording {
            recording = false
            return .cancel
        }
        return .none
    }
}

/// Watches Lasagna's own key and mouse events for the hold-to-talk key
/// and tells the front work's composer to start, stop or drop a
/// recording.
@MainActor
final class HoldToTalkMonitor {
    private weak var store: AppStore?
    private var state = HoldTalk()
    private var target: String?
    private var monitor: Any?
    private var resign: NSObjectProtocol?

    init(store: AppStore) {
        self.store = store
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.flagsChanged, .keyDown, .leftMouseDown, .rightMouseDown, .otherMouseDown]) { [weak self] e in
            MainActor.assumeIsolated { self?.handle(e) }
            return e
        }
        resign = NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.act(self?.state.other() ?? .none) }
        }
    }

    private func handle(_ e: NSEvent) {
        guard let key = store?.settings.holdToTalk, let code = key.keyCode else { return }
        if e.type == .flagsChanged && e.keyCode == code {
            act(state.key(down: key.isDown(e.modifierFlags)))
        } else {
            act(state.other())
        }
    }

    private func act(_ a: HoldTalk.Action) {
        guard let store else { return }
        switch a {
        case .none: return
        case .arm(let n):
            DispatchQueue.main.asyncAfter(deadline: .now() + HoldTalk.delay) { [weak self] in
                MainActor.assumeIsolated { guard let self else { return }; self.act(self.state.held(n)) }
            }
            return
        case .start:
            guard store.voice?.isSetUp == true, let id = store.front else {
                target = nil
                return
            }
            target = id
        case .stop, .cancel:
            break
        }
        guard let id = target else { return }
        if a != .start { target = nil }
        let slot = store.slot(id)
        slot.holdTalk = HoldSignal(n: slot.holdTalk.n + 1, action: a)
    }
}

/// What the hold-to-talk key asks a work's composer to do.
struct HoldSignal: Equatable {
    var n = 0
    var action = HoldTalk.Action.none
}
