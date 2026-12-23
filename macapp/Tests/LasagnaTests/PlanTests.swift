import XCTest
@testable import Lasagna

final class PlanTests: XCTestCase {
    /// The plan dialog as the daemon reads it, and a plan round's chat item,
    /// decode; the card finds the round that waits and approves the way
    /// that keeps edits asked for.
    func testPlanPromptAndRound() throws {
        let p = try JSON.decoder.decode(Prompt.self, from: Data(contentsOf:
            Fixtures.testdata.appendingPathComponent("screens/plan.prompt.json")))
        XCTAssertTrue(p.isPlan)
        XCTAssertEqual(p.approveKey, "2")
        XCTAssertEqual(p.other, "3")

        let ev = """
        {"type":"chat","id":"w-1","items":[{"id":"wf-wr-4","kind":"workflow","at":"2026-12-07T10:00:00Z",
          "workflow":{"id":"wr-4","rule":"wf-plan","rule_name":"Plan review","work":"w-1","trigger":"plan_ready","why":"x","state":"done","created":1,
            "planning":{"mode":"revise","phase":"revised","plan":"1. Retry.","revised":"1. Retry 5 times.","takes":[
              {"login":"dortiz","name":"Dana Ortiz","state":"done","concerns":[{"id":"f1","file":"","say":"Cap it","from":"a1","from_text":"retries need a cap"}],"sent":["f1"]},
              {"login":"pshah","name":"Priya Shah","state":"done","concerns":[]}]}}}]}
        """
        let items = try XCTUnwrap(JSON.decoder.decode(Event.self, from: Data(ev.utf8)).items)
        let run = try XCTUnwrap(StoreState.planRound(in: items))
        XCTAssertEqual(run.planning?.shapedLine, "Shaped by takes from Dana's profile")
        XCTAssertEqual(run.planning?.takes[0].key(run.planning!.takes[0].concerns[0]), "dortiz/f1")
        var done = items[0]
        done.workflow?.planning?.phase = PlanPhase.approved
        XCTAssertNil(StoreState.planRound(in: [done]))
    }

    /// New work's Plan mode is sent with the work.
    func testPlanModeIsSent() throws {
        let req = CreateWork(summary: "x", planMode: true)
        let out = try JSONSerialization.jsonObject(with: JSON.encoder.encode(req)) as? [String: Any]
        XCTAssertEqual(out?["plan_mode"] as? Bool, true)
    }
}
