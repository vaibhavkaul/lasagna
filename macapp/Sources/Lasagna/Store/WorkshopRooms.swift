import Foundation

/// A room of the workshop: a project's own, or one for the loose tasks of
/// an area. Loose tasks in no area are odd jobs.
struct ShopRoom: Identifiable {
    var id: String
    var title: String
    /// The project's own task; nil for a room of loose tasks.
    var project: Work?
    /// The project and its subtasks, or the room's loose tasks.
    var works: [Work]

    static let oddJobs = "area:"
}

/// How a room is doing, for telling from outside whether to go in.
struct RoomPulse: Equatable {
    var planWaits = false
    /// What the first thing that needs you says.
    var reason: String?
    var needs = 0
    var working = 0
    /// Agents that stopped with their task unfinished.
    var stopped = 0
    /// PRs that can't merge as they are.
    var stuck = 0
    /// Checks left in the running app.
    var toCheck = 0
    var finished = false

    var wantsYou: Bool { planWaits || needs > 0 }

    /// The one thing to know, then the rest.
    var lines: [String] {
        var out: [String] = []
        if planWaits { out.append("Plan waits for you") }
        if needs > 0 { out.append(needs == 1 ? "1 needs you" : "\(needs) need you") }
        if stopped > 0 { out.append("\(stopped) stopped") }
        if stuck > 0 { out.append(stuck == 1 ? "1 PR can't merge" : "\(stuck) PRs can't merge") }
        if working > 0 { out.append("\(working) working") }
        if toCheck > 0 { out.append("\(toCheck) to verify") }
        return out.isEmpty ? [finished ? "Finished" : "Nobody at work"] : out
    }
}

/// Why it's time for more benches.
enum BenchCue: Equatable {
    /// This Mac has no room for the tasks about to start.
    case full(waiting: Int, room: Int)
    /// Heavy tasks build on this Mac because today's box budget is spent.
    case budget(tasks: Int)
}

/// Where each PR of a plan goes on its drawing: a lane per repo, a column
/// per step that has to come first.
struct PRPlan {
    struct Node: Identifiable {
        var subtask: Subtask
        var column: Int
        var row: Int
        var id: String { subtask.key }
    }

    struct Lane: Identifiable {
        var repo: String
        var nodes: [Node]
        var rows: Int
        var id: String { repo }
    }

    var lanes: [Lane] = []
    var columns = 0

    init(_ subtasks: [Subtask], repo: (Subtask) -> String) {
        let byKey = Dictionary(subtasks.map { ($0.key, $0) }) { a, _ in a }
        var next: [String: [String]] = [:]
        for t in subtasks {
            for d in t.dependsOn ?? [] where byKey[d] != nil { next[d, default: []].append(t.key) }
        }
        // PRs come after what they depend on, so passes settle; the bound
        // guards against a cycle.
        var depth = Dictionary(uniqueKeysWithValues: byKey.keys.map { ($0, 0) })
        for _ in subtasks {
            for t in subtasks {
                for d in t.dependsOn ?? [] { if let v = depth[d] { depth[t.key] = min(max(depth[t.key]!, v + 1), subtasks.count) } }
            }
        }
        columns = (depth.values.max() ?? -1) + 1
        var order: [String] = []
        var inLane: [String: [Subtask]] = [:]
        for t in subtasks {
            let r = repo(t)
            if inLane[r] == nil { order.append(r) }
            inLane[r, default: []].append(t)
        }
        for r in order {
            var row: [String: Int] = [:]
            var taken = Set<[Int]>()
            var nodes: [Node] = []
            for t in inLane[r]!.sorted(by: { depth[$0.key]! < depth[$1.key]! }) {
                let c = depth[t.key]!
                // A stack keeps to one row; a second PR on the same one
                // goes below.
                var at = (t.dependsOn ?? []).compactMap { row[$0] }.min() ?? 0
                while taken.contains([c, at]) { at += 1 }
                taken.insert([c, at])
                row[t.key] = at
                nodes.append(Node(subtask: t, column: c, row: at))
            }
            lanes.append(Lane(repo: r, nodes: nodes, rows: (nodes.map(\.row).max() ?? 0) + 1))
        }
    }
}

/// Where a planned PR has got to, and what it waits for.
struct PRProgress: Equatable {
    enum Step: Int { case planned, waiting, building, open, ready, merged }
    var step: Step
    var text: String
    var needsYou = false
    /// The PR can't merge as it is.
    var stuck = false
}

