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
}

extension AppStore {
    /// Every room: projects first, then the loose tasks by area.
    var workshopRooms: [ShopRoom] {
        var rooms: [ShopRoom] = []
        var housed = Set<String>()
        for w in workshopWorks {
            guard let p = workshopProjects.of(w.id) else { continue }
            let subs = (p.subtasks ?? []).filter { !$0.isLinked }.compactMap { $0.workId.flatMap(work) }
            rooms.append(ShopRoom(id: w.id, title: TaskName(w.summary).text, project: w, works: [w] + subs))
            housed.formUnion([w.id] + subs.map(\.id))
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

    func openRoom(_ id: String?) {
        boardDetail = nil
        workshopRoom = id
    }

    /// The PR a subtask made, or the one it's linked to: the one still
    /// open, else its newest.
    func planPR(_ t: Subtask) -> PR? {
        let own = t.workId.flatMap(work)?.allPRs.map(\.pr) ?? []
        if let url = t.pr {
            return own.first { $0.url == url } ?? works.lazy.flatMap(\.allPRs).first { $0.pr.url == url }?.pr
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

    func progress(_ t: Subtask, in subs: [Subtask]) -> PRProgress {
        let pr = planPR(t)
        if pr?.state == "MERGED" { return PRProgress(step: .merged, text: "Merged") }
        let open = (t.dependsOn ?? []).compactMap { k in subs.first { $0.key == k } }.filter { !Projects.isReady($0) }
        if t.isProposed || (t.workId == nil && !t.isLinked) {
            return PRProgress(step: .planned, text: t.isLinked ? "Under way already" : open.isEmpty ? "Starts straight away" : waits(t, on: open))
        }
        if t.isLinked { return PRProgress(step: .open, text: "Yours, under way") }
        guard let id = t.workId, let w = work(id) else {
            return PRProgress(step: t.status == Status.completed ? .merged : .waiting, text: t.status == Status.completed ? "Completed" : "Not started")
        }
        if needs(id) != nil { return PRProgress(step: pr == nil ? .building : .open, text: "Needs you", needsYou: true) }
        switch waitReason(w) {
        case .tasks?: return PRProgress(step: .waiting, text: waits(t, on: open))
        case .starting?: return PRProgress(step: .building, text: "Its agent is starting")
        case .box?: return PRProgress(step: .building, text: "Waits for a box")
        case .noBox?, nil: break
        }
        let stage = boardStage(w)
        if stage == .testing { return PRProgress(step: .ready, text: "Ready to try") }
        if stage == .done { return PRProgress(step: .ready, text: "Done, not merged") }
        return PRProgress(step: pr == nil ? .building : .open, text: pr == nil ? stage.title : "PR open, " + stage.title.lowercased())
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
