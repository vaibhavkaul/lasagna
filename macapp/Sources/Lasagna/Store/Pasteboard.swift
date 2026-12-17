import AppKit

enum Pasteboard {
    /// Puts text on the clipboard in place of what was there.
    static func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}
