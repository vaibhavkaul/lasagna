import SwiftUI

/// One of Lasagna's own approvals (a ticket or PR the agent wants to make).
struct ApprovalCard: View {
    @Environment(AppStore.self) private var store
    let approval: Approval

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("APPROVAL NEEDED")
                .font(.ui(size: 11, weight: .semibold))
                .kerning(0.6)
                .foregroundStyle(Palette.warning)
            Text(approval.isPR ? "Open a pull request" : "Create a ticket")
                .font(.ui(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text)
            Text(approval.summary)
                .font(.ui(size: 13))
                .foregroundStyle(Palette.text2)
                .textSelection(.enabled)
            if approval.later == true {
                Text("The agent moved on. Approve and Lasagna does it, then tells the agent.")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.muted)
            }
            HStack(spacing: 8) {
                Button("Approve") { store.decide(approval, approve: true) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                Button("Decline") { store.decide(approval, approve: false) }
                    .buttonStyle(LasagnaButton(kind: .danger))
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 16)
        .overlay(alignment: .leading) {
            RoundedRectangle(cornerRadius: Theme.r(2)).fill(Palette.warning).frame(width: 3).padding(.vertical, 16)
        }
    }
}
