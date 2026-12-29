import XCTest
@testable import Lasagna

/// The Go tests' fixtures, read in place: the chat items each real
/// (anonymised) transcript reads as, and the prompt each captured screen
/// reads as. The app must decode exactly what the daemon sends.
enum Fixtures {
    static let testdata: URL = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent() // LasagnaTests
        .deletingLastPathComponent() // Tests
        .deletingLastPathComponent() // macapp
        .deletingLastPathComponent() // the repo
        .appendingPathComponent("internal/chat/testdata")

    static func files(_ dir: URL, suffix: String) throws -> [URL] {
        try FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)
            .filter { $0.lastPathComponent.hasSuffix(suffix) }
            .sorted { $0.path < $1.path }
    }
}

final class DecodingTests: XCTestCase {
    func testNativeToolDetailsAndLinks() throws {
        let json = #"{"tool":"WebSearch","summary":"SwiftUI","ok":true,"detail":"Public result","links":["https://example.com/result","https://example.com/result","file:///tmp/test","https://alice:secret@example.com"]}"#
        let call = try JSON.decoder.decode(ChatCall.self, from: Data(json.utf8))
        XCTAssertEqual(call.detail, "Public result")
        XCTAssertEqual(call.webLinks.map(\.absoluteString), ["https://example.com/result"])
    }

    func testNativeBackgroundCommandOutcomes() throws {
        let json = #"{"tool":"Bash","summary":"Exit status unavailable","ok":false,"background":true}"#
        var call = try JSON.decoder.decode(ChatCall.self, from: Data(json.utf8))
        XCTAssertEqual(call.background, true)
        XCTAssertNil(call.exitCode)
        XCTAssertEqual(call.outcome, .exitStatusUnavailable)
        call.running = false
        XCTAssertEqual(call.outcome, .exitStatusUnavailable)
        call.running = true
        XCTAssertEqual(call.outcome, .running)
        call.running = false
        call.exitCode = 1
        XCTAssertEqual(call.outcome, .failed)
        call.exitCode = nil
        call.background = false
        XCTAssertEqual(call.outcome, .failed)

        let success = #"{"tool":"Bash","summary":"printf ready","ok":true,"exit_code":0}"#
        call = try JSON.decoder.decode(ChatCall.self, from: Data(success.utf8))
        XCTAssertNil(call.background)
        XCTAssertEqual(call.exitCode, 0)
        XCTAssertEqual(call.outcome, .succeeded)
    }

    func testNativePromptRepliesUseTheDisplayedTokenAndActions() throws {
        let json = #"{"state":"waiting","kind":"question","body":"Pick one","seen":"screen-1","actions":[{"key":"1","label":"First","selected":true}],"input":"Something else"}"#
        var prompt = try JSON.decoder.decode(NativeInteraction.self, from: Data(json.utf8))
        XCTAssertEqual(prompt.actions?.first?.selected, true)
        XCTAssertEqual(prompt.reply(action: "1"), .init(seen: "screen-1", action: "1"))
        XCTAssertEqual(prompt.reply(action: "text", text: "  An answer  "), .init(seen: "screen-1", action: "text", text: "An answer"))
        XCTAssertNil(prompt.reply(action: "2"))
        XCTAssertNil(prompt.reply(action: "text", text: "   "))
        prompt.seen = nil
        XCTAssertNil(prompt.reply(action: "1"))
    }

    func testChatGoldens() throws {
        let files = try Fixtures.files(Fixtures.testdata, suffix: ".golden.json")
        XCTAssertGreaterThanOrEqual(files.count, 4)
        var kinds = Set<String>()
        for f in files {
            let items = try JSON.decoder.decode([ChatItem].self, from: Data(contentsOf: f))
            XCTAssertFalse(items.isEmpty, f.lastPathComponent)
            for it in items {
                kinds.insert(it.kind)
                XCTAssertFalse(it.id.isEmpty)
                XCTAssertNotNil(it.date, "\(f.lastPathComponent) \(it.id) at \(it.at ?? "")")
            }
        }
        XCTAssertEqual(kinds, [ChatKind.user, ChatKind.assistant, ChatKind.tools, ChatKind.question, ChatKind.note])
    }

