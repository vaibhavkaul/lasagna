import AppKit
import Foundation
import Observation

/// One work's chat as far as it was loaded: the newest page first, older
/// pages as the user scrolls up, and live items from events.
struct ChatThread: Equatable {
    var items: [ChatItem] = []
    /// Pages further back start from here; nil when there is nothing older.
    var cursor: String?
    var loaded = false
    var error: String?

    /// Puts items from an event in: a known item is replaced (a group of
    /// tool calls grew), a new one goes at the end.
    mutating func merge(_ new: [ChatItem]) {
        for item in new {
            if let i = items.firstIndex(where: { $0.id == item.id }) {
                items[i] = item
            } else {
                items.append(item)
            }
        }
    }

    /// Puts an older page in front.
    mutating func prepend(_ page: ChatPage) {
        let known = Set(items.map(\.id))
        items = page.items.filter { !known.contains($0.id) } + items
        cursor = page.cursor.isEmpty ? nil : page.cursor
    }
}

/// What the app knows, and how each event changes it. Kept apart from the
/// store's actions so it can be tested without a daemon.
struct StoreState: Equatable {
    var works: [Work] = []
    var chats: [String: ChatThread] = [:]
    var prompts: [String: Prompt] = [:]
    /// What each work's build box is doing for it now.
    var boxes: [String: BoxActivity] = [:]

    mutating func apply(_ ev: Event) {
        switch ev.type {
        case "snapshot":
            works = ev.works ?? []
            let ids = Set(works.map(\.id))
            prompts = prompts.filter { ids.contains($0.key) }
        case "created", "updated":
            guard let w = ev.work else { return }
            if let i = works.firstIndex(where: { $0.id == w.id }) {
                works[i] = w
            } else {
                works.append(w)
            }
        case "removed":
            guard let id = ev.id else { return }
            works.removeAll { $0.id == id }
            chats[id] = nil
            prompts[id] = nil
            boxes[id] = nil
        case "status":
            guard let id = ev.id, let i = works.firstIndex(where: { $0.id == id }) else { return }
            works[i].status = ev.status ?? works[i].status
            works[i].statusDetail = ev.detail
        case "chat":
            // A chat not opened yet loads whole when it is.
            guard let id = ev.id, var t = chats[id], t.loaded else { return }
            t.merge(ev.items ?? [])
            chats[id] = t
        case "box":
            guard let id = ev.id else { return }
            boxes[id] = (ev.boxActivity?.isBusy ?? false) ? ev.boxActivity : nil
        case "prompt":
            guard let id = ev.id else { return }
            if let p = ev.prompt, !p.isEmpty {
                prompts[id] = p
            } else {
                prompts[id] = nil
            }
        default:
            break // a newer daemon's event
        }
    }

    /// The sidebar's order: pinned works first, then the rest in the rail's
    /// order. A work's status doesn't move it, so the list stays put.
    static func sidebarOrder(_ works: [Work]) -> [Work] {
        works.filter(\.isPinned) + works.filter { !$0.isPinned }
    }

    /// The files each turn of a chat edited, by the id of the turn's last
    /// item: where its card goes. A turn runs from one thing the user said
    /// to the next. Edits by a turn's subagents count too.
    static func turnChanges(_ items: [ChatItem]) -> [String: [FileChange]] {
        var out: [String: [FileChange]] = [:]
        var files: [FileChange] = []
        var last: String?
        func close() {
            if let last, !files.isEmpty { out[last] = files }
            files = []
        }
        func add(_ c: ChatCall) {
            if let path = c.path, !path.isEmpty, c.ok {
                if let i = files.firstIndex(where: { $0.path == path }) {
                    files[i].added += c.added ?? 0
                    files[i].removed += c.removed ?? 0
                } else {
                    files.append(FileChange(path: path, added: c.added ?? 0, removed: c.removed ?? 0))
                }
            }
            for sub in c.agent?.calls ?? [] { add(sub) }
        }
        for item in items {
            if item.kind == ChatKind.user { close() }
            for c in item.calls ?? [] { add(c) }
            last = item.id
        }
        close()
        return out
    }

    /// When the agent started on the turn it is working on: when the user
    /// last said something.
    static func turnStart(_ items: [ChatItem]) -> Date? {
        items.last { $0.kind == ChatKind.user }?.date
    }

