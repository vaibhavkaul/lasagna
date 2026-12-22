import SwiftUI

/// How an approval reads in the bar, notifications and the menu bar:
/// "w-d4f0 wants to open a PR in appian-server: [B2B-3910] Require …".
enum ApprovalText {
    /// "open a PR", "open a draft PR", "create a ticket", "move this work".
    static func verb(_ a: Approval) -> String {
        if a.isPR { return a.draft == true ? "open a draft PR" : "open a PR" }
        if a.kind == ApprovalKind.ticket { return "create a ticket" }
        if a.isMove { return "move this work" }
        if a.isSecrets { return "copy secrets" }
        return "do something"
    }

    /// " in appian-server", " in Jira B2B" or " to mini", or "".
    static func place(_ a: Approval) -> String {
        if a.isSecrets { return " of \(a.repo ?? "a repo") to \(a.machine ?? "another machine")" }
        if let r = a.repo, !r.isEmpty { return " in " + r }
        if let s = a.space, !s.isEmpty { return " in Jira " + s }
        if let m = a.machine, !m.isEmpty { return " to " + m }
        return ""
    }

    /// The PR's title, the ticket's summary or the move's reason; the
    /// whole summary for an approval from a daemon that doesn't send them.
    static func title(_ a: Approval) -> String {
        if let t = a.title, !t.isEmpty { return t }
        return a.isMove ? "no reason given" : a.summary
    }

    /// "w-d4f0 wants to open a PR in appian-server".
    static func headline(_ a: Approval) -> String {
        "\(a.work) wants to \(verb(a))\(place(a))"
    }
}

extension AppStore {
    /// Every waiting approval of every work, oldest first: what the store
    /// keeps in pendingApprovals, which changes only when one comes or goes.
    static func approvals(of works: [Work]) -> [PendingApproval] {
        works.flatMap { w in (w.approvals ?? []).map { PendingApproval(workID: w.id, offline: w.isOffline, approval: $0) } }
            .sorted { ($0.approval.created ?? 0, $0.approval.id) < ($1.approval.created ?? 0, $1.approval.id) }
    }

    /// Sets a work's own Approvals setting: "on", "off", or "" for Settings.
    func setAutoApprove(_ id: String, _ value: String) {
        run {
            let w = try await self.client.setAutoApprove(id, value)
            self.mutate { $0.applyAnswer(w) }
        }
    }
}

/// One waiting approval and the little of its work the bar needs: not the
/// whole work, so a chat line or status elsewhere doesn't change it.
struct PendingApproval: Identifiable, Hashable {
    var workID: String
    var offline: Bool
    var approval: Approval
    var id: String { approval.id }
}

/// A slim glass bar at the top of every Lasagna window while any work has
/// one of Lasagna's approvals waiting, whichever work is shown: the oldest
/// with Approve, Decline and View, and the rest behind "3 waiting".
struct ApprovalBar: View {
    @Environment(AppStore.self) private var store
    @State private var open: Bool

    init(open: Bool = false) {
        _open = State(initialValue: open)
    }

    var body: some View {
        let list = store.pendingApprovals
        if let first = list.first {
            VStack(alignment: .leading, spacing: 0) {
                ApprovalBarRow(item: first, waiting: list.count, open: $open)
                if open && list.count > 1 {
                    ForEach(list.dropFirst()) { item in
                        Rectangle().fill(Palette.border).frame(height: 1).padding(.horizontal, 12)
                        ApprovalBarRow(item: item, waiting: 0, open: $open)
                    }
                }
            }
            .frame(maxWidth: 820)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous))
            .background(Palette.warning.opacity(0.10), in: RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous).strokeBorder(Palette.warning.opacity(0.5)))
            .shadow(color: .black.opacity(0.16), radius: 14, y: 4)
            .padding(.horizontal, 16)
            .animation(.easeOut(duration: 0.18), value: open)
            .accessibilityElement(children: .contain)
            .accessibilityLabel(list.count == 1 ? "An approval is waiting" : "\(list.count) approvals waiting")
        }
    }
}

/// One approval in the bar.
struct ApprovalBarRow: View {
    @Environment(AppStore.self) private var store
    let item: PendingApproval
    /// The approvals waiting, shown on the first row when more than one;
    /// zero on the rows under it.
    let waiting: Int
    @Binding var open: Bool