extension AppStore {
    /// Every room: projects first, then the loose tasks by area.
    var workshopRooms: [ShopRoom] {
        var rooms: [ShopRoom] = []
        var housed = Set<String>()
        for w in workshopWorks {
            guard let p = workshopProjects.of(w.id) else { continue }
            let subs = (p.subtasks ?? []).filter { !$0.isLinked }.compactMap { $0.workId.flatMap(work) }
            // A subtask that split its own work up brings those tasks along.
            let all = ([w] + subs + subs.flatMap { inside($0.id) }).reduce(into: [Work]()) { out, x in if !out.contains(where: { $0.id == x.id }) { out.append(x) } }
            rooms.append(ShopRoom(id: w.id, title: TaskName(w.summary).text, project: w, works: all))
            housed.formUnion(all.map(\.id))
        }
        let loose = workshopWorks.filter { !housed.contains($0.id) && boardStage($0) != .done } + atIntake().map(\.work)
        for a in areas.list {
            let here = loose.filter { areas.place($0.id).area == a.id }
            if !here.isEmpty { rooms.append(ShopRoom(id: "area:" + a.id, title: a.name, works: here)) }
        }
        let known = Set(areas.list.map(\.id))
        let odd = loose.filter { !known.contains(areas.place($0.id).area ?? "") }
        if !odd.isEmpty || rooms.isEmpty { rooms.append(ShopRoom(id: ShopRoom.oddJobs, title: "Odd jobs", works: odd)) }
        return rooms
    }

    func pulse(_ room: ShopRoom) -> RoomPulse {
        let project = workshopProjects.of(room.id)
        let subs = project?.subtasks ?? []
        var p = RoomPulse()
        p.planWaits = project != nil && planWaits(room.id)
        let held = room.works.filter { stopped($0) != nil && !(p.planWaits && $0.id == room.id) }
        p.needs = held.count
        p.reason = held.lazy.compactMap { self.stages.of($0.id)?.reason }.first
        p.working = room.works.filter { $0.isWorking && stopped($0) == nil }.count
        // A project's lead rests while its tasks go on, and so does a task
        // while the agents inside it do.
        let own = project == nil ? room.works : subs.filter { !$0.isLinked }.compactMap { $0.workId.flatMap(work) }
        p.stopped = own.filter { w in
            w.status == Status.idle && [.planning, .building].contains(boardStage(w)) && stopped(w) == nil
                && !inside(w.id).contains { $0.isWorking || stopped($0) != nil }
        }.count
        p.stuck = subs.filter { progress($0, in: subs).stuck }.count
        p.toCheck = (project?.trial?.checks?.count ?? 0) - (project?.trial?.worked ?? 0)
        p.finished = !subs.isEmpty && subs.allSatisfy(Projects.isReady)
        return p
    }

    /// You tried a loose task and it's good.
    func looksGood(_ id: String) {
        moveTask(id, to: .done)
        if boardDetail == id { boardDetail = nil }
    }

    /// A plan you haven't answered yet.
    func planWaits(_ id: String) -> Bool {
        needs(id)?.kind == .plan || (workshopProjects.of(id)?.subtasks ?? []).contains { $0.isProposed && !$0.isLinked }
    }

    /// Finished since the running app was last put together, so not in it.
    func notInTrial(_ p: Project) -> [Subtask] {
        guard let t = p.trial, t.apps?.isEmpty == false else { return [] }
        return (p.subtasks ?? []).filter { s in
            guard !s.isLinked, t.includes?.contains(s.key) != true, let id = s.workId, s.stage == "testing" || s.stage == "done" else { return false }
            return (stages.of(id)?.since ?? 0) > (t.updated ?? 0)
        }
    }

    /// The PRs in the running app that still wait for your word.
    func toVerify(_ p: Project) -> [Subtask] {
        (p.subtasks ?? []).filter { !$0.isLinked && p.trial?.includes?.contains($0.key) == true && $0.workId.flatMap(work).map(boardStage) == .testing }
    }

    /// Opens a room, a project's at the page that wants you.
    func openRoom(_ id: String?, _ tab: RoomTab? = nil) {
        boardDetail = nil
        workshopRoom = id
        roomTab = tab ?? (id.map(planWaits) == true ? .plan : .status)
    }

