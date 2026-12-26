import SwiftUI

/// Commit, push and open a PR from one of the work's repos.
struct ShipSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var repo = ""
    @State private var title = ""
    @State private var commit = ""
    @State private var prBody = ""
    @State private var draft = false
    @State private var checkedDiff: Diff?
    @State private var checkingDiff = false
    @State private var checkError: String?

    /// A PR title with the work's ticket key first.
    static func defaultTitle(_ w: Work) -> String {
        let summary = w.summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let key = w.tickets?.first?.key, !summary.contains(key) else { return summary }
        return key + " " + summary
    }

    /// The repos a PR can come from: those with a worktree.
    static func repos(_ w: Work) -> [WorkRepo] {
        (w.repos ?? []).filter { !($0.worktree ?? "").isEmpty }
    }

    var body: some View {
        let w = store.work(workID)
        let repos = w.map(Self.repos) ?? []
        let rd = checkedDiff?.repos.first { $0.repo == repo }
        let diffError = checkError ?? rd?.error ?? (checkedDiff != nil && rd == nil ? "No changes were returned for this repository." : nil)
        let openPR = repos.first { $0.name == repo }?.prs?.first { ($0.state ?? "") == "OPEN" }
        let uncommitted = rd?.uncommitted ?? 0
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanCommit = commit.trimmingCharacters(in: .whitespacesAndNewlines)
        let canShip = !repo.isEmpty && openPR == nil && !checkingDiff && rd != nil && diffError == nil
            && !cleanTitle.isEmpty && (uncommitted == 0 || !cleanCommit.isEmpty)
        VStack(alignment: .leading, spacing: 14) {
            Text("Commit & open a PR").font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
            if repos.count > 1 {
                Picker("Repo", selection: $repo) {
                    ForEach(repos, id: \.name) { r in Text(r.name).tag(r.name) }
                }
            }
            if let r = repos.first(where: { $0.name == repo }) {
                HStack(spacing: 6) {
                    RepoBadge(name: r.name)
                    Text(r.name).fontWeight(.medium).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle).help(r.name)
                    if let branch = r.branch, !branch.isEmpty {
                        Text(branch).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle).help(branch)
                    }
                    Spacer(minLength: 4)
                    if let rd, diffError == nil {
                        LineCounts(added: rd.added, removed: rd.removed).fixedSize()
                    }
                }
                .font(.ui(size: 12))
                if let rd, diffError == nil, rd.uncommitted > 0 || rd.unpushed > 0 {
                    Text(DiffSheet.pending(rd)).font(.ui(size: 12)).foregroundStyle(Palette.warning)
                }
            }
            if checkingDiff {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Checking repository changes…").foregroundStyle(Palette.muted)
                }
            } else if let diffError, !repo.isEmpty {
                ErrorText(diffError)
                Button("Retry check") { Task { await checkDiff() } }
                    .buttonStyle(LasagnaButton())
            }
            if let p = openPR {
                Label("#\(p.number) is already open for this branch. Ask the agent to push to it.",
                      systemImage: "exclamationmark.triangle")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.warning)
            }
            field("Title") {
                TextField("Title", text: $title, prompt: Text("Pull request title"))
                    .labelsHidden()
                    .textFieldStyle(.roundedBorder)
            }
            if uncommitted > 0 {
                field("Commit message for \(uncommitted) uncommitted \(uncommitted == 1 ? "file" : "files")") {
                    TextField("Commit message", text: $commit, prompt: Text("Commit message"))
                        .labelsHidden()
                        .textFieldStyle(.roundedBorder)
                }
            }
            field("Description (optional)") {
                TextEditor(text: $prBody)
                    .accessibilityLabel("Description (optional)")
                    .font(.ui(size: 13))
                    .scrollContentBackground(.hidden)
                    .padding(6)
                    .frame(height: 90)
                    .surface(Palette.card, radius: 6, stroke: Palette.input)
            }
            Toggle("Open as a draft", isOn: $draft)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
                Button(uncommitted > 0 ? "Commit & Open PR" : "Open PR") {
                    store.ship(workID, NewPR(repo: repo, title: cleanTitle, body: prBody.isEmpty ? nil : prBody,
                                             draft: draft ? true : nil, commit: uncommitted > 0 ? cleanCommit : nil))
                    dismiss()
                }
                .buttonStyle(LasagnaButton(kind: .primary))
                .keyboardShortcut(.defaultAction)
                .disabled(!canShip)
            }
        }
        .font(.ui(size: 13))
        .padding(20)
        .frame(width: 520)
        .background(Palette.canvas)
        .onAppear {
            guard let w else { return }
            if repo.isEmpty { repo = Self.repos(w).first?.name ?? "" }
            if title.isEmpty { title = Self.defaultTitle(w) }
            if commit.isEmpty { commit = w.summary }
        }
        .task { await checkDiff() }
    }

    private func checkDiff() async {
        guard !checkingDiff else { return }
        checkingDiff = true
        checkError = nil
        defer { checkingDiff = false }
        do {
            checkedDiff = try await store.loadDiff(workID)
        } catch {
            if !Task.isCancelled { checkError = "Couldn't check repository changes. " + error.localizedDescription }
        }
    }

    private func field(_ label: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
            content()
        }
    }
}
