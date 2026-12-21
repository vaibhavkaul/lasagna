import AppKit
import SwiftUI

/// Settings > Your Lasagna: the way the app is used. A mode sets every
/// switch below it to its preset; each switch can then be changed. The
/// daemon keeps it, so the web UI and the phone match.
struct YourLasagnaSettings: View {
    @Environment(AppStore.self) private var store
    @State private var error: String?

    static let modes: [(id: String, symbol: String, about: String)] = [
        (UseInfo.everyday, "doc.text.magnifyingglass", "Research, docs, tickets and answers. Code tools stay out of the way."),
        (UseInfo.developer, "chevron.left.forwardslash.chevron.right", "Everything: repos, code changes, pull requests, branches and the terminal."),
    ]

    private static let switches: [(key: WritableKeyPath<UseShow, Bool>, title: String, about: String)] = [
        (\.results, "Results and sources panel", "Docs, sources and linked items beside a work."),
        (\.repos, "Repos in New work", "Off: works start without repos and save what they make in your folder."),
        (\.changes, "Code changes", "The diff and changed files on a work."),
        (\.prs, "Pull requests", "The PR button and PR card on a work."),
        (\.branches, "Branches and worktrees", "The branch on a work and in the list of works."),
        (\.terminal, "Terminal", "The Chat and Terminal switch on a work."),
    ]

    var body: some View {
        let use = store.use
        Form {
            Section {
                HStack(spacing: 12) {
                    ForEach(Self.modes, id: \.id) { m in
                        ModeCard(title: UseInfo.title(m.id), symbol: m.symbol, about: m.about, on: use.mode == m.id) {
                            save { try await store.setUse(mode: m.id) }
                        }
                    }
                }
            } header: {
                Text("How do you use Lasagna?")
            } footer: {
                Text("Switching only changes what you see and how new works start. Nothing is uninstalled and running works keep going. A hidden part still shows on a work that has it, such as a pull request.")
                    .font(Theme.meta).foregroundStyle(.secondary)
            }
            Section {
                ForEach(Self.switches, id: \.title) { s in
                    Toggle(isOn: Binding(get: { use.show[keyPath: s.key] }, set: { on in
                        var show = use.show
                        show[keyPath: s.key] = on
                        save { try await store.setUse(show: show) }
                    })) {
                        Text(s.title)
                        Text(s.about)
                    }
                }
            } header: {
                HStack {
                    Text("What you see")
                    Spacer()
                    if use.custom {
                        Text("Custom ·").foregroundStyle(.secondary)
                        Button("Reset to \(UseInfo.title(use.mode))") { save { try await store.setUse(mode: use.mode) } }
                            .buttonStyle(.link)
                    }
                }
            }
            Section(use.show.repos ? "New works start in" : "New works save in") {
                if use.show.repos {
                    Text("Your repos: each work picks the repo it needs and gets a worktree of its own.")
                } else {
                    LabeledContent {
                        Button("Choose…") { chooseFolder() }
                    } label: {
                        Text((use.folder as NSString).abbreviatingWithTildeInPath).font(Theme.mono).textSelection(.enabled)
                        Text("Each work gets a folder here, named for it, the first time it saves something.")
                    }
                }
            }
            if use.mode == UseInfo.developer {
                Section {
                    LabeledContent {
                        Button("Choose…") { chooseCodeFolder() }
                    } label: {
                        if let code = use.codeFolder, !code.isEmpty {
                            Text((code as NSString).abbreviatingWithTildeInPath).font(Theme.mono).textSelection(.enabled)
                        } else {
                            Text("Not chosen yet").foregroundStyle(.secondary)
                        }
                        Text("Repos a work needs are cloned here, and agents can read it. Lasagna learns each repo the first time a work edits in it.")
                    }
                } header: {
                    Text("Where your code lives")
                }
            }
            Section("New work suggests") {
                let kinds = use.kinds ?? []
                if kinds.isEmpty {
                    Text("Nothing: you describe each work yourself.").foregroundStyle(.secondary)
                } else {
                    Text(kinds.map(\.label).joined(separator: " · "))
                }
            }
            if let error { ErrorText(error) }
        }
        .formStyle(.grouped)
        .task { await store.loadUse() }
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

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.prompt = "Choose"
        panel.directoryURL = URL(fileURLWithPath: store.use.folder)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        save { try await store.setUse(folder: url.path) }
    }

    private func chooseCodeFolder() {
        guard let path = pickCodeFolder(store.use) else { return }
        save { try await store.setUse(codeFolder: path) }
    }
}

/// Asks for the folder where the code lives, starting at the current one
/// or the daemon's suggestion; nil when cancelled.
@MainActor
func pickCodeFolder(_ use: UseInfo) -> String? {
    let panel = NSOpenPanel()
    panel.canChooseDirectories = true
    panel.canChooseFiles = false
    panel.canCreateDirectories = true
    panel.prompt = "Choose"
    panel.message = "Where does your code live?"
    let start = [use.codeFolder, use.codeSuggest].compactMap { $0 }.first { !$0.isEmpty }
    panel.directoryURL = URL(fileURLWithPath: start ?? NSHomeDirectory())
    guard panel.runModal() == .OK, let url = panel.url else { return nil }
    return url.path
}

/// A mode to pick: its icon, name and what it is for.
struct ModeCard: View {
    let title: String
    let symbol: String
    let about: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: symbol).foregroundStyle(on ? Palette.primary : Palette.muted)
                    Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    Spacer(minLength: 0)
                    if on { Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.primary) }
                }
                Text(about).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            .frame(maxWidth: .infinity, minHeight: 84, alignment: .topLeading)
            .background(on ? Palette.primary.opacity(0.08) : Palette.canvas,
                        in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous)
                .strokeBorder(on ? Palette.primary : Palette.border, lineWidth: on ? 1.5 : 1))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}
