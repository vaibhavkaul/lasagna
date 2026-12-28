import AppKit
import Foundation
import Observation

/// Where an update stands, for the update window.
enum UpdatePhase: Equatable {
    case idle
    /// Check for Updates… is looking.
    case checking
    /// A newer version, with its notes and the three buttons.
    case available
    /// A manual check found nothing newer.
    case upToDate
    /// `lasagna update` is running.
    case working(UpdateProgress)
    /// It stopped; the old version is still in place. Try Again does what
    /// failed again.
    case failed(String, retry: UpdateAction)
    /// This Mac just updated and joined machines are behind it.
    case installed(String)
}

/// What Try Again repeats.
enum UpdateAction: Equatable { case check, install, revert }

/// The steps the progress view shows.
enum UpdateStep: Int, CaseIterable {
    case downloading, verifying, installing, relaunching

    var title: String {
        switch self {
        case .downloading: return "Downloading"
        case .verifying: return "Verifying"
        case .installing: return "Installing"
        case .relaunching: return "Relaunching"
        }
    }
}

/// How far `lasagna update --json` has got.
struct UpdateProgress: Equatable {
    var step: UpdateStep = .downloading
    var done: Int64 = 0
    var total: Int64 = 0
    var detail = ""
    var version = ""
    /// Going back to the previous version rather than forward.
    var reverting = false

    var fraction: Double? { total > 0 ? min(1, Double(done) / Double(total)) : nil }

    /// "12.4 MB of 31.0 MB".
    var bytes: String {
        let f = ByteCountFormatter()
        f.countStyle = .file
        f.allowedUnits = [.useMB]
        f.includesUnit = true
        return total > 0 ? "\(f.string(fromByteCount: done)) of \(f.string(fromByteCount: total))" : f.string(fromByteCount: done)
    }

    /// The progress after one event of the update.
    func applying(_ ev: UpdateEvent) -> UpdateProgress {
        var p = self
        if let v = ev.version, !v.isEmpty { p.version = v }
        switch ev.stage {
        case "downloading":
            if p.step != .downloading || ev.message != p.detail { p.done = 0 }
            p.step = .downloading
            p.done = ev.done ?? p.done
            p.total = ev.total ?? p.total
            p.detail = ev.message ?? p.detail
        case "verifying":
            p.step = .verifying
            p.detail = ev.message ?? ""
        case "ready", "installing", "restarting":
            p.step = .installing
            p.detail = ev.message ?? p.detail
        case "relaunch", "done":
            p.step = .relaunching
            p.detail = ""
        default:
            break
        }
        return p
    }
}

/// The app's side of updates: what the daemon says (GET /updates), the
/// update window's state, and running `lasagna update` for it.
@MainActor
@Observable
final class UpdateController {
    var status: UpdateStatus?
    var phase: UpdatePhase = .idle
    /// Joined machines asked to update from the window.
    var askedNodes: Set<String> = []

    /// The daemon's client; the store hands over a new one when it
    /// reconnects.
    @ObservationIgnored var client: DaemonClient
    /// Opens and closes the update window; set by the main window.
    @ObservationIgnored var openWindow: (() -> Void)?
    @ObservationIgnored var closeWindow: (() -> Void)?
    /// Quits, swaps in the new app, and opens it again.
    @ObservationIgnored var relaunch: () -> Void = { Updater.relaunch() }

    /// Set before relaunching: the version this Mac updated from, so the
    /// new app can offer to update joined machines.
    static let updatedFromKey = "updatedFrom"

    init(client: DaemonClient) {
        self.client = client
    }

    var current: String { status?.current ?? UpdateCheck.tagged(UpdateCheck.appVersion) }
    var latest: String? { status?.latest }
    /// The version being installed, or this one.
    var target: String { latest ?? current }
    var staged: String? { status?.isStaged == true ? status?.staged : nil }
    var working: Bool { if case .working = phase { return true } else { return false } }

