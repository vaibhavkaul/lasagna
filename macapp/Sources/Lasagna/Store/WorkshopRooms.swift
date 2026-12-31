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
    /// What's wrong with the first of the stopped or stuck ones.
    var wrong: String?
    /// PRs that can't merge as they are.
    var stuck = 0
    /// Checks left in the running app.
    var toCheck = 0
    /// What's ready for you whenever you want it: the phase you're at, or
    /// something to set up for it. It needs nothing of you now.
    var next: String?
    var toReview = false
    var finished = false

    var wantsYou: Bool { planWaits || needs > 0 }

    /// The one thing to know, then the rest.
    var lines: [String] {
        var out: [String] = []
        if planWaits { out.append("Plan waits for you") }
        if needs > 0 { out.append(needs == 1 ? "1 needs you" : "\(needs) need you") }
        if stopped > 0 { out.append("\(stopped) stopped") }
        if stuck > 0 { out.append(stuck == 1 ? "1 PR stuck" : "\(stuck) PRs stuck") }
        if working > 0 { out.append("\(working) working") }
        if let next { out.append(next) }
        else if toCheck > 0 { out.append("\(toCheck) to verify") }
        return out.isEmpty ? [finished ? "Finished" : "Nobody at work"] : out
    }
}

/// Why it's time for more benches.
enum BenchCue: Equatable {
    /// This Mac has no room for the tasks about to start.
    case full(waiting: Int, room: Int)
    /// Tasks have no box to build on because today's box budget is spent.
    case budget(tasks: Int)
}

/// What of a plan you picked on its drawing.
enum PlanPick: Equatable {
    case step(String)
    case phase(String)
}

