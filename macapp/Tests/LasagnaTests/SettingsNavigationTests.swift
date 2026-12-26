import XCTest
@testable import Lasagna

@MainActor
final class SettingsNavigationTests: XCTestCase {
    func testSettingsReturnsToWorkWithoutChangingSelectionDraftOrDetails() throws {
        let suite = "LasagnaTests.settingsNavigation.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = AppStore()
        store.drafts = Drafts(defaults: defaults)
        store.selectedID = "work"
        store.drafts.set("work", "Unsent message")
        store.showDetails = false

        store.openSettings()
        store.openSettings()
        XCTAssertEqual(store.mainPage, .settings)
        store.closeSettings()

        XCTAssertEqual(store.mainPage, .work)
        XCTAssertEqual(store.selectedID, "work")
        XCTAssertEqual(store.drafts.text("work"), "Unsent message")
        XCTAssertFalse(store.showDetails)
    }

    func testSettingsReturnsToPreviousPage() {
        let store = AppStore()
        store.showWorkflows = true
        store.openSettings()
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .workflows)

        store.showTeammates = true
        store.openSettings()
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .teammates)
    }

    func testSelectingSameWorkLeavesSettingsAndDiscardsReturnPage() {
        let store = AppStore()
        store.selectedID = "work"
        store.showWorkflows = true
        store.openSettings()
        store.select("work")
        XCTAssertEqual(store.mainPage, .work)
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .work)
        XCTAssertEqual(store.selectedID, "work")

        store.openSettings()
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .work)
    }

    func testMachinesAndSettingsDoNotReturnToEachOther() {
        let store = AppStore()
        store.showWorkflows = true
        store.showMachines()
        store.openSettings()
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .machines)
        store.closeMachines()
        XCTAssertEqual(store.mainPage, .workflows)

        store.showMachines()
        store.openSettings()
        store.showMachines()
        store.closeMachines()
        XCTAssertEqual(store.mainPage, .workflows)
        store.closeSettings()
        XCTAssertEqual(store.mainPage, .workflows)
    }
}
