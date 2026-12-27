import XCTest
@testable import Lasagna

@MainActor
final class AgentSelectionTests: XCTestCase {
    func testSignInGuidanceOnlyForInstalledSignedOutAgents() {
        var agent = AgentChoice(id: "muse", name: "Muse", installed: true, signIn: "signed_in", chat: true)
        XCTAssertNil(agent.guidance(on: "this Mac"))
        agent.signIn = "unknown"
        XCTAssertNil(agent.guidance(on: "this Mac"))
        agent.signIn = "signed_out"
        XCTAssertEqual(agent.guidance(on: "this Mac"), "Run muse in a terminal on this Mac to sign in, then refresh.")
        agent.installed = false
        XCTAssertEqual(agent.guidance(on: "this Mac"), "Install Muse on this Mac, then refresh.")
    }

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

    func testNativeChatUsesDaemonCapabilityAndRunningWork() throws {
        for agent in ["codex", "muse", "agy"] {
            let wire = #"{"id":"new","summary":"Native work","status":"running","agent":"\#(agent)","native_chat":true}"#
            var work = try JSON.decoder.decode(Work.self, from: Data(wire.utf8))
            XCTAssertEqual(work.supportsChat, agent != "agy")
            XCTAssertEqual(work.showsTerminal(requested: false), agent == "agy")
            XCTAssertTrue(work.showsTerminal(requested: true))
            XCTAssertFalse(work.hasClaudeControls)
            XCTAssertNil(work.nativeChatSource?.session)

            for status in [Status.queued, Status.ended, Status.completed] {
                work.status = status
                XCTAssertTrue(work.showsTerminal(requested: false))
            }
        }
    }

    func testTerminalChoiceIsIndependentForEachNativeWork() {
        let pane = WorkPane(modes: WorkDisplayModes())
        let codex = Work(id: "codex", summary: "Codex work", status: Status.running, agent: "codex", nativeChat: true)
        let muse = Work(id: "muse", summary: "Muse work", status: Status.running, agent: "muse", nativeChat: true)
        let claude = Work(id: "claude", summary: "Claude work", status: Status.idle)

        pane.setTerminal(true, for: claude)
        XCTAssertFalse(pane.showsTerminal(for: codex))
        pane.setTerminal(true, for: codex)
        XCTAssertTrue(pane.showsTerminal(for: codex))
        XCTAssertFalse(pane.showsTerminal(for: muse))
        pane.setTerminal(false, for: codex)
        XCTAssertFalse(pane.showsTerminal(for: codex))
        XCTAssertTrue(pane.showsTerminal(for: claude))
    }

    func testNewWorksDefaultToTerminalAndChatChoiceFollowsWork() {
        let modes = WorkDisplayModes()
        let main = WorkPane(modes: modes)
        let popout = WorkPane(popout: "remote", modes: modes)
        let existing = Work(id: "existing", summary: "Existing", status: Status.idle)
        let local = Work(id: "local", summary: "Local", status: Status.idle)
        let remote = Work(id: "remote", summary: "Remote", status: Status.running,
                          node: "builder", agent: "codex", nativeChat: true)
        XCTAssertFalse(main.showsTerminal(for: existing))

        modes.begin(local.id)
        modes.begin(remote.id)
        XCTAssertTrue(main.showsTerminal(for: local))
        XCTAssertTrue(popout.showsTerminal(for: remote))
        popout.setTerminal(false, for: remote)
        modes.begin(remote.id) // A late create response must not override the choice.
        XCTAssertFalse(main.showsTerminal(for: remote))
        XCTAssertTrue(main.showsTerminal(for: local))
        XCTAssertFalse(main.showsTerminal(for: existing))
        main.setTerminal(true, for: remote)
        XCTAssertTrue(popout.showsTerminal(for: remote))
    }

    func testTerminalChoicePersistsAndUnsupportedChatStillUsesTerminal() throws {
        let suite = "LasagnaTests.displayModes.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let modes = WorkDisplayModes(defaults: defaults)
        modes.begin("work")
        modes.set(false, for: "work")
        let restored = WorkDisplayModes(defaults: defaults)
        XCTAssertEqual(restored.terminal(for: "work"), false)
        let pane = WorkPane(modes: restored)
        let terminalOnly = Work(id: "work", summary: "Terminal only", status: Status.running, agent: "agy")
        XCTAssertTrue(pane.showsTerminal(for: terminalOnly))
        restored.remove("work")
        XCTAssertNil(WorkDisplayModes(defaults: defaults).terminal(for: "work"))
    }

    func testAntigravityPickerNamesItExperimentalAndTerminalOnly() {
        for name in ["Antigravity", "Antigravity (Experimental)"] {
            let agent = AgentChoice(id: "agy", name: name, installed: true, signIn: "unknown", chat: false)
            XCTAssertTrue(agent.isExperimental)
            XCTAssertEqual(agent.settingsName, "Antigravity")
            XCTAssertEqual(agent.pickerName, "Antigravity (experimental, Terminal only)")
        }
        XCTAssertEqual(AgentChoice.pickerName(for: "agy"), "Antigravity (experimental, Terminal only)")
        XCTAssertEqual(AgentChoice.pickerName(for: "codex"), "Codex")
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
