import AppKit
import SwiftUI

// The step of a Lasagna machine's setup that needs the person: the GitHub
// and Claude sign-ins (cards with a code or a link, never a terminal).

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
                ErrorText(error)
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
                        Pasteboard.copy(code)
                        copied = true
                        if let u = SafeURL.web(signIn.url ?? "https://github.com/login/device", hosts: SafeURL.gitHubSignIn) {
                            NSWorkspace.shared.open(u)
                        }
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
                    ErrorText(e)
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
                        if let u = signIn.url.flatMap({ SafeURL.web($0, hosts: SafeURL.claudeSignIn) }) { NSWorkspace.shared.open(u) }
                    }
                    .buttonStyle(LasagnaButton())
                    .disabled(signIn.url.flatMap { SafeURL.web($0, hosts: SafeURL.claudeSignIn) } == nil)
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
                    ErrorText(e)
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
