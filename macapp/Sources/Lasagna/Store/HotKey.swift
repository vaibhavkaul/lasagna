import AppKit
import Carbon.HIToolbox
import SwiftUI

/// A system-wide hotkey through Carbon's RegisterEventHotKey, which needs no
/// accessibility permission.
final class HotKey {
    /// A key and its modifiers, in Carbon's terms.
    struct Combo: Equatable {
        var keyCode: UInt32
        var modifiers: UInt32

        /// Option-Command-L.
        static let `default` = Combo(keyCode: UInt32(kVK_ANSI_L), modifiers: UInt32(optionKey | cmdKey))
        /// Option-Command-N, for a new work.
        static let newWork = Combo(keyCode: UInt32(kVK_ANSI_N), modifiers: UInt32(optionKey | cmdKey))

        /// The combo an AppKit key press makes, or nil without a modifier.
        init?(event: NSEvent) {
            var m: UInt32 = 0
            let f = event.modifierFlags
            if f.contains(.command) { m |= UInt32(cmdKey) }
            if f.contains(.option) { m |= UInt32(optionKey) }
            if f.contains(.control) { m |= UInt32(controlKey) }
            if f.contains(.shift) { m |= UInt32(shiftKey) }
            guard m & UInt32(cmdKey | optionKey | controlKey) != 0 else { return nil }
            self.init(keyCode: UInt32(event.keyCode), modifiers: m)
        }

        init(keyCode: UInt32, modifiers: UInt32) {
            self.keyCode = keyCode
            self.modifiers = modifiers
        }

        /// How the combo reads, such as ⌥⌘L.
        var display: String {
            var s = ""
            if modifiers & UInt32(controlKey) != 0 { s += "⌃" }
            if modifiers & UInt32(optionKey) != 0 { s += "⌥" }
            if modifiers & UInt32(shiftKey) != 0 { s += "⇧" }
            if modifiers & UInt32(cmdKey) != 0 { s += "⌘" }
            return s + Self.keyName(keyCode)
        }

        /// The combo as a menu item's shortcut, when its key is a letter,
        /// digit or punctuation mark a menu can show.
        var menuShortcut: KeyboardShortcut? {
            let name = Self.keyName(keyCode)
            guard name.count == 1, let c = name.lowercased().first else { return nil }
            var m: SwiftUI.EventModifiers = []
            if modifiers & UInt32(cmdKey) != 0 { m.insert(.command) }
            if modifiers & UInt32(optionKey) != 0 { m.insert(.option) }
            if modifiers & UInt32(controlKey) != 0 { m.insert(.control) }
            if modifiers & UInt32(shiftKey) != 0 { m.insert(.shift) }
            return KeyboardShortcut(KeyEquivalent(c), modifiers: m)
        }

        static func keyName(_ code: UInt32) -> String {
            let names: [Int: String] = [
                kVK_ANSI_A: "A", kVK_ANSI_B: "B", kVK_ANSI_C: "C", kVK_ANSI_D: "D", kVK_ANSI_E: "E", kVK_ANSI_F: "F",
                kVK_ANSI_G: "G", kVK_ANSI_H: "H", kVK_ANSI_I: "I", kVK_ANSI_J: "J", kVK_ANSI_K: "K", kVK_ANSI_L: "L",
                kVK_ANSI_M: "M", kVK_ANSI_N: "N", kVK_ANSI_O: "O", kVK_ANSI_P: "P", kVK_ANSI_Q: "Q", kVK_ANSI_R: "R",
                kVK_ANSI_S: "S", kVK_ANSI_T: "T", kVK_ANSI_U: "U", kVK_ANSI_V: "V", kVK_ANSI_W: "W", kVK_ANSI_X: "X",
                kVK_ANSI_Y: "Y", kVK_ANSI_Z: "Z", kVK_ANSI_0: "0", kVK_ANSI_1: "1", kVK_ANSI_2: "2", kVK_ANSI_3: "3",
                kVK_ANSI_4: "4", kVK_ANSI_5: "5", kVK_ANSI_6: "6", kVK_ANSI_7: "7", kVK_ANSI_8: "8", kVK_ANSI_9: "9",
                kVK_Space: "Space", kVK_Return: "↩", kVK_ANSI_Semicolon: ";", kVK_ANSI_Quote: "'",
                kVK_ANSI_Comma: ",", kVK_ANSI_Period: ".", kVK_ANSI_Slash: "/",
            ]
            return names[Int(code)] ?? "key \(code)"
        }
    }

    private var ref: EventHotKeyRef?
    private let action: () -> Void
    /// This hotkey's number, which the system hands back with each press.
    let id: UInt32

    /// The registered hotkeys by number, and the one app-wide handler that
    /// passes each press to its own: Carbon calls every handler installed
    /// for hotkey presses, whichever key was pressed.
    private static var byID: [UInt32: HotKey] = [:]
    private static var nextID: UInt32 = 1
    private static var handler: EventHandlerRef?

    init(action: @escaping () -> Void) {
        self.action = action
        id = Self.nextID
        Self.nextID += 1
    }

    deinit { unregister() }

    /// Runs the action of the hotkey with this number, if there is one.
    /// It reports whether one ran.
    @discardableResult
    static func fire(_ id: UInt32) -> Bool {
        guard let hk = byID[id] else { return false }
        DispatchQueue.main.async { hk.action() }
        return true
    }

    private static func installHandler() {
        guard handler == nil else { return }
        var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        InstallEventHandler(GetApplicationEventTarget(), { _, event, _ in
            var hkID = EventHotKeyID()
            let got = GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID),
                                        nil, MemoryLayout<EventHotKeyID>.size, nil, &hkID)
            guard got == noErr, hkID.signature == HotKey.signature, HotKey.fire(hkID.id) else {
                return OSStatus(eventNotHandledErr)
            }
            return noErr
        }, 1, &spec, nil, &handler)
    }

    private static let signature = OSType(0x4C534741) // "LSGA"

    /// Registers combo, replacing what was registered. It reports whether
    /// the system took it (another app may hold the same combo).
    @discardableResult
    func register(_ combo: Combo) -> Bool {
        unregister()
        Self.installHandler()
        let hkID = EventHotKeyID(signature: Self.signature, id: id)
        guard RegisterEventHotKey(combo.keyCode, combo.modifiers, hkID, GetApplicationEventTarget(), 0, &ref) == noErr else {
            ref = nil
            return false
        }
        Self.byID[id] = self
        return true
    }

    func unregister() {
        if let ref { UnregisterEventHotKey(ref) }
        ref = nil
        Self.byID[id] = nil
    }
}
