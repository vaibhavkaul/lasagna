import XCTest
@testable import Lasagna

@MainActor
final class AgentSelectionTests: XCTestCase {
    func testMachineChangeClearsOverrideAndUsesTargetDefault() throws {
        let draft = NewWorkDraft()
        draft.agentList = try list(defaultAgent: "claude", installed: ["claude", "codex"])
        draft.agent = "codex"
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.agent, "codex")

        draft.node = "builder"
        XCTAssertNil(draft.agent)
        XCTAssertNil(draft.agentList)
        draft.agentList = try list(defaultAgent: "muse", installed: ["muse"])
        let request = draft.request(buildBoxes: []).createWork
        XCTAssertEqual(request.node, "builder")
        XCTAssertEqual(request.agent, "muse")
        XCTAssertTrue(draft.canCreate)

        draft.agentList = try list(defaultAgent: "muse", installed: ["agy"])
        XCTAssertFalse(draft.canCreate)
        draft.agent = "agy"
        XCTAssertTrue(draft.canCreate)
    }

    func testAgentPillsFollowTheSameSelectionAsTheMenu() throws {
        let draft = NewWorkDraft()
        let choices = try list(defaultAgent: "codex", installed: ["codex", "muse", "agy"])
        draft.agentList = choices
        XCTAssertEqual(choices.installed.map(\.shortName), ["Codex", "Muse", "AGY"])
        XCTAssertEqual(draft.selectedAgentID, "codex")
        draft.agent = choices.installed.last?.id
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.agent, "agy")
        draft.agent = nil
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.agent, "codex")
        XCTAssertFalse(draft.hasClaudeControls)
    }

    func testTerminalAgentOmitsClaudeLaunchOptions() throws {
        let draft = NewWorkDraft()
        draft.agentList = try list(defaultAgent: "codex", installed: ["codex", "claude"])
        draft.space = "WEB"
        draft.pair = "dortiz"
        draft.planMode = true
        draft.images = [("screenshot.png", Data([1]))]
        let body = draft.request(buildBoxes: [], forcePlan: true).createWork
        XCTAssertEqual(body.agent, "codex")
        XCTAssertEqual(body.hold, true)
        XCTAssertNil(body.planMode)
        XCTAssertNil(body.pair)
        XCTAssertNil(body.jiraSpace)
        XCTAssertNil(body.helpers)
        XCTAssertNil(body.buildBox)
        let payload = try XCTUnwrap(JSONSerialization.jsonObject(with: JSON.encoder.encode(body)) as? [String: Any])
        XCTAssertEqual(payload["agent"] as? String, "codex")

        draft.agent = "claude"
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.planMode, true)
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.pair, "dortiz")
        XCTAssertEqual(draft.request(buildBoxes: []).createWork.jiraSpace, "WEB")
    }

    func testLegacyClaudeAndTerminalActivity() throws {
        let legacy = try JSON.decoder.decode(Work.self, from: Data(
            #"{"id":"old","summary":"Legacy work","status":"working"}"#.utf8))
        XCTAssertEqual(legacy.agentID, "claude")
        XCTAssertFalse(legacy.showsTerminal(requested: false))
        XCTAssertTrue(legacy.showsTerminal(requested: true))

        var codex = try JSON.decoder.decode(Work.self, from: Data(
            #"{"id":"new","summary":"Native work","status":"running","agent":"codex","activity":"quiet"}"#.utf8))
        XCTAssertEqual(codex.agentID, "codex")
        XCTAssertTrue(codex.showsTerminal(requested: false))
        XCTAssertFalse(codex.hasClaudeControls)
        XCTAssertEqual(codex.activityLabel, "Quiet")
        codex.status = Status.queued
        XCTAssertNil(codex.activityLabel)
        codex.status = Status.completed
        XCTAssertNil(codex.activityLabel)
        codex.status = Status.ended
        XCTAssertEqual(codex.activityLabel, "Ended")
    }

    private func list(defaultAgent: String, installed: Set<String>) throws -> AgentList {
        let agents = ["claude", "codex", "muse", "agy"].map { id in
            [
                "id": id, "name": AgentChoice.name(for: id), "installed": installed.contains(id),
                "sign_in": "unknown", "chat": id == "claude",
            ] as [String: Any]
        }
        let data = try JSONSerialization.data(withJSONObject: ["default": defaultAgent, "agents": agents])
        return try JSON.decoder.decode(AgentList.self, from: data)
    }
}
