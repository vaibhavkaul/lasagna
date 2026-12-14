import AppKit
import SwiftUI

/// What it takes to set up each CLI helpers use, as their docs give it.
enum HelperSetup {
    struct Step: Hashable {
        var label: String
        var command: String
    }

    struct Guide: Hashable {
        var what: String
        var steps: [Step]
        var docs: String
    }

    static func guide(_ name: String) -> Guide? {
        switch name {
        case "brigade":
            return Guide(what: "Runs a task on another model in its own CLI and hands back the reply.",
                         steps: [Step(label: "Install", command: "mise use -g github:sddamico/brigade@latest")],
                         docs: "https://github.com/sddamico/brigade")
        case "codex":
            return Guide(what: "OpenAI's CLI, for sol, astra and terra.",
                         steps: [Step(label: "Install", command: "brew install --cask codex"),
                                 Step(label: "Sign in", command: "codex login")],
                         docs: "https://github.com/openai/codex")
        case "agy":
            return Guide(what: "Google's Antigravity CLI, for neon, hydrogen and carbon.",
                         steps: [Step(label: "Install", command: "brew install --cask antigravity-cli"),
                                 Step(label: "Sign in", command: "agy login")],
                         docs: "https://antigravity.google/product/antigravity-cli")
        default:
            return nil
        }
    }

    /// The steps still to do: installing only while it isn't installed (or
    /// brigade is too old), signing in only once it is.
    static func todo(_ t: HelperTool) -> [Step] {
        guard let g = guide(t.name) else { return [] }
        if !t.installed || t.outdated == true { return g.steps.filter { $0.label == "Install" } }
        return g.steps.filter { $0.label != "Install" }
    }

    /// A tool's state in words.
    static func state(_ t: HelperTool) -> String {
        guard t.installed else { return "Not installed" }
        if t.outdated == true { return "Version \(t.version ?? "?") is too old: update it" }
        if t.name == "brigade" { return t.version.map { "Installed, \($0)" } ?? "Installed" }
        switch t.loggedIn {
        case true?: return "Signed in"
        case false?: return "Not signed in"
        case nil: return "Installed, sign-in not checked"
        }
    }

    /// Ready to use: brigade installed and new enough; a model CLI
    /// installed and known to be signed in.
    static func ok(_ t: HelperTool) -> Bool {
        guard t.installed, t.outdated != true else { return false }
        return t.name == "brigade" || t.loggedIn == true
    }

    /// Whether the row should warn (yellow): missing, old or logged out,
    /// as opposed to a login Lasagna can't check (grey).
    static func warn(_ t: HelperTool) -> Bool {
        !t.installed || t.outdated == true || t.loggedIn == false
    }
}

/// Settings > Models: the switch that lets Claude hand tasks to other
/// models, then a sidebar of providers (Claude, Codex, Antigravity, and any
/// other harness brigade offers) with the chosen one's setup and models,
/// the way System Settings lists its panes.
struct ModelsSettings: View {
    @Environment(AppStore.self) private var store
    /// Set by previews and the snapshot test; the tab then asks nothing.
    var preview: Helpers?
    /// The provider to show first in previews; the app remembers the
    /// person's own choice.
    var previewSelection: String?
    @State private var helpers: Helpers?
    @State private var error: String?
    @State private var busy = false
    @State private var brigadePhase: BrigadeUpdates.Phase = .idle
    /// The update's progress to show in previews and the snapshot test.
    var previewPhase: BrigadeUpdates.Phase?
    @AppStorage("modelsProvider") private var stored = ""

