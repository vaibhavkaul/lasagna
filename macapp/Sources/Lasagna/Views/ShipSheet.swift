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
        let rd = store.diffs[workID]?.repos.first { $0.repo == repo }
        let openPR = repos.first { $0.name == repo }?.prs?.first { ($0.state ?? "") == "OPEN" }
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
                    Text(r.name).fontWeight(.medium).foregroundStyle(Palette.text)
                    Text(r.branch ?? "").foregroundStyle(Palette.muted)
                    Spacer()
                    if let rd {
                        LineCounts(added: rd.added, removed: rd.removed)
                        Text(DiffSheet.pending(rd)).foregroundStyle(Palette.warning)
                    }
                }
                .font(.ui(size: 12))
            }
            if let p = openPR {
                Label("#\(p.number) is already open for this branch. Ask the agent to push to it.",
                      systemImage: "exclamationmark.triangle")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.warning)
            }
            field("Title") {
                TextField("", text: $title).textFieldStyle(.roundedBorder)
            }
            if (rd?.uncommitted ?? 0) > 0 {
                field("Commit message, for the \(rd?.uncommitted ?? 0) uncommitted \((rd?.uncommitted ?? 0) == 1 ? "file" : "files")") {
                    TextField("", text: $commit).textFieldStyle(.roundedBorder)
                }
            }
            field("Description (optional)") {
                TextEditor(text: $prBody)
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
                Button("Continue") {
                    let uncommitted = (rd?.uncommitted ?? 0) > 0
                    store.ship(workID, NewPR(repo: repo, title: title.trimmingCharacters(in: .whitespacesAndNewlines),
                                             body: prBody.isEmpty ? nil : prBody, draft: draft ? true : nil,
                                             commit: uncommitted ? commit.trimmingCharacters(in: .whitespacesAndNewlines) : nil))
                    dismiss()
                }
                .buttonStyle(LasagnaButton(kind: .primary))
                .keyboardShortcut(.defaultAction)
                .disabled(repo.isEmpty || openPR != nil || title.trimmingCharacters(in: .whitespaces).isEmpty
                    || ((rd?.uncommitted ?? 0) > 0 && commit.trimmingCharacters(in: .whitespaces).isEmpty))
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
            Task { await store.loadDiff(workID) }
        }
    }

    private func field(_ label: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
            content()
        }
    }
}
