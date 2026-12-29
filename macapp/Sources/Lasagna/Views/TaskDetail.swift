import MarkdownUI
import AppKit
import SwiftUI

/// A task's detail, slid over the board: where it is, its pull requests,
/// how to test it, and the decisions its agent made, each one you can
/// change. Changing one, or sending the task back, goes to its agent as a
/// message and moves it back to Building.
struct TaskDetailPanel: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let ask: (String, NeedsKind) -> Void
    /// The decision being changed (its index), or -1 for Send back.
    @State private var editing: Int?
    @State private var note = ""
    @State private var sent: String?
    /// Live: the agent's conversation as it works, in place of the details.
    @State private var live = false

    var body: some View {
        let stage = store.boardStage(work)
        let entry = store.stages.of(work.id)
        HStack(spacing: 0) {
            Color.black.opacity(0.45)
                .contentShape(Rectangle())
                .onTapGesture { close() }
            VStack(alignment: .leading, spacing: 14) {
                header(stage)
                Text(work.summary)
                    .font(.ui(size: 20, weight: .semibold))
                    .foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                StageStrip(current: stage)
                Picker("", selection: $live) {
                    Text("Details").tag(false)
                    Text(work.isWorking ? "Live ●" : "Live").tag(true)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                .help("Watch the agent work: what it reads, runs and says, as it happens")
                if let needs = store.needs(work.id) { needsBanner(needs, stage: stage) }
                if let sent {
                    Text(sent)
                        .font(.ui(size: 12.5))
                        .foregroundStyle(Palette.success)
                        .padding(.horizontal, 12).padding(.vertical, 9)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Palette.success.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
                }
                if live {
                    ChatView(work: work)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(Palette.canvas, in: RoundedRectangle(cornerRadius: 10))
                        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Palette.border, lineWidth: 1))
                        .task(id: work.id) { await store.opened(work.id) }
                } else {
                ScrollView {
                    HStack(alignment: .top, spacing: 20) {
                        VStack(alignment: .leading, spacing: 16) {
                            prSection
                            testSection(entry?.test)
                            nowSection
                            boxSection
                            projectSection
                            partOfSection
                            originSection
                            TaskCostSection(work: work.id).padding(.top, 4)
                        }
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                        decisionsSection(entry?.decisions ?? [])
                            .frame(maxWidth: .infinity, alignment: .topLeading)
                    }
                    .padding(.bottom, 8)
                }
                .scrollIndicators(.automatic)
                }
                footer(stage)
            }
            .padding(.horizontal, 24).padding(.vertical, 18)
            .frame(width: 820)
            .frame(maxHeight: .infinity, alignment: .top)
            .background(Palette.sidebar)
            .overlay(alignment: .leading) { Rectangle().fill(Palette.border).frame(width: 1) }
            .shadow(color: .black.opacity(0.5), radius: 30, x: -10)
        }
        .onExitCommand { close() }
        .onChange(of: work.id) { editing = nil; note = ""; sent = nil }
    }

    private func close() { store.boardDetail = nil }

    // MARK: Header

    private func header(_ stage: BoardStage) -> some View {
        let area = store.areas.list.first { $0.id == store.areas.area(of: work.id) }
        return HStack(spacing: 10) {
            if let area {
                HStack(spacing: 6) {
                    StatusDot(color: AreaColor.color(area.color), size: 7)
                    Text(area.name).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                }
                .padding(.horizontal, 8).padding(.vertical, 3)
                .background(Palette.card, in: Capsule())
            }
            if let p = store.areas.priority(of: work.id) {
                Text(p.title).font(.ui(size: 11, weight: .semibold)).foregroundStyle(p.color)
            }
            Text(stage.title)
                .font(.ui(size: 11.5, weight: .semibold))
                .foregroundStyle(stage.color)
                .padding(.horizontal, 8).padding(.vertical, 3)
                .background(stage.color.opacity(0.15), in: Capsule())
            if work.isWorking || work.waitsOnUser { StatusPill(work: work) }
            Spacer(minLength: 8)
            if let created = work.created {
                Text("Added \(Self.ago(created))")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            Button { close() } label: {
                Image(systemName: "xmark").font(.system(size: 12, weight: .semibold))
                    .frame(width: 26, height: 26)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(Palette.muted)
            .help("Close (Esc)")
            .keyboardShortcut(.cancelAction)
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
            Button("Unblock") { store.unblock(work.id) }
                .buttonStyle(LasagnaButton(kind: .primary))
                .help("It goes back to \(stage.title)")
        }
        .padding(12)
        .background(NeedsKind.amber.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(NeedsKind.amber.opacity(0.45)))
    }

    // MARK: Left column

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
            label(prs.isEmpty ? "REPOS" : "\(prs.count) PULL REQUEST\(prs.count == 1 ? "" : "S")")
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

    private func testSection(_ test: String?) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            label("HOW TO TEST")
            if let test, !test.isEmpty {
                Markdown(MarkdownCache.content(test))
                    .markdownTheme(.lasagna)
                    .textSelection(.enabled)
            } else {
                quiet("The agent writes this when it hands the task over for testing.")
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.canvas, in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Palette.border))
    }

    @ViewBuilder private var nowSection: some View {
        let detail = work.statusDetail ?? ""
        let node = work.node ?? ""
        if !detail.isEmpty || !node.isEmpty || work.isWorking {
            VStack(alignment: .leading, spacing: 5) {
                label("NOW")
                Text(detail.isEmpty ? (work.isWorking ? "Working" : "Idle") : detail)
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.text2)
                    .fixedSize(horizontal: false, vertical: true)
                if !node.isEmpty {
                    Text("on \(node)").font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.faint)
                }
            }
        }
    }

    /// For a project: its plan, and each subtask with where it is.
    @ViewBuilder private var projectSection: some View {
        if let p = store.workshopProjects.of(work.id) {
            let subtasks = p.subtasks ?? []
            VStack(alignment: .leading, spacing: 8) {
                let ready = subtasks.filter { $0.isLinked || $0.stage == "testing" || $0.stage == "done" || $0.status == "completed" }.count
                label(subtasks.isEmpty ? "PROJECT" : "SUBTASKS · \(ready) OF \(subtasks.count) READY")
                if let plan = p.plan, !plan.isEmpty {
                    DisclosureGroup {
                        Markdown(MarkdownCache.content(plan))
                            .markdownTheme(.lasagna)
                            .textSelection(.enabled)
                            .padding(.top, 6)
                    } label: {
                        Text("The plan").font(.ui(size: 12.5)).foregroundStyle(Palette.text2)
                    }
                } else {
                    quiet("Its agent is reading the docs and tickets and writing the plan.")
                }
                ForEach(subtasks) { t in subtaskRow(t) }
            }
        }
    }

    private func subtaskRow(_ t: Subtask) -> some View {
        let stage = t.stage.flatMap(BoardStage.init(rawValue:))
        return Button {
            guard let id = t.workId else { return }
            if t.isLinked {
                store.boardDetail = nil
                store.select(id)
            } else {
                store.boardDetail = id
            }
        } label: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                StatusDot(color: t.isLinked ? Palette.faint : (stage?.color ?? Palette.faint), size: 7)
                VStack(alignment: .leading, spacing: 2) {
                    Text(t.title).font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.text)
                        .lineLimit(2).multilineTextAlignment(.leading)
                    Text(subtaskLine(t, stage)).font(.ui(size: 11)).foregroundStyle(Palette.muted)
                        .lineLimit(2).multilineTextAlignment(.leading)
                }
                Spacer(minLength: 0)
                Text(t.key).font(.ui(size: 10.5, design: .monospaced)).foregroundStyle(Palette.faint)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(t.workId == nil)
        .help(t.isLinked ? "Already under way: open that task" : "Open this subtask")
    }

    private func subtaskLine(_ t: Subtask, _ stage: BoardStage?) -> String {
        var parts: [String] = []
        if t.isLinked {
            parts.append("Linked, already under way")
            if let pr = t.pr, !pr.isEmpty { parts.append(pr.replacingOccurrences(of: "https://github.com/", with: "")) }
        } else if t.status == "completed" {
            parts.append("Completed")
        } else if let stage {
            parts.append(stage.title)
        }
        if let n = t.note, !n.isEmpty { parts.append(n) }
        if let d = t.dependsOn, !d.isEmpty { parts.append("after " + d.joined(separator: ", ")) }
        return parts.joined(separator: " · ")
    }

    /// For a subtask: the project it belongs to.
    /// What it runs on its build box, live.
    @ViewBuilder private var boxSection: some View {
        if let box = work.buildBox, !box.id.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                label("ON ITS BUILD BOX")
                quiet((box.provider.isEmpty ? "" : box.provider.capitalized + " · ") + box.title)
                BoxRunView(work: work.id, full: true)
            }
        }
    }

    @ViewBuilder private var partOfSection: some View {
        if let (p, t) = store.workshopProjects.parent(of: work.id) {
            VStack(alignment: .leading, spacing: 6) {
                label("PART OF A PROJECT")
                Button { store.boardDetail = p.id } label: {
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
                label("FROM YOUR TASK")
                Button {
                    store.boardDetail = nil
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
            label(decisions.isEmpty ? "DECISIONS" : "DECISIONS IT MADE · CHANGE ANY")
            if decisions.isEmpty {
                quiet("None written down yet. Agents decide instead of asking, and list each choice here with why, so you can pick the other option.")
            }
            ForEach(Array(decisions.enumerated()), id: \.offset) { i, d in
                VStack(alignment: .leading, spacing: 6) {
                    Text(d.decision).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                    if let why = d.why, !why.isEmpty {
                        Text(why).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if editing == i {
                        noteEditor(placeholder: "What should it do instead?",
                                   send: "Send back with this note") {
                            "You decided: \(d.decision). Change it: \(note)"
                        }
                    } else {
                        Button("Change this") { editing = i; note = ""; sent = nil }
                            .buttonStyle(.plain)
                            .font(.ui(size: 12, weight: .semibold))
                            .foregroundStyle(Palette.primary)
                    }
                }
                .padding(11)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.card, in: RoundedRectangle(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(editing == i ? Palette.primary : Palette.border, lineWidth: editing == i ? 1.5 : 1))
            }
            if !decisions.isEmpty {
                quiet("A change goes back to Building with your note.")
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

    // MARK: Footer

    private func footer(_ stage: BoardStage) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if editing == -1 {
                noteEditor(placeholder: "What's wrong, or what should change?", send: "Send back") {
                    "Sent back from testing: \(note)"
                }
            }
            HStack(spacing: 8) {
                if stage == .testing || stage == .verified {
                    Button("Done") { store.moveTask(work.id, to: .done); close() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .help("Tested and good. Merging stays yours.")
                    Button("Send back") { editing = -1; note = ""; sent = nil }
                        .buttonStyle(LasagnaButton())
                        .disabled(editing == -1)
                }
                Button("Open chat") { store.select(work.id) }
                    .buttonStyle(LasagnaButton())
                Menu("Move to") {
                    ForEach(BoardStage.allCases) { s in
                        Button(s.title) { store.moveTask(work.id, to: s) }
                            .disabled(store.needs(work.id) == nil && stage == s)
                    }
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
                if store.needs(work.id) == nil {
                    Menu("Needs you") {
                        ForEach(NeedsKind.allCases) { k in
                            Button(k.menuTitle) { ask(work.id, k) }
                        }
                    }
                    .menuStyle(.borderlessButton)
                    .fixedSize()
                }
                Spacer(minLength: 0)
            }
        }
        .padding(.top, 10)
        .overlay(alignment: .top) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    // MARK: Bits

    private func label(_ text: String) -> some View {
        Text(text).font(.ui(size: 10.5, weight: .semibold)).tracking(0.6).foregroundStyle(Palette.faint)
    }

    private func quiet(_ text: String) -> some View {
        Text(text).font(.ui(size: 12)).foregroundStyle(Palette.faint)
            .fixedSize(horizontal: false, vertical: true)
    }

    static func ago(_ unix: Int64) -> String {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .short
        return f.localizedString(for: Date(timeIntervalSince1970: TimeInterval(unix)), relativeTo: Date())
    }
}

/// The six stages as a strip: passed in green, the current one in its
/// colour, the rest grey.
struct StageStrip: View {
    let current: BoardStage

    var body: some View {
        let at = BoardStage.allCases.firstIndex(of: current) ?? 0
        HStack(spacing: 6) {
            ForEach(Array(BoardStage.allCases.enumerated()), id: \.offset) { i, s in
                VStack(alignment: .leading, spacing: 5) {
                    Capsule()
                        .fill(i < at ? BoardStage.verified.color : (i == at ? s.color : Palette.border))
                        .frame(height: 4)
                    Text(s.title)
                        .font(.ui(size: 10.5, weight: i == at ? .semibold : .regular))
                        .foregroundStyle(i <= at ? Palette.text : Palette.faint)
                        .lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Stage: \(current.title)")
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
