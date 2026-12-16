import Foundation

// The workflows' types (internal/api/workflows.go): the user's rules, "when
// X happens to a work, do Y", and each firing of one.

enum WorkflowTriggerKind {
    static let ticketStatus = "ticket_status"
    /// The Before triggers: the daemon's guard holds the agent's PR or
    /// commit while the rule runs.
    static let beforePR = "before_pr"
    static let beforeCommit = "before_commit"

    /// "A plan is ready": the guard sees the agent present its plan.
    static let planReady = "plan_ready"

    static func isBefore(_ kind: String) -> Bool { kind == beforePR || kind == beforeCommit }
    /// The triggers the guard sees, which can't ask first.
    static func isGuarded(_ kind: String) -> Bool { isBefore(kind) || kind == planReady }
}

enum WorkflowScopeKind {
    static let any = "any"
    static let repo = "repo"
    static let ticketPrefix = "ticket_prefix"
    static let machine = "machine"
}

enum WorkflowActionKind {
    static let tellAgent = "tell_agent"
    static let reviewHelper = "review_helper"
    static let requestReviewer = "request_reviewer"
    static let notify = "notify"
    static let moveTicket = "move_ticket"
    static let pin = "pin"
    static let unpin = "unpin"
    static let complete = "complete"
    static let buildBox = "build_box"
    /// "Get a review profile's take": the id stays prereview.
    static let preReview = "prereview"
}

enum RunState {
    static let pending = "pending"
    static let running = "running"
    static let done = "done"
    static let failed = "failed"
    static let skipped = "skipped"
}

struct Workflow: Codable, Hashable, Identifiable {
    var id: String = ""
    var name: String = ""
    var on: Bool = true
    var sentence: String?
    var trigger = WorkflowTrigger()
    var scope = WorkflowScope()
    var actions: [WorkflowAction] = []
    var askFirst: Bool?
    var oncePerPr: Bool = true
    var created: Int64?
    var lastRun: WorkflowRun?

    var asksFirst: Bool {
        get { askFirst ?? false }
        set { askFirst = newValue }
    }

    enum CodingKeys: String, CodingKey {
        case id, name, on, sentence, trigger, scope, actions, askFirst, oncePerPr, created, lastRun
    }

    init() {}

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        on = try c.decodeIfPresent(Bool.self, forKey: .on) ?? false
        sentence = try c.decodeIfPresent(String.self, forKey: .sentence)
        trigger = try c.decodeIfPresent(WorkflowTrigger.self, forKey: .trigger) ?? WorkflowTrigger()
        scope = try c.decodeIfPresent(WorkflowScope.self, forKey: .scope) ?? WorkflowScope()
        actions = try c.decodeIfPresent([WorkflowAction].self, forKey: .actions) ?? []
        askFirst = try c.decodeIfPresent(Bool.self, forKey: .askFirst)
        oncePerPr = try c.decodeIfPresent(Bool.self, forKey: .oncePerPr) ?? true
        created = try c.decodeIfPresent(Int64.self, forKey: .created)
        lastRun = try c.decodeIfPresent(WorkflowRun.self, forKey: .lastRun)
    }

    /// The rule as it is saved: without what GET /workflows adds.
    var forSaving: Workflow {
        var w = self
        w.lastRun = nil
        return w
    }
}

struct WorkflowTrigger: Codable, Hashable {
    var kind: String = ""
    var status: String?
}

struct WorkflowScope: Codable, Hashable {
    var kind: String = WorkflowScopeKind.any
    var value: String?
}

struct WorkflowAction: Codable, Hashable {
    var kind: String
    var text: String?
    var helper: String?
    var reviewer: String?
    var status: String?
    var box: String?
    /// The first of `teammates`, kept for daemons from before a take could
    /// name several.
    var teammate: String?
    /// What a review does with what it found: fix (the default), report or
    /// comment.
    var outcome: String?
    /// The teammates (GitHub logins) prereview gets a take from, one each.
    var teammates: [String]?

