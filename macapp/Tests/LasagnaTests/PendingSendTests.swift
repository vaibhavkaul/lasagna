import AppKit
import XCTest
@testable import Lasagna

/// Answers every request with `status`, so a store can send without a
/// daemon.
private final class StubDaemon: URLProtocol {
    nonisolated(unsafe) static var status = 204
    nonisolated(unsafe) static var onSend: ((URLRequest) -> Void)?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    static func body(_ request: URLRequest) -> Data {
        if let data = request.httpBody { return data }
        guard let stream = request.httpBodyStream else { return Data() }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 1024)
        while stream.hasBytesAvailable {
            let count = stream.read(&buffer, maxLength: buffer.count)
            guard count > 0 else { break }
            data.append(contentsOf: buffer.prefix(count))
        }
        return data
    }

    override func startLoading() {
        if request.url?.path.hasSuffix("/send") == true { Self.onSend?(request) }
        let code = Self.status
        let resp = HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        if code >= 300 { client?.urlProtocol(self, didLoad: Data("this work has no running agent".utf8)) }
        client?.urlProtocolDidFinishLoading(self)
    }
    override func stopLoading() {}
}

@MainActor
final class PendingSendTests: XCTestCase {
    func store(status: Int, work: Work = Work(id: "a", summary: "Retry invoice exports", status: Status.idle)) -> AppStore {
        _ = NSApplication.shared
        StubDaemon.status = status
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubDaemon.self]
        let s = AppStore(client: DaemonClient(
            config: DaemonConfig(home: FileManager.default.temporaryDirectory.appendingPathComponent("lasagna-pending"),
                                 addr: "127.0.0.1:9", token: "sample"),
            session: URLSession(configuration: config)))
        s.receive(Event(type: .snapshot, works: [work]))
        s.mutate { $0.chats[work.id] = ChatThread(loaded: true, nativeSource: work.nativeChatSource) }
        return s
    }

    func wait(_ what: String, _ ok: () -> Bool) {
        let deadline = Date().addingTimeInterval(3)
        while !ok(), Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        XCTAssertTrue(ok(), what)
    }

    /// A sent message shows at once, pending; the transcript's item for it
    /// takes its place, so it shows once.
    func testPendingReplacedByTranscript() {
        let s = store(status: 204)
        s.send("Retry the export  twice\n", to: "a")
        XCTAssertEqual(s.slot("a").outbox.map(\.text), ["Retry the export  twice\n"], "shown on Enter")
        wait("delivered") { s.slot("a").outbox.first?.delivered == true }

        // The agent's reply doesn't settle it; its own item does, even with
        // the transcript's spacing.
        s.receive(Event(type: .chat, id: "a", items: [ChatItem(id: "r1", kind: ChatKind.assistant, markdown: "On it.")]))
        XCTAssertEqual(s.slot("a").outbox.count, 1)
        s.receive(Event(type: .chat, id: "a", items: [ChatItem(id: "u1", kind: ChatKind.user, text: "Retry the export twice")]))
        XCTAssertTrue(s.slot("a").outbox.isEmpty)
        XCTAssertEqual(s.thread("a").items.filter { $0.kind == ChatKind.user }.map(\.id), ["u1"])
    }

    /// A send that fails says so on the bubble; retry sends it again, and
    /// discard drops it.
    func testFailedSendOffersRetry() {
        let s = store(status: 409)
        s.send("Run the billing tests", to: "a")
        wait("failed") { s.slot("a").outbox.first?.error != nil }
        XCTAssertEqual(s.slot("a").outbox.first?.error, "this work has no running agent")

        StubDaemon.status = 204
        let m = s.slot("a").outbox[0].id
        s.retrySend(m, to: "a")
        XCTAssertNil(s.slot("a").outbox.first?.error)
        wait("delivered on retry") { s.slot("a").outbox.first?.delivered == true }
        XCTAssertEqual(s.slot("a").outbox.count, 1)

        StubDaemon.status = 409
        s.send("Then deploy", to: "a")
        wait("second failed") { s.slot("a").outbox.last?.error != nil }
        s.discardSend(s.slot("a").outbox[1].id, to: "a")
        XCTAssertEqual(s.slot("a").outbox.map(\.text), ["Run the billing tests"])
    }

    func testNativeSendPreservesFailedDraftUntilExplicitSuccessfulSend() throws {
        let work = Work(id: "native", summary: "Native draft", status: Status.running, agent: "muse",
                        agentSessionId: "session-1", nativeChat: true)
        let s = store(status: 409, work: work)
        let suite = "lasagna-native-send-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        s.drafts = Drafts(defaults: defaults)
        defer {
            defaults.removePersistentDomain(forName: suite)
            StubDaemon.onSend = nil
        }
        StubDaemon.onSend = { request in
            let data = StubDaemon.body(request)
            let body = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
            XCTAssertEqual(body?["native_chat"] as? Bool, true)
            XCTAssertEqual(body?["enter"] as? Bool, true)
            XCTAssertEqual(body?["agent_session_id"] as? String, "session-1")
            XCTAssertNil(body?["deliver"])
            XCTAssertEqual(body?["text"] as? String, "Run the test")
        }

        let draft = " Run the test\n"
        s.sendNative(draft, to: work)
        XCTAssertEqual(s.slot(work.id).outbox.map(\.text), ["Run the test"])
        wait("native draft send failed") { s.slot(work.id).nativeSend == .failed("this work has no running agent") }
        XCTAssertTrue(s.slot(work.id).outbox.isEmpty)
        XCTAssertEqual(s.drafts.text(work.id), draft)

        StubDaemon.status = 204
        s.sendNative(draft, to: work)
        wait("native draft sent") { s.slot(work.id).nativeSend == .sent(draft: draft) }
        XCTAssertEqual(s.drafts.text(work.id), "")
        XCTAssertEqual(s.slot(work.id).outbox.first?.delivered, true)
        s.receive(Event(type: .chat, id: work.id, items: [
            ChatItem(id: "session-1:4:0", kind: ChatKind.user, text: "Run the  test")
        ]))
        XCTAssertTrue(s.slot(work.id).outbox.isEmpty)
    }

    func testNativeEchoBeforeAcknowledgementAndReplay() throws {
        var work = Work(id: "echo", summary: "Native echo", status: Status.running, agent: "codex",
                        agentSessionId: "first", nativeChat: true)
        let s = store(status: 204, work: work)
        let suite = "lasagna-echo-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        s.drafts = Drafts(defaults: defaults)
        defer { defaults.removePersistentDomain(forName: suite) }
        let slot = s.slot(work.id)
        func echo(_ id: String) {
            s.receive(Event(type: .chat, id: work.id, items: [ChatItem(id: id, kind: ChatKind.user, text: "Again")]))
        }
        echo("first:1:0")
        s.sendNative("Again", to: work)
        s.sendNative("Again", to: work)
        XCTAssertEqual(slot.outbox.count, 1)
        echo("first:1:0")
        echo("other:2:0")
        XCTAssertEqual(slot.outbox.count, 1)
        echo("first:2:0")
        XCTAssertTrue(slot.outbox.isEmpty)
        wait("acknowledgement after echo") { slot.nativeSend == .sent(draft: "Again") }
        XCTAssertTrue(slot.outbox.isEmpty)
        s.sendNative("Again", to: work)
        wait("second acknowledgement") { slot.outbox.first?.delivered == true }
        echo("first:2:0")
        XCTAssertEqual(slot.outbox.count, 1)
        work.agentSessionId = "second"
        s.receive(Event(type: .updated, work: work))
        XCTAssertTrue(slot.outbox.isEmpty)
        XCTAssertNil(slot.nativeSend)
    }

    func testUnlinkedCodexConversationPreservesFirstSendWithoutWorkingLine() {
        var work = Work(id: "unlinked", summary: "First Codex conversation", status: Status.running,
                        agent: "codex", activity: "active", nativeChat: true)
        let s = store(status: 204, work: work)
        let slot = s.slot(work.id)
        slot.enqueueNative(OutgoingMessage(text: "Run the test"))

        XCTAssertTrue(work.isWaitingForCodexConversation)
        XCTAssertTrue(slot.nativeChatReady)
        XCTAssertFalse(slot.thread.showsWorking(for: work))

        work.agentSessionId = "first"
        s.receive(Event(type: .updated, work: work))
        XCTAssertFalse(work.isWaitingForCodexConversation)
        XCTAssertFalse(slot.thread.loaded)
        XCTAssertEqual(slot.outbox.map(\.text), ["Run the test"])

        s.mutate { $0.chats[work.id] = ChatThread(loaded: true, nativeSource: work.nativeChatSource) }
        XCTAssertTrue(slot.thread.showsWorking(for: work))
    }

    func testNativeWorkingLineFollowsSessionIncludingEmptyUpdates() throws {
        let work = Work(id: "native", summary: "Activity", status: Status.running, agent: "codex",
                        agentSessionId: "current", activity: "quiet", nativeChat: true)
        let s = store(status: 204, work: work)
        let slot = s.slot(work.id)
        func turn(_ session: String, _ working: Bool) throws {
            let json = #"{"type":"chat","id":"native","native_turn":{"session":"\#(session)","working":\#(working)}}"#
            s.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        }
        XCTAssertFalse(slot.thread.showsWorking(for: work))
        try turn("current", true)
        s.receive(Event(type: .chat, id: work.id, items: [ChatItem(id: "current:2:0", kind: ChatKind.assistant, markdown: "Checking…")]))
        try turn("previous", false)
        XCTAssertTrue(slot.thread.showsWorking(for: work))
        try turn("current", false)
        var active = work
        active.activity = "active"
        XCTAssertFalse(slot.thread.showsWorking(for: active))
        XCTAssertEqual(slot.thread.items.count, 1)
    }
}
