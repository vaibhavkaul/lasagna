import SwiftUI

/// The first row scrolls with the pane, so the controls keep the full
/// height of the window on smaller displays.
struct SettingsPaneHeader: View {
    let pane: SettingsPane

    init(_ pane: SettingsPane) { self.pane = pane }

    private var summary: String {
        switch pane {
        case .workspace: "Choose how you work, where new work is saved, and which features you see."
        case .agents: "Choose the default agent for this Mac and check which agents are available."
        case .general: "Manage startup, keyboard shortcuts, notifications, and software updates."
        case .appearance: "Choose a theme and set when Lasagna uses light or dark mode."
        case .voice: "Dictate messages with Whisper. Speech is transcribed locally on this Mac."
        case .connections: "Connect other devices to Lasagna and manage access to Jira."
        }
    }

    var body: some View {
        Section {
            VStack(spacing: 3) {
                Image(systemName: pane.icon.symbol)
                    .font(.system(size: 26, weight: .medium))
                    .foregroundStyle(.white)
                    .frame(width: 46, height: 46)
                    .background(pane.icon.color.gradient, in: RoundedRectangle(cornerRadius: 11, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(.white.opacity(0.2)))
                    .shadow(color: .black.opacity(0.12), radius: 1, y: 1)
                    .padding(.bottom, 7)
                    .accessibilityHidden(true)
                Text(pane.title)
                    .font(.title.bold())
                    .accessibilityAddTraits(.isHeader)
                Text(summary)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 13)
            .frame(maxWidth: .infinity)
        }
    }
}
