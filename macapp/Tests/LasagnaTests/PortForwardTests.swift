import XCTest
@testable import Lasagna

final class PortForwardTests: XCTestCase {
    private func lease(_ url: String, key: String = String(repeating: "a", count: 48)) throws -> PortProxyLease {
        try JSONDecoder().decode(PortProxyLease.self, from: JSONSerialization.data(withJSONObject: ["url": url, "key": key]))
    }

    func testLeaseAcceptsOnlyCanonicalLocalAddressAndHexKey() throws {
        let valid = try lease("http://127.0.0.1:12345/")
        XCTAssertEqual(valid.localURL?.absoluteString, "http://127.0.0.1:12345/")
        XCTAssertTrue(valid.validKey)
        for address in ["http://localhost:12345/", "http://127.0.0.2:12345/", "https://127.0.0.1:12345/",
                        "http://127.0.0.1:12345/path", "http://user@127.0.0.1:12345/",
                        "http://127.0.0.1:12345/?key=x", "http://127.0.0.1:65536/"] {
            XCTAssertNil(try lease(address).localURL, address)
        }
        XCTAssertFalse(try lease(valid.url, key: String(repeating: "g", count: 48)).validKey)
        XCTAssertFalse(try lease(valid.url, key: "short").validKey)
    }

    func testServiceLabelDistinguishesProjectsAndKeepsAgentNames() throws {
        let url = "http://127.0.0.1:5172"
        let listener = PortListener(name: "node", url: url, pid: 41, command: "node server.js", folder: "orders-v2")
        let detected = WorkServer(name: "node", url: url, up: true, detected: true)
        let named = WorkServer(name: "Orders API", url: url, up: true)
        XCTAssertEqual(listener.label(named: detected).title, "orders-v2")
        XCTAssertEqual(listener.label(named: nil).detail, "node server.js")
        XCTAssertEqual(listener.label(named: named).title, "Orders API")
        XCTAssertEqual(listener.label(named: named).detail, "node server.js · orders-v2")

        let old = try JSONDecoder().decode(PortListener.self, from: Data(#"{"name":"node","url":"http://127.0.0.1:5172","pid":41}"#.utf8))
        XCTAssertEqual(old.label(named: nil).title, "node")
        XCTAssertTrue(old.label(named: detected).detail.isEmpty)
        XCTAssertEqual(old.label(named: named).detail, "node")
    }

    func testLocalServiceLabelsPreserveOriginalURLs() throws {
        let data = Data(#"[{"name":"Orders API","url":"http://127.0.0.1:5172/v2/","up":true,"folder":"orders-v2","command":"node server.js"},{"name":"node","url":"http://localhost:5173","up":true,"detected":true,"folder":"checkout-ui","command":"vite"},{"name":"Old API","url":"http://localhost:5000","up":false}]"#.utf8)
        let list = try JSONDecoder().decode([WorkServer].self, from: data)
        XCTAssertEqual(list[0].label.title, "Orders API")
        XCTAssertEqual(list[0].label.detail, "node server.js · orders-v2")
        XCTAssertEqual(list[0].url, "http://127.0.0.1:5172/v2/")
        XCTAssertEqual(list[1].label.title, "checkout-ui")
        XCTAssertEqual(list[1].label.detail, "vite")
        XCTAssertEqual(list[2].label.title, "Old API")
        XCTAssertTrue(list[2].label.detail.isEmpty)
    }

    @MainActor func testOnlyOnlineRemoteWorksAreWatched() {
        var work = Work(id: "w", summary: "work", status: Status.running)
        XCTAssertFalse(PortForwards.eligible(work))
        work.node = "remote"
        XCTAssertTrue(PortForwards.eligible(work))
        work.offline = true
        XCTAssertFalse(PortForwards.eligible(work))
        work.offline = false
        for state in [Status.queued, Status.completed, Status.ended] {
            work.status = state
            XCTAssertFalse(PortForwards.eligible(work))
        }
    }

    func testOnlyCanonicalListenersAreEligible() {
        for address in ["http://127.0.0.1:5172", "http://[::1]:5172"] {
            XCTAssertEqual(PortListener(name: "API", url: address, pid: 41).target?.port, 5172)
            XCTAssertNil(PortListener(name: "API", url: address, pid: 0).target)
        }
        for address in ["http://0.0.0.0:1234", "http://localhost:1234", "http://127.0.0.1:80",
                        "http://127.0.0.1:1234/?token=secret", "http://example.org:1234"] {
            XCTAssertNil(PortListener(name: "API", url: address, pid: 41).target, address)
        }
    }

    @MainActor func testDiscoveryWithoutAnOpenPaneAndOfflineRecovery() async throws {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [ForwardingDaemon.self]
        let client = DaemonClient(config: DaemonConfig(home: FileManager.default.temporaryDirectory,
                                                      addr: "127.0.0.1:9", token: "test"),
                                  session: URLSession(configuration: config))
        let store = AppStore(client: client)
        let ports = store.portForwards
        let work = Work(id: "mini:w1", summary: "API", status: Status.running, node: "mini")
        store.connection = .live
        store.mutate { $0.works = [work] }
        for _ in 0..<100 {
            if ports.forWork(work.id).first?.local != nil { break }
            try await Task.sleep(for: .milliseconds(20))
        }
        let first = ports.forWork(work.id).first
        XCTAssertEqual(first?.local?.port, 12465)
        store.selectedID = work.id
        store.mutate { $0.works = [work] }
        XCTAssertEqual(ports.forWork(work.id).count, 1)
        XCTAssertEqual(ports.forWork(work.id).first?.id, first?.id)
        store.mutate { $0.works[0].offline = true }
        XCTAssertTrue(ports.forWork(work.id).isEmpty)
        store.mutate { $0.works = [work] }
        for _ in 0..<150 {
            if ports.forWork(work.id).first?.local != nil { break }
            try await Task.sleep(for: .milliseconds(20))
        }
        XCTAssertNotEqual(ports.forWork(work.id).first?.id, first?.id)
        XCTAssertEqual(ports.forWork(work.id).first?.local?.port, 12465)
        await ports.stopAllAndWait()
        XCTAssertTrue(ports.active.isEmpty)
    }
}

private final class ForwardingDaemon: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let url = request.url!
        let body: String
        if url.path.hasSuffix("/servers/listeners") {
            body = #"[{"name":"API","pid":41,"url":"http://127.0.0.1:5172"}]"#
        } else if url.path.hasSuffix("/api-proxy") {
            let key = String(repeating: "a", count: 48)
            body = #"{"url":"http://127.0.0.1:12465/","key":"\#(key)","active":true}"#
        } else {
            XCTFail("Unexpected request to \(url.path)")
            body = "{}"
        }
        let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}
