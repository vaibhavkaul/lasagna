import SwiftUI

/// Settings > Approvals: what Lasagna approves without asking. Opening PRs
/// (drafts only, or all) and creating Jira tickets, optionally only in some
/// repos and Jira spaces. The daemon keeps them in the machine's config;
/// a joined machine uses its main's. Each change is saved at once.
struct ApprovalsSettings: View {
    @Environment(AppStore.self) private var store
    var live = true
    @State private var settings: ApprovalSettings?
    @State private var repos: [String]
    @State private var spaces = ""
    @State private var error: String?

    init(live: Bool = true, settings: ApprovalSettings? = nil, repos: [String] = []) {
        self.live = live
        _settings = State(initialValue: settings)
        _repos = State(initialValue: repos)
        _spaces = State(initialValue: settings?.spaces.joined(separator: ", ") ?? "")
    }

    var body: some View {
        Form {
            if let a = settings {
                if a.fromMain == true {
                    Text("This Mac joined a main machine, and its works use the main's Approvals settings. Change them there.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
                Section {
                    Picker("Open pull requests", selection: bind(\.prs)) {
                        Text("Ask me").tag("ask")
                        Text("Auto-approve drafts only").tag("drafts")
                        Text("Auto-approve all").tag("all")
                    }
                    .pickerStyle(.radioGroup)
                    Picker("Create Jira tickets", selection: bind(\.tickets)) {
                        Text("Ask me").tag("ask")
                        Text("Auto-approve").tag("all")
                    }
                    .pickerStyle(.radioGroup)
                } footer: {
                    Text("Before-PR review-profile rules still run first: auto-approve only skips the yes or no. Each auto-approved action leaves a card in the work's chat.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
                Section {
                    let all = (repos + a.repos.filter { !repos.contains($0) }).sorted()
                    if all.isEmpty {
                        Text("No repos yet: run lasagna setup.").font(Theme.meta).foregroundStyle(.secondary)
                    }
                    ForEach(all, id: \.self) { name in
                        Toggle(isOn: Binding(get: { a.repos.contains(name) }, set: { on in
                            var next = a
                            next.repos = on ? (a.repos + [name]).sorted() : a.repos.filter { $0 != name }
                            save(next)
                        })) {
                            HStack(spacing: 7) {
                                RepoBadge(name: name)
                                Text(name)
                            }
                        }
                        .toggleStyle(.checkbox)
                    }
                } header: {
                    Text("Auto-approve PRs only in these repos")
                } footer: {
                    Text("None checked means every repo.").font(Theme.meta).foregroundStyle(.secondary)
                }
                Section {
                    TextField("Jira spaces", text: $spaces, prompt: Text("Every space"))
                        .onSubmit { saveSpaces(a) }
                } header: {
                    Text("Auto-approve tickets only in these Jira spaces")
                } footer: {
                    Text("Space keys, separated by commas (B2B, WEB). Empty means every space. A work's own setting, in its ⋯ menu, wins over all of these.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
            } else if error == nil {
                ProgressView()
            }
            if let error { Text(error).font(Theme.meta).foregroundStyle(Palette.danger) }
        }
        .formStyle(.grouped)
        .disabled(settings?.fromMain == true)
        .onDisappear { if let a = settings { saveSpaces(a) } }
        .task {
            guard live else { return }
            do {
                let a = try await store.client.approvalSettings()
                settings = a
                spaces = a.spaces.joined(separator: ", ")
                repos = ((try? await store.client.repos()) ?? []).map(\.name)
            } catch {
                self.error = "This version of the daemon has no Approvals settings; update Lasagna. (\(error.localizedDescription))"
            }
        }
    }

    private func bind(_ key: WritableKeyPath<ApprovalSettings, String>) -> Binding<String> {
        Binding(get: { settings?[keyPath: key] ?? "ask" }, set: { v in
            guard var next = settings else { return }
            next[keyPath: key] = v
            save(next)
        })
    }

    /// The spaces typed so far, when they changed.
    private func saveSpaces(_ a: ApprovalSettings) {
        let list = Self.spaces(spaces)
        guard list != a.spaces else { return }
        var next = a
        next.spaces = list
        save(next)
    }

    /// Space keys from what was typed: upper case, each once.
    static func spaces(_ text: String) -> [String] {
        var out: [String] = []
        for part in text.split(whereSeparator: { $0 == "," || $0 == " " || $0 == "\n" }) {
            let k = part.trimmingCharacters(in: .whitespaces).uppercased()
            if !k.isEmpty, !out.contains(k) { out.append(k) }
        }
        return out.sorted()
    }

    private func save(_ next: ApprovalSettings) {
        settings = next
        guard live else { return }
        Task {
            do {
                settings = try await store.client.setApprovalSettings(next)
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}