    /// Works whose summary, tickets, repos or PRs match the search: the
    /// sidebar's search and the ⌘K switcher.
    static func filter(_ works: [Work], _ query: String) -> [Work] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return works }
        return works.filter { w in
            var hay = [w.summary, w.id] + w.repoNames
            for t in w.tickets ?? [] { hay += [t.key, t.title ?? ""] }
            for (_, p) in w.allPRs { hay += ["#\(p.number)", p.title ?? "", p.url] }
            return hay.contains { $0.lowercased().contains(q) }
        }
    }
}

/// One file a turn edited, with the lines it added and removed.
struct FileChange: Hashable {
    var path: String
    var added: Int
    var removed: Int
}

enum SheetKind: Identifiable, Equatable {
    case newWork
    case complete(String)
    case history
    case addLink(String)
    case diff(String)
    case ship(String)
    /// Moving a work to the named machine.
    case move(String, String)

    var id: String {
        switch self {
        case .newWork: return "new"
        case .complete(let id): return "complete-" + id
        case .history: return "history"
        case .addLink(let id): return "link-" + id
        case .diff(let id): return "diff-" + id
        case .ship(let id): return "ship-" + id
        case .move(let id, let machine): return "move-" + id + "-" + machine
        }
    }
}

@Observable
@MainActor
final class AppStore {
    var state = StoreState()
    var selectedID: String?
    var connection: EventStream.State = .connecting
    /// Set once the event stream has been live: from then on, losing it
    /// shows the reconnecting banner rather than a blank wait.
    var everLive = false
    /// The ⌘K quick switcher is open.
    var showSwitcher = false
    /// The sidebar's and the details panel's widths, as last dragged.
    var sidebarWidth = PaneWidth.sidebar.load() {
        didSet { PaneWidth.sidebar.save(sidebarWidth) }
    }
    var detailsWidth = PaneWidth.details.load() {
        didSet { PaneWidth.details.save(detailsWidth) }
    }
    /// Each work's half-typed message.
    @ObservationIgnored var drafts = Drafts()
    /// Set while the daemon can't be reached: the app shows its offline
    /// state.
    var daemonDown = false
    var nodes: [Node] = []
    /// This machine and the joined ones, with how much room each has.
    /// Empty until loaded, or from a daemon too old to say.
    var machines: [Machine] = []
    /// Cloud providers and whether each is set up (Settings > Providers).
    var providers: [Provider] = []
    var completedCount = 0
    var search = ""
    /// The main window's chat-or-terminal, summary editing and details
    /// panel. Each pop-out has a pane of its own.
    let main = WorkPane()
    var showTerminal: Bool {
        get { main.showTerminal }
        set { main.showTerminal = newValue }
    }
    var showDetails: Bool {
        get { main.showDetails }
        set { main.showDetails = newValue }
    }
    var editingSummary: Bool {
        get { main.editingSummary }
        set { main.editingSummary = newValue }
    }
    var sheet: SheetKind?

    /// Works open in windows of their own, in the order they popped out. A
    /// work is never in two places: the main window doesn't show these.
    var popouts: [String] = []
    /// Each pop-out's pane, by work.
    @ObservationIgnored var popoutPanes: [String: WorkPane] = [:]
    /// Each pop-out's window, once it is up, and the frame it opens at.
    @ObservationIgnored var popoutWindows: [String: WeakWindow] = [:]
    @ObservationIgnored var popoutFrames: [String: CGRect] = [:]
    /// Opens a work's own window; set by the main window.
    @ObservationIgnored var openWorkWindow: ((String) -> Void)?
    /// Set once the pop-outs saved last time were looked at, so they
    /// aren't written over before then.
    @ObservationIgnored var restoredWorkWindows = false
    /// Set while the app quits: its windows closing don't pop works back in.
    @ObservationIgnored var terminating = false
    @ObservationIgnored var savedWindows = SavedWorkWindows()
    /// The last action's error, shown over the chat until dismissed.
    var error: String?
    /// A line of news about the last action, such as the PR it opened.
    var notice: String?
    /// Each work's model and permission mode, as last read.
    var agentStates: [String: AgentState] = [:]
    /// Set while the mode is being changed: Shift+Tab, one press at a time.
    var changingMode = false
    /// Each work's diff, as last loaded.
    var diffs: [String: Diff] = [:]
    /// Works with a PR request waiting on the user's OK.
    var shipping: Set<String> = []
    var startingDaemon = false
    /// When each work last did something the app heard of.
    var activity: [String: Date] = [:]

