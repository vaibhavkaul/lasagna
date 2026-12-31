import MarkdownUI
import AppKit
import SwiftUI

/// A task opened in the workshop: its agents at work on the left, and how
/// to try it, its PRs and decisions on the right.
struct TaskPage: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let ask: (String, NeedsKind) -> Void
    /// The decision being changed (its index), or -1 for Send back.
    @State private var editing: Int?
    @State private var note = ""
    @State private var sent: String?
    /// The decision whose reason shows.
    @State private var openWhy: Int?
    /// Whose chat shows, when the task has several agents.
    @State private var agent: String?

    private var project: Project? { store.workshopProjects.parent(of: work.id)?.project }
    private var inside: [Work] { store.inside(work.id) }
    /// Whose chat, PRs and decisions show: the one you picked, else the one
    /// that needs you, else one at work, else the task's own.
    private var shown: Work {
        if let agent, let w = store.work(agent) { return w }
        if store.asked(work) != nil { return work }
        return inside.first { store.asked($0) != nil } ?? inside.first(where: \.isWorking) ?? work
    }
    private var isProject: Bool { store.workshopProjects.of(work.id) != nil }

    var body: some View {
        let stage = store.boardStage(work)
        let shown = shown, inside = inside
        let entry = store.stages.of(shown.id)
        VStack(alignment: .leading, spacing: 14) {
            header(stage)
            if editing == -1 { SendBackField(work: work) { editing = nil } }
            if let sent {
                Text(sent).font(.ui(size: 12.5)).foregroundStyle(Palette.success)
            }
            HStack(alignment: .top, spacing: 20) {
                VStack(alignment: .leading, spacing: 12) {
                    if project != nil || !inside.isEmpty {
                        AgentTabs(project: project.flatMap { store.work($0.id) }, lead: work, inside: inside, shown: shown.id) { agent = $0; editing = nil }
                    }
                    WorkshopAgent(work: shown)
                        .id(shown.id)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .clipShape(RoundedRectangle(cornerRadius: Theme.r(10)))
                        .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
                        .task(id: shown.id) { await store.opened(shown.id) }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                if store.main.artifactWorkID == shown.id {
                    ArtifactPanel(work: shown)
                        .clipShape(RoundedRectangle(cornerRadius: Theme.r(10)))
                        .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
                } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 22) {
                        if project == nil, stage == .testing || stage == .verified, let test = entry?.test, !test.isEmpty {
                            TrySteps(work: work, test: test)
                        }
                        waitSection
                        prSection
                        decisionsSection(entry?.decisions ?? [])
                        boxSection
                        partOfSection
                        originSection
                        TaskCostSection(work: shown.id)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.bottom, 16)
                }
                .scrollIndicators(.automatic)
                .frame(width: 330)
                }
            }
        }
        .padding(.horizontal, 24).padding(.top, 16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    // MARK: Header

    private func header(_ stage: BoardStage) -> some View {
        let name = TaskName(work.summary)
        return HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                Text.agent(work.agentName, name.text, weight: .bold).font(.ui(size: 19, weight: .semibold)).foregroundStyle(Palette.text)
                    .lineLimit(2).textSelection(.enabled)
                HStack(spacing: 7) {
                    StatusDot(color: stage.color, size: 8)
                    KeyLine(key: name.key, note: store.headline(work))
                }
            }
            Spacer(minLength: 16)
            if isProject { Button("Open its room") { store.openRoom(work.id) }.buttonStyle(LasagnaButton()) }
            if stage == .testing, let project {
                Button("See how it's verified") { store.openRoom(project.id, .verify) }.buttonStyle(LasagnaButton())
                    .help("It's tested with the rest of its phase, in one running app")
            } else if stage == .testing || stage == .verified, store.asked(shown) == nil {
                Button("Looks good") { store.looksGood(work.id) }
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

    @ViewBuilder private var waitSection: some View {
        if let r = store.waitReason(shown) {
            VStack(alignment: .leading, spacing: 6) {
                label("Why it waits")
                Text(WaitText.of(r, shown, store)).font(.ui(size: 13)).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// Every PR the task has, by repo, then the repos with none yet.
    private var prSection: some View {
        let repos = shown.repos ?? []
        let repoPRs = repos.flatMap { r in (r.prs ?? []).map { (repo: r.name, pr: $0) } }
        let seen = Set(repoPRs.map(\.pr.url))
        let linked = (shown.linkedPrs ?? []).filter { !seen.contains($0.url) }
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
        if let box = shown.buildBox, !box.id.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                label("On its build box")
                quiet((box.provider.isEmpty ? "" : box.provider.capitalized + " · ") + box.title)
                BoxRunView(work: shown.id)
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
                    store.send(message(), to: shown.id)
                    store.moveTask(shown.id, to: .building)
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

/// Everyone you can talk to about a task: the project's lead, the task's own
/// agent and the ones it split its work between, each with where it stands.
private struct AgentTabs: View {
    @Environment(AppStore.self) private var store
    /// The project's own agent, for one of its tasks.
    let project: Work?
    let lead: Work
    let inside: [Work]
    let shown: String
    let pick: (String) -> Void

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 190), spacing: 8, alignment: .top)], alignment: .leading, spacing: 8) {
            if let project { tab(project, title: "Project lead") }
            tab(lead, title: inside.isEmpty ? "This task's agent" : "Lead agent of this task")
            ForEach(inside) { tab($0, title: TaskName($0.summary).text) }
        }
    }

    private func tab(_ w: Work, title: String) -> some View {
        let why = store.stopped(w)
        let on = w.id == shown
        let stage = store.boardStage(w)
        return Button { pick(w.id) } label: {
            VStack(alignment: .leading, spacing: 4) {
                Text.agent(w.agentName, title).font(.ui(size: 12.5, weight: on ? .semibold : .regular)).foregroundStyle(Palette.text)
                    .lineLimit(2, reservesSpace: true).multilineTextAlignment(.leading)
                HStack(spacing: 6) {
                    StatusDot(color: why != nil ? NeedsKind.amber : w.isWorking ? Palette.accent : stage.color, size: 7)
                    Text(why ?? (w.isWorking ? "Working now" : store.asked(w) != nil ? "For you, later" : stage == .testing || stage == .done ? stage.title : "Stopped"))
                        .foregroundStyle(why != nil ? NeedsKind.amber : Palette.muted).lineLimit(1)
                    Spacer(minLength: 4)
                    if let pr = w.allPRs.first?.pr { Text(verbatim: "#\(pr.number)").monospacedDigit().foregroundStyle(Palette.muted) }
                }
                .font(.ui(size: 11.5))
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(on ? Palette.selected : Palette.card, radius: 8, stroke: on ? Palette.accent : Palette.border)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(w.titleLine)
        .contextMenu { RenameAgentButton(work: w) }
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// What a task stopped for, right above where you type: do it, answer it,
/// and its agent goes on.
struct NeedsCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    @State private var answer = ""

    var body: some View {
        if let needs = store.needs(work.id) {
            let plan = needs.kind == .plan, now = store.work(work.id).map { store.stopped($0) != nil } ?? true
            let color = now ? NeedsKind.amber : Palette.muted
            VStack(alignment: .leading, spacing: 10) {
                Text(now ? plan ? "\(who) needs you to agree" : "\(who) needs an answer" : needs.kind == .live ? "Before it goes live" : needs.kind == .setup ? "To verify it" : "It can wait").font(.ui(size: 13, weight: .semibold)).foregroundStyle(color)
                ScrollView {
                    Markdown(MarkdownCache.content(needs.reason)).markdownTheme(.lasagna).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(maxHeight: 180).fixedSize(horizontal: false, vertical: true)
                if let then = entry?.then.nonEmpty {
                    (Text("Then: ").fontWeight(.semibold) + Text(then.inlineMarkdown)).font(.ui(size: 13)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
                }
                let options = entry?.options ?? []
                if !options.isEmpty {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 8) { picks(options) }
                        VStack(alignment: .leading, spacing: 8) { picks(options) }
                    }
                }
                if plan, store.workshopProjects.of(work.id) != nil {
                    Button("Look at the plan") { store.openRoom(work.id, .plan) }.buttonStyle(LasagnaButton(kind: .primary))
                } else {
                    HStack(alignment: .bottom, spacing: 8) {
                        TextField(plan ? "Say what to change" : !options.isEmpty ? "Or write your own answer" : "Answer it, or say what you did", text: $answer, axis: .vertical).lineLimit(1...4).lasagnaField().onSubmit(go)
                        if options.isEmpty || !trimmed.isEmpty {
                            Button(!trimmed.isEmpty ? "Reply and continue" : plan ? "Build it" : "It's done, carry on", action: go).buttonStyle(LasagnaButton(kind: .primary))
                        }
                    }
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(10)))
            .surface(color.opacity(0.1), radius: 10, stroke: color.opacity(0.5))
        } else if let q = store.work(work.id).flatMap(store.question) {
            // It only asked in the chat, so the answer goes there too.
            VStack(alignment: .leading, spacing: 8) {
                Text("\(who) needs an answer").font(.ui(size: 13, weight: .semibold)).foregroundStyle(NeedsKind.amber)
                Text(q.inlineMarkdown).font(.ui(size: 14)).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                Text("Reply below. \(who) waits until you do.").font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(10)))
            .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
        }
    }

    private var entry: TaskStage? { store.stages.of(work.id) }
    private var who: String { work.agentName.nonEmpty ?? "Its agent" }
    @ViewBuilder private func picks(_ options: [String]) -> some View {
        ForEach(Array(options.enumerated()), id: \.offset) { i, o in
            Button(o) { store.unblock(work.id, note: o) }.buttonStyle(LasagnaButton(kind: i == 0 ? .primary : .secondary))
        }
    }
    private var trimmed: String { answer.trimmingCharacters(in: .whitespacesAndNewlines) }
    private func go() { store.unblock(work.id, note: trimmed) }
}
