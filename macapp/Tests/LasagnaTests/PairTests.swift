import XCTest
@testable import Lasagna

final class PairTests: XCTestCase {
    private func item(_ id: String, _ kind: String, at: Int64, via: String? = nil, state: String? = nil) -> PairItem {
        PairItem(id: id, work: "w-1", login: "dortiz", kind: kind, at: at, via: via, state: state)
    }

    /// No pair, no tab bar; with one, Details | Dana, Details first. The
    /// badge counts what the pair said or answered the agent since the
    /// user looked, not the user's own questions or an answer still being
    /// written, and looking clears it.
    @MainActor
    func testTabsAndUnreadBadge() {
        XCTAssertEqual(PairPanel.tabs(nil), [])
        XCTAssertEqual(PairPanel.tabs(SampleData.danaPair), [.details, .pair])
        XCTAssertEqual(PairPanel.shown(nil, pair: SampleData.danaPair), .details)
        XCTAssertEqual(PairPanel.shown(.pair, pair: SampleData.danaPair), .pair)
        XCTAssertEqual(PairPanel.shown(.pair, pair: nil), .details, "an ended pairing falls back to Details")

        let items = [
            item("1", PairKind.concern, at: 100),
            item("2", PairKind.nice, at: 200),
            item("3", PairKind.answer, at: 210, via: AskVia.agent),
            item("4", PairKind.answer, at: 220, via: AskVia.tab),
            item("5", PairKind.answer, at: 230, via: AskVia.composer),
            item("6", PairKind.answer, at: 240, via: AskVia.agent, state: "thinking"),
        ]
        XCTAssertEqual(PairPanel.unread(items, seen: 0), 3)
        XCTAssertEqual(PairPanel.unread(items, seen: 150), 2)
        XCTAssertEqual(PairPanel.unread(items, seen: 240), 0)

        let s = SampleData.withPairing(SampleData.store(), tab: .details)
        let id = SampleData.pairID
        defer {
            var all = UserDefaults.standard.dictionary(forKey: AppStore.pairSeenKey) as? [String: Int64] ?? [:]
            all[id] = nil
            UserDefaults.standard.set(all, forKey: AppStore.pairSeenKey)
        }
        XCTAssertEqual(s.pairUnread(id), 4, "her nice, question and concern, and her answer to the agent; not the tab's questions")
        s.markPairSeen(id)
        XCTAssertEqual(s.pairUnread(id), 0)
    }

    /// A message starting with @Name goes to that teammate, the pair first
    /// for a shared first name; anything else goes to the agent. The list
    /// puts the pair first.
    func testMentionRouting() {
        let people = SampleData.teammates
        XCTAssertEqual(PairMention.query("@Da"), "Da")
        XCTAssertNil(PairMention.query("@Dana would you"))
        XCTAssertNil(PairMention.query("ask @Dana"))

        let toDana = PairMention.route("@Dana would you ship this as one PR or split it?", pair: "dortiz", teammates: people)
        XCTAssertEqual(toDana?.login, "dortiz")
        XCTAssertEqual(toDana?.question, "would you ship this as one PR or split it?")
        XCTAssertEqual(PairMention.route("@priya one PR?", pair: "dortiz", teammates: people)?.login, "pshah")
        XCTAssertEqual(PairMention.route("@pshah one PR?", pair: nil, teammates: people)?.login, "pshah")
        XCTAssertNil(PairMention.route("@Marcus hi", pair: nil, teammates: people), "no profile yet: it goes to the agent")
        XCTAssertNil(PairMention.route("Fix it, then ask @Dana", pair: "dortiz", teammates: people))
        XCTAssertNil(PairMention.route("@nobody hi", pair: "dortiz", teammates: people))

        var twin = SampleData.priya
        twin.login = "dana2"
        twin.name = "Dana Park"
        XCTAssertEqual(PairMention.route("@Dana hi", pair: "dortiz", teammates: [twin] + people)?.login, "dortiz")
        XCTAssertEqual(PairMention.candidates("", pair: "pshah", teammates: people).map(\.login), ["pshah", "dortiz"])
    }
}
