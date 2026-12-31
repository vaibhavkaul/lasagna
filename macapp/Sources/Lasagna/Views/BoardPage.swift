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

/// The workshop's one top bar. The sidebar says where you are; this names it
/// and, in a project, switches between its pages.
struct WorkshopBar: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let task = store.workshopTab == .board ? store.boardDetail : nil
        let at = store.shownRoom
        let room = at == nil ? nil : store.workshopRooms.first { $0.id == at }
        Group {
            if let room, room.project != nil {
                ProjectBar(room: room, inTask: task != nil)
            } else {
                HStack(spacing: 10) {
                    SidebarOpener()
                    if task != nil {
                        BackButton(to: room?.title ?? WorkshopTab.board.title)
                    }
                    Text(room?.title ?? store.workshopTab.title).font(.ui(size: 20, weight: .semibold)).foregroundStyle(Palette.text)
                        .lineLimit(1).accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 12)
                    if store.workshopTab == .board, task == nil, room == nil {
                        Button("New project") { store.sheet = .newProject }.buttonStyle(LasagnaButton(kind: .primary)).fixedSize()
                            .help("Talk it through with a lead, who draws the plan (⇧⌘N)")
                    }
                }
                .padding(.horizontal, 24)
                .background {
                    if room != nil, task == nil, store.sheet == nil {
                        Button("") { store.openRoom(nil) }.keyboardShortcut(.cancelAction).opacity(0).accessibilityHidden(true)
                    }
                }
            }
        }
        .frame(height: 72)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }
}

/// Brings the sidebar back, after the window's own buttons.
private struct SidebarOpener: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        if store.sidebarCollapsed {
            HStack(spacing: 4) {
                Spacer().frame(width: 56)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
        }
    }
}

/// From a task back to where it's listed.
private struct BackButton: View {
    @Environment(AppStore.self) private var store
    let to: String

    var body: some View {
        IconButton(symbol: "chevron.left", help: "Back to \(to)") { store.leaveTask() }
            .accessibilityLabel("Back to \(to)")
    }
}

/// A project's bar: its name, the switch between its pages, and what it has
/// cost, where it runs and its chat.
struct ProjectBar: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    /// One of its tasks is open rather than the project.
    var inTask = false
    @AppStorage("roomChat") private var leadChat = false
    @AppStorage("verifierChat") private var verifierChat = true

    var body: some View {
        let project = store.workshopProjects.of(room.id)
        BarLayout {
            HStack(spacing: 6) {
                SidebarOpener()
                if inTask { BackButton(to: room.title) }
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 4) { name.frame(idealWidth: 110); rename }
                    name
                }
            }
            Group { if let project { RoomSwitch(room: room, project: project) } }
            // What gives way when there's little room: the cost, then the
            // machine's name.
            ViewThatFits(in: .horizontal) {
                actions(project, cost: true, machine: true)
                actions(project, cost: false, machine: true)
                actions(project, cost: false, machine: false)
            }
        }
        .padding(.horizontal, 20)
    }

    private var name: some View {
        Text(room.title).font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1).accessibilityAddTraits(.isHeader)
            .help(room.title)
            .onTapGesture(count: 2) { if let p = room.project, !p.isOffline { store.sheet = .renameProject(p.id) } }
    }

    @ViewBuilder private var rename: some View {
        if let p = room.project, !p.isOffline {
            Button { store.sheet = .renameProject(p.id) } label: { Image(systemName: "pencil").font(.ui(size: 12)).foregroundStyle(Palette.muted).frame(width: 24, height: 24).contentShape(Rectangle()) }
                .buttonStyle(.plain).help("Rename this project").accessibilityLabel("Rename this project")
        }
    }

    @ViewBuilder private func actions(_ project: Project?, cost: Bool, machine: Bool) -> some View {
        if let p = room.project {
            HStack(spacing: 8) {
                if cost, case let usd = spent, usd >= 0.01 {
                    Text(CostFormat.usd(usd)).font(.ui(size: 13)).monospacedDigit().foregroundStyle(Palette.muted).fixedSize()
                        .help("What its agents have cost so far")
                }
                RunsOnMenu(project: p, subtasks: project?.subtasks ?? [], machine: project?.machine, named: machine)
                // A task's own page already has its chat.
                if !inTask { chat(p, project) }
            }
        }
    }

    private func chat(_ p: Work, _ project: Project?) -> some View {
        let agent = store.roomAgent(room)
        let lead = agent?.id == p.id
        let on = lead ? $leadChat : $verifierChat
        let shows = on.wrappedValue && !store.planOver
        let who = (agent?.agentName.nonEmpty.map { $0 + ", " } ?? "") + (lead ? "the lead developer" : "the verifier")
        let Who = who.prefix(1).uppercased() + who.dropFirst() + (agent?.agentName.nonEmpty == nil ? "" : ",")
        let working = agent?.isWorking == true
        return Button { on.wrappedValue = !shows; store.planOver = false } label: {
            HStack(spacing: 6) {
                if working { Image(systemName: "lamp.desk.fill").font(.ui(size: 11)).foregroundStyle(Palette.accent) }
                Text(shows ? "Hide chat" : "Chat")
                // It asked you something, which can wait.
                if !shows, agent.flatMap(store.asked) != nil { Circle().fill(Palette.text2).frame(width: 5, height: 5) }
            }
        }
        .buttonStyle(LasagnaButton()).fixedSize()
        .help((working ? "Working now. " : "") + (lead ? "\(Who) runs this project and passes things on to the others" : "\(Who) tests a phase when you ask it to. Tell it what to test, or what you saw."))
        .accessibilityLabel("\(shows ? "Hide the chat" : "Chat") with \(who)" + (working ? ", working" : ""))
    }

    private var spent: Double { room.works.reduce(0) { $0 + (store.cost(of: $1.id)?.usd ?? 0) } }
}

