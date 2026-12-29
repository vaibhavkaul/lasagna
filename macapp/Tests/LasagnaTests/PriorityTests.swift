import XCTest
@testable import Lasagna

final class PriorityTests: XCTestCase {
    /// By area, an area's works go Now, Next, Later, then Backlog; by
    /// priority, each level keeps the areas' order.
    func testGroups() {
        let a = Areas(areas: [Area(id: "ar-1", name: "Billing", color: "#f0883e", position: 1)],
                      places: ["w-1": Place(area: "ar-1", position: 1),
                               "w-2": Place(area: "ar-1", position: 2, priority: "later"),
                               "w-3": Place(area: "ar-1", position: 3, priority: "now"),
                               "w-4": Place(priority: "now")])
        let ids = ["w-1", "w-2", "w-3", "w-4"]
        XCTAssertEqual(a.groups(ids).map(\.ids), [["w-4"], ["w-3", "w-2", "w-1"]])
        XCTAssertEqual(a.priorityGroups(ids).map(\.ids), [["w-4", "w-3"], [], ["w-2"], ["w-1"]])
    }

    /// New work goes to Now by priority, and to Unsorted by area.
    func testNewWork() {
        var a = CreateWork(summary: "x"), b = a
        a.place(byPriority: true)
        b.place(byPriority: false)
        XCTAssertEqual([a.priority, b.priority, a.area, b.area], ["now", nil, nil, nil])
    }
}