    /// The PR a subtask made, or the one it's linked to: the one still
    /// open, else its newest.
    func planPR(_ t: Subtask) -> PR? {
        // One that works on another card's PR has none of its own.
        let others = Set((t.workId.flatMap { workshopProjects.parent(of: $0) }?.project.subtasks ?? []).filter { $0.key != t.key }.compactMap(\.pr))
        let own = (t.workId.flatMap(work)?.allPRs.map(\.pr) ?? []).filter { !others.contains($0.url) }
        if let url = t.pr {
            return own.first { $0.url == url } ?? works.lazy.flatMap(\.allPRs).first { $0.pr.url == url }?.pr ?? t.prNow
        }
        return own.first { $0.state == "OPEN" } ?? own.last
    }

    /// The repo a planned PR is in: what the plan says, else where its
    /// work has turned out to be.
    func planRepo(_ t: Subtask) -> String {
        if let r = t.repo { return r }
        if let url = t.pr, let p = URL(string: url)?.pathComponents, p.count > 2 { return p[2] }
        return t.workId.flatMap(work)?.repos?.first?.name ?? "Repo not picked yet"
    }

    /// A planned PR's title without its repo, which its lane says.
    func planTitle(_ t: Subtask) -> String {
        let text = TaskName(t.title, key: t.key).text
        let repo = planRepo(t) + ":"
        guard text.lowercased().hasPrefix(repo.lowercased()) else { return text }
        let rest = text.dropFirst(repo.count).trimmingCharacters(in: .whitespaces)
        return rest.prefix(1).uppercased() + rest.dropFirst()
    }

    /// The tasks a task split its own work into, each with its own agent.
    func split(_ id: String) -> [Work] {
        works.filter { $0.parentId == id && stages.of($0.id) != nil }.sorted {
            ($0.allPRs.first?.pr.number ?? .max, $0.created ?? 0, $0.id) < ($1.allPRs.first?.pr.number ?? .max, $1.created ?? 0, $1.id)
        }
    }

    /// Every task under a task, however deep its agents split the work.
    func inside(_ id: String) -> [Work] {
        var seen: Set<String> = [id]
        func under(_ id: String) -> [Work] { split(id).filter { seen.insert($0.id).inserted }.flatMap { [$0] + under($0.id) } }
        return under(id)
    }

    /// The agent on a plan's PR right now, to show what it's doing: the one
    /// that needs you, else one at work, else one that stopped short. Nil
    /// when the PR waits, is finished or was under way before the plan.
    func onIt(_ t: Subtask) -> Work? {
        guard !t.isLinked, !t.isProposed, let w = t.workId.flatMap(work) else { return nil }
        let all = [w] + inside(w.id)
        if let on = all.first(where: { stopped($0) != nil }) ?? all.first(where: { $0.isWorking || $0.status == Status.starting }) { return on }
        return w.status == Status.idle && [.planning, .building, .verified].contains(boardStage(w)) ? w : nil
    }

    /// A task's stage and what its agents are really doing, as its page says it.
    func headline(_ w: Work) -> String {
        let stage = boardStage(w), inside = inside(w.id)
        let held = inside.filter { stopped($0) != nil }.count
        let now: String? = if let why = stopped(w) { why.lowercased() }
            else if held > 0 { "\(held) of \(inside.count) inside need you" }
            else if w.isWorking || inside.contains(where: \.isWorking) { "working now" }
            else if stage == .building && w.status == Status.idle { "agent stopped" }
            else { nil }
        return stage.title + (now.map { ", " + $0 } ?? "")
    }

    /// Why a task's agent can't go on without you, in a few words.
    func stopped(_ w: Work) -> String? {
        if needs(w.id) != nil { return "Needs you" }
        guard w.status == Status.needsInput else { return nil }
        return w.statusDetail == Status.stuck ? "Stuck on a pop-up" : "Needs you"
    }

