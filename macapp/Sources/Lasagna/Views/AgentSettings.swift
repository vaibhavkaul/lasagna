import SwiftUI

struct AgentSettings: View {
    @Environment(AppStore.self) private var store
    @State private var list: AgentList?
    @State private var error: String?
    @State private var busy = false

    @State private var showModels = false

    var body: some View {
        SettingsForm(.agents) {
            Section {
                if let list {
                    Picker("Default agent", selection: Binding(get: { list.defaultAgent }, set: setDefault)) {
                        if list.choice(list.defaultAgent) == nil {
                            let name = AgentChoice.name(for: list.defaultAgent)
                            Text(list.defaultAgent == "agy" ? "\(name) (experimental)" : name).tag(list.defaultAgent)
                        }
                        ForEach(list.agents) { agent in
                            Text(agent.pickerName).tag(agent.id).disabled(!agent.installed)
                        }
                    }
                    .disabled(busy)
                }
                if busy && list == nil { ProgressView().controlSize(.small) }
                if let error { ErrorText(error) }
            } header: {
                Text("New work on this Mac")
            } footer: {
                Text("Choose another agent in New Work to override this default. Existing conversations keep their agent.")
            }
            Section {
                if let list {
                    ForEach(list.agents) { agent in
                        AgentAvailabilityRow(agent: agent, isDefault: agent.id == list.defaultAgent)
                    }
                }
                HStack(spacing: 12) {
                    Text("Sign in using Terminal, then refresh.")
                        .font(.callout).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                    if busy { ProgressView().controlSize(.small) }
                    Button("Refresh") { Task { await refresh() } }
                        .disabled(busy)
                        .fixedSize()
                }
                .padding(.vertical, 4)
            } header: {
                Text("Agent availability")
            }
            Section("Helpers") {
                LabeledContent {
                    Button("Helper Models…") { showModels = true }
                } label: {
                    Text("Claude Code")
                    Text("Choose which models Claude can ask for help through Brigade.")
                }
            }
        }
        .task { await refresh() }
        .sheet(isPresented: $showModels) {
            VStack(spacing: 0) {
                HStack {
                    Text("Helper Models").font(.headline)
                    Spacer()
                    Button("Done") { showModels = false }
                        .keyboardShortcut(.defaultAction)
                }
                .padding()
                Divider()
                ModelsSettings()
            }
            .frame(width: 820, height: 540)
        }
    }

    private func refresh() async {
        guard !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            list = try await store.client.agents()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func setDefault(_ id: String) {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                list = try await store.client.setDefaultAgent(id)
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

private struct AgentAvailabilityRow: View {
    let agent: AgentChoice
    let isDefault: Bool

    private let swatchSize: CGFloat = 10
    private let nameSpacing: CGFloat = 8

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .firstTextBaseline, spacing: 20) {
                    nameAndBadges.fixedSize(horizontal: true, vertical: false)
                    Spacer(minLength: 0)
                    status.frame(minWidth: 128, alignment: .leading).fixedSize()
                }
                VStack(alignment: .leading, spacing: 6) {
                    nameAndBadges
                    status.padding(.leading, swatchSize + nameSpacing)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                if let version = agent.version, !version.isEmpty {
                    Text(version).font(.callout.monospacedDigit()).foregroundStyle(.secondary)
                        .textSelection(.enabled)
                }
                if agent.isExperimental {
                    note("Terminal only. Lasagna tools may need /mcp.")
                }
                if let guidance = agent.guidance(on: "this Mac") { note(guidance) }
            }
            .padding(.leading, swatchSize + nameSpacing)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 8)
    }