    /// The workflows, how many are on, and the lists their menus offer.
    var workflows: [Workflow] = []
    var workflowsOn = 0
    var catalog = WorkflowCatalog.standard
    /// The Workflows page fills the main area instead of a work.
    var showWorkflows = false
    /// A rule the Workflows page scrolls to and opens for editing.
    var revealRule: String?
    /// Ask-first firings being run or skipped now.
    var decidingRuns: Set<String> = []

    /// Teammates, and the Teammates page (with a profile open, by login).
    var teammates: [Teammate] = []
    var showTeammates = false
    var openTeammate: String?
    /// Avatars as loaded, by login.
    var avatars: [String: NSImage] = [:]
    @ObservationIgnored var avatarLoads: Set<String> = []
    /// Each work's likely reviewers, as last loaded.
    var reviewers: [String: WorkReviewers] = [:]
    /// Takes whose card buttons are busy.
    var busyTakes: Set<String> = []
    /// The sidebar is folded away; its width is kept for when it opens.
    var sidebarCollapsed = UserDefaults.standard.bool(forKey: AppStore.sidebarKey) {
        didSet { if remembersSidebar { UserDefaults.standard.set(sidebarCollapsed, forKey: AppStore.sidebarKey) } }
    }
    static let sidebarKey = "sidebarCollapsed"
    /// Off for previews, which don't keep what they change.
    @ObservationIgnored var remembersSidebar = true

    /// Updates: what the daemon says, and the update window.
    let updates: UpdateController

    let settings = AppSettings()
    @ObservationIgnored private(set) var client: DaemonClient

    init(client: DaemonClient = DaemonClient()) {
        self.client = client
        self.updates = UpdateController(client: client)
    }
    @ObservationIgnored private var events: EventStream?
    @ObservationIgnored private var notifier: Notifier?
    @ObservationIgnored private var hotKey: HotKey?
    @ObservationIgnored private var launched = false
    /// Opens the main window again after it was closed; set by the window.
    @ObservationIgnored var openMainWindow: (() -> Void)?
    /// Opens the Settings window; set by the main window.
    @ObservationIgnored var openSettingsWindow: (() -> Void)?

    /// Settings, on the Machines tab, with this Mac chosen (⇧⌘M, the
    /// sidebar's machine count, the menu).
    func showMachines() {
        UserDefaults.standard.set(SettingsTab.machines, forKey: SettingsTab.key)
        UserDefaults.standard.set(MachinesSelection.thisMac, forKey: MachinesSelection.key)
        if let open = openSettingsWindow {
            open()
        } else {
            NSApp.sendAction(Selector(("showSettingsWindow:")), to: nil, from: nil)
        }
        NSApp.activate(ignoringOtherApps: true)
    }

    /// Works waiting on the user, for the menu bar and the dock.
    var waiting: [Work] { works.filter { $0.waitsOnUser && !$0.isOffline } }

    var works: [Work] { StoreState.sidebarOrder(state.works) }
    var shownWorks: [Work] { StoreState.filter(works, search) }
    var selected: Work? { state.works.first { $0.id == selectedID } }

    func work(_ id: String) -> Work? { state.works.first { $0.id == id } }
    func thread(_ id: String) -> ChatThread { state.chats[id] ?? ChatThread() }
    func prompt(_ id: String) -> Prompt? { state.prompts[id] }

    // MARK: connection

    /// Starts the app's side of things once: notifications, the hotkey, the
    /// update check, and the daemon itself when it isn't running and
    /// Settings says to start it. Then connects.
    func launch() {
        guard !launched else { return }
        launched = true
        // The look cached from last time, until the daemon says.
        ThemeStore.applyMode(ThemeStore.shared.mode)
        notifier = Notifier { [weak self] action in self?.perform(action) }
        notifier?.requestPermission()
        hotKey = HotKey { [weak self] in self?.bringForward() }
        registerHotKey()
        Task {
            if settings.startDaemon, (try? await client.health()) == nil {
                try? DaemonLauncher.start(home: client.config.home)
                for _ in 0..<25 {
                    try? await Task.sleep(nanoseconds: 200_000_000)
                    if (try? await DaemonClient().health()) != nil { break }
                }
            }
            connect()
        }
    }

