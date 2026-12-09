import SwiftUI

/// Where a new rule stands: ready to save, waiting for the daemon to check
/// it, or held up by one thing (with the closest things Lasagna can do).
enum DraftStatus: Equatable {
    case ready
    case checking
    case problem(String, closest: [String])

    var isReady: Bool { self == .ready }
    var isProblem: Bool {
        if case .problem = self { return true }
        return false
    }
}

/// A rule being made: from a sentence (with how each part of it mapped) or
/// step by step (empty).
struct NewRuleDraft: Equatable {
    var workflow: Workflow
    var parts: [WorkflowPart] = []
    /// The rule as the sentence gave it, so a part Lasagna couldn't do is
    /// only resolved by changing that part.
    var original: Workflow
    /// What the daemon said keeps `checked` from being saved.
    var problems: [String] = []
    /// What the daemon said to know about it, when it can be saved.
    var notes: [String] = []
    /// The rule the daemon last checked; problems are about it.
    var checked: Workflow?
    var saving = false

    /// What the daemon's parse says about a part already shown per part.
    static let partProblem = "part of it isn't something Lasagna can do"

    init(workflow: Workflow, parts: [WorkflowPart] = [], problems: [String] = [], notes: [String] = [], checked: Bool = true) {
        self.workflow = workflow
        self.parts = parts
        self.original = workflow
        self.problems = problems.filter { $0 != Self.partProblem }
        self.notes = notes
        self.checked = checked ? workflow.forSaving : nil
    }

    static func stepByStep() -> NewRuleDraft {
        NewRuleDraft(workflow: Workflow(), checked: false)
    }

    /// Parts of the sentence Lasagna can't do that the user hasn't
    /// replaced yet: a trigger part until a trigger is chosen, a scope part
    /// until the scope changes, an action part until the actions change.
    var unresolved: [WorkflowPart] {
        parts.filter { p in
            guard !p.mapped else { return false }
            switch p.role {
            case "trigger": return workflow.trigger.kind.isEmpty || workflow.trigger == original.trigger
            case "scope": return workflow.scope == original.scope
            case "action": return workflow.actions == original.actions
            default: return workflow.forSaving == original.forSaving
            }
        }
    }

    /// One result for the status row and Save alike.
    var status: DraftStatus {
        if let p = unresolved.first {
            var reason = p.reason ?? "Lasagna can't do “\(p.text)”."
            if p.role == "trigger" { reason += " Choose a supported trigger." }
            return .problem(reason, closest: p.closest ?? [])
        }
        if let local = RuleText.problems(workflow).first { return .problem(local, closest: []) }
        if checked != workflow.forSaving { return .checking }
        if let p = problems.first { return .problem(Self.sentenceCase(p), closest: []) }
        return .ready
    }

    var canSave: Bool { status.isReady && !saving }

    static func sentenceCase(_ s: String) -> String {
        guard let f = s.first else { return s }
        let t = f.uppercased() + s.dropFirst()
        return t.hasSuffix(".") ? t : t + "."
    }
}

/// The Workflows page: "when X happens to a work, do Y". New workflow opens
/// a composer (a sentence to check, or step by step), then each rule as a
/// card.
struct WorkflowsPage: View {
    @Environment(AppStore.self) private var store
    @State private var composing: Bool
    @State private var sentence: String
    @State private var parsing = false
    @State private var draft: NewRuleDraft?
    @State private var parseError: String?
    @FocusState private var typing: Bool

    static let examples = [
        "When checks fail, tell the agent to fix them",
        "When a PR opens, have Codex review it",
    ]

