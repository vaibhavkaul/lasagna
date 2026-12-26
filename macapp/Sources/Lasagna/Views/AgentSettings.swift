import SwiftUI

struct AgentSettings: View {
    @Environment(AppStore.self) private var store
    @State private var list: AgentList?
    @State private var error: String?
    @State private var busy = false

    @State private var showModels = false

    var body: some View {
        Form {
            SettingsPaneHeader(.agents)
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
                        LabeledContent {
                            Text(agent.status)
                                .foregroundStyle(agent.signIn == "signed_out" ? Color.orange : .secondary)
                        } label: {
                            HStack(spacing: 6) {
                                Text(agent.settingsName)
                                if agent.isExperimental {
                                    Text("Experimental")
                                        .font(.caption.weight(.medium))
                                        .foregroundStyle(Color.orange)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(Color.orange.opacity(0.12), in: Capsule())
                                }
                            }
                            if agent.isExperimental {
                                Text("Terminal only. Lasagna tools may need /mcp.")
                            }
                            if let guidance = agent.guidance(on: "this Mac") {
                                Text(guidance)
                            } else if let version = agent.version {
                                Text(version)
                            }
                        }
                    }
                }
                HStack {
                    Text("Sign in using Terminal, then refresh.")
                        .font(.callout).foregroundStyle(.secondary)
                    Spacer()
                    if busy { ProgressView().controlSize(.small) }
                    Button("Refresh") { Task { await refresh() } }.disabled(busy)
                }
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
        .formStyle(.grouped)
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