    enum CodingKeys: String, CodingKey {
        case kind, text, helper, reviewer, status, box, teammate, outcome, teammates
    }

    /// Who prereview gets a take from: `teammates`, or an older daemon's
    /// one `teammate`. Setting it keeps both in step.
    var takers: [String] {
        get {
            if let t = teammates, !t.isEmpty { return t }
            return (teammate ?? "").isEmpty ? [] : [teammate!]
        }
        set {
            teammates = newValue.isEmpty ? nil : newValue
            teammate = newValue.first
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(kind, forKey: .kind)
        try c.encodeIfPresent(text, forKey: .text)
        try c.encodeIfPresent(helper, forKey: .helper)
        try c.encodeIfPresent(reviewer, forKey: .reviewer)
        try c.encodeIfPresent(status, forKey: .status)
        try c.encodeIfPresent(box, forKey: .box)
        try c.encodeIfPresent(outcome, forKey: .outcome)
        // Always both: newer daemons read teammates, older ones teammate.
        let t = takers
        if !t.isEmpty {
            try c.encode(t, forKey: .teammates)
            try c.encode(t[0], forKey: .teammate)
        }
    }
}

enum ReviewOutcome {
    static let fix = "fix"
    static let standard = [
        CatalogItem(id: "fix", label: "fix findings"),
        CatalogItem(id: "report", label: "report"),
        CatalogItem(id: "comment", label: "comment on PR"),
    ]
}

struct WorkflowRun: Codable, Hashable, Identifiable {
    var id: String
    var rule: String
    var ruleName: String
    var work: String
    var workSummary: String?
    var trigger: String
    var why: String
    var pr: String?
    var ref: String?
    var state: String
    var plan: [String]?
    var did: [String]?
    var error: String?
    var created: Int64
    var updated: Int64?
    /// The round of a Before rule: the takes it held the PR or commit for.
    var before: BeforeRound?
    /// The round of a plan rule (or of takes got from the plan card).
    var planning: PlanRound?
    /// How the latest message it sent the agent went.
    var delivery: DeliveryStatus?

    var isPending: Bool { state == RunState.pending }
    var date: Date { Date(timeIntervalSince1970: TimeInterval(created)) }
}

/// One round of a Before rule on a work: the agent went to open a PR (or
/// commit), Lasagna held it and got each named teammate's take.
struct BeforeRound: Codable, Hashable {
    /// pr or commit.
    var kind: String
    var repo: String?
    var phase: String
    var takes: [BeforeTake]

    var isCommit: Bool { kind == BeforePhase.commit }
}

/// One teammate's take in a Before round.
struct BeforeTake: Codable, Hashable {
    var login: String
    var name: String?
    /// running, done or failed.
    var state: String
    var findings: Int
    var prereview: String?
    var error: String?

    var firstName: String {
        (name ?? "").split(separator: " ").first.map(String.init) ?? login
    }
}

/// Teammates' takes on a plan the agent presented: show attaches them to
/// the plan's card; revise sent them to the agent first.
struct PlanRound: Codable, Hashable {
    var mode: String
    var phase: String
    var plan: String
    var takes: [PlanTake]
    /// The plan presented after the takes went back.
    var revised: String?
    var note: String?
    /// Lasagna holds the plan until Start: nothing has started.
    var held: Bool?
    /// The plans presented in the round: 2 and up are revisions.
    var version: Int?
    /// How Start approved the plan: manual or auto.
    var start: String?

    var isOpen: Bool { phase != PlanPhase.approved && phase != PlanPhase.ended }
    var isRevise: Bool { mode == PlanOutcome.revise }
    var isHeld: Bool { held == true }
    /// The takes came back after the plan was approved.
    var isAfter: Bool { phase == PlanPhase.after }
    /// The plan as last presented.
    var latest: String { (revised ?? "").isEmpty ? plan : revised! }
    /// Concerns not sent to the agent yet, "login/id", in the takes' order.
    var unsent: [String] {
        takes.flatMap { t in t.concerns.filter { !(t.sent ?? []).contains($0.id) }.map(t.key) }
    }
    /// Whether the card shows with no plan dialog on screen: a plan held
    /// for Start, one starting or being revised, or takes back after the
    /// plan was approved.
    var needsCard: Bool {
        isOpen && (isHeld || phase == PlanPhase.starting || phase == PlanPhase.sent || isAfter)
    }