    @discardableResult
    func registerHotKey() -> Bool { hotKey?.register(settings.hotKey) ?? false }

    /// Brings the main window to the front, opening it again if it was
    /// closed.
    func bringForward() {
        NSApp?.activate(ignoringOtherApps: true)
        if let w = NSApp?.windows.first(where: { $0.identifier?.rawValue.hasPrefix("main") == true && $0.isVisible }) {
            w.makeKeyAndOrderFront(nil)
        } else {
            openMainWindow?()
        }
    }

    /// Shows a work wherever it is: its own window when it has one, else
    /// the main window with it selected (notifications, the menu bar).
    func reveal(_ id: String) {
        if popouts.contains(id) {
            focusWorkWindow(id)
        } else {
            bringForward()
            if !id.isEmpty { select(id) }
        }
    }

    func connect() {
        events?.stop()
        let stream = EventStream(
            client: { [weak self] in
                let c = DaemonClient()
                Task { @MainActor in
                    self?.client = c
                    self?.updates.client = c
                }
                return c
            },
            onEvent: { [weak self] ev in self?.enqueue(ev) },
            onState: { [weak self] st in self?.connectionChanged(st) })
        events = stream
        stream.start()
    }

    func retry() { events?.retryNow() }

    /// The daemon was reached before and the live stream is down now: the
    /// window says so and keeps trying, instead of looking stuck.
    var reconnecting: Bool {
        everLive && !daemonDown && connection != .live
    }

    /// Reads the machine's look from the daemon. A daemon from before
    /// themes has none, and the app keeps what it had (Lasagna at first).
    func loadAppearance() async {
        if let a = try? await client.appearance() { ThemeStore.shared.apply(a) }
    }

    /// Changes the machine's look; every UI on it follows.
    func setAppearance(mode: String? = nil, theme: String? = nil) async throws {
        ThemeStore.shared.apply(try await client.setAppearance(mode: mode, theme: theme))
    }

    private func connectionChanged(_ st: EventStream.State) {
        connection = st
        switch st {
        case .live:
            daemonDown = false
            everLive = true
            Task { await refreshSide() }
            Task { await loadWorkflows() }
            // Chats missed events while away: each loads again when opened.
            for id in state.chats.keys { state.chats[id]?.loaded = false }
            Task { await loadAppearance() }
            for id in [selectedID].compactMap({ $0 }) + popouts {
                // Missed while away: load the chat again.
                state.chats[id]?.loaded = false
                Task { await loadChat(id); await loadPrompt(id) }
            }
        case .down:
            Task {
                do {
                    try await client.health()
                } catch {
                    daemonDown = true
                }
            }
        case .connecting:
            break
        }
    }

    /// Takes an event from the live stream.
    func enqueue(_ ev: Event) { receive(ev) }

