import Foundation
import XCTest
@testable import Lasagna

private actor PreviewConnectionProbe: PreviewConnection {
    let grant = PreviewGrant(grant: "fixture-grant")
    private(set) var opens: [String] = []
    private(set) var results: [PreviewResult] = []
    private(set) var closes: [PreviewGrant] = []
    private var pending: PreviewStep?
    private var holdPolls = false
    private var heldPolls: [CheckedContinuation<PreviewPoll, Never>] = []

    init(_ pending: PreviewStep? = nil) { self.pending = pending }

    var hasHeldPoll: Bool { !heldPolls.isEmpty }

    func setPending(_ step: PreviewStep?) { pending = step }

    func pausePolls() { holdPolls = true }

    func resumePolls() {
        holdPolls = false
        for poll in heldPolls { poll.resume(returning: PreviewPoll(step: pending)) }
        heldPolls.removeAll()
    }

    func openPreview(_ work: String, _ request: PreviewRequest) async throws -> PreviewGrant {
        opens.append(work)
        return grant
    }

    func pollPreview(_ work: String, _ grant: PreviewGrant) async throws -> PreviewPoll {
        if holdPolls { return await withCheckedContinuation { heldPolls.append($0) } }
        return PreviewPoll(step: pending)
    }

    func finishPreview(_ work: String, _ result: PreviewResult) async throws {
        results.append(result)
        pending = nil
    }

    func closePreview(_ work: String, _ grant: PreviewGrant) async { closes.append(grant) }
}

@MainActor
final class PreviewControlTests: XCTestCase {
    private let work = Work(id: "work", summary: "Preview test", status: Status.running,
                            agent: "codex", agentSessionId: "native-session")
    private let observe = PreviewStep(id: "observe", action: "observe")

    func testGrantRequestEncodesBrowserScope() throws {
        let data = try JSONEncoder().encode(PreviewRequest(target: "artifact:2:instance"))
        let request = try JSONDecoder().decode([String: String].self, from: data)
        XCTAssertEqual(request, ["kind": "browser", "target": "artifact:2:instance"])
    }

    func testGrantRequiresAnActiveLocalAgentConversation() async {
        var remote = work
        remote.node = "remote"
        var offline = work
        offline.offline = true
        var ended = work
        ended.status = Status.ended
        var missingSession = work
        missingSession.agentSessionId = nil
        var unsupported = work
        unsupported.agent = "agy"
        let client = PreviewConnectionProbe()
        let control = PreviewControl()

        for blocked in [remote, offline, ended, missingSession, unsupported] {
            XCTAssertFalse(blocked.canControlPreview)
            control.start(client, work: blocked, target: "fixture")
            XCTAssertFalse(control.active)
            XCTAssertNil(control.pending)
            XCTAssertNotNil(control.notice)
        }
        let opens = await client.opens
        XCTAssertTrue(opens.isEmpty)
        XCTAssertTrue(work.canControlPreview)
        var claude = work
        claude.agent = "claude"
        claude.status = Status.needsInput
        XCTAssertTrue(claude.canControlPreview)
    }

    func testApprovalExecutesTheStepAndDenialOnlySendsADenial() async {
        let client = PreviewConnectionProbe(observe)
        let control = start(client)
        defer { control.stop() }
        guard await eventually({ control.pending == self.observe }) else { return }
        let initialResults = await client.results
        XCTAssertTrue(initialResults.isEmpty)

        var executed: [PreviewStep] = []
        await control.decide(observe, allow: true) { step in
            executed.append(step)
            return PreviewResult(message: "Observed preview", width: 100)
        }
        let click = PreviewStep(id: "click", action: "click", x: 20, y: 30)
        await client.setPending(click)
        guard await eventually({ control.pending == click }) else { return }
        await control.decide(click, allow: false) { step in
            executed.append(step)
            return PreviewResult(message: "Unexpected action")
        }

        let results = await client.results
        XCTAssertEqual(executed, [observe])
        XCTAssertEqual(results.map(\.id), [observe.id, click.id])
        XCTAssertEqual(results.map(\.grant), [client.grant.grant, client.grant.grant])
        XCTAssertEqual(results.map(\.message), ["Observed preview", "The user denied this step."])
        XCTAssertEqual(results.first?.width, 100)
        XCTAssertNil(results.last?.width)
        XCTAssertEqual(control.log.count, 2)
    }