    func testToolGroupFields() throws {
        let items = try JSON.decoder.decode([ChatItem].self,
                                            from: Data(contentsOf: Fixtures.testdata.appendingPathComponent("session.golden.json")))
        let group = try XCTUnwrap(items.first { $0.kind == ChatKind.tools && ($0.calls?.count ?? 0) > 1 })
        XCTAssertGreaterThan(group.tookMs ?? 0, 0)
        XCTAssertEqual(group.calls?.first?.tool, "Bash")
        XCTAssertTrue(items.contains { $0.calls?.contains { !$0.ok && $0.running != true } == true }, "a failed call")
        XCTAssertTrue(items.contains { $0.kind == ChatKind.question && $0.answered == false })
        let image = try JSON.decoder.decode([ChatItem].self,
                                            from: Data(contentsOf: Fixtures.testdata.appendingPathComponent("image.golden.json")))
        XCTAssertEqual(image.first?.images, 1)
    }

    func testPromptGoldens() throws {
        let files = try Fixtures.files(Fixtures.testdata.appendingPathComponent("screens"), suffix: ".prompt.json")
        XCTAssertGreaterThanOrEqual(files.count, 10)
        var seen = Set<String>()
        for f in files {
            let p = try JSON.decoder.decode(Prompt.self, from: Data(contentsOf: f))
            let name = f.lastPathComponent
            if name.hasPrefix("idle") || name.hasPrefix("working") || name.hasPrefix("offer") {
                XCTAssertTrue(p.isEmpty, name)
                continue
            }
            XCTAssertFalse(p.isEmpty, name)
            XCTAssertFalse((p.options ?? []).isEmpty, name)
            if let s = p.seen { seen.insert(s) }
        }
        let bash = try JSON.decoder.decode(Prompt.self, from: Data(contentsOf:
            Fixtures.testdata.appendingPathComponent("screens/permission-bash.prompt.json")))
        XCTAssertEqual(bash.kind, PromptKind.permission)
        XCTAssertEqual(bash.tool, "Bash")
        XCTAssertEqual(bash.input, "cksum greet.js")
        XCTAssertEqual(bash.options?.first?.key, "1")
        let multi = try JSON.decoder.decode(Prompt.self, from: Data(contentsOf:
            Fixtures.testdata.appendingPathComponent("screens/q-multi.prompt.json")))
        XCTAssertEqual(multi.multi, true)
        XCTAssertNil(multi.other)
        let one = try JSON.decoder.decode(Prompt.self, from: Data(contentsOf:
            Fixtures.testdata.appendingPathComponent("screens/question-one.prompt.json")))
        XCTAssertEqual(one.multi, false)
        XCTAssertEqual(one.other, "4")
    }

    func testEvents() throws {
        let lines = [
            #"{"type":"snapshot","works":[{"id":"w-1","summary":"a","folder":"/f","session":"w-1","status":"idle","created":1,"tickets":[],"repos":[],"attachments":[],"links":[]}]}"#,
            #"{"type":"status","id":"w-1","status":"needs_input","detail":"asks permission: Bash"}"#,
            #"{"type":"chat","id":"w-1","items":[{"id":"u1","kind":"user","at":"2026-12-01T10:00:00Z","text":"hi"}]}"#,
            #"{"type":"prompt","id":"w-1","prompt":{"kind":"permission","tool":"Bash","input":"ls","prompt":"Do you want to proceed?","options":[{"key":"1","label":"Yes"}],"seen":"abc"}}"#,
            #"{"type":"prompt","id":"w-1"}"#,
            #"{"type":"web","enabled":true,"listening":"x"}"#,
            #"{"type":"updated","work":{"id":"mini:w-2","summary":"b","status":"working","node":"mini","offline":true,"linked_prs":[{"number":3,"url":"u","state":"MERGED"}],"status_detail":"x"}}"#,
        ]
        let evs = try lines.map { try JSON.decoder.decode(Event.self, from: Data($0.utf8)) }
        XCTAssertEqual(evs[0].works?.first?.id, "w-1")
        XCTAssertEqual(evs[2].items?.first?.text, "hi")
        XCTAssertEqual(evs[3].prompt?.seen, "abc")
        XCTAssertNil(evs[4].prompt)
        XCTAssertEqual(evs[6].work?.linkedPrs?.first?.number, 3)
        XCTAssertEqual(evs[6].work?.statusDetail, "x")
        XCTAssertEqual(evs[6].work?.isOffline, true)
    }

