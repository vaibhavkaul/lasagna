import SwiftUI

/// The first-run question, whatever folder Lasagna was started from:
/// Everyday work starts at once; Developer asks where the code lives. A
/// Developer without a code folder is asked that again when the app opens.
/// Later closes it until then.
struct WelcomeSheet: View {
    @Environment(AppStore.self) private var store
    @State private var developer = false
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        let use = store.use
        VStack(alignment: .leading, spacing: 16) {
            if developer || use.ask == UseInfo.askCode {
                Text("Where does your code live?").font(.ui(size: 18, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                Text("Choose where Lasagna should find and clone your repos. You can change this folder in Settings > Workspace.")
                    .font(Theme.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if use.ask == UseInfo.askMode {
                        Button("Back") {
                            error = nil
                            developer = false
                        }
                    }
                    Spacer()
                    if saving { ProgressView().controlSize(.small).accessibilityLabel("Saving workspace") }
                    Button("Later") { store.welcomeLater = true }
                        .keyboardShortcut(.cancelAction)
                    Button("Choose folder…") { choose() }.keyboardShortcut(.defaultAction)
                }
                .disabled(saving)
            } else {
                Text("How will you use Lasagna?").font(.ui(size: 18, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                HStack(alignment: .top, spacing: 12) {
                    ForEach(YourLasagnaSettings.modes.filter { $0.id != UseInfo.workshop }, id: \.id) { m in
                        ModeCard(title: UseInfo.title(m.id), symbol: m.symbol, about: m.about, on: false) {
                            if m.id == UseInfo.developer {
                                error = nil
                                developer = true
                            } else {
                                save { try await store.setUse(mode: m.id) }
                            }
                        }
                    }
                }
                .disabled(saving)
                HStack {
                    Text("You can change this in Settings > Workspace.").font(Theme.meta).foregroundStyle(.secondary)
                    Spacer()
                    if saving { ProgressView().controlSize(.small).accessibilityLabel("Saving workspace") }
                }
            }
            if let error { ErrorText(error) }
        }
        .padding(24)
        .frame(width: 520)
    }

    private func choose() {
        guard let path = pickCodeFolder(store.use) else { return }
        save { try await store.setUse(mode: UseInfo.developer, codeFolder: path) }
    }

    private func save(_ change: @escaping () async throws -> Void) {
        guard !saving else { return }
        saving = true
        error = nil
        Task {
            defer { saving = false }
            do {
                try await change()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}
