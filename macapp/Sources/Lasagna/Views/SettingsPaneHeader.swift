import SwiftUI

/// The first row scrolls with the pane, so the controls keep the full
/// height of the window on smaller displays.
struct SettingsPaneHeader: View {
    let pane: SettingsPane

    init(_ pane: SettingsPane) { self.pane = pane }

    private var summary: String {
        switch pane {
        case .workspace: "Choose how you work, where new tasks are saved, and which features you see."
        case .agents: "Choose the default agent for this Mac and check which agents are available."
        case .general: "Manage startup, keyboard shortcuts, notifications, and software updates."
        case .appearance: "Choose a theme and set when Lasagna uses light or dark mode."
        case .voice: "Dictate messages with Whisper. Speech is transcribed locally on this Mac."
        case .connections: "Connect other devices to Lasagna and manage access to Jira."
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(pane.title)
                .font(.ui(size: 24, weight: .bold))
                .foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            Text(summary)
                .font(.ui(size: 13))
                .foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Keep native grouped controls on the app canvas, aligned with Workspace.
struct SettingsForm<Content: View>: View {
    let pane: SettingsPane
    let content: Content

    init(_ pane: SettingsPane, @ViewBuilder content: () -> Content) {
        self.pane = pane
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            SettingsPaneHeader(pane)
                .padding(.horizontal, 34)
                .padding(.top, 25)
            Form { content }
                .formStyle(.grouped)
                .scrollContentBackground(.hidden)
                // macOS centers grouped rows after they reach 704 pt.
                // Keep the form and its two 20 pt insets at the leading edge.
                .frame(maxWidth: 744)
                .padding(.horizontal, 14)
        }
        .frame(maxWidth: 888)
    }
}
