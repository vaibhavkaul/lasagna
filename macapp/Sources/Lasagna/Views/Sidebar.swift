import AppKit
import SwiftUI

/// The left column: the app's name under the window buttons, search and
/// new work, the works, and completed works and machines at the foot.
struct Sidebar: View {
    @Environment(AppStore.self) private var store
    @FocusState private var searching: Bool

    var body: some View {
        let _ = RenderCount.hit("Sidebar")
        // In the workshop it lists the projects, not your other tasks.
        let shop = store.mainPage == .board
        VStack(spacing: 0) {
            // The window's buttons sit at the top left; the name goes after them.
            HStack(spacing: 8) {
                Spacer().frame(width: 65)
                LasagnaMark()
                Text("Lasagna")
                    .lineLimit(1).minimumScaleFactor(0.8)
                    .font(.ui(size: 14, weight: .semibold))
                    .foregroundStyle(Palette.titleFG ?? Palette.text)
                Spacer()
                IconButton(symbol: "sidebar.left", help: "Hide Sidebar (⌃⌘S)") { store.toggleSidebar() }
                    .padding(.trailing, 8)
            }
            .frame(height: Theme.topBar)
            // A theme with a title bar (Windows) colours the header the
            // window's buttons sit in.
            .titleBar()
            .padding(.bottom, Palette.titleBG == nil ? 0 : 8)

            if shop { ShopSidebar() } else { tasks }

            Rectangle().fill(Palette.border).frame(height: 1)
            VStack(spacing: 1) {
                UpdateFootRow()
                if !shop && !store.use.isEveryday {
                    FootRow(symbol: "rectangle.split.3x1", title: "Workshop", help: "The software workshop", active: false) {
                        Text(store.needsYouCount == 0 ? "" : "Needs you \(store.needsYouCount)").foregroundStyle(NeedsKind.amber)
                    } action: { store.openBoard() }
                }
                FootRow(symbol: "checkmark.circle", title: "Completed", help: "Completed tasks", active: store.mainPage == .completed) {
                    Text("\(store.completedCount)").foregroundStyle(Palette.faint)
                } action: { store.openCompleted() }
                FootRow(symbol: WorkflowSymbol.name, title: "Workflows",
                        help: "Workflows · \(store.workflowsOn) on", active: store.showWorkflows) {
                    Text(store.workflowsOn == 0 ? "" : "\(store.workflowsOn) on").foregroundStyle(Palette.faint)
                } action: { store.openWorkflows() }
                // In the workshop, Capacity has the machines.
                if !shop { MachinesButton() }
                FootRow(symbol: TeammateSymbol.name, title: "Review profiles",
                        help: "Review profiles · simulations of how the people you work with review", active: store.showTeammates) {
                    Text(store.teammates.isEmpty ? "" : "\(store.teammates.count)").foregroundStyle(Palette.faint)
                } action: { store.openTeammates() }
                FootRow(symbol: "gearshape", title: "Settings", help: "Settings (⌘,)", active: store.mainPage == .settings) {
                    Text("⌘,").foregroundStyle(Palette.faint)
                } action: { store.openSettings() }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 8)
        }
        .background {
            Palette.sidebar
            if Palette.newsprint { Newsprint().opacity(0.21) }
        }
        .onReceive(NotificationCenter.default.publisher(for: .focusSearch)) { _ in searching = true }
    }

