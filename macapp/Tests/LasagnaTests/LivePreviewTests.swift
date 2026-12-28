import XCTest
@testable import Lasagna

final class LivePreviewTests: XCTestCase {
    @MainActor func testExpiredPreviewCannotStartAfterWake() async throws {
        let url = try XCTUnwrap(URL(string: "http://127.0.0.1:51802/"))
        let preview = LivePreview(url: url, key: String(repeating: "a", count: 48), live: true)
        let browser = RemoteAppPreview(preview, deadline: .now - .seconds(1))
        do {
            try await browser.show()
            XCTFail("An expired preview opened a WebView")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .timedOut)
        }
        XCTAssertNil(browser.web)
    }

    @MainActor func testRemoteLinkUsesOnlyItsWorkInspector() throws {
        let store = SampleData.store(selected: "mini:w-92fa")
        let pane = WorkPane(popout: "mini:w-92fa")
        let url = try XCTUnwrap(URL(string: "http://localhost:5173/guide?token=secret#private"))
        store.chatOpenURL("mini:w-92fa", pane: pane)(url)
        XCTAssertEqual(pane.artifactWorkID, "mini:w-92fa")
        XCTAssertEqual(pane.liveTarget?.absoluteString, "http://localhost:5173/guide")
        XCTAssertNil(store.main.liveTarget)
        pane.openArtifacts(for: "mini:w-92fa")
        XCTAssertNil(pane.liveTarget)
        pane.openLivePreview(for: "mini:another", target: url)
        XCTAssertNil(pane.liveTarget)
        pane.openLivePreview(for: "mini:w-92fa", target: url)
        pane.closeArtifacts()
        XCTAssertNil(pane.liveTarget)
        XCTAssertNil(pane.artifactWorkID)
    }

    func testCapabilitiesArePrivateToOneOrigin() throws {
        let url = URL(string: "http://127.0.0.1:51802/feature/")!
        let key = String(repeating: "a", count: 48)
        let preview = LivePreview(url: url, key: key, live: true)
        let cookie = try preview.cookie()
        XCTAssertTrue(cookie.isHTTPOnly)
        XCTAssertEqual(cookie.domain, "127.0.0.1")
        XCTAssertEqual(cookie.path, "/")
        XCTAssertEqual(cookie.value, key)
        XCTAssertTrue(preview.allows(URL(string: "http://127.0.0.1:51802/app.js?v=1")))
        for raw in ["https://127.0.0.1:51802", "http://127.0.0.1:51803", "http://localhost:51802",
                    "http://127.0.0.1:51802@example.org/", "http://user@127.0.0.1:51802",
                    "file:///tmp/index.html", "about:blank", "data:text/html,hello"] {
            XCTAssertFalse(preview.allows(URL(string: raw)), raw)
        }
        XCTAssertThrowsError(try LivePreview(url: url, key: key, live: false).cookie())
        XCTAssertThrowsError(try LivePreview(url: url, key: key + ";", live: true).cookie())
        XCTAssertThrowsError(try LivePreview(url: url.appending(queryItems: [.init(name: "token", value: "bad")]),
                                              key: key, live: true).cookie())
    }

    func testAlternateLoopbackFormsCannotFallThroughToBrowser() throws {
        for host in ["localhost.", "app.localhost", "0.0.0.0", "127.1", "2130706433", "[::]", "[::ffff:127.0.0.1]"] {
            let url = try XCTUnwrap(URL(string: "http://\(host):5173/"))
            XCTAssertTrue(SafeURL.isLocalAddress(url), host)
        }
        XCTAssertFalse(SafeURL.isLocalAddress(try XCTUnwrap(URL(string: "https://localhost.example/"))))
    }
}