    init(previewDraft: NewRuleDraft? = nil, previewSentence: String = "", composing: Bool = false) {
        _draft = State(initialValue: previewDraft)
        _sentence = State(initialValue: previewSentence)
        _composing = State(initialValue: composing || previewDraft != nil)
    }

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: Theme.large) {
                    header
                    if composing { composer }
                    if draft != nil {
                        DraftCard(draft: Binding(get: { draft ?? .stepByStep() }, set: { draft = $0 }),
                                  catalog: store.catalog,
                                  cancel: { draft = nil },
                                  save: save)
                    }
                    if store.workflows.isEmpty && !composing && draft == nil {
                        starter
                    }
                    VStack(spacing: Theme.small + 2) {
                        ForEach(store.workflows) { w in
                            RuleCard(rule: w, catalog: store.catalog, reveal: store.revealRule == w.id)
                                .id(w.id)
                        }
                    }
                }
                .frame(maxWidth: 840, alignment: .leading)
                .padding(.horizontal, 24)
                .padding(.top, 20)
                .padding(.bottom, 32)
                .frame(maxWidth: .infinity, alignment: .center)
            }
            .onAppear { reveal(proxy); takeComposed() }
            .onChange(of: store.revealRule) { _, _ in reveal(proxy) }
            .onChange(of: store.composeRule) { _, _ in takeComposed() }
        }
        .padding(.top, Theme.topBar - 20)
        .background(Palette.canvas)
    }

    /// A sentence written elsewhere (a guest's "Add to a workflow"),
    /// ready to check and turn on.
    private func takeComposed() {
        guard let s = store.composeRule else { return }
        store.composeRule = nil
        sentence = s
        draft = nil
        composing = true
    }

    private func reveal(_ proxy: ScrollViewProxy) {
        guard let id = store.revealRule else { return }
        DispatchQueue.main.async {
            withAnimation { proxy.scrollTo(id, anchor: .top) }
        }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: Theme.medium) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Workflows").font(.ui(size: 22, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Run actions when a pull request, check, or ticket changes.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
            }
            Spacer()
            Button(action: beginCreating) { Label("New workflow", systemImage: "plus") }
                .buttonStyle(LasagnaButton(kind: composing || draft != nil ? .secondary : .primary))
                .help("Make a new workflow")
        }
    }

    /// Say what should happen, then Check workflow; or build it from pills.
    private var composer: some View {
        let empty = sentence.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return VStack(alignment: .leading, spacing: Theme.medium) {
            HStack(alignment: .top, spacing: Theme.small) {
                Image(systemName: WorkflowSymbol.name).font(.ui(size: 13)).foregroundStyle(Palette.pasta).padding(.top, 2)
                TextField("", text: $sentence,
                          prompt: Text("Describe what should happen, e.g. when checks fail, tell the agent to fix them").foregroundStyle(Palette.faint),
                          axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.ui(size: 14))
                    .foregroundStyle(Palette.text)
                    .lineLimit(2...4)
                    .focused($typing)
                    .disabled(parsing)
            }
            if let e = parseError {
                Label(e, systemImage: "exclamationmark.circle.fill")
                    .font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: Theme.small) {
                Button("Build step by step") {
                    parseError = nil
                    draft = .stepByStep()
                }
                .buttonStyle(LasagnaButton(kind: .secondary))
                .disabled(parsing)
                Button("Cancel") {
                    composing = false
                    parseError = nil
                    sentence = ""
                }
                .buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if parsing { ProgressView().controlSize(.small) }
                Button(parsing ? "Checking…" : draft == nil ? "Check workflow" : "Check again", action: parse)
                    .buttonStyle(LasagnaButton(kind: draft == nil ? .primary : .secondary))
                    .keyboardShortcut(.return, modifiers: .command)
                    .disabled(parsing || empty)
                    .help("Check what Lasagna can do (⌘↩)")
            }
        }
        .padding(Theme.large)
        .surface(Palette.card, radius: 12, stroke: typing ? Palette.primary : Palette.border)
    }

    /// The empty page: what a workflow is, and two to start from.
    private var starter: some View {
        VStack(alignment: .leading, spacing: Theme.medium) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Create your first workflow").font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Say it in a sentence. Lasagna checks what it can do, and you review the rule before it's saved.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(spacing: Theme.small) {
                ForEach(Self.examples, id: \.self) { ex in
                    ExampleRow(text: ex) {
                        sentence = ex
                        beginCreating(keep: true)
                    }
                }
            }
        }
        .padding(Theme.large)
        .surface(Palette.card, radius: 12, stroke: Palette.border)
    }

    private func beginCreating() { beginCreating(keep: false) }

    private func beginCreating(keep: Bool) {
        if !keep && draft == nil && !composing { sentence = "" }
        composing = true
        parseError = nil
        DispatchQueue.main.async { typing = true }
    }

    private func parse() {
        let s = sentence.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, !parsing else { return }
        parsing = true
        parseError = nil
        Task {
            defer { parsing = false }
            do {
                let d = try await store.parseWorkflow(s)
                draft = NewRuleDraft(workflow: d.workflow, parts: d.parts ?? [], problems: d.problems ?? [], notes: d.notes ?? [])
            } catch {
                parseError = "Couldn't check that: " + error.localizedDescription
            }
        }
    }

    private func save() {
        guard var d = draft else { return }
        d.saving = true
        draft = d
        Task {
            do {
                var w = d.workflow
                w.on = true
                try await store.saveWorkflow(w)
                draft = nil
                sentence = ""
                composing = false
            } catch {
                d.saving = false
                d.problems = [error.localizedDescription]
                d.checked = d.workflow.forSaving
                draft = d
            }
        }
    }
}

