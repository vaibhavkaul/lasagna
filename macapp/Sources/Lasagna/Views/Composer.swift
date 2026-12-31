import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Where the user writes to the agent. Return sends, Shift-Return makes a
/// new line. Pasted files appear as previews and are sent as references.
/// Esc interrupts the agent. What's typed and not sent
/// is kept per work, across switching works and restarts.
struct Composer: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    /// A dialog is up: typing would go into it.
    let blocked: Bool
    @State private var text: String
    @State private var attached: [Attachment]

    private var message: String {
        ChatAttachmentParts.message(text: text, files: attached, work: work)
    }

    /// draft is the text to start with; nil starts with the work's kept
    /// draft.
    init(work: Work, blocked: Bool, draft: String? = nil) {
        self.work = work
        self.blocked = blocked
        let parts = ChatAttachmentParts(draft ?? Drafts().text(work.id), work: work)
        _text = State(initialValue: parts.text)
        _attached = State(initialValue: parts.files)
    }
    @State private var uploading = false
    @State private var attachmentFailures: [String] = []
    @State private var attachmentsToRetry: [(name: String, data: Data)] = []
    @State private var mic = VoiceCapture()
    private enum StopTarget {
        case claude
        case native(Work.NativeChatSource, NativeInteraction.Reply)
    }
    @State private var stopConfirmation: StopTarget?
    @AppStorage("interruptConfirmed") private var interruptConfirmed = false
    @FocusState private var focused: Bool
    /// The "/" menu: the highlighted row, and whether Esc closed it for the
    /// text as it is now.
    @State private var menuIndex = 0
    @State private var menuClosedFor: String?
    @State private var showingSkills = false
    @State private var showingGuard = false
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
    private var queueingOffline: Bool { asleep == nil && work.canQueueOfflineNativeMessage }
    private var offline: Bool { work.isOffline && asleep == nil && !queueingOffline }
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
        if queueingOffline { return "Write a message to send when \(work.node ?? "the machine") reconnects." }
        if work.isOffline { return "\(work.node ?? "That machine") is offline" }
        if work.status == Status.ended { return "The agent ended. Resume it from the ⋯ menu." }
        if work.status == Status.queued { return "Queued: press Start above to begin" }
        let ask = work.agentName.nonEmpty.map { "Message \($0)" } ?? "Ask anything"
        if work.hasClaudeControls, let p = work.pair, !work.isRemote { return "\(ask). @\(p.firstName) to ask \(Teammate.profile(p.firstName))." }
        return "\(ask). Paste or drop an image or PDF."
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
        .onChange(of: fill, initial: true) {
            guard let f = fill else { return }
            let parts = ChatAttachmentParts(f, work: work)
            text = parts.text
            attached += parts.files.filter { !attached.contains($0) }
            mentionClosedFor = parts.text
            focused = true
            store.slot(work.id).composerFill = nil
        }
        .onChange(of: nativeSend) { _, state in
            if case .sent(let draft) = state, message == draft {
                text = ""
                attached = []
            }
        }
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: 10) {
            if nativeSend != .sending, !attached.isEmpty {
                ScrollView(.horizontal) {
                    HStack(spacing: 8) {
                        ForEach(Array(attached.enumerated()), id: \.offset) { index, file in
                            ChatAttachmentPreview(work: work, file: file) {
                                attached.remove(at: index)
                                saveAttachments()
                                focused = true
                            }
                            .id(file.n)
                        }
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
            }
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
                        guard !isComposing else { return .ignored }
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
                        guard !isComposing else { return .ignored }
                        if let t = mentionChoice {
                            mention(t)
                            return .handled
                        }
                        guard let c = menuChoice else { return .ignored }
                        choose(c)
                        return .handled
                    }
                    .onKeyPress(.upArrow) {
                        guard !isComposing else { return .ignored }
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
                        guard !isComposing else { return .ignored }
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
                        guard !isComposing else { return .ignored }
                        if !mentions.isEmpty {
                            mentionClosedFor = text
                            return .handled
                        }
                        if !menuItems.isEmpty {
                            menuClosedFor = text
                            showingSkills = false
                            return .handled
                        }
                        guard stopTurn() else { return .ignored }
                        return .handled
                    }
                    .onChange(of: text) {
                        menuIndex = 0
                        mentionIndex = 0
                        showingSkills = false
                        keepDraftSoon()
                    }
                    .onKeyPress(characters: ["v"], phases: .down) { press in
                        guard canAttach, press.modifiers.contains(.command), let pasted = Attachments.pasted() else { return .ignored }
                        upload(pasted)
                        return .handled
                    }
            }
            HStack(spacing: 8) {
                IconButton(symbol: "paperclip", help: "Attach an image or PDF") { pickFiles() }
                    .disabled(!canAttach)
                if work.hasClaudeControls {
                    ModelChip(work: work, disabled: disabled)
                    ModeChip(work: work, disabled: disabled)
                } else if let source = work.nativeChatSource {
                    NativeModelChip(work: work, source: source, disabled: disabled || queueingOffline)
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
                if let guardStatus = store.slot(work.id).nativeInteraction.snapshot?.repositoryGuard {
                    IconButton(symbol: "info.circle", help: guardStatus.title) { showingGuard.toggle() }
                        .accessibilityHint("Shows repository hook details")
                        .popover(isPresented: $showingGuard, arrowEdge: .top) {
                            VStack(alignment: .leading, spacing: 8) {
                                Text(guardStatus.title)
                                    .font(.ui(size: 13, weight: .semibold))
                                    .accessibilityAddTraits(.isHeader)
                                Text(guardStatus.detail).font(Theme.meta).foregroundStyle(Palette.muted)
                                if guardStatus == .unverified {
                                    Button("Open Terminal") { openTerminal() }
                                        .buttonStyle(LasagnaButton(kind: .secondary))
                                }
                            }
                            .padding(14)
                            .frame(width: 245, alignment: .leading)
                        }
                }
                if let target = nativeStopTarget {
                    Button { stopTurn(target) } label: {
                        Label("Stop", systemImage: "stop.fill")
                            .font(.ui(size: 12, weight: .semibold))
                    }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .disabled(store.slot(work.id).nativeInteraction.submitting)
                    .accessibilityLabel("Stop active turn")
                    .help("Stop the active turn (Esc)")
                }
                Button(action: submit) {
                    ViewThatFits(in: .horizontal) {
                        if sendLabel != "Send message" && !message.isEmpty {
                            Text(sendLabel).lineLimit(1).padding(.horizontal, 10).frame(height: 30)
                        }
                        Image(systemName: queueingOffline ? "clock" : "arrow.up")
                            .frame(width: 30, height: 30)
                    }
                    .font(.ui(size: 13, weight: .bold))
                    .foregroundStyle(canSend ? Palette.canvas : Palette.faint)
                    .background(canSend ? Palette.text : Palette.raised, in: Capsule())
                }
                .buttonStyle(.plain)
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(!canSend)
                .accessibilityLabel(sendLabel)
                .help("\(sendLabel) with Return. Use Shift-Return for a new line.")
            }
            if case .failed(let message) = nativeSend {
                HStack(spacing: 8) {
                    ErrorText(message)
                    Spacer()
                    Button("Retry") { submit() }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .disabled(!canSend)
                    Button("Open Terminal") { openTerminal() }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                }
            }
            if text.isEmpty, attached.isEmpty, let message = deliveryLabel {
                Label(message, systemImage: "checkmark.circle")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
            }
            if queueingOffline, !message.isEmpty, !work.canQueueOffline(message) {
                Text("Commands and attachments require the machine to be online.")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
            }
            if !attachmentFailures.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(attachmentFailures.enumerated()), id: \.offset) { _, failure in
                        ErrorText(failure)
                    }
                    HStack {
                        if !attachmentsToRetry.isEmpty {
                            Button("Retry attachments") { upload(nil) }
                                .buttonStyle(LasagnaButton(kind: .secondary))
                                .disabled(!canAttach)
                        }
                        Button("Dismiss") {
                            attachmentFailures = []
                            attachmentsToRetry = []
                        }
                        .buttonStyle(LasagnaButton(kind: .quiet))
                    }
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
            guard !files.isEmpty, canAttach else { return false }
            upload(.files(files))
            return true
        }
        .onAppear { focused = true }
        .task(id: SlashMenu.Scope(work)) { store.loadCommands(work.id) }
        .onChange(of: work.isOffline) { if !work.isOffline { store.loadCommands(work.id) } }
        .onDisappear {
            keepDraftNow()
            if !work.hasClaudeControls { mic.cancel() }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in keepDraftNow() }
        .confirmationDialog("Stop the active turn?", isPresented: Binding(
            get: { stopConfirmation != nil }, set: { if !$0 { stopConfirmation = nil } }
        ), presenting: stopConfirmation) { target in
            Button("Stop turn") {
                interruptConfirmed = true
                performStop(target)
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("Escape also stops the active turn while the message field has focus.")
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
        guard !disabled, !queueingOffline, menuClosedFor != text else { return [] }
        let commands = store.slashCommands(for: work)
        if showingSkills { return SlashMenu.skills(for: text, in: commands) }
        guard let q = SlashMenu.query(text) else { return [] }
        let found = SlashMenu.matches(q, in: commands)
        // Typed in full already: nothing left to complete.
        if found.count == 1, found[0].token == text { return [] }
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
        guard !disabled, !uploading, !message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        if work.hasClaudeControls { return true }
        if mic.recording || mic.working { return false }
        return queueingOffline ? work.canQueueOffline(message) : store.slot(work.id).nativeChatReady
    }

    private var canAttach: Bool { !disabled && !queueingOffline && !uploading }
    private var isComposing: Bool { (NSApp.keyWindow?.firstResponder as? NSTextView)?.hasMarkedText() == true }

    private var sendLabel: String {
        if queueingOffline { return "Queue message" }
        if work.nativeChatSource != nil && !SlashMenu.isSlashCommand(text) {
            let active = store.slot(work.id).nativeInteraction.snapshot.map { $0.state == "working" }
                ?? store.thread(work.id).showsWorking(for: work)
            if active { return "Send follow-up" }
        }
        return "Send message"
    }

    private var deliveryLabel: String? {
        let slot = store.slot(work.id)
        switch slot.nativeDelivery {
        case .sent: return slot.outbox.isEmpty ? "Message sent" : nil
        case .command: return "Command sent"
        case nil: return nil
        }
    }

    /// What the agent is doing, beside the send button.
    private var agentLine: String {
        if asleep != nil { return store.isWaking(work) ? "Waking" : "Asleep" }
        if queueingOffline { return "Queues while offline" }
        if work.isOffline { return "Offline" }
        if !work.hasClaudeControls {
            if nativeSend == .sending { return "Sending…" }
            if let interaction = store.slot(work.id).nativeInteraction.snapshot,
               let label = NativeInteractionCard.label(for: interaction.state) {
                if interaction.state == "failed" && store.thread(work.id).items.last?.text == "Turn interrupted" {
                    return "Turn stopped"
                }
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

    /// Choose images or PDFs to attach, as pasting or dropping would.
    private func pickFiles() {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.allowedContentTypes = Attachments.types
        guard panel.runModal() == .OK else { return }
        upload(.files(panel.urls))
    }

    private func submit() {
        guard canSend, !isComposing else { return }
        if !work.hasClaudeControls {
            if !SlashMenu.skills(for: text, in: store.slashCommands(for: work)).isEmpty {
                menuClosedFor = nil
                menuIndex = 0
                showingSkills = true
                return
            }
            draftWrite?.cancel()
            draftWrite = nil
            store.sendNative(message, to: work)
            return
        }
        let t = message.trimmingCharacters(in: .whitespacesAndNewlines)
        if !work.isRemote, let to = PairMention.route(t, pair: work.pair?.login, teammates: store.teammates) {
            // @Name goes to that teammate, not the agent.
            guard !to.question.isEmpty else { return }
            store.askPair(work.id, to.question, login: to.login, via: AskVia.composer)
        } else {
            store.send(t, to: work.id)
        }
        text = ""
        attached = []
        draftWrite?.cancel()
        store.drafts.clear(work.id)
    }

    private func openTerminal() {
        (injectedPane ?? store.main).setTerminal(true, for: work)
    }

    private func saveAttachments() {
        draftWrite?.cancel()
        draftWrite = nil
        store.drafts.set(work.id, message)
    }

    private func keepDraftSoon() {
        draftWrite?.cancel()
        let drafts = store.drafts, id = work.id, t = message
        draftWrite = Task {
            try? await Task.sleep(for: Self.draftDelay)
            if !Task.isCancelled { drafts.set(id, t) }
        }
    }

    private func keepDraftNow() {
        guard let pending = draftWrite else { return }
        pending.cancel()
        draftWrite = nil
        store.drafts.set(work.id, message)
    }

    private var nativeStopTarget: StopTarget? {
        guard !work.isOffline, let source = work.nativeChatSource,
              let reply = store.slot(work.id).nativeInteraction.snapshot?.interruptReply else { return nil }
        return .native(source, reply)
    }

    @discardableResult
    private func stopTurn(_ target: StopTarget? = nil) -> Bool {
        guard !work.isOffline else { return false }
        guard let target = target ?? (work.hasClaudeControls ? .claude : nativeStopTarget) else { return false }
        if interruptConfirmed {
            performStop(target)
        } else {
            stopConfirmation = target
        }
        return true
    }

    private func performStop(_ target: StopTarget) {
        switch target {
        case .claude:
            guard store.work(work.id)?.hasClaudeControls == true else { return }
            store.interrupt(work.id)
        case .native(let source, let reply):
            guard store.work(work.id)?.nativeChatSource == source else { return }
            let monitor = store.slot(work.id).nativeInteraction
            Task { await monitor.answer(reply, workID: work.id, client: store.client) }
        }
    }

    private func upload(_ pasted: Attachments.Pasted?) {
        guard canAttach else { return }
        let pending = attachmentsToRetry
        attachmentsToRetry = []
        attachmentFailures = []
        uploading = true
        Task {
            let batch = if let pasted { await Attachments.read(pasted) } else { Attachments.Batch(files: pending) }
            attachmentFailures = batch.errors
            for (name, data) in batch.files {
                do {
                    let file = try await store.attach(work.id, name: name, data: data)
                    await store.thumbnails.remember(data, id: work.id, file: file)
                    attached.append(file)
                    saveAttachments()
                } catch {
                    if let status = (error as? DaemonError)?.status, (400..<500).contains(status), status != 408 {
                        attachmentFailures.append("Couldn’t attach \(name). \(error.localizedDescription)")
                    } else {
                        attachmentFailures.append("Couldn’t confirm the upload of \(name). Check the task’s attachments before retrying.")
                        attachmentsToRetry.append((name, data))
                    }
                }
            }
            uploading = false
        }
    }
}
