import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// ⌘N: a new work. Ticket keys in the summary are linked; without one, a
/// Jira space makes a ticket. Run on picks this Mac or a joined one. The
/// Quick new work panel makes works through the same NewWorkDraft.
struct NewWorkSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var draft: NewWorkDraft
    /// Set by the snapshot test, in place of asking the daemon.
    var previewHelpers: Helpers?
    /// Set by the snapshot test, in place of what was last chosen.
    var previewPlanMode: Bool?
    /// Set by the snapshot test.
    var previewPair: String?
    /// Set by the snapshot test: the Run on choice.
    var previewNode: String?
    @FocusState private var summaryFocused: Bool

    init(previewHelpers: Helpers? = nil, previewPlanMode: Bool? = nil, previewPair: String? = nil, previewNode: String? = nil,
         planMemory: PlanModeMemory = PlanModeMemory()) {
        self.previewNode = previewNode
        _draft = State(initialValue: NewWorkDraft(planMemory: planMemory))
        self.previewHelpers = previewHelpers
        self.previewPlanMode = previewPlanMode
        self.previewPair = previewPair
    }

    /// The ticket keys in a summary, as the daemon finds them.
    static func keys(_ s: String) -> [String] { NewWorkDraft.keys(s) }

    var body: some View {
        if store.use.isEveryday {
            EverydayNewWork(draft: draft, start: create, cancel: { dismiss() })
                .task { await store.refreshMachines() }
                .onAppear {
                    draft.everyday = true
                    if let n = previewNode { draft.node = n }
                }
        } else {
            developer
        }
    }

    /// The sheet as a developer has it.
    @ViewBuilder private var developer: some View {
        @Bindable var draft = draft
        let keys = draft.keys
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 8) {
                LasagnaMark()
                Text("New work").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            }
            VStack(alignment: .leading, spacing: 8) {
                TextField("", text: $draft.summary, prompt: Text("What's the work? Ticket keys like B2B-123 are linked.").foregroundStyle(Palette.faint), axis: .vertical)
                    .lineLimit(3...8)
                    .lasagnaField()
                    .focused($summaryFocused)
                    .onKeyPress(characters: ["v"], phases: .down) { press in
                        guard press.modifiers.contains(.command), let pasted = Attachments.pasted() else { return .ignored }
                        Task { draft.images += await Attachments.load(pasted) }
                        return .handled
                    }
                if let kinds = store.use.kinds, !kinds.isEmpty {
                    HStack(spacing: 6) {
                        ForEach(kinds, id: \.self) { k in
                            Chip(title: k.label, on: draft.summary.hasPrefix(k.prompt)) {
                                draft.summary = WorkKind.start(k, summary: draft.summary, kinds: kinds)
                                summaryFocused = true
                            }
                        }
                    }
                }
                if !keys.isEmpty {
                    HStack(spacing: 6) {
                        Text("Links").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        ForEach(keys, id: \.self) { k in
                            Label(k, systemImage: "ticket")
                                .font(.ui(size: 12, weight: .medium))
                                .foregroundStyle(Palette.text2)
                                .padding(.horizontal, 8).frame(height: 22)
                                .background(Palette.raised, in: Pill())
                        }
                    }
                } else {
                    TextField("", text: $draft.space, prompt: Text("Jira space for a new ticket (optional)").foregroundStyle(Palette.faint))
                        .lasagnaField()
                }
            }
            if !store.nodes.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Run on")
                    // Many machines scroll sideways rather than squeeze their names.
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(alignment: .top, spacing: 6) {
                            RoomChip(hint: store.roomHint(node: "")) {
                                Chip(title: "This Mac", symbol: "laptopcomputer", on: draft.node.isEmpty) { draft.node = "" }
                            }
                            ForEach(store.nodes) { n in
                                let box = store.cloudMachine(named: n.name)
                                let asleep = !n.connected && box?.isAsleep == true
                                RoomChip(hint: n.connected ? store.roomHint(node: n.name) : asleep ? RoomHint(note: "asleep") : RoomHint(nil)) {
                                    Chip(title: n.connected || asleep ? n.name : "\(n.name) (offline)", symbol: box != nil ? "cloud" : "desktopcomputer",
                                         on: draft.node == n.name) { draft.node = n.name }
                                        .disabled(!n.connected && !asleep)
                                }
                            }
                        }
                        .fixedSize()
                    }
                    if let box = store.cloudMachine(named: draft.node) {
                        CloudRunsOnLine(name: draft.node, box: box, asleep: !(store.nodes.first { $0.name == draft.node }?.connected ?? false))
                    }
                }
            }
            if draft.node.isEmpty && !store.buildBoxes.isEmpty {
                BuildsRunOnPicker(boxes: store.buildBoxes, chosen: $draft.buildBox)
            }
            if let h = draft.helpers ?? previewHelpers, h.tool("brigade")?.installed == true {
                HelpersToggle(helpers: h, on: $draft.useHelpers)
            }
            PlanModeToggle(on: Binding(get: { draft.planMode }, set: { draft.setPlanMode($0) }))
            if draft.node.isEmpty && store.hasTakePeople {
                PairPicker(repo: planRepo, login: $draft.pair)
            }
            HStack(spacing: 8) {
                Image(systemName: "photo.on.rectangle.angled").foregroundStyle(Palette.muted)
                Text(draft.images.isEmpty ? "Paste or drop screenshots" : "\(draft.images.count) image\(draft.images.count == 1 ? "" : "s") attached")
                    .foregroundStyle(draft.images.isEmpty ? Palette.muted : Palette.text2)
                if !draft.images.isEmpty {
                    Button("Clear") { draft.images = [] }.buttonStyle(.plain).foregroundStyle(Palette.primary)
                }
            }
            .font(.ui(size: 13))
            .frame(maxWidth: .infinity, minHeight: 52)
            .background(RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous)
                .strokeBorder(style: StrokeStyle(lineWidth: 1, dash: [4, 3])).foregroundStyle(Palette.input))
            .dropDestination(for: URL.self) { urls, _ in
                let files = urls.filter(Attachments.accepts)
                guard !files.isEmpty else { return false }
                Task { draft.images += await Attachments.load(files) }
                return true
            }
            if let error = draft.error { ErrorText(error) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button(draft.busy ? (store.wakingMachines.contains(draft.node) ? "Waking…" : "Creating…") : "Create") { create() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(!draft.canCreate)
            }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
        .task { await store.refreshMachines() }
        .task(id: draft.node) { await loadHelpers() }
        .onAppear {
            draft.space = store.client.config.lastJiraSpace
            summaryFocused = true
            if let p = previewPlanMode { draft.presetPlanMode(p) } else { draft.followPlanMemory(repos: store.catalog.repos) }
            if let p = previewPair { draft.pair = p }
            if let n = previewNode { draft.node = n }
        }
        .onChange(of: draft.summary) {
            if previewPlanMode == nil { draft.followPlanMemory(repos: store.catalog.repos) }
        }
    }

    /// Asks the chosen machine for its helpers; the toggle starts at its
    /// default.
    private func loadHelpers() async {
        guard previewHelpers == nil else {
            draft.useHelpers = previewHelpers?.ready ?? false
            return
        }
        await draft.loadHelpers(store.client)
    }

    /// The repo the summary names, whose Plan mode choice it follows.
    private var planRepo: String? { draft.repo(in: store.catalog.repos) }

    private func create() {
        let node = draft.node
        let waking = store.cloudMachine(named: node)?.isAsleep == true && !(store.nodes.first { $0.name == node }?.connected ?? true)
        if waking { store.wakingMachines.insert(node) }
        Task {
            let made = await draft.create(in: store)
            if waking { store.wakingMachines.remove(node) }
            if made != nil { dismiss() }
        }
    }
}

