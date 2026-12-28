import AppKit
import ApplicationServices
import SwiftUI

/// Permission belongs to this copy of Lasagna. Only an explicit window
/// selection and a subsequent control grant can give an agent access.
struct ComputerUseSetup: View {
    @Environment(\.dismiss) private var dismiss
    @State private var trusted: Bool
    @State private var checked = false
    @State private var settingsUnavailable = false
    private let check: () -> Bool

    init(check: @escaping () -> Bool = { AXIsProcessTrusted() }) {
        self.check = check
        _trusted = State(initialValue: check())
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Label(trusted ? "Computer Use" : "Enable Computer Use", systemImage: "cursorarrow.click.2")
                .font(.ui(size: 20, weight: .semibold))
                .accessibilityAddTraits(.isHeader)
            Text("Accessibility lets apps control other apps on your Mac. This experiment only supports the Calculator demo. Browser previews and the test window work without this permission.")
                .foregroundStyle(Palette.text2)
            VStack(alignment: .leading, spacing: 16) {
                step(1, "Open Accessibility", done: trusted) {
                    Text("Go to System Settings → Privacy & Security → Accessibility.")
                    Button("Open Accessibility Settings…") {
                        settingsUnavailable = !NSWorkspace.shared.open(URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")!)
                    }
                    .buttonStyle(LasagnaButton(kind: trusted ? .secondary : .primary))
                    if settingsUnavailable {
                        Text("Open System Settings from the Apple menu and follow the path above.")
                            .foregroundStyle(Palette.warning)
                    }
                }
                step(2, "Turn on Lasagna", done: trusted) {
                    Text("If Lasagna is missing, click + and select this copy of Lasagna.app. Authenticate if macOS asks.")
                    Button("Show Lasagna in Finder") {
                        NSWorkspace.shared.activateFileViewerSelecting([Bundle.main.bundleURL])
                    }.buttonStyle(LasagnaButton())
                }
                step(3, "Return to Lasagna", done: trusted) {
                    if trusted {
                        Text("Access verified. You can try the Calculator demo under Artifacts → Computer Use in a local conversation. Each action needs your approval.")
                    } else {
                        Text("Lasagna checks automatically when you return. If the status hasn’t changed, select Check Again. You still approve each agent action.")
                    }
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface()
            HStack(spacing: 8) {
                Label(trusted ? "Accessibility allowed" : checked ? "Still waiting for access" : "Accessibility required",
                      systemImage: trusted ? "checkmark.circle.fill" : "lock")
                    .foregroundStyle(trusted ? Palette.success : Palette.text2)
                Spacer()
                if !trusted {
                    Button("Check Again") { refresh() }.buttonStyle(LasagnaButton())
                }
                Button(trusted ? "Done" : "Not Now") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: trusted ? .primary : .secondary))
                    .keyboardShortcut(.cancelAction)
            }
        }
        .font(.ui(size: 13))
        .foregroundStyle(Palette.text)
        .fixedSize(horizontal: false, vertical: true)
        .padding(22)
        .frame(width: 500)
        .background(Palette.canvas)
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in refresh() }
    }

    private func refresh() {
        trusted = check()
        checked = true
    }

    private func step<Content: View>(_ number: Int, _ title: String, done: Bool, @ViewBuilder content: () -> Content) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: done ? "checkmark.circle.fill" : "\(number).circle.fill")
                .font(.system(size: 20)).foregroundStyle(done ? Palette.success : Palette.primary)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 7) {
                Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    .accessibilityLabel("Step \(number), \(title)\(done ? ", complete" : "")")
                    .accessibilityAddTraits(.isHeader)
                content()
            }
            .foregroundStyle(Palette.text2)
        }
    }
}
