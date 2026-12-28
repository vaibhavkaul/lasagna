import Foundation

/// The workshop board: each task's stage, and Needs you.
extension AppStore {
    func applyStages(_ t: TaskStages) {
        if t != stages { stages = t }
    }

    func loadStages() async {
        if let t = try? await client.stages() { applyStages(t) }
    }

    /// Opens the board once when the app starts, or is switched, in
    /// workshop mode.
    func showBoardIfWorkshop() {
        guard use.isWorkshop, !boardShown, mainPage == .work, selectedID == nil else { return }
        openBoard()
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
        guard let t = stages.of(id), let k = t.needs.flatMap(NeedsKind.init(rawValue:)) else { return nil }
        return (k, t.reason ?? "")
    }

    /// The board's columns: each stage's works, Needs you left out.
    func boardColumns() -> [BoardStage: [Work]] {
        var out: [BoardStage: [Work]] = [:]
        for w in works where needs(w.id) == nil {
            out[boardStage(w), default: []].append(w)
        }
        return out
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
    func unblock(_ id: String) {
        if var t = stages.of(id) {
            t.needs = nil
            t.reason = nil
            stages.stages?[id] = t
        }
        run { self.applyStages(try await self.client.setNeeds(id, nil, reason: "")) }
    }
}
