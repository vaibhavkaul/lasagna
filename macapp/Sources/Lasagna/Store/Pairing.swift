import Foundation

/// Pairing: a teammate watching a work from the right panel's tab, the
/// questions put to them, and what the user does with what they say.
extension AppStore {
    func pairing(_ id: String) -> Pairing? { slot(id).pair }

    func applyPair(_ id: String, _ p: Pairing) {
        let s = slot(id)
        if s.pair != p { s.pair = p }
    }

    func loadPair(_ id: String) async {
        if let p = try? await client.pairing(id) { applyPair(id, p) }
    }

    /// Why a work can't have a pair, or nil. v1 pairs only on this Mac,
    /// where the teammates are.
    func pairBlocker(_ w: Work) -> String? {
        if w.isRemote { return "Pairing runs on this Mac only for now" }
        if !hasTakePeople { return teammates.isEmpty ? "Add a review profile first" : "No review profile is built yet" }
        return nil
    }

    func startPair(_ id: String, _ login: String, chattiness: String? = nil) {
        run {
            let p = try await self.client.startPair(id, StartPair(login: login, chattiness: chattiness))
            self.applyPair(id, p)
            if let w = try? await self.client.getWork(id) { self.mutate { $0.applyAnswer(w) } }
            if chattiness == nil { self.slot(id).rightTab = .pair }
        }
    }

    func endPair(_ id: String) {
        run {
            let p = try await self.client.endPair(id)
            self.applyPair(id, p)
            if let w = try? await self.client.getWork(id) { self.mutate { $0.applyAnswer(w) } }
        }
    }

    /// Puts a question to the pair (from the tab) or, from the composer,
    /// to any teammate. The answer fills in on events.
    func askPair(_ id: String, _ question: String, login: String? = nil, via: String) {
        run {
            let it = try await self.client.askPair(id, AskPair(login: login, question: question, via: via))
            self.mergePairItem(it)
        }
    }

    /// Sends every waiting concern and question to the agent as one
    /// checklist.
    func sendAllPair(_ id: String) {
        run { self.applyPair(id, try await self.client.sendAllPair(id)) }
    }

    /// Turns auto-send on or off; with sendWaiting, what already waits goes
    /// too, by Send all.
    func setPairAutoSend(_ id: String, _ on: Bool, sendWaiting: Bool = false) {
        if var p = slot(id).pair {
            p.autoSend = on
            applyPair(id, p)
        }
        run {
            self.applyPair(id, try await self.client.patchPair(id, PatchPair(autoSend: on)))
            if sendWaiting { self.applyPair(id, try await self.client.sendAllPair(id)) }
        }
    }

    func pairItem(_ it: PairItem, _ action: String) {
        run { self.mergePairItem(try await self.client.pairItem(it.work, it.id, action)) }
    }

    /// Puts an item the daemon answered with in: the tab's thread, and the
    /// chat when it shows there.
    func mergePairItem(_ it: PairItem) {
        let s = slot(it.work)
        if var p = s.pair, p.login?.caseInsensitiveCompare(it.login) == .orderedSame {
            var items = p.items ?? []
            if let i = items.firstIndex(where: { $0.id == it.id }) {
                if it.ignored == true { items.remove(at: i) } else { items[i] = it }
            } else if it.ignored != true {
                items.append(it)
            }
            p.items = items
            if s.pair != p { s.pair = p }
        }
        if it.isAnswer, it.via == AskVia.composer || it.via == AskVia.agent, state.chats[it.work]?.loaded == true {
            var item = ChatItem(id: "pair-" + it.id, kind: ChatKind.pair)
            item.at = ISO8601DateFormatter().string(from: it.date)
            item.pair = it
            mutate { $0.chats[it.work]?.merge([item]) }
        }
    }

    // MARK: the badge

    static let pairSeenKey = "pairSeen"

    /// How far the user has seen a work's pair thread.
    func pairSeen(_ id: String) -> Int64 {
        let s = slot(id)
        if let v = s.pairSeen { return v }
        let all = UserDefaults.standard.dictionary(forKey: Self.pairSeenKey) as? [String: Int64] ?? [:]
        let v = all[id] ?? 0
        s.pairSeen = v
        return v
    }

    func pairUnread(_ id: String) -> Int {
        PairPanel.unread(slot(id).pair?.items ?? [], seen: pairSeen(id))
    }

    /// The tab is in view: everything in it is seen.
    func markPairSeen(_ id: String) {
        let newest = PairPanel.newest(slot(id).pair?.items ?? [])
        guard newest > pairSeen(id) else { return }
        slot(id).pairSeen = newest
        var all = UserDefaults.standard.dictionary(forKey: Self.pairSeenKey) as? [String: Int64] ?? [:]
        all[id] = newest
        UserDefaults.standard.set(all, forKey: Self.pairSeenKey)
    }
}
