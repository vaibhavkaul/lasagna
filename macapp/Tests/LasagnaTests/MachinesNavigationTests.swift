import XCTest
@testable import Lasagna

@MainActor
final class MachinesNavigationTests: XCTestCase {
    func testBackReturnsToWorkWithoutChangingSelection() {
        let store = SampleData.store()
        let selected = store.selectedID

        store.showMachines()
        XCTAssertEqual(store.mainPage, .machines)
        XCTAssertEqual(store.selectedID, selected)

        store.closeMachines()
        XCTAssertEqual(store.mainPage, .work)
        XCTAssertEqual(store.selectedID, selected)
    }

    func testDeepLinksRetargetOpenPageAndBackReturnsToWorkflows() {
        let store = SampleData.store()
        store.openWorkflows(rule: "review")
        store.showMachines(selection: MachinesSelection.node("mini"))

        XCTAssertEqual(store.mainPage, .machines)
        XCTAssertEqual(store.machineDestination, MachinesSelection.node("mini"))
        XCTAssertFalse(store.showWorkflows)

        store.showMachines(selection: MachinesSelection.provider("aws"))
        XCTAssertEqual(store.machineDestination, MachinesSelection.provider("aws"))

        store.closeMachines()
        XCTAssertEqual(store.mainPage, .workflows)
        XCTAssertEqual(store.revealRule, "review")
    }

    func testSelectingWorkOrReviewProfilesLeavesMachines() {
        let store = SampleData.store()
        store.showMachines()
        store.select(store.selectedID)
        XCTAssertEqual(store.mainPage, .work)

        store.showMachines()
        store.openTeammates(login: "dortiz")
        XCTAssertEqual(store.mainPage, .teammates)
        XCTAssertEqual(store.openTeammate, "dortiz")

        store.closeMachines()
        XCTAssertEqual(store.mainPage, .teammates)
    }
}
