import AppKit
import SwiftUI

/// The left column: the app's name under the window buttons, search and
/// new work, the works, and completed works and machines at the foot.
struct Sidebar: View {
    @Environment(AppStore.self) private var store
    @FocusState private var searching: Bool

    var body: some View {
        let _ = RenderCount.hit("Sidebar")
        @Bindable var store = store
        VStack(spacing: 0) {
            // The window's buttons sit at the top left; the name goes after them.
            HStack(spacing: 8) {
                Spacer().frame(width: 72)
                LasagnaMark()
                Text("Lasagna")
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

            HStack(spacing: 2) {
                HStack(spacing: 7) {
                    Image(systemName: "magnifyingglass")
                        .font(.ui(size: 12, weight: .medium))
                        .foregroundStyle(Palette.muted)
                    TextField("", text: $store.search, prompt: Text("Search").foregroundStyle(Palette.muted))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 13))
                        .focused($searching)
                }
                .padding(.horizontal, 9)
                .frame(height: 30)
                .background(searching ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(8)))
                IconButton(symbol: "square.and.pencil", help: "New work (⌘N)") { store.sheet = .newWork }
            }
            .padding(.horizontal, 10)
            .padding(.bottom, 6)

            ScrollView {
                LazyVStack(spacing: 2) {
                    ForEach(store.shownWorks) { w in
                        let inWindow = store.isPoppedOut(w.id)
                        WorkRow(work: w, lastActive: store.activity[w.id],
                                selected: !inWindow && w.id == store.selectedID && !store.showWorkflows && !store.showTeammates,
                                inWindow: inWindow)
                            .onTapGesture {
                                // ⌘-click opens it in a window of its own;
                                // one already in its own window comes forward.
                                if NSEvent.modifierFlags.contains(.command) {
                                    store.popOut(w.id)
                                } else {
                                    store.select(w.id)
                                }
                            }
                            .help(w.isOffline ? "\(w.node ?? "That machine") is offline" : "")
                            .contextMenu { WorkMenu(work: w) }
                    }
                }
                .padding(.horizontal, 8)
                .padding(.bottom, 8)
            }
            .scrollIndicators(.never)
            .overlay {
                if store.state.works.isEmpty {
                    if case .live = store.connection {
                        EmptyNote(symbol: "square.stack.3d.up", title: "No works yet", detail: "Start one with ⌘N.")
                    } else {
                        ProgressView().controlSize(.small)
                    }
                } else if store.shownWorks.isEmpty {
                    EmptyNote(symbol: "magnifyingglass", title: "No matches", detail: "Nothing matches “\(store.search)”.")
                }
            }

            Rectangle().fill(Palette.border).frame(height: 1)
            VStack(spacing: 1) {
                UpdateFootRow()
                FootRow(symbol: "checkmark.circle", title: "Completed", help: "Completed works") {
                    Text("\(store.completedCount)").foregroundStyle(Palette.faint)
                } action: { store.sheet = .history }
                FootRow(symbol: WorkflowSymbol.name, title: "Workflows",
                        help: "Workflows · \(store.workflowsOn) on", active: store.showWorkflows) {
                    Text(store.workflowsOn == 0 ? "" : "\(store.workflowsOn) on").foregroundStyle(Palette.faint)
                } action: { store.openWorkflows() }
                FootRow(symbol: TeammateSymbol.name, title: "Teammates",
                        help: "Teammates · how the people you work with review", active: store.showTeammates) {
                    Text(store.teammates.isEmpty ? "" : "\(store.teammates.count)").foregroundStyle(Palette.faint)
                } action: { store.openTeammates() }
                MachinesButton()
                SettingsLink {
                    FootLabel(symbol: "gearshape", title: "Settings", active: false) {
                        Text("⌘,").foregroundStyle(Palette.faint)
                    }
                }
                .buttonStyle(.plain)
                .help("Settings (⌘,)")
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 8)
        }
        .background(Palette.sidebar)
        .onReceive(NotificationCenter.default.publisher(for: .focusSearch)) { _ in searching = true }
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
            pane.showTerminal = false
            pane.editingSummary = true
        }
        .disabled(work.isOffline)
        Button("Add Link…") {
            store.reveal(work.id)
            store.sheet = .addLink(work.id)
        }
        .disabled(work.isOffline)
        Button("Show Terminal") {
            store.reveal(work.id)
            store.pane(for: work.id).showTerminal = true
        }
        .disabled(work.isOffline)
        Button("Open Folder in Finder") { store.openFolder(work) }
            .disabled(work.isRemote || (work.folder ?? "").isEmpty)
        Menu("Get a teammate's take") { TakeMenuItems(work: work) }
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
/// Opens Settings > Machines.
struct MachinesButton: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let _ = RenderCount.hit("MachinesButton")
        let count = max(store.machines.count, store.nodes.count + 1)
        let lowest = store.machines.compactMap(\.stats).min { $0.room < $1.room }
        let warn = store.nodes.contains { $0.connected && !($0.logins ?? []).isEmpty }
        FootRow(symbol: "desktopcomputer", title: "Machines", help: "", active: false) {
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
