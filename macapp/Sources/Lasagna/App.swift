import AppKit
import SwiftUI

@main
struct LasagnaApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var delegate
    @State private var store = AppStore()

    var body: some Scene {
        Window("Lasagna", id: "main") {
            RootView()
                .environment(store)
                .frame(minWidth: 900, minHeight: 560)
                .onAppear {
                    delegate.store = store
                    store.launch()
                }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1360, height: 860)
        .commands { LasagnaCommands(store: store) }

        // A work in a window of its own. One window per work: opening a
        // work that has one brings that window forward.
        WindowGroup("Task", id: "work", for: String.self) { $id in
            if let id {
                WorkWindowRoot(workID: id)
                    .environment(store)
            }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 920, height: 780)

        Window("Software Update", id: "update") {
            UpdateWindow()
                .environment(store)
                .onDisappear { store.updates.windowClosed() }
        }
        .windowResizability(.contentSize)
        .windowStyle(.titleBar)
        .defaultPosition(.center)

        Window("About Lasagna", id: "about") {
            AboutView()
                .environment(store)
        }
        .windowResizability(.contentSize)
        .defaultPosition(.center)

        MenuBarExtra {
            MenuBarContent()
                .environment(store)
        } label: {
            MenuBarLabel(store: store)
        }
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    private var stoppingForwards = false

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if stoppingForwards || Updater.relaunching { return stopForwards(sender) }
        if store?.connection == .live, let works = store?.works {
            return Updater.confirmQuit(works: works, restarting: false) ? stopForwards(sender) : .terminateCancel
        }
        // Not connected, usually because the daemon has just restarted: ask
        // it directly before warning that local sessions couldn't be checked.
        Task { @MainActor in
            let works = await Updater.localWorks()
            guard Updater.confirmQuit(works: works, restarting: false) else {
                sender.reply(toApplicationShouldTerminate: false)
                return
            }
            if self.stopForwards(sender) == .terminateNow { sender.reply(toApplicationShouldTerminate: true) }
        }
        return .terminateLater
    }

    @MainActor private func stopForwards(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard let store, !store.portForwards.active.isEmpty else { return .terminateNow }
        if !stoppingForwards {
            stoppingForwards = true
            Task { @MainActor in
                await store.portForwards.stopAllAndWait()
                sender.reply(toApplicationShouldTerminate: true)
            }
        }
        return .terminateLater
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        // Run as a regular app with a Dock icon and menu bar even when
        // started straight from the binary.
        NSApp.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
    }

    /// Quitting closes the pop-outs; they stay saved to reopen next time.
    func applicationWillTerminate(_ notification: Notification) {
        MainActor.assumeIsolated {
            store?.saveWorkWindows()
            store?.terminating = true
        }
    }

    // The menu bar item stays when the window is closed.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    /// Set by the window when it first appears.
    weak var store: AppStore?

    /// Clicking the app in the Dock or opening it again from Finder brings
    /// the window back after it was closed.
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if !hasVisibleWindows {
            MainActor.assumeIsolated { store?.openMainWindow?() }
        }
        return true
    }
}

struct LasagnaCommands: Commands {
    let store: AppStore
    /// The pane of the window in front: a pop-out's, or nil for the main
    /// window (or none).
    @FocusedValue(\.workPane) private var focusedPane

    private var pane: WorkPane { focusedPane ?? store.main }
    /// The work the window in front shows.
    private var current: Work? {
        if let id = pane.popout { return store.work(id) }
        return store.mainPage == .work ? store.selected : nil
    }

    /// Moving between works happens in the main window: from a pop-out it
    /// comes forward first.
    private func inMain(_ run: () -> Void) {
        if pane.isPopout { store.bringForward() }
        run()
    }

    private var searchTitle: String {
        pane.isPopout || store.mainPage == .work ? "Search Tasks" : "Search \(store.mainPage.title)"
    }