    var body: some View {
        VStack(spacing: 0) {
            if let h = helpers ?? preview {
                let groups = Providers.groups(h)
                let chosen = Providers.selection(stored: previewSelection ?? stored, groups: groups, h)
                masterSwitch(h)
                Divider()
                HStack(spacing: 0) {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 2) {
                            SidebarHeading(text: "Providers")
                            ForEach(groups) { g in
                                ProviderSidebarRow(title: g.title, dot: Providers.dot(g, h),
                                                   count: Providers.onCount(g, h.allowed), selected: g.id == chosen) {
                                    stored = g.id
                                }
                            }
                            SidebarHeading(text: "Engine").padding(.top, 10)
                            ProviderSidebarRow(title: "brigade", dot: Providers.brigadeDot(h),
                                               count: BrigadeUpdates.sidebar(h.tool("brigade")), selected: chosen == Providers.brigadeID) {
                                stored = Providers.brigadeID
                            }
                        }
                        .padding(10)
                    }
                    .frame(width: 230)
                    .background(Palette.pane)
                    Divider()
                    ScrollView {
                        Group {
                            if chosen == Providers.brigadeID {
                                BrigadeDetail(tool: h.tool("brigade"), check: { Task { await load(check: true) } },
                                              update: updateBrigade, phase: previewPhase ?? brigadePhase, preview: preview != nil)
                            } else if let g = groups.first(where: { $0.id == chosen }) {
                                ProviderDetail(group: g, helpers: h,
                                               enabled: h.enabled && h.tool("brigade")?.installed == true && !busy && preview == nil,
                                               allowed: { Self.allowed($0, h.allowed) },
                                               setAllowed: { name, on in save(enabled: h.enabled, allowed: Self.toggle(name, on, h)) },
                                               check: { Task { await load() } }, preview: preview != nil)
                            }
                        }
                        .padding(20)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            } else if error == nil {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            if let error { Text(error).foregroundStyle(Palette.danger).padding(12) }
        }
        .background(Color(nsColor: .windowBackgroundColor))
        .task { if preview == nil { await load() } }
    }

    /// The switch across the top: whether Claude may hand tasks on at all.
    private func masterSwitch(_ h: Helpers) -> some View {
        Toggle(isOn: Binding(get: { h.enabled }, set: { save(enabled: $0, allowed: h.allowed ?? []) })) {
            VStack(alignment: .leading, spacing: 3) {
                Text("Let Claude hand tasks to other models").fontWeight(.medium)
                Text("Claude stays in charge of each work, and can ask the models switched on below for a second opinion, a review or some research. You can still turn this off for one work when you create it.")
                    .font(Theme.meta).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .toggleStyle(.switch)
        .disabled(busy || preview != nil || h.tool("brigade")?.installed != true)
        .padding(.horizontal, 20)
        .padding(.vertical, 14)
    }

    /// Whether a helper is allowed: an empty list allows all.
    static func allowed(_ name: String, _ list: [String]?) -> Bool {
        let l = list ?? []
        return l.isEmpty || l.contains(name)
    }

    /// The allowed list after one helper is switched; all on is empty.
    static func toggle(_ name: String, _ on: Bool, _ h: Helpers) -> [String] {
        var set = Set((h.allowed ?? []).isEmpty ? h.roster.map(\.name) : h.allowed ?? [])
        if on { set.insert(name) } else { set.remove(name) }
        return set.count == h.roster.count ? [] : set.sorted()
    }

    /// Reads the helpers; check looks up brigade's newest release first.
    private func load(check: Bool = false) async {
        do {
            helpers = try await check ? store.client.checkBrigade() : store.client.helpers()
            if check, case .updated = brigadePhase { brigadePhase = .idle }
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    /// Runs brigade's update and shows the roster after it.
    private func updateBrigade() {
        brigadePhase = .updating
        Task {
            do {
                let r = try await store.client.updateBrigade()
                helpers = r.helpers
                if let e = r.error {
                    brigadePhase = .failed(error: e, output: r.output ?? "", command: r.command ?? "")
                } else if !r.ran {
                    brigadePhase = .idle
                } else {
                    brigadePhase = .updated(r.version ?? "")
                }
            } catch {
                brigadePhase = .failed(error: error.localizedDescription, output: "",
                                       command: helpers?.tool("brigade")?.latest?.command ?? "")
            }
        }
    }

    private func save(enabled: Bool, allowed: [String]) {
        busy = true
        Task {
            do { helpers = try await store.client.setHelpers(enabled: enabled, allowed: allowed) } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }
}

/// One CLI: whether it is ready, and the commands to install and log in.
struct ToolRow: View {
    let tool: HelperTool

    var body: some View {
        let guide = HelperSetup.guide(tool.name)
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Image(systemName: HelperSetup.ok(tool) ? "checkmark.circle.fill" : HelperSetup.warn(tool) ? "exclamationmark.circle" : "questionmark.circle")
                    .foregroundStyle(HelperSetup.ok(tool) ? Palette.success : HelperSetup.warn(tool) ? Palette.warning : Palette.faint)
                Text(tool.title).fontWeight(.semibold)
                Spacer()
                Text(HelperSetup.state(tool)).font(Theme.meta)
                    .foregroundStyle(HelperSetup.warn(tool) ? Palette.warning : Color.secondary)
            }
            if let guide {
                Text(guide.what).font(Theme.meta).foregroundStyle(.secondary)
                if !HelperSetup.ok(tool) {
                    ForEach(HelperSetup.todo(tool), id: \.self) { step in
                        HStack(spacing: 8) {
                            Text(step.label).font(Theme.meta).foregroundStyle(.secondary).frame(width: 44, alignment: .leading)
                            Text(step.command).font(Theme.mono).textSelection(.enabled).lineLimit(1)
                            Spacer()
                            Button("Copy") {
                                NSPasteboard.general.clearContents()
                                NSPasteboard.general.setString(step.command, forType: .string)
                            }
                            .controlSize(.small)
                        }
                    }
                    if let url = URL(string: guide.docs) {
                        SwiftUI.Link("Its docs", destination: url).font(Theme.meta)
                    }
                }
            }
        }
        .padding(.vertical, 2)
    }
}

/// The models Claude can hand tasks to, one row each: whether Claude may
/// use it, which model and where it runs, what it's good for, whether it
/// could take a task now, and its rough cost.
struct RosterTable: View {
    let roster: [HelperAgent]
    /// Show where each model runs under its name; off where the provider
    /// is already the context.
    var showProduct = true
    var enabled = true
    var allowed: (String) -> Bool = { _ in true }
    var setAllowed: (String, Bool) -> Void = { _, _ in }

    var body: some View {
        Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 10) {
            GridRow {
                ForEach(["Use", "Model", "Good for", "Status", "Cost"], id: \.self) {
                    Text($0).font(.ui(size: 11, weight: .semibold)).foregroundStyle(.secondary)
                }
            }
            ForEach(roster) { a in
                GridRow(alignment: .firstTextBaseline) {
                    Toggle("", isOn: Binding(get: { allowed(a.name) }, set: { setAllowed(a.name, $0) }))
                        .labelsHidden()
                        .toggleStyle(.switch)
                        .controlSize(.mini)
                        .disabled(!enabled)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(a.name).fontWeight(.medium)
                        Text((showProduct ? [a.product ?? HelperRunGroup.harness(a.harness), a.model] : [a.model]).compactMap { $0 }.joined(separator: " · "))
                            .font(.ui(size: 11)).foregroundStyle(.secondary).lineLimit(1)
                    }
                    Text(a.bestFor ?? a.description ?? "").foregroundStyle(.secondary).lineLimit(2)
                    HStack(spacing: 5) {
                        Circle().fill(HelperStatus.color(a)).frame(width: 6, height: 6)
                        Text(HelperStatus.label(a))
                    }
                    .foregroundStyle(.secondary)
                    .help(a.detail ?? "")
                    Text(HelperStatus.cost(a)).font(Theme.mono).foregroundStyle(.secondary)
                }
                .font(.ui(size: 12))
            }
        }
    }
}

/// A helper's status as the roster shows it: whether a run could start
/// now, or what stands in the way, with brigade's cost estimate.
enum HelperStatus {
    static func label(_ a: HelperAgent) -> String {
        switch a.status {
        case "ready"?: return a.detail.map { "Ready · \($0)" } ?? "Ready"
        case "busy"?: return "Busy"
        case "limited"?: return a.detail.map { "Limited · \($0)" } ?? "Limited"
        case "not_installed"?: return "Not installed"
        case "not_signed_in"?: return "Not signed in"
        default: return a.free ? "Ready" : ToolName.state(a.state)
        }
    }

    static func color(_ a: HelperAgent) -> Color {
        switch a.status ?? (a.free ? "ready" : "limited") {
        case "ready": return Palette.success
        case "busy", "limited", "not_signed_in": return Palette.warning
        default: return Palette.faint
        }
    }

    /// "$1.01/task", or a dash when brigade has no estimate.
    static func cost(_ a: HelperAgent) -> String {
        guard let c = a.costPerTask, c > 0 else { return "–" }
        return String(format: "$%.2f/task", c)
    }
}

/// One model Claude can call on: its name, where it runs and on which
/// model, what it's good at, whether it could take a task now and its
/// cost, and whether Claude may use it.
struct HelperRow: View {
    let agent: HelperAgent
    @Binding var allowed: Bool

    var body: some View {
        Toggle(isOn: $allowed) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(agent.name).fontWeight(.semibold)
                    Text([agent.product ?? HelperRunGroup.harness(agent.harness), agent.model].compactMap { $0 }.joined(separator: " · "))
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
                if let best = agent.bestFor ?? agent.description {
                    Text("Good for " + best).font(Theme.meta).foregroundStyle(.secondary)
                }
                HStack(spacing: 5) {
                    Circle().fill(HelperStatus.color(agent)).frame(width: 6, height: 6)
                    Text(HelperStatus.label(agent))
                    if HelperStatus.cost(agent) != "–" {
                        Text("· about " + HelperStatus.cost(agent)).foregroundStyle(.secondary)
                    }
                }
                .font(Theme.meta)
            }
        }
    }
}

