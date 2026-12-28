import Foundation
import Observation

@MainActor @Observable
final class PortForward: Identifiable {
    let id = UUID()
    let workID: String
    fileprivate(set) var listener: PortListener
    let remote: URL
    fileprivate(set) var local: URL?
    fileprivate(set) var retrying = false
    fileprivate var stopping = false

    init(workID: String, listener: PortListener, remote: URL) {
        self.workID = workID
        self.listener = listener
        self.remote = remote
    }
}

/// Discovery belongs to the app, independent of selection, windows and the
/// context pane. Each service gets a separate lease on the local daemon.
@MainActor @Observable
final class PortForwards {
    private(set) var active: [PortForward] = []
    @ObservationIgnored private var discovery: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var tasks: [UUID: Task<Void, Never>] = [:]
    @ObservationIgnored private var preferred: [String: [Int: Int]] = [:]
    @ObservationIgnored private var client: DaemonClient
    @ObservationIgnored private var shuttingDown = false

    init(client: DaemonClient) { self.client = client }

    func forWork(_ id: String) -> [PortForward] { active.filter { $0.workID == id && !$0.stopping } }

    static func eligible(_ work: Work) -> Bool {
        work.isRemote && !work.isOffline && ![Status.ended, Status.completed, Status.queued].contains(work.status)
    }

    func replaceClient(_ newClient: DaemonClient) {
        stopAll()
        client = newClient
    }

    func reconcile(_ works: [Work]) {
        guard !shuttingDown else { return }
        let valid = Set(works.filter(Self.eligible).map(\.id))
        for id in Set(discovery.keys).subtracting(valid) {
            discovery.removeValue(forKey: id)?.cancel()
            retire(id)
        }
        for id in valid where discovery[id] == nil {
            discovery[id] = Task { [weak self, client] in
                while !Task.isCancelled {
                    let listeners = try? await client.portListeners(id)
                    guard !Task.isCancelled, self != nil else { return }
                    self?.update(id, listeners: listeners ?? [])
                    try? await Task.sleep(for: .seconds(4))
                }
            }
        }
    }

    private func retire(_ id: String) {
        for forward in forWork(id) { forward.stopping = true }
    }

    private func update(_ id: String, listeners: [PortListener]) {
        var found: [Int: PortListener] = [:]
        for listener in listeners {
            if let port = listener.target?.port { found[port] = listener }
        }
        for forward in forWork(id) {
            guard let port = forward.remote.port, let current = found[port],
                  forward.listener.pid == current.pid, current.target == forward.remote else {
                forward.stopping = true
                continue
            }
            if forward.listener != current { forward.listener = current }
            found[port] = nil
        }
        for port in found.keys.sorted() {
            guard let listener = found[port], let url = listener.target else { continue }
            let forward = PortForward(workID: id, listener: listener, remote: url)
            active.append(forward)
            // Wait for a replaced process's lease to release its port first.
            let previous = active.last { $0.workID == id && $0.remote.port == port && $0.stopping }
            let predecessor = previous.flatMap { tasks[$0.id] }
            tasks[forward.id] = Task { [client] in
                await predecessor?.value
                await run(forward, port: port, client: client)
            }
        }
    }

    func stopAll() {
        for task in discovery.values { task.cancel() }
        discovery.removeAll()
        for forward in active { forward.stopping = true }
    }

    func stopAllAndWait() async {
        shuttingDown = true
        stopAll()
        for task in Array(tasks.values) { await task.value }
    }

    private func run(_ forward: PortForward, port: Int, client: DaemonClient) async {
        defer {
            active.removeAll { $0.id == forward.id }
            tasks[forward.id] = nil
        }
        let id = forward.workID
        while !forward.stopping {
            var key: String?
            do {
                let lease = try await client.openPortProxy(id, url: forward.remote, pid: forward.listener.pid,
                                                          preferredPort: preferred[id]?[port])
                guard lease.validKey else { throw URLError(.cannotParseResponse) }
                key = lease.key
                guard let url = lease.localURL, let localPort = url.port else { throw URLError(.cannotParseResponse) }
                if !forward.stopping {
                    preferred[id, default: [:]][port] = localPort
                    forward.retrying = false
                    forward.local = url
                }
                while !forward.stopping {
                    try? await Task.sleep(for: .seconds(1))
                    if forward.stopping { break }
                    let result = try await client.controlPortProxy(id, key: lease.key, action: "poll")
                    guard result.active == true else { break }
                }
            } catch {
                // The next discovery pass removes a vanished listener. A
                // transient error on a still-running service retries below.
            }
            forward.local = nil
            forward.retrying = true
            if let key { _ = try? await client.controlPortProxy(id, key: key, action: "stop") }
            if !forward.stopping { try? await Task.sleep(for: .seconds(3)) }
        }
    }
}
