import XCTest
@testable import Lasagna

final class MachineAgentStatusTests: XCTestCase {
    func testReadyMachineDistinguishesInstallAndSignInStatus() throws {
        var setup = try readySetup()
        setup.installedAgents = ["claude", "codex"]

        XCTAssertEqual(MachineAgentStatus(.claude, setup: setup, connected: true), .signedIn("pat"))
        XCTAssertEqual(MachineAgentStatus(.muse, setup: setup, connected: true), .notInstalled)
        XCTAssertEqual(MachineAgentStatus(.codex, setup: setup, connected: true), .signingIn)

        setup.installedAgents?.append("muse")
        XCTAssertEqual(MachineAgentStatus(.muse, setup: setup, connected: true), .signInUnknown)
        setup.signin.muse = SignIn(state: SignInState.signedOut)
        XCTAssertEqual(MachineAgentStatus(.muse, setup: setup, connected: true), .signedOut)
        setup.signin.muse = SignIn(state: SignInState.failed, error: "Device code expired")
        let failed = MachineAgentStatus(.muse, setup: setup, connected: true)
        XCTAssertEqual(failed, .signInFailed)
        XCTAssertTrue(failed.canSignIn)
    }

    func testUnknownInventoryDoesNotOfferInstallOrSignIn() throws {
        var setup = try readySetup()
        XCTAssertNil(setup.installedAgents)
        let unknown = MachineAgentStatus(.muse, setup: setup, connected: true)
        XCTAssertEqual(unknown, .unknown)
        XCTAssertFalse(unknown.canSignIn)

        setup.installedAgents = ["claude"]
        for agent in RemoteMachineAgent.allCases {
            XCTAssertEqual(MachineAgentStatus(agent, setup: setup, connected: false), .unknown)
        }
        XCTAssertEqual(setup.selectedAgent, .claude)
    }

    private func readySetup() throws -> MachineSetup {
        try JSON.decoder.decode(MachineSetup.self, from: Data("""
        {"provider":"ssh","id":"dev","name":"dev","stages":[],"connected":true,"transport_up":true,
         "sleep_minutes":60,"can_sleep":false,"asleep":false,
         "signin":{"github":{"state":"signed-in"},"claude":{"state":"signed-in","account":"pat"},
                   "codex":{"state":"waiting","code":"DEVICE-CODE"}}}
        """.utf8))
    }
}