    /// Search, new task, and your tasks by area or priority.
    @ViewBuilder private var tasks: some View {
        @Bindable var store = store
            HStack(spacing: 2) {
                HStack(spacing: 7) {
                    Image(systemName: "magnifyingglass")
                        .font(.ui(size: 12, weight: .medium))
                        .foregroundStyle(Palette.muted)
                    TextField("", text: $store.search, prompt: Text("Search").foregroundStyle(Palette.muted))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 13))
                        .focused($searching)
                        .accessibilityLabel("Search tasks")
                }
                .padding(.horizontal, 9)
                .frame(height: 30)
                .background(searching ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(8)))
                IconButton(symbol: "rectangle.stack.badge.plus", help: "New area") { store.openAreaEditor() }
                    .accessibilityLabel("New area")
                IconButton(symbol: "square.and.pencil", help: "New task (⌘N)") { store.sheet = .newWork }
                    .accessibilityLabel("New task")
                    .contextMenu {
                        Button("New Task…") { store.sheet = .newWork }
                        Button("New Project…") { store.sheet = .newProject }
                    }
            }
            .padding(.horizontal, 10)
            .padding(.bottom, 6)

            // The list reads only the works' ids: a status change redraws
            // that work's row alone.
            let ids = store.shownIDs
            let pageOpen = store.mainPage != .work
            ScrollViewReader { proxy in
                ScrollView {
                    if store.search.isEmpty {
                        // Pinned works on top, then Unsorted and the areas.
                        VStack(spacing: 10) {
                            if !store.pinnedIDs.isEmpty {
                                LazyVStack(spacing: 2) {
                                    ForEach(store.pinnedIDs, id: \.self) { id in row(id, pageOpen: pageOpen) }
                                }
                            }
                            AreaList(pageOpen: pageOpen)
                            Color.clear.frame(height: 0).id(Self.listEnd)
                        }
                        .padding(.horizontal, 8)
                        .padding(.bottom, 8)
                    } else {
                        LazyVStack(spacing: 2) {
                            ForEach(store.workshopProjects.nested(ids), id: \.self) { id in row(id, pageOpen: pageOpen) }
                        }
                        .padding(.horizontal, 8)
                        .padding(.bottom, 8)
                    }
                }
                .onChange(of: store.areaEditor) { _, e in
                    // The new area editor opens at the list's end.
                    if let e, e.id == nil { proxy.scrollTo(Self.listEnd, anchor: .bottom) }
                }
            }
            .scrollIndicators(.never)
            .overlay {
                if store.sidebarIDs.isEmpty && store.areas.list.isEmpty && store.areaEditor == nil {
                    if case .live = store.connection {
                        EmptyNote(symbol: "square.stack.3d.up", title: "No tasks yet", detail: "Start one with ⌘N.")
                    } else {
                        ProgressView().controlSize(.small)
                    }
                } else if !store.search.isEmpty && ids.isEmpty {
                    EmptyNote(symbol: "magnifyingglass", title: "No matches", detail: "Nothing matches “\(store.search)”.")
                }
            }
    }

    private static let listEnd = "sidebar-end"

    private func row(_ id: String, pageOpen: Bool) -> some View {
        let inWindow = store.isPoppedOut(id)
        return SidebarRow(id: id, selected: !inWindow && id == store.selectedID && !pageOpen, inWindow: inWindow)
    }
}

/// One work in the sidebar list, read from its slot: it redraws when that
/// work changes, not when any work does.
struct SidebarRow: View {
    @Environment(AppStore.self) private var store
    let id: String
    let selected: Bool
    let inWindow: Bool
    /// The sidebar groups by priority: show the work's area, not its
    /// priority chip.
    var byPriority = false

    var body: some View {
        let slot = store.slot(id)
        // Always one view (a ZStack), so the lazy list can count its rows
        // without building them.
        ZStack {
            if let w = slot.work {
                let _ = slot.ageTick
                row(w)
            }
        }
    }

    /// A project and its subtasks share a colour bar; subtasks sit indented
    /// under it.
    private func row(_ w: Work) -> some View {
        let projects = store.workshopProjects
        let sub = projects.parent(of: w.id) != nil
        let color = projects.owner(of: w.id).map { AreaColor.color(Projects.color(of: $0.id)) }
        return content(w)
            .padding(.leading, sub ? 12 : 0)
            .overlay(alignment: .leading) {
                if let color {
                    Rectangle().fill(color).frame(width: 2)
                        .padding(.leading, sub ? 8 : 1).padding(.vertical, 2)
                }
            }
    }

    private func content(_ w: Work) -> some View {
            WorkRow(work: w, lastActive: store.slot(id).lastActiveUntracked, selected: selected, inWindow: inWindow,
                    cloud: WorkRow.cloudLine(w, store: store), branches: store.use.show.branches,
                    priority: byPriority ? nil : store.areas.priority(of: w.id),
                    area: byPriority ? rowArea(w.id) : nil)
                .onTapGesture {
                    // ⌘-click opens it in a window of its own;
                    // one already in its own window comes forward.
                    if NSEvent.modifierFlags.contains(.command) {
                        store.popOut(w.id)
                    } else {
                        store.select(w.id)
                    }
                }
                .help(store.asleepMachine(for: w) != nil ? "\(w.node ?? "Its machine") is asleep: sending it a message wakes it"
                      : w.isOffline ? "\(w.node ?? "That machine") is offline" : "")
                .contextMenu { WorkMenu(work: w) }
                .overlay(alignment: .bottomTrailing) {
                    IntakeFlag(workID: w.id).padding(.trailing, 10).padding(.bottom, 6)
                }
    }
}

extension SidebarRow {
    private func rowArea(_ id: String) -> WorkRow.RowArea? {
        let a = store.areas.area(of: id)
        return store.areas.list.first { $0.id == a }.map { WorkRow.RowArea(name: $0.name, color: $0.color) }
    }
}