    /// The first names of the takes whose concerns went to the agent.
    var shapedBy: [String] { takes.filter { !($0.sent ?? []).isEmpty }.map(\.firstName) }

    /// "Shaped by Dana's and Priya's takes", or, when nobody raised
    /// anything, that they had no concerns.
    var shapedLine: String {
        let names = shapedBy
        if names.isEmpty {
            let all = takes.filter { $0.state == "done" }.map(\.firstName)
            return all.isEmpty ? "The takes didn't finish" : Teammate.profiles(all) + " had no concerns"
        }
        return "Shaped by takes from " + Teammate.profiles(names)
    }
}

/// One teammate's take on a plan.
struct PlanTake: Codable, Hashable, Identifiable {
    var login: String
    var name: String?
    var avatar: Bool?
    /// running, done or failed.
    var state: String
    var concerns: [PreReviewFinding]
    var sent: [String]?
    var error: String?

    var id: String { login }
    var firstName: String { (name ?? "").split(separator: " ").first.map(String.init) ?? login }
    var fullName: String { (name ?? "").isEmpty ? login : name! }
    var isRunning: Bool { state == "running" }
    var failed: Bool { state == "failed" }
    /// A concern's id as the plan card sends it back: "login/id".
    func key(_ c: PreReviewFinding) -> String { login + "/" + c.id }
}

enum PlanPhase {
    static let taking = "taking"
    static let ready = "ready"
    static let sent = "sent"
    static let revised = "revised"
    static let timedOut = "timed_out"
    static let approved = "approved"
    static let ended = "ended"
    static let starting = "starting"
    static let after = "after"
}

enum PlanOutcome {
    static let show = "show"
    static let revise = "revise"
}

/// POST /works/{id}/plan: what the plan card's buttons do.
struct PlanAction: Codable {
    static let approve = "approve"
    static let address = "address"
    static let sendBack = "send_back"
    /// A held plan: start it (the "manually approve edits" way, or in
    /// auto mode), or send feedback.
    static let start = "start"
    static let startAuto = "start_auto"
    static let feedback = "feedback"
    /// Takes back after approval: their concerns to the agent, or not.
    static let send = "send"
    static let dismiss = "dismiss"
    var seen: String?
    var action: String
    var run: String?
    var concerns: [String]?
    var text: String?
}

enum PlanText {
    /// "Dana", "Dana and Priya", "Dana, Priya and Marcus".
    static func and(_ names: [String]) -> String {
        switch names.count {
        case 0: return ""
        case 1: return names[0]
        default: return names.dropLast().joined(separator: ", ") + " and " + names.last!
        }
    }
}

enum BeforePhase {
    static let pr = "pr"
    static let commit = "commit"
    static let holding = "holding"
    static let sent = "sent"
    static let clear = "clear"
    static let timedOut = "timed_out"
    static let fixed = "fixed"
    static let done = "done"
}

struct WorkflowList: Codable, Hashable {
    var workflows: [Workflow]
    var on: Int
}

struct CatalogItem: Codable, Hashable, Identifiable {
    var id: String
    var label: String
    var group: String?
    /// The kind of value it takes: text, status, helper, reviewer, box,
    /// repo, prefix, machine; nil for none.
    var value: String?
}

struct WorkflowCatalog: Codable, Hashable {
    var triggers: [CatalogItem]
    var scopes: [CatalogItem]
    var actions: [CatalogItem]
    var helpers: [String]
    var repos: [String]
    var machines: [String]
    var boxes: [String]
    /// What a review can do with its findings; older daemons don't say.
    var outcomes: [CatalogItem]?
    /// Teammates with a built profile; older daemons don't say.
    var teammates: [String]?
    /// Their names by login ("dortiz": "Dana Ortiz").
    var teammateNames: [String: String]?

