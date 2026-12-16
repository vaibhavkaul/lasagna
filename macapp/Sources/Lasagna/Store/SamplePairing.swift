import Foundation

/// A made-up pairing for previews and the snapshot tests: Dana pairing on
/// the billing release work.
extension SampleData {
    static let pairID = "w-324c"

    static let danaPair = WorkPair(login: "dortiz", name: "Dana Ortiz", avatar: true, chattiness: Chattiness.normal)

    static func pairItem(_ id: String, _ kind: String, ago: Int64, say: String? = nil, file: String? = nil, line: Int? = nil,
                         from: String? = nil, question: String? = nil, via: String? = nil, state: String? = nil,
                         why: String? = nil, evidence: [String]? = nil, sent: Bool? = nil, login: String = "dortiz",
                         name: String = "Dana Ortiz") -> PairItem {
        PairItem(id: id, work: pairID, login: login, name: name, kind: kind, at: Int64(now) - ago, say: say, file: file, line: line,
                 from: from == nil ? nil : "b-1", fromText: from, question: question, via: via, state: state, why: why,
                 evidence: evidence, sent: sent)
    }

    /// Her thread: a nice, the agent's question, a concern with its why,
    /// a question from the tab, and one she's still answering.
    static let pairItems: [PairItem] = [
        pairItem("pi-1", PairKind.nice, ago: 360, say: "Dana usually calls out a failure-path test written first, as here.", from: "A test per branch, including the failure path."),
        pairItem("pi-2", PairKind.answer, ago: 180, say: "Based on Dana's past reviews, the job queue: her reviews favour reusing it, and it already has backoff and dead-lettering.",
                 question: "Job queue or a new worker for the retries?", via: AskVia.agent),
        pairItem("pi-3", PairKind.question, ago: 150, say: "Dana usually asks what support sees while an invoice waits for its next try.",
                 from: "Say what support will notice in the PR", sent: true),
        pairItem("pi-4", PairKind.answer, ago: 90, say: "Dana's reviews have accepted 5 with exponential backoff, about 30 minutes. Past that, she usually asks for the invoice to be flagged so support can see it.",
                 question: "Is a cap of 5 retries too low for this?", via: AskVia.tab,
                 evidence: ["https://github.com/acme/billing-service/pull/777#discussion_r1"]),
        pairItem("pi-5", PairKind.concern, ago: 20, say: "That retry loop has no cap. Dana usually asks for a stop at 5 with backoff, then a flagged invoice.",
                 file: "billing/webhooks/sender.go", line: 88, from: "Retries without a cap or backoff",
                 why: "Dana has blocked PRs for this before: her reviews say an uncapped retry hammers the provider during an outage and hides the failure from support.",
                 evidence: ["https://github.com/acme/billing-service/pull/777#discussion_r1"]),
        pairItem("pi-6", PairKind.answer, ago: 5, question: "And should the flag notify anyone?", via: AskVia.tab, state: "thinking"),
    ]

    static let pairing = Pairing(work: pairID, login: "dortiz", name: "Dana Ortiz", avatar: true, chattiness: Chattiness.normal,
                                 started: Int64(now) - 900, items: pairItems)

    /// The composer's @Dana question and her answer, and the agent's own
    /// question, as chat items.
    static let pairChat: [ChatItem] = {
        let asked = pairItem("pi-7", PairKind.answer, ago: 40,
                             say: "Dana's reviews usually ask for a split: the rename of sendWebhook is a refactor, and she prefers refactors in their own PR so the retry change reviews on its own.",
                             question: "would you ship this as one PR or split it?", via: AskVia.composer,
                             evidence: ["https://github.com/acme/api/pull/781#discussion_r2"])
        return [pairItems[1], asked].map { it in
            var c = ChatItem(id: "pair-" + it.id, kind: ChatKind.pair)
            c.at = ago(Double(Int64(now) - it.at))
            c.pair = it
            return c
        }
    }()

    /// The sample store with Dana pairing on the billing release work, its
    /// right panel on the tab given, and nothing of hers seen yet.
    @MainActor static func withPairing(_ s: AppStore, tab: RightTab = .pair) -> AppStore {
        _ = withTeammates(s)
        s.mutate { st in
            if let i = st.works.firstIndex(where: { $0.id == pairID }) { st.works[i].pair = danaPair }
        }
        let slot = s.slot(pairID)
        slot.pair = pairing
        slot.rightTab = tab
        slot.pairSeen = Int64(now) - 400
        return s
    }
}
