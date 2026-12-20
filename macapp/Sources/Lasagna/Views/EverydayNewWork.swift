import AppKit
import SwiftUI

/// ⌘N in Everyday work (Your Lasagna): one box to say what's needed, or
/// to leave empty and just start. Files go into the box; kinds of work are
/// optional starters. No Plan mode, pairing, helpers, build box or Jira.
struct EverydayNewWork: View {
    @Environment(AppStore.self) private var store
    @Bindable var draft: NewWorkDraft
    let start: () -> Void
    let cancel: () -> Void
    @FocusState private var focused: Bool
    @State private var more = false

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 8) {
                LasagnaMark()
                Text("New work").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            }
            TextField("", text: $draft.summary,
                      prompt: Text("What do you need? Describe it, or leave it empty and just start.").foregroundStyle(Palette.faint),
                      axis: .vertical)
                .lineLimit(5...10)
                .lasagnaField()
                .focused($focused)
                .onKeyPress(.return, phases: .down) { press in
                    if press.modifiers.contains(.shift) {
                        draft.summary += "\n"
                    } else {
                        start()
                    }
                    return .handled
                }
                .onKeyPress(characters: ["v"], phases: .down) { press in
                    guard press.modifiers.contains(.command), let pasted = Attachments.pasted() else { return .ignored }
                    Task { draft.images += await Attachments.load(pasted) }
                    return .handled
                }
                .dropDestination(for: URL.self) { urls, _ in
                    let files = urls.filter(Attachments.accepts)
                    guard !files.isEmpty else { return false }
                    Task { draft.images += await Attachments.load(files) }
                    return true
                }
            chips
            if EverydayNewWork.picksMachine(store) {
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Run on")
                    FlowLayout(spacing: 6, lineSpacing: 6) {
                        Chip(title: "This Mac", symbol: "laptopcomputer", on: draft.node.isEmpty) { draft.node = "" }
                        ForEach(store.nodes.filter(\.connected)) { n in
                            Chip(title: n.name, symbol: store.cloudMachine(named: n.name) != nil ? "cloud" : "desktopcomputer",
                                 on: draft.node == n.name) { draft.node = n.name }
                        }
                    }
                }
            }
            DisclosureGroup("More options", isExpanded: $more) {
                saveIn.padding(.top, 8)
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.muted)
            if let error = draft.error { ErrorText(error) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel", action: cancel)
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button(draft.busy ? "Starting…" : "Start", action: start)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(!draft.canCreate)
            }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
        .onAppear { focused = true }
    }

    /// The machine choice shows only when another machine is connected.
    static func picksMachine(_ store: AppStore) -> Bool { store.nodes.contains { $0.connected } }

    /// Attached files, ticket keys, and the kinds of work to start from.
    @ViewBuilder private var chips: some View {
        let kinds = store.use.kinds ?? []
        let keys = draft.keys
        if !draft.images.isEmpty || !keys.isEmpty {
            FlowLayout(spacing: 6, lineSpacing: 6) {
                ForEach(Array(draft.images.enumerated()), id: \.offset) { i, img in
                    HStack(spacing: 5) {
                        Image(systemName: "paperclip").font(.ui(size: 10))
                        Text(img.name).lineLimit(1)
                        Button { draft.images.remove(at: i) } label: {
                            Image(systemName: "xmark").font(.ui(size: 9, weight: .bold))
                        }
                        .buttonStyle(.plain)
                        .help("Remove \(img.name)")
                    }
                    .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .padding(.horizontal, 8).frame(height: 22)
                    .background(Palette.raised, in: Pill())
                }
                ForEach(keys, id: \.self) { k in
                    Label(k, systemImage: "ticket")
                        .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                        .padding(.horizontal, 8).frame(height: 22)
                        .background(Palette.raised, in: Pill())
                }
            }
        }
        if !kinds.isEmpty {
            FlowLayout(spacing: 6, lineSpacing: 6) {
                ForEach(kinds, id: \.self) { k in
                    Chip(title: k.label, on: draft.summary.hasPrefix(k.prompt)) {
                        draft.summary = WorkKind.start(k, summary: draft.summary, kinds: kinds)
                        focused = true
                    }
                }
            }
        }
    }

    /// Where the work's folder goes: Your Lasagna's folder unless changed
    /// here, with the folder this work will get.
    @ViewBuilder private var saveIn: some View {
        if draft.node.isEmpty {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Save in").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    let root = draft.saveIn ?? store.use.folder
                    Text(((root as NSString).appendingPathComponent(UseInfo.folderName(draft.summary)) as NSString).abbreviatingWithTildeInPath)
                        .font(Theme.mono).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle)
                }
                Spacer()
                Button("Change…") { chooseFolder() }.buttonStyle(LasagnaButton())
            }
        } else {
            Text("Saved on \(draft.node), in its own Lasagna folder.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
        }
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.prompt = "Choose"
        panel.directoryURL = URL(fileURLWithPath: draft.saveIn ?? store.use.folder)
        if panel.runModal() == .OK, let url = panel.url { draft.saveIn = url.path }
    }
}