    var body: some View {
        let a = item.approval
        HStack(spacing: 10) {
            Image(systemName: "checkmark.shield.fill")
                .font(.ui(size: 13, weight: .semibold))
                .foregroundStyle(Palette.warning)
            (Text(a.work).font(.ui(size: 13, weight: .semibold))
                + Text(" wants to ").font(.ui(size: 13))
                + Text(ApprovalText.verb(a)).font(.ui(size: 13, weight: .semibold))
                + Text(ApprovalText.place(a) + ": ").font(.ui(size: 13))
                + Text(ApprovalText.title(a)).font(.ui(size: 13)).italic())
                .foregroundStyle(Palette.text)
                .lineLimit(1)
                .truncationMode(.tail)
                .help(a.summary)
                .layoutPriority(-1)
            Spacer(minLength: 6)
            if waiting > 1 {
                Button { open.toggle() } label: {
                    HStack(spacing: 4) {
                        Text("\(waiting) waiting")
                        Image(systemName: open ? "chevron.up" : "chevron.down").font(.ui(size: 10, weight: .semibold))
                    }
                    .font(.ui(size: 12, weight: .semibold))
                    .foregroundStyle(Palette.warning)
                    .padding(.horizontal, 8)
                    .frame(height: 24)
                    .background(Palette.warning.opacity(0.14), in: Capsule())
                }
                .buttonStyle(.plain)
                .help(open ? "Show only the oldest" : "Show them all")
            }
            Button("Approve") { store.decide(a, approve: true) }
                .buttonStyle(LasagnaButton(kind: .primary))
                .disabled(item.offline)
            Button("Decline") { store.decide(a, approve: false) }
                .buttonStyle(LasagnaButton(kind: .quiet))
                .disabled(item.offline)
            Button("View") { store.reveal(item.workID) }
                .buttonStyle(LasagnaButton(kind: .quiet))
        }
        .padding(.leading, 14)
        .padding(.trailing, 8)
        .padding(.vertical, 6)
    }
}

/// The small "approve" badge on a sidebar row whose work has one of
/// Lasagna's approvals waiting.
struct ApproveBadge: View {
    var count = 1

    var body: some View {
        HStack(spacing: 3) {
            Image(systemName: "checkmark.shield").font(.ui(size: 10, weight: .semibold))
            Text(count > 1 ? "approve \(count)" : "approve").font(.ui(size: 11, weight: .semibold))
        }
        .foregroundStyle(Palette.warning)
        .padding(.horizontal, 6)
        .frame(height: 18)
        .background(Palette.warning.opacity(0.14), in: Capsule())
        .accessibilityLabel(count > 1 ? "\(count) approvals waiting" : "An approval is waiting")
    }
}

/// An answered approval in the chat: approved later, declined, or approved
/// by the user's setting, and what came of it.
struct ApprovedCard: View {
    @Environment(AppStore.self) private var store
    let approval: Approval

    var body: some View {
        let a = approval
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: Self.symbol(a))
                .font(.ui(size: 12, weight: .semibold))
                .foregroundStyle(a.state == ApprovalState.failed ? Palette.danger : a.state == ApprovalState.declined ? Palette.muted : Palette.success)
            (Text(Self.headline(a) + ": ").font(.ui(size: 13, weight: .semibold))
                + Text(Self.what(a)).font(.ui(size: 13)))
                .foregroundStyle(Palette.text2)
                .textSelection(.enabled)
            Spacer(minLength: 0)
            if let u = a.url, !u.isEmpty {
                Button("Open") { store.open(u) }
                    .buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    static func headline(_ a: Approval) -> String {
        switch a.state {
        case ApprovalState.auto: "Auto-approved (your setting)"
        case ApprovalState.declined: "You declined"
        case ApprovalState.failed: "You approved, but it failed"
        default: "You approved"
        }
    }

    static func what(_ a: Approval) -> String {
        if a.state == ApprovalState.declined { return a.summary }
        return a.outcome ?? a.summary
    }

    static func symbol(_ a: Approval) -> String {
        switch a.state {
        case ApprovalState.failed: "exclamationmark.triangle"
        case ApprovalState.declined: "xmark.circle"
        default: "checkmark.seal"
        }
    }
}

/// The work's ⋯ menu item: auto-approve its PRs and tickets, never, or as
/// Settings > Approvals say.
struct AutoApproveMenu: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        Menu("Auto-approve for this work") {
            Picker("Auto-approve for this work", selection: Binding(get: { work.autoApprove ?? "" },
                                                                    set: { store.setAutoApprove(work.id, $0) })) {
                Text("As in Settings").tag("")
                Text("On: approve its PRs and tickets").tag("on")
                Text("Off: always ask").tag("off")
            }
            .pickerStyle(.inline)
            .labelsHidden()
        }
        .disabled(work.isOffline)
    }

    /// The Details line for it.
    static func describe(_ w: Work) -> String {
        switch w.autoApprove {
        case "on": "Auto-approve on for this work"
        case "off": "Always ask for this work"
        default: "As in Settings › Approvals"
        }
    }
}
