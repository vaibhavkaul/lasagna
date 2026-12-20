import AppKit
import SwiftUI

/// The Quick new work panel's content: a header, a large summary field,
/// a row of frosted pills (repo, machine, Plan mode, pair, Jira) and the
/// key hints. The glass behind it is AppKit's (QuickPanelController); this
/// view draws the tint, the bright edge and the top highlight over it.
struct QuickNewWorkView: View {
    @Environment(AppStore.self) private var store
    let model: QuickNewWork
    /// Told the content's height as it changes, so the panel can fit it.
    var onHeight: (CGFloat) -> Void = { _ in }
    @State private var editorHeight: CGFloat = QuickMetrics.lineHeight

    var body: some View {
        @Bindable var draft = model.draft
        VStack(alignment: .leading, spacing: 0) {
            header
                .padding(.horizontal, 20)
                .padding(.top, 14)
            QuickTextEditor(text: $draft.summary, height: $editorHeight, focusToken: model.focusToken,
                            onKey: { model.perform($0) }, onPasteImage: { model.pasteImage() })
                .frame(height: editorHeight)
                .overlay(alignment: .topLeading) {
                    if draft.summary.isEmpty {
                        Text(draft.everyday ? "What do you need? Or press Return to just start." : "What should the agent do?")
                            .font(.system(size: QuickMetrics.fontSize))
                            .foregroundStyle(Palette.faint)
                            .allowsHitTesting(false)
                    }
                }
                .padding(.horizontal, 20)
                .padding(.top, 10)
            if let e = draft.error {
                HStack(spacing: 6) {
                    Image(systemName: "exclamationmark.triangle.fill")
                    Text(e).fixedSize(horizontal: false, vertical: true)
                }
                .font(.ui(size: 12, weight: .medium))
                .foregroundStyle(Palette.danger)
                .padding(.horizontal, 20)
                .padding(.top, 8)
            }
            QuickPills(model: model)
                .padding(.horizontal, 16)
                .padding(.top, 14)
            Rectangle().fill(QuickGlass.hairline).frame(height: 1)
                .padding(.top, 14)
            footer
                .padding(.horizontal, 20)
                .frame(height: 34)
        }
        .frame(width: QuickMetrics.width, alignment: .leading)
        .background(QuickGlass.Chrome(radius: QuickMetrics.radius))
        .fixedSize(horizontal: false, vertical: true)
        .background(GeometryReader { g in
            Color.clear
                .onAppear { onHeight(g.size.height) }
                .onChange(of: g.size.height) { onHeight(g.size.height) }
        })
        .onChange(of: draft.pickedRepo) { draft.followPlanMemory(repos: model.repos) }
        .onChange(of: draft.summary) { draft.followPlanMemory(repos: model.repos) }
    }

    private var header: some View {
        HStack(spacing: 8) {
            LasagnaMark()
            Text("New work").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
            Spacer()
            Text(store.settings.newWorkHotKey.display).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.faint)
        }
    }

    private var footer: some View {
        HStack(spacing: 14) {
            ForEach(QuickKey.hints(everyday: model.draft.everyday), id: \.key) { h in
                HStack(spacing: 5) {
                    Text(h.key).font(.ui(size: 11, weight: .semibold)).foregroundStyle(Palette.muted)
                    Text(h.label).font(.ui(size: 11)).foregroundStyle(Palette.faint)
                }
            }
            Spacer()
            if model.draft.busy {
                ProgressView().controlSize(.mini)
                Text("Starting…").font(.ui(size: 11)).foregroundStyle(Palette.muted)
            }
        }
    }
}

enum QuickMetrics {
    static let width: CGFloat = 680
    static let radius: CGFloat = 22
    static let fontSize: CGFloat = 22
    static var lineHeight: CGFloat { ceil(NSFont.systemFont(ofSize: fontSize).boundingRectForFont.height) }
    /// The summary grows to this many lines, then scrolls.
    static let maxLines: CGFloat = 6
}

/// The panel's look over the system blur: a thin tint, a 1pt bright edge
/// and a soft highlight along the top.
enum QuickGlass {
    static var hairline: Color { Color(nsColor: .init(name: nil) { a in
        a.isDark ? NSColor.white.withAlphaComponent(0.08) : NSColor.black.withAlphaComponent(0.06)
    }) }

    struct Chrome: View {
        let radius: CGFloat
        @Environment(\.colorScheme) private var scheme