/// Where each step of a plan goes on its drawing: a lane per repo, a column
/// per step that has to come first, and each phase after the one before.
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

    /// The columns a phase takes; no phase for what was there before them.
    struct Span: Identifiable {
        var phase: Phase?
        /// Which phase it is, from 0; -1 for none.
        var number: Int
        var from: Int
        var to: Int
        var id: Int { number }
    }

    var lanes: [Lane] = []
    var columns = 0
    var spans: [Span] = []
    /// The phase each step is drawn in, from 0; -1 for none.
    var phaseOf: [String: Int] = [:]

    init(_ subtasks: [Subtask], phases: [Phase] = [], repo: (Subtask) -> String) {
        let byKey = Dictionary(subtasks.map { ($0.key, $0) }) { a, _ in a }
        var next: [String: [String]] = [:]
        for t in subtasks {
            for d in t.dependsOn ?? [] where byKey[d] != nil { next[d, default: []].append(t.key) }
        }
        // A step in no phase goes with the last one it builds on.
        let at = Dictionary(phases.enumerated().map { ($1.key, $0) }) { a, _ in a }
        var group = byKey.mapValues { at[$0.phase ?? ""] ?? -1 }
        for _ in phases {
            for t in subtasks where at[t.phase ?? ""] == nil {
                for d in t.dependsOn ?? [] { group[t.key] = max(group[t.key]!, group[d] ?? -1) }
            }
        }
        phaseOf = group
        // Steps come after what they depend on, so passes settle; the bound
        // guards against a cycle.
        var depth: [String: Int] = [:]
        for g in Set(group.values).sorted() {
            let mine = subtasks.filter { group[$0.key] == g }
            for t in mine { depth[t.key] = columns }
            for _ in mine {
                for t in mine {
                    for d in t.dependsOn ?? [] { if let v = depth[d] { depth[t.key] = min(max(depth[t.key]!, v + 1), columns + mine.count) } }
                }
            }
            let to = (mine.compactMap { depth[$0.key] }.max() ?? columns) + 1
            if !phases.isEmpty { spans.append(Span(phase: g < 0 ? nil : phases[g], number: g, from: columns, to: to)) }
            columns = to
        }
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
    /// Its card says building, but its agent stopped short.
    var stopped = false
    /// A test found something wrong, and an agent is on it.
    var fixing = false

    /// Nobody is on it yet.
    var quiet: Bool { step == .planned || step == .waiting }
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
            let all = ([w] + [p.verifier.flatMap(work)].compactMap { $0 } + subs + subs.flatMap { inside($0.id) }).reduce(into: [Work]()) { out, x in if !out.contains(where: { $0.id == x.id }) { out.append(x) } }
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

    /// The project a task is part of, and the step it's in.
    func place(_ w: Work) -> (project: Project, step: Subtask?)? {
        for p in (workshopProjects.projects ?? [:]).values {
            if p.id == w.id || p.verifier == w.id { return (p, nil) }
        }
        var at: Work? = w
        for _ in 0..<10 {
            guard let here = at else { return nil }
            if let (p, t) = workshopProjects.parent(of: here.id) { return (p, t) }
            if let t = workshopProjects.of(here.id) { return (t, nil) }
            at = here.parentId.flatMap(work)
        }
        return nil
    }

    /// The phase you're at: the first that isn't merged.
    func phaseAt(_ p: Project) -> Phase? {
        p.tested.first { ph in
            if let s = p.state(ph.key) { return s != .live && s != .done }
            let steps = p.steps(of: ph)
            return !steps.allSatisfy { $0.finished == true }
        }
    }

    /// Whether the work can't go forward until you answer what a task asked.
    /// Anything a later phase wants can wait while there's something to do
    /// before it, and so can what's only needed to check a phase or put it
    /// live.
    private func holdsUp(_ w: Work) -> Bool {
        let kind = needs(w.id)?.kind
        // An answer is being worked on, or its turn hasn't come.
        if w.isWorking || boardStage(w) == .queued { return false }
        guard let (p, step) = place(w) else { return true }
        if p.verifier == w.id { return false }
        if kind == .plan { return true }
        if kind == .setup || kind == .live { return false }
        let now = phaseAt(p)
        if w.id != p.id {
            if (p.phases?.count ?? 0) < 2 { return true }
            let order = p.tested.map(\.key)
            if let phase = step?.phase, let at = order.firstIndex(of: phase), at <= (order.firstIndex(of: now?.key ?? "") ?? order.count) { return true }
            // Its agents are done with the phase you're at: what's left there
            // is a PR's checks or conflict, not this answer.
            if let now, p.steps(of: now).allSatisfy({ $0.isLinked || $0.ready == true || $0.finished == true }) { return false }
        } else if !p.isApproved { return true }
        // The lead, or a later phase: only when nothing else can go on.
        let yours = now.flatMap { p.state($0.key) }.map { [.testing, .yours, .review].contains($0) } ?? false
        let moving = (p.subtasks ?? []).compactMap { $0.workId.flatMap(work) }.contains { s in
            s.isWorking || s.status == Status.starting || inside(s.id).contains { $0.isWorking || $0.status == Status.starting }
        }
        return !yours && !moving
    }

    /// What the agents of a phase asked for that can wait.
    func asks(in phase: Phase, of p: Project) -> [Work] {
        return p.steps(of: phase).filter { !$0.isLinked }.compactMap { $0.workId.flatMap(work) }.flatMap { [$0] + inside($0.id) }
            .filter { needs($0.id) != nil && stopped($0) == nil && !$0.isWorking }
    }

    func pulse(_ room: ShopRoom) -> RoomPulse {
        let project = workshopProjects.of(room.id)
        let subs = project?.subtasks ?? []
        var p = RoomPulse()
        p.planWaits = project != nil && planWaits(room.id)
        let held = room.works.filter { stopped($0) != nil && !(p.planWaits && $0.id == room.id) }
        p.needs = held.count
        p.reason = held.lazy.compactMap { w in
            self.stages.of(w.id)?.reason.nonEmpty.map { (w.agentName.nonEmpty.map { $0 + ": " } ?? "") + $0 }
                ?? w.statusDetail.nonEmpty.map { (w.agentName.nonEmpty ?? "Its agent") + " " + $0 }
        }.first
        p.working = room.works.filter { $0.isWorking && stopped($0) == nil }.count
        // A project's lead rests while its tasks go on, and so does a task
        // while the agents inside it do.
        let own = project == nil ? room.works : subs.filter { !$0.isLinked }.compactMap { $0.workId.flatMap(work) }
        p.stopped = own.filter { quiet($0)?.stopped == true }.count
        let stuck = subs.filter { progress($0, in: subs).stuck }
        p.stuck = stuck.count
        p.wrong = own.lazy.compactMap { w in self.quiet(w).flatMap { $0.stopped ? (w.agentName.nonEmpty.map { $0 + ": " } ?? "") + $0.why : nil } }.first
            ?? stuck.first.map { t in (planAgent(t)?.agentName.nonEmpty.map { $0 + ": " } ?? "") + progress(t, in: subs).text }
        p.toCheck = project?.yours ?? 0
        if let project, project.isApproved, project.verifier.nonEmpty != nil {
            let at = phaseAt(project) ?? project.tested.first { project.state($0.key) == .live }
            if let at, let state = project.state(at.key) {
                let name = (project.phases?.count ?? 0) > 1 ? "Phase \((project.phases ?? []).firstIndex(of: at)! + 1)" : "It"
                p.toReview = state == .review
                let setUp = asks(in: at, of: project).filter { needs($0.id)?.kind == .setup || state == .review || state == .live }.count
                p.next = switch state {
                case .testing: name + " is ready to verify"
                case .yours: name + " is yours to check"
                case .review: name + " is ready for your review"
                case .live: name + " is merged, to check live"
                default: nil
                }
                if setUp > 0 { p.next = (p.next.map { $0 + ", " } ?? name + " has ") + "\(setUp) to set up" }
            }
        }
        let states = project?.verifier.nonEmpty == nil ? nil : project?.phaseStates
        p.finished = states.map { !$0.isEmpty && $0.values.allSatisfy { $0 == PhaseState.done.rawValue } } ?? (!subs.isEmpty && subs.allSatisfy(Projects.isReady))
        return p
    }

    /// You tried a loose task and it's good.
    func looksGood(_ id: String) {
        moveTask(id, to: .done)
        if boardDetail == id { boardDetail = nil }
    }

    /// A plan you haven't answered yet.
    func planWaits(_ id: String) -> Bool {
        (needs(id)?.kind == .plan || hasProposed(id)) && work(id)?.isWorking != true
    }

    /// Steps you haven't approved.
    func hasProposed(_ id: String) -> Bool { (workshopProjects.of(id)?.subtasks ?? []).contains { $0.isProposed && !$0.isLinked } }

    /// Opens a room, a project's at its plan.
    func openRoom(_ id: String?, _ tab: RoomTab? = nil) {
        boardDetail = nil
        closePlanPick()
        planPhase = nil
        (planSection, planShut) = (.phases, false)
        main.closeArtifacts()
        workshopTab = .board
        workshopRoom = id
        roomTab = tab ?? .plan
    }

    /// The project a task is part of, if any: the one it leads or its parent.
    func taskRoom(_ id: String) -> String? { workshopProjects.owner(of: id)?.id }

    /// The room you're in; an open task counts as its project's, wherever
    /// you opened it.
    var shownRoom: String? { workshopTab == .board ? boardDetail.flatMap(taskRoom) ?? workshopRoom : nil }

    /// From an open task back to its project, else to where you were.
    func leaveTask() {
        if let id = boardDetail, let room = taskRoom(id), room != workshopRoom { openRoom(room) } else { boardDetail = nil }
    }

    /// One of a project's pages, leaving the task or file that's open.
    func showPage(_ tab: RoomTab, of room: String) {
        if room != workshopRoom { openRoom(room) }
        boardDetail = nil
        if tab != roomTab { closePlanPick() }
        main.closeArtifacts()
        roomTab = tab
    }

    /// Who you talk to in a room: on the Verify page the verifier, else the lead.
    func roomAgent(_ room: ShopRoom) -> Work? {
        roomTab == .verify ? workshopProjects.of(room.id)?.verifier.flatMap(work) ?? room.project : room.project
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

    /// The agent to talk to about a step: its task's, or for a PR that was
    /// there before the plan one that's at work on it, else the one that
    /// opened it.
    func planAgent(_ t: Subtask) -> Work? {
        if let w = t.workId.flatMap(work) { return w }
        guard let url = t.pr.nonEmpty else { return nil }
        let on = works.filter { $0.allPRs.contains { $0.pr.url == url } }.sorted { ($0.created ?? 0, $0.id) < ($1.created ?? 0, $1.id) }
        return on.first(where: \.isWorking) ?? on.first
    }

    /// The repo a planned PR is in: what the plan says, else where its
    /// work has turned out to be.
    func planRepo(_ t: Subtask) -> String {
        if let r = t.repo { return r }
        if let url = t.pr, let p = URL(string: url)?.pathComponents, p.count > 2 { return p[2] }
        return t.workId.flatMap(work)?.repos?.first?.name ?? "No repo"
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
            else if let q = quiet(w) { q.why.prefix(1).lowercased() + q.why.dropFirst() }
            else { nil }
        return stage.title + (now.map { ", " + $0 } ?? "")
    }

    /// Why nobody is on an unfinished task, once the daemon knows: what it
    /// waits for, or what's wrong (stopped).
    func quiet(_ w: Work) -> (why: String, stopped: Bool)? {
        let all = [w] + inside(w.id)
        guard !all.contains(where: { $0.isWorking || $0.status == Status.starting || asked($0) != nil }) else { return nil }
        let quiet = all.compactMap { w in stages.of(w.id).flatMap { s in s.idle.nonEmpty.map { ($0, s.stopped == true) } } }
        return quiet.first(where: \.1) ?? quiet.first
    }

    /// What a task's agent asked at the end of its last message, when it
    /// didn't stop the task for it.
    func question(_ w: Work) -> String? {
        guard needs(w.id) == nil, w.status == Status.needsInput, let d = w.statusDetail, d.hasPrefix(Status.askedPrefix) else { return nil }
        return Optional(String(d.dropFirst(Status.askedPrefix.count))).nonEmpty
    }

    /// Why a task needs you: what its agent asked for holds the work up.
    func stopped(_ w: Work) -> String? { asked(w).flatMap { holdsUp(w) ? $0 : nil } }

    /// That a task's agent asked you for something, whether or not it can
    /// wait, in a few words.
    func asked(_ w: Work) -> String? {
        if needs(w.id) != nil { return "Needs you" }
        guard w.status == Status.needsInput else { return nil }
        return switch w.statusDetail {
        case Status.stuck: "Stuck on a pop-up"
        case Status.signedOut: "Signed out"
        default: "Needs you"
        }
    }

    /// Where a step is. Its PR is nobody's to review before its phase is
    /// verified, so a finished step says where the phase is instead.
    func progress(_ t: Subtask, in subs: [Subtask]) -> PRProgress {
        var p = ownProgress(t, in: subs)
        if p.step == .ready, let state = phaseState(t) {
            if state != .review || p.text == "Ready to verify" || p.text == "Done, not merged" { p.text = state.ofStep; p.fixing = state == .fixing }
        }
        return p
    }

    /// The state of a step's phase, once its project has a verifier.
    func phaseState(_ t: Subtask) -> PhaseState? {
        guard let p = (workshopProjects.projects ?? [:]).values.first(where: { $0.verifier.nonEmpty != nil && $0.subtasks?.contains { $0.key == t.key && $0.title == t.title && $0.workId == t.workId } == true }) else { return nil }
        return p.state(t.phase)
    }

    private func ownProgress(_ t: Subtask, in subs: [Subtask]) -> PRProgress {
        let pr = planPR(t)
        if pr?.state == "MERGED" { return PRProgress(step: .merged, text: "Merged") }
        if t.finished == true { return PRProgress(step: .merged, text: "Done") }
        if t.isLinked { return linkedProgress(t, pr) }
        let open = (t.dependsOn ?? []).compactMap { k in subs.first { $0.key == k } }.filter { !Projects.isReady($0) }
        let first = t.heldBy.nonEmpty.map { "After \($0)" } ?? (open.isEmpty ? nil : waits(t, on: open))
        if t.isProposed || t.workId == nil {
            return PRProgress(step: t.isProposed ? .planned : .waiting, text: first ?? "Starts straight away")
        }
        guard let id = t.workId, let w = work(id) else {
            return PRProgress(step: t.status == Status.completed ? .merged : .waiting, text: t.status == Status.completed ? "Completed" : "Not started")
        }
        if let why = stopped(w) { return PRProgress(step: pr == nil ? .building : .open, text: why, needsYou: true) }
        let inside = inside(id)
        let held = inside.filter { stopped($0) != nil }.count
        if held > 0 { return PRProgress(step: pr == nil ? .building : .open, text: "\(held) of \(inside.count) inside need you", needsYou: true) }
        if asked(w) != nil, !w.isWorking, [.planning, .building, .verified].contains(boardStage(w)) {
            return PRProgress(step: pr == nil ? .waiting : .open, text: "For you, later")
        }
        switch waitReason(w) {
        case .tasks?, .phase?: return PRProgress(step: .waiting, text: first ?? "Not started")
        case .starting?: return PRProgress(step: .building, text: "Its agent is starting")
        case .box?: return PRProgress(step: .building, text: "Waits for a box")
        case .noBox?, nil: break
        }
        let stage = boardStage(w)
        if stage == .testing, let bad = trouble(pr) {
            return w.isWorking || inside.contains(where: \.isWorking) ? PRProgress(step: .open, text: "Fixing it: " + bad, fixing: true) : PRProgress(step: .open, text: bad, stuck: true)
        }
        if stage == .testing { return PRProgress(step: .ready, text: "Ready to verify") }
        if stage == .done { return PRProgress(step: .ready, text: pr?.wantsApproval == true ? "Needs approvals" : "Done, not merged") }
        let quiet = quiet(w)
        return PRProgress(step: pr == nil ? .building : .open,
                          text: quiet?.why ?? (pr == nil ? stage.title : "PR open, " + stage.title.lowercased()), stopped: quiet?.stopped == true)
    }

    /// Where a phase has got to.
    func progress(of phase: Phase, in p: Project) -> PRProgress {
        let all = p.steps(of: phase).map { progress($0, in: p.subtasks ?? []) }
        func count(_ on: (PRProgress) -> Bool) -> Int { all.filter(on).count }
        let done = count { $0.step == .merged }, needs = count(\.needsYou), stuck = count { $0.stuck || $0.stopped }
        let so = "\(done) of \(all.count) done"
        if all.isEmpty { return PRProgress(step: .waiting, text: "No steps") }
        let state = p.verifier.nonEmpty == nil ? nil : p.state(phase.key)
        if done == all.count, let state, state == .live || state == .fixing { return PRProgress(step: .ready, text: state.title, fixing: state == .fixing) }
        if done == all.count { return PRProgress(step: .merged, text: "Done") }
        if needs > 0 { return PRProgress(step: .building, text: needs == 1 ? "1 needs you" : "\(needs) need you", needsYou: true) }
        if stuck > 0 { return PRProgress(step: .building, text: "\(stuck) stuck", stuck: true) }
        if let state, state != .building, state != .done { return PRProgress(step: .ready, text: state.title, fixing: state == .fixing) }
        if all.allSatisfy({ $0.step == .merged || $0.step == .ready }) { return state == nil ? PRProgress(step: .ready, text: "Ready to verify") : PRProgress(step: .building, text: "Being built") }
        if all.contains(where: { !$0.quiet && $0.step != .merged }) { return PRProgress(step: .building, text: done > 0 ? so : "Being built") }
        if done > 0 { return PRProgress(step: .building, text: so) }
        if all.allSatisfy({ $0.step == .planned }) { return PRProgress(step: .planned, text: "Proposed") }
        return PRProgress(step: .waiting, text: p.steps(of: phase).lazy.compactMap { $0.heldBy.nonEmpty }.first.map { "After \($0)" } ?? "To come")
    }

    /// "Phase 1 of 3", the one you're at, or the last once all are live.
    func phaseNow(_ p: Project) -> String? {
        guard let phases = p.phases, phases.count > 1, let at = phaseIndex(p) else { return nil }
        return "Phase \(at + 1) of \(phases.count)"
    }
    func phaseIndex(_ p: Project) -> Int? {
        let now = phaseAt(p)?.key
        return p.phases?.firstIndex { $0.key == now } ?? p.phases?.indices.last
    }

    /// What stops an open PR from merging, if anything.
    func trouble(_ pr: PR?) -> String? {
        guard let pr, pr.state == "OPEN" else { return nil }
        if pr.conflict == true { return "Conflicts with " + (pr.base ?? "its base") }
        guard pr.ci == "failing" else { return nil }
        guard let first = pr.failing?.first else { return "Checks failing" }
        return pr.failing!.count == 1 ? first + " is failing" : "\(first) and \(pr.failing!.count - 1) more are failing"
    }

    /// Where work that was under way before the plan has got to: its task's
    /// agent and its PR say, as for any other.
    private func linkedProgress(_ t: Subtask, _ pr: PR?) -> PRProgress {
        let w = planAgent(t)
        if let w, let why = stopped(w) { return PRProgress(step: .open, text: why, needsYou: true) }
        if let w, w.isWorking { return PRProgress(step: pr == nil ? .building : .open, text: pr == nil ? "Building" : "PR open, building") }
        guard let pr else {
            return t.status == Status.completed ? PRProgress(step: .ready, text: "Done") : PRProgress(step: .building, text: "No PR yet")
        }
        if pr.state == "CLOSED" { return PRProgress(step: .waiting, text: "PR closed") }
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
            t.isProposed && !t.isLinked && t.heldBy.nonEmpty == nil && (t.dependsOn ?? []).allSatisfy { k in
                subs.first { $0.key == k }.map { Projects.isReady($0) || $0.isLinked } ?? true
            }
        }
    }

    /// When benches are what limits the work: the tasks a step away from
    /// starting don't fit on this Mac, or the box budget ran out. Nil
    /// whenever more benches wouldn't make anything faster.
    var benchCue: BenchCue? {
        let short = workshopWorks.filter { w in
            if case .noBox(let why, _)? = waitReason(w) { return why.contains("budget") }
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

/// A line of the workshop's sidebar: a step of a project, or a loose task.
struct ShopTask: Identifiable {
    var id: String
    var title: String
    var work: Work?
    /// The step's key, for one of a project.
    var step: String?
    /// Its phase, from 0.
    var phase: Int?
    var progress: PRProgress
}

/// A room's tasks for the sidebar: the ones going on, and the rest to fold
/// into counts.
struct ShopTasks {
    var live: [ShopTask] = []
    var toVerify: [ShopTask] = []
    var waiting: [ShopTask] = []
    var done: [ShopTask] = []
}

extension AppStore {
    /// The sidebar's projects: the ones that need you first, else in order.
    var shopProjects: (open: [ShopRoom], finished: [ShopRoom], loose: [ShopRoom]) {
        let rooms = workshopRooms
        let projects = rooms.filter { $0.project != nil }.map { ($0, pulse($0)) }
        let open = projects.filter { !$0.1.finished || $0.1.wantsYou }
        return (open.filter(\.1.wantsYou).map(\.0) + open.filter { !$0.1.wantsYou }.map(\.0),
                projects.filter { $0.1.finished && !$0.1.wantsYou }.map(\.0),
                rooms.filter { $0.project == nil && !$0.works.isEmpty })
    }

    /// Tasks outside the workshop that wait for you.
    var outsideNeedsYou: Int { waitingIDs.filter { stages.of($0) == nil }.count }

    func shopTasks(_ room: ShopRoom) -> ShopTasks {
        var all: [ShopTask]
        if let p = workshopProjects.of(room.id) {
            let subs = p.subtasks ?? []
            let phases = PRPlan(subs, phases: p.phases ?? [], repo: planRepo).phaseOf
            all = subs.map { t in
                ShopTask(id: t.key, title: planTitle(t), work: planAgent(t), step: t.key, phase: phases[t.key].flatMap { $0 < 0 ? nil : $0 }, progress: progress(t, in: subs))
            }
        } else {
            all = room.works.map { w in
                let stage = boardStage(w), needs = stopped(w) != nil
                let step: PRProgress.Step = switch stage {
                case .queued: .waiting
                case .testing: .ready
                case .done: .merged
                default: .building
                }
                return ShopTask(id: w.id, title: TaskName(w.summary).text, work: w,
                                progress: PRProgress(step: step, text: headline(w), needsYou: needs, stopped: !needs && quiet(w)?.stopped == true))
            }
        }
        var out = ShopTasks()
        func rank(_ p: PRProgress) -> Int { p.needsYou ? 0 : p.stuck || p.stopped ? 1 : 2 }
        for t in all {
            let p = t.progress
            if rank(p) < 2 || p.step == .building || p.step == .open { out.live.append(t) }
            else if p.step == .ready { out.toVerify.append(t) }
            else if p.step == .merged { out.done.append(t) }
            else { out.waiting.append(t) }
        }
        // Sorting keeps the plan's order within each kind.
        out.live = (0...2).flatMap { r in out.live.filter { rank($0.progress) == r } }
        return out
    }

    /// Opens a line of the sidebar: its agent's chat, or what will happen
    /// in a step nobody is on yet.
    func openShopTask(_ t: ShopTask, in room: ShopRoom) {
        openRoom(room.id, .plan)
        if let w = t.work, t.step == nil || !t.progress.quiet { boardDetail = w.id } else if let k = t.step { pickPlan(.step(k)) }
    }
}
