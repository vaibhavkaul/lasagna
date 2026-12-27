import SwiftUI

/// The agent's live prompt and command result, separate from the queued
/// message composer. The daemon verifies each reply against the prompt shown.
struct NativeInteractionCard: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    let monitor: NativeInteractionMonitor
    @State private var observer = UUID()
    @State private var text = ""
    @State private var textSeen: String?

    var body: some View {
        let snapshot = monitor.snapshot
        VStack(alignment: .leading, spacing: 8) {
            if let snapshot, snapshot.hasContent {
                if let background = snapshot.compactBackground {
                    backgroundRows(snapshot, background: background)
                } else if let status = snapshot.statusOnly {
                    HStack(spacing: 6) {
                        Text(status)
                            .font(Theme.meta)
                            .foregroundStyle(Palette.muted)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        if status.contains("Warnings available") {
                            terminalButton.controlSize(.small)
                        }
                    }
                    .padding(.horizontal, 6)
                } else {
                    card(snapshot)
                }
            }
            if let message = monitor.error ?? monitor.connectionNotice {
                HStack(spacing: 8) {
                    Label(message, systemImage: "exclamationmark.circle")
                        .font(Theme.meta)
                        .foregroundStyle(Palette.warning)
                    Spacer(minLength: 0)
                    terminalButton
                    if monitor.error != nil {
                        IconButton(symbol: "xmark", help: "Dismiss") { monitor.dismissError() }
                    }
                }
                .padding(.leading, 10)
                .surface(Palette.card, radius: 10)
            }
        }
        .environment(\.openURL, store.chatOpenURL(work.id))
        .onAppear {
            let id = work.id
            monitor.observe(observer) { [weak store] in
                guard let store else { throw CancellationError() }
                return try await store.client.interaction(id)
            }
        }
        .onDisappear { monitor.stopObserving(observer) }
        .onChange(of: snapshot?.seen) { _, new in
            if let new, textSeen != new { text = "" }
        }
        .onChange(of: monitor.replyVersion) { text = "" }
    }

    private func backgroundRows(_ snapshot: NativeInteraction, background: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                if let status = snapshot.status.nonEmpty {
                    Text(status).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                if monitor.submitting { ProgressView().controlSize(.small) }
                terminalButton.fixedSize()
            }
            let label = Label(background, systemImage: "terminal")
                .foregroundStyle(Palette.text2).textSelection(.enabled)
            let buttons = HStack(spacing: 6) {
                ForEach(snapshot.promptActions) { action in
                    Button(action.key == "stop-jobs" ? "Stop all" : "View") {
                        send(snapshot.reply(action: action.key))
                    }
                    .buttonStyle(LasagnaButton(kind: action.key == "stop-jobs" ? .quiet : .secondary))
                    .accessibilityLabel(action.label)
                    .help(action.label)
                    .disabled(monitor.submitting || snapshot.seen.nonEmpty == nil)
                }
            }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    label.fixedSize()
                    Spacer(minLength: 0)
                    buttons.fixedSize()
                }
                VStack(alignment: .leading, spacing: 4) {
                    label.fixedSize(horizontal: false, vertical: true)
                    buttons
                }
            }
        }
        .font(Theme.meta)
        .foregroundStyle(Palette.muted)
        .padding(.horizontal, 6)
    }

    private func card(_ snapshot: NativeInteraction) -> some View {
        let accent = Self.color(for: snapshot.state)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: Self.symbol(for: snapshot.kind))
                    .foregroundStyle(accent)
                    .accessibilityHidden(true)
                Text(snapshot.title.nonEmpty ?? Self.title(for: snapshot.kind, state: snapshot.state))
                    .font(.ui(size: 13, weight: .semibold))
                    .foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if monitor.submitting { ProgressView().controlSize(.small).accessibilityLabel("Sending reply") }
                terminalButton
            }
            ViewThatFits(in: .vertical) {
                contents(snapshot).fixedSize(horizontal: false, vertical: true)
                ScrollView { contents(snapshot) }
                    .scrollIndicators(.visible)
            }
            .frame(maxHeight: 156, alignment: .topLeading)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    private func contents(_ snapshot: NativeInteraction) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if let body = snapshot.body.nonEmpty {
                Text(SafeURL.linkPreviews(in: body))
                    .font(snapshot.kind == "command" || snapshot.kind == "permission" ? Theme.mono : .ui(size: 13))
                    .foregroundStyle(Palette.text2)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
                    .surface(Palette.raised, radius: 8)
            }
            if let status = snapshot.status.nonEmpty {
                Text(status).font(Theme.meta).foregroundStyle(Palette.muted).textSelection(.enabled)
            }
            if let background = snapshot.background.nonEmpty {
                Label(background, systemImage: "terminal").font(Theme.meta).foregroundStyle(Palette.text2)
                    .textSelection(.enabled)
            }
            let actions = snapshot.promptActions
            if !actions.isEmpty {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 6) { actionButtons(snapshot, actions: actions, full: false) }
                    VStack(alignment: .leading, spacing: 6) { actionButtons(snapshot, actions: actions, full: true) }
                }
            }
            if let placeholder = snapshot.input.nonEmpty {
                HStack(spacing: 8) {
                    TextField(placeholder, text: $text)
                        .textFieldStyle(.plain)
                        .font(.ui(size: 13))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 7)
                        .surface(Palette.canvas, radius: 9)
                        .accessibilityLabel(placeholder)
                        .disabled(monitor.submitting || snapshot.seen.nonEmpty == nil)
                        .onChange(of: text) { _, value in
                            if !value.isEmpty { textSeen = snapshot.seen }
                        }
                        .onSubmit { send(snapshot.reply(action: "text", text: text)) }
                    Button("Reply") { send(snapshot.reply(action: "text", text: text)) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(monitor.submitting || snapshot.reply(action: "text", text: text) == nil)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func actionButtons(_ snapshot: NativeInteraction, actions: [NativeInteraction.Action], full: Bool) -> some View {
        ForEach(actions) { action in
            Button {
                send(snapshot.reply(action: action.key))
            } label: {
                if full {
                    let option = PromptOption(key: action.key, label: action.label, checked: action.selected)
                    OptionRow(option: option, mark: action.selected == true ? "checkmark.circle.fill" : "circle")
                } else if action.selected == true {
                    Label(action.label, systemImage: "checkmark")
                } else {
                    Text(action.label)
                }
            }
            .modifier(InteractionOptionStyle(full: full))
            .disabled(monitor.submitting || snapshot.seen.nonEmpty == nil)
            .accessibilityAddTraits(action.selected == true ? .isSelected : [])
        }
    }

    private var terminalButton: some View {
        Button("Open Terminal") { (injectedPane ?? store.main).setTerminal(true, for: work) }
            .buttonStyle(LasagnaButton(kind: .quiet))
    }

    private func send(_ reply: NativeInteraction.Reply?) {
        guard let reply else { return }
        Task { await monitor.answer(reply, workID: work.id, client: store.client) }
    }

    static func label(for state: String) -> String? {
        switch state {
        case "idle": "Ready"
        case "working": "Thinking"
        case "waiting": "Waiting for input"
        case "connecting": "Connecting"
        case "failed": "Failed"
        case "done": "Done"
        default: nil
        }
    }

    static func color(for state: String) -> Color {
        switch state {
        case "working": Palette.primary
        case "waiting": Palette.warning
        case "connecting": Palette.muted
        case "failed": Palette.danger
        default: Palette.success
        }
    }

    private static func title(for kind: String?, state: String) -> String {
        switch kind {
        case "question": "Question"
        case "permission": "Approval needed"
        case "picker": "Choose an option"
        case "command": "Command"
        case "background": "Background activity"
        case "notice": "Agent notice"
        default: label(for: state) ?? "Agent status"
        }
    }

    private static func symbol(for kind: String?) -> String {
        switch kind {
        case "question": "questionmark.bubble"
        case "permission": "checkmark.shield"
        case "picker": "list.bullet"
        case "command", "background": "terminal"
        default: "info.circle"
        }
    }
}

private struct InteractionOptionStyle: ViewModifier {
    let full: Bool

    func body(content: Content) -> some View {
        if full {
            content.buttonStyle(.plain)
        } else {
            content.buttonStyle(LasagnaButton())
        }
    }
}

/// Plain, selectable output with an independent scroll area for long excerpts.
struct InteractionText: View {
    let text: String
    var monospaced = true

    var body: some View {
        ViewThatFits(in: .vertical) {
            contents.fixedSize(horizontal: false, vertical: true)
            ScrollView { contents }
        }
        .frame(maxHeight: 140, alignment: .topLeading)
        .padding(8)
        .surface(Palette.raised, radius: 8)
    }

    private var contents: some View {
        Text(SafeURL.linkPreviews(in: text))
            .font(monospaced ? Theme.mono : .ui(size: 13))
            .foregroundStyle(Palette.text2)
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}
