import SwiftUI

/// The centre of the window for one work: its header, then its chat or its
/// terminal, with the pending dialog and the composer under the chat, all
/// in one centred column.
struct WorkView: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work

    /// This window's pane: a pop-out's own, else the main window's.
    private var pane: WorkPane { injectedPane ?? store.main }

    var body: some View {
        let _ = RenderCount.hit("WorkView")
        VStack(spacing: 0) {
            WorkHeader(work: work)
            if pane.showTerminal {
                TerminalPane(work: work)
                    .padding(.horizontal, 12)
                    .padding(.bottom, 12)
            } else {
                ChatView(work: work)
                    .environment(\.buildBoxName, work.buildBox?.title)
                    .environment(\.boxActivity, work.buildBox == nil ? nil : store.state.boxes[work.id])
                VStack(spacing: 10) {
                    if let p = store.prompt(work.id) {
                        PromptCard(work: work, prompt: p)
                    }
                    ForEach(work.approvals ?? []) { a in
                        ApprovalCard(approval: a)
                    }
                    Composer(work: work, blocked: store.prompt(work.id) != nil)
                }
                .frame(maxWidth: Theme.chatWidth)
                .padding(.horizontal, 24)
                .padding(.bottom, 18)
            }
            if let e = store.error {
                ErrorBar(message: e) { store.error = nil }
            }
            if let n = store.notice {
                NoticeBar(message: n) { store.notice = nil }
            }
        }
        .frame(maxWidth: .infinity)
        .background(Palette.canvas)
    }
}

/// The breadcrumb (repo / summary), and the chat-terminal switch, the
/// details toggle and the work's menu on the right.
struct WorkHeader: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    @State private var draft = ""
    @FocusState private var editing: Bool

    private var pane: WorkPane { injectedPane ?? store.main }

    var body: some View {
        let _ = RenderCount.hit("WorkHeader")
        HStack(spacing: 8) {
            if pane.isPopout {
                // The window's own buttons sit at the top left.
                Spacer().frame(width: 60)
            } else if store.sidebarCollapsed {
                Spacer().frame(width: 60)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
            if let r = work.repoNames.first {
                RepoBadge(name: r)
                // The repo line gives way to the summary first. In a
                // monospaced theme the summary is wide enough to squeeze it
                // to a letter, so there a short one keeps its width.
                let repos = WorkRow.repoLine(work)
                Text(repos)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .fixedSize(horizontal: ThemeStore.shared.traits.mono && repos.count <= 24, vertical: false)
                    .layoutPriority(-1)
                Text("/").foregroundStyle(Palette.faint)
            }
            if pane.editingSummary {
                TextField("Summary", text: $draft)
                    .textFieldStyle(.plain)
                    .font(Theme.title)
                    .padding(.horizontal, 6)
                    .frame(height: 26)
                    .surface(Palette.card, radius: 6, stroke: Palette.input)
                    .focused($editing)
                    .onSubmit {
                        pane.editingSummary = false
                        store.setSummary(work.id, draft)
                    }
                    .onExitCommand { pane.editingSummary = false }
                    .onAppear {
                        draft = work.summary
                        editing = true
                    }
            } else {
                Text(work.summary)
                    .font(Theme.title)
                    .foregroundStyle(Palette.text)
                    .lineLimit(1)
                    .onTapGesture(count: 2) { if !work.isOffline { pane.editingSummary = true } }
                    .help("Double-click or ⌘E to edit")
            }
            if work.isRemote {
                HStack(spacing: 4) {
                    Image(systemName: "desktopcomputer").font(.ui(size: 10, weight: .medium))
                    Text(work.node ?? "")
                }
                .font(.ui(size: 12, weight: .medium))
                .foregroundStyle(Palette.node)
                .padding(.horizontal, 7)
                .frame(height: 20)
                .background(Palette.node.opacity(0.12), in: Pill())
            }
            Spacer(minLength: 12)
            if let n = work.workflows, n > 0 {
                WorkflowsChip(count: n)
            }
            if !work.isRemote && (work.buildBox != nil || !store.buildBoxes.isEmpty) {
                BuildsChip(work: work)
            }
            if !store.teammates.isEmpty {
                TakeButton(work: work)
            }
            ShipButton(work: work)
            HStack(spacing: 2) {
                IconButton(symbol: "bubble.left.and.text.bubble.right", help: "Chat", active: !pane.showTerminal) {
                    pane.showTerminal = false
                }
                IconButton(symbol: "terminal", help: "Terminal (⌘T)", active: pane.showTerminal) {
                    pane.showTerminal = true
                }
            }
            .padding(2)
            .surface(Palette.sidebar, radius: 9)
            IconButton(symbol: "sidebar.right", help: "Details (⌥⌘0)", active: pane.showDetails) {
                pane.showDetails.toggle()
            }
            if pane.isPopout {
                IconButton(symbol: "arrow.down.left.square", help: "Move Back to Main Window") { store.popIn(work.id) }
            } else {
                IconButton(symbol: "arrow.up.right.square", help: "Open in New Window (or ⌘-click it in the sidebar)") {
                    store.popOut(work.id)
                }
            }
            Menu {
                Button("Resume") { store.resume(work.id) }
                    .disabled(work.status != Status.ended || work.isOffline)
                Button(work.isPinned ? "Unpin" : "Pin to Top") { store.pin(work.id, !work.isPinned) }
                    .disabled(work.isOffline)
                Button("Show Diff") { store.sheet = .diff(work.id) }
                    .disabled(work.isOffline)
                Menu("Get a teammate's take") { TakeMenuItems(work: work) }
                Button("Open Folder in Finder") { store.openFolder(work) }
                    .disabled(work.isRemote || (work.folder ?? "").isEmpty)
                Divider()
                MoveMenuItems(work: work)
                Button("Complete…") { store.sheet = .complete(work.id) }
                    .disabled(work.isOffline)
                Divider()
                if pane.isPopout {
                    Button("Move Back to Main Window") { store.popIn(work.id) }
                } else {
                    Button("Open in New Window") { store.popOut(work.id) }
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.ui(size: 13, weight: .medium))
                    .foregroundStyle(Palette.muted)
                    .frame(width: 28, height: 28)
            }
            .modifier(ThemedMenuStyle())
            .menuIndicator(.hidden)
            .fixedSize()
        }
        .font(.ui(size: 13))
        .padding(.leading, 20)
        .padding(.trailing, 12)
        .frame(height: Theme.topBar)
    }
}

