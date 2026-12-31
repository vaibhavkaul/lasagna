import SwiftUI

/// A task's place on the workshop board (GET /stages, the "stages" event).
struct TaskStage: Codable, Hashable {
    var stage: String
    var since: Int64?
    /// The kind of Needs you it waits in, or nil.
    var needs: String?
    var reason: String?
    var needsSince: Int64?
    /// The choices its agent made instead of asking, from its hand-off.
    var decisions: [TaskDecision]?
    /// How to try it, from its hand-off.
    var test: String?
    /// The setup a Needs you: setup waits on.
    var setupRepo: String?
    var setupCheck: String?
    /// What happens once its Needs you is answered, and answers to pick.
    var then: String?
    var options: [String]?
    /// Why its agent is quiet while the task isn't finished, and whether
    /// that's something wrong which nobody is on.
    var idle: String?
    var stopped: Bool?
}

/// One check agents can run on their own, in one repo.
struct RepoSetup: Codable, Hashable {
    var repo: String
    var check: String
    var state: String
    var note: String?
    var updated: Int64?
}

/// GET /setups and the "setups" event.
struct Setups: Codable, Hashable {
    var setups: [RepoSetup]?
}

struct SetRepoSetupRequest: Codable {
    var repo: String
    var check: String
    var state: String
    var note: String?
}

/// The Setup tab's checks, in order.
enum SetupCheck: String, CaseIterable, Identifiable {
    case tests, ci, stack, data, logins, device, preview

    var id: String { rawValue }
    var title: String {
        switch self {
        case .tests: "Unit tests"
        case .ci: "CI"
        case .stack: "Local stack"
        case .data: "Test data"
        case .logins: "Test logins"
        case .device: "Device"
        case .preview: "Preview"
        }
    }
}

/// A setup's state.
enum SetupState: String {
    case ready, draft, missing, na
}

/// One choice a task's agent made, and why.
struct TaskDecision: Codable, Hashable {
    var decision: String
    var why: String?
    /// What was passed over.
    var over: String?
    /// The key of the phase a project's lead decided it for.
    var phase: String?
}

/// What subtasks' build boxes may cost a day, and have cost today.
struct BoxBudget: Codable, Equatable {
    var perDay: Double
    var spent: Double
    /// Every task builds on a box of its own, never on this Mac.
    var everyTask: Bool?
}

/// Every task that has a stage, by work id.
struct TaskStages: Codable, Hashable {
    var stages: [String: TaskStage]?

    func of(_ id: String) -> TaskStage? { stages?[id] }
}

/// The board's columns, in order. Needs you is not one of them.
enum BoardStage: String, CaseIterable, Identifiable, Codable {
    case planning, queued, building, verified, testing, done

    var id: String { rawValue }
    var title: String {
        switch self {
        case .planning: "Planning"
        case .queued: "Queued"
        case .building: "Building"
        case .verified: "Verifying"
        case .testing: "Ready for testing"
        case .done: "Done"
        }
    }
    var color: Color {
        switch self {
        case .planning: AreaColor.color("#b083f0")
        case .queued: AreaColor.color("#8b8b90")
        case .building: AreaColor.color("#4c8dff")
        case .verified: AreaColor.color("#3fb950")
        case .testing: AreaColor.color("#39c5cf")
        case .done: AreaColor.color("#6e6e74")
        }
    }
    /// What the column says under its name, when anything.
    var note: String? {
        switch self {
        case .verified: "Running its own checks"
        case .testing: "Your step"
        default: nil
        }
    }
}

/// Why a task stopped for you, in the order the Needs you panel groups
/// them.
enum NeedsKind: String, CaseIterable, Identifiable {
    case setup, plan, blocked, live

    var id: String { rawValue }
    var title: String {
        switch self {
        case .setup: "Set up once"
        case .plan: "Plans you chose to review"
        case .blocked: "Blocked"
        case .live: "Before it goes live"
        }
    }
    var menuTitle: String {
        switch self {
        case .setup: "Needs a setup…"
        case .plan: "Plan to review…"
        case .blocked: "Blocked…"
        case .live: "Before it goes live…"
        }
    }
    var prompt: String {
        switch self {
        case .setup: "What setup would let it be checked? (a phone, test data, a login)"
        case .plan: "What should the plan review look at?"
        case .blocked: "What is it blocked on?"
        case .live: "What has to be there before it goes live?"
        }
    }