/// The providers of Settings > Models: brigade's roster grouped by the
/// harness each model runs in. Claude, Codex and Antigravity always show
/// (a missing CLI's setup must be reachable); any other harness brigade
/// offers groups under its own product name, so new accounts need no code.
struct ProviderGroup: Identifiable, Hashable {
    var id: String
    var title: String
    /// The CLI to set up, as GET /helpers names it; nil when there is
    /// nothing to install (Claude, which Lasagna already needs, or a
    /// harness Lasagna doesn't know).
    var tool: String?
    var models: [HelperAgent]
}

enum Providers {
    static let brigadeID = "brigade"

    /// The providers Lasagna knows, in sidebar order.
    static let known: [(id: String, title: String, tool: String?)] = [
        ("claude", "Claude", nil),
        ("codex", "Codex (OpenAI)", "codex"),
        ("agy", "Antigravity (Google)", "agy"),
    ]

    static func groups(_ h: Helpers) -> [ProviderGroup] {
        var out = known.map { ProviderGroup(id: $0.id, title: $0.title, tool: $0.tool, models: []) }
        for a in h.roster {
            let key = (a.harness?.isEmpty == false ? a.harness! : (a.product ?? "other")).lowercased()
            if let i = out.firstIndex(where: { $0.id == key || ($0.id == "agy" && key == "antigravity") }) {
                out[i].models.append(a)
            } else {
                out.append(ProviderGroup(id: key, title: a.product ?? a.harness ?? "Other", tool: nil, models: [a]))
            }
        }
        return out
    }

