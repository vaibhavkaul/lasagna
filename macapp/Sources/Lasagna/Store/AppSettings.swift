import Foundation
import Observation

/// The app's own settings, kept in UserDefaults.
@Observable
final class AppSettings {
    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        defaults.register(defaults: [
            Key.startDaemon: true,
            Key.reopenWorkWindows: true,
            Key.hotKeyCode: HotKey.Combo.default.keyCode,
            Key.hotKeyModifiers: HotKey.Combo.default.modifiers,
            Key.newWorkHotKeyCode: HotKey.Combo.newWork.keyCode,
            Key.newWorkHotKeyModifiers: HotKey.Combo.newWork.modifiers,
        ] + Dictionary(uniqueKeysWithValues: NoteKind.allCases.map { (Key.notify($0), true) }))
        startDaemon = defaults.bool(forKey: Key.startDaemon)
        reopenWorkWindows = defaults.bool(forKey: Key.reopenWorkWindows)
        hotKey = HotKey.Combo(keyCode: UInt32(defaults.integer(forKey: Key.hotKeyCode)),
                              modifiers: UInt32(defaults.integer(forKey: Key.hotKeyModifiers)))
        newWorkHotKey = HotKey.Combo(keyCode: UInt32(defaults.integer(forKey: Key.newWorkHotKeyCode)),
                                     modifiers: UInt32(defaults.integer(forKey: Key.newWorkHotKeyModifiers)))
        notify = Dictionary(uniqueKeysWithValues: NoteKind.allCases.map { ($0, defaults.bool(forKey: Key.notify($0))) })
    }

    enum Key {
        static let startDaemon = "startDaemon"
        static let reopenWorkWindows = "reopenWorkWindows"
        static let hotKeyCode = "hotKeyCode"
        static let hotKeyModifiers = "hotKeyModifiers"
        static let newWorkHotKeyCode = "newWorkHotKeyCode"
        static let newWorkHotKeyModifiers = "newWorkHotKeyModifiers"
        static func notify(_ k: NoteKind) -> String { "notify." + k.rawValue }
    }

    /// Start the daemon when the app opens and it isn't running.
    var startDaemon: Bool {
        didSet { defaults.set(startDaemon, forKey: Key.startDaemon) }
    }

    /// Reopen the works that were in windows of their own when the app
    /// last quit, where they were.
    var reopenWorkWindows: Bool {
        didSet { defaults.set(reopenWorkWindows, forKey: Key.reopenWorkWindows) }
    }

    /// The global hotkey that brings the window forward.
    var hotKey: HotKey.Combo {
        didSet {
            defaults.set(Int(hotKey.keyCode), forKey: Key.hotKeyCode)
            defaults.set(Int(hotKey.modifiers), forKey: Key.hotKeyModifiers)
        }
    }

    /// The system-wide shortcut that opens New work from any app.
    var newWorkHotKey: HotKey.Combo {
        didSet {
            defaults.set(Int(newWorkHotKey.keyCode), forKey: Key.newWorkHotKeyCode)
            defaults.set(Int(newWorkHotKey.modifiers), forKey: Key.newWorkHotKeyModifiers)
        }
    }

    /// Which kinds of notification to post.
    var notify: [NoteKind: Bool] {
        didSet { for (k, on) in notify { defaults.set(on, forKey: Key.notify(k)) } }
    }

    func notifies(_ k: NoteKind) -> Bool { notify[k] ?? true }
}

private func + (a: [String: Any], b: [String: Bool]) -> [String: Any] {
    a.merging(b) { x, _ in x }
}