    var body: some Commands {
        CommandGroup(replacing: .appInfo) {
            AppMenuItems(store: store)
        }
        CommandGroup(replacing: .appSettings) {
            Button("Settings…") { store.openSettings() }
                .keyboardShortcut(",")
        }
        CommandGroup(replacing: .newItem) {
            // Always in the main window, brought forward.
            Button("New Task…") {
                store.bringForward()
                store.sheet = .newWork
            }
            .keyboardShortcut("n")
            Button("New Project…") {
                store.bringForward()
                store.sheet = .newProject
            }
            .keyboardShortcut("n", modifiers: [.command, .shift])
            // The panel the New work hotkey opens; the hotkey itself is
            // system-wide, so the menu only shows it.
            Button("Quick New Task…") { store.quickNewWork() }
                .keyboardShortcut(store.settings.newWorkHotKey.menuShortcut)
        }
        CommandMenu("Task") {
            if let work = current, work.supportsChat {
                let terminal = pane.showsTerminal(for: work)
                Button(terminal ? "Show Chat" : "Show Terminal") { pane.setTerminal(!terminal, for: work) }
                    .keyboardShortcut("t")
                    .disabled(work.hasClaudeControls && !(store.use.show.terminal || pane.hasDisplayChoice(for: work)))
            } else if current == nil {
                Button(pane.showTerminal ? "Show Chat" : "Show Terminal") {}
                    .keyboardShortcut("t")
                    .disabled(true)
            }
            Button("Edit Summary") { pane.editingSummary = true }
                .keyboardShortcut("e")
                .disabled(current == nil || current?.isOffline == true)
            Button("Add Link…") { if let id = current?.id { store.sheet = .addLink(id) } }
                .keyboardShortcut("l")
                .disabled(current == nil || current?.isOffline == true)
            Button("Complete…") { if let id = current?.id { store.sheet = .complete(id) } }
                .keyboardShortcut(.delete, modifiers: .command)
                .disabled(current == nil || current?.isOffline == true)
            if let id = pane.popout {
                Button("Move Back to Main Window") { store.popIn(id) }
            } else {
                Button("Open in New Window") { if let id = current?.id { store.popOut(id) } }
                    .disabled(current == nil)
            }
            Divider()
            // ⌥⌘ rather than ⌘ alone: ⌘↑ and ⌘↓ (and ⌥↑ and ⌥↓) move the
            // cursor in the composer. ⌘[ and ⌘] still work too.
            Button("Previous Task") { inMain { store.selectNext(-1) } }
                .keyboardShortcut(.upArrow, modifiers: [.command, .option])
            Button("Next Task") { inMain { store.selectNext(1) } }
                .keyboardShortcut(.downArrow, modifiers: [.command, .option])
            ForEach(1..<10) { n in
                Button("Task \(n)") { inMain { store.selectIndex(n - 1) } }
                    .keyboardShortcut(KeyEquivalent(Character(String(n))))
            }
            Divider()
            // The switcher lives in the main window; picking a work that
            // has its own window brings that window forward.
            Button("Go to Task…") { inMain { store.showSwitcher = true } }
                .keyboardShortcut("k")
            Button(searchTitle) {
                let page = store.mainPage != .work && !pane.isPopout
                NotificationCenter.default.post(name: page ? .focusPageSearch : .focusSearch, object: nil)
            }
            .keyboardShortcut("f")
            Button("Completed") { store.openCompleted() }
            Button("Workflows") { inMain { store.openWorkflows() } }
            Button("Machines") { store.showMachines() }
                .keyboardShortcut("m", modifiers: [.command, .shift])
            Button("Review Profiles") { inMain { store.openTeammates() } }
        }
        CommandGroup(after: .help) {
            // For a bug report: the app's works next to the daemon's.
            Button("Copy Task Diagnostics") { Task { await store.copyDiagnostics() } }
        }
        CommandGroup(after: .sidebar) {
            Button(store.sidebarCollapsed ? "Show Sidebar" : "Hide Sidebar") { store.toggleSidebar() }
                .keyboardShortcut("s", modifiers: [.command, .control])
                .disabled(pane.isPopout)
            let artifacts = current != nil && pane.artifactWorkID == current?.id
            Button(artifacts ? "Close Artifacts" : "Show Artifacts") {
                if let current {
                    if artifacts { pane.closeArtifacts() } else { pane.openArtifacts(for: current.id) }
                }
            }
            .disabled(current == nil)
            Button(pane.showDetails && !artifacts ? "Hide Details" : "Show Details") {
                if let current { pane.toggleDetails(for: current.id) }
            }
                .keyboardShortcut("0", modifiers: [.command, .option])
                .disabled(!store.use.show.results || (!pane.isPopout && store.mainPage != .work))
            Divider()
            Button("Arrange Task Windows") { store.arrangeWorkWindows() }
                .disabled(store.popouts.isEmpty)
            Divider()
            // The work in front opens on the phone; without one, Lasagna.
            Button("Open on Phone…") { store.sheet = .phone(current?.id) }
        }
    }
}

extension Notification.Name {
    static let focusPageSearch = Notification.Name("LasagnaFocusPageSearch")
    static let focusSearch = Notification.Name("LasagnaFocusSearch")
}

