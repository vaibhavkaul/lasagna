import SwiftUI

/// Draw the menu's custom label as a plain button.
struct ChipStyle: ViewModifier {
    func body(content: Content) -> some View {
        content
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
    }
}

struct ChipLabel: View {
    let symbol: String
    let text: String
    var maxLabelWidth: CGFloat?

    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: symbol)
            Text(text).lineLimit(1)
        }
        .font(.ui(size: 12, weight: .medium))
        .foregroundStyle(Palette.text2)
        .frame(maxWidth: maxLabelWidth)
        .fixedSize()
        .padding(.leading, 9)
        .padding(.trailing, 21)
        .overlay(alignment: .trailing) {
            Image(systemName: "chevron.down")
                .font(.ui(size: 8, weight: .semibold))
                .foregroundStyle(Palette.faint)
                .padding(.trailing, 9)
                .accessibilityHidden(true)
        }
        .frame(height: 24)
        .background(Palette.raised, in: Pill())
        .overlay(Pill().strokeBorder(Palette.border))
        .contentShape(Rectangle())
    }
}

/// The model the agent answers with. Choosing one sends `/model <id>`:
/// Claude Code's aliases, the models the user's Claude settings name, the
/// one it is on now, or any id typed into "Other…".
struct ModelChip: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let disabled: Bool
    @State private var askOther = false
    @State private var other = ""
    /// The user's Claude settings, read off the main thread on appear.
    @State private var settings = ClaudeModels()

    var body: some View {
        let model = store.agentState(work.id)?.model
        Menu {
            ForEach(ModelName.choices(current: model, settings: settings)) { m in
                Button {
                    store.setModel(work.id, alias: m.id)
                } label: {
                    if ModelName.isCurrent(m, current: model) {
                        Label(m.label, systemImage: "checkmark")
                    } else {
                        Text(m.label)
                    }
                }
            }
            Divider()
            Button("Other…") {
                other = ""
                askOther = true
            }
        } label: {
            ChipLabel(symbol: "cpu", text: ModelName.short(model), maxLabelWidth: 136)
        }
        .modifier(ChipStyle())
        .disabled(disabled)
        .help(model.map { "Model: \($0). Choosing one sends /model." } ?? "The model shows once the agent has answered.")
        .alert("Use another model", isPresented: $askOther) {
            TextField("Model ID, e.g. claude-opus-5-5", text: $other)
            Button("Use") {
                let id = other.trimmingCharacters(in: .whitespaces)
                if !id.isEmpty { store.setModel(work.id, alias: id) }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Lasagna sends /model with it. Claude Code says if your account can't use it.")
        }
        .task { settings = await Task.detached { ClaudeModels.read() }.value }
    }
}

struct NativeModelChip: View {
    @Environment(AppStore.self) private var store
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    let work: Work
    let source: Work.NativeChatSource
    let disabled: Bool
    @State private var menu: NativeModels?
    @State private var change: Task<Void, Never>?
    @State private var changeRevision = 0
    @State private var changeError: String?
    @State private var reconnect = 0

    private struct Refresh: Equatable {
        var reply: String?
        var reconnect: Int
        var offline: Bool
        var interaction: Int
    }

    private var session: String { source.session ?? "" }
    private var isCurrent: Bool { store.work(work.id)?.nativeChatSource == source }

    var body: some View {
        let slot = store.slot(work.id)
        let refresh = Refresh(reply: slot.nativeReplyID, reconnect: reconnect, offline: work.isOffline,
                              interaction: slot.nativeInteraction.replyVersion)
        let model = menu?.currentLabel
        let modelDescription = model.map { "Model: \($0)" }
        Menu {
            ForEach(menu?.choices ?? []) { choice in
                Button { select(choice.id) } label: {
                    if choice.id == menu?.current {
                        Label(choice.label, systemImage: "checkmark")
                    } else {
                        Text(choice.label)
                    }
                }
            }
            if menu?.choices.isEmpty == false { Divider() }
            Button("Choose in Terminal…", action: openTerminal)
        } label: {
            ChipLabel(symbol: "cpu", text: change == nil ? model ?? "Model" : "Switching…", maxLabelWidth: 170)
        }
        .modifier(ChipStyle())
        .disabled(disabled || change != nil)
        .accessibilityLabel(modelDescription ?? "Model")
        .help(modelDescription ?? "Choose a model")
        .task(id: refresh) { await loadModels() }
        .onChange(of: store.connection) { _, state in
            if state == .live { reconnect &+= 1 }
        }
        .onDisappear {
            if let change {
                change.cancel()
                self.change = nil
                changeRevision &+= 1
            }
        }
        .alert("Couldn’t change model", isPresented: Binding(
            get: { changeError != nil }, set: { if !$0 { changeError = nil } }
        )) {
            Button("Open Terminal", action: openTerminal)
            Button("Dismiss", role: .cancel) {}
        } message: {
            Text(changeError ?? "")
        }
    }

    private func loadModels() async {
        let revision = changeRevision
        guard !work.isOffline else { return }
        // A turn can write several assistant messages together.
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled, isCurrent, changeRevision == revision, change == nil else { return }
        guard let result = try? await store.client.nativeModels(work.id), !Task.isCancelled, isCurrent,
              changeRevision == revision, result.agentSessionId == session else { return }
        // A temporary dialog can obscure the footer during a turn.
        if result.current != nil || menu == nil { menu = result }
    }

    private func select(_ id: String) {
        guard !disabled, id != menu?.current, isCurrent, change == nil else { return }
        changeRevision &+= 1
        let revision = changeRevision
        change = Task {
            defer { if changeRevision == revision { change = nil } }
            do {
                let result = try await store.client.setNativeModel(work.id, agentSessionId: session, model: id)
                guard !Task.isCancelled, isCurrent, changeRevision == revision else { return }
                guard result.agentSessionId == session else {
                    changeError = "The conversation changed. Check the model in Terminal."
                    return
                }
                menu = result
                if result.terminal == true { store.slot(work.id).nativeInteraction.commandSent() }
            } catch {
                if !Task.isCancelled, isCurrent, changeRevision == revision { changeError = error.localizedDescription }
            }
        }
    }

    private func openTerminal() {
        guard isCurrent else { return }
        (injectedPane ?? store.main).setTerminal(true, for: work)
    }
}

/// Claude's permission mode, as its screen shows it. Choosing one presses
/// Shift+Tab until the screen shows it.
struct ModeChip: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let disabled: Bool

    var body: some View {
        let mode = store.agentState(work.id)?.mode
        let known = !(mode ?? "").isEmpty
        Menu {
            ForEach(ModeSwitch.offered, id: \.self) { m in
                Button {
                    store.setMode(work.id, to: m)
                } label: {
                    if m == mode {
                        Label(ModeSwitch.label(m), systemImage: "checkmark")
                    } else {
                        Text(ModeSwitch.label(m))
                    }
                }
            }
        } label: {
            ChipLabel(symbol: store.changingMode ? "ellipsis" : ModeSwitch.symbol(mode),
                      text: store.changingMode ? "Switching…" : known ? ModeSwitch.label(mode) : "Mode")
        }
        .modifier(ChipStyle())
        .disabled(disabled || !known || store.changingMode)
        .help(known ? "Permission mode. Choosing one presses Shift+Tab until Claude shows it." :
            "Claude's mode shows when its input box is on screen.")
    }
}
