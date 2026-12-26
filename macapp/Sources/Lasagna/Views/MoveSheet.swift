import SwiftUI

/// Moving a work to another Lasagna machine: which machines it can go to,
/// and when it can move at all.
enum WorkMove {
    /// A work moves while its agent is idle or ended, or before it starts.
    static func canMove(_ w: Work) -> Bool {
        !w.isOffline && [Status.idle, Status.ended, Status.queued].contains(w.status)
    }

    /// The other online Lasagna machines (not build boxes), by name: from
    /// the machines list, and the joined machines connected now (refreshed
    /// more often).
    static func targets(_ w: Work, machines: [Machine], nodes: [Node] = []) -> [String] {
        var names = machines.filter { m in
            guard !m.isBuildBox, m.online else { return false }
            return w.isRemote ? m.name != w.node : !m.isThis
        }
        .map(\.name)
        for n in nodes where n.connected && n.name != w.node && !names.contains(n.name) {
            names.append(n.name)
        }
        names.removeAll { n in nodes.contains { $0.name == n && !$0.connected } }
        return names
    }

    /// How the sheet names the machine a work moves to: "This Mac" when
    /// it's the one the app runs on, else its name.
    static func place(_ machine: String, this: String?) -> String {
        machine == this ? "This Mac" : machine
    }

    /// "This Mac already has its own B2B-7-login branch in tb, with 3
    /// commits that were never pushed".
    static func conflictLine(_ c: BranchConflict, at place: String) -> String {
        let n = c.unpushed == 1 ? "1 commit that was" : "\(c.unpushed) commits that were"
        return "\(place) already has its own \(c.branch) branch in \(c.repo), with \(n) never pushed"
    }

    /// The primary button when branches are in the way.
    static func replaceTitle(_ conflicts: [BranchConflict], at place: String) -> String {
        let whose = place == "This Mac" ? "this Mac's" : place + "'s"
        return "Replace \(whose) \(conflicts.count == 1 ? "branch" : "branches") and move"
    }

    /// Where the replaced commits go.
    static func backupHint(_ conflicts: [BranchConflict]) -> String {
        let names = conflicts.map { "lasagna/backup/\($0.branch)-…" }
        return conflicts.count == 1
            ? "Those commits are kept on a backup branch, \(names[0])"
            : "Those commits are kept on backup branches: \(names.joined(separator: ", "))"
    }

    /// The notice after a move that replaced branches.
    static func backupsNotice(_ backups: [BranchBackup], on machine: String) -> String {
        let list = backups.map { "\($0.backup) (\($0.repo))" }.joined(separator: ", ")
        return "Moved to \(machine). The replaced \(backups.count == 1 ? "branch's commits are" : "branches' commits are") kept there on \(list)."
    }
}

/// "Move to <machine>…" items for a work's menus.
struct MoveMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let targets = WorkMove.targets(work, machines: store.machines, nodes: store.nodes)
        if !targets.isEmpty {
            ForEach(targets, id: \.self) { name in
                Button("Move to \(name)…") { store.sheet = .move(work.id, name) }
                    .disabled(!WorkMove.canMove(work))
            }
        }
    }
}