    func progress(_ t: Subtask, in subs: [Subtask]) -> PRProgress {
        let pr = planPR(t)
        if pr?.state == "MERGED" { return PRProgress(step: .merged, text: "Merged") }
        if t.isLinked { return linkedProgress(t, pr) }
        let open = (t.dependsOn ?? []).compactMap { k in subs.first { $0.key == k } }.filter { !Projects.isReady($0) }
        if t.isProposed || t.workId == nil {
            return PRProgress(step: .planned, text: open.isEmpty ? "Starts straight away" : waits(t, on: open))
        }
        guard let id = t.workId, let w = work(id) else {
            return PRProgress(step: t.status == Status.completed ? .merged : .waiting, text: t.status == Status.completed ? "Completed" : "Not started")
        }
        if let why = stopped(w) { return PRProgress(step: pr == nil ? .building : .open, text: why, needsYou: true) }
        let inside = inside(id)
        let held = inside.filter { stopped($0) != nil }.count
        if held > 0 { return PRProgress(step: pr == nil ? .building : .open, text: "\(held) of \(inside.count) inside need you", needsYou: true) }
        switch waitReason(w) {
        case .tasks?: return PRProgress(step: .waiting, text: waits(t, on: open))
        case .starting?: return PRProgress(step: .building, text: "Its agent is starting")
        case .box?: return PRProgress(step: .building, text: "Waits for a box")
        case .noBox?, nil: break
        }
        let stage = boardStage(w)
        if stage == .testing, let bad = trouble(pr) { return PRProgress(step: .open, text: bad, stuck: true) }
        if stage == .testing { return PRProgress(step: .ready, text: "Ready to verify") }
        if stage == .done { return PRProgress(step: .ready, text: pr?.wantsApproval == true ? "Needs approvals" : "Done, not merged") }
        // Its card says building, but nobody is.
        let idle = w.status == Status.idle && !inside.contains(where: \.isWorking)
        return PRProgress(step: pr == nil ? .building : .open,
                          text: idle ? (pr == nil ? "Agent stopped" : "PR open, agent stopped") : pr == nil ? stage.title : "PR open, " + stage.title.lowercased())
    }

    /// What stops an open PR from merging, if anything.
    func trouble(_ pr: PR?) -> String? {
        guard let pr, pr.state == "OPEN" else { return nil }
        if pr.conflict == true { return "Conflicts with " + (pr.base ?? "its base") }
        return pr.ci == "failing" ? "Checks failing" : nil
    }

    /// Where work that was under way before the plan has got to: its task's
    /// agent and its PR say, as for any other.
    private func linkedProgress(_ t: Subtask, _ pr: PR?) -> PRProgress {
        let w = t.workId.flatMap(work) ?? works.first { $0.allPRs.contains { $0.pr.url == t.pr } }
        if let w, needs(w.id) != nil || w.status == Status.needsInput { return PRProgress(step: .open, text: "Needs you", needsYou: true) }
        if let w, w.isWorking { return PRProgress(step: pr == nil ? .building : .open, text: pr == nil ? "Building" : "PR open, building") }
        guard let pr else {
            return t.status == Status.completed ? PRProgress(step: .ready, text: "Done") : PRProgress(step: .building, text: "No PR yet")
        }
        if pr.state == "CLOSED" { return PRProgress(step: .planned, text: "PR closed") }
        if let bad = trouble(pr) { return PRProgress(step: .open, text: bad, stuck: true) }
        return pr.ci == "pending" ? PRProgress(step: .open, text: "PR open, verifying")
            : PRProgress(step: .ready, text: pr.wantsApproval ? "Needs approvals" : "Ready to verify")
    }

    /// "Stacks on ABC-1", which starts it once that PR opens, or "After
    /// ABC-1" for one in another repo, which has to be ready.
    private func waits(_ t: Subtask, on open: [Subtask]) -> String {
        let other = open.filter { planRepo($0) != planRepo(t) }
        if !other.isEmpty { return "After " + other.map(\.key).joined(separator: ", ") }
        return "Stacks on " + open.map(\.key).joined(separator: ", ")
    }

    /// The proposed PRs that would start the moment you agree.
    func startsNow(_ subs: [Subtask]) -> [Subtask] {
        subs.filter { t in
            t.isProposed && !t.isLinked && (t.dependsOn ?? []).allSatisfy { k in
                subs.first { $0.key == k }.map { Projects.isReady($0) || $0.isLinked } ?? true
            }
        }
    }

    /// When benches are what limits the work: the tasks a step away from
    /// starting don't fit on this Mac, or the box budget ran out. Nil
    /// whenever more benches wouldn't make anything faster.
    var benchCue: BenchCue? {
        let short = workshopWorks.filter { w in
            if case .noBox(let why)? = waitReason(w) { return why.contains("budget") }
            return false
        }
        if !short.isEmpty { return .budget(tasks: short.count) }
        guard let room = agentRoom else { return nil }
        let next = workshopWorks.filter { w in
            switch waitReason(w) {
            case .starting?: return true
            case .tasks(let keys)?:
                let subs = workshopProjects.parent(of: w.id)?.project.subtasks ?? []
                return keys.allSatisfy { k in subs.first { $0.key == k }?.workId.flatMap(work)?.isWorking == true }
            default: return false
            }
        }.count
        return next > room ? .full(waiting: next, room: room) : nil
    }
}