struct RootView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.openWindow) private var openWindow
    @Environment(\.dismissWindow) private var dismissWindow

    var body: some View {
        let _ = RenderCount.hit("RootView")
        @Bindable var store = store
        VStack(spacing: 0) {
            content
                .sheet(isPresented: Binding(get: { store.showsWelcome }, set: { if !$0 { store.welcomeLater = true } })) {
                    WelcomeSheet()
                }
        }
        .overlay {
            if store.showSwitcher && !store.daemonDown {
                QuickSwitcher()
            }
        }
        .overlay {
            if let show = store.proofShow, !store.daemonDown { ProofViewer(show: show) }
        }
        .background {
            // ⌘[ and ⌘], the older keys for the previous and next work.
            if store.mainPage != .settings {
                Button("") { store.selectNext(-1) }.keyboardShortcut("[")
                    .opacity(0).accessibilityHidden(true)
                Button("") { store.selectNext(1) }.keyboardShortcut("]")
                    .opacity(0).accessibilityHidden(true)
            }
        }
        .background(Palette.canvas)
        .ignoresSafeArea(.container, edges: .top)
        .environment(store.main)
        .focusedSceneValue(\.workPane, store.main)
        .onAppear {
            store.openMainWindow = { openWindow(id: "main") }
            store.openWorkWindow = { openWindow(id: "work", value: $0) }
            store.updates.openWindow = {
                openWindow(id: "update")
                NSApp.activate(ignoringOtherApps: true)
            }
            store.updates.closeWindow = { dismissWindow(id: "update") }
        }
        // Sheets about a work in its own window show there instead.
        .sheet(item: Binding(get: { store.sheet.flatMap { store.sheetHost($0) == nil ? $0 : nil } },
                             set: { if $0 == nil { store.sheet = nil } })) { kind in
            SheetContent(kind: kind)
        }
    }

    @ViewBuilder private var content: some View {
        if store.daemonDown && store.mainPage != .machines && store.mainPage != .settings {
            OfflineView()
        } else {
            GeometryReader { geometry in
                let showRight = store.main.artifactWorkID != store.selected?.id && store.showDetails && store.use.show.results && store.selected != nil && store.mainPage == .work
                // Keep both navigation columns accessible without changing the saved sidebar width.
                let sidebar = store.mainPage != .work ? min(store.sidebarWidth, max(PaneWidth.sidebar.min, geometry.size.width - 660)) : store.sidebarWidth
                let sizes = PaneWidth.fitting(window: geometry.size.width,
                                              left: store.sidebarCollapsed ? 0 : sidebar,
                                              right: showRight ? store.detailsWidth : 0)
                panels(left: sizes.left, right: sizes.right)
            }
        }
    }

    private func panels(left: Double, right: Double) -> some View {
        @Bindable var store = store
        return HStack(spacing: 0) {
            Sidebar()
                .frame(width: store.sidebarCollapsed ? store.sidebarWidth : left)
                .frame(width: store.sidebarCollapsed ? 0 : left, alignment: .trailing)
                .clipped()
                .allowsHitTesting(!store.sidebarCollapsed)
                .accessibilityHidden(store.sidebarCollapsed)
            if !store.sidebarCollapsed {
                ResizeHandle(width: $store.sidebarWidth, pane: .sidebar, direction: 1)
            }
            if store.mainPage == .board {
                BoardPage()
            } else if store.mainPage == .completed {
                HistoryView()
            } else if store.mainPage == .settings {
                SettingsView()
            } else if store.mainPage == .machines {
                MachinesSettings()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if store.showTeammates {
                TeammatesPage()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if store.showWorkflows {
                WorkflowsPage()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let w = store.selected {
                WorkArea(work: w, pane: store.main, detailsWidth: right)
                    .id(w.id)
            } else {
                EmptyNote(symbol: "square.stack.3d.up", title: "No task open",
                          detail: "Pick one on the left, or start one with ⌘N.")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(Palette.canvas)
        .animation(.easeInOut(duration: 0.22), value: store.sidebarCollapsed)
        .overlay(alignment: .top) {
            VStack(spacing: 8) {
                if store.reconnecting {
                    ConnectionBanner()
                        .transition(.move(edge: .top).combined(with: .opacity))
                }
                // Over the work, clear of the sidebar.
                ApprovalBar()
                    .padding(.leading, left)
                    .transition(.move(edge: .top).combined(with: .opacity))
            }
            .padding(.top, Theme.topBar + 6)
        }
        .animation(.easeOut(duration: 0.2), value: store.reconnecting)
        .animation(.easeOut(duration: 0.2), value: store.pendingApprovals.count)
    }
}

/// The full-window state while the daemon can't be reached.
struct OfflineView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        VStack(spacing: 14) {
            LasagnaMark().scaleEffect(2.2).padding(.bottom, 10)
            Text("Lasagna isn't running")
                .font(.ui(size: 20, weight: .semibold))
                .foregroundStyle(Palette.text)
            Text("The app talks to the Lasagna daemon on this Mac. Start it, or run `lasagna` in a terminal.")
                .font(.ui(size: 13))
                .foregroundStyle(Palette.muted)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 380)
            HStack {
                Button("Start Lasagna") { store.startDaemon() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(store.startingDaemon)
                Button("Retry") { store.retry() }
                    .buttonStyle(LasagnaButton())
            }
            if store.startingDaemon {
                ProgressView().controlSize(.small)
            } else if case .connecting = store.connection {
                Text("Trying again…").font(.caption).foregroundStyle(.secondary)
            }
            if let e = store.error {
                Text(e).font(.caption).foregroundStyle(Palette.danger)
            }
        }
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
