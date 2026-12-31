import AppKit
import XCTest
@testable import Lasagna

/// Answers every request with `status`, so a store can send without a
/// daemon.
private final class StubDaemon: URLProtocol {
    nonisolated(unsafe) static var status = 204
    nonisolated(unsafe) static var onSend: ((URLRequest) -> Void)?
    nonisolated(unsafe) static var sendBody: String?
    nonisolated(unsafe) static var commandsBody: String?
    nonisolated(unsafe) static var onOutbox: ((URLRequest) -> (Int, String))?
    nonisolated(unsafe) static var onInteraction: ((URLRequest) -> (Int, String))?
    nonisolated(unsafe) static var onArtifact: ((URLRequest) -> (Int, String, String))?

    /// Checks on Verify, answered when the test says.
    nonisolated(unsafe) static var onCheck: ((URLRequest, @escaping (Int, String) -> Void) -> Void)?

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
        if request.url?.pathComponents.contains("trial") == true, let check = Self.onCheck {
            nonisolated(unsafe) let me = self
            check(request) { status, body in
                me.client?.urlProtocol(me, didReceive: HTTPURLResponse(url: me.request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!, cacheStoragePolicy: .notAllowed)
                me.client?.urlProtocol(me, didLoad: Data(body.utf8))
                me.client?.urlProtocolDidFinishLoading(me)
            }
            return
        }
        let response: (Int, String?)
        var headers: [String: String]?
        if request.url?.pathComponents.contains("outbox") == true, let outbox = Self.onOutbox {
            response = outbox(request)
        } else if request.url?.path.hasSuffix("/interaction") == true, let interaction = Self.onInteraction {
            response = interaction(request)
        } else if request.url?.path.hasSuffix("/commands") == true, let commands = Self.commandsBody {
            response = (200, commands)
        } else if request.url?.pathComponents.contains(where: { ["artifacts", "attachments"].contains($0) }) == true, let artifact = Self.onArtifact {
            let (status, body, mime) = artifact(request)
            response = (status, body)
            headers = ["Content-Type": mime]
        } else {
            if request.url?.path.hasSuffix("/send") == true { Self.onSend?(request) }
            let status = Self.status
            response = (status, Self.sendBody ?? (status >= 300 ? "this task has no running agent" : nil))
        }
        let (code, body) = response
        let resp = HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: nil, headerFields: headers)!
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        if let body { client?.urlProtocol(self, didLoad: Data(body.utf8)) }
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

    /// Renaming an agent shows what the daemon answered, or says why not.
    func testRenameAgent() async throws {
        defer { StubDaemon.sendBody = nil }
        var w = Work(id: "a", summary: "Retry invoice exports", status: Status.idle); w.agentName = "Maya"
        let s = store(status: 409, work: w)
        StubDaemon.sendBody = "Omar is already in this project"
        do { try await s.renameAgent("a", "Omar"); XCTFail("the name is taken") } catch { XCTAssertEqual(error.localizedDescription, "Omar is already in this project") }
        XCTAssertEqual(s.work("a")?.agentName, "Maya")

        StubDaemon.status = 200
        StubDaemon.sendBody = #"{"id":"a","summary":"Retry invoice exports","status":"idle","agent_name":"Noor"}"#
        try await s.renameAgent("a", "Noor")
        XCTAssertEqual(s.work("a")?.agentName, "Noor")
    }