    func receive(_ ev: Event) {
        let before = state
        state.apply(ev)
        if ev.type == "nodes" {
            Task { await refreshSide() }
        }
        if ev.type == "update" || ev.type == "snapshot" { Task { await updates.refresh() } }
        if ev.type == "workflows", let l = ev.workflows { applyWorkflows(l) }
        if ev.type == "teammates", let l = ev.teammates { applyTeammates(l) }
        if ev.type == "snapshot" { Task { await loadTeammates() } }
        if ev.type == "notify", let n = ev.notice {
            notifier?.post(n, workTitle: n.work.flatMap { work($0)?.summary }, front: front, settings: settings)
        }
        if ev.type == "appearance", let a = ev.appearance {
            ThemeStore.shared.apply(a)
            if ThemeStore.shared.current == nil { Task { await loadAppearance() } }
        }
        if state != before {
            notifier?.apply(NoteDiff.between(before, state, oldNodes: nodes, newNodes: nodes, front: front),
                            settings: settings)
            updateDock()
        }
        if let id = ev.id ?? ev.work?.id, ["status", "chat", "prompt", "updated"].contains(ev.type) {
            activity[id] = Date()
        }
        if ev.type == "snapshot" || ev.type == "removed" { closeGoneWorkWindows(before: before) }
        if ev.type == "snapshot", !restoredWorkWindows { restoreWorkWindows() }
        if ev.type == "snapshot", selectedID == nil || !state.works.contains(where: { $0.id == selectedID }) {
            selectedID = firstInMain
            if let id = selectedID { Task { await opened(id) } }
        }
        if ev.type == "removed", ev.id == selectedID {
            selectedID = firstInMain
        }
        if ev.type == "removed", let id = ev.id { drafts.clear(id) }
        if ev.type == "snapshot" { drafts.keep(only: Set(state.works.map(\.id))) }
        if ev.type == "status", let id = ev.id, isShowing(id), ev.status == Status.needsInput, state.prompts[id] == nil {
            Task { await loadPrompt(id) }
        }
        if ev.type == "status", let id = ev.id, isShowing(id), !changingMode {
            // A turn's start or end can change the model or the mode.
            Task { await loadAgentState(id) }
        }
    }

    /// The work in front of the user while the app is active: the key
    /// pop-out's, else the main window's. It gets no notification.
    var front: String? {
        guard let app = NSApp, app.isActive else { return nil }
        if let key = app.keyWindow, let id = popoutWindows.first(where: { $0.value.window === key })?.key {
            return id
        }
        return selectedID
    }

    /// The work is on screen somewhere: selected in the main window or in
    /// a window of its own.
    func isShowing(_ id: String) -> Bool { id == selectedID || popouts.contains(id) }

    /// The first work the main window can show.
    private var firstInMain: String? { works.first { !popouts.contains($0.id) }?.id }

    func updateDock() {
        let n = waiting.count
        NSApp.dockTile.badgeLabel = n > 0 ? String(n) : nil
    }

    func refreshSide() async {
        let before = nodes
        nodes = (try? await client.nodes()) ?? []
        updates.offerMachines(nodes)
        if before != nodes {
            notifier?.apply(NoteDiff.between(state, state, oldNodes: before, newNodes: nodes, front: front),
                            settings: settings)
        }
        completedCount = (try? await client.completed().count) ?? completedCount
    }

    /// Reloads the machines and their room. An older daemon has no
    /// /machines; the list then stays empty.
    /// Reloads the cloud providers. An older daemon has none.
    func refreshProviders() async {
        if let p = try? await client.providers() { providers = p }
    }

    func refreshMachines() async {
        if let m = try? await client.machines() { machines = m }
    }

    /// The room hint for running on a machine: by name, or this Mac for "".
    func roomHint(node: String) -> RoomHint {
        let m = node.isEmpty ? machines.first(where: \.isThis) : machines.first { $0.name == node }
        return RoomHint(m?.stats)
    }

    /// Starts the daemon as `lasagna` does, detached, and tries to connect.
    func startDaemon() {
        startingDaemon = true
        do {
            try DaemonLauncher.start(home: client.config.home)
        } catch {
            self.error = error.localizedDescription
        }
        Task {
            for _ in 0..<30 {
                try? await Task.sleep(nanoseconds: 200_000_000)
                if (try? await DaemonClient().health()) != nil { break }
            }
            startingDaemon = false
            retry()
        }
    }

    // MARK: notifications and updates

    private func perform(_ action: Notifier.Action) {
        switch action {
        case .open(let work):
            reveal(work)
        case .answer(let work, let seen, let key):
            guard !key.isEmpty else {
                reveal(work)
                return
            }
            Task {
                do {
                    try await client.answer(work, Answer(seen: seen, choose: key))
                } catch {
                    // Changed or gone since: show it.
                    reveal(work)
                    await loadPrompt(work)
                }
            }
        case .decide(let approval, let approve):
            run { try await self.client.decide(approval, approve: approve) }
        }
    }

    // MARK: selection and chat

    /// Shows a work in the main window. One in a window of its own has
    /// that window brought forward instead.
    func select(_ id: String?) {
        if let id, popouts.contains(id) {
            focusWorkWindow(id)
            return
        }
        if id != nil {
            showWorkflows = false
            showTeammates = false
        }
        guard id != selectedID else { return }
        selectedID = id
        editingSummary = false
        if let id { Task { await opened(id) } }
    }