/// Asks before moving a work: what happens, then the move itself, which
/// the daemon does in one go. First it asks the daemon what would stop the
/// move: a branch the target already has with commits never pushed is
/// shown with its log, and may be replaced (its commits kept on a backup
/// branch there). A work with uncommitted changes is refused with the
/// daemon's reason.
struct MoveSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    let machine: String
    /// Set for snapshots: the check, without asking the daemon.
    var preview: MoveCheck?
    @State private var busy = false
    @State private var error: String?
    @State private var check: MoveCheck?
    @State private var checkError: String?
    @State private var checking = false

    private var conflicts: [BranchConflict] { (check ?? preview)?.conflicts ?? [] }
    private var place: String { WorkMove.place(machine, this: store.machines.first(where: \.isThis)?.name) }
    private var blocked: Bool { conflicts.contains { !($0.blocker ?? "").isEmpty } }

    var body: some View {
        let w = store.work(workID)
        let source = (w?.isRemote == true ? w?.node : nil) ?? "This Mac"
        let ready = (check != nil || preview != nil) && !busy && !checking && (w.map(WorkMove.canMove) ?? false)
        VStack(alignment: .leading, spacing: 14) {
            Text("Move this work to \(place)?").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text(w?.summary ?? workID).font(.ui(size: 14)).foregroundStyle(Palette.text2).lineLimit(3)
            VStack(alignment: .leading, spacing: 8) {
                step("arrow.up.circle", "Its branches are pushed from \(source).")
                ForEach(w?.repos ?? [], id: \.name) { r in
                    HStack(spacing: 8) {
                        RepoBadge(name: r.name)
                        Text(r.name).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle).help(r.name)
                        if let b = r.branch {
                            Text(b).font(Theme.mono).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle).help(b)
                        }
                    }
                    .padding(.leading, 24)
                }
                step("desktopcomputer", "It's made again on \(place) with the same summary, tickets, docs, pin and build box, on worktrees of those branches, and a fresh agent picks it up.")
                step("checkmark.circle", "This copy is completed. Its folder and worktrees stay where they are.")
            }
            .font(.ui(size: 13))
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.canvas, radius: 12)
            if !conflicts.isEmpty {
                ForEach(conflicts, id: \.self) { c in conflictView(c) }
                if !blocked {
                    Text(WorkMove.backupHint(conflicts))
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                Text("Uncommitted changes stop the move: commit them first. The agent's conversation stays here.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let error {
                ErrorText(error)
            }
            if let checkError {
                ErrorText(checkError)
                Button("Retry check") { Task { await runCheck() } }
                    .buttonStyle(LasagnaButton())
                    .disabled(busy || checking)
            }
            HStack(spacing: 8) {
                if busy || checking {
                    ProgressView().controlSize(.small)
                    Text(busy ? "Moving…" : "Checking \(place)…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                    .disabled(busy)
                if conflicts.isEmpty {
                    Button("Move to \(place)") { move(replace: false) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                        .disabled(!ready)
                } else {
                    Button(WorkMove.replaceTitle(conflicts, at: place)) { move(replace: true) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                        .disabled(!ready || blocked)
                }
            }
        }
        .padding(22)
        .frame(width: 500)
        .background(Palette.card)
        .task { if preview == nil { await runCheck() } }
    }

    private func step(_ symbol: String, _ text: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: symbol).font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 16)
            Text(text).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
        }
    }

    /// One branch in the way: what it is, its newest commits, and what
    /// stops replacing it, if anything.
    private func conflictView(_ c: BranchConflict) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "exclamationmark.triangle").font(.ui(size: 12)).foregroundStyle(Palette.warning).frame(width: 16)
                Text(WorkMove.conflictLine(c, at: place)).font(.ui(size: 13)).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let log = c.log, !log.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(Array(log.enumerated()), id: \.offset) { _, line in
                        Text(line).font(Theme.mono).foregroundStyle(Palette.text2).lineLimit(1).truncationMode(.tail)
                    }
                    if c.unpushed > log.count {
                        Text("and \(c.unpushed - log.count) more").font(Theme.mono).foregroundStyle(Palette.muted)
                    }
                }
                .textSelection(.enabled)
                .padding(8)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.canvas, radius: 8)
                .padding(.leading, 24)
            }
            if let b = c.blocker, !b.isEmpty {
                Text("It can't be replaced: \(b).").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 24)
            }
        }
    }

    private func runCheck() async {
        guard !checking else { return }
        checking = true
        checkError = nil
        defer { checking = false }
        do {
            check = try await store.client.moveCheck(workID, to: machine)
        } catch {
            check = nil
            if !Task.isCancelled { checkError = "Couldn't check the destination. " + error.localizedDescription }
        }
    }

    private func move(replace: Bool) {
        busy = true
        error = nil
        Task {
            do {
                let (moved, backups) = try await store.client.move(workID, to: machine, replace: replace)
                store.mutate { s in
                    s.apply(Event(type: .removed, id: workID))
                    s.applyAnswer(moved)
                }
                store.select(moved.id)
                if !backups.isEmpty { store.notice = WorkMove.backupsNotice(backups, on: machine) }
                await store.refreshSide()
                dismiss()
            } catch {
                self.error = error.localizedDescription
                await runCheck()
            }
            busy = false
        }
    }
}