    /// "2/3 on": the provider's models Claude may use, out of its models.
    static func onCount(_ g: ProviderGroup, _ allowed: [String]?) -> String? {
        guard !g.models.isEmpty else { return nil }
        let on = g.models.filter { ModelsSettings.allowed($0.name, allowed) }.count
        return "\(on)/\(g.models.count) on"
    }

    enum Dot { case ok, unknown, warn }

    /// Green when ready or signed in, grey when the sign-in can't be
    /// checked, yellow when missing, outdated or logged out.
    static func dot(_ g: ProviderGroup, _ h: Helpers) -> Dot {
        guard let name = g.tool else { return g.models.isEmpty && g.id != "claude" ? .unknown : .ok }
        guard let t = h.tool(name) else { return .warn }
        if HelperSetup.ok(t) { return .ok }
        return HelperSetup.warn(t) ? .warn : .unknown
    }

    static func brigadeDot(_ h: Helpers) -> Dot {
        guard let t = h.tool("brigade") else { return .warn }
        return HelperSetup.ok(t) ? .ok : .warn
    }

    /// The provider to show: the remembered one when it is still listed,
    /// else brigade when it needs attention, else the first provider with
    /// a problem, else Claude.
    static func selection(stored: String, groups: [ProviderGroup], _ h: Helpers) -> String {
        if stored == brigadeID || groups.contains(where: { $0.id == stored }) { return stored }
        if brigadeDot(h) == .warn { return brigadeID }
        return groups.first { dot($0, h) == .warn }?.id ?? "claude"
    }
}

