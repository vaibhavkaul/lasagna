import SwiftUI

/// The centre of the window for one work: its header, then its chat or its
/// terminal, with the pending dialog and the composer under the chat, all
/// in one centred column.
struct WorkView: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    @State private var freshWorkID: String?

    /// This window's pane: a pop-out's own, else the main window's.
    private var pane: WorkPane { injectedPane ?? store.main }

    var body: some View {
        let _ = RenderCount.hit("WorkView")
        VStack(spacing: 0) {
            WorkHeader(work: work, recover: recover)
                .equatable()
            if pane.showsTerminal(for: work) {
                AgentTerminal(work: work, recover: recover)
            } else {
                AgentChat(work: work)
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
        .alert("Start a fresh conversation?", isPresented: Binding(
            get: { freshWorkID != nil }, set: { if !$0 { freshWorkID = nil } }
        ), presenting: freshWorkID) { id in
            Button("Start Fresh") { store.resume(id, fresh: true) }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("The agent starts a new conversation in this task. Its files and tickets stay here.")
        }
    }

    private func recover(fresh: Bool) {
        if !work.hasClaudeControls && (fresh || !work.hasSavedConversation) {
            freshWorkID = work.id
        } else {
            store.resume(work.id)
        }
    }
}

/// A task's terminal, with what Lasagna asks under it.
struct AgentTerminal: View {
    let work: Work
    let recover: (Bool) -> Void

    var body: some View {
        TerminalPane(work: work, recover: recover)
            .id(work.hasClaudeControls ? work.id : "\(work.id):\(work.status == Status.ended)")
            .padding(.horizontal, 12)
            .padding(.bottom, (work.approvals ?? []).isEmpty ? 12 : 8)
        // Lasagna's own approvals (open a PR, create a ticket) aren't
        // in the terminal: Claude only shows its tool call running
        // while Lasagna holds it. So they show under it here too.
        if let approvals = work.approvals, !approvals.isEmpty {
            VStack(spacing: 8) {
                ForEach(approvals) { a in
                    ApprovalCard(approval: a)
                }
            }
            .padding(.horizontal, 12)
            .padding(.bottom, 12)
        }
        if work.movingTo != nil {
            MovingCard(work: work)
                .padding(.horizontal, 12)
                .padding(.bottom, 12)
        }
    }
}

/// An agent in the workshop: its chat, or its terminal at the press of a
/// button.
struct WorkshopAgent: View {
    @Environment(AppStore.self) private var store
    let work: Work
    var margin: CGFloat = 16

    var body: some View {
        let terminal = store.main.showsWorkshopTerminal(for: work)
        VStack(spacing: 0) {
            let files = store.main.artifactWorkID == work.id
            AgentNameLine(work: work).padding(.leading, 22).padding(.trailing, 12).padding(.top, 10)
            HStack(spacing: 2) {
                if work.supportsChat, !work.hasClaudeControls || store.use.show.terminal || terminal {
                    mode("Chat", on: !terminal) { store.main.setTerminal(false, for: work) }
                    mode("Terminal", on: terminal) { store.main.setTerminal(true, for: work) }
                        .background {
                            Button("") { store.main.setTerminal(!terminal, for: work) }.keyboardShortcut("t").opacity(0).accessibilityHidden(true)
                        }
                }
                Spacer(minLength: 0)
                Button { if files { store.main.closeArtifacts() } else { store.main.openArtifacts(for: work.id) } } label: {
                    Label("Artifacts", systemImage: "doc.on.doc").font(.ui(size: 12.5, weight: files ? .semibold : .regular)).foregroundStyle(files ? Palette.text : Palette.muted)
                        .padding(.horizontal, 10).padding(.vertical, 4)
                        .background(files ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6)))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain).help("Files and pages this agent made").accessibilityAddTraits(files ? .isSelected : [])
            }
            .padding(.horizontal, 12).padding(.vertical, 8)
            if terminal || !work.supportsChat {
                AgentTerminal(work: work) { store.resume(work.id, fresh: $0) }
                if store.needs(work.id) != nil { NeedsCard(work: work).id(work.id).padding(.horizontal, 12).padding(.bottom, 12) }
            } else {
                AgentChat(work: work, margin: margin)
            }
        }
    }

    private func mode(_ title: String, on: Bool, _ pick: @escaping () -> Void) -> some View {
        Button(action: pick) {
            Text(title).font(.ui(size: 12.5, weight: on ? .semibold : .regular)).foregroundStyle(on ? Palette.text : Palette.muted)
                .padding(.horizontal, 10).padding(.vertical, 4)
                .background(on ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain).help("Switch with ⌘T").accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A task's conversation and where you write to its agent, with whatever
/// the agent asks in between. Used wherever a task's agent can be talked to.
struct AgentChat: View {
    @Environment(AppStore.self) private var store
    let work: Work
    /// The space beside the composer.
    var margin: CGFloat = 24

    var body: some View {
        VStack(spacing: 0) {
            ChatView(work: work, margin: margin + 8)
                .id(work.nativeChatSource)
                .environment(\.buildBoxName, work.buildBox?.title)
                .environment(\.boxActivity, work.buildBox == nil ? nil : store.box(work.id))
            VStack(spacing: 10) {
                if work.hasClaudeControls {
                    ClaudePromptArea(work: work)
                } else if work.nativeChatSource != nil, !work.isOffline {
                    let monitor = store.slot(work.id).nativeInteraction
                    NativeInteractionCard(work: work, monitor: monitor)
                        .id(ObjectIdentifier(monitor))
                }
                ForEach(work.approvals ?? []) { a in
                    ApprovalCard(approval: a)
                }
                if work.movingTo != nil {
                    MovingCard(work: work)
                }
                if work.status == Status.queued {
                    QueuedCard(work: work)
                }
                if store.needs(work.id) != nil { NeedsCard(work: work).id(work.id) }
                Composer(work: work, blocked: work.hasClaudeControls && store.prompt(work.id) != nil)
            }
            .frame(maxWidth: Theme.chatWidth)
            .padding(.horizontal, margin)
            .padding(.bottom, 18)
        }
        .onAppear { loadNativeChat() }
        .onChange(of: work.nativeChatSource) { loadNativeChat() }
        .onChange(of: work.isOffline) { loadNativeChat() }
    }

    private func loadNativeChat() {
        guard work.nativeChatSource != nil else { return }
        Task { await store.loadChat(work.id) }
    }
}

/// Observes the transcript for a pending plan without redrawing the work
/// header and composer for each incoming chat item.
private struct ClaudePromptArea: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if let prompt = store.prompt(work.id) {
            if prompt.isPlan {
                PlanCard(work: work, prompt: prompt)
            } else {
                PromptCard(work: work, prompt: prompt)
            }
        } else if store.planCardRound(work.id) != nil {
            PlanCard(work: work, prompt: nil)
        }
    }
}

