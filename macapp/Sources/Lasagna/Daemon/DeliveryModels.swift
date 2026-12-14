import Foundation

/// A message Lasagna sends a work's agent on its own: a Before round's
/// findings, a pair's note, a workflow's words. It counts as delivered
/// only once the agent's transcript shows it.
struct Delivery: Codable, Hashable, Identifiable {
    var id: String
    var work: String
    var text: String
    var source: String
    var refs: [String]?
    var state: String
    var attempts: Int
    var error: String?
    var created: Int64
    var updated: Int64?
    var delivered: Int64?
}

/// How a card's latest delivery went.
struct DeliveryStatus: Codable, Hashable {
    var id: String
    var state: String
    var error: String?
    var attempts: Int?
    var updated: Int64?

    var isSending: Bool { state == DeliveryState.sending }
    var isDelivered: Bool { state == DeliveryState.delivered }
    var isFailed: Bool { state == DeliveryState.failed }
}

enum DeliveryState {
    static let sending = "sending"
    static let delivered = "delivered"
    static let failed = "failed"
}

extension DaemonClient {
    /// Send again: ref is a delivery's id, or a card's (wr-, pr-, pi-)
    /// whose message the daemon makes again.
    func resend(_ id: String, _ ref: String) async throws -> Delivery {
        try await call("POST", work(id) + "/deliveries/" + Self.escape(ref) + "/resend", [String: String]())
    }
}

extension AppStore {
    /// Sends again what a card sent the agent. The card's own event brings
    /// the new state.
    func resend(_ workID: String, _ ref: String) {
        resending.insert(ref)
        Task {
            defer { resending.remove(ref) }
            do { _ = try await client.resend(workID, ref) } catch { self.error = error.localizedDescription }
        }
    }
}
