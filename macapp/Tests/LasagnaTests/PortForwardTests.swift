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

    @MainActor func testOnlyLiveRemoteLoopbackServersCanBeForwarded() {
        let manager = PortForwards(client: DaemonClient())
        var work = Work(id: "w", summary: "work", status: Status.running)
        var server = WorkServer(name: "App", url: "http://localhost:5173/", up: true)
        XCTAssertFalse(manager.canStart(work, server: server))
        work.node = "remote"
        XCTAssertTrue(manager.canStart(work, server: server))
        server.up = false
        XCTAssertFalse(manager.canStart(work, server: server))
        server.up = true
        server.url = "https://example.com/"
        XCTAssertFalse(manager.canStart(work, server: server))
        server.url = "http://localhost:5173/"
        work.offline = true
        XCTAssertFalse(manager.canStart(work, server: server))
        work.offline = false
        work.status = Status.queued
        XCTAssertFalse(manager.canStart(work, server: server))
        work.status = Status.ended
        XCTAssertFalse(manager.canStart(work, server: server))
    }

    @MainActor func testForwardLabelOmitsPathAndQuery() {
        let forward = PortForward(workID: "w", remote: URL(string: "http://localhost:5173/private?token=secret")!)
        XCTAssertEqual(forward.remoteAddress, "localhost:5173")
    }
}