/// Under Run on, for a cloud Lasagna machine: its provider, that it's
/// asleep and how long waking takes, and what it costs while awake.
struct CloudRunsOnLine: View {
    let name: String
    let box: CloudBox
    let asleep: Bool

    var body: some View {
        HStack(spacing: 6) {
            ProviderChip(provider: box.provider)
            Text(text).lineLimit(2).fixedSize(horizontal: false, vertical: true)
        }
        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
    }

    private var text: String {
        var parts: [String] = []
        if asleep { parts.append("asleep · wakes in \(CloudMachineFormat.wakeTime(box.provider)) when you Create") }
        if box.provider != "ssh" { parts.append(CloudMachineFormat.perHourAwake(box.pricePerHour)) }
        return parts.isEmpty ? name : parts.joined(separator: " · ")
    }
}

struct AddLinkSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var url = ""
    @State private var title = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Add a link").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            TextField("", text: $url, prompt: Text("https://…").foregroundStyle(Palette.faint)).lasagnaField()
            TextField("", text: $title, prompt: Text("Title (optional)").foregroundStyle(Palette.faint)).lasagnaField()
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button("Add") {
                    store.addLink(workID, url: url.trimmingCharacters(in: .whitespaces), title: title)
                    dismiss()
                }
                .buttonStyle(LasagnaButton(kind: .primary))
                .keyboardShortcut(.defaultAction)
                .disabled(URL(string: url.trimmingCharacters(in: .whitespaces))?.scheme == nil)
            }
        }
        .padding(22)
        .frame(width: 440)
        .background(Palette.card)
    }
}