    /// A teammate's first name, or their login when the name isn't known.
    func firstName(_ login: String) -> String {
        teammateNames?[login]?.split(separator: " ").first.map(String.init) ?? login
    }

    /// A teammate's full name, or their login.
    func fullName(_ login: String) -> String {
        let n = teammateNames?[login] ?? ""
        return n.isEmpty ? login : n
    }

    var reviewOutcomes: [CatalogItem] { (outcomes?.isEmpty == false ? outcomes : nil) ?? ReviewOutcome.standard }

    /// The items of a list grouped as their menus show them, in order.
    static func grouped(_ items: [CatalogItem]) -> [(group: String, items: [CatalogItem])] {
        var out: [(String, [CatalogItem])] = []
        for it in items {
            let g = it.group ?? ""
            if let i = out.firstIndex(where: { $0.0 == g }) {
                out[i].1.append(it)
            } else {
                out.append((g, [it]))
            }
        }
        return out
    }

    func trigger(_ id: String) -> CatalogItem? { triggers.first { $0.id == id } }
    func action(_ id: String) -> CatalogItem? { actions.first { $0.id == id } }
}

struct WorkflowPart: Codable, Hashable {
    var text: String
    var role: String
    var mapped: Bool
    var `as`: String?
    var reason: String?
    var closest: [String]?
}

struct WorkflowDraft: Codable, Hashable {
    var workflow: Workflow
    var parts: [WorkflowPart]?
    var problems: [String]?
    /// What to know about a rule that can be saved, like where it runs.
    var notes: [String]?
    var ok: Bool
}

struct WorkflowProblems: Codable, Hashable {
    var problems: [String]
    var notes: [String]?
}

struct Notice: Codable, Hashable {
    var work: String?
    var title: String
    var body: String?
}

extension WorkflowCatalog {
    /// The lists as Lasagna has them, before GET /workflows/catalog answers
    /// (and for previews): no helpers, repos, machines or boxes.
    static let standard = WorkflowCatalog(
        triggers: [
            CatalogItem(id: "plan_ready", label: "A plan is ready", group: "Planning"),
            CatalogItem(id: "before_pr", label: "Before a PR is opened", group: "Before"),
            CatalogItem(id: "before_commit", label: "Before a commit", group: "Before"),
            CatalogItem(id: "pr_opened", label: "PR opened", group: "Pull request"),
            CatalogItem(id: "pr_ready", label: "Ready for review", group: "Pull request"),
            CatalogItem(id: "review_comments", label: "New review comments", group: "Pull request"),
            CatalogItem(id: "changes_requested", label: "Changes requested", group: "Pull request"),
            CatalogItem(id: "approved", label: "Approved", group: "Pull request"),
            CatalogItem(id: "merged", label: "Merged", group: "Pull request"),
            CatalogItem(id: "closed", label: "Closed without merging", group: "Pull request"),
            CatalogItem(id: "checks_failed", label: "Checks failed", group: "Checks"),
            CatalogItem(id: "checks_passed", label: "Checks passed", group: "Checks"),
            CatalogItem(id: "ticket_status", label: "Ticket status changed", group: "Ticket", value: "status"),
            CatalogItem(id: "ticket_linked", label: "Ticket linked", group: "Ticket"),
        ],
        scopes: [
            CatalogItem(id: "any", label: "any work"),
            CatalogItem(id: "repo", label: "a repo", value: "repo"),
            CatalogItem(id: "ticket_prefix", label: "tickets starting with", value: "prefix"),
            CatalogItem(id: "machine", label: "a machine", value: "machine"),
        ],
        actions: [
            CatalogItem(id: "tell_agent", label: "Tell the agent", group: "Agents", value: "text"),
            CatalogItem(id: "review_helper", label: "Review with another agent", group: "Agents", value: "helper"),
            CatalogItem(id: "prereview", label: "Get a review profile's take", group: "Agents", value: "teammate"),
            CatalogItem(id: "request_reviewer", label: "Request a reviewer", group: "GitHub and tickets", value: "reviewer"),
            CatalogItem(id: "move_ticket", label: "Move the ticket", group: "GitHub and tickets", value: "status"),
            CatalogItem(id: "notify", label: "Notify me", group: "Lasagna", value: "text"),
            CatalogItem(id: "pin", label: "Pin the work", group: "Lasagna"),
            CatalogItem(id: "unpin", label: "Unpin the work", group: "Lasagna"),
            CatalogItem(id: "complete", label: "Mark the work complete", group: "Lasagna"),
            CatalogItem(id: "build_box", label: "Switch build box", group: "Lasagna", value: "box"),
        ],
        helpers: [], repos: [], machines: [], boxes: ["This Mac"])
}

/// How a rule reads as words: each pill's label, and what's missing.
enum RuleText {
    static let placeholders = "{pr} {pr_url} {repo} {branch} {ticket} {ticket_status} {work} {ci_failures}"

