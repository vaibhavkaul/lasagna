import AppKit
import SwiftUI

// The steps of a Lasagna machine's setup that need the person: the GitHub
// and Claude sign-ins (cards with a code or a link, never a terminal), the
// repos to clone with the secrets chosen for each, and the parts of the
// Claude setup to copy.

// MARK: - Sign-in cards

/// GitHub's and Claude's sign-in cards for a machine, with the calls that
/// drive them. The same cards come back when a sign-in there runs out.
struct MachineSignInSection: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    let signIns: MachineSignIns
    /// The machine was signed in before: these sign-ins ran out.
    var expired = false
    var live = true
    @State private var github: SignIn?
    @State private var claude: SignIn?
    @State private var codeShownAt: Date?
    @State private var busy: String?
    @State private var tokenFor: String?
    @State private var error: String?

    var body: some View {
        let gh = github ?? signIns.github
        let cl = claude ?? signIns.claude
        VStack(alignment: .leading, spacing: 10) {
            GitHubSignInCard(machine: name, signIn: gh, codeShownAt: codeShownAt, expired: expired, busy: busy == "github",
                             start: { start("github") }, useToken: { tokenFor = "github" })
            ClaudeSignInCard(machine: name, signIn: cl, waitingOnGitHub: !expired && !gh.isSignedIn && !cl.isWaiting,
                             expired: expired, busy: busy == "claude",
                             start: { start("claude") }, send: sendCode, useToken: { tokenFor = "claude" })
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .sheet(item: Binding(get: { tokenFor.map(TokenTarget.init) }, set: { tokenFor = $0?.id })) { t in
            TokenSheet(tool: t.id, machine: name) { token, kind in
                tokenFor = nil
                if let token { signIn(t.id, token: token, kind: kind) }
            }
        }
        .task(id: gh.isWaiting || cl.isWaiting) {
            // While a flow waits on the person, look again every few
            // seconds: it finishes on its own once they approve.
            guard live, gh.isWaiting || cl.isWaiting else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(3))
                if let s = try? await store.client.machineSignIns(box.provider, box.id) {
                    github = s.github
                    claude = s.claude
                    if !s.github.isWaiting && !s.claude.isWaiting {
                        await store.refreshMachines()
                        break
                    }
                }
            }
        }
    }

    struct TokenTarget: Identifiable { let id: String }

    private func start(_ tool: String) {
        guard live else { return }
        busy = tool
        error = nil
        Task {
            do {
                let s = try await store.client.startSignIn(box.provider, box.id, tool: tool)
                if tool == "github" {
                    github = s
                    codeShownAt = Date()
                } else {
                    claude = s
                }
            } catch {
                self.error = error.localizedDescription
            }
            busy = nil
        }
    }

    private func sendCode(_ code: String) {
        guard live else { return }
        busy = "claude"
        error = nil
        Task {
            do {
                claude = try await store.client.sendClaudeCode(box.provider, box.id, code: code)
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            busy = nil
        }
    }

    private func signIn(_ tool: String, token: String, kind: String?) {
        guard live else { return }
        busy = tool
        error = nil
        Task {
            do {
                let s = try await store.client.startSignIn(box.provider, box.id, tool: tool, StartSignIn(token: token, tokenKind: kind))
                if tool == "github" { github = s } else { claude = s }
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            busy = nil
        }
    }
}

/// The card around a sign-in: a title, a status at the right, the body.
private struct SignInFrame<Content: View>: View {
    let title: String
    let symbol: String
    let signedIn: Bool
    var account: String?
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: symbol).foregroundStyle(signedIn ? Palette.success : Palette.primary)
                Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Spacer()
                if signedIn {
                    Label(account.map { "Signed in as \($0)" } ?? "Signed in", systemImage: "checkmark.circle.fill")
                        .font(.ui(size: 12)).foregroundStyle(Palette.success)
                }
            }
            if !signedIn { content() }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }
}

/// GitHub's device-code sign-in: the code, big, with Copy and open
/// github.com, then "waiting" until it's approved and when the code runs
/// out.
struct GitHubSignInCard: View {
    let machine: String
    let signIn: SignIn
    var codeShownAt: Date?
    var expired = false
    var busy = false
    let start: () -> Void
    let useToken: () -> Void
    @State private var copied = false

