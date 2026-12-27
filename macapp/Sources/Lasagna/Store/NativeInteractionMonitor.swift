import Foundation
import Observation

/// One poller per work and conversation, shared if a chat moves between windows.
@Observable
@MainActor
final class NativeInteractionMonitor {
    private(set) var snapshot: NativeInteraction?
    private(set) var submitting = false
    private(set) var replyVersion = 0
    private(set) var error: String?
    private(set) var connectionNotice: String?

    @ObservationIgnored private var observers: Set<UUID> = []
    @ObservationIgnored private var polling: Task<Void, Never>?
    @ObservationIgnored private var fetch: (() async throws -> NativeInteraction)?
    @ObservationIgnored private var commandPending = false
    @ObservationIgnored private var fetchVersion = 0

    func observe(_ observer: UUID, fetch: @escaping () async throws -> NativeInteraction) {
        guard observers.insert(observer).inserted, observers.count == 1 else { return }
        self.fetch = fetch
        refresh()
    }

    func dismissError() { error = nil }

    func stopObserving(_ observer: UUID) {
        guard observers.remove(observer) != nil, observers.isEmpty else { return }
        polling?.cancel()
        polling = nil
        fetch = nil
        snapshot = nil
        connectionNotice = nil
        error = nil
    }

    func commandSent() {
        commandPending = true
        refresh()
    }

    private func refresh() {
        guard let fetch else { return }
        polling?.cancel()
        polling = Task { [weak self] in
            while !Task.isCancelled {
                let delay = await self?.poll(fetch) ?? .seconds(1)
                try? await Task.sleep(for: delay)
            }
        }
    }

    private func poll(_ fetch: () async throws -> NativeInteraction) async -> Duration {
        guard !submitting else { return .seconds(1) }
        let version = fetchVersion
        do {
            let current = try await fetch()
            guard !Task.isCancelled, version == fetchVersion else { return .seconds(1) }
            if current != snapshot { snapshot = current }
            if connectionNotice != nil { connectionNotice = nil }
            commandPending = false
        } catch {
            guard !Task.isCancelled, version == fetchVersion else { return .seconds(1) }
            let status = (error as? DaemonError)?.status
            if status == 404 || status == 405 || status == 501 {
                if commandPending {
                    connectionNotice = "Open Terminal to see this command’s response."
                }
                if snapshot != nil { snapshot = nil }
                return .seconds(5)
            }
            if snapshot != nil || commandPending || connectionNotice != nil {
                if snapshot != nil { snapshot = nil }
                if connectionNotice == nil { connectionNotice = "Reconnecting to the agent…" }
            }
        }
        return .seconds(1)
    }

    func answer(_ reply: NativeInteraction.Reply, workID: String, client: DaemonClient) async {
        guard !observers.isEmpty, !submitting else { return }
        let stopping = reply.action == NativeInteraction.interruptAction
        guard snapshot?.reply(action: reply.action, text: reply.text) == reply else {
            if stopping { error = "The active turn changed. Review the current turn before stopping it." }
            return
        }
        submitting = true
        error = nil
        fetchVersion &+= 1
        defer { submitting = false }
        do {
            let current = try await client.answerInteraction(workID, reply)
            if !observers.isEmpty {
                snapshot = current
                replyVersion &+= 1
            }
        } catch {
            guard !observers.isEmpty else { return }
            let status = (error as? DaemonError)?.status
            if stopping {
                self.error = (status == 409 || status == 410)
                    ? "The active turn changed. Review the current turn before stopping it."
                    : "Couldn’t confirm that the turn stopped. Check the current agent status."
            } else if status == 409 || status == 410 {
                self.error = "The prompt changed. Review the current prompt before answering."
            } else {
                self.error = "Couldn’t confirm the reply. Check the current prompt before answering again."
            }
            snapshot = nil
            refresh()
        }
    }
}
