import AppKit
import WebKit
import XCTest
@testable import Lasagna

@MainActor
final class InteractiveArtifactTests: XCTestCase {
    func testDisposableBrowserObservesAndOperatesOnlyItsOwnPreview() async throws {
        _ = NSApplication.shared
        let browser = ArtifactBrowser()
        let web = browser.makeView("""
            <input placeholder="City"><button onclick="document.querySelector('p').textContent=document.querySelector('input').value">Show</button>
            <p>Closed</p><div style="height:1800px"></div>
            """)
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 390, height: 510),
                              styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = web
        window.setFrameOrigin(NSPoint(x: -10000, y: 0))
        window.orderBack(nil)
        defer { browser.close(); window.close() }
        for _ in 0..<150 {
            if browser.ready || browser.problem != nil { break }
            try await Task.sleep(for: .milliseconds(100))
        }
        XCTAssertTrue(browser.ready, browser.problem ?? "Timed out waiting for WebKit")
        XCTAssertFalse(web.configuration.websiteDataStore.isPersistent)
        let observe = PreviewStep(id: "1", action: "observe")
        let view = try await browser.perform(observe)
        XCTAssertGreaterThan(view.screenshot?.count ?? 0, 0)
        let field = try XCTUnwrap(view.targets?.first { $0.label == "City" })
        let button = try XCTUnwrap(view.targets?.first { $0.label == "Show" })
        _ = try await browser.perform(PreviewStep(id: "2", action: "type", x: field.x, y: field.y, text: "Brooklyn"))
        _ = try await browser.perform(PreviewStep(id: "3", action: "click", x: button.x, y: button.y))
        let text = try await web.evaluateJavaScript("document.querySelector('p').textContent")
        XCTAssertEqual(text as? String, "Brooklyn")
        _ = try await browser.perform(PreviewStep(id: "4", action: "scroll", delta: 100))
        let y = try await web.evaluateJavaScript("window.scrollY")
        XCTAssertEqual(y as? Int, 100)
        _ = try await web.evaluateJavaScript("document.querySelector('input').type = 'password'")
        let blocked = try await browser.perform(observe)
        XCTAssertNil(blocked.screenshot)
        XCTAssertNil(blocked.targets)
        browser.close()
        do {
            _ = try await browser.perform(observe)
            XCTFail("The closed preview accepted an observation")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .cancelled)
        }
    }
}