    var body: some View {
        SignInFrame(title: "Sign in to GitHub", symbol: "person.badge.key", signedIn: signIn.isSignedIn, account: signIn.account) {
            if signIn.isWaiting, let code = signIn.code {
                Text("\(machine) asks GitHub for a sign-in of its own. Enter this code in your browser:")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                Text(code)
                    .font(.system(size: 28, weight: .semibold, design: .monospaced))
                    .tracking(4)
                    .foregroundStyle(Palette.text)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 14)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
                HStack(spacing: 8) {
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(code, forType: .string)
                        copied = true
                        if let u = URL(string: signIn.url ?? "https://github.com/login/device") { NSWorkspace.shared.open(u) }
                        Task {
                            try? await Task.sleep(for: .seconds(4))
                            copied = false
                        }
                    } label: {
                        Label(copied ? "Code copied: paste it on github.com" : "Copy code and open github.com",
                              systemImage: copied ? "checkmark" : "doc.on.doc")
                    }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    Button("Use a token instead…", action: useToken).buttonStyle(LasagnaButton(kind: .quiet))
                }
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Waiting for you to approve… " + CloudMachineFormat.expiresIn(since: codeShownAt))
                        .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                }
                Text("You can revoke this sign-in on GitHub without touching this Mac's.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.faint)
            } else {
                if signIn.state == SignInState.failed, let e = signIn.error {
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
                } else if expired {
                    Text("\(machine)'s GitHub sign-in ran out. Its agents can't push or open PRs until it signs in again.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.warning).fixedSize(horizontal: false, vertical: true)
                } else {
                    Text("The box gets a GitHub sign-in of its own, with a code you approve in this Mac's browser.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 8) {
                    Button(busy ? "Asking GitHub…" : "Get a code", action: start)
                        .buttonStyle(LasagnaButton(kind: .primary)).disabled(busy)
                    Button("Use a token instead…", action: useToken).buttonStyle(LasagnaButton(kind: .quiet))
                }
            }
        }
    }
}

/// Claude's sign-in: open the link, sign in, paste the code Claude shows,
/// Sign in. Or a token.
struct ClaudeSignInCard: View {
    var machine = ""
    let signIn: SignIn
    /// GitHub comes first; Claude's card says so until then.
    var waitingOnGitHub = false
    var expired = false
    var busy = false
    let start: () -> Void
    let send: (String) -> Void
    let useToken: () -> Void
    @State private var code = ""