/// A work's right-click menu in the sidebar.
struct WorkMenu: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if store.isPoppedOut(work.id) {
            Button("Show Window") { store.focusWorkWindow(work.id) }
            Button("Move Back to Main Window") { store.popIn(work.id) }
        } else {
            Button("Open in New Window") { store.popOut(work.id) }
        }
        Divider()
        Button(work.isPinned ? "Unpin" : "Pin to Top") { store.pin(work.id, !work.isPinned) }
            .disabled(work.isOffline)
        Divider()
        Button("Edit Summary") {
            store.reveal(work.id)
            let pane = store.pane(for: work.id)
            pane.setTerminal(false, for: work)
            pane.editingSummary = true
        }
        .disabled(work.isOffline)
        RenameAgentButton(work: work)
        Button("Add Link…") {
            store.reveal(work.id)
            store.sheet = .addLink(work.id)
        }
        .disabled(work.isOffline)
        if work.supportsChat {
            Button("Show Terminal") {
                store.reveal(work.id)
                store.pane(for: work.id).setTerminal(true, for: work)
            }
            .disabled(work.isOffline)
        }
        Button("Open Folder in Finder") { store.openFolder(work) }
            .disabled(work.isRemote || (work.folder ?? "").isEmpty)
        if work.hasClaudeControls {
            Menu("Get a review profile's take") { TakeMenuItems(work: work) }
            PairMenuItems(work: work)
            ReviewMenuItems(work: work)
        }
        if !work.isRemote && store.stages.of(work.id) == nil {
            Divider()
            IntakeMenuItems(work: work)
        }
        Divider()
        PriorityMenuItems(work: work)
        AreaMenuItems(work: work)
        Divider()
        MoveMenuItems(work: work)
        Button("Complete…") { store.sheet = .complete(work.id) }
            .disabled(work.isOffline)
    }
}

/// Lasagna's mark: three layers.
struct LasagnaMark: View {
    var body: some View {
        VStack(spacing: 1.5) {
            Pill().fill(Palette.brand).frame(width: 14, height: 3)
            Pill().fill(Palette.pasta).frame(width: 14, height: 3)
            Pill().fill(Palette.brand).frame(width: 14, height: 3)
        }
        .frame(width: 16, height: 16)
    }
}

/// A centred icon, title and line, for empty lists and panes.
struct EmptyNote: View {
    let symbol: String
    let title: String
    var detail = ""

    var body: some View {
        VStack(spacing: 6) {
            Image(systemName: symbol)
                .font(.ui(size: 20, weight: .light))
                .foregroundStyle(Palette.faint)
                .padding(.bottom, 4)
            Text(title).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
            if !detail.isEmpty {
                Text(detail).font(.ui(size: 12)).foregroundStyle(Palette.muted).multilineTextAlignment(.center)
            }
        }
        .padding(24)
    }
}

/// The machines at the sidebar's foot: how many, with a dot coloured by
/// the one with the least room, amber when a machine's login ran out.
/// Opens the Machines page in the main window.
struct MachinesButton: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let _ = RenderCount.hit("MachinesButton")
        let count = max(store.machines.count, store.nodes.count + 1)
        let lowest = store.machines.compactMap(\.stats).min { $0.room < $1.room }
        let warn = store.nodes.contains { $0.connected && !($0.logins ?? []).isEmpty }
        FootRow(symbol: "desktopcomputer", title: "Machines", help: "", active: store.mainPage == .machines) {
            HStack(spacing: 5) {
                Circle()
                    .fill(warn ? Palette.warning : RoomHint(lowest).color)
                    .frame(width: 6, height: 6)
                Text("\(count)").foregroundStyle(Palette.faint)
            }
        } action: { store.showMachines() }
        .help("Machines (⇧⌘M)" + (warn ? ": a machine's login ran out" : ""))
        .task { await store.refreshMachines() }
    }
}

/// The symbol Workflows uses everywhere: steps joined into a flow.
enum WorkflowSymbol {
    static let name = "point.3.connected.trianglepath.dotted"
}

/// One row of the sidebar's foot: an icon, its name, and a detail at the
/// end (a count, a status dot or a shortcut).
struct FootLabel<Trailing: View>: View {
    let symbol: String
    let title: String
    let active: Bool
    @ViewBuilder let trailing: () -> Trailing
    @State private var hover = false

    var body: some View {
        HStack(spacing: 9) {
            Image(systemName: symbol)
                .font(.ui(size: 13, weight: .medium))
                .foregroundStyle(active ? Palette.text : Palette.muted)
                .frame(width: 18)
            Text(title)
                .foregroundStyle(active ? Palette.text : Palette.text2)
            Spacer(minLength: 6)
            trailing().font(.ui(size: 12))
        }
        .font(.ui(size: 13, weight: active ? .semibold : .regular))
        .padding(.horizontal, 10)
        .frame(height: 30)
        .background(RoundedRectangle(cornerRadius: Theme.r(8)).fill(active ? Palette.raised : (hover ? Palette.hover : Color.clear)))
        .contentShape(Rectangle())
        .onHover { hover = $0 }
    }
}

/// A clickable FootLabel.
struct FootRow<Trailing: View>: View {
    let symbol: String
    let title: String
    var help: String = ""
    var active: Bool = false
    @ViewBuilder let trailing: () -> Trailing
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            FootLabel(symbol: symbol, title: title, active: active, trailing: trailing)
        }
        .buttonStyle(.plain)
        .help(help)
        .accessibilityLabel(title)
    }
}
