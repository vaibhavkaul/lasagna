import Foundation
import Observation

@MainActor @Observable
final class PortForward: Identifiable {
    let id = UUID()
    let workID: String
    let remote: URL
    fileprivate(set) var local: URL?
    fileprivate(set) var stopping = false

    init(workID: String, remote: URL) {
        self.workID = workID
        self.remote = remote
    }

    var remoteAddress: String {
        guard let host = remote.host, let port = remote.port else { return "" }
        let displayHost = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        return "\(displayHost):\(port)"
    }
}

/// Owns forwards across work selections. Each forward has one serial heartbeat.
@MainActor @Observable
final class PortForwards {
    private(set) var active: [PortForward] = []
    private(set) var errors: [String: String] = [:]
    @ObservationIgnored private var tasks: [UUID: Task<Void, Never>] = [:]
    @ObservationIgnored private let client: DaemonClient

    init(client: DaemonClient) { self.client = client }

    func forWork(_ id: String) -> [PortForward] { active.filter { $0.workID == id } }

    func canStart(_ work: Work, server: WorkServer) -> Bool {
        work.isRemote && !work.isOffline && work.status != Status.ended && work.status != Status.completed && work.status != Status.queued
            && server.up && SafeURL.preview(server.url) != nil
    }

    /// All eligible preview addresses refer to loopback on the same work.
    func existing(_ workID: String, server: WorkServer) -> PortForward? {
        guard let port = SafeURL.preview(server.url)?.port else { return nil }
        return active.first { $0.workID == workID && $0.remote.port == port }
    }

    func start(_ work: Work, server: WorkServer, localPort: Int? = nil) {
        guard canStart(work, server: server), let remote = SafeURL.preview(server.url),
              localPort.map({ (1024...65535).contains($0) }) ?? true,
              existing(work.id, server: server) == nil else { return }
        errors[work.id] = nil
        let forward = PortForward(workID: work.id, remote: remote)
        active.append(forward)
        tasks[forward.id] = Task { await run(forward, localPort: localPort) }
    }

    func stop(_ forward: PortForward) {
        forward.stopping = true
    }

    func dismissError(_ id: String) { errors[id] = nil }

    func reconcile(_ works: [Work]) {
        let valid = Set(works.filter {
            $0.isRemote && !$0.isOffline && $0.status != Status.ended && $0.status != Status.completed && $0.status != Status.queued
        }.map(\.id))
        for forward in active where !valid.contains(forward.workID) { stop(forward) }
    }

    func stopAll() {
        for forward in active { stop(forward) }
    }

    func stopAllAndWait() async {
        stopAll()
        for task in Array(tasks.values) { await task.value }
    }

    private func run(_ forward: PortForward, localPort: Int?) async {
        defer {
            active.removeAll { $0.id == forward.id }
            tasks[forward.id] = nil
        }
        var key: String?
        do {
            let lease = try await client.openPortProxy(forward.workID, url: forward.remote, localPort: localPort)
            guard lease.validKey else { throw URLError(.cannotParseResponse) }
            key = lease.key
            guard let url = lease.localURL, localPort == nil || url.port == localPort else {
                throw URLError(.cannotParseResponse)
            }
            if !forward.stopping { forward.local = url }
            while !forward.stopping {
                let result = try await client.controlPortProxy(forward.workID, key: lease.key, action: "poll")
                guard !forward.stopping else { break }
                guard result.active == true else { throw URLError(.cannotParseResponse) }
                try? await Task.sleep(for: .seconds(1))
            }
        } catch {
            if !forward.stopping {
                if case DaemonError.http(409, let reason) = error {
                    errors[forward.workID] = "Couldn’t forward port. " + String(reason.prefix(200))
                } else {
                    errors[forward.workID] = "Port forwarding stopped. Check the machine and try again."
                }
            }
        }
        if let key {
            do {
                _ = try await client.controlPortProxy(forward.workID, key: key, action: "stop")
            } catch {
                if errors[forward.workID] == nil {
                    errors[forward.workID] = "Couldn’t confirm the forward stopped. The daemon will expire it automatically."
                }
            }
        }
    }
}
