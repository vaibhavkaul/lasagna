import AppKit
import XCTest
@testable import Lasagna

/// Scrolling the agent's terminal: wheel events become few scroll
/// messages, and Esc while scrolled back returns to live without reaching
/// the agent.
final class TerminalScrollTests: XCTestCase {
    func testWheelCoalescesIntoOneScroll() {
        var sent: [Int] = []
        var ticks: [() -> Void] = []
        let wheel = WheelCoalescer(schedule: { ticks.append($0) }) { sent.append($0) }
        // A trackpad flick: twelve small pixel deltas up, 10 pt lines.
        for _ in 0..<12 { wheel.add(deltaY: 5, precise: true, cellHeight: 10) }
        XCTAssertEqual(ticks.count, 1, "one send scheduled for the whole flick")
        ticks.removeFirst()()
        XCTAssertEqual(sent, [-6], "60 pt up is 6 lines back")
        // A mouse wheel notch down moves three lines forward.
        wheel.add(deltaY: -1, precise: false, cellHeight: 15)
        ticks.removeFirst()()
        XCTAssertEqual(sent, [-6, 3])
    }

    @MainActor func testEscWhileScrolledBackStaysLocal() throws {
        let config = DaemonConfig(home: FileManager.default.temporaryDirectory.appendingPathComponent("lasagna-scroll"),
                                  addr: "127.0.0.1:9", token: "sample")
        let stream = ScreenStream(client: DaemonClient(config: config), workID: "w-1") { _ in }
        var sent: [[String: Any]] = []
        stream.sink = { sent.append($0) }
        var chip: [Bool] = []
        stream.onScrolled = { chip.append($0) }

        XCTAssertFalse(stream.escape(keyCode: 53, modifiers: []), "live: Esc goes to the agent")
        stream.saw(ScreenFrame(cols: 80, rows: 24, lines: [], cx: 0, cy: 0, cursor: false, scrolled: true, back: 12))
        XCTAssertTrue(stream.escape(keyCode: 53, modifiers: []), "scrolled back: Esc is taken")
        XCTAssertEqual(sent.count, 1)
        XCTAssertEqual(sent.first?["t"] as? String, "live")
        XCTAssertEqual(chip, [true, false])
        XCTAssertFalse(stream.escape(keyCode: 53, modifiers: []), "back to live: the next Esc goes to the agent")
    }
}
