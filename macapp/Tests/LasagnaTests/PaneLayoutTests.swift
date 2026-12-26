import XCTest
@testable import Lasagna

final class PaneLayoutTests: XCTestCase {
    func testWideWindowKeepsPreferredWidths() {
        let panes = PaneWidth.fitting(window: 1360, left: 300, right: 280)
        XCTAssertEqual(panes.left, 300)
        XCTAssertEqual(panes.right, 280)
    }

    func testMinimumWindowLeavesRoomForWork() {
        let panes = PaneWidth.fitting(window: 900, left: 300, right: 280)
        XCTAssertEqual(panes.left, 220)
        XCTAssertEqual(panes.right, 220)
    }

    func testPopoutKeepsSidebarHidden() {
        let panes = PaneWidth.fitting(window: 560, left: 0, right: 480)
        XCTAssertEqual(panes.left, 0)
        XCTAssertEqual(panes.right, 220)
    }
}