    var body: some View {
        SignInFrame(title: "Sign in to Claude", symbol: "sparkles", signedIn: signIn.isSignedIn, account: signIn.account) {
            if signIn.isWaiting {
                Text("Open the link, sign in, then paste the code Claude shows you.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                HStack(spacing: 8) {
                    Button("Open sign-in link") {
                        if let u = signIn.url.flatMap(URL.init(string:)) { NSWorkspace.shared.open(u) }
                    }
                    .buttonStyle(LasagnaButton())
                    .disabled(signIn.url == nil)
                    TextField("", text: $code, prompt: Text("Paste code").foregroundStyle(Palette.faint))
                        .lasagnaField()
                        .onSubmit { submit() }
                    Button(busy ? "Signing in…" : "Sign in") { submit() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(busy || code.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                Button("Use a token instead…", action: useToken).buttonStyle(LasagnaButton(kind: .quiet))
            } else {
                if signIn.state == SignInState.failed, let e = signIn.error {
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
                } else if expired {
                    Text("\(machine)'s Claude sign-in ran out. Its works wait at Claude's login until it signs in again.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.warning).fixedSize(horizontal: false, vertical: true)
                } else if waitingOnGitHub {
                    Text("Next, once GitHub is signed in. Its agents use this sign-in, not this Mac's.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                } else {
                    Text("Its agents use a Claude sign-in of their own. You approve it in this Mac's browser.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 8) {
                    Button(busy ? "Starting…" : signIn.state == SignInState.failed ? "Sign in again" : "Get a sign-in link", action: start)
                        .buttonStyle(LasagnaButton(kind: waitingOnGitHub ? .secondary : .primary)).disabled(busy)
                    Button("Use a token instead…", action: useToken).buttonStyle(LasagnaButton(kind: .quiet))
                }
            }
        }
    }

    private func submit() {
        let c = code.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !c.isEmpty, !busy else { return }
        send(c)
        code = ""
    }
}

/// "Use a token instead…": a GitHub token, or a Claude OAuth token or API
/// key, sent to the box only.
struct TokenSheet: View {
    let tool: String
    let machine: String
    let done: (String?, String?) -> Void
    @State private var token = ""
    @State private var apiKey = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(tool == "github" ? "Sign \(machine) in to GitHub with a token" : "Sign \(machine) in to Claude with a token")
                .font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
            Text(tool == "github"
                 ? "A fine-grained or classic token with repo access. It goes to the box only; Lasagna doesn't keep it."
                 : apiKey ? "An Anthropic API key. It goes to the box only; Lasagna doesn't keep it."
                 : "A token from claude setup-token (CLAUDE_CODE_OAUTH_TOKEN). It goes to the box only; Lasagna doesn't keep it.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            if tool == "claude" {
                Picker("", selection: $apiKey) {
                    Text("OAuth token").tag(false)
                    Text("API key").tag(true)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
            }
            SecureField("", text: $token, prompt: Text(tool == "github" ? "ghp_… or github_pat_…" : apiKey ? "sk-ant-api…" : "sk-ant-oat…")
                .foregroundStyle(Palette.faint))
                .lasagnaField()
            HStack {
                Button("Cancel") { done(nil, nil) }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                Button("Sign in") { done(token.trimmingCharacters(in: .whitespacesAndNewlines), apiKey ? "api_key" : nil) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(token.trimmingCharacters(in: .whitespaces).isEmpty)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 460)
        .background(Palette.card)
    }
}

// MARK: - Repos

/// One repo's choices for a machine: clone it, copy its git-crypt key,
/// which .env files.
struct RepoChoice: Hashable {
    var on = false
    var gitCryptKey = false
    var envFiles: Set<String> = []
}

/// The repos to clone on a machine, each with its secrets unticked until
/// chosen: its git-crypt key (only when unlocked here) and its .env files
/// one by one.
struct MachineRepoPicker: View {
    let options: [RepoOption]
    @Binding var choices: [String: RepoChoice]

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(options) { r in
                row(r)
                if r.id != options.last?.id { Divider().overlay(Palette.border) }
            }
            if options.isEmpty {
                Text("No repos found in the work dir. Run lasagna setup in it first.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).padding(12)
            }
        }
        .surface(Palette.canvas, radius: 10)
    }

    private func binding(_ name: String) -> Binding<RepoChoice> {
        Binding(get: { choices[name] ?? RepoChoice() }, set: { choices[name] = $0 })
    }

    private func row(_ r: RepoOption) -> some View {
        let c = binding(r.name)
        return VStack(alignment: .leading, spacing: 6) {
            Toggle(isOn: c.on) {
                HStack(spacing: 8) {
                    RepoBadge(name: r.name)
                    Text(r.name).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    if let o = r.origin { Text(o).font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1) }
                }
            }
            .toggleStyle(.checkbox)
            if c.wrappedValue.on {
                VStack(alignment: .leading, spacing: 4) {
                    if r.gitCrypt == true {
                        Toggle(isOn: c.gitCryptKey) {
                            Text(r.unlocked == true ? "Copy its git-crypt key and unlock it there"
                                 : "Copy its git-crypt key (locked on this Mac: unlock it here first)")
                                .font(.ui(size: 12)).foregroundStyle(r.unlocked == true ? Palette.text2 : Palette.muted)
                        }
                        .toggleStyle(.checkbox)
                        .disabled(r.unlocked != true)
                    }
                    ForEach(r.envFiles ?? [], id: \.self) { f in
                        Toggle(isOn: Binding(get: { c.wrappedValue.envFiles.contains(f) },
                                             set: { on in if on { c.wrappedValue.envFiles.insert(f) } else { c.wrappedValue.envFiles.remove(f) } })) {
                            HStack(spacing: 6) {
                                Text("Copy \(f)").font(.ui(size: 12)).foregroundStyle(Palette.text2)
                                TagChip(text: "secret", color: Palette.warning)
                            }
                        }
                        .toggleStyle(.checkbox)
                    }
                }
                .padding(.leading, 30)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }

    /// The request for the ticked repos.
    static func request(_ choices: [String: RepoChoice]) -> MachineRepos {
        MachineRepos(repos: choices.filter(\.value.on).keys.sorted().map { n in
            let c = choices[n]!
            return MachineRepo(name: n, gitCryptKey: c.gitCryptKey ? true : nil, envFiles: c.envFiles.isEmpty ? nil : c.envFiles.sorted())
        })
    }
}

/// The Repos stage on a machine's page: pick, then Clone.
struct MachineReposStep: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    var live = true
    var options: [RepoOption]?
    var plan: MachineRepos?
    @State private var list: [RepoOption] = []
    @State private var choices: [String: RepoChoice] = [:]
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Clone your repos on \(name)").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Each is cloned from its origin into ~/work. Secrets stay here unless you tick them.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            MachineRepoPicker(options: list, choices: $choices)
            if let error { Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger) }
            HStack(spacing: 8) {
                let n = choices.values.filter(\.on).count
                Button(n == 0 ? "Clone none" : "Clone \(n) repo\(n == 1 ? "" : "s")") { clone(MachineRepoPicker.request(choices)) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking)
                if asking { ProgressView().controlSize(.small) }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
        .task {
            if let options { list = options } else if live, let o = try? await store.client.repoOptions() { list = o }
            if let plan {
                for r in plan.repos {
                    choices[r.name] = RepoChoice(on: true, gitCryptKey: r.gitCryptKey ?? false, envFiles: Set(r.envFiles ?? []))
                }
                // The wizard already chose: send it.
                if live { clone(plan) }
            } else if options != nil, choices.isEmpty, let first = list.first {
                choices[first.name] = RepoChoice(on: true)
            }
        }
    }

    private func clone(_ req: MachineRepos) {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                _ = try await store.client.cloneRepos(box.provider, box.id, req)
                store.machinePlans[box.id]?.repos = nil
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}

// MARK: - Claude setup

/// What's in ~/.claude on this Mac, to copy to a machine: the safe parts
/// ticked, anything with a secret or a path on this Mac unticked and saying
/// why, hooks that call Mac paths named as skipped.
struct ClaudeSetupChecklist: View {
    let items: [ClaudeItem]
    @Binding var chosen: Set<String>

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(items) { it in
                row(it)
                if it.id != items.last?.id { Divider().overlay(Palette.border) }
            }
        }
        .surface(Palette.canvas, radius: 10)
    }

    /// A hook that runs a path on this Mac can't work there: it's named,
    /// not offered.
    static func skipped(_ it: ClaudeItem) -> Bool { it.kind == ClaudeKind.hook && it.macPath == true }

    private func row(_ it: ClaudeItem) -> some View {
        let skip = Self.skipped(it)
        let on = Binding(get: { chosen.contains(it.id) }, set: { v in if v { chosen.insert(it.id) } else { chosen.remove(it.id) } })
        return HStack(alignment: .top, spacing: 10) {
            Toggle("", isOn: on).toggleStyle(.checkbox).labelsHidden().disabled(skip).padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                Text(it.name).font(.ui(size: 13, weight: .medium)).foregroundStyle(skip ? Palette.muted : Palette.text)
                if let d = note(it) {
                    Text(d).font(.ui(size: 12))
                        .foregroundStyle(it.hasSecret == true || it.macPath == true ? Palette.warning : Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 8)
            chip(it)
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }

    private func note(_ it: ClaudeItem) -> String? {
        if Self.skipped(it) { return (it.detail.map { $0 + ". " } ?? "") + "Left off: those paths don't exist on the box." }
        if it.hasSecret == true { return (it.detail.map { $0 + ". " } ?? "") + "It carries a secret. Tick to copy it to the box." }
        if it.macPath == true { return (it.detail.map { $0 + ". " } ?? "") + "It names a path on this Mac. Tick to copy it anyway." }
        return it.detail
    }

    @ViewBuilder private func chip(_ it: ClaudeItem) -> some View {
        if Self.skipped(it) {
            TagChip(text: "skipped")
        } else if it.hasSecret == true {
            TagChip(text: "secret", color: Palette.warning)
        } else if it.macPath == true {
            TagChip(text: "Mac path", color: Palette.warning)
        } else if it.kind == ClaudeKind.plugin {
            TagChip(text: "reinstall", color: Palette.success)
        } else {
            TagChip(text: "copy", color: Palette.success)
        }
    }

    /// The ids ticked to begin with: the daemon's defaults.
    static func defaults(_ items: [ClaudeItem]) -> Set<String> { Set(items.filter { $0.default && !skipped($0) }.map(\.id)) }
}

/// The Claude setup stage on a machine's page: tick, then Copy.
struct ClaudeSetupStep: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    var live = true
    var items: [ClaudeItem]?
    var plan: [String]?
    @State private var list: [ClaudeItem] = []
    @State private var chosen: Set<String> = []
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Bring your Claude setup to \(name)").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
            ClaudeSetupChecklist(items: list, chosen: $chosen)
            Text("Plugins are installed from their marketplaces, not copied.")
                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
            if let error { Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger) }
            HStack(spacing: 8) {
                Button(chosen.isEmpty ? "Copy nothing" : "Copy \(chosen.count) item\(chosen.count == 1 ? "" : "s")") { copy(Array(chosen).sorted()) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking)
                if asking { ProgressView().controlSize(.small) }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
        .task {
            if let items { list = items } else if live, let inv = try? await store.client.claudeInventory() { list = inv.items }
            chosen = ClaudeSetupChecklist.defaults(list)
            if let plan {
                chosen = Set(plan)
                if live { copy(plan) }
            }
        }
    }

    private func copy(_ ids: [String]) {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                _ = try await store.client.copyClaude(box.provider, box.id, items: ids)
                store.machinePlans[box.id]?.claude = nil
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}
