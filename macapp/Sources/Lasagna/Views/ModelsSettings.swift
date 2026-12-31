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

/// The Helper Models section of Agents settings, including provider and brigade setup.
struct ModelsSettings: View {
    @Environment(AppStore.self) private var store
    /// Set by previews and the snapshot test to render without the daemon.
    var preview: Helpers?
    /// The provider to show first in previews; the app remembers the
    /// person's own choice.
    var previewSelection: String?
    /// The update's progress to show in previews and the snapshot test.
    var previewPhase: BrigadeUpdates.Phase?
    @AppStorage("modelsProvider") private var stored = ""

    var body: some View {
        let status = store.agentSettings
        let h = preview ?? status.helpers
        let busy = preview == nil && status.helpersBusy
        let error = preview == nil ? status.helperError : nil
        let groups = Providers.groups(h)
        let chosen = Providers.selection(stored: previewSelection ?? stored, groups: groups, h)
        Section {
            if let h { masterSwitch(h, busy: busy) }
            Picker("Provider or engine", selection: Binding(get: { chosen }, set: { stored = $0 })) {
                ForEach(groups) { group in
                    Text(optionTitle(group.title, detail: Providers.onCount(group, h?.allowed))).tag(group.id)
                }
                Divider()
                Text(optionTitle("Brigade", detail: BrigadeUpdates.versionSummary(h?.tool("brigade"))))
                    .tag(Providers.brigadeID)
            }
            .pickerStyle(.menu)
            .disabled(preview != nil)
            Group {
                if let h {
                    if chosen == Providers.brigadeID {
                        BrigadeDetail(tool: h.tool("brigade"), check: { refresh(checkBrigade: true) },
                                      update: { Task { await status.updateBrigade(store.client) } },
                                      install: {
                                          stored = Providers.brigadeID
                                          Task { await status.installBrigade(store.client) }
                                      },
                                      phase: previewPhase ?? status.brigadePhase, preview: preview != nil, busy: busy)
                    } else if let group = groups.first(where: { $0.id == chosen }) {
                        ProviderDetail(group: group, helpers: h,
                                       enabled: h.enabled && h.tool("brigade")?.installed == true && !busy && preview == nil,
                                       allowed: { Self.allowed($0, h.allowed) },
                                       setAllowed: { name, on in save(enabled: h.enabled, allowed: Self.toggle(name, on, h)) },
                                       check: { refresh() }, preview: preview != nil, busy: busy)
                    }
                } else {
                    let title = chosen == Providers.brigadeID ? "Brigade" : groups.first { $0.id == chosen }?.title ?? ""
                    VStack(alignment: .leading, spacing: 4) {
                        FlowLayout(spacing: 8, lineSpacing: 4) {
                            Text(title).font(.ui(size: 17, weight: .semibold))
                            Text(error == nil || busy ? "Checking…" : "Unable to check")
                                .font(Theme.meta).foregroundStyle(.secondary)
                        }
                        if chosen == Providers.brigadeID, let guide = HelperSetup.guide("brigade") {
                            Text(guide.what).font(Theme.meta).foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, 8)
            if let error {
                ErrorText(error)
                Button("Check again") { refresh() }.disabled(busy)
            }
        } header: {
            HStack(spacing: 12) {
                Text("Helper Models")
                if busy { ProgressView().controlSize(.small) }
            }
        }
    }

    private func refresh(checkBrigade: Bool = false) {
        Task { await store.agentSettings.refreshHelpers(store.client, checkBrigade: checkBrigade) }
    }

    private func optionTitle(_ title: String, detail: String?) -> String {
        guard let detail else { return title }
        return "\(title) · \(detail)"
    }

    private func masterSwitch(_ h: Helpers, busy: Bool) -> some View {
        Toggle(isOn: Binding(get: { h.enabled }, set: { save(enabled: $0, allowed: h.allowed ?? []) })) {
            VStack(alignment: .leading, spacing: 3) {
                Text("Allow Claude to use helper models")
                Text("Choose which models Claude can ask for help through Brigade. You can turn this off for individual tasks in New Task.")
                    .font(Theme.meta).foregroundStyle(.secondary)
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .toggleStyle(.switch)
        .disabled(busy || preview != nil || h.tool("brigade")?.installed != true)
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

    private func save(enabled: Bool, allowed: [String]) {
        Task { await store.agentSettings.saveHelpers(enabled: enabled, allowed: allowed, client: store.client) }
    }
}

/// The chosen provider's models, with permission, availability and cost per task.
private struct RosterRows: View {
    let roster: [HelperAgent]
    let enabled: Bool
    let allowed: (String) -> Bool
    let setAllowed: (String, Bool) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(roster) { model in
                if model.id != roster.first?.id { Divider() }
                VStack(alignment: .leading, spacing: 5) {
                    HStack(alignment: .top, spacing: 12) {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(model.name).fontWeight(.medium)
                            if let name = model.model, name != model.name {
                                Text(name).foregroundStyle(.secondary)
                            }
                            if let description = model.bestFor ?? model.description {
                                Text(description).foregroundStyle(.secondary)
                            }
                        }
                        .fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                        Toggle("Allow \(model.name)", isOn: Binding(get: { allowed(model.name) },
                                                                  set: { setAllowed(model.name, $0) }))
                            .labelsHidden()
                            .toggleStyle(.switch)
                            .controlSize(.mini)
                            .disabled(!enabled)
                    }
                    FlowLayout(spacing: 12, lineSpacing: 4) {
                        HStack(spacing: 5) {
                            StatusDot(color: HelperStatus.color(model), size: 6).accessibilityHidden(true)
                            Text(HelperStatus.label(model)).fixedSize(horizontal: false, vertical: true)
                        }
                        .help(model.detail ?? "")
                        if let cost = model.costPerTask, cost > 0 {
                            Text(HelperStatus.cost(model)).font(Theme.mono)
                        }
                    }
                    .foregroundStyle(.secondary)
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

/// The providers of Settings > Agents > Helper Models: brigade's roster grouped by the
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

    /// The providers Lasagna knows, in picker order.
    static let known: [(id: String, title: String, tool: String?)] = [
        ("claude", "Claude", nil),
        ("codex", "Codex (OpenAI)", "codex"),
        ("agy", "Antigravity (Google)", "agy"),
    ]

    static func groups(_ h: Helpers?) -> [ProviderGroup] {
        var out = known.map { ProviderGroup(id: $0.id, title: $0.title, tool: $0.tool, models: []) }
        for a in h?.roster ?? [] {
            let key = (a.harness.nonEmpty ?? a.product ?? "other").lowercased()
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
    static func selection(stored: String, groups: [ProviderGroup], _ h: Helpers?) -> String {
        if stored == brigadeID || groups.contains(where: { $0.id == stored }) { return stored }
        guard let h else { return brigadeID }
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

/// The setup still to do for one CLI: its state, the commands left (with
/// copy buttons), its docs and a re-check.
struct SetupBox: View {
    let tool: HelperTool
    let check: () -> Void
    var preview = false
    var busy = false

    var body: some View {
        let guide = HelperSetup.guide(tool.name)
        let steps = HelperSetup.todo(tool)
        if !HelperSetup.ok(tool) {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(steps, id: \.self) { step in
                    CopyableCommand(command: step.command, label: step.label)
                }
                HStack {
                    if let g = guide, let url = URL(string: g.docs) {
                        SwiftUI.Link("Documentation", destination: url).font(Theme.meta)
                    }
                    Spacer()
                    Button("Check again", action: check).controlSize(.small).disabled(preview || busy)
                }
            }
            .padding(12)
            .surface(Palette.card, radius: 10)
        }
    }
}

/// One provider's status, setup, and model switches.
struct ProviderDetail: View {
    let group: ProviderGroup
    let helpers: Helpers
    let enabled: Bool
    let allowed: (String) -> Bool
    let setAllowed: (String, Bool) -> Void
    let check: () -> Void
    var preview = false
    var busy = false

    var body: some View {
        let tool = group.tool.flatMap { helpers.tool($0) }
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                FlowLayout(spacing: 8, lineSpacing: 4) {
                    Text(group.title).font(.ui(size: 17, weight: .semibold))
                    HStack(spacing: 5) {
                        StatusDot(color: Providers.dot(group, helpers).color).accessibilityHidden(true)
                        Text(status(tool)).font(Theme.meta).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Text(subtitle(tool)).font(Theme.meta).foregroundStyle(.secondary)
            }
            if let tool { SetupBox(tool: tool, check: check, preview: preview, busy: busy) }
            if helpers.tool("brigade")?.installed != true {
                Text("Choose Brigade in the menu for installation instructions.").foregroundStyle(.secondary)
            } else if group.models.isEmpty {
                if helpers.error == nil {
                    Text("Brigade offers no models here yet.").foregroundStyle(.secondary)
                }
            } else {
                RosterRows(roster: group.models, enabled: enabled, allowed: allowed, setAllowed: setAllowed)
                Text("Cost is Brigade's rough estimate per task.").font(Theme.meta).foregroundStyle(.secondary)
            }
        }
        .buttonStyle(.borderless)
    }

    private func status(_ tool: HelperTool?) -> String {
        if let tool { return HelperSetup.state(tool) }
        return group.id == "claude" ? "Ready" : "Through Brigade"
    }

    private func subtitle(_ tool: HelperTool?) -> String {
        if let tool, let g = HelperSetup.guide(tool.name) {
            return [g.what, tool.version.map { "\(tool.title) \($0)" }].compactMap { $0 }.joined(separator: " · ")
        }
        if group.id == "claude" { return "Claude Code, which Lasagna already uses. Nothing to install." }
        return "Offered by Brigade from your own roster."
    }
}

/// Setup for brigade, the engine that runs the other models,
/// its setup, and a newer release with what changed and an Update button.
struct BrigadeDetail: View {
    let tool: HelperTool?
    let check: () -> Void
    var update: () -> Void = {}
    var install: () -> Void = {}
    var phase: BrigadeUpdates.Phase = .idle
    var preview = false
    var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                FlowLayout(spacing: 8, lineSpacing: 4) {
                    Text("Brigade").font(.ui(size: 17, weight: .semibold))
                    if let tool {
                        HStack(spacing: 5) {
                            StatusDot(color: HelperSetup.ok(tool) ? Palette.success : Palette.warning).accessibilityHidden(true)
                            Text(HelperSetup.state(tool)).font(Theme.meta).foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
                Text(HelperSetup.guide("brigade")?.what ?? "").font(Theme.meta).foregroundStyle(.secondary)
            }
            if let tool {
                let state = BrigadeUpdates.state(tool, phase)
                if !tool.installed {
                    FlowLayout(spacing: 8, lineSpacing: 6) {
                        if case .installing = phase {
                            ProgressView().controlSize(.small)
                            Text("Installing…").foregroundStyle(.secondary)
                        } else {
                            Button("Install Brigade", action: install)
                                .buttonStyle(LasagnaButton(kind: .primary))
                                .disabled(preview || busy)
                        }
                        Button("Check again", action: check).disabled(preview || busy)
                        if let docs = HelperSetup.guide("brigade")?.docs, let url = URL(string: docs) { SwiftUI.Link("Documentation", destination: url) }
                    }
                    Text("Uses mise if available, otherwise downloads from GitHub.").font(Theme.meta).foregroundStyle(.secondary)
                } else {
                    SetupBox(tool: tool, check: check, preview: preview, busy: busy)
                }
                switch state {
                case .none, .upToDate:
                    if HelperSetup.ok(tool) {
                        FlowLayout(spacing: 10, lineSpacing: 6) {
                            if case let .upToDate(v) = state {
                                Text("Up to date (\(v))").foregroundStyle(Palette.faint)
                            } else {
                                Text("Ready.").foregroundStyle(.secondary)
                            }
                            Button("Check again", action: check).controlSize(.small).disabled(preview || busy)
                        }
                    }
                case .installing:
                    EmptyView()
                default:
                    BrigadeUpdateBox(state: state, check: check, update: update, preview: preview, busy: busy)
                }
            }
        }
        .buttonStyle(.borderless)
    }
}

/// brigade's update, worked out from what the daemon says and what the
/// Update button is doing.
enum BrigadeUpdates {
    /// The Update button's progress.
    enum Phase: Hashable {
        case idle
        case installing
        case installed(String)
        case installFailed(error: String, output: String)
        case updating
        case updated(String)
        case failed(error: String, output: String, command: String)
    }

    enum State: Hashable {
        /// No newer release known, or the version can't be read.
        case none
        case installing
        case installed(String)
        case installFailed(error: String, output: String)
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

    /// The installed version and the latest version if an update is available.
    static func versionSummary(_ t: HelperTool?) -> String? {
        guard let t, let v = t.version else { return nil }
        if let l = t.latest, l.newer { return "\(v) → \(l.version)" }
        return v
    }

    static func state(_ t: HelperTool, _ phase: Phase) -> State {
        switch phase {
        case .installing: return .installing
        case let .installed(v): return .installed(v)
        case let .installFailed(e, o): return .installFailed(error: e, output: o)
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
    var busy = false
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            switch state {
            case .installing:
                EmptyView()
            case .installed(let version):
                Label(version.isEmpty ? "Brigade installed" : "Brigade \(version) installed", systemImage: "checkmark.circle.fill")
                    .foregroundStyle(Palette.success)
            case .installFailed(let error, let output):
                VStack(alignment: .leading, spacing: 6) {
                    Label("Couldn't install Brigade", systemImage: "exclamationmark.triangle.fill")
                        .foregroundStyle(Palette.warning)
                    Text(error).font(Theme.meta).foregroundStyle(.secondary).textSelection(.enabled)
                    if !output.isEmpty {
                        Text(output).font(Theme.mono).foregroundStyle(.secondary).textSelection(.enabled)
                    }
                }
            case let .available(latest, installed, notes, auto, command):
                FlowLayout(spacing: 8) {
                    Label {
                        Text("Brigade \(latest) is out").fontWeight(.medium)
                    } icon: {
                        Image(systemName: "arrow.up.circle.fill").foregroundStyle(Palette.accent)
                    }
                    Text("You have \(installed)").foregroundStyle(.secondary)
                    Button("Check again", action: check).controlSize(.small).disabled(preview || busy)
                    if auto {
                        Button("Update", action: update).buttonStyle(LasagnaButton(kind: .primary)).disabled(preview || busy)
                    }
                }
                if !notes.isEmpty {
                    DisclosureGroup(isExpanded: $open) {
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(notes, id: \.self) { n in
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(n.version).font(Theme.sectionTitle).foregroundStyle(.secondary)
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
                    Text("Run this command to update Brigade.").font(Theme.meta).foregroundStyle(.secondary)
                    CopyableCommand(command: command)
                }
            case let .updating(v):
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(v.isEmpty ? "Updating Brigade" : "Updating Brigade to \(v)")
                    Spacer()
                }
            case let .updated(v):
                FlowLayout(spacing: 8) {
                    Label {
                        Text("Updated to \(v)").fontWeight(.medium)
                    } icon: {
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.success)
                    }
                    Button("Check again", action: check).controlSize(.small).disabled(preview || busy)
                }
                Text("The helper roster has been refreshed.").font(Theme.meta).foregroundStyle(.secondary)
            case let .failed(error, output, command):
                FlowLayout(spacing: 8) {
                    Label {
                        Text("Couldn't update Brigade").fontWeight(.medium)
                    } icon: {
                        Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Palette.warning)
                    }
                    Button("Check again", action: check).controlSize(.small).disabled(preview || busy)
                    Button("Try again", action: update).controlSize(.small).disabled(preview || busy)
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

/// A command in mono with a Copy button, after a short label if given.
struct CopyableCommand: View {
    let command: String
    var label: String?

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            if let label {
                Text(label).font(Theme.meta).foregroundStyle(.secondary).frame(width: 48, alignment: .leading)
            }
            Text(command).font(Theme.mono).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button("Copy") {
                Pasteboard.copy(command)
            }
            .controlSize(.small)
        }
    }
}