    func testRevokingWhilePendingClosesTheGrantAndDisablesTheOldStep() async {
        let client = PreviewConnectionProbe(observe)
        let control = start(client)
        defer { control.stop() }
        guard await eventually({ control.pending == self.observe }) else { return }

        control.stop()
        XCTAssertFalse(control.active)
        XCTAssertFalse(control.busy)
        XCTAssertNil(control.pending)
        await control.decide(observe, allow: true) { _ in
            XCTFail("A revoked step must never execute")
            return PreviewResult(message: "Unexpected action")
        }
        _ = await eventually { await client.closes == [client.grant] }
        let results = await client.results
        XCTAssertTrue(results.isEmpty)
    }

    func testApprovalRevalidatesTheFullStepPayload() async {
        let requested = PreviewStep(id: "click", action: "click", x: 20, y: 30)
        let client = PreviewConnectionProbe(requested)
        let control = start(client)
        defer { control.stop() }
        guard await eventually({ control.pending == requested }) else { return }
        var changed = requested
        changed.x = 200
        await client.setPending(changed)

        await control.decide(requested, allow: true) { _ in
            XCTFail("A changed step must receive a fresh approval")
            return PreviewResult(message: "Unexpected action")
        }
        // A background poll can replace the pending step before approval is checked.
        if control.active {
            XCTAssertEqual(control.pending, changed)
            control.stop()
        }
        XCTAssertFalse(control.active)
        XCTAssertNil(control.pending)
        _ = await eventually { await client.closes == [client.grant] }
        let results = await client.results
        XCTAssertTrue(results.isEmpty)
    }

    func testStopWhileRevalidatingPreventsActionAndResult() async {
        let client = PreviewConnectionProbe(observe)
        let control = start(client)
        defer { control.stop() }
        guard await eventually({ control.pending == self.observe }) else { return }
        await client.pausePolls()
        let decision = Task {
            await control.decide(observe, allow: true) { _ in
                XCTFail("A response from a stopped grant must never execute")
                return PreviewResult(message: "Unexpected action")
            }
        }
        _ = await eventually {
            let held = await client.hasHeldPoll
            return control.busy && held
        }

        control.stop()
        await client.resumePolls()
        await decision.value
        _ = await eventually { await client.closes == [client.grant] }
        let results = await client.results
        XCTAssertTrue(results.isEmpty)
        XCTAssertTrue(control.log.isEmpty)
    }

    func testStopWhileAnActionIsFinishingDiscardsItsResult() async {
        let client = PreviewConnectionProbe(observe)
        let control = start(client)
        defer { control.stop() }
        guard await eventually({ control.pending == self.observe }) else { return }
        var finish: CheckedContinuation<PreviewResult, Never>?
        let decision = Task {
            await control.decide(observe, allow: true) { _ in
                await withCheckedContinuation { finish = $0 }
            }
        }
        _ = await eventually { finish != nil }

        control.stop()
        finish?.resume(returning: PreviewResult(message: "Late screenshot", screenshot: Data([0x01])))
        await decision.value
        _ = await eventually { await client.closes == [client.grant] }
        let results = await client.results
        XCTAssertTrue(results.isEmpty)
        XCTAssertTrue(control.log.isEmpty)
    }

    private func start(_ client: PreviewConnectionProbe) -> PreviewControl {
        let control = PreviewControl()
        control.start(client, work: work, target: "fixture")
        return control
    }

    @discardableResult
    private func eventually(_ condition: () async -> Bool,
                            file: StaticString = #filePath, line: UInt = #line) async -> Bool {
        let clock = ContinuousClock()
        let deadline = clock.now + .seconds(3)
        while clock.now < deadline {
            if await condition() { return true }
            try? await Task.sleep(for: .milliseconds(10))
        }
        XCTFail("The expected preview state did not arrive", file: file, line: line)
        return false
    }
}
