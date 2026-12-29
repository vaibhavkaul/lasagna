import MarkdownUI
import AppKit
import SwiftUI

/// A task opened in the workshop: what it made or its agent at work on the
/// left, and its PRs and decisions on the right.
struct TaskPage: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let ask: (String, NeedsKind) -> Void
    /// The decision being changed (its index), or -1 for Send back.
    @State private var editing: Int?
    @State private var note = ""
    @State private var sent: String?
    @State private var picked: Pane?
    @State private var files: [ChatArtifact]?
    @State private var file: ChatArtifact?
    /// The decision whose reason shows.
    @State private var openWhy: Int?

    enum Pane: String { case result = "Result", agent = "Agent" }

    private var isProject: Bool { store.workshopProjects.of(work.id) != nil }
    private var panes: [Pane] { [.result, .agent] }
    /// What there is to see: a finished task's result, else its agent.
    private var pane: Pane {
        if let picked { return picked }
        return [.testing, .done].contains(store.boardStage(work)) ? .result : .agent
    }

    var body: some View {
        let stage = store.boardStage(work)
        let entry = store.stages.of(work.id)
        VStack(alignment: .leading, spacing: 14) {
            header(stage)
            if let needs = store.needs(work.id) { needsBanner(needs, stage: stage) }
            if editing == -1 { SendBackField(work: work) { editing = nil } }
            if let sent {
                Text(sent).font(.ui(size: 12.5)).foregroundStyle(Palette.success)
            }
            HStack(alignment: .top, spacing: 20) {
                VStack(alignment: .leading, spacing: 12) {
                    Picker("", selection: Binding(get: { pane }, set: { picked = $0 })) {
                        ForEach(panes, id: \.self) { Text($0.rawValue).tag($0) }
                    }
                    .pickerStyle(.segmented).labelsHidden().fixedSize()
                    switch pane {
                    case .agent:
                        ChatView(work: work)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .clipShape(RoundedRectangle(cornerRadius: Theme.r(10)))
                            .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
                            .task(id: work.id) { await store.opened(work.id) }
                    case .result: result(entry?.test)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                ScrollView {
                    VStack(alignment: .leading, spacing: 22) {
                        waitSection
                        prSection
                        decisionsSection(entry?.decisions ?? [])
                        boxSection
                        partOfSection
                        originSection
                        TaskCostSection(work: work.id)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.bottom, 16)
                }
                .scrollIndicators(.automatic)
                .frame(width: 330)
            }
        }
        .padding(.horizontal, 24).padding(.top, 16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .task(id: work.id) { files = (try? await store.client.artifactIndex(work.id))?.artifacts ?? [] }
    }

    // MARK: Header

    private func header(_ stage: BoardStage) -> some View {
        let name = TaskName(work.summary)
        return HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                Text(name.text).font(.ui(size: 19, weight: .semibold)).foregroundStyle(Palette.text)
                    .lineLimit(2).textSelection(.enabled)
                HStack(spacing: 7) {
                    StatusDot(color: stage.color, size: 8)
                    KeyLine(key: name.key, note: stage.title + (work.isWorking ? ", working now" : ""))
                }
            }
            Spacer(minLength: 16)
            if isProject { Button("Open its room") { store.openRoom(work.id) }.buttonStyle(LasagnaButton()) }
            if stage == .testing || stage == .verified {
                Button("Looks good") { store.moveTask(work.id, to: .done); store.boardDetail = nil }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .help("Marks it done. Merging stays yours.")
                Button("Send back…") { editing = -1; sent = nil }
                    .buttonStyle(LasagnaButton()).disabled(editing == -1)
            }
            Menu { TaskMenu(work: work, ask: ask) } label: { Image(systemName: "ellipsis") }
                .modifier(ThemedMenuStyle()).menuIndicator(.hidden).fixedSize()
                .frame(height: 32)
                .accessibilityLabel("More")
        }
    }

    // MARK: Result

    /// What the agent made, full size, then how to try it.
    private func result(_ test: String?) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                if let files, let shown = file ?? files.last {
                    if files.count > 1 {
                        ScrollView(.horizontal) {
                            HStack(spacing: 6) {
                                ForEach(files) { f in
                                    Button(f.displayName) { file = f }
                                        .buttonStyle(LasagnaButton(kind: f.id == shown.id ? .secondary : .quiet))
                                }
                            }
                        }
                        .scrollIndicators(.never)
                    }
                    if let link = shown.webLink {
                        Button("Open \(shown.displayName)") { NSWorkspace.shared.open(link) }.buttonStyle(LasagnaButton(kind: .primary))
                    } else {
                        ArtifactViewer(work: work, file: shown) { file = nil }
                            .id(shown.id)
                            .frame(height: 520)
                            .clipShape(RoundedRectangle(cornerRadius: Theme.r(10)))
                            .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
                    }
                } else {
                    Demo(work: work).frame(maxWidth: 620).frame(height: 220)
                }
                if let test, !test.isEmpty {
                    label("How to try it")
                    Markdown(MarkdownCache.content(test)).markdownTheme(.lasagna).textSelection(.enabled)
                        .frame(maxWidth: 720, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.bottom, 16)
        }
    }

    @ViewBuilder private var waitSection: some View {
        if let r = store.waitReason(work) {
            VStack(alignment: .leading, spacing: 6) {
                label("Why it waits")
                Text(WaitText.of(r, work, store)).font(.ui(size: 13)).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func needsBanner(_ needs: (kind: NeedsKind, reason: String), stage: BoardStage) -> some View {
        return HStack(alignment: .top, spacing: 10) {
            StatusDot(color: NeedsKind.amber, size: 8).padding(.top, 5)
            VStack(alignment: .leading, spacing: 3) {
                Text("Needs you: \(needs.kind.title.lowercased())")
                    .font(.ui(size: 12.5, weight: .semibold)).foregroundStyle(NeedsKind.amber)
                if !needs.reason.isEmpty {
                    Text(needs.reason).font(.ui(size: 12.5)).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
            }
            Spacer(minLength: 8)
            Button(needs.kind == .plan && isProject ? "See the plan" : "Unblock") {
                if needs.kind == .plan && isProject { store.openRoom(work.id) } else { store.unblock(work.id) }
            }
                .buttonStyle(LasagnaButton(kind: .primary))
                .help("It goes back to \(stage.title)")
        }
        .padding(12)
        .background(NeedsKind.amber.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(NeedsKind.amber.opacity(0.45)))
    }

    /// Every PR the task has, by repo, then the repos with none yet.
    private var prSection: some View {
        let repos = work.repos ?? []
        let repoPRs = repos.flatMap { r in (r.prs ?? []).map { (repo: r.name, pr: $0) } }
        let seen = Set(repoPRs.map(\.pr.url))
        let linked = (work.linkedPrs ?? []).filter { !seen.contains($0.url) }
            .map { (repo: $0.repo.flatMap { $0.split(separator: "/").last.map(String.init) } ?? "", pr: $0) }
        let prs = repoPRs + linked
        let bare = repos.filter { ($0.prs ?? []).isEmpty }
        return VStack(alignment: .leading, spacing: 8) {
            label(prs.isEmpty ? "Repos" : "Pull requests")
            if prs.isEmpty && bare.isEmpty {
                quiet("No repos yet. The agent adds the ones it needs while it plans.")
            }
            ForEach(Array(prs.enumerated()), id: \.offset) { _, item in
                TaskPRRow(repo: item.repo, pr: item.pr)
            }
            ForEach(bare, id: \.name) { r in
                HStack(spacing: 8) {
                    Image(systemName: "folder").foregroundStyle(Palette.faint)
                    Text(r.name).font(.ui(size: 12.5, weight: .medium))
                    if let b = r.branch, !b.isEmpty {
                        Text(b).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    Text("No PR yet").font(.ui(size: 11.5)).foregroundStyle(Palette.faint)
                }
                .padding(.horizontal, 11).padding(.vertical, 9)
                .background(Palette.card, in: RoundedRectangle(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Palette.border))
            }
        }
    }

    /// What it runs on its build box, live.
    @ViewBuilder private var boxSection: some View {
        if let box = work.buildBox, !box.id.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                label("On its build box")
                quiet((box.provider.isEmpty ? "" : box.provider.capitalized + " · ") + box.title)
                BoxRunView(work: work.id)
            }
        }
    }

    /// For a subtask: the project it belongs to.
    @ViewBuilder private var partOfSection: some View {
        if let (p, t) = store.workshopProjects.parent(of: work.id) {
            VStack(alignment: .leading, spacing: 6) {
                label("Part of")
                Button { store.openRoom(p.id) } label: {
                    HStack(spacing: 6) {
                        Text(store.work(p.id)?.summary ?? p.id).lineLimit(2).multilineTextAlignment(.leading)
                        Image(systemName: "arrow.up.forward").font(.ui(size: 10))
                    }
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.accent)
                }
                .buttonStyle(.plain)
                if let n = t.note, !n.isEmpty { quiet(n) }
            }
        }
    }

    /// Where the task came from: your work, and the brief intake wrote.
    @ViewBuilder private var originSection: some View {
        if let (devID, intake) = store.intakes.intakes?.first(where: { $0.value.workshopId == work.id }).map({ ($0.key, $0.value) }) {
            VStack(alignment: .leading, spacing: 6) {
                label("From your task")
                Button {
                    store.select(devID)
                } label: {
                    HStack(spacing: 6) {
                        Text(store.work(devID)?.summary ?? devID).lineLimit(2).multilineTextAlignment(.leading)
                        Image(systemName: "arrow.up.forward").font(.ui(size: 10))
                    }
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.accent)
                }
                .buttonStyle(.plain)
                .help("Open the task you sent: it stays yours, with your own agent")
                if let brief = intake.brief, !brief.isEmpty {
                    DisclosureGroup {
                        Markdown(MarkdownCache.content(brief))
                            .markdownTheme(.lasagna)
                            .textSelection(.enabled)
                            .padding(.top, 6)
                    } label: {
                        Text("Intake's brief").font(.ui(size: 12.5)).foregroundStyle(Palette.text2)
                    }
                }
            }
        }
    }

    // MARK: Decisions

    private func decisionsSection(_ decisions: [TaskDecision]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            label("Decisions it made")
            if decisions.isEmpty {
                quiet("None written down yet.")
            }
            ForEach(Array(decisions.enumerated()), id: \.offset) { i, d in
                VStack(alignment: .leading, spacing: 6) {
                    Text(d.decision).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                    if openWhy == i, let why = d.why, !why.isEmpty {
                        Text(why).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if editing == i {
                        noteEditor(placeholder: "What should it do instead?",
                                   send: "Send back with this note") {
                            "You decided: \(d.decision). Change it: \(note)"
                        }
                    } else {
                        HStack(spacing: 14) {
                            Button("Change") { editing = i; note = ""; sent = nil }
                                .foregroundStyle(Palette.accent)
                            if d.why?.isEmpty == false {
                                Button(openWhy == i ? "Hide why" : "Why") { openWhy = openWhy == i ? nil : i }
                                    .foregroundStyle(Palette.muted)
                            }
                        }
                        .buttonStyle(.plain)
                        .font(.ui(size: 12, weight: .medium))
                    }
                }
                .padding(11)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.card, in: RoundedRectangle(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(editing == i ? Palette.primary : Palette.border, lineWidth: editing == i ? 1.5 : 1))
            }
        }
    }

    /// The note field under a decision, or under Send back.
    private func noteEditor(placeholder: String, send label: String, message: @escaping () -> String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            TextField(placeholder, text: $note, axis: .vertical)
                .lineLimit(2...5)
                .textFieldStyle(.roundedBorder)
            HStack(spacing: 8) {
                Button(label) {
                    store.send(message(), to: work.id)
                    store.moveTask(work.id, to: .building)
                    sent = "Sent back to Building with your note."
                    editing = nil
                    note = ""
                }
                .buttonStyle(LasagnaButton(kind: .primary))
                .disabled(note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                Button("Cancel") { editing = nil; note = "" }
                    .buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
    }

    // MARK: Bits

    private func label(_ text: String) -> some View {
        SectionLabel(text: text)
    }

    private func quiet(_ text: String) -> some View {
        Text(text).font(.ui(size: 12)).foregroundStyle(Palette.faint)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// One pull request: its repo and number, title, and state. Opens it.
struct TaskPRRow: View {
    let repo: String
    let pr: PR

    var body: some View {
        Button {
            if let url = URL(string: pr.url) { NSWorkspace.shared.open(url) }
        } label: {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(repo.isEmpty ? "PR" : repo).font(.ui(size: 12.5, weight: .semibold)).foregroundStyle(Palette.text)
                        Text(verbatim: "#\(pr.number)").font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted)
                    }
                    if let t = pr.title, !t.isEmpty {
                        Text(t).font(.ui(size: 12)).foregroundStyle(Palette.text2).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                HStack(spacing: 6) {
                    StatusDot(color: color, size: 7)
                    Text(state).font(.ui(size: 11.5)).foregroundStyle(Palette.text2)
                }
            }
            .padding(.horizontal, 11).padding(.vertical, 9)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Palette.border))
            .contentShape(RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .help(pr.url)
    }

    private var state: String {
        let s = (pr.state ?? "").lowercased()
        if s == "merged" { return "Merged" }
        if s == "closed" { return "Closed" }
        if pr.draft == true { return "Draft" }
        switch (pr.ci ?? "").lowercased() {
        case "failure", "failed", "failing": return "Checks failing"
        case "pending", "running": return "Checks running"
        default: return "Open"
        }
    }

    private var color: Color {
        switch state {
        case "Merged": Palette.faint
        case "Closed", "Checks failing": Palette.danger
        case "Checks running", "Draft": Palette.warning
        default: Palette.success
        }
    }
}