    /// ⌘1 to ⌘9: the nth work in the sidebar, as it shows now.
    func selectIndex(_ n: Int) {
        if let id = WorkNav.numbered(n + 1, in: shownWorks) { select(id) }
    }

    func selectNext(_ step: Int) {
        let inMain = shownWorks.filter { !popouts.contains($0.id) }
        if let id = WorkNav.neighbour(of: selectedID, step: step, in: inMain) { select(id) }
    }

    func opened(_ id: String) async {
        await loadChat(id)
        await loadPrompt(id)
        await loadAgentState(id)
    }

    func loadChat(_ id: String) async {
        if state.chats[id]?.loaded == true { return }
        do {
            let page = try await client.chat(id)
            var t = ChatThread()
            t.items = page.items
            t.cursor = page.cursor.isEmpty ? nil : page.cursor
            t.loaded = true
            // Items heard while it loaded.
            if let live = state.chats[id] { t.merge(live.items) }
            state.chats[id] = t
        } catch {
            var t = state.chats[id] ?? ChatThread()
            t.error = error.localizedDescription
            state.chats[id] = t
        }
    }

    func loadOlder(_ id: String) async {
        guard let t = state.chats[id], let cursor = t.cursor else { return }
        do {
            let page = try await client.chat(id, after: cursor)
            state.chats[id]?.prepend(page)
        } catch {
            self.error = error.localizedDescription
        }
    }

    func loadPrompt(_ id: String) async {
        guard let p = try? await client.prompt(id) else { return }
        state.prompts[id] = p.isEmpty ? nil : p
    }

    // MARK: actions

    func run(_ what: @escaping () async throws -> Void) {
        Task {
            do { try await what() } catch { self.error = error.localizedDescription }
        }
    }

    /// Sends a message to a work. A command that opens its own screen
    /// (/model, /mcp, ...) shows up in the terminal, so the window showing
    /// the work goes there.
    func send(_ text: String, to id: String) {
        let opens = SlashMenu.opensTerminal(text, commands: commands[id] ?? [])
        run {
            try await self.client.sendText(id, text)
            if opens { self.pane(for: id).showTerminal = true }
        }
    }

    /// The pane of the window showing a work: its pop-out's, else the main
    /// window's.
    func pane(for id: String) -> WorkPane { popouts.contains(id) ? popoutPane(id) : main }

    /// Each work's slash commands, as its daemon lists them.
    var commands: [String: [SlashCommand]] = [:]

    /// Loads a work's slash commands for the "/" menu, once per work. A
    /// daemon or machine too old to list them gets Claude Code's own.
    func loadCommands(_ id: String) {
        guard commands[id] == nil else { return }
        commands[id] = SlashMenu.builtins
        Task {
            if let list = try? await client.commands(id), !list.isEmpty {
                commands[id] = list
            }
        }
    }

    func interrupt(_ id: String) {
        run { try await self.client.keys(id, ["Escape"]) }
    }

    /// Uploads an image to a work and returns the path the agent reads it
    /// at.
    func attach(_ id: String, name: String, data: Data) async -> String? {
        guard let w = work(id) else { return nil }
        do {
            let a = try await client.attach(w.id, name: name, data: data)
            if let folder = w.folder, !folder.isEmpty, !w.isRemote {
                return (folder as NSString).appendingPathComponent(a.path)
            }
            return a.path
        } catch {
            self.error = error.localizedDescription
            return nil
        }
    }