    static func trigger(_ t: WorkflowTrigger, _ cat: WorkflowCatalog) -> String? {
        guard !t.kind.isEmpty else { return nil }
        let label = cat.trigger(t.kind)?.label ?? t.kind
        if let s = t.status, !s.isEmpty { return label + " to " + s }
        return label
    }

    static func scope(_ s: WorkflowScope) -> String {
        let v = s.value ?? ""
        switch s.kind {
        case WorkflowScopeKind.repo: return v.isEmpty ? "a repo…" : v
        case WorkflowScopeKind.ticketPrefix: return v.isEmpty ? "tickets…" : "tickets " + v + (v.hasSuffix("-") ? "…" : "-…")
        case WorkflowScopeKind.machine: return v.isEmpty ? "a machine…" : "works on " + v
        default: return "any work"
        }
    }

    static func short(_ s: String, _ n: Int = 40) -> String {
        s.count > n ? String(s.prefix(n - 1)) + "…" : s
    }

    /// What prereview can do with its findings, as its outcome menu shows
    /// them; Before rules say what happens to the held PR or commit.
    static func takeOutcomes(trigger: String) -> [CatalogItem] {
        switch trigger {
        case WorkflowTriggerKind.beforePR:
            return [CatalogItem(id: ReviewOutcome.fix, label: "fix, then open"), CatalogItem(id: "report", label: "report, don't hold")]
        case WorkflowTriggerKind.beforeCommit:
            return [CatalogItem(id: ReviewOutcome.fix, label: "fix, then commit"), CatalogItem(id: "report", label: "report, don't hold")]
        case WorkflowTriggerKind.planReady:
            return [CatalogItem(id: PlanOutcome.show, label: "show with the plan"), CatalogItem(id: PlanOutcome.revise, label: "revise the plan first")]
        default:
            return [CatalogItem(id: ReviewOutcome.fix, label: "fix findings"), CatalogItem(id: "report", label: "report")]
        }
    }

    /// The outcome prereview starts with: fix in a Before rule, else report.
    static func defaultTakeOutcome(trigger: String) -> String {
        if trigger == WorkflowTriggerKind.planReady { return PlanOutcome.show }
        return WorkflowTriggerKind.isBefore(trigger) ? ReviewOutcome.fix : "report"
    }

    /// A prereview action's outcome, as words.
    static func takeOutcome(_ a: WorkflowAction, trigger: String) -> String {
        let id = a.outcome ?? defaultTakeOutcome(trigger: trigger)
        let all = takeOutcomes(trigger: trigger)
        return all.first { $0.id == id }?.label ?? all[trigger == WorkflowTriggerKind.planReady ? 0 : 1].label
    }

    /// "Get a take from Dana, Priya", or "Get a take from…" when no one is
    /// named yet.
    static func takeFrom(_ a: WorkflowAction, _ cat: WorkflowCatalog) -> String {
        let t = a.takers
        return t.isEmpty ? "Get a take from…" : "Get a take from " + t.map(cat.firstName).joined(separator: ", ")
    }

