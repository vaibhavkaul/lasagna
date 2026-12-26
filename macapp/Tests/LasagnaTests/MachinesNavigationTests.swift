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

    func testNewMachineKeepsItsRowAndSelectionWhileProviderListIsStale() throws {
        let store = SampleData.store()
        let existing = store.machines + [SampleData.orzo]
        let created = SampleData.alDente
        let box = try XCTUnwrap(created.cloud)
        let pending = MachinesSelection.Pending(id: box.id, name: created.name, provider: box.provider)

        for machines in [existing, [SampleData.orzo], existing] {
            let rows = MachinesSelection.rows(machines, pending: pending)
            XCTAssertEqual(MachinesSelection.resolve(pending.selectionID, rows: rows, providers: store.providers), pending.selectionID)
            XCTAssertEqual(rows.first { $0.id == pending.selectionID }, pending.row)
            XCTAssertNil(MachinesSelection.machine(pending.selectionID, in: machines))
        }

        let refreshed = existing + [created]
        let rows = MachinesSelection.rows(refreshed, pending: pending)
        XCTAssertEqual(rows.filter { $0.id == pending.selectionID }.count, 1)
        XCTAssertEqual(MachinesSelection.machine(pending.selectionID, in: refreshed), created)
        XCTAssertEqual(MachinesSelection.resolve(pending.selectionID, rows: rows, providers: store.providers), pending.selectionID)
    }

    func testPendingCreationDoesNotOverrideManualMachineSelection() throws {
        let store = SampleData.store()
        let existing = store.machines + [SampleData.orzo]
        let created = SampleData.alDente
        let box = try XCTUnwrap(created.cloud)
        let pending = MachinesSelection.Pending(id: box.id, name: created.name, provider: box.provider)
        let manualSelection = MachinesSelection.id(SampleData.orzo)

        for machines in [existing, existing + [created]] {
            let rows = MachinesSelection.rows(machines, pending: pending)
            XCTAssertEqual(MachinesSelection.resolve(manualSelection, rows: rows, providers: store.providers), manualSelection)
        }
    }

    func testMachineSearchFindsStatusProviderAndCommands() {
        let store = SampleData.cloudStore()
        let rows = MachinesSelection.rows(store.machines)
        func ids(_ query: String) -> [String] {
            MachinesSelection.matching(query, rows: rows, providers: store.providers).map(\.id)
        }
        XCTAssertEqual(ids("Orzo asleep"), [MachinesSelection.cloud("sb-7")])
        XCTAssertEqual(ids("aws providers"), [MachinesSelection.provider("aws")])
        XCTAssertEqual(ids("BOX commands"), [MachinesSelection.commands])
        XCTAssertEqual(ids("this mac"), [MachinesSelection.thisMac])
        XCTAssertTrue(ids("no such instance").isEmpty)
    }

    func testInlinePagesGoBackWithoutCyclesOrSheets() {
        let store = SampleData.store()
        let selected = store.selectedID
        store.openCompleted()
        XCTAssertEqual(store.mainPage, .completed)
        XCTAssertNil(store.sheet)
        store.showWorkflows = true
        store.showTeammates = true
        store.showMachines()
        store.openSettings()
        store.showWorkflows = true
        store.closePage()
        XCTAssertEqual(store.mainPage, .completed)
        store.closePage()
        XCTAssertEqual(store.mainPage, .work)
        XCTAssertEqual(store.selectedID, selected)
        store.openCompleted()
        store.select(selected)
        XCTAssertEqual(store.mainPage, .work)
        XCTAssertEqual(store.previousPage, .work)
    }
}
