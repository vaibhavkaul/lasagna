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
/// the daemon does in one go. A work with uncommitted changes is refused
/// with the daemon's reason.
struct MoveSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    let machine: String
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        let w = store.work(workID)
        VStack(alignment: .leading, spacing: 14) {
            Text("Move this work to \(machine)?").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text(w?.summary ?? workID).font(.ui(size: 14)).foregroundStyle(Palette.text2).lineLimit(3)
            VStack(alignment: .leading, spacing: 8) {
                step("arrow.up.circle", "Its branches are pushed from \(w?.node ?? "this Mac").")
                ForEach(w?.repos ?? [], id: \.name) { r in
                    HStack(spacing: 8) {
                        RepoBadge(name: r.name)
                        Text(r.name).foregroundStyle(Palette.text)
                        if let b = r.branch { Text(b).font(Theme.mono).foregroundStyle(Palette.muted).lineLimit(1) }
                    }
                    .padding(.leading, 24)
                }
                step("desktopcomputer", "It's made again on \(machine) with the same summary, tickets, docs, pin and build box, on worktrees of those branches, and a fresh agent picks it up.")
                step("checkmark.circle", "This copy is completed. Its folder and worktrees stay where they are.")
            }
            .font(.ui(size: 13))
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.canvas, radius: 12)
            Text("Uncommitted changes stop the move: commit them first. The agent's conversation stays here.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            if let error {
                Text(error).foregroundStyle(Palette.danger).font(.ui(size: 12)).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                if busy {
                    ProgressView().controlSize(.small)
                    Text("Moving…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                    .disabled(busy)
                Button("Move to \(machine)") { move() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy || !(w.map(WorkMove.canMove) ?? false))
            }
        }
        .padding(22)
        .frame(width: 500)
        .background(Palette.card)
    }

    private func step(_ symbol: String, _ text: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: symbol).font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 16)
            Text(text).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func move() {
        busy = true
        error = nil
        Task {
            do {
                let moved = try await store.client.move(workID, to: machine)
                store.mutate { s in
                    s.apply(Event(type: "removed", id: workID))
                    s.applyAnswer(moved)
                }
                store.select(moved.id)
                await store.refreshSide()
                dismiss()
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}
