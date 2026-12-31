import SwiftUI

enum MachineAgentStatus: Equatable {
    case unknown
    case notInstalled
    case signInUnknown
    case signedOut
    case signingIn
    case signedIn(String?)
    case signInFailed

    init(_ agent: RemoteMachineAgent, setup: MachineSetup, connected: Bool) {
        guard connected, let installed = setup.installedAgents else {
            self = .unknown
            return
        }
        guard installed.contains(agent.rawValue) else {
            self = .notInstalled
            return
        }
        let signIn = setup.signin.forAgent(agent)
        switch signIn.state {
        case SignInState.signedOut: self = .signedOut
        case SignInState.waiting: self = .signingIn
        case SignInState.signedIn: self = .signedIn(signIn.account)
        case SignInState.failed: self = .signInFailed
        default: self = .signInUnknown
        }
    }

    var label: String {
        switch self {
        case .unknown: "Status unknown"
        case .notInstalled: "Not installed"
        case .signInUnknown: "Installed · Sign-in status unknown"
        case .signedOut: "Installed · Signed out"
        case .signingIn: "Installed · Sign-in in progress"
        case .signedIn(let account): account.map { "Installed · Signed in as \($0)" } ?? "Installed · Signed in"
        case .signInFailed: "Installed · Sign-in failed"
        }
    }

    var canSignIn: Bool {
        switch self {
        case .signInUnknown, .signedOut, .signingIn, .signInFailed: true
        case .unknown, .notInstalled, .signedIn: false
        }
    }
}

struct MachineAgentsSection: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    let setup: MachineSetup
    let connected: Bool
    let live: Bool
    @State private var expanded: RemoteMachineAgent?
    @State private var busy: Operation?
    @State private var failure: (operation: Operation, message: String)?
    @State private var checkedOnOpen = false

    private enum Operation: Equatable {
        case refresh
        case install(RemoteMachineAgent)
        case makeDefault(RemoteMachineAgent)

        var agent: RemoteMachineAgent? {
            switch self {
            case .refresh: nil
            case .install(let agent), .makeDefault(let agent): agent
            }
        }

        var buttonKind: LasagnaButton.Kind {
            if case .install = self { return .primary }
            return .secondary
        }

        var endpointAction: String {
            switch self {
            case .refresh: "refresh"
            case .install: "install"
            case .makeDefault: "default"
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("Agents on this machine")
                    .font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Spacer()
                actionButton(.refresh, title: "Refresh", pending: "Refreshing…")
                    .help("Check for agents installed or signed in on this machine")
            }
            if !connected {
                Text(box.isAsleep ? "Wake this machine to check its agents." : "Agent status is available when the machine connects.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            if let failure, failure.operation == .refresh {
                ErrorText(failure.message)
            }
            ForEach(RemoteMachineAgent.allCases) { agent in
                row(agent)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .surface()
            }
        }
        .task(id: connected) {
            guard live, connected, setup.installedAgents == nil, !checkedOnOpen else { return }
            checkedOnOpen = true
            await perform(.refresh)
        }
    }

    private func row(_ agent: RemoteMachineAgent) -> some View {
        let status = MachineAgentStatus(agent, setup: setup, connected: connected)
        let isDefault = agent == setup.selectedAgent
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                AgentSwatch(agentID: agent.id)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(agent.name).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                        if isDefault { TagChip(text: "Default", color: Palette.primary) }
                    }
                    Text(status.label).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                if status == .notInstalled {
                    actionButton(.install(agent), title: "Install", pending: "Installing…")
                        .accessibilityLabel("Install \(agent.name)")
                } else if status.canSignIn {
                    Button(signInTitle(status, expanded: expanded == agent)) {
                        expanded = expanded == agent ? nil : agent
                    }
                    .buttonStyle(LasagnaButton())
                    .fixedSize()
                    .accessibilityHint("For \(agent.name) on this machine")
                    .disabled(!live || busy != nil)
                } else if case .signedIn = status, !isDefault {
                    actionButton(.makeDefault(agent), title: "Make default", pending: "Saving…")
                        .accessibilityLabel("Make \(agent.name) the default")
                        .help("Use \(agent.name) for new tasks on this machine")
                }
            }
            if let failure, failure.operation.agent == agent {
                ErrorText(failure.message)
            }
            if expanded == agent && status.canSignIn {
                MachineSignInSection(name: name, box: box, scope: .agent(agent), signIns: setup.signin, live: live)
            }
        }
        .frame(minHeight: 38, alignment: .leading)
    }

    private func signInTitle(_ status: MachineAgentStatus, expanded: Bool) -> String {
        if expanded { return "Hide sign-in" }
        return status == .signingIn ? "Continue sign-in" : "Sign in"
    }

    private func actionButton(_ operation: Operation, title: String, pending: String) -> some View {
        Button(busy == operation ? pending : title) {
            Task { await perform(operation) }
        }
        .buttonStyle(LasagnaButton(kind: operation.buttonKind))
        .fixedSize()
        .disabled(!live || !connected || busy != nil)
    }

    private func perform(_ operation: Operation) async {
        guard live, connected, busy == nil else { return }
        busy = operation
        failure = nil
        defer { busy = nil }
        do {
            let updated = try await store.client.machineAgent(provider: box.provider, id: box.id,
                                                               agent: operation.agent?.rawValue ?? "", action: operation.endpointAction)
            if let index = store.machines.firstIndex(where: { $0.cloud?.id == box.id && $0.cloud?.provider == box.provider }) {
                store.machines[index].cloud?.machine = updated
            }
        } catch {
            if !Task.isCancelled { failure = (operation, error.localizedDescription) }
        }
        await store.refreshMachines()
    }
}