extension Providers.Dot {
    var color: Color {
        switch self {
        case .ok: Palette.success
        case .unknown: Palette.faint
        case .warn: Palette.warning
        }
    }
}

/// A sidebar row: a status dot, the provider's name and how many of its
/// models are on (or brigade's version), highlighted when chosen.
struct ProviderSidebarRow: View {
    let title: String
    let dot: Providers.Dot
    let count: String?
    var selected = false
    var choose: () -> Void = {}
    @State private var hovering = false

    var body: some View {
        Button(action: choose) {
            HStack(spacing: 8) {
                Circle().fill(dot.color).frame(width: 7, height: 7)
                Text(title).lineLimit(1).foregroundStyle(Palette.label)
                Spacer(minLength: 4)
                if let count { Text(count).font(Theme.meta).foregroundStyle(.secondary) }
            }
            .padding(.horizontal, 10)
            .frame(height: 30)
            .background(selected ? Palette.accent.opacity(0.18) : hovering ? Palette.listHover : .clear,
                        in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
    }
}

/// A small heading in the sidebar: "Providers", "Engine".
struct SidebarHeading: View {
    let text: String

    var body: some View {
        Text(text).font(.ui(size: 11, weight: .semibold)).foregroundStyle(.secondary)
            .padding(.horizontal, 10).padding(.bottom, 2)
    }
}

/// The setup still to do for one CLI: its state, the commands left (with
/// copy buttons), its docs and a re-check.
struct SetupBox: View {
    let tool: HelperTool
    let check: () -> Void
    var preview = false

    var body: some View {
        let guide = HelperSetup.guide(tool.name)
        let steps = HelperSetup.todo(tool)
        if !HelperSetup.ok(tool) {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(steps, id: \.self) { step in
                    HStack(spacing: 8) {
                        Text(step.label).font(Theme.meta).foregroundStyle(.secondary).frame(width: 48, alignment: .leading)
                        Text(step.command).font(Theme.mono).textSelection(.enabled).lineLimit(1)
                        Spacer()
                        Button("Copy") {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(step.command, forType: .string)
                        }
                        .controlSize(.small)
                    }
                }
                HStack {
                    if let g = guide, let url = URL(string: g.docs) {
                        SwiftUI.Link("Its docs", destination: url).font(Theme.meta)
                    }
                    Spacer()
                    Button("Check again", action: check).controlSize(.small).disabled(preview)
                }
            }
            .padding(12)
            .surface(Palette.card, radius: 10)
        }
    }
}

/// The right side for one provider: what it is and whether it's set up,
/// the steps left, and its models with their switches.
struct ProviderDetail: View {
    let group: ProviderGroup
    let helpers: Helpers
    let enabled: Bool
    let allowed: (String) -> Bool
    let setAllowed: (String, Bool) -> Void
    let check: () -> Void
    var preview = false

