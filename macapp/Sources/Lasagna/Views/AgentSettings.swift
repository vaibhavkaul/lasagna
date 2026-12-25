import SwiftUI

struct AgentSettings: View {
    @Environment(AppStore.self) private var store
    @State private var list: AgentList?
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        Form {
            Section("Lead agent on this Mac") {
                if let list {
                    Picker("Default agent", selection: Binding(get: { list.defaultAgent }, set: setDefault)) {
                        if list.choice(list.defaultAgent) == nil {
                            Text(AgentChoice.name(for: list.defaultAgent)).tag(list.defaultAgent)
                        }
                        ForEach(list.agents) { agent in
                            Text(agent.name).tag(agent.id).disabled(!agent.installed)
                        }
                    }
                    .disabled(busy)
                    Text("New works on this Mac use this agent unless you choose another in New Work.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
                Button("Refresh") { Task { await refresh() } }.disabled(busy)
                if let error { ErrorText(error) }
                if busy { ProgressView().controlSize(.small) }
            }
            if let list {
                Section("Installed CLIs") {
                    ForEach(list.agents) { agent in
                        LabeledContent(agent.name) {
                            VStack(alignment: .trailing, spacing: 3) {
                                Text([agent.status, agent.version].compactMap { $0 }.joined(separator: " · "))
                                if let guidance = agent.guidance(on: "this Mac") {
                                    Text(guidance).font(Theme.meta)
                                }
                            }
                            .foregroundStyle(.secondary)
                        }
                    }
                    Text("Open the agent in a terminal on this Mac to sign in, then refresh to check its status.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                }
            }
        }
        .formStyle(.grouped)
        .task { await refresh() }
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

    var body: some View {
        if let list = draft.agentList {
            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Picker("Agent", selection: $draft.agent) {
                        let name = list.choice(list.defaultAgent)?.name ?? AgentChoice.name(for: list.defaultAgent)
                        Text("Machine default · \(name)").tag(nil as String?)
                        ForEach(list.agents) { choice in
                            Text(choice.installed ? choice.name : "\(choice.name) (not installed)")
                                .tag(Optional(choice.id))
                                .disabled(!choice.installed)
                        }
                    }
                    .fixedSize()
                    Button {
                        Task { await draft.loadAgents(store.client) }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .help("Refresh agent availability")
                    .accessibilityLabel("Refresh agent availability")
                }
                .disabled(draft.busy || draft.loadingAgents)
                if let guidance = draft.selectedAgent?.guidance(on: draft.machineName) {
                    Text(guidance).font(Theme.meta).foregroundStyle(Palette.muted)
                } else if let choice = draft.selectedAgent, choice.installed, !choice.chat {
                    Text("Opens in the terminal").font(Theme.meta).foregroundStyle(Palette.muted)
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