    static let amber = AreaColor.color("#e3b341")
}

struct SetStageRequest: Encodable { var stage: String }
struct SetNeedsRequest: Encodable {
    var kind: String
    var reason: String
    /// Always the user from the app: unblocking tells the task's agent to
    /// go on.
    var byUser = true
    /// What the user answered.
    var note = ""
}

/// A project room's pages: the plan with the work going on in it, and the
/// running app to try.
enum RoomTab: String, CaseIterable, Identifiable {
    case plan, verify

    var id: String { rawValue }
    var symbol: String {
        switch self {
        case .plan: "rectangle.3.group"
        case .verify: "checkmark.circle"
        }
    }
}

/// The workshop's own pages, listed above its projects in the sidebar.
enum WorkshopTab: String, CaseIterable, Identifiable {
    case board, setup, capacity, cost

    var id: String { rawValue }
    var title: String { self == .board ? "All projects" : rawValue.capitalized }
    var symbol: String {
        switch self {
        case .board: "square.grid.2x2"
        case .setup: "slider.horizontal.3"
        case .capacity: "display"
        case .cost: "dollarsign"
        }
    }
}

/// Tokens of one or more model calls.
struct CostUsage: Codable, Hashable {
    var input: Int64?
    var output: Int64?
    var cacheRead: Int64?
    var cacheWrite5m: Int64?
    var cacheWrite1h: Int64?

    var cacheWrite: Int64 { (cacheWrite5m ?? 0) + (cacheWrite1h ?? 0) }
}

/// What one model cost.
struct ModelCost: Codable, Hashable, Identifiable {
    var id: String { model }
    var model: String
    var usd: Double
    var calls: Int?
    var usage: CostUsage?
    var priced: Bool?
}

/// What one day cost.
struct DayCost: Codable, Hashable {
    var day: String
    var usd: Double
}

/// What a work, or every work, has cost at API prices. work is set for one
/// work's cost.
struct CostSummary: Codable, Hashable {
    var work: String?
    var usd: Double = 0
    var tokens: Int64?
    var calls: Int?
    var models: [ModelCost]?
    var days: [DayCost]?
}

/// GET /costs.
struct Costs: Codable, Hashable {
    var works: [CostSummary]?
    var total: CostSummary?
}

enum CostFormat {
    /// "$0.42", "$12.30", "$1,204".
    static func usd(_ v: Double) -> String {
        if v >= 1000 {
            return "$" + v.formatted(.number.precision(.fractionLength(0)))
        }
        return "$" + v.formatted(.number.precision(.fractionLength(2)))
    }

    /// "940", "12K", "3.4M", "1.2B".
    static func tokens(_ n: Int64) -> String {
        let d = Double(n)
        switch d {
        case 1e9...: return (d / 1e9).formatted(.number.precision(.fractionLength(0...1))) + "B"
        case 1e6...: return (d / 1e6).formatted(.number.precision(.fractionLength(0...1))) + "M"
        case 1e3...: return (d / 1e3).formatted(.number.precision(.fractionLength(0))) + "K"
        default: return "\(n)"
        }
    }

    /// "claude-opus-5-5" -> "Opus 5.5", "claude-sonnet-4-5-20250929" -> "Sonnet 4.5".
    static func model(_ id: String) -> String {
        var parts = id.split(separator: "-").map(String.init)
        if parts.first == "claude" { parts.removeFirst() }
        guard let family = parts.first, family.allSatisfy(\.isLetter) else { return id }
        let version = parts.dropFirst().prefix { $0.count <= 2 && $0.allSatisfy(\.isNumber) }
        return family.prefix(1).uppercased() + family.dropFirst() + (version.isEmpty ? "" : " " + version.joined(separator: "."))
    }
}