    private var nameAndBadges: some View {
        FlowLayout(spacing: 8, lineSpacing: 4) {
            HStack(spacing: nameSpacing) {
                swatch
                Text(agent.settingsName).font(.headline)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if isDefault { badge("Default", color: Palette.accent) }
            if agent.isExperimental { badge("Experimental", color: Palette.warning) }
        }
    }

    private var swatch: some View {
        let colors = swatchColors
        return HStack(spacing: 0) {
            ForEach(colors.indices, id: \.self) { index in
                colors[index]
            }
        }
        .frame(width: swatchSize, height: swatchSize)
        .clipShape(.rect(cornerRadius: 3))
        .accessibilityHidden(true)
    }

    private var swatchColors: [Color] {
        switch agent.id {
        case "claude": return [Color(hex: 0xCC785C)]
        case "codex": return [Color(hex: 0x448AE7)]
        case "muse": return [Color(hex: 0x7165DF)]
        case "agy": return [Color(hex: 0x4285F4), Color(hex: 0xEA4335), Color(hex: 0xFBBC05), Color(hex: 0x34A853)]
        default: return [Palette.muted]
        }
    }

    private var status: some View {
        let appearance = statusAppearance
        return HStack(spacing: 7) {
            Image(systemName: appearance.symbol)
                .foregroundStyle(appearance.color)
                .frame(width: 14)
                .accessibilityHidden(true)
            Text(agent.status).foregroundStyle(.secondary)
        }
        .font(.callout)
    }

    private var statusAppearance: (symbol: String, color: Color) {
        guard agent.installed else { return ("minus.circle", Palette.muted) }
        switch agent.signIn {
        case "signed_in": return ("checkmark.circle.fill", Palette.success)
        case "signed_out": return ("exclamationmark.circle.fill", Palette.warning)
        default: return ("questionmark.circle", Palette.muted)
        }
    }

    private func badge(_ title: String, color: Color) -> some View {
        Text(title).font(.caption.weight(.medium))
            .foregroundStyle(color)
            .padding(.horizontal, 7).padding(.vertical, 3)
            .background(color.opacity(0.12), in: Capsule())
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.callout).foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

struct WorkAgentPicker: View {
    @Environment(AppStore.self) private var store
    @Bindable var draft: NewWorkDraft

    /// Both entry points use the same selection and machine-specific list.
    /// Keep unavailable choices in the menu so the pills stay actionable.
    var body: some View {
        if let list = draft.agentList {
            VStack(alignment: .leading, spacing: 5) {
                FlowLayout(spacing: 6, lineSpacing: 6) {
                    SectionLabel(text: "Agent")
                    ForEach(list.installed) { agent in
                        let selected = agent.id == draft.selectedAgentID
                        Button { draft.agent = agent.id } label: {
                            HStack(spacing: 5) {
                                if selected { Image(systemName: "checkmark").font(.caption.bold()) }
                                Text(agent.shortName)
                            }
                            .quickPill(on: selected)
                        }
                        .buttonStyle(.plain)
                        .help("\(agent.pickerName) · \(agent.status)")
                        .accessibilityLabel(agent.pickerName)
                        .accessibilityAddTraits(selected ? .isSelected : [])
                    }
                    Menu {
                        Picker("Agent", selection: $draft.agent) {
                            let name = list.choice(list.defaultAgent)?.pickerName ?? AgentChoice.name(for: list.defaultAgent)
                            Text("Machine default · \(name)").tag(nil as String?)
                            ForEach(list.agents) { choice in
                                Text("\(choice.pickerName) · \(choice.status)")
                                    .tag(Optional(choice.id))
                                    .disabled(!choice.installed)
                            }
                        }
                        .pickerStyle(.inline)
                        Divider()
                        Button("Refresh Agents") { Task { await draft.loadAgents(store.client) } }
                    } label: {
                        HStack(spacing: 5) {
                            Text("All")
                            Image(systemName: "chevron.down").font(.caption2.bold())
                        }
                        .quickPill()
                    }
                    .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                    .accessibilityLabel("All agents and machine default")
                    if draft.loadingAgents { ProgressView().controlSize(.mini) }
                }
                .disabled(draft.busy || draft.loadingAgents)
                if list.installed.isEmpty {
                    Text("No supported agents found on \(draft.machineName). Install an agent there, then refresh the list.")
                        .font(Theme.meta).foregroundStyle(Palette.muted)
                } else if draft.selectedAgent?.installed != true {
                    Text("Choose an installed agent to start this work.")
                        .font(Theme.meta).foregroundStyle(Palette.muted)
                } else if let guidance = draft.selectedAgent?.guidance(on: draft.machineName) {
                    Text(guidance).font(Theme.meta).foregroundStyle(Palette.muted)
                } else if let choice = draft.selectedAgent, choice.installed, !choice.chat {
                    Text(choice.isExperimental ? "Antigravity is experimental. Check /mcp if tools are missing." : "Opens in the terminal").font(Theme.meta).foregroundStyle(Palette.muted)
                }
            }
        } else if draft.loadingAgents {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Checking agents on \(draft.machineName)…").font(Theme.meta).foregroundStyle(Palette.muted)
            }
        }
        if let error = draft.agentError {
            HStack {
                ErrorText(error)
                if draft.agentList == nil {
                    Button("Retry") { Task { await draft.loadAgents(store.client) } }
                }
            }
        }
    }
}
