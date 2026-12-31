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

    /// What a task's agent asked you for, or nil. Whether that needs you now
    /// is `stopped`.
    func needs(_ id: String) -> (kind: NeedsKind, reason: String)? {
        guard let t = stages.of(id), let k = t.needs.flatMap(NeedsKind.init(rawValue:)), !isRetired(id) else { return nil }
        return (k, t.reason ?? "")
    }

    /// Whether what its agent asked is pinned above where you type.
    func showsAsk(_ w: Work) -> Bool { needs(w.id) != nil || stages.of(w.id) != nil && question(w) != nil }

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

    /// Tasks stopped for a setup, for the Setup tab's badge.
    var setupWaiting: Int { works.filter { needs($0.id)?.kind == .setup }.count }

    var needsYouCount: Int { workshopWorks.filter { stopped($0) != nil || planWaits($0.id) }.count }

    /// Works waiting for you, without the workshop's that can wait.
    var callingYou: [Work] { waiting.filter { stages.of($0.id) == nil || stopped($0) != nil || !($0.approvals ?? []).isEmpty } }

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
            t.then = nil
            t.options = nil
            stages.stages?[id] = t
        }
        run { self.applyStages(try await self.client.setNeeds(id, nil, reason: "", note: note)) }
    }

    /// Opens a project just started, on its plan with its lead to talk to.
    func openNewProject(_ id: String) async {
        await loadStages()
        openBoard()
        workshopTab = .board
        openRoom(id, .plan)
        UserDefaults.standard.set(true, forKey: "roomChat")
    }

    /// Whether a project's phases wait for each other.
    func setPriority(_ project: String, _ priority: String) {
        run { self.takeProject(try await self.client.setPriority(project, priority)) }
    }

    /// Approves a project's plan, as you saw it. Each step's agent starts as
    /// soon as what it waits for is there.
    func approve(_ project: Project) async throws {
        let id = project.id
        let p: Project
        do { p = try await client.startProposed(id, rev: project.rev ?? 0) } catch {
            // It may have changed meanwhile: show it as it is now.
            await loadStages()
            throw error
        }
        takeProject(p)
        await loadStages()
    }

    /// Builds a project's PRs on another machine from now on ("" is this Mac).
    func runProject(_ project: String, on machine: String) {
        run {
            self.takeProject(try await self.client.setProjectMachine(project, machine))
        }
    }

    /// Takes a PR off a project's plan, or puts it back.
    func retire(_ project: String, _ key: String, undo: Bool = false) {
        run { self.takeProject(try await self.client.retire(project, [key], undo: undo)) }
    }

    /// Says how a check in the running app went; its agent hears what's off.
    /// It shows at once and is saved behind, one check's in the order given.
    func checkTrial(_ project: String, _ key: String, _ result: String, note: String = "") {
        let id = TrialTick.id(project, key), word = TrialTick.Word(result: result, note: note)
        trialDrafts[id] = nil
        let saving = trialTicks[id] != nil
        trialTicks[id, default: TrialTick(saved: TrialTick.Word(workshopProjects.of(project)?.trial?.checks?.first { $0.key == key }))].waiting.append(word)
        show(word, project, key)
        guard !saving else { return }
        Task {
            while let next = trialTicks[id]?.waiting.first {
                trialSaves.started += 1
                let turn = trialSaves.started
                do {
                    let p = try await client.checkTrial(project, key, result: next.result, note: next.note)
                    settleTick(id, saved: next)
                    // An answer from before one already taken lacks what that has.
                    if turn > trialSaves.taken { trialSaves.taken = turn; takeProject(p) }
                } catch {
                    self.error = error.localizedDescription
                    let last = trialTicks[id]?.waiting.count == 1
                    if last, !next.note.isEmpty { trialDrafts[id] = next.note }
                    if let saved = settleTick(id, saved: nil), last { show(saved, project, key) }
                }
            }
        }
    }

    /// Takes the save just answered off a check's list, and the list away
    /// once it's empty. Returns what the daemon has.
    @discardableResult private func settleTick(_ id: String, saved: TrialTick.Word?) -> TrialTick.Word? {
        guard var t = trialTicks[id] else { return nil }
        t.waiting.removeFirst()
        if let saved { t.saved = saved }
        trialTicks[id] = t.waiting.isEmpty ? nil : t
        return t.saved
    }

    private func show(_ word: TrialTick.Word, _ project: String, _ key: String) {
        guard var p = workshopProjects.of(project), let i = p.trial?.checks?.firstIndex(where: { $0.key == key }) else { return }
        p.trial?.checks?[i].result = word.result.isEmpty ? nil : word.result
        p.trial?.checks?[i].note = word.note.isEmpty ? nil : word.note
        workshopProjects.projects?[project] = p
    }

    /// Shows the projects as the daemon has them, but for what you just said
    /// of a check, which it may not have yet.
    func takeProjects(_ new: Projects) {
        var new = new
        for (id, p) in new.projects ?? [:] { new.projects?[id] = ticked(p) }
        if new != workshopProjects { workshopProjects = new }
    }

    func takeProject(_ p: Project) {
        if workshopProjects.projects == nil { workshopProjects.projects = [:] }
        workshopProjects.projects?[p.id] = ticked(p)
    }

    private func ticked(_ p: Project) -> Project {
        guard !trialTicks.isEmpty else { return p }
        var p = p
        for (i, c) in (p.trial?.checks ?? []).enumerated() {
            let id = TrialTick.id(p.id, c.key)
            guard let word = trialTicks[id]?.waiting.last else { continue }
            trialTicks[id]?.saved = TrialTick.Word(c)
            p.trial?.checks?[i].result = word.result.isEmpty ? nil : word.result
            p.trial?.checks?[i].note = word.note.isEmpty ? nil : word.note
        }
        return p
    }

    /// Every task builds on a box of its own, never on this Mac.
    var everyTaskOnBox: Bool { boxBudget?.everyTask == true }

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

/// What you said of a check, while it's being saved.
struct TrialTick {
    struct Word: Equatable {
        var result = "", note = ""
        init(result: String, note: String) { self.result = result; self.note = note }
        init(_ c: Trial.Check?) { result = c?.result ?? ""; note = c?.note ?? "" }
    }
    /// What the daemon has, to go back to when a save fails.
    var saved: Word
    /// What's still to be saved, the one being saved first.
    var waiting: [Word] = []

    static func id(_ project: String, _ key: String) -> String { project + "/" + key }
}
