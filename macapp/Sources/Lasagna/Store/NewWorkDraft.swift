import Foundation
import Observation

/// What New work sends: the work to make and the images to attach before
/// its agent starts. Built by NewWorkDraft for both the ⌘N sheet and the
/// Quick new work panel, so the two make the same work.
struct NewWorkRequest {
    var summary: String
    var jiraSpace: String
    var node: String?
    var images: [(name: String, data: Data)]
    var helpers: Bool?
    var buildBox: BuildBox?
    var planMode: Bool
    var pair: String?
    var agent: String?
    var area: String?
    /// A project: its lead talks it through and draws a plan first.
    var project = false

    /// The first line of what was typed, to name it until its agent does.
    static func short(_ text: String) -> String {
        let line = text.split(separator: "\n").first.map(String.init) ?? text
        return line.count > 110 ? String(line.prefix(107)) + "…" : line
    }

    /// The body of POST /works. With images the work is held until they
    /// are attached.
    var createWork: CreateWork {
        CreateWork(summary: project ? Self.short(summary) : summary, jiraSpace: jiraSpace.isEmpty ? nil : jiraSpace,
                   hold: images.isEmpty ? nil : true, node: node, helpers: helpers, buildBox: buildBox,
                   planMode: planMode ? true : nil, pair: pair, area: area, agent: agent,
                   handoff: project ? summary : nil, workshop: project ? true : nil, project: project ? true : nil)
    }
}

/// A new work being written: its summary, where it runs, Plan mode, a
/// pair and pasted images. The ⌘N sheet and the Quick new work panel both
/// edit one of these; the panel keeps its draft between openings.
@MainActor
@Observable
final class NewWorkDraft {
    var summary = ""
    /// A project rather than a task.
    var project = false
    var space = ""
    /// The joined machine to run on, by name; "" is this Mac.
    var node = "" {
        didSet {
            if node != oldValue {
                agent = nil
                agentList = nil
                agentError = nil
                loadingAgents = false
                agentDiscovery = UUID()
            }
        }
    }
    var agent: String?
    var agentList: AgentList?
    var agentError: String?
    var loadingAgents = false
    @ObservationIgnored private var agentDiscovery = UUID()
    /// The build box chosen for its builds, by id; "" is this Mac.
    var buildBox = ""
    var images: [(name: String, data: Data)] = []
    /// The chosen machine's helpers, and whether this work uses them.
    var helpers: Helpers?
    var useHelpers = true
    /// Plan mode: the work's Claude starts in plan mode. Off for each new
    /// work.
    var planMode = false
    /// The teammate to pair with, by login; "" is no one.
    var pair = ""
    /// Everyday work (Your Lasagna): no Plan mode, pair, helpers switch,
    /// build box or Jira space, which only Developer offers.
    var everyday = false
    var busy = false
    var error: String?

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

    var keys: [String] { Self.keys(summary) }
    var trimmedSummary: String { summary.trimmingCharacters(in: .whitespacesAndNewlines) }
    /// An empty summary starts a blank work.
    var canCreate: Bool { !busy && !(project && trimmedSummary.isEmpty) && !loadingAgents && (agentList == nil || selectedAgent?.installed == true) }
    var selectedAgentID: String? { agent ?? agentList?.defaultAgent }
    var selectedAgent: AgentChoice? { selectedAgentID.flatMap { agentList?.choice($0) } }
    var hasClaudeControls: Bool { (selectedAgentID ?? "claude") == "claude" }
    var machineName: String { node.isEmpty ? "this Mac" : node }

    func loadAgents(_ client: DaemonClient) async {
        let target = node
        let discovery = UUID()
        agentDiscovery = discovery
        loadingAgents = true
        agentError = nil
        defer {
            if agentDiscovery == discovery { loadingAgents = false }
        }
        do {
            let list = try await client.agents(node: target.isEmpty ? nil : target)
            guard agentDiscovery == discovery && !Task.isCancelled else { return }
            agentList = list
        } catch {
            guard agentDiscovery == discovery && !Task.isCancelled else { return }
            if (error as? DaemonError)?.status != 404 {
                agentError = error.localizedDescription
            }
        }
    }

    /// Asks the chosen machine for its helpers; the switch starts at its
    /// default.
    func loadHelpers(_ client: DaemonClient) async {
        helpers = try? await client.helpers(node: node.isEmpty ? nil : node)
        useHelpers = helpers?.ready ?? false
    }

    /// What to send. forcePlan starts in Plan mode whatever the switch says.
    func request(buildBoxes: [Machine], forcePlan: Bool = false) -> NewWorkRequest {
        if project {
            return NewWorkRequest(summary: trimmedSummary, jiraSpace: "", images: images, planMode: false, agent: selectedAgentID, project: true)
        }
        if everyday || !hasClaudeControls {
            return NewWorkRequest(summary: trimmedSummary, jiraSpace: "", node: node.isEmpty ? nil : node, images: images,
                                  helpers: nil, buildBox: nil, planMode: false, pair: nil, agent: selectedAgentID)
        }
        let box = node.isEmpty ? buildBoxes.first { $0.cloud?.id == buildBox } : nil
        return NewWorkRequest(
            summary: trimmedSummary,
            jiraSpace: keys.isEmpty ? space.trimmingCharacters(in: .whitespaces) : "",
            node: node.isEmpty ? nil : node,
            images: images,
            helpers: helpers?.tool("brigade")?.installed == true ? useHelpers : nil,
            buildBox: box?.cloud.map { BuildBox(provider: $0.provider, id: $0.id, name: box?.name) },
            planMode: planMode || forcePlan,
            pair: node.isEmpty && !pair.isEmpty ? pair : nil,
            agent: selectedAgentID)
    }

    /// Makes the work. On failure it keeps the draft with the reason in
    /// error.
    @discardableResult
    func create(in store: AppStore, forcePlan: Bool = false) async -> Work? {
        guard canCreate else { return nil }
        busy = true
        error = nil
        defer { busy = false }
        do {
            return try await store.create(request(buildBoxes: store.buildBoxes, forcePlan: forcePlan))
        } catch {
            self.error = error.localizedDescription
            return nil
        }
    }

    /// Empties the draft for the next work; the Jira space stays.
    func clear() {
        summary = ""
        project = false
        images = []
        pair = ""
        planMode = false
        error = nil
    }
}
