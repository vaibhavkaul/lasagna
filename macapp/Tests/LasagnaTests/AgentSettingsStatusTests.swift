import Foundation
import XCTest
@testable import Lasagna

private final class SettingsProbeDaemon: URLProtocol {
    nonisolated(unsafe) static var answer: ((URLRequest) -> (Int, String))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let (status, body) = Self.answer?(request) ?? (500, "Unexpected request")
        let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@MainActor
final class AgentSettingsStatusTests: XCTestCase {
    private func client() -> DaemonClient {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [SettingsProbeDaemon.self]
        return DaemonClient(config: DaemonConfig(home: FileManager.default.temporaryDirectory,
                                                 addr: "127.0.0.1:9", token: "sample"),
                            session: URLSession(configuration: configuration))
    }

    func testFailedDiscoveryKeepsLastSuccessfulStatuses() async {
        let status = AgentSettingsStatus()
        let client = client()
        defer { SettingsProbeDaemon.answer = nil }
        XCTAssertNil(status.agents)
        XCTAssertNil(status.helpers)
        let initialGroups = Providers.groups(nil)
        XCTAssertEqual(Providers.selection(stored: "", groups: initialGroups, nil), "brigade")
        XCTAssertEqual(Providers.selection(stored: "codex", groups: initialGroups, nil), "codex")

        SettingsProbeDaemon.answer = { request in
            switch request.url?.path {
            case "/agents":
                return (200, #"{"default":"codex","agents":[]}"#)
            case "/helpers":
                return (200, #"{"tools":[{"name":"brigade","title":"Brigade","installed":true}],"roster":[],"enabled":true,"ready":true}"#)
            default:
                return (500, "Unexpected request")
            }
        }
        await status.refresh(client)
        XCTAssertEqual(status.agents?.defaultAgent, "codex")
        XCTAssertEqual(status.helpers?.tool("brigade")?.installed, true)

        SettingsProbeDaemon.answer = { _ in (503, "Unavailable") }
        await status.refresh(client)
        XCTAssertEqual(status.agents?.defaultAgent, "codex")
        XCTAssertEqual(status.helpers?.tool("brigade")?.installed, true)
        XCTAssertEqual(status.agentError, "Unavailable")
        XCTAssertEqual(status.helperError, "Unavailable")
    }

    func testInstallResultUpdatesCachedBrigadeStatus() async {
        let status = AgentSettingsStatus()
        let client = client()
        defer { SettingsProbeDaemon.answer = nil }
        SettingsProbeDaemon.answer = { request in
            if request.url?.path == "/helpers" {
                return (200, #"{"tools":[{"name":"brigade","title":"Brigade","installed":false}],"roster":[],"enabled":true,"ready":false}"#)
            }
            XCTAssertEqual(request.url?.path, "/helpers/brigade/install")
            XCTAssertEqual(request.httpMethod, "POST")
            return (200, #"{"ran":true,"version":"1.2.3","helpers":{"tools":[{"name":"brigade","title":"Brigade","installed":true,"version":"1.2.3"}],"roster":[],"enabled":true,"ready":true}}"#)
        }
        await status.refreshHelpers(client)
        XCTAssertEqual(status.helpers?.tool("brigade")?.installed, false)
        await status.installBrigade(client)
        XCTAssertEqual(status.helpers?.tool("brigade")?.version, "1.2.3")
        XCTAssertEqual(status.brigadePhase, .installed("1.2.3"))
        XCTAssertFalse(status.helpersBusy)
    }
}
