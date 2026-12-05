import SwiftUI

/// The dialog the agent's screen shows, pinned above the composer: a
/// permission's options as buttons (the first the default, 1 to 9 choose),
/// or a question's options, with checkboxes for a multi-select and a field
/// for a typed answer.
struct PromptCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let prompt: Prompt
    @State private var ticked: Set<String> = []
    @State private var other = ""
    @State private var reply = ""
    @FocusState private var focused: Bool

    var options: [PromptOption] { prompt.options ?? [] }

    var body: some View {
        let _ = RenderCount.hit("PromptCard")
        VStack(alignment: .leading, spacing: 12) {
            header
            if prompt.kind == PromptKind.permission {
                permission
            } else {
                question
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 16)
        .overlay(alignment: .leading) {
            RoundedRectangle(cornerRadius: Theme.r(2)).fill(Palette.warning).frame(width: 3).padding(.vertical, 16)
        }
        .disabled(work.isOffline)
        // Focused, so its number keys answer it; the composer is off.
        .focusable()
        .focusEffectDisabled()
        .focused($focused)
        .onAppear {
            ticked = Set(options.filter { $0.checked == true }.map(\.key))
            focused = true
        }
        .onChange(of: prompt.seen) { ticked = Set(options.filter { $0.checked == true }.map(\.key)) }
        .onKeyPress(characters: .decimalDigits) { press in
            guard prompt.kind == PromptKind.permission || prompt.multi != true,
                  options.contains(where: { $0.key == press.characters }) else { return .ignored }
            store.answer(work.id, choose: press.characters)
            return .handled
        }
    }

    @ViewBuilder private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(prompt.kind == PromptKind.permission ? "APPROVAL NEEDED" : "QUESTION")
                .font(.ui(size: 11, weight: .semibold))
                .kerning(0.6)
                .foregroundStyle(Palette.warning)
            if let s = prompt.subagent, !s.isEmpty {
                Text("from the \(s) agent").font(Theme.meta).foregroundStyle(Palette.muted)
            }
            Spacer()
            Button("Answer in terminal") { store.pane(for: work.id).showTerminal = true }
                .buttonStyle(.plain)
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
        }
        if prompt.kind == PromptKind.permission {
            Text(prompt.tool.map { $0.isEmpty ? "Permission" : $0 } ?? "Permission")
                .font(.ui(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text)
        } else if let q = prompt.prompt {
            Text(q)
                .font(.ui(size: 15, weight: .semibold))
                .foregroundStyle(Palette.text)
                .textSelection(.enabled)
        }
    }

    @ViewBuilder private var permission: some View {
        if let input = prompt.input, !input.isEmpty {
            ScrollView {
                Text(input)
                    .font(.ui(size: 12.5, design: .monospaced))
                    .foregroundStyle(Palette.text2)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 96)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
        }
        if let q = prompt.prompt { Text(q).font(.ui(size: 13)).foregroundStyle(Palette.muted) }
        FlowButtons(options: options) { o in
            store.answer(work.id, choose: o.key)
        }
        HStack(spacing: 8) {
            TextField("", text: $reply, prompt: Text("Or tell Claude what to do instead…").foregroundStyle(Palette.faint))
                .textFieldStyle(.plain)
                .font(.ui(size: 13))
                .padding(.horizontal, 10)
                .frame(height: 32)
                .surface(Palette.canvas, radius: 9, stroke: Palette.border)
                .onSubmit(sendReply)
            Button("Send", action: sendReply)
                .buttonStyle(LasagnaButton())
                .disabled(reply.trimmingCharacters(in: .whitespaces).isEmpty)
        }
    }

    @ViewBuilder private var question: some View {
        if prompt.multi == true {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(options, id: \.key) { o in
                    Button {
                        if ticked.contains(o.key) { ticked.remove(o.key) } else { ticked.insert(o.key) }
                    } label: {
                        OptionRow(option: o, mark: ticked.contains(o.key) ? "checkmark.square.fill" : "square")
                    }
                    .buttonStyle(.plain)
                }
            }
            Button("Submit") {
                store.answer(work.id, choose: options.map(\.key).filter(ticked.contains).joined(separator: ","))
            }
            .buttonStyle(LasagnaButton(kind: .primary))
            .keyboardShortcut(.defaultAction)
            .disabled(ticked.isEmpty)
        } else {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(options.enumerated()), id: \.element.key) { i, o in
                    Button { store.answer(work.id, choose: o.key) } label: {
                        OptionRow(option: o, mark: nil)
                    }
                    .buttonStyle(.plain)
                    .modifier(DefaultIf(on: i == 0))
                }
            }
            if prompt.other != nil {
                HStack(spacing: 8) {
                    TextField("", text: $other, prompt: Text("Something else…").foregroundStyle(Palette.faint))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 13))
                        .padding(.horizontal, 10)
                        .frame(height: 32)
                        .surface(Palette.canvas, radius: 9, stroke: Palette.border)
                        .onSubmit(sendOther)
                    Button("Send", action: sendOther)
                        .buttonStyle(LasagnaButton())
                        .disabled(other.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
    }

    private func sendReply() {
        let t = reply.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty else { return }
        store.answer(work.id, text: t)
        reply = ""
    }

    private func sendOther() {
        let t = other.replacingOccurrences(of: "\n", with: " ").trimmingCharacters(in: .whitespaces)
        guard !t.isEmpty else { return }
        store.answer(work.id, text: t)
        other = ""
    }
}

