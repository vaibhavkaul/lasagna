import SwiftUI

/// How a card's message to the agent went: "Sending to the agent…" while
/// it waits for the agent's prompt, "✓ Sent to the agent" only once the
/// agent's transcript shows it, or "Didn't reach the agent" with why (on
/// hover) and Send again. A delivered message, or one sent before Lasagna
/// kept deliveries, has a quiet Send again too.
struct DeliveryLine: View {
    @Environment(AppStore.self) private var store
    let delivery: DeliveryStatus?
    /// The card's id (wr-, pr-, pi-): Send again sends its latest message,
    /// or makes it again for an old card.
    let ref: String
    let work: Work
    /// What it says once delivered.
    var sent = "Sent to the agent"

    var body: some View {
        let busy = store.resending.contains(ref)
        HStack(spacing: 8) {
            switch delivery?.state {
            case DeliveryState.sending?:
                ProgressView().controlSize(.mini)
                Text("Sending to the agent…").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
            case DeliveryState.failed?:
                Label("Didn't reach the agent", systemImage: "exclamationmark.triangle.fill")
                    .font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.danger)
                    .help(delivery?.error.map { "Why: " + $0 } ?? "")
                Button("Send again") { store.resend(work.id, ref) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .disabled(busy || work.isOffline)
            default:
                Label(sent, systemImage: "checkmark")
                    .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.success)
                Button("Send again") { store.resend(work.id, ref) }
                    .buttonStyle(.plain)
                    .font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    .disabled(busy || work.isOffline)
                    .help("Send the same message to the agent again")
            }
            if busy { ProgressView().controlSize(.mini) }
        }
        .lineLimit(1)
        .fixedSize()
    }
}
