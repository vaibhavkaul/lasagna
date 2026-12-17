import Observation

/// A view's action on its way, one at a time: whether it's running, and
/// why the last one failed.
@MainActor
@Observable
final class ActionState {
    var busy = false
    var error: String?

    /// Runs work, clearing the last error first and keeping its own.
    func run(_ work: @escaping @MainActor () async throws -> Void) {
        busy = true
        error = nil
        Task {
            do {
                try await work()
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}
