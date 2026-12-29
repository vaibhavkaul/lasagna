import Foundation

/// Why a workshop task isn't moving, in words that name what it waits for.
enum WaitReason: Equatable {
    /// Earlier subtasks of its project, by key.
    case tasks([String])
    /// Its build box is being made.
    case box
    /// It runs, but on this Mac: the box it should have had wasn't made.
    case noBox(String)
    /// Nothing holds it: its agent is about to start.
    case starting

    var isCapacity: Bool {
        switch self {
        case .box, .noBox: true
        case .tasks, .starting: false
        }
    }
}

/// A subtask's title cut to what tells it apart: without its key, its repo
/// and the notes in brackets the planner adds.
struct TaskName: Equatable {
    var key: String
    var text: String

    init(_ title: String, key: String = "") {
        var t = Projects.name(title)
        var k = key
        if let r = t.range(of: #"^[A-Z][A-Z0-9]+-\d+"#, options: .regularExpression) {
            k = String(t[r])
            t = String(t[r.upperBound...])
        }
        // "(draft PR)" and "(linked, w-1a2b)" at the end say what the
        // card already shows.
        t = t.replacingOccurrences(of: #"\s*\((draft PR|linked[^)]*)\)\s*$"#, with: "", options: .regularExpression)
        t = t.trimmingCharacters(in: CharacterSet(charactersIn: " :-–"))
        self.key = k
        self.text = t.prefix(1).uppercased() + t.dropFirst()
    }
}

extension Projects {
    /// How many subtasks can't start until this one is ready,
    /// counting the ones behind those.
    func heldUp(by workID: String) -> Int {
        guard let (p, t) = parent(of: workID), !Self.isReady(t) else { return 0 }
        let subs = p.subtasks ?? []
        var held: Set<String> = [t.key]
        var grew = true
        while grew {
            grew = false
            for s in subs where !held.contains(s.key) && !Self.isReady(s) && !held.isDisjoint(with: s.dependsOn ?? []) {
                held.insert(s.key)
                grew = true
            }
        }
        return subs.filter { $0.key != t.key && held.contains($0.key) && $0.status == "queued" }.count
    }
}

extension AppStore {
    /// What a task waits for, or nil while it moves.
    func waitReason(_ w: Work) -> WaitReason? {
        let open = workshopProjects.openDependencies(of: w.id)
        let stage = boardStage(w)
        if stage == .queued || w.status == Status.queued {
            return open.isEmpty ? .starting : .tasks(open)
        }
        guard stage == .building || stage == .verified,
              let t = workshopProjects.parent(of: w.id)?.subtask, t.heavy == true, (t.boxId ?? "").isEmpty else { return nil }
        if let n = t.note, n.hasPrefix("Builds on this Mac: ") {
            return .noBox(String(n.dropFirst("Builds on this Mac: ".count)))
        }
        return .box
    }

    /// The workshop's tasks with an agent on them now.
    var workshopWorking: [Work] {
        workshopWorks.filter { needs($0.id) == nil && ($0.isWorking || $0.status == Status.starting) }
            .sorted { workshopProjects.heldUp(by: $0.id) > workshopProjects.heldUp(by: $1.id) }
    }

    /// Started, not finished, and nobody on it: its agent stopped without
    /// handing over. A project whose subtasks still run is only following.
    var workshopQuiet: [Work] {
        workshopWorks.filter { w in
            guard needs(w.id) == nil, !w.isWorking, w.status != Status.starting, w.status != Status.queued else { return false }
            if let subs = workshopProjects.of(w.id)?.subtasks, !subs.isEmpty { return false }
            return [.planning, .building, .verified].contains(boardStage(w))
        }
    }

    /// Finished tasks waiting for your eyes.
    var workshopReview: [Work] {
        workshopWorks.filter { needs($0.id) == nil && boardStage($0) == .testing }
            .sorted { (stages.of($0.id)?.since ?? 0) < (stages.of($1.id)?.since ?? 0) }
    }

    /// Agents that still fit on this Mac, where the workshop starts them.
    var agentRoom: Int? {
        machines.first(where: \.isThis)?.stats.map { max($0.room, 0) }
    }
}