struct ChatView: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    @State private var atBottom = true
    @State private var unseen = false

    var body: some View {
        let _ = RenderCount.hit("ChatView")
        let thread = store.thread(work.id)
        let changes = StoreState.turnChanges(thread.items)
        ScrollViewReader { proxy in
            ZStack(alignment: .bottom) {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 18) {
                        if thread.cursor != nil {
                            ProgressView()
                                .controlSize(.small)
                                .frame(maxWidth: .infinity)
                                .onAppear { Task { await store.loadOlder(work.id) } }
                        }
                        ForEach(thread.items) { item in
                            ChatItemView(item: item, work: work)
                                .id(item.id)
                            if let c = changes[item.id] {
                                ChangesCard(changes: c, work: work)
                            }
                        }
                        if thread.loaded && work.isWorking && !work.isOffline {
                            WorkingLine(since: StoreState.turnStart(thread.items) ?? store.activity[work.id])
                        }
                        if let e = thread.error {
                            VStack(spacing: 12) {
                                EmptyNote(symbol: "exclamationmark.bubble", title: "Can't read this chat", detail: e)
                                Button("Show the terminal") { (injectedPane ?? store.main).showTerminal = true }
                                    .buttonStyle(LasagnaButton())
                            }
                            .frame(maxWidth: .infinity)
                        } else if !thread.loaded {
                            VStack(spacing: 10) {
                                ProgressView().controlSize(.small)
                                Text("Loading the conversation…").font(Theme.meta).foregroundStyle(Palette.muted)
                            }
                            .frame(maxWidth: .infinity)
                            .padding(.top, 80)
                        }
                        Color.clear.frame(height: 1).id("bottom")
                            .onAppear {
                                atBottom = true
                                unseen = false
                            }
                            .onDisappear { atBottom = false }
                    }
                    .frame(maxWidth: Theme.chatWidth)
                    .padding(.horizontal, 32)
                    .padding(.top, 8)
                    .padding(.bottom, 12)
                    .frame(maxWidth: .infinity)
                }
                .scrollIndicators(.automatic)
                .defaultScrollAnchor(.bottom)
                .overlay {
                    if thread.loaded && thread.error == nil && thread.items.isEmpty {
                        EmptyNote(symbol: "bubble.left.and.bubble.right", title: "Nothing said yet",
                                  detail: "The agent's conversation shows here as it goes.")
                    }
                }
                .onAppear { proxy.scrollTo("bottom", anchor: .bottom) }
                .onChange(of: thread.items.last) { old, new in
                    guard old != new else { return }
                    if atBottom {
                        withAnimation(.easeOut(duration: 0.15)) { proxy.scrollTo("bottom", anchor: .bottom) }
                    } else if old?.id != new?.id {
                        unseen = true
                    }
                }
                if unseen && !atBottom {
                    Button {
                        withAnimation { proxy.scrollTo("bottom", anchor: .bottom) }
                        unseen = false
                    } label: {
                        Label("New messages", systemImage: "arrow.down")
                    }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .shadow(color: .black.opacity(0.2), radius: 8, y: 2)
                    .padding(.bottom, 10)
                }
            }
        }
    }
}

/// "Commit & PR": commit, push and open a PR from the work's branch, after
/// the user's OK on the approval card, as the agent's pr_create does.
struct ShipButton: View {
    @Environment(AppStore.self) private var store
    let work: Work

    static func canShip(_ w: Work) -> Bool {
        !w.isRemote && !w.isOffline && (w.repos ?? []).contains { !($0.worktree ?? "").isEmpty }
    }

    var body: some View {
        let _ = RenderCount.hit("ShipButton")
        let waiting = store.shipping.contains(work.id)
        Button { store.sheet = .ship(work.id) } label: {
            HStack(spacing: 5) {
                if waiting {
                    ProgressView().controlSize(.mini).scaleEffect(0.7)
                    Text("Waiting for OK")
                } else {
                    Image(systemName: "arrow.triangle.pull").font(.ui(size: 11, weight: .semibold))
                    Text("Commit & PR")
                }
            }
            .font(.ui(size: 12, weight: .semibold))
            .foregroundStyle(Palette.text)
            .padding(.horizontal, 10)
            .frame(height: 26)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous).strokeBorder(Palette.input))
        }
        .buttonStyle(.plain)
        .disabled(waiting || !Self.canShip(work))
        .opacity(Self.canShip(work) ? 1 : 0.5)
        .help(work.isRemote ? "Open PRs for \(work.node ?? "that machine")'s works from there"
            : Self.canShip(work) ? "Commit, push and open a PR, after your OK"
            : "No worktree yet: the agent's first edit in a repo makes one")
    }
}

struct ErrorBar: View {
    let message: String
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Palette.warning)
            Text(message).lineLimit(3).textSelection(.enabled).foregroundStyle(Palette.text)
            Spacer()
            Button("Dismiss", action: dismiss).buttonStyle(LasagnaButton(kind: .quiet))
        }
        .font(.ui(size: 13))
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(Palette.warning.opacity(0.1))
    }
}
