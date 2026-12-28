import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// ⌘N: a new work. One box says what's needed, or is left empty to just
/// start; files go into the box and ticket keys in it are linked. Run on
/// shows when another machine is there. Developer mode adds Plan
/// mode, a pair and helpers, and under More options the build box and a
/// Jira space for a new ticket. The Quick new work panel makes works
/// through the same NewWorkDraft.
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
    @FocusState private var focused: Bool
    @State private var more = false

    init(previewHelpers: Helpers? = nil, previewPlanMode: Bool? = nil, previewPair: String? = nil, previewNode: String? = nil) {
        self.previewNode = previewNode
        _draft = State(initialValue: NewWorkDraft())
        self.previewHelpers = previewHelpers
        self.previewPlanMode = previewPlanMode
        self.previewPair = previewPair
    }

    /// The ticket keys in a summary, as the daemon finds them.
    static func keys(_ s: String) -> [String] { NewWorkDraft.keys(s) }

    var body: some View {
        @Bindable var draft = draft
        let developer = !store.use.isEveryday
        let claudeOptions = developer && draft.hasClaudeControls
        let workshop = store.use.isWorkshop
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 8) {
                LasagnaMark().accessibilityHidden(true)
                Text(workshop ? "Add work" : "New work").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
            }
            TextField("Work description", text: $draft.summary,
                      prompt: Text("Describe the work, or leave it blank.").foregroundStyle(Palette.faint),
                      axis: .vertical)
                .lineLimit(5...10)
                .lasagnaField()
                .focused($focused)
                .onKeyPress(.return, phases: .down) { press in
                    if press.modifiers.contains(.shift) {
                        draft.summary += "\n"
                    } else {
                        create()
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
            if Self.picksMachine(store) { runOn }
            WorkAgentPicker(draft: draft)
            if store.cloudMachine(named: draft.node)?.isAsleep == true && draft.agentList == nil {
                Text("This machine will use its default agent when it wakes.")
                    .font(Theme.meta).foregroundStyle(Palette.muted)
            }
            if claudeOptions {
                if let h = draft.helpers ?? previewHelpers, h.tool("brigade")?.installed == true {
                    HelpersToggle(helpers: h, on: $draft.useHelpers)
                }
                if !workshop {
                    PlanModeToggle(on: $draft.planMode)
                    if draft.node.isEmpty && store.hasTakePeople {
                        PairPicker(login: $draft.pair)
                    }
                }
            }
            if workshop { WorkshopIntake(draft: draft) }
            DisclosureGroup("More options", isExpanded: $more) {
                VStack(alignment: .leading, spacing: 12) {
                    saveIn
                    if claudeOptions && draft.node.isEmpty && !store.buildBoxes.isEmpty {
                        BuildsRunOnPicker(boxes: store.buildBoxes, chosen: $draft.buildBox)
                    }
                    if claudeOptions && draft.keys.isEmpty {
                        TextField("Jira space for a new ticket", text: $draft.space,
                                  prompt: Text("Jira space for a new ticket (optional)").foregroundStyle(Palette.faint))
                            .lasagnaField()
                    }
                }
                .padding(.top, 8)
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.muted)
            if let error = draft.error { ErrorText(error) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button(draft.busy ? (store.wakingMachines.contains(draft.node) ? "Waking…" : "Starting…") : (workshop ? "Add and start" : "Start")) { create() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(!draft.canCreate)
            }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
        .task { await store.refreshMachines() }
        .task(id: draft.node) {
            if store.cloudMachine(named: draft.node)?.isAsleep != true {
                await draft.loadAgents(store.client)
            }
        }
        .task(id: draft.node) { if developer { await loadHelpers() } }
        .onAppear {
            draft.everyday = !developer
            draft.workshop = workshop
            if workshop, store.areas.list.contains(where: { $0.id == store.newWorkArea }) { draft.area = store.newWorkArea }
            if developer {
                draft.space = store.client.config.lastJiraSpace
                // A Jira space makes a ticket: it shows rather than hides.
                more = !draft.space.isEmpty
            }
            focused = true
            if let p = previewPlanMode { draft.planMode = p }
            if let p = previewPair { draft.pair = p }
            if let n = previewNode { draft.node = n }
        }
    }

    /// Run on shows when another machine is connected, or a cloud one is
    /// asleep and can be woken.
    static func picksMachine(_ store: AppStore) -> Bool {
        store.nodes.contains { $0.connected || store.cloudMachine(named: $0.name)?.isAsleep == true }
    }

    /// This Mac and the machines a work can run on, with their room.
    @ViewBuilder private var runOn: some View {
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
                        if n.connected || asleep {
                            RoomChip(hint: n.connected ? store.roomHint(node: n.name) : RoomHint(note: "asleep")) {
                                Chip(title: n.name, symbol: box != nil ? "cloud" : "desktopcomputer",
                                     on: draft.node == n.name) { draft.node = n.name }
                            }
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

    /// Attached files, ticket keys, and the kinds of work to start from.
    @ViewBuilder private var chips: some View {
        let kinds = store.use.kinds ?? []
        let keys = draft.keys
        if !draft.images.isEmpty || !keys.isEmpty {
            FlowLayout(spacing: 6, lineSpacing: 6) {
                ForEach(Array(draft.images.enumerated()), id: \.offset) { i, img in
                    HStack(spacing: 5) {
                        Image(systemName: "paperclip").font(.ui(size: 10))
                        Text(img.name).lineLimit(1).truncationMode(.middle).frame(maxWidth: 260)
                        Button { draft.images.remove(at: i) } label: {
                            Image(systemName: "xmark").font(.ui(size: 9, weight: .bold))
                                .frame(width: 22, height: 22)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Remove \(img.name)")
                        .help("Remove \(img.name)")
                    }
                    .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .padding(.leading, 8).padding(.trailing, 2).frame(height: 22)
                    .background(Palette.raised, in: Pill())
                    .help(img.name)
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

    /// Where works save: the folder chosen in Workspace settings.
    @ViewBuilder private var saveIn: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text("Save in").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
            if draft.node.isEmpty && !store.use.folder.isEmpty {
                Text((store.use.folder as NSString).abbreviatingWithTildeInPath)
                    .font(Theme.mono).foregroundStyle(Palette.text2).lineLimit(1).truncationMode(.middle)
                Text("Each work gets a folder here, named for it, the first time it saves something. Change it in Settings > Workspace.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            } else if !draft.node.isEmpty {
                Text("On \(draft.node), in its own Lasagna folder.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            } else {
                Text("In the Lasagna workspace on this Mac.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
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

    private func create() {
        guard draft.canCreate else { return }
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
        if asleep { parts.append("Asleep · wakes in \(CloudMachineFormat.wakeTime(box.provider)) when you start the work") }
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

/// Rename… on a doc: the user's name for it, which capture keeps. Empty
/// goes back to the doc's own name.
struct RenameLinkSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    let n: Int
    @State private var title = ""

    var body: some View {
        let link = store.work(workID)?.links?.first { $0.n == n }
        VStack(alignment: .leading, spacing: 14) {
            Text("Rename doc").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            TextField("", text: $title, prompt: Text("Its own name").foregroundStyle(Palette.faint)).lasagnaField()
            if let link { Text(link.url).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button("Rename") {
                    store.renameLink(workID, n: n, title: title.trimmingCharacters(in: .whitespaces))
                    dismiss()
                }
                .buttonStyle(LasagnaButton(kind: .primary))
                .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 440)
        .background(Palette.card)
        .onAppear { title = link?.title ?? "" }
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
            Toggle("Helpers", isOn: $on).toggleStyle(.switch).labelsHidden().controlSize(.small)
        }
        .padding(10)
        .surface(Palette.canvas, radius: 10)
    }
}

/// Add work in Software workshop: the area and priority it starts with,
/// and the two review choices, both off unless picked for this task.
struct WorkshopIntake: View {
    @Environment(AppStore.self) private var store
    @Bindable var draft: NewWorkDraft

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 16) {
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Area")
                    Picker("Area", selection: $draft.area) {
                        Text("Unsorted").tag("")
                        ForEach(store.areas.list) { a in Text(a.name).tag(a.id) }
                    }
                    .labelsHidden()
                    .fixedSize()
                }
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Priority")
                    HStack(spacing: 4) {
                        ForEach(Priority.allCases) { p in
                            let on = draft.priority == p
                            Button { draft.priority = on ? nil : p } label: {
                                Text(p.title)
                                    .font(.ui(size: 12.5, weight: on ? .semibold : .regular))
                                    .foregroundStyle(on ? p.color : Palette.muted)
                                    .frame(width: 58, height: 26)
                                    .background(on ? p.color.opacity(0.16) : Palette.canvas,
                                                in: RoundedRectangle(cornerRadius: 7))
                                    .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(on ? p.color.opacity(0.5) : Palette.border))
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }
                }
                Spacer(minLength: 0)
            }
            review
        }
    }

    private var review: some View {
        let profiles = store.teammates.filter(\.hasProfile)
        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text("Review").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Optional. Off by default.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            HStack(alignment: .top, spacing: 10) {
                Toggle("Let me review the plan", isOn: $draft.reviewPlan)
                    .toggleStyle(.switch).labelsHidden().controlSize(.small)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Let me review the plan").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    Text("Off: the agent plans and builds. On: the plan waits in Needs you until you say go.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("Check it against review profiles").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                if profiles.isEmpty {
                    Text("No review profiles yet. Build one from Review profiles in the sidebar.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    FlowLayout(spacing: 6, lineSpacing: 6) {
                        ForEach(profiles) { t in
                            let on = draft.reviewers.contains(t.login)
                            Button {
                                if on { draft.reviewers.remove(t.login) } else { draft.reviewers.insert(t.login) }
                            } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: on ? "checkmark.square.fill" : "square")
                                        .foregroundStyle(on ? Palette.primary : Palette.muted)
                                    Text(t.name ?? t.login)
                                }
                                .font(.ui(size: 12))
                                .foregroundStyle(Palette.text)
                                .padding(.horizontal, 9).frame(height: 26)
                                .background(on ? Palette.primary.opacity(0.12) : Palette.canvas, in: Capsule())
                                .overlay(Capsule().strokeBorder(on ? Palette.primary.opacity(0.5) : Palette.border))
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(on ? .isSelected : [])
                        }
                    }
                    Text("None are picked for you. Picked profiles give their take on the plan and the changes in the chat.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
    }
}