/// One thing intake wants before the workshop takes a task, and what it
/// suggests.
struct IntakeGap: Codable, Hashable {
    var what: String
    var suggestion: String?
}

/// A task's trip through intake (GET /intakes, the "intakes" event), by
/// the work you sent.
struct Intake: Codable, Hashable {
    var state: String
    var note: String?
    var title: String?
    var brief: String?
    var missing: [IntakeGap]?
    var error: String?
    /// The work the workshop builds it in, once accepted.
    var workshopId: String?
    var reviewPlan: Bool?
    var submitted: Int64?
    var updated: Int64?

    var phase: IntakePhase { IntakePhase(rawValue: state) ?? .failed }
}

enum IntakePhase: String {
    case reviewing, returned, accepted, failed
}

struct Intakes: Codable, Hashable {
    var intakes: [String: Intake]?

    func of(_ id: String) -> Intake? { intakes?[id] }
}

/// One piece of a workshop project: a workshop task of its own, or work
/// already under way that it links to.
struct Subtask: Codable, Hashable, Identifiable {
    var key: String
    var title: String
    /// Its name on the drawing.
    var short: String?
    var workId: String?
    var linked: Bool?
    var pr: String?
    /// That PR as last looked up, when no task here has it.
    var prNow: PR?
    var dependsOn: [String]?
    var heavy: Bool?
    var repos: [String]?
    var boxId: String?
    /// A PR in a plan you haven't agreed: no agent yet.
    var proposed: Bool?
    /// The phase it's in, by key.
    var phase: String?
    /// What will happen in it, how it's checked, and what could go wrong
    /// and how it's undone, in words for you.
    var what: String?
    var check: String?
    var risk: String?
    /// Merged, or done with no PR open.
    var finished: Bool?
    /// The phase that has to finish first, as "phase 1".
    var heldBy: String?
    /// Why it comes after the ones it depends on.
    var why: String?
    /// What its agent will start from, while it's proposed.
    var brief: String?
    var ready: Bool?
    /// The machine its task moves to once its agent stops.
    var moveTo: String?
    var note: String?
    var created: Int64?
    var stage: String?
    var status: String?
    /// The PR that took its place, and why, once it's off the plan.
    var retiredBy: String?
    var retiredWhy: String?

    var id: String { key }
    var isLinked: Bool { linked == true }
    var isProposed: Bool { proposed == true }
    /// The repo its PR is in, by its short name.
    var repo: String? { repos?.first.flatMap { $0.split(separator: "/").last.map(String.init) } }
}

/// A workshop task that is a project: its plan and subtasks.
struct Project: Codable, Hashable {
    var id: String
    var plan: String?
    /// What it is and what it leaves out, in a sentence or two.
    var summary: String?
    var outOfScope: String?
    var updated: Int64?
    /// The joined machine its PRs are built on; nil is this Mac.
    var machine: String?
    var subtasks: [Subtask]?
    var phases: [Phase]?
    /// Priority.safety, .speed or nil: whether a phase waits for the one
    /// before it.
    var priority: String?
    /// When you approved the plan, and its version, which goes up with
    /// every change.
    var approved: Int64?
    var rev: Int64?
    /// What its agent changed since you approved it.
    var changes: [PlanChange]?
    /// What it has built so far, running for you to use.
    var trial: Trial?
    /// The task whose agent tests each phase; no step of the plan.
    var verifier: String?
    /// Where each phase is on its way to live, by key; "" when the plan has
    /// no phases.
    var phaseStates: [String: String]?
    /// The ones taken off the plan. Their agents are stopped.
    var retired: [Subtask]?

    static let safety = "safety", speed = "speed"