    /// Joined machines older than the version being installed (or this
    /// one).
    func behind(_ nodes: [Node]) -> [Node] {
        nodes.filter { n in
            guard let v = n.version else { return false }
            return n.isBehind || UpdateCheck.newer(target, than: v)
        }
    }

    // MARK: status

    /// Reads GET /updates, and opens the window by itself when the daemon
    /// says to (once per version).
    func refresh() async {
        guard let s = try? await client.updates() else { return }
        status = s
        if s.prompt == true, let v = s.latest, phase == .idle {
            phase = .available
            openWindow?()
            status = (try? await client.answerUpdate("shown", version: v)) ?? status
        }
    }

    /// Check for Updates…: always says what it found.
    func check() {
        phase = .checking
        openWindow?()
        Task {
            do {
                let s = try await client.checkUpdates()
                status = s
                phase = s.latest == nil ? .upToDate : .available
            } catch {
                phase = .failed("Couldn't look for updates: " + error.localizedDescription, retry: .check)
            }
        }
    }

    func set(_ change: UpdateSettings) {
        Task {
            if let s = try? await client.setUpdates(change) { status = s }
        }
    }

    // MARK: the window's buttons

    func skip() {
        guard let v = latest else { return close() }
        Task { status = (try? await client.answerUpdate("skip", version: v)) ?? status }
        close()
    }

    func later() {
        guard let v = latest else { return close() }
        Task { status = (try? await client.answerUpdate("later", version: v)) ?? status }
        close()
    }

    func close() {
        windowClosed()
        closeWindow?()
    }

    /// The window went away (its close button too).
    func windowClosed() {
        if !working { phase = .idle }
    }

    /// Install and Relaunch, Restart to Update, and Try Again.
    func install() { run(revert: false) }

    /// Revert to the version the last update replaced.
    func revert() { run(revert: true) }

    func retry(_ action: UpdateAction) {
        switch action {
        case .check: check()
        case .install: install()
        case .revert: revert()
        }
    }

    private func run(revert: Bool) {
        guard !working else { return }
        let from = current
        var progress = UpdateProgress(version: revert ? (status?.previous ?? "") : target, reverting: revert)
        if revert || staged != nil { progress.step = .installing }
        phase = .working(progress)
        openWindow?()
        Task {
            let failure = await UpdateCheck.run(revert ? ["--revert"] : []) { ev in
                guard case .working(let p) = self.phase else { return }
                if ev.stage == "up-to-date" {
                    self.phase = .upToDate
                    return
                }
                self.phase = .working(p.applying(ev))
            }
            if let failure {
                phase = .failed(failure, retry: revert ? .revert : .install)
                return
            }
            guard case .working(var p) = phase else { return }
            // The CLI has already restarted the daemon. Re-read its address
            // and check for work started while the update was downloading.
            let works = try? await DaemonClient().works()
            guard Updater.confirmQuit(works: works, restarting: true) else {
                phase = .idle
                closeWindow?()
                return
            }
            p.step = .relaunching
            phase = .working(p)
            UserDefaults.standard.set(from, forKey: Self.updatedFromKey)
            relaunch()
        }
    }

    // MARK: joined machines

    /// Update it too: the machine runs its own `lasagna update`.
    func updateNode(_ node: Node) {
        askedNodes.insert(node.id)
        Task { _ = try? await client.updateNode(node.id) }
    }

    func updateNodes(_ nodes: [Node]) {
        for n in nodes where n.canUpdate { askedNodes.insert(n.id) }
        Task { _ = try? await client.updateNodes() }
    }

    /// After this Mac updated and relaunched: when joined machines are
    /// behind, the window offers to update them.
    func offerMachines(_ nodes: [Node]) {
        guard let from = UserDefaults.standard.string(forKey: Self.updatedFromKey) else { return }
        UserDefaults.standard.removeObject(forKey: Self.updatedFromKey)
        guard from != current, !behind(nodes).isEmpty, phase == .idle else { return }
        phase = .installed(current)
        openWindow?()
    }
}
