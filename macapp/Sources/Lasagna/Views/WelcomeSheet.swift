import SwiftUI

/// The first-run question, whatever folder Lasagna was started from:
/// Everyday work starts at once; Developer asks where the code lives. A
/// Developer without a code folder is asked that again when the app opens.
/// Later closes it until then.
struct WelcomeSheet: View {
    @Environment(AppStore.self) private var store
    @State private var developer = false
    @State private var error: String?

    var body: some View {
        let use = store.use
        VStack(alignment: .leading, spacing: 16) {
            if developer || use.ask == UseInfo.askCode {
                Text("Where does your code live?").font(.ui(size: 18, weight: .semibold))
                Text("Pick the folder your repos are in, or where new ones should go. Lasagna clones repos a work needs into it and learns each repo the first time a work edits in it. You can change it later in Settings > Workspace.")
                    .font(Theme.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                HStack {
                    if use.ask == UseInfo.askMode {
                        Button("Back") { developer = false }
                    }
                    Spacer()
                    Button("Later") { store.welcomeLater = true }
                    Button("Choose folder…") { choose() }.keyboardShortcut(.defaultAction)
                }
            } else {
                Text("How will you use Lasagna?").font(.ui(size: 18, weight: .semibold))
                HStack(spacing: 12) {
                    ForEach(YourLasagnaSettings.modes, id: \.id) { m in
                        ModeCard(title: UseInfo.title(m.id), symbol: m.symbol, about: m.about, on: false) {
                            if m.id == UseInfo.developer {
                                developer = true
                            } else {
                                save { try await store.setUse(mode: m.id) }
                            }
                        }
                    }
                }
                Text("You can change this later in Settings > Workspace.").font(Theme.meta).foregroundStyle(.secondary)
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
        Task {
            do {
                try await change()
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}
