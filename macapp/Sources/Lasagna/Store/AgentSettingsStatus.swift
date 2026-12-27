import Observation

/// The last discovery results for this Mac, shared across visits to Settings.
@Observable
@MainActor
final class AgentSettingsStatus {
    private(set) var agents: AgentList?
    private(set) var agentError: String?
    private(set) var agentsBusy = false
    private(set) var helpers: Helpers?
    private(set) var helperError: String?
    private(set) var helpersBusy = false
    private(set) var brigadePhase: BrigadeUpdates.Phase = .idle

    func refresh(_ client: DaemonClient) async {
        async let agents: Void = refreshAgents(client)
        async let helpers: Void = refreshHelpers(client)
        _ = await (agents, helpers)
    }

    func refreshAgents(_ client: DaemonClient) async {
        await loadAgents { try await client.agents() }
    }

    func setDefaultAgent(_ id: String, client: DaemonClient) async {
        guard agents?.choice(id)?.installed == true else { return }
        await loadAgents { try await client.setDefaultAgent(id) }
    }

    private func loadAgents(_ request: () async throws -> AgentList) async {
        guard !agentsBusy else { return }
        agentsBusy = true
        agentError = nil
        defer { agentsBusy = false }
        do {
            agents = try await request()
        } catch {
            agentError = error.localizedDescription
        }
    }

    func refreshHelpers(_ client: DaemonClient, checkBrigade: Bool = false) async {
        await loadHelpers {
            let result = try await checkBrigade ? client.checkBrigade() : client.helpers()
            switch brigadePhase {
            case .updated where checkBrigade, .installed where checkBrigade: brigadePhase = .idle
            case .installFailed where result.tool("brigade")?.installed == true: brigadePhase = .idle
            default: break
            }
            return result
        }
    }

    func saveHelpers(enabled: Bool, allowed: [String], client: DaemonClient) async {
        await loadHelpers { try await client.setHelpers(enabled: enabled, allowed: allowed) }
    }

    private func loadHelpers(_ request: () async throws -> Helpers) async {
        guard !helpersBusy else { return }
        helpersBusy = true
        helperError = nil
        defer { helpersBusy = false }
        do {
            updateHelpers(try await request())
        } catch {
            helperError = error.localizedDescription
        }
    }

    private func updateHelpers(_ result: Helpers) {
        var result = result
        if result.error != nil, let helpers {
            result.roster = helpers.roster
        }
        helpers = result
        helperError = result.error
    }

    func updateBrigade(_ client: DaemonClient) async {
        await changeBrigade(install: false, client: client)
    }

    func installBrigade(_ client: DaemonClient) async {
        guard helpers?.tool("brigade")?.installed == false else { return }
        await changeBrigade(install: true, client: client)
    }

    private func changeBrigade(install: Bool, client: DaemonClient) async {
        guard !helpersBusy else { return }
        helpersBusy = true
        brigadePhase = install ? .installing : .updating
        helperError = nil
        defer { helpersBusy = false }
        do {
            let result = try await install ? client.installBrigade() : client.updateBrigade()
            updateHelpers(result.helpers)
            if let error = result.error {
                brigadePhase = install ? .installFailed(error: error, output: result.output ?? "")
                    : .failed(error: error, output: result.output ?? "", command: result.command ?? "")
            } else if result.ran {
                let version = result.version ?? ""
                brigadePhase = install ? .installed(version) : .updated(version)
            } else {
                brigadePhase = .idle
            }
        } catch {
            brigadePhase = install ? .installFailed(error: error.localizedDescription, output: "")
                : .failed(error: error.localizedDescription, output: "",
                          command: helpers?.tool("brigade")?.latest?.command ?? "")
        }
    }
}
