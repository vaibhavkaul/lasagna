import Foundation

/// Backoff is the wait between tries to reach the daemon: it doubles from
/// min up to max, and starts over once a try succeeds.
struct Backoff {
    var min: TimeInterval = 0.5
    var max: TimeInterval = 10
    private(set) var next: TimeInterval

    init(min: TimeInterval = 0.5, max: TimeInterval = 10) {
        self.min = min
        self.max = max
        next = min
    }

    mutating func fail() -> TimeInterval {
        let wait = next
        next = Swift.min(next * 2, max)
        return wait
    }

    mutating func reset() { next = min }
}

/// The daemon's live updates: GET /events over a WebSocket, read until it
/// drops and then reopened, waiting longer after each failed try.
final class EventStream: @unchecked Sendable {
    enum State: Equatable {
        case connecting
        case live
        case down(String)
    }

    private let client: () -> DaemonClient
    private let onEvent: @MainActor (Event) -> Void
    private let onState: @MainActor (State) -> Void
    private var loop: Task<Void, Never>?

    /// client is asked again before each try, so a daemon that restarted on
    /// a new port or token is found.
    init(client: @escaping () -> DaemonClient,
         onEvent: @escaping @MainActor (Event) -> Void,
         onState: @escaping @MainActor (State) -> Void) {
        self.client = client
        self.onEvent = onEvent
        self.onState = onState
    }

    /// Reads and decodes off the main thread; only taking an event in
    /// happens there.
    func start() {
        loop?.cancel()
        loop = Task.detached { [weak self] in await self?.run() }
    }

    func stop() {
        loop?.cancel()
        loop = nil
    }

    /// Tries again now rather than after the current wait.
    func retryNow() { start() }

    private func run() async {
        var backoff = Backoff()
        while !Task.isCancelled {
            await onState(.connecting)
            let c = client()
            // ?chat=1: works' chat and dialogs come too, on a queue of
            // their own at the daemon.
            let task = c.webSocket("/events?chat=1")
            task.maximumMessageSize = 64 << 20
            task.resume()
            var why = "the connection closed"
            do {
                var first = true
                while !Task.isCancelled {
                    let msg = try await task.receive()
                    let data: Data
                    switch msg {
                    case .string(let s): data = Data(s.utf8)
                    case .data(let d): data = d
                    @unknown default: continue
                    }
                    if first {
                        first = false
                        backoff.reset()
                        await onState(.live)
                    }
                    if let ev = try? JSON.decoder.decode(Event.self, from: data) {
                        await onEvent(ev)
                    }
                }
            } catch {
                why = error.localizedDescription
            }
            task.cancel(with: .goingAway, reason: nil)
            if Task.isCancelled { return }
            await onState(.down(why))
            try? await Task.sleep(nanoseconds: UInt64(backoff.fail() * 1_000_000_000))
        }
    }
}
