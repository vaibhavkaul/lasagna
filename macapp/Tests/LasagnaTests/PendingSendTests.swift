import AppKit
import XCTest
@testable import Lasagna

/// Answers every request with `status`, so a store can send without a
/// daemon.
private final class StubDaemon: URLProtocol {
    nonisolated(unsafe) static var status = 204

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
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
    func store(status: Int) -> AppStore {
        _ = NSApplication.shared
        StubDaemon.status = status
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubDaemon.self]
        let s = AppStore(client: DaemonClient(
            config: DaemonConfig(home: FileManager.default.temporaryDirectory.appendingPathComponent("lasagna-pending"),
                                 addr: "127.0.0.1:9", token: "sample"),
            session: URLSession(configuration: config)))
        s.receive(Event(type: "snapshot", works: [Work(id: "a", summary: "Retry invoice exports", status: Status.idle)]))
        s.mutate { $0.chats["a"] = ChatThread(loaded: true) }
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
        s.receive(Event(type: "chat", id: "a", items: [ChatItem(id: "r1", kind: ChatKind.assistant, markdown: "On it.")]))
        XCTAssertEqual(s.slot("a").outbox.count, 1)
        s.receive(Event(type: "chat", id: "a", items: [ChatItem(id: "u1", kind: ChatKind.user, text: "Retry the export twice")]))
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
}