        var body: some View {
            let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
            let dark = scheme == .dark
            ZStack {
                shape.fill(dark ? Color.white.opacity(0.03) : Color.white.opacity(0.32))
                shape.fill(LinearGradient(colors: [Color.white.opacity(dark ? 0.10 : 0.45), .clear],
                                          startPoint: .top, endPoint: UnitPoint(x: 0.5, y: 0.35)))
                shape.strokeBorder(LinearGradient(colors: [Color.white.opacity(dark ? 0.28 : 0.9),
                                                           Color.white.opacity(dark ? 0.08 : 0.5)],
                                                  startPoint: .top, endPoint: .bottom), lineWidth: 1)
            }
        }
    }

    /// A frosted pill: a light fill and edge, or the primary colour when on.
    struct PillLook: ViewModifier {
        var on = false
        @Environment(\.colorScheme) private var scheme

        func body(content: Content) -> some View {
            let dark = scheme == .dark
            // Just short of a capsule: a stroke at exactly half the height
            // draws stray marks at its ends.
            let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
            content
                .font(.ui(size: 12.5, weight: .medium))
                .foregroundStyle(on ? Palette.text : Palette.text2)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 11)
                .frame(height: 28)
                .background(shape.fill(on ? Palette.primary.opacity(dark ? 0.28 : 0.18)
                                          : Color.white.opacity(dark ? 0.08 : 0.55)))
                .overlay(shape.strokeBorder(on ? Palette.primary.opacity(0.7)
                                               : (dark ? Color.white.opacity(0.14) : Color.black.opacity(0.08))))
                .contentShape(shape)
        }
    }
}

extension NSAppearance {
    var isDark: Bool { bestMatch(from: [.darkAqua, .aqua]) == .darkAqua }
}

extension View {
    func quickPill(on: Bool = false) -> some View { modifier(QuickGlass.PillLook(on: on)) }
}

/// The panel's pills: repo, machine, Plan mode, Pair with, Jira and the
/// pasted screenshots.
struct QuickPills: View {
    @Environment(AppStore.self) private var store
    let model: QuickNewWork
    @FocusState private var spaceFocused: Bool

