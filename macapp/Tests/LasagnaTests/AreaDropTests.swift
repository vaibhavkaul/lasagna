import XCTest
@testable import Lasagna

final class AreaDropTests: XCTestCase {
    /// Where a dragged work lands, from the list's frames: an area "a"
    /// with a header and two tiles, then an empty area "b".
    func testWorkDropSpot() {
        let frames = [
            DropFrame(kind: .box, area: "a", rect: CGRect(x: 0, y: 0, width: 280, height: 170)),
            DropFrame(kind: .header, area: "a", rect: CGRect(x: 4, y: 4, width: 272, height: 32)),
            DropFrame(kind: .tile("w-1"), area: "a", rect: CGRect(x: 4, y: 38, width: 272, height: 60)),
            DropFrame(kind: .tile("w-2"), area: "a", rect: CGRect(x: 4, y: 100, width: 272, height: 60)),
            DropFrame(kind: .box, area: "b", rect: CGRect(x: 0, y: 180, width: 280, height: 80)),
            DropFrame(kind: .header, area: "b", rect: CGRect(x: 4, y: 184, width: 272, height: 32)),
        ]
        func at(_ y: CGFloat) -> DropSpot? { DropFrame.spot(forWork: CGPoint(x: 100, y: y), in: frames) }
        XCTAssertEqual(at(20), DropSpot(kind: .work, area: "a"), "on the header: last")
        XCTAssertEqual(at(50), DropSpot(kind: .work, area: "a", before: "w-1"), "top of the first tile")
        XCTAssertEqual(at(90), DropSpot(kind: .work, area: "a", before: "w-2"), "between the two tiles")
        XCTAssertEqual(at(150), DropSpot(kind: .work, area: "a"), "lower half of the last tile")
        XCTAssertEqual(at(240), DropSpot(kind: .work, area: "b"), "an empty area")
        XCTAssertNil(at(175), "between the boxes")
    }
}