    static func action(_ a: WorkflowAction, _ cat: WorkflowCatalog, room: Int = 40, trigger: String = "") -> String {
        func v(_ x: String?) -> String? { (x ?? "").trimmingCharacters(in: .whitespaces).isEmpty ? nil : x }
        switch a.kind {
        case WorkflowActionKind.tellAgent:
            return v(a.text).map { "Tell the agent: “\(short($0, room))”" } ?? "Tell the agent…"
        case WorkflowActionKind.notify:
            return v(a.text).map { "Notify me: “\(short($0, room == 40 ? 28 : room))”" } ?? "Notify me…"
        case WorkflowActionKind.reviewHelper:
            let outcome = cat.reviewOutcomes.first { $0.id == (a.outcome ?? ReviewOutcome.fix) }?.label ?? "fix findings"
            return v(a.helper).map { "Review with \($0) → \(outcome)" } ?? "Review with…"
        case WorkflowActionKind.preReview:
            return a.takers.isEmpty ? takeFrom(a, cat) : takeFrom(a, cat) + " → " + takeOutcome(a, trigger: trigger)
        case WorkflowActionKind.requestReviewer:
            return v(a.reviewer).map { "Request review from \($0)" } ?? "Request a reviewer…"
        case WorkflowActionKind.moveTicket:
            return v(a.status).map { "Move the ticket to \($0)" } ?? "Move the ticket to…"
        case WorkflowActionKind.buildBox:
            return v(a.box).map { "Switch build box to \($0)" } ?? "Switch build box…"
        default:
            return cat.action(a.kind)?.label ?? a.kind
        }
    }

    /// Whether an action has the value it needs.
    static func complete(_ a: WorkflowAction) -> Bool {
        func has(_ x: String?) -> Bool { !(x ?? "").trimmingCharacters(in: .whitespaces).isEmpty }
        switch a.kind {
        case WorkflowActionKind.tellAgent, WorkflowActionKind.notify: return has(a.text)
        case WorkflowActionKind.reviewHelper: return has(a.helper)
        case WorkflowActionKind.preReview: return !a.takers.isEmpty
        case WorkflowActionKind.requestReviewer: return has(a.reviewer)
        case WorkflowActionKind.moveTicket: return has(a.status)
        case WorkflowActionKind.buildBox: return has(a.box)
        default: return true
        }
    }

    static func scopeComplete(_ s: WorkflowScope) -> Bool {
        s.kind == WorkflowScopeKind.any || !(s.value ?? "").trimmingCharacters(in: .whitespaces).isEmpty
    }

    /// What keeps a rule from being saved, as far as the app can tell; the
    /// daemon checks it again against what the machine has.
    static func problems(_ w: Workflow) -> [String] {
        var out: [String] = []
        if w.name.trimmingCharacters(in: .whitespaces).isEmpty { out.append("Give it a name.") }
        if w.trigger.kind.isEmpty { out.append("Choose a trigger.") }
        if !scopeComplete(w.scope) { out.append("Say which \(w.scope.kind == WorkflowScopeKind.ticketPrefix ? "ticket prefix" : w.scope.kind == WorkflowScopeKind.repo ? "repo" : "machine").") }
        if w.actions.isEmpty { out.append("Add at least one action.") }
        if w.actions.contains(where: { !complete($0) }) { out.append("Fill in what each action needs.") }
        return out
    }

    /// "12 min ago".
    static func ago(_ d: Date, now: Date = Date()) -> String {
        let s = Int(now.timeIntervalSince(d))
        switch s {
        case ..<60: return "just now"
        case ..<3600: return "\(s / 60) min ago"
        case ..<86400: return "\(s / 3600)h ago"
        case ..<172_800: return "yesterday"
        default: return "\(s / 86400) days ago"
        }
    }

    /// The rule in words: "When PR opened in any work → Review with codex".
    static func summary(_ w: Workflow, _ cat: WorkflowCatalog) -> String {
        var parts = ["When " + (trigger(w.trigger, cat) ?? "(no trigger)") + " in " + scope(w.scope)]
        // Messages get more room here than on a pill: the card wraps to two lines.
        parts += w.actions.map { action($0, cat, room: 160, trigger: w.trigger.kind) }
        return parts.joined(separator: " → ")
    }

