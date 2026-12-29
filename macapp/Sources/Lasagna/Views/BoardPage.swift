import SwiftUI

/// Software workshop: what waits for you, what agents are doing now, and a
/// map of each project. It sits beside the sidebar like every other page.
struct BoardPage: View {
    @Environment(AppStore.self) private var store
    /// The task and kind being stopped for you, while its reason is typed.
    @State private var asking: Asking?

    struct Asking: Identifiable {
        var id: String { work + kind.rawValue }
        var work: String
        var kind: NeedsKind
    }

    var body: some View {
        VStack(spacing: 0) {
            WorkshopBar()
            switch store.workshopTab {
            case .setup: SetupPage()
            case .cost: CostPage()
            case .capacity: CapacityPage()
            case .board:
                if let id = store.boardDetail, let w = store.work(id) {
                    TaskPage(work: w, ask: ask).id(id)
                } else {
                    if let r = store.workshopRooms.first(where: { $0.id == store.workshopRoom }) {
                        RoomPage(room: r).id(r.id)
                    } else {
                        RoomsPage()
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.canvas)
        .task {
            // Costs grow as agents work; reading them again only reads
            // what the transcripts gained.
            while !Task.isCancelled {
                await store.loadCosts()
                await store.loadBoxBudget()
                await store.refreshMachines()
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .sheet(item: $asking) { a in
            NeedsReasonSheet(asking: a)
        }
    }

    private func ask(_ work: String, _ kind: NeedsKind) {
        asking = Asking(work: work, kind: kind)
    }
}

/// The workshop's top bar: where you are, and its other pages.
struct WorkshopBar: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let room = store.workshopRooms.first { $0.id == store.workshopRoom }
        let inside = store.workshopTab == .board && (store.boardDetail != nil || room != nil)
        let up = store.boardDetail != nil ? room?.title ?? "All rooms" : "All rooms"
        HStack(spacing: 4) {
            if store.sidebarCollapsed {
                Spacer().frame(width: 60)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
            if inside {
                Button {
                    if store.boardDetail != nil { store.boardDetail = nil } else { store.workshopRoom = nil }
                } label: {
                    Label(up, systemImage: "chevron.left")
                        .font(.ui(size: 13)).foregroundStyle(Palette.text)
                        .frame(height: 30).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                // Beside a chat, Esc belongs to its composer.
                .keyboardShortcut(store.sheet == nil && store.boardDetail == nil && room?.project == nil ? .cancelAction : nil)
                .help("Back to \(up)")
            } else {
                Text("Workshop").font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
            }
            Spacer(minLength: 12)
            ForEach(WorkshopTab.allCases) { t in tab(t) }
        }
        .padding(.horizontal, 24)
        .frame(height: Theme.topBar)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    private func tab(_ t: WorkshopTab) -> some View {
        let active = store.workshopTab == t
        return Button {
            if active { store.openRoom(nil) }
            store.workshopTab = t
        } label: {
            HStack(spacing: 5) {
                Text(t.title)
                if t == .setup, store.setupWaiting > 0 {
                    Text("\(store.setupWaiting)").foregroundStyle(NeedsKind.amber)
                }
            }
            .font(.ui(size: 12.5, weight: active ? .semibold : .regular))
            .foregroundStyle(active ? Palette.text : Palette.muted)
            .padding(.horizontal, 10).padding(.vertical, 5)
            .background(active ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(active ? .isSelected : [])
    }
}

/// A task's right-click menu on the board.
struct TaskMenu: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let ask: (String, NeedsKind) -> Void

    var body: some View {
        Button("Details") { store.boardDetail = work.id }
        Button("Open Chat") { store.select(work.id) }
        Button("Open in New Window") { store.popOut(work.id) }
        Divider()
        Menu("Move to") {
            ForEach(BoardStage.allCases) { s in
                Button(s.title) { store.moveTask(work.id, to: s) }
                    .disabled(store.needs(work.id) == nil && store.boardStage(work) == s)
            }
        }
        if store.needs(work.id) != nil {
            if store.needs(work.id)?.kind == .plan, store.workshopProjects.of(work.id) != nil {
                Button("See the Plan") { store.openRoom(work.id) }
            } else {
                Button("Unblock") { store.unblock(work.id) }
            }
        } else {
            Menu("Needs you") {
                ForEach(NeedsKind.allCases) { k in
                    Button(k.menuTitle) { ask(work.id, k) }
                }
            }
        }
    }
}

/// Asks what a task needs before stopping it for you.
struct NeedsReasonSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let asking: BoardPage.Asking
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(asking.kind.title).font(.ui(size: 15, weight: .semibold))
            Text(asking.kind.prompt).font(.ui(size: 12)).foregroundStyle(Palette.muted)
            TextField("In one sentence", text: $reason, axis: .vertical)
                .lineLimit(2...4)
                .textFieldStyle(.roundedBorder)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Stop for me") {
                    store.stopForYou(asking.work, kind: asking.kind, reason: reason.trimmingCharacters(in: .whitespacesAndNewlines))
                    dismiss()
                }
                .keyboardShortcut(.defaultAction)
                .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(20)
        .frame(width: 420)
    }
}