    var isApproved: Bool { (approved ?? 0) > 0 }
    func steps(of phase: Phase) -> [Subtask] { (subtasks ?? []).filter { lane(of: $0) == phase.key } }
    func state(_ phase: String?) -> PhaseState? { phaseStates?[phases?.isEmpty == false ? phase ?? "" : ""].flatMap(PhaseState.init) }
    /// The phases with steps in them; a plan without any is one.
    var tested: [Phase] {
        guard let phases, !phases.isEmpty else { return [Phase(key: "", title: "The whole project")] }
        return phases.filter { !steps(of: $0).isEmpty }
    }
    func checks(of phase: Phase) -> [Trial.Check] { (trial?.checks ?? []).filter { ($0.phase ?? "") == phase.key } }
    /// Checks that wait for you: the verifier's done, in a phase it says works.
    var yours: Int {
        guard phaseStates != nil, verifier.nonEmpty != nil else { return (trial?.checks?.count ?? 0) - (trial?.worked ?? 0) }
        return tested.filter { state($0.key) == .yours }.flatMap(checks).filter { $0.result != Trial.Check.works }.count
    }
}

/// Where a phase is: built, tested by the verifier, gone through by you,
/// its code reviewed and merged, and seen working live.
enum PhaseState: String {
    case building, next, testing, fixing, yours, review, live, done

    /// What its steps say once their own work is finished.
    var ofStep: String {
        switch self {
        case .building: "Built, its phase isn't yet"
        case .next: "Built"
        case .testing: "Ready to verify"
        case .fixing: "Something's being fixed"
        case .yours: "Yours to check"
        case .review: "Ready for your review"
        case .live, .done: "Done"
        }
    }
    var title: String {
        switch self {
        case .building: "Being built"
        case .next: "Built"
        case .testing: "Ready to verify"
        case .fixing: "Something's being fixed"
        case .yours: "Yours to check"
        case .review: "Ready for your review"
        case .live: "Merged"
        case .done: "Done"
        }
    }
}

/// What goes live together.
struct Phase: Codable, Hashable, Identifiable {
    var key: String
    var title: String
    var goal: String?
    /// What has to be true before the next one.
    var doneWhen: String?
    /// That as short lines, one thing each.
    var done: [String]?

    var id: String { key }
}

struct PlanChange: Codable, Hashable {
    var at: Int64
    var what: String
    var why: String?
    var title: String?
    /// The keys of the phases it changed.
    var phases: [String]?
}

/// A project running in one place, its ready PRs combined, and what to
/// check in it.
struct Trial: Codable, Hashable {
    var apps: [App]?
    /// The keys of the PRs in it, and what isn't and why.
    var includes: [String]?
    var leftOut: String?
    var checks: [Check]?
    var updated: Int64?
    var phases: [PhaseTest]?

    /// How testing a phase has gone.
    struct PhaseTest: Codable, Hashable {
        var key: String
        var note: String?
        var liveNote: String?
        /// When it was last tested, and its PRs' commits then, by address.
        var tested: Int64?
        var heads: [String: String]?
        /// Every time it was tested, oldest first.
        var runs: [Run]?
        var retest: Retest?
    }

    /// Where Lasagna is with having a phase tested again by itself: what it
    /// asked you, while that waits for you.
    struct Retest: Codable, Hashable {
        var held: String?
    }

    /// One time a phase was tested. It never changes afterwards.
    struct Run: Codable, Hashable, Identifiable {
        var n: Int
        var at: Int64
        var commits: [String: String]?
        var note: String?
        var checks: [RunCheck]

        var id: Int { n }
    }

    /// How one check went in a run, worded as it was then.
    struct RunCheck: Codable, Hashable {
        var key: String
        var title: String
        var result: String
        var saw: String?
        var proof: [String]?
        /// The run this comes from, when this one didn't test it.
        var from: Int?
        var user: String?
        var userNote: String?
    }

    struct App: Codable, Hashable {
        var name: String
        var url: String
        var signIn: String?
    }

    /// One thing to do in the app, and what to see.
    struct Check: Codable, Hashable, Identifiable {
        static let works = "works", wrong = "wrong", notTested = "not_tested"
        var key: String
        var phase: String?
        var title: String
        /// How it went for the verifier, what it saw and its pictures.
        var tested: String?
        var saw: String?
        var proof: [String]?
        var how: String?
        var expect: String?
        var result: String?
        var note: String?