    /// A completed work leaves the list before the daemon answers, and what
    /// the daemon says of it meanwhile doesn't bring it back. One it refuses
    /// returns with its draft and the sheet.
    func testCompleteLeavesAtOnce() async {
        let s = store(status: 500)
        s.drafts.set("a", "half a thought")
        let done = Task { await s.complete("a") }
        while s.completing["a"] == nil { await Task.yield() }
        s.receive(Event(type: .updated, work: Work(id: "a", summary: "Retry invoice exports", status: Status.ended)))
        XCTAssertNil(s.work("a"))
        await done.value
        XCTAssertEqual(s.work("a")?.status, Status.ended)
        XCTAssertEqual(s.drafts.text("a"), "half a thought")
        XCTAssertEqual(s.sheet, .complete("a"))
        XCTAssertNotNil(s.notCompleted["a"])
        s.drafts.clear("a")

        StubDaemon.status = 200
        StubDaemon.sendBody = #"{"id":"a","summary":"Retry invoice exports","status":"completed"}"#
        defer { StubDaemon.sendBody = nil }
        await s.complete("a")
        XCTAssertNil(s.work("a"))
        XCTAssertTrue(s.completing.isEmpty)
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
    func testReopenedChatRestoresOnlyCurrentQueueOnce() {
        let work = Work(id: "test", summary: "Reopen", status: Status.running, agent: "codex",
                        agentSessionId: "current", nativeChat: true)
        let s = store(status: 200, work: work)
        let slot = s.slot(work.id)
        let message = ChatPage.QueuedMessage(id: "123", session: "current", text: "Check the build")
        XCTAssertNil(slot.restoreNative(.init(id: "456", session: "old", text: "Different thread")))
        XCTAssertNotNil(slot.restoreNative(message))
        XCTAssertNil(slot.restoreNative(message))
        XCTAssertEqual(slot.outbox.map(\.text), ["Check the build"])
        XCTAssertEqual(slot.outbox.first?.nativeQueue, .queued("123"))
        XCTAssertNil(slot.nativeRequest)
    }

    func testFailedSendOffersRetry() {
        let s = store(status: 409)
        s.send("Run the billing tests", to: "a")
        wait("failed") { s.slot("a").outbox.first?.error != nil }
        XCTAssertEqual(s.slot("a").outbox.first?.error, "this task has no running agent")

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
            XCTAssertEqual(body?["queue_if_busy"] as? Bool, true)
            XCTAssertNil(body?["deliver"])
            XCTAssertEqual(body?["text"] as? String, "Run the test")
        }

        let draft = " Run the test\n"
        s.sendNative(draft, to: work)
        XCTAssertEqual(s.slot(work.id).outbox.map(\.text), ["Run the test"])
        wait("native draft send failed") { s.slot(work.id).nativeSend == .failed("this task has no running agent") }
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

    func testQueuedNativeSendCanBeCancelledWithoutReplacingNextDraft() throws {
        let work = Work(id: "queue", summary: "Queue", status: Status.running, agent: "codex",
                        agentSessionId: "first", nativeChat: true)
        let s = store(status: 202, work: work)
        let suite = "lasagna-cancel-send-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        s.drafts = Drafts(defaults: defaults)
        StubDaemon.sendBody = #"{"queued":"ab12"}"#
        StubDaemon.onOutbox = { request in
            XCTAssertTrue(request.url?.path.hasSuffix("/works/queue/outbox/ab12") == true)
            return request.httpMethod == "DELETE"
                ? (200, #"{"state":"cancelled"}"#) : (200, #"{"state":"queued"}"#)
        }
        defer {
            defaults.removePersistentDomain(forName: suite)
            StubDaemon.sendBody = nil
            StubDaemon.onOutbox = nil
        }

        s.sendNative("Queued first", to: work)
        let slot = s.slot(work.id)
        wait("queued") { slot.outbox.first?.nativeQueue == .queued("ab12") }
        XCTAssertEqual(s.drafts.text(work.id), "")
        XCTAssertEqual(slot.nativeSend, .sent(draft: "Queued first"))
        let message = try XCTUnwrap(slot.outbox.first?.id)

        s.drafts.set(work.id, "My next message")
        s.cancelNativeSend(message, to: work.id)
        wait("cancelled") { slot.outbox.isEmpty }
        XCTAssertEqual(s.drafts.text(work.id), "My next message")
    }

    func testQueuedNativeSendWithMissingStatusHasNoRetry() throws {
        let work = Work(id: "missing", summary: "Unknown status", status: Status.running, agent: "muse",
                        agentSessionId: "first", nativeChat: true)
        let s = store(status: 202, work: work)
        let suite = "lasagna-missing-send-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        s.drafts = Drafts(defaults: defaults)
        StubDaemon.sendBody = #"{"queued":"ab12"}"#
        StubDaemon.onOutbox = { request in
            XCTAssertEqual(request.httpMethod, "GET")
            return (404, "no such queued message")
        }
        defer {
            defaults.removePersistentDomain(forName: suite)
            StubDaemon.sendBody = nil
            StubDaemon.onOutbox = nil
            StubDaemon.onSend = nil
        }

        s.sendNative("Check the test", to: work)
        let slot = s.slot(work.id)
        wait("unknown delivery") { slot.outbox.first?.nativeQueue == .unknown }
        let message = try XCTUnwrap(slot.outbox.first?.id)
        StubDaemon.onSend = { _ in XCTFail("Unknown native delivery must not resend") }
        s.retrySend(message, to: work.id)
        XCTAssertEqual(slot.outbox.first?.nativeQueue, .unknown)
        s.receive(Event(type: .chat, id: work.id, items: [
            ChatItem(id: "first:1:0", kind: ChatKind.user, text: "Check the test")
        ]))
        XCTAssertTrue(slot.outbox.isEmpty)
    }

    func testNativeFailureReceiptDistinguishesRejectionFromUncertainDelivery() {
        XCTAssertTrue(NativeOutboxStatus(state: .failed, error: "The agent pane changed. This message was not sent.").failureAllowsRetry)
        XCTAssertFalse(NativeOutboxStatus(state: .failed, error: "Delivery unconfirmed. Check Terminal before sending again.").failureAllowsRetry)
        XCTAssertFalse(NativeOutboxStatus(state: .failed, error: "Offline queue expired. Check Chat before sending again.").failureAllowsRetry)
        XCTAssertFalse(NativeOutboxStatus(state: .failed, error: nil).failureAllowsRetry)
    }

    func testNativeSlashMenuUsesOnlyDaemonCommands() {
        let work = Work(id: "menu", summary: "Native commands", status: Status.running, agent: "codex", nativeChat: true)
        let s = store(status: 204, work: work)
        StubDaemon.commandsBody = #"[{"name":"statusline","description":"Edit the status line","interactive":true}]"#
        defer { StubDaemon.commandsBody = nil }

        XCTAssertTrue(s.slashCommands(for: work).isEmpty)
        s.loadCommands(work.id)
        wait("loaded native slash commands") { s.slashCommands(for: work).map(\.name) == ["statusline"] }
    }

    func testOfflineQueueAcceptsTextBeforeChatLoadsAndRestoresAfterReload() throws {
        let work = Work(id: "node:w", summary: "Offline work", status: Status.running, node: "node",
                        offline: true, agent: "muse", agentSessionId: "first", nativeChat: true, offlineQueueKey: "opaque")
        let s = store(status: 202, work: work)
        s.drafts = Drafts(defaults: try XCTUnwrap(UserDefaults(suiteName: "lasagna-offline-\(UUID())")))
        let slot = s.slot(work.id)
        s.mutate { $0.chats[work.id] = ChatThread(nativeSource: work.nativeChatSource) }
        XCTAssertFalse(slot.nativeChatReady)
        s.sendNative("/model", to: work)
        XCTAssertNil(slot.nativeSend)
        StubDaemon.sendBody = #"{"queued":"held"}"#
        StubDaemon.onSend = { request in
            let body = (try? JSONSerialization.jsonObject(with: StubDaemon.body(request))) as? [String: Any]
            XCTAssertEqual(body?["text"] as? String, "Check the build")
            XCTAssertEqual(body?["agent_session_id"] as? String, "first")
            XCTAssertEqual(body?["queue_if_busy"] as? Bool, true)
        }
        StubDaemon.onOutbox = { request in
            if request.url?.path.hasSuffix("/outbox") == true {
                return (200, #"{"outbox":[{"id":"held","text":"Check the build","session":"first"}]}"#)
            }
            if request.httpMethod == "DELETE" { return (200, #"{"state":"cancelled"}"#) }
            return (200, #"{"state":"queued"}"#)
        }
        defer {
            StubDaemon.sendBody = nil
            StubDaemon.onSend = nil
            StubDaemon.onOutbox = nil
        }

        s.sendNative("Check the build", to: work)
        wait("held offline") { slot.outbox.first?.nativeQueue == .queued("held") }
        XCTAssertEqual(s.drafts.text(work.id), "")
        slot.outbox.removeAll()
        Task { await s.loadChat(work.id) }
        wait("outbox restored without remote chat") { slot.outbox.first?.nativeQueue == .queued("held") }
        s.cancelNativeSend(try XCTUnwrap(slot.outbox.first?.id), to: work.id)
        wait("offline cancellation") { slot.outbox.isEmpty }

        var oldDaemon = work
        oldDaemon.offlineQueueKey = nil
        XCTAssertFalse(oldDaemon.canQueueOffline("Check the build"))
    }

    func testStopUsesTheTurnSeenAtConfirmation() throws {
        let work = Work(id: "stop", summary: "Stop active turn", status: Status.running,
                        agent: "muse", agentSessionId: "first", nativeChat: true)
        let s = store(status: 200, work: work)
        let monitor = s.slot(work.id).nativeInteraction
        let observer = UUID()
        let working = #"{"state":"working","seen":"first-turn","actions":[{"key":"interrupt","label":"Stop turn"}]}"#
        StubDaemon.onInteraction = { request in
            if request.httpMethod == "GET" { return (200, working) }
            let body = (try? JSONSerialization.jsonObject(with: StubDaemon.body(request))) as? [String: String]
            XCTAssertEqual(body, ["seen": "first-turn", "action": "interrupt"])
            return (200, #"{"state":"done"}"#)
        }
        defer {
            monitor.stopObserving(observer)
            StubDaemon.onInteraction = nil
        }

        monitor.observe(observer) { try await s.client.interaction(work.id) }
        wait("working turn") { monitor.snapshot?.interruptReply != nil }
        XCTAssertFalse(try XCTUnwrap(monitor.snapshot).hasContent, "Stop belongs in the composer")
        let stop = try XCTUnwrap(monitor.snapshot?.interruptReply)
        Task { await monitor.answer(stop, workID: work.id, client: s.client) }
        wait("stopped turn") { monitor.snapshot?.state == "done" }
        StubDaemon.onInteraction = { request in
            XCTAssertEqual(request.httpMethod, "GET", "stale Stop is not resubmitted")
            return (200, #"{"state":"done"}"#)
        }
        Task { await monitor.answer(stop, workID: work.id, client: s.client) }
        wait("stale confirmation explained") { monitor.error?.contains("active turn changed") == true }
    }

    func testDraftUploadAndAuthenticatedAttachmentPreview() async throws {
        let s = store(status: 404)
        StubDaemon.onArtifact = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer sample")
            if request.httpMethod == "POST" {
                XCTAssertEqual(request.url?.path, "/works/a/attachments")
                XCTAssertTrue(request.url?.query?.contains("draft=1") == true)
                return (201, #"{"n":1,"name":"shot.png","path":"attachments/1-shot.png"}"#, "application/json")
            }
            XCTAssertEqual(request.url?.path, "/works/a/attachments/1")
            return (200, "image", "image/png")
        }
        defer { StubDaemon.onArtifact = nil }
        let file = try await s.attach("a", name: "shot.png", data: Data("image".utf8))
        XCTAssertEqual(s.work("a")?.attachments, [file])
        let bytes = try await s.client.attachmentImage("a", file: file)
        XCTAssertEqual(bytes, Data("image".utf8))
        StubDaemon.onArtifact = { _ in (200, "<svg/>", "image/svg+xml") }
        do {
            _ = try await s.client.attachmentImage("a", file: file)
            XCTFail("Unexpected content type")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .cannotDecodeContentData)
        }
    }

    func testArtifactPreviewAndDownloadUseAuthenticatedWorkRoute() async throws {
        let s = store(status: 404)
        let id = String(repeating: "a", count: 32)
        let wire = #"{"id":"item","kind":"assistant","artifacts":[{"id":"\#(id)","name":"result.png","content_type":"image/png","size":4}]}"#
        let item = try JSON.decoder.decode(ChatItem.self, from: Data(wire.utf8))
        let artifact = try XCTUnwrap(item.artifacts?.first)
        XCTAssertTrue(artifact.canPreview)
        StubDaemon.onArtifact = { request in
            XCTAssertEqual(request.url?.path, "/works/test/artifacts/" + id)
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer sample")
            XCTAssertEqual(request.httpMethod, "GET")
            return request.url?.query == "download=1" ? (200, "file", "application/octet-stream") : (200, "test", "image/png")
        }
        defer { StubDaemon.onArtifact = nil }
        let preview = try await s.client.chatArtifact(artifact, workID: "test", download: false)
        XCTAssertEqual(preview, Data("test".utf8))
        let download = try await s.client.chatArtifact(artifact, workID: "test", download: true)
        XCTAssertEqual(download, Data("file".utf8))
        var untrusted = artifact
        untrusted.contentType = "image/svg+xml"
        XCTAssertFalse(untrusted.canPreview)
        untrusted.id = "../" + id
        XCTAssertFalse(untrusted.canFetch)
    }

    func testArtifactIndexAndStaticPreviewAreSeparateFromSource() async throws {
        let s = store(status: 404)
        let id = String(repeating: "a", count: 32)
        let wire = #"{"artifacts":[{"id":"\#(id)","name":"index.html","title":"Home","content_type":"application/octet-stream","size":4}],"truncated":false}"#
        StubDaemon.onArtifact = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer sample")
            switch request.url?.path {
            case "/works/test/artifacts": return (200, wire, "application/json")
            case "/works/test/artifacts/" + id + "/static": return (200, "passive", "application/octet-stream")
            case "/works/test/artifacts/" + id: return (200, "raw file", "application/octet-stream")
            default: return (404, "", "text/plain")
            }
        }
        defer { StubDaemon.onArtifact = nil }
        let index = try await s.client.artifactIndex("test")
        let file = try XCTUnwrap(index.artifacts.first)
        XCTAssertEqual(file.displayName, "Home")
        let html = try await s.client.artifactPreview(file, workID: "test", html: true)
        let raw = try await s.client.artifactPreview(file, workID: "test", html: false)
        XCTAssertEqual(html, Data("passive".utf8))
        XCTAssertEqual(raw, Data("raw file".utf8))
        StubDaemon.onArtifact = { _ in (200, "<script>run()</script>", "text/html") }
        do {
            _ = try await s.client.artifactPreview(file, workID: "test", html: true)
            XCTFail("Accepted an unexpected response type")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .cannotDecodeContentData)
        }
    }

    func testNativeSlashCommandKeepsFailedDraftAndStaysInChat() throws {
        let work = Work(id: "command-\(UUID())", summary: "Native command", status: Status.running, agent: "codex",
                        agentSessionId: "first", nativeChat: true)
        let other = Work(id: "other", summary: "Another work", status: Status.idle)
        let s = store(status: 409, work: work)
        s.receive(Event(type: .created, work: other))
        let suite = "lasagna-terminal-command-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        s.drafts = Drafts(defaults: defaults)
        StubDaemon.onSend = { request in
            let body = (try? JSONSerialization.jsonObject(with: StubDaemon.body(request))) as? [String: Any]
            XCTAssertEqual(body?["text"] as? String, "/model")
            XCTAssertEqual(body?["native_chat"] as? Bool, true)
            XCTAssertNotEqual(body?["queue_if_busy"] as? Bool, true)
        }
        defer {
            defaults.removePersistentDomain(forName: suite)
            StubDaemon.sendBody = nil
            StubDaemon.onSend = nil
        }

        let slot = s.slot(work.id)
        s.selectedID = work.id
        s.sendNative("/model", to: work)
        wait("command rejected") { slot.nativeSend == .failed("this task has no running agent") }
        XCTAssertEqual(s.drafts.text(work.id), "/model")
        XCTAssertFalse(s.main.showsTerminal(for: work))

        StubDaemon.status = 200
        StubDaemon.sendBody = #"{"terminal":true}"#
        s.sendNative("/model", to: work)
        s.selectedID = other.id
        wait("command accepted after switching") { slot.nativeSend == .sent(draft: "/model") }
        XCTAssertEqual(s.drafts.text(work.id), "")
        XCTAssertTrue(slot.outbox.isEmpty)
        XCTAssertFalse(s.main.showsTerminal(for: work))

        s.popouts = [work.id]
        let popout = WorkPane(popout: work.id, modes: WorkDisplayModes())
        s.popoutPanes[work.id] = popout
        s.sendNative("/model", to: work)
        wait("visible pop-out sends the command") { slot.nativeSend == .sent(draft: "/model") }
        XCTAssertFalse(popout.showsTerminal(for: work))
        XCTAssertFalse(s.main.showsTerminal(for: work))
        XCTAssertTrue(slot.outbox.isEmpty)
    }

    func testInteractionRefreshesAfterStaleAnswerAndStopsWithLastView() throws {
        let work = Work(id: "interaction", summary: "Model picker", status: Status.running,
                        agent: "codex", nativeChat: true)
        let s = store(status: 200, work: work)
        let monitor = s.slot(work.id).nativeInteraction
        let first = UUID(), second = UUID()
        var reads = 0
        let fetch = {
            reads += 1
            return try await s.client.interaction(work.id)
        }
        StubDaemon.onInteraction = { request in
            XCTAssertEqual(request.url?.path, "/works/interaction/interaction")
            if request.httpMethod == "GET" {
                return (200, #"{"state":"waiting","kind":"picker","seen":"first","actions":[{"key":"1","label":"Balanced"}]}"#)
            }
            XCTAssertEqual(request.httpMethod, "POST")
            let body = (try? JSONSerialization.jsonObject(with: StubDaemon.body(request))) as? [String: String]
            XCTAssertEqual(body, ["seen": "first", "action": "1"])
            return (409, "prompt changed")
        }
        defer {
            monitor.stopObserving(first)
            monitor.stopObserving(second)
            StubDaemon.onInteraction = nil
        }
        monitor.observe(first, fetch: fetch)
        monitor.observe(second, fetch: fetch)
        wait("unlinked Codex exposes its picker") { monitor.snapshot?.seen == "first" }
        XCTAssertEqual(reads, 1, "both views share a poller")

        monitor.stopObserving(first)
        let reply = try XCTUnwrap(monitor.snapshot?.reply(action: "1"))
        Task { await monitor.answer(reply, workID: work.id, client: s.client) }
        wait("refetched after the stale reply") {
            monitor.error?.contains("prompt changed") == true && reads == 2 && monitor.snapshot?.seen == "first"
        }

        monitor.stopObserving(second)
        XCTAssertNil(monitor.snapshot)
        monitor.commandSent()
        RunLoop.main.run(until: Date().addingTimeInterval(1.1))
        XCTAssertEqual(reads, 2, "no polling after the last chat closes")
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

    /// A store with a project of two checks, and its saves, held until told.
    private func checking() throws -> (AppStore, () async throws -> (Int, String) -> Void, (String, String) -> String) {
        let s = store(status: 200)
        func project(_ a: String, _ b: String) -> String {
            #"{"id":"p","trial":{"checks":[{"key":"a","title":"A","result":"\#(a)"},{"key":"b","title":"B","result":"\#(b)"}]}}"#
        }
        nonisolated(unsafe) var held: [(Int, String) -> Void] = []
        StubDaemon.onCheck = { _, answer in DispatchQueue.main.async { held.append(answer) } }
        addTeardownBlock { StubDaemon.onCheck = nil }
        s.receive(try JSON.decoder.decode(Event.self, from: Data(#"{"type":"projects","projects":{"projects":{"p":\#(project("", ""))}}}"#.utf8)))
        return (s, {
            for _ in 0..<200 where held.isEmpty { try await Task.sleep(for: .milliseconds(10)) }
            return try XCTUnwrap(held.isEmpty ? nil : held.removeFirst())
        }, project)
    }

    private func results(_ s: AppStore) -> [String] { (s.workshopProjects.of("p")?.trial?.checks ?? []).map { $0.result ?? "" } }

    /// A tick shows at once, while its save is slow, and an older event
    /// doesn't take it back; another check can be ticked meanwhile.
    func testTickShowsWhileItIsSaved() async throws {
        let (s, save, project) = try checking()
        s.checkTrial("p", "a", Trial.Check.works)
        let first = try await save()
        s.checkTrial("p", "b", Trial.Check.works)
        let second = try await save()
        XCTAssertEqual(results(s), ["works", "works"])
        s.receive(try JSON.decoder.decode(Event.self, from: Data(#"{"type":"projects","projects":{"projects":{"p":\#(project("", ""))}}}"#.utf8)))
        XCTAssertEqual(results(s), ["works", "works"])
        // Ticked back before the first was saved: saved after it, in order.
        s.checkTrial("p", "a", "")
        first(200, project("works", ""))
        let third = try await save()
        XCTAssertEqual(results(s), ["", "works"])
        second(200, project("works", "works"))
        third(200, project("", "works"))
        for _ in 0..<200 where !s.trialTicks.isEmpty { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertTrue(s.trialTicks.isEmpty)
        XCTAssertEqual(results(s), ["", "works"])
    }

    /// What couldn't be saved goes back, says why, and keeps what you wrote.
    func testTickGoesBackWhenItIsNotSaved() async throws {
        let (s, save, _) = try checking()
        s.checkTrial("p", "a", Trial.Check.wrong, note: "It's blank")
        XCTAssertEqual(results(s), ["wrong", ""])
        try await save()(500, "no room on the disk")
        for _ in 0..<200 where !s.trialTicks.isEmpty { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(results(s), ["", ""])
        XCTAssertNotNil(s.error)
        XCTAssertEqual(s.trialDrafts["p/a"], "It's blank")
    }
}
