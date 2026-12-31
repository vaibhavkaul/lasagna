import SwiftUI

/// The menu bar item: how many of Lasagna's approvals wait, else how many
/// works wait on the user.
struct MenuBarLabel: View {
    /// Read here rather than in the app's scene, so a change redraws the
    /// label and not every scene.
    let store: AppStore

    var body: some View {
        let count = store.callingYou.count
        let approvals = store.waiting.reduce(0) { $0 + ($1.approvals?.count ?? 0) }
        if approvals > 0 {
            Label("\(approvals)", systemImage: "checkmark.shield.fill")
                .labelStyle(.titleAndIcon)
                .accessibilityLabel(approvals == 1 ? "An approval is waiting" : "\(approvals) approvals waiting")
        } else if count > 0 {
            Label("\(count)", systemImage: "square.stack.3d.up.fill")
                .labelStyle(.titleAndIcon)
        } else {
            Image(systemName: "square.stack.3d.up")
        }
    }
}

/// Its menu: the works waiting on the user, then Open, New work and Quit.
struct MenuBarContent: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let waiting = store.callingYou
        let approvals = store.pendingApprovals
        if !approvals.isEmpty {
            Text(approvals.count == 1 ? "1 approval waiting" : "\(approvals.count) approvals waiting")
            ForEach(approvals) { p in
                Menu(ApprovalText.headline(p.approval) + ": " + ApprovalText.title(p.approval)) {
                    Button("Approve") { store.decide(p.approval, approve: true) }
                    Button("Decline") { store.decide(p.approval, approve: false) }
                    Button("View") { store.reveal(p.workID) }
                }
            }
            Divider()
        }
        if waiting.isEmpty {
            Text("Nothing waits on you")
        } else {
            ForEach(waiting) { w in
                Button {
                    store.reveal(w.id)
                } label: {
                    Text("\(MenuBarContent.pill(w))  \(w.titleLine)")
                }
            }
        }
        Divider()
        Button("Open Lasagna") { store.bringForward() }
        Button("New Task…") {
            store.bringForward()
            store.sheet = .newWork
        }
        Button("New Project…") {
            store.bringForward()
            store.sheet = .newProject
        }
        Button("Quick New Task…") { store.quickNewWork() }
        Button("Open on Phone…") {
            store.bringForward()
            store.sheet = .phone(store.selectedID)
        }
        Divider()
        Button("Quit Lasagna") { NSApp.terminate(nil) }
            .keyboardShortcut("q")
    }

    /// The pill's word, as a menu item can't hold the pill itself.
    static func pill(_ w: Work) -> String {
        (w.approvals ?? []).isEmpty ? "Asked" : "Approval"
    }
}