/// An example rule on the empty page: a full-width row that fills the
/// composer with it.
struct ExampleRow: View {
    let text: String
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: Theme.small) {
                Image(systemName: WorkflowSymbol.name).font(.ui(size: 12)).foregroundStyle(Palette.pasta)
                Text(text).font(.ui(size: 13)).foregroundStyle(Palette.text)
                Spacer()
                Image(systemName: "arrow.up.left").font(.ui(size: 11, weight: .semibold)).foregroundStyle(Palette.muted)
            }
            .padding(.horizontal, Theme.medium)
            .frame(height: 36)
            .frame(maxWidth: .infinity)
            .background(hovering ? Palette.hover : Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous).strokeBorder(Palette.border))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help("Use this example")
    }
}

/// A new rule before it's saved: its name, its pills, one result row
/// (ready, or what holds it up with the closest options), and its options.
struct DraftCard: View {
    @Environment(AppStore.self) private var store
    @Binding var draft: NewRuleDraft
    let catalog: WorkflowCatalog
    let cancel: () -> Void
    let save: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.medium) {
            VStack(alignment: .leading, spacing: 4) {
                NameField(text: $draft.workflow.name)
                if let s = draft.workflow.sentence, !s.isEmpty {
                    Text("From “\(s)”").font(.ui(size: 12)).foregroundStyle(Palette.faint)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            RuleSentence(rule: $draft.workflow, catalog: catalog)
            PlanTakesChoice(rule: $draft.workflow)
            VStack(alignment: .leading, spacing: 6) {
                statusRow
                if !draft.status.isProblem && draft.checked == draft.workflow.forSaving {
                    RuleNotes(notes: draft.notes)
                }
            }
            HStack(spacing: Theme.large) {
                RuleOptions(rule: $draft.workflow)
                Spacer()
                Button("Cancel", action: cancel).buttonStyle(LasagnaButton(kind: .quiet))
                Button(draft.saving ? "Saving…" : "Save", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(!draft.canSave)
                    .help(draft.canSave ? "Save it, on" : "Fix what the row above says first")
            }
            .toggleStyle(.checkbox)
            .font(.ui(size: 13))
            .foregroundStyle(Palette.text2)
        }
        .padding(Theme.large)
        .surface(Palette.card, radius: 12, stroke: Palette.primary.opacity(0.6))
        .task(id: draft.workflow) { await check() }
    }

    @ViewBuilder private var statusRow: some View {
        switch draft.status {
        case .ready:
            Label("Ready to save", systemImage: "checkmark.circle.fill")
                .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.success)
        case .checking:
            HStack(spacing: Theme.small) {
                ProgressView().controlSize(.small)
                Text("Checking…").font(.ui(size: 13)).foregroundStyle(Palette.muted)
            }
        case let .problem(reason, closest):
            FlowLayout(spacing: Theme.small, lineSpacing: Theme.small) {
                Label(reason, systemImage: "exclamationmark.circle.fill")
                    .font(.ui(size: 13)).foregroundStyle(Palette.danger)
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(closest, id: \.self) { c in
                    Button(c) { use(c) }.buttonStyle(LasagnaButton(kind: .secondary))
                }
            }
        }
    }

    /// Asks the daemon about the rule once the user stops changing it, when
    /// nothing the app can see already holds it up.
    private func check() async {
        let w = draft.workflow.forSaving
        guard draft.checked != w, RuleText.problems(draft.workflow).isEmpty else { return }
        try? await Task.sleep(for: .milliseconds(400))
        guard !Task.isCancelled else { return }
        let answer: WorkflowProblems
        do {
            answer = try await store.checkWorkflow(w)
        } catch {
            answer = WorkflowProblems(problems: ["Couldn't check it: " + error.localizedDescription])
        }
        guard !Task.isCancelled, draft.workflow.forSaving == w else { return }
        draft.problems = answer.problems
        draft.notes = answer.notes ?? []
        draft.checked = w
    }

    /// A closest option: the trigger it names, or the action (in place of
    /// the one Lasagna couldn't do).
    private func use(_ label: String) {
        var w = draft.workflow
        if let t = catalog.triggers.first(where: { $0.label == label }) {
            w.trigger = WorkflowTrigger(kind: t.id)
        } else if let a = catalog.actions.first(where: { $0.label == label }) {
            w.actions.append(WorkflowAction(kind: a.id))
        } else if let s = catalog.scopes.first(where: { $0.label == label }) {
            w.scope = WorkflowScope(kind: s.id)
        }
        draft.workflow = w
    }
}