    var body: some View {
        let tool = group.tool.flatMap { helpers.tool($0) }
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(group.title).font(.ui(size: 17, weight: .semibold))
                    Spacer()
                    Circle().fill(Providers.dot(group, helpers).color).frame(width: 7, height: 7)
                    Text(status(tool)).font(Theme.meta).foregroundStyle(.secondary)
                }
                Text(subtitle(tool)).font(Theme.meta).foregroundStyle(.secondary)
            }
            if let tool { SetupBox(tool: tool, check: check, preview: preview) }
            if helpers.tool("brigade")?.installed != true {
                Text("Install brigade (under Engine) to see this provider's models.").foregroundStyle(.secondary)
            } else if group.models.isEmpty {
                Text(helpers.error ?? "brigade offers no models here yet.").foregroundStyle(.secondary)
            } else {
                RosterTable(roster: group.models, showProduct: false, enabled: enabled, allowed: allowed, setAllowed: setAllowed)
                Text("Cost is brigade's rough estimate per task.").font(Theme.meta).foregroundStyle(.secondary)
            }
        }
    }

    private func status(_ tool: HelperTool?) -> String {
        if let tool { return HelperSetup.state(tool) }
        return group.id == "claude" ? "Ready" : "Through brigade"
    }

    private func subtitle(_ tool: HelperTool?) -> String {
        if let tool, let g = HelperSetup.guide(tool.name) {
            return [g.what, tool.version.map { "\(tool.title) \($0)" }].compactMap { $0 }.joined(separator: " · ")
        }
        if group.id == "claude" { return "Claude Code, which Lasagna already uses. Nothing to install." }
        return "Offered by brigade from your own roster."
    }
}

/// The right side for brigade, the engine that runs the other models:
/// its setup, and a newer release with what changed and an Update button.
struct BrigadeDetail: View {
    let tool: HelperTool?
    let check: () -> Void
    var update: () -> Void = {}
    var phase: BrigadeUpdates.Phase = .idle
    var preview = false

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text("brigade").font(.ui(size: 17, weight: .semibold))
                    Spacer()
                    if let tool {
                        Circle().fill(HelperSetup.ok(tool) ? Palette.success : Palette.warning).frame(width: 7, height: 7)
                        Text(HelperSetup.state(tool)).font(Theme.meta).foregroundStyle(.secondary)
                    }
                }
                Text(HelperSetup.guide("brigade")?.what ?? "").font(Theme.meta).foregroundStyle(.secondary)
            }
            if let tool {
                let state = BrigadeUpdates.state(tool, phase)
                SetupBox(tool: tool, check: check, preview: preview)
                switch state {
                case .none, .upToDate:
                    if HelperSetup.ok(tool) {
                        HStack {
                            if case let .upToDate(v) = state {
                                Text("Up to date (\(v))").foregroundStyle(Palette.faint)
                            } else {
                                Text("Ready.").foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button("Check again", action: check).controlSize(.small).disabled(preview)
                        }
                    }
                default:
                    BrigadeUpdateBox(state: state, check: check, update: update, preview: preview)
                }
            }
            Text("Cost is brigade's rough estimate per task.").font(Theme.meta).foregroundStyle(.secondary)
        }
    }
}

/// brigade's update, worked out from what the daemon says and what the
/// Update button is doing.
enum BrigadeUpdates {
    /// The Update button's progress.
    enum Phase: Hashable {
        case idle
        case updating
        case updated(String)
        case failed(error: String, output: String, command: String)
    }

    enum State: Hashable {
        /// No newer release known, or the version can't be read.
        case none
        case upToDate(String)
        /// A newer release: the Update button when auto, else the command
        /// to copy.
        case available(latest: String, installed: String, notes: [Note], auto: Bool, command: String)
        case updating(String)
        case updated(String)
        case failed(error: String, output: String, command: String)
    }

    struct Note: Hashable {
        var version: String
        var lines: [String]
    }

    /// The sidebar's note: the version, and the newer one when there is.
    static func sidebar(_ t: HelperTool?) -> String? {
        guard let t, let v = t.version else { return nil }
        if let l = t.latest, l.newer { return "\(v) → \(l.version)" }
        return v
    }

    static func state(_ t: HelperTool, _ phase: Phase) -> State {
        switch phase {
        case .updating: return .updating(t.latest?.version ?? "")
        case let .updated(v): return .updated(v)
        case let .failed(e, o, c): return .failed(error: e, output: o, command: c)
        case .idle: break
        }
        guard t.installed, let l = t.latest, let installed = t.version else { return .none }
        guard l.newer else { return .upToDate(l.version) }
        return .available(latest: l.version, installed: installed, notes: notes(l.notes ?? []), auto: l.auto, command: l.command)
    }