/// A choice in a row of choices: "This Mac", "mini".
struct Chip: View {
    let title: String
    var symbol: String?
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                if let symbol { Image(systemName: symbol).font(.ui(size: 11)) }
                Text(title)
            }
            .font(.ui(size: 13, weight: .medium))
            .foregroundStyle(on ? Palette.text : Palette.muted)
            .padding(.horizontal, 12)
            .frame(height: 30)
            .background(on ? Palette.raised : .clear, in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous).strokeBorder(on ? Palette.input : Palette.border))
        }
        .buttonStyle(.plain)
    }
}

extension View {
    /// A text field in the app's style: plain, padded, on a hairline card.
    func lasagnaField() -> some View {
        textFieldStyle(.plain)
            .font(.ui(size: 14))
            .foregroundStyle(Palette.text)
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .surface(Palette.canvas, radius: 10, stroke: Palette.input)
    }
}

/// A Run on choice with its room under it ("room for 3"). A machine with
/// no room is dimmed but can still be picked.
struct RoomChip<Content: View>: View {
    let hint: RoomHint
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(spacing: 4) {
            content().opacity(hint.full ? 0.55 : 1)
            if !hint.text.isEmpty {
                HStack(spacing: 4) {
                    StatusDot(color: hint.color, size: 5)
                    Text(hint.text)
                }
                .font(.ui(size: 11))
                .foregroundStyle(Palette.muted)
            }
        }
    }
}

/// New work's Plan mode switch: the agent shows a plan before any code.
struct PlanModeToggle: View {
    @Binding var on: Bool

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "list.bullet.clipboard").foregroundStyle(Palette.primary).padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                Text("Plan mode").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                Text("The agent starts in plan mode and shows you a plan before writing any code.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer()
            Toggle("Plan mode", isOn: $on).toggleStyle(.switch).labelsHidden().controlSize(.small)
        }
        .padding(10)
        .surface(Palette.canvas, radius: 10)
    }
}

/// New work's helpers switch: other models the work's agent may hand tasks
/// to through brigade, named.
struct HelpersToggle: View {
    let helpers: Helpers
    @Binding var on: Bool

    var body: some View {
        let names = helpers.roster.map(\.name).filter { ModelsSettings.allowed($0, helpers.allowed) }
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "sparkles").foregroundStyle(Palette.primary).padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                Text("Helpers").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                Text(names.isEmpty ? "Other models through brigade" : "Claude can hand tasks to " + names.joined(separator: ", "))
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
            }
            Spacer()
            Toggle("", isOn: $on).toggleStyle(.switch).labelsHidden().controlSize(.small)
        }
        .padding(10)
        .surface(Palette.canvas, radius: 10)
    }
}