    /// How a run ended, as a word.
    static func outcome(_ state: String) -> String {
        switch state {
        case RunState.done: return "Done"
        case RunState.failed: return "Failed"
        case RunState.skipped: return "Skipped"
        case RunState.pending: return "Waiting for you"
        case RunState.running: return "Running"
        default: return state
        }
    }

    /// The work or PR a run was about.
    static func on(_ r: WorkflowRun) -> String? {
        if let ref = r.ref, !ref.isEmpty { return ref }
        if let s = r.workSummary, !s.isEmpty { return s }
        return nil
    }

    /// "12 min ago on api #815 · Done".
    static func lastRanShort(_ r: WorkflowRun) -> String {
        ago(r.date) + (on(r).map { " on " + $0 } ?? "") + " · " + (r.before.map { BeforeText.short($0.phase) } ?? outcome(r.state))
    }

    /// "last ran 12 min ago on api #815", or "never ran".
    static func lastRan(_ r: WorkflowRun?) -> String {
        guard let r else { return "never ran" }
        let on = r.ref?.isEmpty == false ? r.ref! : (r.workSummary ?? "")
        let when = r.isPending ? "wanted to run " : "last ran "
        return when + ago(r.date) + (on.isEmpty ? "" : " on " + on)
    }
}

/// How a Before round reads: each take, and where the PR or commit stands.
enum BeforeText {
    /// "Before PR:" or "Before commit:".
    static func headline(_ b: BeforeRound) -> String {
        b.isCommit ? "Before commit:" : "Before PR:"
    }

    /// "Dana (2 findings, sent to the agent)", "Priya (no concerns)". Not
    /// "sent" until the agent has the findings.
    static func entry(_ t: BeforeTake, phase: String, delivered: Bool = true) -> String {
        let name = t.firstName
        switch t.state {
        case RunState.running: return name + " (still looking…)"
        case RunState.failed: return name + " (couldn't finish)"
        default: break
        }
        if t.findings == 0 { return name + " (no concerns)" }
        let count = t.findings == 1 ? "1 finding" : "\(t.findings) findings"
        let sent = (phase == BeforePhase.sent || phase == BeforePhase.fixed) && delivered
        return name + " (" + count + (sent ? ", sent to the agent" : "") + ")"
    }

    /// Where the held PR or commit stands.
    static func status(_ b: BeforeRound) -> String {
        let c = b.isCommit
        switch b.phase {
        case BeforePhase.holding: return c ? "Holding the commit while they look" : "Holding the PR while they look"
        case BeforePhase.sent: return "Findings for the agent. Its next try goes through."
        case BeforePhase.clear: return "No concerns. Its next try goes through."
        case BeforePhase.timedOut:
            return c ? "The takes didn't finish in time, so the commit went through."
                : "The takes didn't finish in time, so the PR went through."
        case BeforePhase.fixed: return c ? "Fixed, committed" : "Fixed, PR opened"
        case BeforePhase.done: return c ? "Committed" : "PR opened"
        default: return b.phase
        }
    }

    /// Whether a round in this phase typed a message into the agent (the
    /// findings, the all-clear, or that the takes didn't finish), so its
    /// card shows how that went.
    static func sends(_ phase: String) -> Bool {
        phase == BeforePhase.sent || phase == BeforePhase.clear || phase == BeforePhase.timedOut
    }

    /// A round's phase as a word or two, for "Last run: … · Sent to the agent".
    static func short(_ phase: String) -> String {
        switch phase {
        case BeforePhase.holding: return "Holding"
        case BeforePhase.sent: return "Sent to the agent"
        case BeforePhase.clear: return "No concerns"
        case BeforePhase.timedOut: return "Let through"
        case BeforePhase.fixed: return "Fixed"
        case BeforePhase.done: return "Done"
        default: return phase
        }
    }
}
