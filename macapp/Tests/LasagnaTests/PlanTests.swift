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

    /// A plan Lasagna holds shows its card with no dialog on screen, at its
    /// latest version, offering only the concerns not sent yet; Start and
    /// feedback go to the daemon as plan actions.
    func testHeldPlanCard() throws {
        let ev = """
        {"type":"chat","id":"w-1","items":[{"id":"wf-wr-5","kind":"workflow","at":"2026-12-07T10:00:00Z",
          "workflow":{"id":"wr-5","rule":"","rule_name":"","work":"w-1","trigger":"plan_ready","why":"x","state":"done","created":1,
            "planning":{"mode":"show","phase":"revised","plan":"1. Retry.","revised":"1. Retry 5 times.","held":true,"version":2,"takes":[
              {"login":"dortiz","name":"Dana Ortiz","state":"done","concerns":[{"id":"f1","file":"","say":"Cap it","from":"a1","from_text":"retries need a cap"},
                {"id":"f2","file":"","say":"Test giving up","from":"a2","from_text":"failure-path tests"}],"sent":["f1"]}]}}}]}
        """
        let items = try XCTUnwrap(JSON.decoder.decode(Event.self, from: Data(ev.utf8)).items)
        let run = try XCTUnwrap(StoreState.planCardRound(in: items))
        let p = try XCTUnwrap(run.planning)
        XCTAssertTrue(p.isHeld)
        XCTAssertEqual(p.version, 2)
        XCTAssertEqual(p.latest, "1. Retry 5 times.")
        XCTAssertEqual(p.unsent, ["dortiz/f2"])

        var started = items[0]
        started.workflow?.planning?.held = false
        started.workflow?.planning?.phase = PlanPhase.approved
        XCTAssertNil(StoreState.planCardRound(in: [started]))
        var after = items[0]
        after.workflow?.planning?.held = false
        after.workflow?.planning?.phase = PlanPhase.after
        XCTAssertNotNil(StoreState.planCardRound(in: [after]))

        let a = PlanAction(seen: nil, action: PlanAction.feedback, run: "wr-5", concerns: ["dortiz/f2"], text: "Use the job queue")
        let out = try JSONSerialization.jsonObject(with: JSON.encoder.encode(a)) as? [String: Any]
        XCTAssertEqual(out?["action"] as? String, "feedback")
        XCTAssertEqual(out?["text"] as? String, "Use the job queue")
    }

    /// New work's Plan mode follows the last choice for the repo the
    /// summary names, else the last choice anywhere, and is sent.
    func testPlanModeRememberedPerRepo() throws {
        let d = try XCTUnwrap(UserDefaults(suiteName: "plan-mode-test"))
        d.removePersistentDomain(forName: "plan-mode-test")
        let m = PlanModeMemory(defaults: d)
        let repos = ["billing-service", "api"]
        let billing = PlanModeMemory.repo(in: "Retry failed invoice webhooks in billing-service", repos: repos)
        XCTAssertEqual(billing, "billing-service")
        XCTAssertFalse(m.on(for: billing))
        m.set(true, for: billing)
        m.set(false, for: "api")
        XCTAssertTrue(m.on(for: billing))
        XCTAssertFalse(m.on(for: PlanModeMemory.repo(in: "Rate limit the API export", repos: repos)))
        XCTAssertFalse(m.on(for: nil))

        let req = CreateWork(summary: "x", planMode: true)
        let out = try JSONSerialization.jsonObject(with: JSON.encoder.encode(req)) as? [String: Any]
        XCTAssertEqual(out?["plan_mode"] as? Bool, true)
    }
}