    var body: some View {
        @Bindable var draft = model.draft
        let repos = model.repos
        let repo = draft.repo(in: repos)
        FlowLayout(spacing: 8, lineSpacing: 8) {
            let everyday = draft.everyday
            if store.use.show.repos && !everyday {
            Menu {
                Button { draft.pickedRepo = nil } label: {
                    check(draft.pickedRepo == nil, "Detect from the summary")
                }
                if !repos.isEmpty { Divider() }
                ForEach(repos, id: \.self) { r in
                    Button { draft.pickedRepo = r } label: { check(draft.pickedRepo == r, r) }
                }
            } label: {
                label("folder", repo ?? "No repo", chevron: true)
                    .quickPill(on: draft.pickedRepo != nil)
            }
            .quickMenu()
            .help("The repo: Plan mode and pairing follow it")
            }

            if !everyday || EverydayNewWork.picksMachine(store) {
            Menu {
                Button { draft.node = "" } label: { check(draft.node.isEmpty, machineLine("This Mac", node: "")) }
                ForEach(store.nodes) { n in
                    Button { draft.node = n.name } label: {
                        check(draft.node == n.name, n.connected ? machineLine(n.name, node: n.name) : "\(n.name) (offline)")
                    }
                    .disabled(!n.connected)
                }
            } label: {
                let hint = store.roomHint(node: draft.node)
                HStack(spacing: 6) {
                    Image(systemName: draft.node.isEmpty ? "laptopcomputer" : "desktopcomputer").font(.ui(size: 11))
                    Text(draft.node.isEmpty ? "This Mac" : draft.node)
                    if !hint.text.isEmpty {
                        StatusDot(color: hint.color, size: 5)
                        Text(hint.text).foregroundStyle(Palette.muted)
                    }
                    Image(systemName: "chevron.down").font(.ui(size: 8, weight: .bold)).foregroundStyle(Palette.muted)
                }
                .quickPill()
            }
            .quickMenu()
            }

            if !everyday {
            Button { draft.setPlanMode(!draft.planMode) } label: {
                label("list.bullet.clipboard", "Plan mode").quickPill(on: draft.planMode)
            }
            .buttonStyle(.plain)
            .help("The agent shows you a plan before writing any code")
            }

            if !everyday && draft.node.isEmpty && store.hasTakePeople {
                let people = store.pairPeople(repos: repo.map { [$0] } ?? [])
                let picked = people.first { $0.teammate.login == draft.pair }?.teammate
                Menu {
                    Button { draft.pair = "" } label: { check(draft.pair.isEmpty, "No one") }
                    ForEach(people, id: \.teammate.login) { p in
                        Button { draft.pair = p.teammate.login } label: {
                            check(draft.pair == p.teammate.login, p.hint.map { "\(Teammate.profile(p.teammate.display)) · \($0)" } ?? Teammate.profile(p.teammate.display))
                        }
                    }
                } label: {
                    label(TeammateSymbol.name, picked.map { "Pair with \(Teammate.profile($0.firstName))" } ?? "Pair with", chevron: true)
                        .quickPill(on: picked != nil)
                }
                .quickMenu()
            }

            if !everyday { jira }

            if !draft.images.isEmpty {
                HStack(spacing: 6) {
                    Image(systemName: "photo").font(.ui(size: 11))
                    Text(draft.images.count == 1 ? "1 screenshot" : "\(draft.images.count) screenshots")
                    Button { draft.images = [] } label: {
                        Image(systemName: "xmark").font(.ui(size: 9, weight: .bold))
                    }
                    .buttonStyle(.plain)
                    .help("Remove the screenshots")
                }
                .quickPill(on: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// Ticket keys in the summary are linked; without one, a Jira space
    /// makes a ticket.
    @ViewBuilder private var jira: some View {
        @Bindable var draft = model.draft
        let keys = draft.keys
        if !keys.isEmpty {
            ForEach(keys.prefix(2), id: \.self) { k in
                label("ticket", k).quickPill()
            }
        } else if model.editingSpace {
            HStack(spacing: 6) {
                Image(systemName: "ticket").font(.ui(size: 11))
                TextField("Jira space", text: $draft.space)
                    .textFieldStyle(.plain)
                    .frame(width: 90)
                    .focused($spaceFocused)
                    .onAppear { spaceFocused = true }
                    .onSubmit {
                        model.editingSpace = false
                        model.focusSummary()
                    }
            }
            .quickPill(on: true)
        } else {
            Button { model.editingSpace = true } label: {
                let space = draft.space.trimmingCharacters(in: .whitespaces)
                label("ticket", space.isEmpty ? "Jira ticket" : "New \(space) ticket").quickPill(on: !space.isEmpty)
            }
            .buttonStyle(.plain)
            .help("A Jira space makes a ticket for the work; ticket keys in the summary are linked instead")
        }
    }

    private func label(_ symbol: String, _ text: String, chevron: Bool = false) -> some View {
        HStack(spacing: 6) {
            Image(systemName: symbol).font(.ui(size: 11))
            Text(text).lineLimit(1)
            if chevron {
                Image(systemName: "chevron.down").font(.ui(size: 8, weight: .bold)).foregroundStyle(Palette.muted)
            }
        }
    }

    @ViewBuilder private func check(_ on: Bool, _ text: String) -> some View {
        if on { Label(text, systemImage: "checkmark") } else { Text(text) }
    }

    private func machineLine(_ name: String, node: String) -> String {
        let t = store.roomHint(node: node).text
        return t.isEmpty ? name : "\(name) · \(t)"
    }
}

extension View {
    /// A pill that opens a menu, drawn as its label.
    func quickMenu() -> some View {
        menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
    }
}

/// The note at the top right after a work starts from the panel: what
/// started, where, and Open. It never takes focus and fades on its own.
struct WorkStartedToastView: View {
    let toast: WorkStartedToast
    var open: () -> Void = {}

    var body: some View {
        HStack(alignment: .center, spacing: 12) {
            Image(systemName: toast.planning ? "list.bullet.clipboard.fill" : "checkmark.circle.fill")
                .font(.system(size: 20))
                .foregroundStyle(toast.planning ? Palette.primary : Palette.success)
            VStack(alignment: .leading, spacing: 2) {
                Text(toast.title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Text(toast.summary).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .lineLimit(1).truncationMode(.tail)
                Text(toast.detail).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(1)
            }
            Spacer(minLength: 0)
            Button(action: open) {
                Text("Open").quickPill()
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .frame(width: ToastMetrics.width, alignment: .leading)
        .background(QuickGlass.Chrome(radius: ToastMetrics.radius))
    }
}

enum ToastMetrics {
    static let width: CGFloat = 340
    static let radius: CGFloat = 16
    static let seconds: TimeInterval = 4
}

/// The summary field: a plain NSTextView, so ↩ starts, ⌥↩ is a new line,
/// esc closes and a pasted image attaches (QuickKey says which key does
/// what). It grows with its text up to a few lines.
struct QuickTextEditor: NSViewRepresentable {
    @Binding var text: String
    @Binding var height: CGFloat
    var focusToken: Int
    var onKey: (QuickKey) -> Bool
    var onPasteImage: () -> Bool

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeNSView(context: Context) -> NSScrollView {
        let tv = QuickTextView()
        tv.isRichText = false
        tv.importsGraphics = false
        tv.allowsUndo = true
        tv.drawsBackground = false
        tv.font = .systemFont(ofSize: QuickMetrics.fontSize)
        tv.textColor = NSColor(Palette.text)
        tv.insertionPointColor = NSColor(Palette.primary)
        tv.textContainerInset = .zero
        tv.textContainer?.lineFragmentPadding = 0
        tv.textContainer?.widthTracksTextView = true
        tv.isVerticallyResizable = true
        tv.isHorizontallyResizable = false
        tv.autoresizingMask = [.width]
        tv.isAutomaticQuoteSubstitutionEnabled = false
        tv.isAutomaticDashSubstitutionEnabled = false
        tv.isAutomaticTextReplacementEnabled = false
        tv.string = text
        tv.delegate = context.coordinator
        let sv = NSScrollView()
        sv.drawsBackground = false
        sv.borderType = .noBorder
        sv.hasVerticalScroller = true
        sv.autohidesScrollers = true
        sv.documentView = tv
        context.coordinator.textView = tv
        return sv
    }

    func updateNSView(_ sv: NSScrollView, context: Context) {
        let c = context.coordinator
        c.parent = self
        guard let tv = c.textView else { return }
        tv.onKey = onKey
        tv.onPasteImage = onPasteImage
        if tv.string != text { tv.string = text }
        tv.textColor = NSColor(Palette.text)
        if c.focusToken != focusToken {
            c.focusToken = focusToken
            DispatchQueue.main.async { tv.window?.makeFirstResponder(tv) }
        }
        DispatchQueue.main.async { c.fit() }
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var parent: QuickTextEditor
        weak var textView: QuickTextView?
        var focusToken = -1

        init(_ parent: QuickTextEditor) { self.parent = parent }

        func textDidChange(_ n: Notification) {
            guard let tv = textView else { return }
            if parent.text != tv.string { parent.text = tv.string }
            fit()
        }

        /// The field's height for its text: one line up to maxLines.
        func fit() {
            guard let tv = textView, let lm = tv.layoutManager, let tc = tv.textContainer else { return }
            lm.ensureLayout(for: tc)
            let line = QuickMetrics.lineHeight
            let used = ceil(lm.usedRect(for: tc).height)
            let h = min(max(used, line), line * QuickMetrics.maxLines)
            if abs(parent.height - h) > 0.5 { parent.height = h }
        }
    }
}

/// The summary's text view: the panel's keys first, then the usual
/// editing. Command keys are handled here too, since the panel can be key
/// while Lasagna is not the active app.
final class QuickTextView: NSTextView {
    var onKey: (QuickKey) -> Bool = { _ in false }
    var onPasteImage: () -> Bool = { false }

    override func keyDown(with event: NSEvent) {
        if !hasMarkedText(), let k = QuickKey.action(keyCode: event.keyCode, modifiers: event.modifierFlags) {
            if k == .newline {
                insertNewlineIgnoringFieldEditor(nil)
                return
            }
            if onKey(k) { return }
        }
        super.keyDown(with: event)
    }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard window?.firstResponder === self else { return super.performKeyEquivalent(with: event) }
        if let k = QuickKey.action(keyCode: event.keyCode, modifiers: event.modifierFlags), case .start = k {
            return onKey(k)
        }
        let m = event.modifierFlags.intersection([.command, .shift, .option, .control])
        switch (event.charactersIgnoringModifiers?.lowercased(), m) {
        case ("v", [.command]): paste(nil)
        case ("c", [.command]): copy(nil)
        case ("x", [.command]): cut(nil)
        case ("a", [.command]): selectAll(nil)
        case ("z", [.command]): undoManager?.undo()
        case ("z", [.command, .shift]): undoManager?.redo()
        default: return super.performKeyEquivalent(with: event)
        }
        return true
    }

    override func paste(_ sender: Any?) {
        if onPasteImage() { return }
        pasteAsPlainText(sender)
    }
}
