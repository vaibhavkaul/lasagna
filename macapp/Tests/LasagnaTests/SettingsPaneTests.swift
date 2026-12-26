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

    func testConnectionAddressKeepsTheTokenPrivate() {
        XCTAssertEqual(ConnectionsSettings.address("http://localhost:7433/?token=private#access"),
                       "http://localhost:7433/")
        XCTAssertEqual(ConnectionsSettings.address("http://localhost:7433/#token=private"),
                       "http://localhost:7433/")
        XCTAssertEqual(ConnectionsSettings.address("invalid"), "Lasagna")
    }
}
