import XCTest
@testable import Lasagna

final class HelpersTests: XCTestCase {
    /// A command Lasagna sent to the build box shows as the command Claude
    /// wrote; others show as they are.
    func testBoxCommand() {
        XCTAssertEqual(BoxCommand.inner("lasagna box exec --work w-1 -- 'pnpm test -- --grep '\\''login'\\'''"), "pnpm test -- --grep 'login'")
        XCTAssertEqual(BoxCommand.inner("lasagna box exec --work w-1 -- './gradlew test'"), "./gradlew test")
        XCTAssertNil(BoxCommand.inner("npm test"))
    }

    /// The model chip offers Claude Code's aliases (Fable among them), then
    /// the models the user's settings name, then the one the agent is on,
    /// each once.
    func testModelChoices() {
        let settings = ClaudeModels.parse(Data(#"{"model":"claude-opus-5-5[1m]","availableModels":["sonnet","claude-fable-5-2"]}"#.utf8))
        XCTAssertEqual(settings, ClaudeModels(model: "claude-opus-5-5[1m]", available: ["sonnet", "claude-fable-5-2"]))
        let choices = ModelName.choices(current: "claude-haiku-5-5", settings: settings)
        XCTAssertEqual(choices.map(\.id), ["fable", "opus", "sonnet", "haiku", "default",
                                           "claude-opus-5-5[1m]", "claude-fable-5-2", "claude-haiku-5-5"])
        XCTAssertEqual(choices[6].label, "Fable 5.2")
        XCTAssertTrue(ModelName.isCurrent(choices[3], current: "claude-haiku-5-5"))
        XCTAssertTrue(ModelName.isCurrent(choices[7], current: "claude-haiku-5-5"))
        XCTAssertFalse(ModelName.isCurrent(choices[1], current: "claude-haiku-5-5"))
        XCTAssertEqual(ClaudeModels.parse(Data("not json".utf8)), ClaudeModels())
    }

    /// GET /helpers decodes, and switching one helper off keeps the rest;
    /// all of them on again is an empty list.
    func testHelpersAndAllowed() throws {
        let json = #"{"tools":[{"name":"brigade","title":"brigade","installed":true,"path":"/x/brigade"},{"name":"codex","title":"Codex CLI","installed":true,"logged_in":false},{"name":"agy","title":"Antigravity CLI","installed":false}],"roster":[{"name":"sol","best_for":"everyday work","harness":"codex","product":"Codex","model":"gpt-6.2-sol","free":true,"state":"free"},{"name":"neon","free":false,"state":"full"}],"enabled":true,"allowed":[],"ready":true}"#
        let h = try JSON.decoder.decode(Helpers.self, from: Data(json.utf8))
        XCTAssertEqual(h.roster.map(\.name), ["sol", "neon"])
        XCTAssertEqual(h.roster[0].bestFor, "everyday work")
        XCTAssertEqual(HelperSetup.state(h.tool("codex")!), "Not signed in")
        // A login Lasagna can't check is never a green check.
        let agy = HelperTool(name: "agy", title: "Antigravity CLI", installed: true)
        XCTAssertEqual(HelperSetup.state(agy), "Installed, sign-in not checked")
        XCTAssertFalse(HelperSetup.ok(agy))
        XCTAssertFalse(HelperSetup.warn(agy))
        XCTAssertEqual(HelperSetup.todo(agy).map(\.command), ["agy login"])
        // An old brigade asks to be updated.
        let old = HelperTool(name: "brigade", title: "brigade", installed: true, version: "0.15.0", outdated: true)
        XCTAssertFalse(HelperSetup.ok(old))
        XCTAssertEqual(HelperSetup.todo(old).first?.label, "Install")
        XCTAssertFalse(HelperSetup.ok(h.tool("agy")!))
        XCTAssertTrue(ModelsSettings.allowed("neon", h.allowed))
        let off = ModelsSettings.toggle("neon", false, h)
        XCTAssertEqual(off, ["sol"])
        var only = h
        only.allowed = off
        XCTAssertFalse(ModelsSettings.allowed("neon", only.allowed))
        XCTAssertEqual(ModelsSettings.toggle("neon", true, only), [])
        XCTAssertEqual(HelperRunGroup.harness("agy"), "Antigravity")
        XCTAssertEqual(ToolName.pretty("mcp__brigade__run"), "brigade run")
        XCTAssertEqual(ToolName.pretty("Bash"), "Bash")
        XCTAssertEqual(ToolName.state("unset_var"), "Needs setup")
    }
}

final class HelperStatusTests: XCTestCase {
    func testLabels() {
        func agent(_ status: String?, _ detail: String? = nil, free: Bool = true, cost: Double? = nil) -> HelperAgent {
            HelperAgent(name: "x", free: free, costPerTask: cost, status: status, detail: detail)
        }
        XCTAssertEqual(HelperStatus.label(agent("ready")), "Ready")
        XCTAssertEqual(HelperStatus.label(agent("ready", "2 running")), "Ready · 2 running")
        XCTAssertEqual(HelperStatus.label(agent("not_installed")), "Not installed")
        XCTAssertEqual(HelperStatus.label(agent("not_signed_in")), "Not signed in")
        XCTAssertEqual(HelperStatus.label(agent("limited", "until 15:00")), "Limited · until 15:00")
        XCTAssertEqual(HelperStatus.cost(agent("ready", cost: 1.01)), "$1.01/task")
        XCTAssertEqual(HelperStatus.cost(agent("ready")), "–")
    }
}

final class ProvidersTests: XCTestCase {
    /// The roster groups by harness: the three known providers always show
    /// (a missing CLI's setup must be reachable), an unknown harness groups
    /// under its product name, and the counts say how many are on.
    func testGroupsAndCounts() {
        let roster = [
            HelperAgent(name: "opus", harness: "claude", free: true),
            HelperAgent(name: "sol", harness: "codex", free: true),
            HelperAgent(name: "terra", harness: "codex", free: true),
            HelperAgent(name: "qwen", harness: "hfrouter", product: "Hugging Face", free: true),
        ]
        let tools = [HelperTool(name: "brigade", title: "brigade", installed: true),
                     HelperTool(name: "codex", title: "Codex CLI", installed: true, loggedIn: true),
                     HelperTool(name: "agy", title: "Antigravity CLI", installed: false)]
        let h = Helpers(tools: tools, roster: roster, enabled: true, allowed: ["opus", "sol", "qwen"], ready: true)
        let groups = Providers.groups(h)
        XCTAssertEqual(groups.map(\.id), ["claude", "codex", "agy", "hfrouter"])
        XCTAssertEqual(groups.last?.title, "Hugging Face")
        XCTAssertEqual(groups.map { $0.models.count }, [1, 2, 0, 1])
        XCTAssertEqual(Providers.onCount(groups[1], h.allowed), "1/2 on")
        XCTAssertEqual(Providers.onCount(groups[0], []), "1/1 on")
        XCTAssertNil(Providers.onCount(groups[2], h.allowed))
        XCTAssertEqual(Providers.dot(groups[1], h), .ok)
        XCTAssertEqual(Providers.dot(groups[2], h), .warn)
        XCTAssertEqual(Providers.selection(stored: "", groups: groups, h), "agy")
        XCTAssertEqual(Providers.selection(stored: "codex", groups: groups, h), "codex")
        XCTAssertEqual(Providers.selection(stored: "gone", groups: groups, h), "agy")
    }
}

final class BrigadeUpdateTests: XCTestCase {
    /// The brigade row: nothing extra with no release known, "up to date",
    /// a newer release with its notes (brigade's own "Version" line left
    /// out), then the Update button's progress, result or failure.
    func testStates() {
        var t = SampleData.oldBrigade
        guard case let .available(latest, installed, notes, auto, command) = BrigadeUpdates.state(t, .idle) else {
            return XCTFail("not available: \(BrigadeUpdates.state(t, .idle))")
        }
        XCTAssertEqual([latest, installed, command], ["0.20.0", "0.18.0", "mise use -g github:sddamico/brigade@0.20.0"])
        XCTAssertTrue(auto)
        XCTAssertEqual(notes, [BrigadeUpdates.Note(version: "0.20.0", lines: ["Split the orchestrate skill out of the brigade skill"]),
                               BrigadeUpdates.Note(version: "0.19.1", lines: ["Move astra to a newer model"])])
        XCTAssertEqual(BrigadeUpdates.versionSummary(t), "0.18.0 → 0.20.0")
        XCTAssertEqual(BrigadeUpdates.state(t, .updating), .updating("0.20.0"))
        XCTAssertEqual(BrigadeUpdates.state(t, .updated("0.20.0")), .updated("0.20.0"))
        XCTAssertEqual(BrigadeUpdates.state(t, .failed(error: "e", output: "o", command: "c")), .failed(error: "e", output: "o", command: "c"))
        t.latest?.newer = false
        XCTAssertEqual(BrigadeUpdates.state(t, .idle), .upToDate("0.20.0"))
        t.latest = nil
        XCTAssertEqual(BrigadeUpdates.state(t, .idle), .none)
    }
}
