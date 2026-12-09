import XCTest
@testable import Lasagna

final class TeammateTests: XCTestCase {
    /// "Get <name>'s take on this" on a chat message sends exactly that
    /// message, and its id.
    func testMessageTakePayload() throws {
        var item = ChatItem(id: "u-42", kind: ChatKind.assistant)
        item.markdown = "Plan: 1. Add a retry table. 2. Resend failed webhooks."
        let req = StartPreReview.on(item, as: "dortiz")
        XCTAssertEqual(req, StartPreReview(login: "dortiz", message: item.markdown, messageId: "u-42"))
        let json = try JSONSerialization.jsonObject(with: JSON.encoder.encode(req)) as? [String: Any]
        XCTAssertEqual(json?["message_id"] as? String, "u-42")
        XCTAssertEqual(json?["login"] as? String, "dortiz")
    }

    /// A take from the daemon reads, and its card names the stage and the
    /// right button.
    func testTakeDecodes() throws {
        let json = """
        {"id":"pr-3","work":"w-1","stage":"pr","pr":815,"login":"dortiz","name":"Dana Ortiz","state":"done","created":1,
         "findings":[{"id":"f1","file":"billing/retry.go","line":42,"say":"Cap it.","from":"b-1","from_text":"Retries without a cap"}],
         "explains":[{"url":"https://github.com/acme/billing-service/pull/815#r1","comment":"Sixth try?","means":"A hard cap."}]}
        """
        let p = try JSON.decoder.decode(PreReview.self, from: Data(json.utf8))
        XCTAssertEqual(p.on, "on PR #815")
        XCTAssertEqual(p.primaryLabel, "Fix the checked ones")
        XCTAssertEqual(p.findings?.first?.place, "billing/retry.go:42")
        XCTAssertEqual(p.findings?.first?.fromText, "Retries without a cap")
        var plan = p
        plan.stage = TakeStage.plan
        XCTAssertEqual(plan.on, "on the plan")
        XCTAssertEqual(plan.primaryLabel, "Send to the agent")
    }

    @MainActor
    func testLikelyReviewersFirst() {
        let s = SampleData.withTeammates(SampleData.store())
        s.reviewers["w-324c"] = WorkReviewers(reviewers: [WorkReviewer(login: "pshah", source: "added", why: "you added")])
        // Marcus has no profile yet, so he isn't offered.
        XCTAssertEqual(s.likely(for: "w-324c").map(\.login), ["pshah", "dortiz"])
    }

    /// A joined machine's work gets takes; when it can't, the menus say why.
    @MainActor
    func testTakeBlockerSaysWhy() {
        let s = SampleData.withTeammates(SampleData.store())
        var w = Work(id: "mini:w-9", summary: "Fix carts", status: Status.idle)
        w.node = "mini"
        s.nodes = [Node(id: "n1", name: "mini", connected: true, features: ["update", "move", "takes"])]
        XCTAssertNil(s.takeBlocker(w))
        s.nodes = [Node(id: "n1", name: "mini", connected: true, features: ["update", "move"])]
        XCTAssertEqual(s.takeBlocker(w), "Update mini to use teammates' takes on its works")
        w.offline = true
        XCTAssertEqual(s.takeBlocker(w), "mini is offline")
    }
}

final class TeammateRepoTests: XCTestCase {
    /// Only the five most active repos start ticked.
    func testPreselectTopFive() {
        let repos = (1...8).map { TeammateRepoHit(name: "r\($0)", repo: "acme/r\($0)", reviewed: $0 == 8 ? 0 : $0, authored: 0) }
        XCTAssertEqual(AddTeammateSheet.preselect(repos), ["r7", "r6", "r5", "r4", "r3"])
    }

    /// The refresh sheet offers the saved repos ticked, the lookup's others,
    /// once each; the header says what the profile learns from; a plain
    /// refresh sends {}.
    func testRefreshChipsSettingsAndPayload() throws {
        let chips = RefreshTeammateSheet.chips(saved: ["acme/api", "acme/old"], hits: SampleData.lookup.repos, typed: ["acme/new"])
        XCTAssertEqual(chips.map(\.repo), ["acme/billing-service", "acme/api", "acme/web", "acme/old", "acme/new"])
        XCTAssertEqual(chips.map(\.label)[3], "old")
        var t = SampleData.dana
        t.since = "1y"
        XCTAssertEqual(t.settings, "last 12 months · billing-service, api")
        t.prs = false
        XCTAssertEqual(t.settings, "last 12 months · billing-service, api · review comments only")
        XCTAssertEqual(String(decoding: try JSON.encoder.encode(RefreshTeammate()), as: UTF8.self), "{}")
    }
}

@MainActor
final class GuestTests: XCTestCase {
    /// A guest and the guest lookup read from the daemon's JSON, and the
    /// add sheet ticks what the lookup marked.
    func testGuestDecodesAndPreselects() throws {
        let t = try JSON.decoder.decode(Teammate.self, from: Data("""
        {"login":"mkovacs","name":"Mira Kovacs","source":"guest","repos":["quill-db/quill"],"asks":[],"style":[],"blocks":[],"areas":[],
         "reviews":[{"id":"r-1","text":"WAL changes","count":3}],"expertise":[{"name":"Go","kind":"language","count":9},{"name":"Storage","kind":"topic"}],
         "fits":[{"repo":"api","why":"Go","fit":true}],"strength":"strong","filtered":4,"suggested":"Because api uses quill"}
        """.utf8))
        XCTAssertTrue(t.isGuest)
        XCTAssertEqual(t.lines(ProfileSection.reviews).first?.text, "WAL changes")
        XCTAssertEqual(t.expertiseLine, "Go, storage")
        XCTAssertEqual(t.filtered, 4)
        let l = try JSON.decoder.decode(TeammateLookup.self, from: Data("""
        {"login":"mkovacs","since":"1y","guest":true,"reviewed":3,"authored":0,"written":120,"strength":"strong","in_org":"",
         "years":[{"year":2019,"reviewed":500},{"year":2026,"reviewed":40}],
         "repos":[{"name":"quill","repo":"quill-db/quill","reviewed":2,"authored":0,"written":100},
                  {"name":"lantern","repo":"lanternhq/lantern","reviewed":1,"authored":0,"picked":true,"why":"the library you use"}]}
        """.utf8))
        XCTAssertEqual(AddGuestSheet.preselect(l.repos), ["lanternhq/lantern"])
        XCTAssertEqual(AddGuestSheet.rangeHint(l.years), nil, "two years aren't enough to say")
        XCTAssertEqual(AddGuestSheet.rangeHint(SampleData.guestLookup.years), "Busiest in 2019; recent ranges read who they are now.")
    }

    /// Try it now picks an open work in a repo the guest fits; the ready
    /// card goes once the profile is opened.
    func testTryWorkAndReady() {
        let s = SampleData.withGuests(SampleData.store(), ready: true)
        XCTAssertEqual(s.tryWork(for: SampleData.miraReady)?.repoNames.first, "billing-service")
        XCTAssertEqual(s.readyGuest()?.login, "mkovacs")
        s.seenReady.insert("mkovacs")
        XCTAssertNil(s.readyGuest())
        XCTAssertEqual(s.suggestedPill, 9)
        XCTAssertEqual(s.catalog.fullName("mkovacs"), "mkovacs (guest)")
    }
}
