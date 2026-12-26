import AppKit
import SwiftUI

/// A work in a window of its own: its header, chat and composer, with the
/// details panel folded away until asked for. No sidebar. It shares the
/// store, so it stays live with every other window; scrolling and the details panel
/// are its own. The Chat or Terminal choice follows the work.
struct WorkWindowRoot: View {
    @Environment(AppStore.self) private var store
    let workID: String

    var body: some View {
        let pane = store.popoutPane(workID)
        WorkWindowContent(workID: workID, pane: pane)
            .focusedSceneValue(\.workPane, pane)
            .navigationTitle(WorkWindows.title(store.work(workID)))
            .background(WindowHook(workID: workID, store: store))
            .onChange(of: pane.showDetails) { store.saveWorkWindows() }
    }
}

/// The pop-out's content, apart from the window plumbing, so snapshot
/// tests can draw it.
struct WorkWindowContent: View {
    @Environment(AppStore.self) private var store
    let workID: String
    let pane: WorkPane

    var body: some View {
        let _ = RenderCount.hit("WorkWindowContent")
        @Bindable var store = store
        Group {
            if store.daemonDown {
                OfflineView()
            } else if let w = store.work(workID) {
                GeometryReader { geometry in
                    HStack(spacing: 0) {
                        WorkView(work: w)
                        if pane.showDetails && store.use.show.results {
                            let sizes = PaneWidth.fitting(window: geometry.size.width, left: 0, right: store.detailsWidth)
                            ResizeHandle(width: $store.detailsWidth, pane: .details, direction: -1)
                            RightPanel(work: w)
                                .equatable()
                                .frame(width: sizes.right)
                        }
                    }
                }
            } else {
                EmptyNote(symbol: "macwindow", title: "This work is no longer open",
                          detail: "It was completed or removed.")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .overlay(alignment: .top) {
            if !store.daemonDown {
                VStack(spacing: 8) {
                    if store.reconnecting {
                        ConnectionBanner()
                            .transition(.move(edge: .top).combined(with: .opacity))
                    }
                    ApprovalBar()
                        .transition(.move(edge: .top).combined(with: .opacity))
                }
                .padding(.top, Theme.topBar + 6)
            }
        }
        .animation(.easeOut(duration: 0.2), value: store.reconnecting)
        .animation(.easeOut(duration: 0.2), value: store.pendingApprovals.count)
        .frame(minWidth: 560, minHeight: 420)
        .background(Palette.canvas)
        .ignoresSafeArea(.container, edges: .top)
        .sheet(item: Binding(get: { store.sheet.flatMap { store.sheetHost($0) == workID ? $0 : nil } },
                             set: { if $0 == nil { store.sheet = nil } })) { kind in
            SheetContent(kind: kind)
        }
        .environment(pane)
    }
}

/// The sheet for a SheetKind, in whichever window hosts it.
struct SheetContent: View {
    let kind: SheetKind

    var body: some View {
        switch kind {
        case .newWork: NewWorkSheet()
        case .complete(let id): CompleteSheet(workID: id)
        case .history: HistoryView()
        case .addLink(let id): AddLinkSheet(workID: id)
        case .renameLink(let id, let n): RenameLinkSheet(workID: id, n: n)
        case .diff(let id): DiffSheet(workID: id)
        case .plan(let id): PlanSheet(workID: id)
        case .ship(let id): ShipSheet(workID: id)
        case .move(let id, let machine): MoveSheet(workID: id, machine: machine)
        case .phone(let id): PhoneSheet(workID: id)
        }
    }
}

extension SheetKind {
    /// The work the sheet is about, if any.
    var workID: String? {
        switch self {
        case .newWork, .history: return nil
        case .complete(let id), .addLink(let id), .diff(let id), .plan(let id), .ship(let id): return id
        case .move(let id, _), .renameLink(let id, _): return id
        case .phone(let id): return id
        }
    }
}

extension AppStore {
    /// The window a sheet shows in: the pop-out of the work it is about,
    /// or nil for the main window.
    func sheetHost(_ kind: SheetKind) -> String? {
        kind.workID.flatMap { popouts.contains($0) ? $0 : nil }
    }
}

/// The key window's pane, so the menus (⌘T, ⌘E, ⌥⌘0, ...) act on the
/// window in front.
struct WorkPaneKey: FocusedValueKey {
    typealias Value = WorkPane
}

extension FocusedValues {
    var workPane: WorkPane? {
        get { self[WorkPaneKey.self] }
        set { self[WorkPaneKey.self] = newValue }
    }
}

/// Reaches the pop-out's NSWindow: makes it a plain window of its own (no
/// tabs, no system restore, since the app reopens pop-outs itself), puts it
/// where it was, and tells the store when it moves or closes.
struct WindowHook: NSViewRepresentable {
    let workID: String
    let store: AppStore

    func makeNSView(context: Context) -> HookView { HookView(workID: workID, store: store) }
    func updateNSView(_ view: HookView, context: Context) {}

    final class HookView: NSView {
        let workID: String
        weak var store: AppStore?
        private weak var observed: NSWindow?
        private var tokens: [NSObjectProtocol] = []

        init(workID: String, store: AppStore) {
            self.workID = workID
            self.store = store
            super.init(frame: .zero)
        }

        required init?(coder: NSCoder) { fatalError("not used") }

        deinit { tokens.forEach(NotificationCenter.default.removeObserver) }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window, window !== observed else { return }
            observed = window
            tokens.forEach(NotificationCenter.default.removeObserver)
            window.isRestorable = false
            window.tabbingMode = .disallowed
            window.collectionBehavior.insert(.fullScreenPrimary)
            let id = workID
            let restore = store?.popoutFrames[id]
            store?.workWindowAppeared(id, window: window)
            // SwiftUI may size the window after it is attached: put it
            // where it was once more on the next turn.
            if let restore {
                DispatchQueue.main.async { [weak window] in window?.setFrame(restore, display: true) }
            }
            let nc = NotificationCenter.default
            for name in [NSWindow.didMoveNotification, NSWindow.didResizeNotification] {
                tokens.append(nc.addObserver(forName: name, object: window, queue: .main) { [weak self] n in
                    guard let w = n.object as? NSWindow else { return }
                    MainActor.assumeIsolated { self?.store?.workWindowMoved(id, frame: w.frame) }
                })
            }
            tokens.append(nc.addObserver(forName: NSWindow.willCloseNotification, object: window, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.store?.workWindowClosed(id) }
            })
        }
    }
}
