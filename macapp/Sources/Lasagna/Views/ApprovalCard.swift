import SwiftUI

/// One of Lasagna's own approvals (a ticket or PR the agent wants to make,
/// or its work it wants to move to another machine).
struct ApprovalCard: View {
    @Environment(AppStore.self) private var store
    let approval: Approval

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("APPROVAL NEEDED")
                .font(Theme.sectionTitle)
                .kerning(0.6)
                .foregroundStyle(Palette.warning)
            Text(Self.head(approval))
                .font(.ui(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text)
            if approval.isMove {
                if let why = approval.title, !why.isEmpty {
                    Text(why)
                        .font(.ui(size: 13))
                        .foregroundStyle(Palette.text2)
                        .textSelection(.enabled)
                }
                Text("Its agent stops when it finishes this turn, then the work moves with its branches to \(approval.machine ?? "that machine").")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.muted)
            } else {
                Text(approval.summary)
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text2)
                    .textSelection(.enabled)
            }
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

    /// What approving does, as the card's title.
    static func head(_ a: Approval) -> String {
        if a.isPR { return "Open a pull request" }
        if a.isMove { return "Move this work to \(a.machine ?? "another machine")" }
        if a.isSecrets { return "Copy \(a.repo ?? "the repo")'s secrets to \(a.machine ?? "another machine")" }
        return "Create a ticket"
    }
}

/// An approved move waiting for the work's agent to finish its turn, with
/// Cancel.
struct MovingCard: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: "arrow.right.circle")
                .foregroundStyle(Palette.text2)
            VStack(alignment: .leading, spacing: 2) {
                Text("Moving to \(work.movingTo ?? "") after this turn")
                    .font(.ui(size: 13, weight: .semibold))
                    .foregroundStyle(Palette.text)
                Text("It moves once its agent finishes its turn. Until then you can cancel.")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
            }
            Spacer()
            Button("Cancel move") { store.cancelMove(work.id) }
                .buttonStyle(LasagnaButton(kind: .quiet))
        }
        .padding(12)
        .surface(Palette.card, radius: 12)
    }
}
