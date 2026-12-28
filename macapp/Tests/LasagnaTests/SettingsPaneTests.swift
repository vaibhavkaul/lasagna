import XCTest
@testable import Lasagna

@MainActor
final class SettingsPaneTests: XCTestCase {
    func testSettingsRestoresTheSixDestinations() {
        XCTAssertEqual(SettingsPane.allCases.map(\.title),
                       ["Workspace", "Agents", "General", "Appearance", "Voice", "Connections"])
        for pane in SettingsPane.allCases {
            XCTAssertEqual(SettingsPane(saved: pane.rawValue), pane)
        }
        for retired in ["yourLasagna", "approvals", "machines", "unknown", ""] {
            XCTAssertEqual(SettingsPane(saved: retired), .workspace)
        }
        XCTAssertEqual(SettingsPane(saved: "models"), .agents)
        XCTAssertEqual(SettingsPane(saved: "web"), .connections)
        XCTAssertEqual(SettingsPane(saved: "jira"), .connections)
    }

    func testSidebarSearchMatchesPaneTitlesAndSettingsKeywords() {
        XCTAssertEqual(SettingsPane.matching("  "), SettingsPane.allCases)
        XCTAssertEqual(SettingsPane.matching("APPEAR"), [.appearance])
        XCTAssertEqual(SettingsPane.matching("keyboard shortcuts"), [.general])
        XCTAssertEqual(SettingsPane.matching("computer use"), [.general])
        XCTAssertEqual(SettingsPane.matching("accessibility"), [.general])
        XCTAssertEqual(SettingsPane.matching("background activity"), [.general])
        XCTAssertEqual(SettingsPane.matching("phone"), [.connections])
        XCTAssertEqual(SettingsPane.matching("model"), [.agents, .voice])
        XCTAssertEqual(SettingsPane.matching("claude model"), [.agents])
        XCTAssertTrue(SettingsPane.matching("no such pane").isEmpty)
    }

    func testNavigationHistoryMovesBothWaysAndDropsTheForwardBranch() {
        var history = SettingsPaneHistory()
        XCTAssertNil(history.goBack(from: .workspace))
        history.visit(.workspace, from: .workspace)
        XCTAssertFalse(history.canGoBack)

        history.visit(.agents, from: .workspace)
        history.visit(.appearance, from: .agents)
        XCTAssertEqual(history.goBack(from: .appearance), .agents)
        XCTAssertEqual(history.goBack(from: .agents), .workspace)
        XCTAssertFalse(history.canGoBack)
        XCTAssertTrue(history.canGoForward)
        XCTAssertEqual(history.goForward(from: .workspace), .agents)

        history.visit(.agents, from: .agents)
        XCTAssertTrue(history.canGoForward)
        history.visit(.voice, from: .agents)
        XCTAssertFalse(history.canGoForward)
        XCTAssertNil(history.goForward(from: .voice))
        XCTAssertEqual(history.goBack(from: .voice), .agents)
    }

    func testConnectionAddressKeepsTheTokenPrivate() {
        XCTAssertEqual(ConnectionsSettings.address("http://localhost:7433/?token=private#access"),
                       "http://localhost:7433/")
        XCTAssertEqual(ConnectionsSettings.address("http://localhost:7433/#token=private"),
                       "http://localhost:7433/")
        XCTAssertEqual(ConnectionsSettings.address("invalid"), "Lasagna")
    }
}