    /// Each release's notes as lines: list markers dropped, and brigade's
    /// own "Version x" line left out.
    static func notes(_ rs: [HelperReleaseNote]) -> [Note] {
        rs.map { r in
            let lines = r.body.split(whereSeparator: \.isNewline).map { line -> String in
                var l = line.trimmingCharacters(in: .whitespaces)
                for marker in ["- ", "* "] where l.hasPrefix(marker) { l.removeFirst(marker.count) }
                return l
            }
            return Note(version: r.version, lines: lines.filter { !$0.isEmpty && !$0.hasPrefix("Version ") })
        }
    }
}

/// A newer brigade: what's out, what changed, and Update; then its
/// progress, the new version, or what went wrong with the command to run.
struct BrigadeUpdateBox: View {
    let state: BrigadeUpdates.State
    let check: () -> Void
    let update: () -> Void
    var preview = false
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            switch state {
            case let .available(latest, installed, notes, auto, command):
                HStack(spacing: 8) {
                    Image(systemName: "arrow.up.circle.fill").foregroundStyle(Palette.accent)
                    Text("brigade \(latest) is out").fontWeight(.medium)
                    Text("· you have \(installed)").foregroundStyle(.secondary)
                    Spacer()
                    Button("Check again", action: check).controlSize(.small).disabled(preview)
                    if auto {
                        Button("Update", action: update).buttonStyle(LasagnaButton(kind: .primary)).disabled(preview)
                    }
                }
                if !notes.isEmpty {
                    DisclosureGroup(isExpanded: $open) {
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(notes, id: \.self) { n in
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(n.version).font(.ui(size: 11, weight: .semibold)).foregroundStyle(.secondary)
                                    ForEach(n.lines, id: \.self) { Text("• " + $0).font(Theme.meta) }
                                }
                            }
                        }
                        .padding(.top, 4)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    } label: {
                        Text("What's new").font(Theme.meta)
                    }
                }
                if !auto {
                    Text("Lasagna can't tell how this brigade was installed. To update it, run:").font(Theme.meta).foregroundStyle(.secondary)
                    CopyableCommand(command: command)
                }
            case let .updating(v):
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(v.isEmpty ? "Updating brigade" : "Updating brigade to \(v)")
                    Spacer()
                }
            case let .updated(v):
                HStack(spacing: 8) {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.success)
                    Text("Updated to \(v)").fontWeight(.medium)
                    Spacer()
                    Button("Check again", action: check).controlSize(.small).disabled(preview)
                }
                Text("The models below are brigade's new roster.").font(Theme.meta).foregroundStyle(.secondary)
            case let .failed(error, output, command):
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Palette.warning)
                    Text("Couldn't update brigade").fontWeight(.medium)
                    Spacer()
                    Button("Check again", action: check).controlSize(.small).disabled(preview)
                    Button("Try again", action: update).controlSize(.small).disabled(preview)
                }
                Text(error).font(Theme.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                if !output.isEmpty {
                    Text(output).font(Theme.mono).foregroundStyle(.secondary).textSelection(.enabled)
                        .lineLimit(12).padding(8).frame(maxWidth: .infinity, alignment: .leading)
                        .surface(Palette.pane, radius: 6)
                }
                if !command.isEmpty {
                    Text("Or run it yourself:").font(Theme.meta).foregroundStyle(.secondary)
                    CopyableCommand(command: command)
                }
            case .none, .upToDate:
                EmptyView()
            }
        }
        .padding(12)
        .surface(Palette.card, radius: 10)
    }
}

/// A command in mono with a Copy button.
private struct CopyableCommand: View {
    let command: String

    var body: some View {
        HStack(spacing: 8) {
            Text(command).font(Theme.mono).textSelection(.enabled).lineLimit(2)
            Spacer()
            Button("Copy") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(command, forType: .string)
            }
            .controlSize(.small)
        }
    }
}