struct OptionLabel: View {
    let option: PromptOption

    var body: some View {
        OptionRow(option: option, mark: nil)
    }
}

/// A question's option: its number, label and description, as a row that
/// highlights on hover.
struct OptionRow: View {
    let option: PromptOption
    let mark: String?
    @State private var hovering = false

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            if let mark {
                Image(systemName: mark)
                    .font(.ui(size: 14))
                    .foregroundStyle(mark.hasSuffix("fill") ? Palette.primary : Palette.muted)
            } else {
                Text(option.key)
                    .font(.ui(size: 11, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.muted)
                    .frame(width: 20, height: 20)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(5)))
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(option.label).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                if let d = option.description, !d.isEmpty {
                    Text(d).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                }
            }
            Spacer()
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(hovering ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous).strokeBorder(Palette.border))
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }
}

/// A permission's options in one row: the first is the blue default, a
/// "No" is red, the rest are plain. Their number keys answer too.
struct FlowButtons: View {
    let options: [PromptOption]
    let choose: (PromptOption) -> Void

    static func kind(_ o: PromptOption, first: Bool) -> LasagnaButton.Kind {
        if first { return .primary }
        if o.label.lowercased().hasPrefix("no") { return .danger }
        return .secondary
    }

    /// The label on the button: Claude's own words, trimmed of the "tell
    /// Claude" tail a button can't do.
    static func short(_ label: String) -> String {
        if label.lowercased().hasPrefix("no,") || label.lowercased().hasPrefix("no ") { return "Decline" }
        if label == "Yes" { return "Allow once" }
        if label.lowercased().hasPrefix("yes, and don't ask again") { return "Always allow" + label.dropFirst("Yes, and don't ask again".count) }
        return label
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) { buttons(full: false) }
            VStack(spacing: 6) { buttons(full: true) }
        }
    }

    @ViewBuilder private func buttons(full: Bool) -> some View {
        ForEach(Array(options.enumerated()), id: \.element.key) { i, o in
            Button { choose(o) } label: {
                HStack(spacing: 6) {
                    Text(Self.short(o.label))
                    Text(o.key)
                        .font(.ui(size: 10, weight: .semibold, design: .rounded))
                        .opacity(0.6)
                }
            }
            .buttonStyle(LasagnaButton(kind: Self.kind(o, first: i == 0), full: full))
            .modifier(DefaultIf(on: i == 0))
            .help(o.label + " (press \(o.key))")
        }
    }
}

struct DefaultIf: ViewModifier {
    let on: Bool

    func body(content: Content) -> some View {
        if on {
            content.keyboardShortcut(.defaultAction)
        } else {
            content
        }
    }
}
