import AppKit
import Observation

extension Work {
    var canControlPreview: Bool {
        !isRemote && !isOffline && hasSavedConversation && ["codex", "muse", "claude"].contains(agentID)
            && [Status.running, Status.working, Status.idle, Status.needsInput].contains(status)
    }
}

struct PreviewStep: Codable, Equatable, Identifiable {
    let id: String
    let action: String
    var x: Int?
    var y: Int?
    var text: String?
    var delta: Int?

    var description: String {
        switch action {
        case "observe": return "Share this view and its visible controls"
        case "click": return "Click at (\(x ?? 0), \(y ?? 0))"
        case "type": return "Replace the field at (\(x ?? 0), \(y ?? 0))"
        case "scroll": return "Scroll \((delta ?? 0) < 0 ? "up" : "down") \((delta ?? 0).magnitude) pixels"
        default: return "Unsupported action"
        }
    }
}

struct PreviewResult: Codable {
    struct Target: Codable {
        var label: String
        var x: Int
        var y: Int
    }
    var message: String
    var width: Int?
    var height: Int?
    var targets: [Target]?
    var screenshot: Data?
    var grant: String?
    var id: String?
}

struct PreviewGrant: Codable, Equatable { let grant: String }
struct PreviewPoll: Decodable { var step: PreviewStep? }
struct PreviewRequest: Encodable { let kind: String; let target: String }

protocol PreviewConnection: AnyObject {
    func openPreview(_ work: String, _ request: PreviewRequest) async throws -> PreviewGrant
    func pollPreview(_ work: String, _ grant: PreviewGrant) async throws -> PreviewPoll
    func finishPreview(_ work: String, _ result: PreviewResult) async throws
    func closePreview(_ work: String, _ grant: PreviewGrant) async
}

extension DaemonClient: PreviewConnection {
    func openPreview(_ id: String, _ input: PreviewRequest) async throws -> PreviewGrant {
        try await call("POST", work(id) + "/control/open", input)
    }
    func pollPreview(_ id: String, _ grant: PreviewGrant) async throws -> PreviewPoll {
        try await call("POST", work(id) + "/control/poll", grant)
    }
    func finishPreview(_ id: String, _ result: PreviewResult) async throws {
        try await callNoResult("POST", work(id) + "/control/result", result)
    }
    func closePreview(_ id: String, _ grant: PreviewGrant) async {
        try? await callNoResult("POST", work(id) + "/control/close", grant)
    }
}

/// A grant allows requests. The only place a step can execute is the Mac
/// user's approval button. An old task cannot resume into a newer grant.
@MainActor @Observable
final class PreviewControl {
    private(set) var pending: PreviewStep?
    private(set) var active = false
    private(set) var busy = false
    private(set) var log: [String] = []
    private(set) var notice: String?
    @ObservationIgnored private var generation = UUID()
    @ObservationIgnored private var session: (PreviewConnection, String, PreviewGrant)?
    @ObservationIgnored private var polling: Task<Void, Never>?
    @ObservationIgnored private var lastContact = ContinuousClock.now
    @ObservationIgnored private var end = ContinuousClock.now
    @ObservationIgnored private var reviewNumber = 0

    func start(_ client: PreviewConnection, work: Work, target: String, kind: String) {
        guard !active, work.canControlPreview else {
            if !active { notice = "A running local agent session is required." }
            return
        }
        active = true
        notice = nil
        busy = true
        log = []
        end = .now + .seconds(300)
        let token = generation
        polling = Task { [weak self] in
            do {
                let grant = try await client.openPreview(work.id, PreviewRequest(kind: kind, target: target))
                guard self?.generation == token else { await client.closePreview(work.id, grant); return }
                self?.session = (client, work.id, grant)
                self?.lastContact = .now
                self?.busy = false
                while !Task.isCancelled {
                    let review = self?.reviewNumber
                    let response = try await client.pollPreview(work.id, grant)
                    guard self?.generation == token else { return }
                    self?.lastContact = .now
                    // Ignore polls started before a decision, even if their reply arrives
                    // after the step has already been acknowledged.
                    if self?.busy == false, self?.reviewNumber == review { self?.pending = response.step }
                    try await Task.sleep(for: .milliseconds(450))
                }
            } catch {
                if self?.generation == token { self?.stop("Control disconnected. Allow again to reconnect.") }
            }
        }
    }

    func checkLifetime() {
        if active && (.now >= end || (session != nil && lastContact.duration(to: .now) >= .seconds(4))) {
            stop("Control expired. Allow again to continue.")
        }
    }

    func stop(_ reason: String = "Agent control stopped.") {
        guard active else { return }
        generation = UUID()
        active = false
        busy = false
        pending = nil
        notice = reason
        polling?.cancel()
        polling = nil
        if let (client, id, grant) = session {
            session = nil
            Task { await client.closePreview(id, grant) }
        }
    }

    func decide(_ step: PreviewStep, allow: Bool,
                perform: @MainActor (PreviewStep) async throws -> PreviewResult) async {
        checkLifetime()
        guard active, !busy, let (client, id, grant) = session, pending == step else { return }
        let token = generation
        reviewNumber += 1
        busy = true
        pending = nil
        do {
            let current = try await client.pollPreview(id, grant)
            checkLifetime()
            guard generation == token else { return }
            guard current.step == step else { stop("Request expired. No action taken."); return }
            var result = PreviewResult(message: "The user denied this step.")
            if allow {
                do { result = try await perform(step) }
                catch { result = PreviewResult(message: "This action was unavailable in the preview.") }
            }
            checkLifetime()
            guard generation == token else { return }
            result.grant = grant.grant
            result.id = step.id
            log = Array((log + [allow ? step.description + " · " + result.message : "Denied · " + step.description]).suffix(8))
            try await client.finishPreview(id, result)
            guard generation == token else { return }
            reviewNumber += 1
            busy = false
        } catch {
            if generation == token { stop("Control disconnected. Review the preview before retrying.") }
        }
    }
}