/// Plan and Verify: the switch you use most in a project.
struct RoomSwitch: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project

    var body: some View {
        HStack(spacing: 4) { ForEach(RoomTab.allCases) { tab($0) } }
            .padding(4)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(13)))
            .fixedSize()
    }

    private func tab(_ t: RoomTab) -> some View {
        let on = store.roomTab == t
        let note = switch t {
        case .plan: { let p = store.pulse(room); return p.needs + (p.planWaits ? 1 : 0) }()
        case .verify: project.yours
        }
        return Button { store.showPage(t, of: room.id) } label: {
            HStack(spacing: 8) {
                Image(systemName: t.symbol).font(.ui(size: 15, weight: .medium))
                Text(t.rawValue.capitalized)
                if note > 0 { Text("\(note)").foregroundStyle(on ? Palette.canvas.opacity(0.6) : t == .verify ? Palette.accent : NeedsKind.amber).monospacedDigit() }
            }
            .font(.ui(size: 17, weight: .semibold))
            .foregroundStyle(on ? Palette.canvas : Palette.text2)
            .padding(.horizontal, 12).frame(minWidth: 124).frame(height: 44)
            .background(on ? Palette.text : .clear, in: RoundedRectangle(cornerRadius: Theme.r(9)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
        .accessibilityHint(note == 0 ? "" : t == .verify ? "\(note) left to check" : store.planWaits(room.id) ? "Waits for your answer" : "\(note) need you")
    }
}

/// A name, a switch and actions in one row. The switch keeps its size and
/// sits in the middle, or as near it as the actions let it; the name takes
/// what's left.
struct BarLayout: Layout {
    static let gap: CGFloat = 18
    /// The name's width before the actions shrink for it.
    static let name: CGFloat = 170

    /// Where the switch starts, and the name's width.
    static func place(_ width: CGFloat, middle: CGFloat, actions: CGFloat) -> (middle: CGFloat, name: CGFloat) {
        let x = max(0, min((width - middle) / 2, width - actions - gap - middle))
        return (x, max(0, x - gap))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        CGSize(width: proposal.width ?? 1000, height: proposal.height ?? 72)
    }

    func placeSubviews(in b: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard subviews.count == 3 else { return }
        let middle = subviews[1].sizeThatFits(.unspecified)
        let room = ProposedViewSize(width: max(0, b.width - middle.width - Self.gap * 2 - Self.name), height: b.height)
        let actions = subviews[2].sizeThatFits(room)
        let at = Self.place(b.width, middle: middle.width, actions: actions.width)
        subviews[0].place(at: CGPoint(x: b.minX, y: b.midY), anchor: .leading, proposal: ProposedViewSize(width: at.name, height: b.height))
        subviews[1].place(at: CGPoint(x: b.minX + at.middle, y: b.midY), anchor: .leading, proposal: .unspecified)
        subviews[2].place(at: CGPoint(x: b.maxX, y: b.midY), anchor: .trailing, proposal: room)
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
        RenameAgentButton(work: work)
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
