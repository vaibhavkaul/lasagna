import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Where the user writes to the agent. Return sends, Shift-Return makes a
/// new line. A pasted or dropped image is uploaded to the work and its path
/// put in the message. Esc interrupts the agent. What's typed and not sent
/// is kept per work, across switching works and restarts.
struct Composer: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    /// A dialog is up: typing would go into it.
    let blocked: Bool
    @State private var text: String

    /// draft is the text to start with; nil starts with the work's kept
    /// draft.
    init(work: Work, blocked: Bool, draft: String? = nil) {
        self.work = work
        self.blocked = blocked
        _text = State(initialValue: draft ?? Drafts().text(work.id))
    }
    @State private var uploading = false
    @State private var mic = VoiceCapture()
    @State private var askInterrupt = false
    @AppStorage("interruptConfirmed") private var interruptConfirmed = false
    @FocusState private var focused: Bool
    /// The "/" menu: the highlighted row, and whether Esc closed it for the
    /// text as it is now.
    @State private var menuIndex = 0
    @State private var menuClosedFor: String?
    /// The "@" list: the highlighted row, and whether Esc closed it for the
    /// text as it is now.
    @State private var mentionIndex = 0
    @State private var mentionClosedFor: String?
    /// The draft is written a moment after typing stops, not on every
    /// keystroke, and at once when the composer goes away or the app quits.
    @State private var draftWrite: Task<Void, Never>?
    static let draftDelay: Duration = .milliseconds(400)

    /// The work's cloud machine sleeps: a message wakes it, so the
    /// composer stays open.
    private var asleep: CloudBox? { store.asleepMachine(for: work) }
    private var offline: Bool { work.isOffline && asleep == nil }
    private var nativeSend: NativeSendState? { work.hasClaudeControls ? nil : store.slot(work.id).nativeSend }

    var disabled: Bool {
        blocked || offline || work.status == Status.ended || work.status == Status.queued || nativeSend == .sending
    }

    var placeholder: String {
        if blocked { return "Waiting for your answer above" }
        if let box = asleep {
            return store.isWaking(work) ? "\(work.node ?? "Its machine") is waking…"
                : "\(work.node ?? "Its machine") is asleep. Sending wakes it (\(CloudMachineFormat.wakeTime(box.provider)))."
        }
        if work.isOffline { return "\(work.node ?? "That machine") is offline" }
        if work.status == Status.ended { return "The agent ended. Resume it from the ⋯ menu." }
        if work.status == Status.queued { return "Queued: press Start above to begin" }
        if work.hasClaudeControls, let p = work.pair, !work.isRemote { return "Ask anything. @\(p.firstName) to ask \(Teammate.profile(p.firstName))." }
        return "Ask anything. Paste or drop a screenshot to attach it."
    }

    var body: some View {
        let _ = RenderCount.hit("Composer")
        let fill = store.slot(work.id).composerFill
        VStack(spacing: 8) {
            if !menuItems.isEmpty {
                SlashMenuList(items: menuItems, selected: min(menuIndex, menuItems.count - 1)) { choose($0) }
            }
            let people = mentions
            if !people.isEmpty {
                MentionList(people: people, pair: work.pair?.login, selected: min(mentionIndex, people.count - 1)) { mention($0) }
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            card
        }
        .onChange(of: store.slot(work.id).composerFocus) {
            if !disabled { focused = true }
        }
        .onChange(of: store.slot(work.id).holdTalk) {
            switch store.slot(work.id).holdTalk.action {
            case .start: if store.voice?.isSetUp == true && !disabled { mic.begin(store.client) }
            case .stop: mic.end(store.client, work: work.id) { t in
                    let s = t.cleaned
                    if !s.isEmpty { insertSpoken(s) }
                }
            case .cancel: mic.cancel()
            default: break
            }
        }
        .onChange(of: fill) {
            guard let f = fill else { return }
            text = f
            mentionClosedFor = f
            focused = true
            store.slot(work.id).composerFill = nil
        }
        .onChange(of: nativeSend) { _, state in
            if case .sent(let draft) = state, text == draft {
                text = ""
            }
        }
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: 10) {
            ZStack(alignment: .topLeading) {
                if text.isEmpty {
                    Text(placeholder)
                        .font(Theme.body)
                        .foregroundStyle(Palette.faint)
                        .padding(.leading, 5)
                        .padding(.top, 1)
                        .allowsHitTesting(false)
                }
                // While the pending bubble is visible keep the original draft
                // intact so a rejected send puts it straight back in the editor.
                TextEditor(text: nativeSend == .sending ? .constant("") : $text)
                    .accessibilityLabel("Message")
                    .font(Theme.body)
                    .foregroundStyle(Palette.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 40, maxHeight: 180)
                    .fixedSize(horizontal: false, vertical: true)
                    .focused($focused)
                    .disabled(disabled)
                    .onKeyPress(.return, phases: .down) { press in
                        if press.modifiers.contains(.shift) || press.modifiers.contains(.option) { return .ignored }
                        if let t = mentionChoice {
                            mention(t)
                            return .handled
                        }
                        if let c = menuChoice {
                            choose(c)
                            return .handled
                        }
                        submit()
                        return .handled
                    }
                    .onKeyPress(.tab) {
                        if let t = mentionChoice {
                            mention(t)
                            return .handled
                        }
                        guard let c = menuChoice else { return .ignored }
                        choose(c)
                        return .handled
                    }
                    .onKeyPress(.upArrow) {
                        let people = mentions
                        if !people.isEmpty {
                            mentionIndex = (mentionIndex - 1 + people.count) % people.count
                            return .handled
                        }
                        guard !menuItems.isEmpty else { return .ignored }
                        menuIndex = (menuIndex - 1 + menuItems.count) % menuItems.count
                        return .handled
                    }
                    .onKeyPress(.downArrow) {
                        let people = mentions
                        if !people.isEmpty {
                            mentionIndex = (mentionIndex + 1) % people.count
                            return .handled
                        }
                        guard !menuItems.isEmpty else { return .ignored }
                        menuIndex = (menuIndex + 1) % menuItems.count
                        return .handled
                    }
                    .onKeyPress(.escape) {
                        if !mentions.isEmpty {
                            mentionClosedFor = text
                            return .handled
                        }
                        if !menuItems.isEmpty {
                            menuClosedFor = text
                            return .handled
                        }
                        guard work.hasClaudeControls else { return .ignored }
                        interrupt()
                        return .handled
                    }
                    .onChange(of: text) {
                        menuIndex = 0
                        mentionIndex = 0
                        keepDraftSoon()
                    }
                    .onKeyPress(characters: ["v"], phases: .down) { press in
                        guard press.modifiers.contains(.command), let pasted = Attachments.pasted() else { return .ignored }
                        Task { upload(await Attachments.load(pasted)) }
                        return .handled
                    }
            }
            HStack(spacing: 8) {
                IconButton(symbol: "paperclip", help: "Attach an image (or paste or drop one)") { pickFiles() }
                    .disabled(disabled)
                if work.hasClaudeControls {
                    ModelChip(work: work, disabled: disabled)
                    ModeChip(work: work, disabled: disabled)
                } else if let source = work.nativeChatSource {
                    NativeModelChip(work: work, source: source, disabled: disabled)
                        .id(source)
                }
                if store.voice?.isSetUp == true {
                    ComposerMic(capture: mic, work: work.id, disabled: disabled) { insertSpoken($0) }
                }
                if uploading {
                    ProgressView().controlSize(.small)
                    Text("Attaching…").font(Theme.meta).foregroundStyle(Palette.muted).lineLimit(1)
                }
                Spacer()
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 5) {
                        StatusDot(color: agentColor, size: 6)
                        Text(agentLine).lineLimit(1)
                    }
                    StatusDot(color: agentColor, size: 6)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(agentLine)
                .help(agentLine)
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                Button(action: submit) {
                    Image(systemName: "arrow.up")
                        .font(.ui(size: 13, weight: .bold))
                        .foregroundStyle(canSend ? Palette.canvas : Palette.faint)
                        .frame(width: 30, height: 30)
                        .background(canSend ? Palette.text : Palette.raised, in: Circle())
                }
                .buttonStyle(.plain)
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(!canSend)
                .accessibilityLabel("Send message")
                .help("Return to send, Shift-Return for a new line")
            }
            if case .failed(let message) = nativeSend {
                HStack(spacing: 8) {
                    ErrorText(message)
                    Spacer()
                    Button("Open Terminal") { (injectedPane ?? store.main).setTerminal(true, for: work) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                }
            }
            if let e = mic.error { ErrorText(e) }
        }
        .padding(.horizontal, 14)
        .padding(.top, 14)
        .padding(.bottom, 10)
        .surface(Palette.card, radius: 18, stroke: focused ? Palette.input : Palette.border)

        .shadow(color: .black.opacity(0.06), radius: 1, y: 1)
        .opacity(disabled ? 0.7 : 1)
        .dropDestination(for: URL.self) { urls, _ in
            let files = urls.filter(Attachments.accepts)
            guard !files.isEmpty, !disabled else { return false }
            Task { upload(await Attachments.load(files)) }
            return true
        }
        .onAppear {
            focused = true
            store.loadCommands(work.id)
        }
        .onChange(of: work.agentID) { store.loadCommands(work.id) }
        .onDisappear {
            keepDraftNow()
            if !work.hasClaudeControls { mic.cancel() }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in keepDraftNow() }
        .confirmationDialog("Interrupt the agent?", isPresented: $askInterrupt) {
            Button("Interrupt") {
                interruptConfirmed = true
                store.interrupt(work.id)
            }
        } message: {
            Text("Esc stops what the agent is doing, as Esc does in the terminal.")
        }
    }

    /// Puts spoken text in at the cursor, or at the end when the composer
    /// isn't being typed in, with a space before it when needed.
    private func insertSpoken(_ s: String) {
        if focused, let tv = NSApp.keyWindow?.firstResponder as? NSTextView, tv.string == text {
            let r = tv.selectedRange()
            let before = (tv.string as NSString).substring(to: r.location)
            tv.insertText((before.last.map { $0.isWhitespace } ?? true ? "" : " ") + s, replacementRange: r)
        } else {
            text += (text.last.map { $0.isWhitespace } ?? true ? "" : " ") + s
        }
    }

    /// The commands the "/" menu shows for what's typed, or none.
    private var menuItems: [SlashCommand] {
        guard !disabled, menuClosedFor != text, let q = SlashMenu.query(text) else { return [] }
        let found = SlashMenu.matches(q, in: store.slashCommands(for: work))
        // Typed in full already: nothing left to complete.
        if found.count == 1, found[0].name == q { return [] }
        return found
    }

    private var menuChoice: SlashCommand? {
        let items = menuItems
        return items.isEmpty ? nil : items[min(menuIndex, items.count - 1)]
    }

    /// The teammates the "@" list shows for what's typed, or none. Only
    /// this Mac's works can ask teammates.
    private var mentions: [Teammate] {
        guard work.hasClaudeControls, !disabled, !work.isRemote, mentionClosedFor != text, let q = PairMention.query(text) else { return [] }
        let found = PairMention.candidates(q, pair: work.pair?.login, teammates: store.teammates)
        if found.count == 1, found[0].firstName.caseInsensitiveCompare(q) == .orderedSame { return [] }
        return Array(found.prefix(8))
    }

    private var mentionChoice: Teammate? {
        let people = mentions
        return people.isEmpty ? nil : people[min(mentionIndex, people.count - 1)]
    }

    private func mention(_ t: Teammate) {
        text = PairMention.complete(t)
        mentionClosedFor = text
        focused = true
    }

    private func choose(_ c: SlashCommand) {
        text = SlashMenu.complete(c)
        menuClosedFor = text
        focused = true
    }

    private var canSend: Bool {
        guard !disabled, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        return work.hasClaudeControls || (store.slot(work.id).nativeChatReady && !mic.recording && !mic.working && !uploading)
    }

    /// What the agent is doing, beside the send button.
    private var agentLine: String {
        if asleep != nil { return store.isWaking(work) ? "Waking" : "Asleep" }
        if work.isOffline { return "Offline" }
        if !work.hasClaudeControls {
            if nativeSend == .sending { return "Sending…" }
            if let interaction = store.slot(work.id).nativeInteraction.snapshot,
               let label = NativeInteractionCard.label(for: interaction.state) {
                if interaction.state == "working", store.thread(work.id).items.last?.calls?.contains(where: \.isRunning) == true {
                    return "Running tools"
                }
                return label
            }
            if let turn = store.thread(work.id).nativeTurn { return turn.working ? "Active" : "Quiet" }
            return work.activityLabel ?? AgentChoice.name(for: work.agentID)
        }
        switch work.status {
        case Status.working, Status.starting: return "Claude is working"
        case Status.needsInput: return "Claude is waiting on you"
        case Status.ended: return "Agent ended"
        case Status.queued: return "Queued"
        default: return "Claude is ready"
        }
    }

    private var agentColor: Color {
        if work.isOffline || work.status == Status.ended { return Palette.faint }
        if !work.hasClaudeControls, let state = store.slot(work.id).nativeInteraction.snapshot?.state {
            return NativeInteractionCard.color(for: state)
        }
        switch work.status {
        case Status.working, Status.starting: return Palette.primary
        case Status.needsInput: return Palette.warning
        default: return Palette.success
        }
    }

    /// Choose images to attach, as pasting or dropping would.
    private func pickFiles() {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.allowedContentTypes = Attachments.types
        guard panel.runModal() == .OK else { return }
        let urls = panel.urls
        Task { upload(await Attachments.load(urls)) }
    }

    private func submit() {
        guard canSend else { return }
        if !work.hasClaudeControls {
            draftWrite?.cancel()
            draftWrite = nil
            store.sendNative(text, to: work)
            return
        }
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !work.isRemote, let to = PairMention.route(t, pair: work.pair?.login, teammates: store.teammates) {
            // @Name goes to that teammate, not the agent.
            guard !to.question.isEmpty else { return }
            store.askPair(work.id, to.question, login: to.login, via: AskVia.composer)
        } else {
            store.send(t, to: work.id)
        }
        text = ""
        draftWrite?.cancel()
        store.drafts.clear(work.id)
    }

    private func keepDraftSoon() {
        draftWrite?.cancel()
        let drafts = store.drafts, id = work.id, t = text
        draftWrite = Task {
            try? await Task.sleep(for: Self.draftDelay)
            if !Task.isCancelled { drafts.set(id, t) }
        }
    }

    private func keepDraftNow() {
        guard let pending = draftWrite else { return }
        pending.cancel()
        draftWrite = nil
        store.drafts.set(work.id, text)
    }

    private func interrupt() {
        guard !work.isOffline else { return }
        if interruptConfirmed {
            store.interrupt(work.id)
        } else {
            askInterrupt = true
        }
    }

    private func upload(_ files: [(name: String, data: Data)]) {
        guard !files.isEmpty, !disabled else { return }
        uploading = true
        Task {
            for (name, data) in files {
                if let path = await store.attach(work.id, name: name, data: data) {
                    text += (text.isEmpty || text.hasSuffix(" ") || text.hasSuffix("\n") ? "" : " ") + path + " "
                }
            }
            uploading = false
        }
    }
}
