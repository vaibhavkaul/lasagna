import Foundation

/// The workshop board: each task's stage, and Needs you.
extension AppStore {
    func applyStages(_ t: TaskStages) {
        if t != stages { stages = t }
    }

    func loadStages() async {
        if let t = try? await client.stages() { applyStages(t) }
    }

    /// A task's column: the stage it was given, else one worked out from
    /// what it is doing, so works from before the board still show.
    func boardStage(_ w: Work) -> BoardStage {
        if let s = stages.of(w.id).flatMap({ BoardStage(rawValue: $0.stage) }) { return s }
        if w.completed != nil || w.status == Status.completed { return .done }
        if w.status == Status.queued { return .queued }
        return .building
    }

    /// Why a task stopped for you, or nil.
    func needs(_ id: String) -> (kind: NeedsKind, reason: String)? {
        guard let t = stages.of(id), let k = t.needs.flatMap(NeedsKind.init(rawValue:)), !isRetired(id) else { return nil }
        return (k, t.reason ?? "")
    }

    /// The works in the workshop: the ones intake let in, which have a
    /// stage. Your own works stay off the board.
    var workshopWorks: [Work] { works.filter { stages.of($0.id) != nil && !isRetired($0.id) } }

    /// Taken off its project's plan, or part of a task that was.
    func isRetired(_ id: String) -> Bool {
        let off = workshopProjects.retiredWorks
        guard !off.isEmpty else { return false }
        var at: String? = id
        for _ in 0..<10 {
            guard let i = at else { return false }
            if off.contains(i) { return true }
            at = work(i)?.parentId
        }
        return false
    }

    /// The tasks waiting on you, grouped by kind, oldest first.
    func needsYou() -> [(kind: NeedsKind, works: [Work])] {
        let waiting = works.filter { needs($0.id) != nil }
            .sorted { (stages.of($0.id)?.needsSince ?? 0) < (stages.of($1.id)?.needsSince ?? 0) }
        return NeedsKind.allCases.compactMap { k in
            let ws = waiting.filter { needs($0.id)?.kind == k }
            return ws.isEmpty ? nil : (k, ws)
        }
    }

    /// Tasks stopped for a setup, for the Setup tab's badge.
    var setupWaiting: Int { works.filter { needs($0.id)?.kind == .setup }.count }

    var needsYouCount: Int { works.filter { needs($0.id) != nil }.count }

    /// Moves a task to a stage, clearing its Needs you. Shown at once; the
    /// daemon's answer agrees.
    func moveTask(_ id: String, to stage: BoardStage) {
        var t = stages
        t.stages = t.stages ?? [:]
        t.stages?[id] = TaskStage(stage: stage.rawValue, since: Int64(Date().timeIntervalSince1970))
        applyStages(t)
        run { self.applyStages(try await self.client.setStage(id, stage)) }
    }

    /// Stops a task for you. A task not on the board yet gets the column
    /// it shows in first.
    func stopForYou(_ id: String, kind: NeedsKind, reason: String) {
        let at = work(id).map(boardStage) ?? .building
        let placed = stages.of(id) != nil
        run {
            if !placed { _ = try await self.client.setStage(id, at) }
            self.applyStages(try await self.client.setNeeds(id, kind, reason: reason))
        }
    }

    /// Unblocks a task: it goes back to the stage it stopped at.
    func unblock(_ id: String, note: String = "") {
        if var t = stages.of(id) {
            t.needs = nil
            t.reason = nil
            stages.stages?[id] = t
        }
        run { self.applyStages(try await self.client.setNeeds(id, nil, reason: "", note: note)) }
    }

    /// Starts agents on something typed in the workshop: one, or several
    /// that each build their own version to compare.
    func build(_ text: String, versions: Int, area: String = "", project: Bool = false) async throws {
        let line = text.split(separator: "\n").first.map(String.init) ?? text
        let short = line.count > 110 ? String(line.prefix(107)) + "…" : line
        for n in 1...max(versions, 1) {
            var brief = text
            if versions > 1 {
                brief += "\n\nYou are building version \(n) of \(versions). Other agents build the others now, and the user picks by looking. Take a clearly different approach from the obvious one"
                    + (n == 1 ? " only where it helps: yours is the straightforward version." : ", and say in one line what makes yours different.")
            }
            var req = CreateWork(summary: versions > 1 ? "\(short) (version \(n))" : short, area: area.isEmpty ? nil : area, handoff: brief, workshop: true, project: project ? true : nil)
            req.place(byPriority: UserDefaults.standard.bool(forKey: "sidebarByPriority"))
            let w = try await client.create(req)
            WorkDisplayModes.shared.begin(w.id)
            mutate { $0.applyAnswer(w) }
        }
        await loadStages()
    }

    /// Agrees to proposed PRs: these, or all of them. Their agents start as
    /// soon as what each builds on is there.
    func agree(_ project: String, to keys: [String] = []) async throws {
        let p = try await client.startProposed(project, keys)
        if workshopProjects.projects == nil { workshopProjects.projects = [:] }
        workshopProjects.projects?[project] = p
        await loadStages()
    }

    /// Builds a project's PRs on another machine from now on ("" is this Mac).
    func runProject(_ project: String, on machine: String) {
        run {
            let p = try await self.client.setProjectMachine(project, machine)
            self.workshopProjects.projects?[project] = p
        }
    }

    /// Has a project's agent get what it has built running, or bring that up
    /// to date.
    func askTrial(_ project: String, note: String = "") {
        run { self.workshopProjects.projects?[project] = try await self.client.askTrial(project, note: note) }
    }

    /// Takes a PR off a project's plan, or puts it back.
    func retire(_ project: String, _ key: String, undo: Bool = false) {
        run { self.workshopProjects.projects?[project] = try await self.client.retire(project, [key], undo: undo) }
    }

    /// Says how a check in the running app went; its agent hears what's off.
    func checkTrial(_ project: String, _ key: String, _ result: String, note: String = "") {
        run { self.workshopProjects.projects?[project] = try await self.client.checkTrial(project, key, result: result, note: note) }
    }

    func loadBoxBudget() async {
        if let b = try? await client.boxBudget() { boxBudget = b }
    }

    func raiseBoxBudget(to perDay: Double) {
        run { self.boxBudget = try await self.client.setBoxBudget(perDay) }
    }

    /// Has a task's agent make something to look at.
    func askForDemo(_ id: String) {
        send("Show me instead of telling me: make something I can look at or click for this task and present it with artifact_present. A screenshot or recording of it working, a live preview, or a one-page HTML of the before and after (for infrastructure: what changes, drawn). Keep words to a minimum, then hand the task over again.", to: id)
    }
}
