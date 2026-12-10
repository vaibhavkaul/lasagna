import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// ⌘N: a new work. Ticket keys in the summary are linked; without one, a
/// Jira space makes a ticket. Run on picks this Mac or a joined one.
struct NewWorkSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var summary = ""
    @State private var space = ""
    @State private var node = ""
    /// The build box chosen for its builds, by id; "" is this Mac.
    @State private var buildBox = ""
    @State private var images: [(name: String, data: Data)] = []
    @State private var busy = false
    @State private var error: String?
    /// The chosen machine's helpers, and whether this work uses them.
    @State private var helpers: Helpers?
    @State private var useHelpers = true
    /// Set by the snapshot test, in place of asking the daemon.
    var previewHelpers: Helpers?
    /// Plan mode: the agent starts with a plan. It follows what was last
    /// chosen for the repo the summary names, until switched here.
    @State private var planMode = false
    @State private var planTouched = false
    var planMemory = PlanModeMemory()
    /// Set by the snapshot test, in place of what was last chosen.
    var previewPlanMode: Bool?
    /// The teammate to pair with, by login; "" is no one.
    @State private var pair = ""
    /// Set by the snapshot test.
    var previewPair: String?
    @FocusState private var summaryFocused: Bool

    static let keyPattern = try! NSRegularExpression(pattern: #"\b[A-Z][A-Z0-9]+-[0-9]+\b"#)

    /// The ticket keys in a summary, as the daemon finds them.
    static func keys(_ s: String) -> [String] {
        let r = NSRange(s.startIndex..., in: s)
        var seen: [String] = []
        for m in keyPattern.matches(in: s, range: r) {
            if let range = Range(m.range, in: s), !seen.contains(String(s[range])) { seen.append(String(s[range])) }
        }
        return seen
    }

    var body: some View {
        let keys = Self.keys(summary)
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 8) {
                LasagnaMark()
                Text("New work").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            }
            VStack(alignment: .leading, spacing: 8) {
                TextField("", text: $summary, prompt: Text("What's the work? Ticket keys like B2B-123 are linked.").foregroundStyle(Palette.faint), axis: .vertical)
                    .lineLimit(3...8)
                    .lasagnaField()
                    .focused($summaryFocused)
                    .onKeyPress(characters: ["v"], phases: .down) { press in
                        guard press.modifiers.contains(.command), let img = Composer.pastedImage() else { return .ignored }
                        images.append(img)
                        return .handled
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
                    TextField("", text: $space, prompt: Text("Jira space for a new ticket (optional)").foregroundStyle(Palette.faint))
                        .lasagnaField()
                }
            }
            if !store.nodes.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Run on")
                    HStack(alignment: .top, spacing: 6) {
                        RoomChip(hint: store.roomHint(node: "")) {
                            Chip(title: "This Mac", symbol: "laptopcomputer", on: node.isEmpty) { node = "" }
                        }
                        ForEach(store.nodes) { n in
                            RoomChip(hint: n.connected ? store.roomHint(node: n.name) : RoomHint(nil)) {
                                Chip(title: n.connected ? n.name : "\(n.name) (offline)", symbol: "desktopcomputer",
                                     on: node == n.name) { node = n.name }
                                    .disabled(!n.connected)
                            }
                        }
                    }
                }
            }
            if node.isEmpty && !store.buildBoxes.isEmpty {
                BuildsRunOnPicker(boxes: store.buildBoxes, chosen: $buildBox)
            }
            if let h = helpers ?? previewHelpers, h.tool("brigade")?.installed == true {
                HelpersToggle(helpers: h, on: $useHelpers)
            }
            PlanModeToggle(on: Binding(get: { planMode }, set: { planMode = $0; planTouched = true }))
            if node.isEmpty && store.hasTakePeople {
                PairPicker(repo: planRepo, login: $pair)
            }
            HStack(spacing: 8) {
                Image(systemName: "photo.on.rectangle.angled").foregroundStyle(Palette.muted)
                Text(images.isEmpty ? "Paste or drop screenshots" : "\(images.count) image\(images.count == 1 ? "" : "s") attached")
                    .foregroundStyle(images.isEmpty ? Palette.muted : Palette.text2)
                if !images.isEmpty {
                    Button("Clear") { images = [] }.buttonStyle(.plain).foregroundStyle(Palette.primary)
                }
            }
            .font(.ui(size: 13))
            .frame(maxWidth: .infinity, minHeight: 52)
            .background(RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous)
                .strokeBorder(style: StrokeStyle(lineWidth: 1, dash: [4, 3])).foregroundStyle(Palette.input))
            .dropDestination(for: URL.self) { urls, _ in
                for u in urls {
                    if let d = try? Data(contentsOf: u) { images.append((u.lastPathComponent, d)) }
                }
                return true
            }
            if let error { Text(error).foregroundStyle(Palette.danger).font(.ui(size: 12)) }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
                Button(busy ? "Creating…" : "Create") { create() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy || summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
        .task { await store.refreshMachines() }
        .task(id: node) { await loadHelpers() }
        .onAppear {
            space = store.client.config.lastJiraSpace
            summaryFocused = true
            planMode = previewPlanMode ?? planMemory.on(for: planRepo)
            if let p = previewPair ?? store.newWorkPair { pair = p }
            store.newWorkPair = nil
        }
        .onChange(of: summary) {
            if !planTouched && previewPlanMode == nil { planMode = planMemory.on(for: planRepo) }
        }
    }

    /// Asks the chosen machine for its helpers; the toggle starts at its
    /// default.
    private func loadHelpers() async {
        guard previewHelpers == nil else {
            useHelpers = previewHelpers?.ready ?? false
            return
        }
        helpers = try? await store.client.helpers(node: node.isEmpty ? nil : node)
        useHelpers = helpers?.ready ?? false
    }

    /// The repo the summary names, whose Plan mode choice it follows.
    private var planRepo: String? { PlanModeMemory.repo(in: summary, repos: store.catalog.repos) }

    private func create() {
        planMemory.set(planMode, for: planRepo)
        busy = true
        error = nil
        let keysFound = !Self.keys(summary).isEmpty
        let box = node.isEmpty ? store.buildBoxes.first { $0.cloud?.id == buildBox } : nil
        Task {
            do {
                try await store.create(summary: summary.trimmingCharacters(in: .whitespacesAndNewlines),
                                       jiraSpace: keysFound ? "" : space.trimmingCharacters(in: .whitespaces),
                                       node: node.isEmpty ? nil : node,
                                       images: images.map { ($0.name, $0.data) },
                                       helpers: helpers?.tool("brigade")?.installed == true ? useHelpers : nil,
                                       buildBox: box?.cloud.map { BuildBox(provider: $0.provider, id: $0.id, name: box?.name) },
                                       planMode: planMode,
                                       pair: node.isEmpty && !pair.isEmpty ? pair : nil)
                dismiss()
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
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
                    Circle().fill(hint.color).frame(width: 5, height: 5)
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