/// The breadcrumb (repo / summary), and the chat-terminal switch, the
/// details toggle and the work's menu on the right.
struct WorkHeader: View, Equatable {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    let recover: (Bool) -> Void
    @State private var draft = ""
    @FocusState private var editing: Bool

    /// Of the work's status the header shows only whether it ended or is
    /// queued (Resume or Start in its menu): turns starting and ending don't
    /// redraw it.
    static func == (a: WorkHeader, b: WorkHeader) -> Bool {
        func key(_ w: Work) -> Work {
            var w = w
            w.status = [Status.ended, Status.queued].contains(w.status) ? w.status : ""
            w.statusDetail = nil
            return w
        }
        return a.work.supportsChat == b.work.supportsChat && key(a.work) == key(b.work)
    }

    private var pane: WorkPane { injectedPane ?? store.main }

    var body: some View {
        let _ = RenderCount.hit("WorkHeader")
        GeometryReader { geometry in
            header(width: geometry.size.width)
        }
        .frame(height: Theme.topBar)
    }

    /// Keep the title, view switch and details reachable in narrow panes.
    /// Secondary actions move into the work menu as space runs out.
    private func header(width: CGFloat) -> some View {
        let compact = width < 950
        let narrow = width < 570
        let builds = work.hasClaudeControls && !work.isRemote && (work.buildBox != nil || !store.buildBoxes.isEmpty || store.everyTaskOnBox)
        let ship = store.use.showsShip(work) && (work.nativeChatSource == nil || ShipButton.canShip(work))
        return HStack(spacing: narrow ? 4 : 8) {
            if pane.isPopout {
                // The window's own buttons sit at the top left.
                Spacer().frame(width: 60)
            } else if store.sidebarCollapsed {
                Spacer().frame(width: 60)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
            if width >= 1100, let r = work.repoNames.first {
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
                Text.agent(work.agentName, work.summary, weight: .bold)
                    .font(Theme.title)
                    .foregroundStyle(Palette.text)
                    .lineLimit(1)
                    .onTapGesture(count: 2) { if !work.isOffline { pane.editingSummary = true } }
                    .contextMenu { RenameAgentButton(work: work) }
                    .help(work.isOffline ? work.titleLine : work.titleLine + "\nDouble-click or press ⌘E to edit")
            }
            if !narrow {
                if work.isRemote {
                    HStack(spacing: 4) {
                        Image(systemName: "desktopcomputer").font(.ui(size: 10, weight: .medium))
                        Text(work.node ?? "").lineLimit(1).truncationMode(.middle)
                    }
                    .font(.ui(size: 12, weight: .medium))
                    .foregroundStyle(Palette.node)
                    .padding(.horizontal, 7)
                    .frame(height: 20)
                    .help(work.node ?? "")
                    .background(Palette.node.opacity(0.12), in: Pill())
                }
                Text(AgentChoice.name(for: work.agentID))
                    .font(.ui(size: 12, weight: .medium))
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .fixedSize()
                if let activity = work.activityLabel, !work.isOffline {
                    Text(activity).font(Theme.meta).foregroundStyle(Palette.muted).lineLimit(1)
                }
            }
            Spacer(minLength: 12)
            if !compact && work.hasClaudeControls {
                PlanModePill(work: work)
                if let n = work.workflows, n > 0 {
                    WorkflowsChip(count: n)
                }
                if builds {
                    BuildsChip(work: work)
                }
                if width >= 1150 && !store.teammates.isEmpty {
                    TakeButton(work: work)
                }
            }
            if ship && !compact {
                ShipButton(work: work)
            }
            if work.nativeChatSource != nil || (work.hasClaudeControls && (store.use.show.terminal || pane.hasDisplayChoice(for: work))) {
                let terminal = pane.showsTerminal(for: work)
                if narrow {
                    Button(terminal ? "Chat" : "Terminal") { pane.setTerminal(!terminal, for: work) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .help(terminal ? "Show rich-text Chat (⌘T)" : "Show Terminal (⌘T)")
                        .fixedSize()
                } else {
                    HStack(spacing: 2) {
                        modeButton("Chat", active: !terminal) { pane.setTerminal(false, for: work) }
                        modeButton("Terminal", active: terminal) { pane.setTerminal(true, for: work) }
                    }
                    .padding(2)
                    .surface(Palette.sidebar, radius: 9)
                    .fixedSize()
                }
            }
            if !narrow {
                IconButton(symbol: "iphone", help: "Open on Phone…") { store.sheet = .phone(work.id) }
            }
            if store.use.show.results {
                IconButton(symbol: "sidebar.right", help: "Details (⌥⌘0)",
                           active: pane.showDetails && pane.artifactWorkID != work.id) {
                    pane.toggleDetails(for: work.id)
                }
            } else if !narrow {
                IconButton(symbol: "doc.on.doc", help: "Show Artifacts", active: pane.artifactWorkID == work.id) {
                    if pane.artifactWorkID == work.id { pane.closeArtifacts() }
                    else { pane.openArtifacts(for: work.id) }
                }
            }
            if !narrow && pane.isPopout {
                IconButton(symbol: "arrow.down.left.square", help: "Move Back to Main Window") { store.popIn(work.id) }
            } else if !narrow {
                IconButton(symbol: "arrow.up.right.square", help: "Open in New Window (or ⌘-click it in the sidebar)") {
                    store.popOut(work.id)
                }
            }
            Menu {
                Button("Show Artifacts") { pane.openArtifacts(for: work.id) }
                if narrow {
                    Text([AgentChoice.name(for: work.agentID), work.node, work.activityLabel].compactMap { $0 }.joined(separator: " · "))
                    Button("Open on Phone…") { store.sheet = .phone(work.id) }
                }
                if compact {
                    if builds { Menu("Builds") { BuildChoices(work: work) } }
                    if (work.workflows ?? 0) > 0 { Button("Workflows…") { store.openWorkflows() } }
                    if ship {
                        Button("Commit & PR…") { store.sheet = .ship(work.id) }
                            .disabled(store.shipping.contains(work.id) || !ShipButton.canShip(work))
                    }
                    Divider()
                }
                if work.status == Status.queued {
                    Button("Start") { store.start(work.id) }
                        .disabled(work.isOffline)
                } else {
                    Button(work.hasClaudeControls || work.hasSavedConversation ? "Resume" : "Start Fresh Conversation…") { recover(false) }
                        .disabled(work.status != Status.ended || work.isOffline)
                    if !work.hasClaudeControls && work.status == Status.ended && work.hasSavedConversation {
                        Button("Start Fresh Conversation…") { recover(true) }
                            .disabled(work.isOffline)
                    }
                }
                Button(work.isPinned ? "Unpin" : "Pin to Top") { store.pin(work.id, !work.isPinned) }
                    .disabled(work.isOffline)
                if store.use.showsChanges(work) {
                    Button("Show Diff") { store.sheet = .diff(work.id) }
                        .disabled(work.isOffline)
                }
                if work.hasClaudeControls {
                    Menu("Get a review profile's take") { TakeMenuItems(work: work) }
                    PairMenuItems(work: work)
                    ReviewMenuItems(work: work)
                }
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
            .accessibilityLabel("Task actions")
            .help("Task actions")
            .menuIndicator(.hidden)
            .fixedSize()
        }
        .font(.ui(size: 13))
        .padding(.leading, 20)
        .padding(.trailing, 12)
        .frame(height: Theme.topBar)
    }
    private func modeButton(_ title: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.ui(size: 12, weight: .medium))
                .foregroundStyle(active ? Palette.text : Palette.muted)
                .padding(.horizontal, 9)
                .frame(height: 26)
                .background(active ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(7)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(active ? .isSelected : [])
        .help("Switch between rich-text Chat and Terminal (⌘T)")
    }

}

struct ChatView: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    var margin: CGFloat = 32
    @State private var atBottom = true
    @State private var unseen = false
    @State private var layout = ChatRows()
    /// The first row shown: the chat shows its newest rows, and more as the
    /// user scrolls to the top, as it does with the daemon's older pages.
    /// Nil until the chat has rows.
    @State private var firstShown: String?

    /// Rows shown at first, and added each time the top is reached: the
    /// daemon's page size.
    static let window = 200
    private static let terminalHint = "Open Terminal to sign in or review workspace and hook prompts. Return to Chat when the agent is ready."

    var body: some View {
        let _ = RenderCount.hit("ChatView")
        let thread = store.thread(work.id)
        let rows = layout.rows(thread)
        let first = layout.start(of: firstShown) ?? max(rows.items.count - Self.window, 0)
        let shown = rows.items[first...]
        // Only small values from here on: SwiftUI compares what its views
        // and closures hold on every update, and a whole chat held there is
        // compared item by item.
        let reveal = first > 0 ? rows.items[max(first - Self.window, 0)].id : nil
        let pin = shown.first?.id
        let older = thread.cursor != nil
        let loaded = thread.loaded
        let error = thread.error
        let interaction = work.nativeChatSource == nil ? nil : store.slot(work.id).nativeInteraction.snapshot
        let working = interaction.map { $0.state == "working" } ?? thread.showsWorking(for: work)
        let hasInteraction = interaction?.hasContent == true
        let waitingForConversation = work.nativeChatSource != nil && !work.hasSavedConversation
            && !hasInteraction && (interaction == nil || interaction?.state == "connecting")
        let empty = thread.items.isEmpty && store.slot(work.id).outbox.isEmpty && !working
        let last = thread.items.last
        let turnStart = working ? StoreState.turnStart(thread.items) : nil
        let layout = layout
        ScrollViewReader { proxy in
            ZStack(alignment: .bottom) {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 18) {
                        if reveal != nil || older {
                            ProgressView()
                                .controlSize(.small)
                                .frame(maxWidth: .infinity)
                                .onAppear {
                                    if let reveal {
                                        firstShown = reveal
                                    } else {
                                        Task { await store.loadOlder(work.id) }
                                    }
                                }
                        }
                        // One view per row, so the stack can build only
                        // the rows on screen.
                        ForEach(shown) { item in
                            ChatRow(item: item, work: work,
                                    changes: store.use.showsChanges(work) ? layout.changes(for: item.id) : nil,
                                    repeated: layout.repeated[item.id])
                                .equatable()
                                .id(item.id)
                        }
                        PendingMessages(workID: work.id)
                        if working {
                            WorkingFooter(workID: work.id, turnStart: turnStart)
                        }
                        if let box = store.asleepMachine(for: work) {
                            MachineWakeLine(name: work.node ?? "", box: box, waking: store.isWaking(work))
                        }
                        if let e = error {
                            VStack(spacing: 12) {
                                EmptyNote(symbol: "exclamationmark.bubble", title: "Can't read this chat",
                                          detail: work.hasClaudeControls ? e : "\(e)\n\(Self.terminalHint)")
                                if work.nativeChatSource != nil {
                                    Button("Retry") { Task { await store.loadChat(work.id) } }
                                        .buttonStyle(LasagnaButton(kind: .secondary))
                                }
                                terminalButton
                            }
                            .frame(maxWidth: .infinity)
                        } else if waitingForConversation {
                            if !empty {
                                waitingForConversationNote
                                    .frame(maxWidth: .infinity)
                            }
                        } else if !loaded && work.isOffline && store.asleepMachine(for: work) == nil {
                            EmptyNote(symbol: "wifi.slash", title: "Machine offline",
                                      detail: "The conversation will load when the machine reconnects.")
                                .frame(maxWidth: .infinity)
                        } else if !loaded && !hasInteraction {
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
                    .padding(.horizontal, margin)
                    .padding(.top, 8)
                    .padding(.bottom, 12)
                    .frame(maxWidth: .infinity)
                    // A click on the chat's empty space (between and beside
                    // its messages) puts the cursor in the composer; text,
                    // buttons and links keep their own clicks.
                    .background { FocusComposerTarget(work: work.id) }
                }
                .background { FocusComposerTarget(work: work.id) }
                .scrollIndicators(.automatic)
                .defaultScrollAnchor(.bottom)
                .overlay {
                    if error == nil && empty && waitingForConversation {
                        waitingForConversationNote
                    } else if loaded && error == nil && empty && !hasInteraction {
                        VStack(spacing: 12) {
                            EmptyNote(symbol: "bubble.left.and.bubble.right", title: "Nothing said yet",
                                      detail: work.hasClaudeControls ? "The agent's conversation shows here as it goes."
                                          : Self.terminalHint)
                            if !work.hasClaudeControls { terminalButton }
                        }
                    }
                }
                .onAppear {
                    proxy.scrollTo("bottom", anchor: .bottom)
                    if firstShown == nil { firstShown = pin }
                }
                // Fixes where the shown rows start once there are rows, so
                // rows coming in don't push the oldest shown one out.
                .onChange(of: pin) { if firstShown == nil { firstShown = pin } }
                .onChange(of: store.slot(work.id).outbox.count) { old, new in
                    if new > old { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: working) {
                    if atBottom { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: last) { old, new in
                    guard old != new else { return }
                    if atBottom {
                        // No animation: in a burst each animated scroll was cut
                        // short by the next row, the bottom marker kept leaving
                        // and coming back into view, and the chat redrew in a
                        // loop (minutes, in the burst benchmark).
                        proxy.scrollTo("bottom", anchor: .bottom)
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

    private var waitingForConversationNote: some View {
        VStack(spacing: 12) {
            EmptyNote(symbol: "bubble.left.and.bubble.right",
                      title: "Connecting Chat to \(AgentChoice.name(for: work.agentID))…",
                      detail: Self.terminalHint)
            terminalButton
        }
    }

    private var terminalButton: some View {
        Button(work.hasClaudeControls ? "Show the terminal" : "Open Terminal") {
            (injectedPane ?? store.main).setTerminal(true, for: work)
        }
            .buttonStyle(LasagnaButton())
    }
}

/// The working line at the chat's foot. Without the turn's start in the
/// loaded chat it counts from the work's last event, read here so that
/// events redraw only this line, not the whole chat.
struct WorkingFooter: View {
    @Environment(AppStore.self) private var store
    let workID: String
    let turnStart: Date?

    var body: some View {
        WorkingLine(since: turnStart ?? store.lastActive(workID))
    }
}

/// One item of the chat, with the card of the files its turn changed
/// after it. Always a single view, so the chat's lazy stack can tell how
/// many rows it has without building them all.
struct ChatRow: View, Equatable {
    let item: ChatItem
    let work: Work
    let changes: [FileChange]?
    var repeated: Set<String>?

    /// Rows show the work's id, machine, folder and whether it's offline,
    /// never its status: the work starting or finishing a turn doesn't
    /// redraw every row.
    static func == (a: ChatRow, b: ChatRow) -> Bool {
        a.item == b.item && a.repeated == b.repeated && a.changes == b.changes && a.work.id == b.work.id && a.work.node == b.work.node
            && a.work.offline == b.work.offline && a.work.folder == b.work.folder
            && (a.item.kind != ChatKind.user || a.work.attachments == b.work.attachments)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            ChatItemView(item: item, work: work, repeated: repeated)
            if let changes {
                ChangesCard(changes: changes, work: work)
            }
        }
    }
}

/// The chat's rows and each turn's changed files, worked out once per
/// change to the chat rather than on every redraw. Items that draw nothing
/// get no row, as they took no room in the stack before.
///
/// Events change the end of a chat, so after a change only the turns from
/// the first changed item on are worked out again.
final class ChatRows {
    struct Rows {
        var items: [ChatItem] = []
        var changes: [String: [FileChange]] = [:]
    }

    private var cached = Rows()
    /// The chat the rows were worked out for, and at which change.
    private var token: Int?
    private var revision = 0
    private var count = 0
    /// Where each turn with changes ends, in order, by index and id.
    private var ends: [(index: Int, id: String)] = []
    /// Every item draws, so the rows are the items themselves.
    private var allDraw = true

    /// A turn's changed files, by the id of its last item.
    func changes(for id: String) -> [FileChange]? { cached.changes[id] }

    // A successful artifact_present call often precedes a Markdown link
    // to the same file. Keep the link and draw the card once in that turn.
    private(set) var repeated: [String: Set<String>] = [:]

    private var lastStart: (id: String, index: Int)?

    /// Where a row is among the rows, or nil when it isn't there.
    func start(of id: String?) -> Int? {
        guard let id else { return nil }
        let items = cached.items
        if let s = lastStart, s.id == id, s.index < items.count, items[s.index].id == id { return s.index }
        guard let i = items.firstIndex(where: { $0.id == id }) else { return nil }
        lastStart = (id, i)
        return i
    }

    func rows(_ thread: ChatThread) -> Rows {
        let items = thread.items
        // The first item that changed, from the chat's own log; the whole
        // chat when the log doesn't reach back or it is another chat.
        let common = token.flatMap { thread.firstChange(since: revision, token: $0) } ?? 0
        if token == thread.token && revision == thread.revision { return cached }
        // The turn holding the item before the first change is worked out
        // again too: the change may end that turn or add to it. Items
        // before that turn's start are as they were.
        var start = max(min(common, items.count, count) - 1, 0)
        while start > 0 && items[start].kind != ChatKind.user { start -= 1 }
        if token != thread.token { start = 0 }

        // Keep the turns that ended before it; work out the rest.
        var changes = start == 0 ? [:] : cached.changes
        if start == 0 { ends = [] }
        while let last = ends.last, last.index >= start {
            changes[last.id] = nil
            ends.removeLast()
        }
        if !items.isEmpty {
            let tail = StoreState.turnChanges(items, from: start)
            for i in start..<items.count where tail[items[i].id] != nil { ends.append((i, items[i].id)) }
            changes.merge(tail) { _, new in new }
        }

        if start == 0 { repeated.removeAll(keepingCapacity: true) }
        var presented = Set<String>()
        for item in items[start...] {
            if item.kind == ChatKind.user { presented.removeAll(keepingCapacity: true) }
            if item.kind == ChatKind.tools, let files = item.artifacts {
                presented.formUnion(files.map(\.id))
            } else if item.kind == ChatKind.assistant {
                if let files = item.artifacts, !presented.isEmpty {
                    repeated[item.id] = presented.intersection(files.map(\.id))
                } else if !repeated.isEmpty {
                    repeated[item.id] = nil
                }
            }
        }

        // Before start nothing changed, so what was known still holds.
        allDraw = (start == 0 || allDraw) && items[start...].allSatisfy(ChatItemView.draws)
        let shown = allDraw ? items : items.filter { ChatItemView.draws($0) || changes[$0.id] != nil }
        cached = Rows(items: shown, changes: changes)
        token = thread.token
        revision = thread.revision
        count = items.count
        return cached
    }
}

/// "Commit & PR": commit, push and open a PR from the work's branch.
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
        .help(work.isRemote ? "Open PRs for \(work.node ?? "that machine")'s tasks from there"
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

/// A queued work's way in: it has no agent yet, so no chat or terminal to
/// show, only what it is and Start.
struct QueuedCard: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: "hourglass")
                .foregroundStyle(Palette.text2)
            VStack(alignment: .leading, spacing: 2) {
                Text("Queued · not started")
                    .font(.ui(size: 13, weight: .semibold))
                    .foregroundStyle(Palette.text)
                Text("Its agent starts when you press Start.")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
            }
            Spacer()
            Button("Start") { store.start(work.id) }
                .buttonStyle(LasagnaButton(kind: .primary))
                .disabled(work.isOffline)
        }
        .padding(12)
        .surface(Palette.card, radius: 12)
    }
}

/// Empty space that, when clicked, moves the cursor to the work's composer.
struct FocusComposerTarget: View {
    @Environment(AppStore.self) private var store
    let work: String

    var body: some View {
        Color.clear
            .contentShape(Rectangle())
            .onTapGesture { store.slot(work).composerFocus &+= 1 }
    }
}
