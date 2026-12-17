import SwiftUI

/// The look of a chip under the composer that opens a menu (the model or
/// the mode). A borderless menu draws only its label's icon and text, so
/// the capsule and the chevron go around the menu.
struct ChipStyle: ViewModifier {
    func body(content: Content) -> some View {
        content
            .modifier(ThemedMenuStyle())
            .menuIndicator(.hidden)
            .fixedSize()
            .padding(.leading, 9)
            .padding(.trailing, 21)
            .overlay(alignment: .trailing) {
                Image(systemName: "chevron.down")
                    .font(.ui(size: 8, weight: .semibold))
                    .foregroundStyle(Palette.faint)
                    .padding(.trailing, 9)
                    .allowsHitTesting(false)
            }
            .frame(height: 24)
            .background(Palette.raised, in: Pill())
            .overlay(Pill().strokeBorder(Palette.border))
            .fixedSize()
    }
}

struct ChipLabel: View {
    let symbol: String
    let text: String

    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: symbol)
            Text(text)
        }
        .font(.ui(size: 12, weight: .medium))
        .foregroundStyle(Palette.text2)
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
            ChipLabel(symbol: "cpu", text: ModelName.short(model))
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