/// Ask me first and Once per PR. Neither applies to a Before rule: it holds
/// the agent until its takes are back, so it can't wait for the user, and
/// it runs on each try rather than once per PR.
struct RuleOptions: View {
    @Binding var rule: Workflow

    var body: some View {
        if !WorkflowTriggerKind.isGuarded(rule.trigger.kind) {
            Toggle("Ask me first", isOn: Binding(get: { rule.asksFirst }, set: { rule.asksFirst = $0 }))
            Toggle("Once per PR", isOn: $rule.oncePerPr)
        }
    }
}

/// What the daemon says to know about a rule that can be saved, like where
/// a Before rule runs: quiet lines, not problems.
struct RuleNotes: View {
    let notes: [String]

    var body: some View {
        ForEach(notes, id: \.self) { n in
            Label(n, systemImage: "info.circle")
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// A rule's name as a visible field.
struct NameField: View {
    @Binding var text: String

    var body: some View {
        TextField("", text: $text, prompt: Text("Name this workflow").foregroundStyle(Palette.faint))
            .textFieldStyle(.plain)
            .font(.ui(size: 14, weight: .semibold))
            .foregroundStyle(Palette.text)
            .padding(.horizontal, Theme.small)
            .frame(height: 30)
            .frame(maxWidth: 320)
            .surface(Palette.input.opacity(0.25), radius: 7, stroke: Palette.input)
            .accessibilityLabel("Workflow name")
    }
}

/// A saved rule: compact (name, switch, Edit, the rule in words, its last
/// run), or, while editing, its name, pills, options and Cancel / Save.
struct RuleCard: View {
    @Environment(AppStore.self) private var store
    let rule: Workflow
    let catalog: WorkflowCatalog
    var reveal = false
    @State private var edit: Workflow
    @State private var editing: Bool
    @State private var saving = false
    @State private var problem: String?
    @State private var notes: [String] = []
    @State private var confirmDelete = false

    init(rule: Workflow, catalog: WorkflowCatalog, reveal: Bool = false, editing: Bool = false) {
        self.rule = rule
        self.catalog = catalog
        self.reveal = reveal
        _edit = State(initialValue: rule)
        _editing = State(initialValue: editing || reveal)
    }

    private var dirty: Bool { edit.forSaving != rule.forSaving }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.small) {
            HStack(spacing: Theme.small + 2) {
                if editing {
                    NameField(text: $edit.name)
                } else {
                    Text(rule.name).font(.ui(size: 14, weight: .semibold))
                        .foregroundStyle(rule.on ? Palette.text : Palette.muted)
                }
                if rule.asksFirst {
                    Text("ASKS FIRST").font(.ui(size: 11, weight: .bold)).foregroundStyle(Palette.warning)
                }
                Spacer()
                IconButton(symbol: "pencil", help: "Edit workflow", active: editing) {
                    if editing && !dirty { editing = false } else { editing = true }
                }
                .accessibilityLabel("Edit \(rule.name)")
                Menu {
                    Button("Edit") { editing = true }
                    Divider()
                    Button("Delete…", role: .destructive) { confirmDelete = true }
                } label: {
                    Image(systemName: "ellipsis").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.muted)
                        .frame(width: 28, height: 28)
                }
                .modifier(ThemedMenuStyle())
                .menuIndicator(.hidden)
                .fixedSize()
                .help("More")
                .accessibilityLabel("More for \(rule.name)")
                Toggle("Turn \(rule.name) on", isOn: Binding(get: { rule.on }, set: { store.setWorkflowOn(rule, $0) }))
                    .toggleStyle(.switch)
                    .controlSize(.small)
                    .labelsHidden()
                    .tint(Palette.success)
                    .help(rule.on ? "On: turn it off" : "Off: turn it on")
            }
            if editing {
                RuleSentence(rule: $edit, catalog: catalog)
                PlanTakesChoice(rule: $edit)
                if problem == nil && RuleText.problems(edit).isEmpty {
                    RuleNotes(notes: notes)
                }
                HStack(spacing: Theme.large) {
                    RuleOptions(rule: $edit)
                    Spacer()
                    if let p = problem ?? RuleText.problems(edit).first {
                        Label(p, systemImage: "exclamationmark.circle.fill").foregroundStyle(Palette.danger)
                    }
                    Button("Cancel") {
                        edit = rule
                        problem = nil
                        editing = false
                    }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                    Button(saving ? "Saving…" : "Save") { save() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(saving || !dirty || !RuleText.problems(edit).isEmpty)
                }
                .toggleStyle(.checkbox)
                .font(.ui(size: 13))
                .foregroundStyle(Palette.text2)
            } else {
                Text(RuleText.summary(rule, catalog)).font(.ui(size: 13))
                    .foregroundStyle(rule.on ? Palette.text2 : Palette.muted)
                    .lineLimit(2)
                    .truncationMode(.tail)
                    .fixedSize(horizontal: false, vertical: true)
                    .help(RuleText.summary(rule, catalog))
            }
            LastRunView(run: rule.lastRun)
        }
        .padding(.horizontal, Theme.large)
        .padding(.vertical, Theme.medium)
        .surface(Palette.card, radius: 12, stroke: editing ? Palette.primary.opacity(0.6) : Palette.border)
        .onChange(of: rule) { _, new in
            // A refresh never wipes what the user is changing.
            if !saving && !(editing && dirty) { edit = new }
        }
        .onChange(of: reveal) { _, on in
            if on { editing = true }
        }
        .onAppear {
            if reveal { store.revealRule = nil }
        }
        .task(id: editing ? edit.forSaving : nil) { await checkNotes() }
        .confirmationDialog("Delete “\(rule.name)”?", isPresented: $confirmDelete) {
            Button("Delete", role: .destructive) { store.deleteWorkflow(rule) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("It stops running. Works it already ran on keep what it did.")
        }
    }

    /// While editing, asks the daemon what to know about the rule (where a
    /// Before rule runs, say). Its problems still show when saving.
    private func checkNotes() async {
        guard editing, RuleText.problems(edit).isEmpty else {
            notes = []
            return
        }
        let w = edit.forSaving
        try? await Task.sleep(for: .milliseconds(400))
        guard !Task.isCancelled, let answer = try? await store.checkWorkflow(w), !Task.isCancelled,
              edit.forSaving == w else { return }
        notes = answer.problems.isEmpty ? (answer.notes ?? []) : []
    }

    private func save() {
        saving = true
        problem = nil
        Task {
            defer { saving = false }
            do {
                try await store.saveWorkflow(edit)
                editing = false
            } catch {
                problem = error.localizedDescription
            }
        }
    }
}

/// A rule's last run: "Never ran", or a disclosure with its outcome, when,
/// where, and what it did or why it stopped.
struct LastRunView: View {
    let run: WorkflowRun?
    @State private var open = false

    var body: some View {
        if let r = run {
            DisclosureGroup(isExpanded: $open) {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(RuleText.outcome(r.state)).font(.ui(size: 12, weight: .semibold)).foregroundStyle(color(r.state))
                        Text("· " + RuleText.ago(r.date)).foregroundStyle(Palette.muted)
                        if let on = RuleText.on(r) { Text("· " + on).foregroundStyle(Palette.muted) }
                    }
                    Text("Because " + r.why).foregroundStyle(Palette.text2)
                    if let b = r.before {
                        Text(BeforeText.headline(b) + " " + b.takes.map { BeforeText.entry($0, phase: b.phase) }.joined(separator: ", "))
                            .foregroundStyle(Palette.text2)
                        Text(BeforeText.status(b)).foregroundStyle(Palette.muted)
                    }
                    let lines = r.state == RunState.done || r.state == RunState.failed ? (r.did ?? []) : (r.plan ?? [])
                    ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                        Text((r.state == RunState.skipped || r.isPending ? "Would: " : "✓ ") + l).foregroundStyle(Palette.text2)
                    }
                    if let e = r.error, !e.isEmpty {
                        Label(e, systemImage: "exclamationmark.circle.fill").foregroundStyle(Palette.danger)
                    }
                }
                .font(.ui(size: 12))
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, 4)
            } label: {
                Text("Last run: " + RuleText.lastRanShort(r)).font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            .tint(Palette.muted)
        } else {
            Text("Never ran").font(.ui(size: 12)).foregroundStyle(Palette.faint)
        }
    }

    private func color(_ s: String) -> Color {
        switch s {
        case RunState.failed: return Palette.danger
        case RunState.pending: return Palette.warning
        case RunState.done: return Palette.success
        default: return Palette.muted
        }
    }
}

/// "2 workflows" in a work's header: the rules that watch it.
struct WorkflowsChip: View {
    @Environment(AppStore.self) private var store
    let count: Int

    var body: some View {
        Button { store.openWorkflows() } label: {
            HStack(spacing: 4) {
                Image(systemName: WorkflowSymbol.name).foregroundStyle(Palette.pasta)
                Text(count == 1 ? "1 workflow" : "\(count) workflows")
            }
            .font(.ui(size: 12))
            .foregroundStyle(Palette.muted)
            .padding(.horizontal, 7)
            .frame(height: 22)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Workflows that watch this work")
        .fixedSize()
    }
}