    /// An agent's move: its approval names the machine, and the work says
    /// where it goes once the agent's turn ends.
    func testMoveApproval() throws {
        let line = #"{"id":"mini:w-2","summary":"b","status":"needs_input","moving_to":"box","approvals":[{"id":"a-4","work":"mini:w-2","kind":"work_move","summary":"Move this work to box","machine":"box","title":"keep it going"}]}"#
        let w = try JSON.decoder.decode(Work.self, from: Data(line.utf8))
        let a = try XCTUnwrap(w.approvals?.first)
        XCTAssertEqual(w.movingTo, "box")
        XCTAssertEqual(ApprovalText.headline(a) + ": " + ApprovalText.title(a), "mini:w-2 wants to move this task to box: keep it going")
        XCTAssertEqual(ApprovalCard.head(a), "Move this task to box")
    }

    func testEncodesRequests() throws {
        let body = try JSON.encoder.encode(CreateWork(summary: "x", jiraSpace: "B2B", hold: nil, node: "mini"))
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: body) as? [String: Any])
        XCTAssertEqual(obj["jira_space"] as? String, "B2B")
        XCTAssertEqual(obj["node"] as? String, "mini")
        XCTAssertNil(obj["hold"])
    }

    func testNativeModelCurrentLabelAndTerminalFallback() throws {
        let known = #"{"agent_session_id":"conversation","current":"gpt-5.4","choices":[{"id":"gpt-5.4","label":"GPT-5.4"}]}"#
        let models = try JSON.decoder.decode(NativeModels.self, from: Data(known.utf8))
        XCTAssertEqual(models.agentSessionId, "conversation")
        XCTAssertEqual(models.current, "gpt-5.4")
        XCTAssertEqual(models.currentLabel, "GPT-5.4")
        XCTAssertNil(models.terminal)

        let fallback = #"{"agent_session_id":"","current":"custom-model","choices":[],"terminal":true}"#
        let unsupported = try JSON.decoder.decode(NativeModels.self, from: Data(fallback.utf8))
        XCTAssertEqual(unsupported.agentSessionId, "")
        XCTAssertEqual(unsupported.currentLabel, "custom-model")
        XCTAssertEqual(unsupported.terminal, true)
    }

    func testNativeModelSelectionIncludesBlankSession() throws {
        let selection = NativeModels.Selection(agentSessionId: "", model: "gpt-5.4")
        let wire = try XCTUnwrap(JSONSerialization.jsonObject(with: JSON.encoder.encode(selection)) as? [String: String])
        XCTAssertEqual(wire, ["agent_session_id": "", "model": "gpt-5.4"])
    }

    func testConfig() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        var c = DaemonConfig.load(env: ["LASAGNA_HOME": dir.path, "LASAGNA_ADDR": "127.0.0.1:9999"])
        XCTAssertEqual(c.addr, "127.0.0.1:9999")
        XCTAssertEqual(c.token, "")
        // An address the URLs can't be built on falls back to the default.
        c = DaemonConfig.load(env: ["LASAGNA_HOME": dir.path, "LASAGNA_ADDR": "not a host/x"])
        XCTAssertEqual(c.addr, "127.0.0.1:7433")
        try "127.0.0.1:7500\n".write(to: dir.appendingPathComponent("addr"), atomically: true, encoding: .utf8)
        try "secret\n".write(to: dir.appendingPathComponent("token"), atomically: true, encoding: .utf8)
        try "B2B\n".write(to: dir.appendingPathComponent("last-jira-space"), atomically: true, encoding: .utf8)
        c = DaemonConfig.load(env: ["LASAGNA_HOME": dir.path])
        XCTAssertEqual(c.addr, "127.0.0.1:7500")
        XCTAssertEqual(c.token, "secret")
        XCTAssertEqual(c.lastJiraSpace, "B2B")
        XCTAssertEqual(DaemonClient.escape("mini:w-1"), "mini:w-1")
        XCTAssertEqual(DaemonClient(config: c).request("GET", "/works/mini:w-1/chat").url?.absoluteString,
                       "http://127.0.0.1:7500/works/mini:w-1/chat")
    }

    func testBoxLog() throws {
        let json = #"{"command":"./gradlew test","started":1767000000,"running":true,"text":"> Task :test\n3 tests completed"}"#
        let log = try JSON.decoder.decode(BoxLog.self, from: Data(json.utf8))
        XCTAssertEqual(log.command, "./gradlew test")
        XCTAssertEqual(log.running, true)
        XCTAssertNil(log.exit)
    }
}