    /// Answers the dialog of the selected work. A dialog that changed
    /// meanwhile is read again.
    func answer(_ id: String, choose: String? = nil, text: String? = nil) {
        guard let p = state.prompts[id], let seen = p.seen else { return }
        Task {
            do {
                try await client.answer(id, Answer(seen: seen, choose: choose, text: text))
            } catch let e as DaemonError where e.status == 409 {
                await loadPrompt(id)
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    // MARK: model, mode, diff, PR and pin

    func agentState(_ id: String) -> AgentState? { agentStates[id] }

    func loadAgentState(_ id: String) async {
        guard let w = work(id), !w.isOffline else { return }
        if let st = try? await client.mode(id) { agentStates[id] = st }
    }

    /// Switches the agent's model as `/model <alias>` does.
    func setModel(_ id: String, alias: String) {
        run {
            try await self.client.sendText(id, "/model " + alias)
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            await self.loadAgentState(id)
        }
    }

    /// Changes Claude's permission mode: Shift+Tab steps through the modes,
    /// so it is pressed once at a time, reading the screen after each press,
    /// until the screen shows the mode asked for.
    func setMode(_ id: String, to target: String) {
        guard !changingMode else { return }
        changingMode = true
        Task {
            defer { changingMode = false }
            do {
                guard let start = try await client.mode(id).mode, !start.isEmpty else {
                    throw DaemonError.http(0, "Claude's mode can't be read while a dialog is up. Answer it first.")
                }
                var now = start
                var presses = 0
                while now != target {
                    if presses == ModeSwitch.maxPresses || (presses > 0 && now == start) {
                        throw DaemonError.http(0, "Claude didn't offer \(ModeSwitch.label(target).lowercased()) mode. Its settings decide which modes Shift+Tab steps through.")
                    }
                    try await client.keys(id, ["BTab"])
                    presses += 1
                    now = try await ModeSwitch.settle(from: now) { try await self.client.mode(id).mode ?? "" }
                }
            } catch {
                self.error = error.localizedDescription
            }
            await loadAgentState(id)
        }
    }

    func loadDiff(_ id: String) async {
        do {
            diffs[id] = try await client.diff(id)
        } catch {
            self.error = error.localizedDescription
        }
    }

    /// Asks the daemon to commit, push and open a PR. It waits for the
    /// user's OK on the work's approval card, as pr_create does.
    func ship(_ id: String, _ pr: NewPR) {
        shipping.insert(id)
        Task {
            defer { shipping.remove(id) }
            do {
                let opened = try await client.openPR(id, pr)
                notice = "Opened " + opened.url
            } catch let e as DaemonError where e.status == 403 {
                notice = "No PR opened: you declined, or didn't answer in time."
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    /// The cloud build boxes a work can build on.
    var buildBoxes: [Machine] { machines.filter { $0.cloud != nil } }

    /// Where the work's heavy commands run: a box, or this Mac with nil.
    func setBuildBox(_ id: String, _ m: Machine?) {
        let box = m?.cloud.map { BuildBox(provider: $0.provider, id: $0.id, name: m?.name) } ?? .thisMac
        run {
            let w = try await self.client.setBuildBox(id, box)
            self.state.apply(Event(type: "updated", work: w))
        }
    }

    func pin(_ id: String, _ pinned: Bool) {
        run {
            let w = try await self.client.setPinned(id, pinned)
            self.state.apply(Event(type: "updated", work: w))
        }
    }

    func decide(_ approval: Approval, approve: Bool) {
        run { try await self.client.decide(approval.id, approve: approve) }
    }

    func setSummary(_ id: String, _ summary: String) {
        editingSummary = false
        let s = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, s != work(id)?.summary else { return }
        run { _ = try await self.client.setSummary(id, s) }
    }

    func addLink(_ id: String, url: String, title: String) {
        run { _ = try await self.client.addLink(id, url: url, title: title) }
    }

    /// Takes a PR off the work: a linked one is forgotten, one found from
    /// the work's branch stays hidden. The PR itself is untouched.
    func removePR(_ id: String, _ pr: PR) {
        run {
            let w = try await self.client.unlinkPR(id, url: pr.url)
            self.state.apply(Event(type: "updated", work: w))
        }
    }

    func removeLink(_ id: String, _ link: Link) {
        run { _ = try await self.client.deleteLink(id, n: link.n) }
    }

    func resume(_ id: String) {
        run { _ = try await self.client.resume(id) }
    }

    func create(summary: String, jiraSpace: String, node: String?, images: [(String, Data)],
                helpers: Bool? = nil, buildBox: BuildBox? = nil) async throws {
        let req = CreateWork(summary: summary, jiraSpace: jiraSpace.isEmpty ? nil : jiraSpace,
                             hold: images.isEmpty ? nil : true, node: node, helpers: helpers, buildBox: buildBox)
        var w = try await client.create(req)
        if !images.isEmpty {
            for (name, data) in images { _ = try await client.attach(w.id, name: name, data: data) }
            w = try await client.start(w.id)
        }
        state.apply(Event(type: "created", work: w))
        select(w.id)
    }

    // MARK: workflows

    func applyWorkflows(_ l: WorkflowList) {
        workflows = l.workflows
        workflowsOn = l.on
    }

    /// Reads the workflows and the lists their menus offer. A daemon from
    /// before workflows has neither; the page then stays empty.
    func loadWorkflows() async {
        if let l = try? await client.workflows() { applyWorkflows(l) }
        if let c = try? await client.workflowCatalog() { catalog = c }
    }

    func openWorkflows(rule: String? = nil) {
        showTeammates = false
        showWorkflows = true
        revealRule = rule
        Task { await loadWorkflows() }
    }

    /// What the daemon says keeps a rule from being saved, and its notes.
    func checkWorkflow(_ w: Workflow) async throws -> WorkflowProblems {
        try await client.checkWorkflow(w)
    }

    /// Turns a sentence into a draft rule; the daemon asks Claude Code.
    func parseWorkflow(_ sentence: String) async throws -> WorkflowDraft {
        try await client.parseWorkflow(sentence)
    }

    /// Saves a rule; throws what keeps it from being saved.
    func saveWorkflow(_ w: Workflow) async throws {
        _ = try await client.saveWorkflow(w)
        await loadWorkflows()
    }

    func setWorkflowOn(_ w: Workflow, _ on: Bool) {
        if let i = workflows.firstIndex(where: { $0.id == w.id }) {
            workflows[i].on = on
            workflowsOn = workflows.filter(\.on).count
        }
        run {
            _ = try await self.client.setWorkflowOn(w.id, on)
            await self.loadWorkflows()
        }
    }

    func deleteWorkflow(_ w: Workflow) {
        workflows.removeAll { $0.id == w.id }
        workflowsOn = workflows.filter(\.on).count
        run {
            try await self.client.deleteWorkflow(w.id)
            await self.loadWorkflows()
        }
    }

    /// Runs an ask-first firing now, or skips it.
    func decideRun(_ workID: String, _ r: WorkflowRun, run yes: Bool) {
        decidingRuns.insert(r.id)
        Task {
            defer { decidingRuns.remove(r.id) }
            do {
                let done = try await client.decideRun(workID, r.id, run: yes)
                var item = ChatItem(id: "wf-" + done.id, kind: ChatKind.workflow)
                item.at = ISO8601DateFormatter().string(from: done.date)
                item.workflow = done
                if state.chats[workID]?.loaded == true { state.chats[workID]?.merge([item]) }
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func openFolder(_ w: Work) {
        guard let f = w.folder, !f.isEmpty, !w.isRemote else { return }
        NSWorkspace.shared.open(URL(fileURLWithPath: f))
    }

    func open(_ url: String) {
        if let u = URL(string: url) { NSWorkspace.shared.open(u) }
    }
}

/// Starts `lasagna daemon` in the background, as the CLI does, with its
/// output in the state folder's daemon.log.
enum DaemonLauncher {
    static func binary(env: [String: String] = ProcessInfo.processInfo.environment) -> String? {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        var candidates = [env["LASAGNA_BIN"], "\(home)/.local/bin/lasagna", "/opt/homebrew/bin/lasagna", "/usr/local/bin/lasagna"]
        for dir in (env["PATH"] ?? "").split(separator: ":") { candidates.append("\(dir)/lasagna") }
        return candidates.compactMap { $0 }.first { FileManager.default.isExecutableFile(atPath: $0) }
    }

    static func start(home: URL) throws {
        guard let bin = binary() else {
            throw DaemonError.http(0, "Can't find the lasagna command. Install it with install.sh, or set LASAGNA_BIN.")
        }
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        let log = home.appendingPathComponent("daemon.log").path
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        // nohup and & leave it running on its own once the shell exits.
        p.arguments = ["-c", "nohup \"$0\" daemon >>\"$1\" 2>&1 &", bin, log]
        try p.run()
        p.waitUntilExit()
    }
}