        var id: String { key }
    }

    var worked: Int { (checks ?? []).filter { $0.result == Check.works }.count }
}

struct Projects: Codable, Hashable {
    var projects: [String: Project]?

    func of(_ id: String) -> Project? { projects?[id] }

    /// The tasks of the PRs taken off a plan.
    var retiredWorks: Set<String> {
        Set((projects ?? [:]).values.flatMap { $0.retired ?? [] }.compactMap { $0.isLinked ? nil : $0.workId })
    }

    /// The project a workshop task is a subtask of, and its subtask.
    func parent(of workID: String) -> (project: Project, subtask: Subtask)? {
        for p in (projects ?? [:]).values {
            if let t = p.subtasks?.first(where: { !$0.isLinked && $0.workId == workID }) { return (p, t) }
        }
        return nil
    }

    /// The areas with each project's subtasks in the project's area,
    /// wherever they were placed: moving a project moves all of it.
    func follow(_ areas: Areas) -> Areas {
        var out = areas
        for p in (projects ?? [:]).values {
            for t in p.subtasks ?? [] where !t.isLinked {
                guard let id = t.workId else { continue }
                var place = areas.place(id)
                place.area = areas.place(p.id).area
                if out.places == nil { out.places = [:] }
                out.places?[id] = place
            }
            if let v = p.verifier.nonEmpty {
                var place = areas.place(v)
                place.area = areas.place(p.id).area
                if out.places == nil { out.places = [:] }
                out.places?[v] = place
            }
        }
        return out
    }

    /// The list with each project's subtasks moved right under it, in
    /// plan order, when the project is in the same list.
    func nested(_ ids: [String]) -> [String] {
        guard let projects, !projects.isEmpty else { return ids }
        let here = Set(ids)
        var under: [String: [String]] = [:]
        var moved = Set<String>()
        for (pid, p) in projects where here.contains(pid) {
            let subs = ([p.verifier].compactMap { $0 } + (p.subtasks ?? []).compactMap { $0.isLinked ? nil : $0.workId }).filter { here.contains($0) }
            under[pid] = subs
            moved.formUnion(subs)
        }
        if moved.isEmpty { return ids }
        var out: [String] = []
        for id in ids where !moved.contains(id) {
            out.append(id)
            out += under[id] ?? []
        }
        return out
    }

    /// A subtask counts as ready for the ones after it once it's linked,
    /// ready for testing, done, completed or merged.
    static func isReady(_ t: Subtask) -> Bool {
        if t.isProposed { return false }
        return t.ready == true || t.finished == true || t.isLinked || t.stage == "testing" || t.stage == "done" || t.status == "completed"
    }

    /// The keys of the subtasks a task still waits on; empty when it
    /// waits on nothing.
    func openDependencies(of workID: String) -> [String] {
        guard let (p, t) = parent(of: workID), let deps = t.dependsOn else { return [] }
        let subs = p.subtasks ?? []
        return deps.filter { k in !(subs.first { $0.key == k }.map(Self.isReady) ?? true) }
    }

    /// The project a card belongs to, as the project itself or a subtask.
    func owner(of workID: String) -> Project? { of(workID) ?? parent(of: workID)?.project }

    /// A project's colour: picked from its id, so it stays the same.
    static func color(of id: String) -> String {
        let palette = AreaColor.all.map(\.hex).filter { $0 != "#8b8b90" }
        var h: UInt32 = 2166136261
        for b in id.utf8 { h = (h ^ UInt32(b)) &* 16777619 }
        return palette[Int(h % UInt32(palette.count))]
    }

    /// A project task's summary without the "Project:" the planner puts first.
    static func name(_ summary: String) -> String {
        let s = summary.trimmingCharacters(in: .whitespaces)
        for p in ["Project:", "Project -"] where s.lowercased().hasPrefix(p.lowercased()) {
            return String(s.dropFirst(p.count)).trimmingCharacters(in: .whitespaces)
        }
        return s
    }
}

struct SendToIntakeRequest: Codable {
    var note: String?
    var reviewPlan: Bool?
}
