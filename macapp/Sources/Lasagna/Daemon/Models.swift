import Foundation

// Codable mirrors of the daemon's types (internal/api in the Go code). Keys
// are snake_case on the wire; the decoder converts them. Fields a daemon
// may leave out are optional, so older and newer daemons both decode.

enum Status {
    static let starting = "starting"
    static let idle = "idle"
    static let working = "working"
    static let needsInput = "needs_input"
    static let ended = "ended"
    static let running = "running"
    static let completed = "completed"
    static let queued = "queued"
    /// The status detail of a work whose plan waits for approval.
    static let planReady = "plan ready"
    /// The status detail of a work whose agent sits at a pop-up while a
    /// message waits for it.
    static let stuck = "stuck on a pop-up in its terminal"
    static let signedOut = "signed out: run /login in its terminal"
    /// Starts the status detail of a work whose agent ended its turn with a
    /// question, which follows it.
    static let askedPrefix = "asked: "
}

struct Work: Codable, Identifiable, Hashable {
    struct NativeChatSource: Hashable {
        var agent: String
        var node: String?
        var session: String?
    }

    var id: String
    var summary: String
    var folder: String?
    var session: String?
    var status: String
    var statusDetail: String?
    var created: Int64?
    var parentId: String?
    var completed: Int64?
    var tickets: [Ticket]?
    var repos: [WorkRepo]?
    var attachments: [Attachment]?
    var linkedPrs: [PR]?
    var links: [Link]?
    var error: String?
    var approvals: [Approval]?
    var node: String?
    var offline: Bool?
    var pinned: Bool?
    /// The work's own Approvals setting: "on", "off", or nil for Settings.
    /// The build box its heavy commands run on; nil runs them on this Mac.
    var buildBox: BuildBox?
    /// You had it build on this Mac while every task builds on its own box.
    var buildsHere: Bool?
    /// How many workflows that are on watch this work, and its ask-first
    /// firings waiting for Run now or Skip.
    var workflows: Int?
    var workflowAsks: [WorkflowRun]?
    /// The teammate pairing on it, when one is.
    var pair: WorkPair?
    /// Its agent isn't handed the repos (Repos was off when it was made).
    var plain: Bool?
    /// A work's output folder, once it has saved something to keep.
    var output: String?
    /// The machine it moves to once its agent's turn ends: a move its
    /// agent asked for and the user approved.
    var movingTo: String?
    var agent: String?
    /// What its agent goes by in its project: "Maya".
    var agentName: String?
    var agentSessionId: String?
    var activity: String?
    var nativeChat: Bool?
    var offlineQueueKey: String?

    var isPinned: Bool { pinned ?? false }
    var isRemote: Bool { node != nil && node != "" }
    var agentID: String { agent.nonEmpty ?? "claude" }
    var hasClaudeControls: Bool { agentID == "claude" }
    var hasSavedConversation: Bool { agentSessionId.nonEmpty != nil }
    var nativeChatSource: NativeChatSource? {
        guard nativeChat == true, status == Status.running, ["codex", "muse"].contains(agentID) else { return nil }
        return NativeChatSource(agent: agentID, node: node, session: agentSessionId.nonEmpty)
    }
    var isWaitingForCodexConversation: Bool {
        agentID == "codex" && nativeChatSource != nil && !hasSavedConversation
    }
    var canQueueOfflineNativeMessage: Bool {
        isRemote && isOffline && nativeChatSource?.session != nil && offlineQueueKey.nonEmpty != nil
    }

    func canQueueOffline(_ text: String) -> Bool {
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return canQueueOfflineNativeMessage && !body.isEmpty && !body.hasPrefix("/") && !SlashMenu.isCommand(body)
            && body.range(of: #"\battachments/[0-9]+-"#, options: .regularExpression) == nil
            && !(attachments ?? []).contains(where: { !$0.path.isEmpty && body.contains($0.path) })
    }
    var supportsChat: Bool { hasClaudeControls || nativeChatSource != nil }
    func showsTerminal(requested: Bool) -> Bool { !supportsChat || requested }
    var activityLabel: String? {
        guard !hasClaudeControls, status != Status.queued, status != Status.completed else { return nil }
        if status == Status.ended { return "Ended" }
        switch activity {
        case "active": return "Active"
        case "quiet": return "Quiet"
        default: return nil
        }
    }

    /// The repos to name the work by: its own, or for a work that never
    /// edited code, the repos of its linked PRs (the PR's repo, else the
    /// name from its URL), each once.
    var repoNames: [String] {
        if let r = repos, !r.isEmpty { return r.map(\.name) }
        var names: [String] = []
        for p in linkedPrs ?? [] {
            if let n = Self.repoName(p), !names.contains(n) { names.append(n) }
        }
        return names
    }

    /// A PR's repo name: the last part of its repo field, else from its URL
    /// (github.com/owner/name/pull/N).
    static func repoName(_ p: PR) -> String? {
        if let r = p.repo, !r.isEmpty { return r.split(separator: "/").last.map(String.init) }
        guard let u = URL(string: p.url) else { return nil }
        let parts = u.pathComponents.filter { $0 != "/" }
        return parts.count >= 2 ? parts[1] : nil
    }
    var isOffline: Bool { offline ?? false }
    var waitsOnUser: Bool { status == Status.needsInput || !(approvals ?? []).isEmpty }
    /// The agent presented a plan that waits for approval.
    var planReady: Bool { status == Status.needsInput && statusDetail == Status.planReady }
    var isWorking: Bool { status == Status.working || status == Status.starting }

    /// Every PR of the work: its repos' first, then the linked ones.
    var allPRs: [(repo: String, pr: PR)] {
        var out: [(String, PR)] = []
        for r in repos ?? [] {
            for p in r.prs ?? [] { out.append((r.name, p)) }
        }
        for p in linkedPrs ?? [] {
            if !out.contains(where: { $0.1.url == p.url }) {
                // A linked PR names its repo as owner/name; its short name
                // puts it in the same group as the work's own PRs there.
                let short = p.repo.flatMap { $0.split(separator: "/").last.map(String.init) }
                out.append((short ?? "linked", p))
            }
        }
        return out
    }
}

struct Ticket: Codable, Hashable {
    var key: String
    var how: String?
    var title: String?
    var status: String?
    var url: String?
}

struct WorkRepo: Codable, Hashable {
    var name: String
    var path: String?
    var worktree: String?
    var branch: String?
    var prs: [PR]?
}

struct PR: Codable, Hashable {
    var repo: String?
    var number: Int
    var title: String?
    var state: String?
    var draft: Bool?
    var url: String
    var ci: String?
    var review: String?
    /// Comments and reviews, counted; the checks that failed.
    var comments: Int?
    var failing: [String]?
    /// The branch it merges into and its own branch, for stacks.
    var base: String?
    var head: String?
    /// It can't merge into its base as it is.
    var conflict: Bool?
}

extension PR {
    /// Out of draft, and GitHub waits for people to approve it.
    var wantsApproval: Bool { state == "OPEN" && draft != true && review == "REVIEW_REQUIRED" }

    /// A repo's PRs as stacks: a PR whose base is another listed PR's head
    /// goes right under it, one level deeper (shown at most 4 deep). Roots
    /// and siblings keep their order. Duplicate heads or a cycle leave the
    /// list flat.
    static func stacks(_ prs: [PR]) -> [(pr: PR, depth: Int)] {
        let flat = prs.map { (pr: $0, depth: 0) }
        var byHead: [String: Int] = [:]
        for (i, p) in prs.enumerated() {
            guard let h = p.head, !h.isEmpty else { continue }
            if byHead[h] != nil { return flat }
            byHead[h] = i
        }
        let parent = prs.enumerated().map { i, p -> Int in
            guard let b = p.base, let j = byHead[b], j != i else { return -1 }
            return j
        }
        var out: [(pr: PR, depth: Int)] = []
        func walk(_ i: Int, _ d: Int) {
            out.append((prs[i], min(d, 4)))
            for (k, p) in parent.enumerated() where p == i { walk(k, d + 1) }
        }
        for (i, p) in parent.enumerated() where p < 0 { walk(i, 0) }
        // A cycle has no root, so its PRs were never reached.
        return out.count == prs.count ? out : flat
    }
}

struct Attachment: Codable, Hashable {
    var n: Int
    var name: String
    var path: String
    var size: Int64?
}

struct Link: Codable, Hashable {
    var n: Int
    var url: String
    var title: String?
    var kind: String?
    var source: String?
}

struct Approval: Codable, Hashable, Identifiable {
    var id: String
    var work: String
    var kind: String
    var summary: String
    var detail: String?
    var created: Int64?
    /// A PR's repo and title (draft for a draft PR); a ticket's Jira space
    /// and summary.
    var repo: String?
    var space: String?
    var title: String?
    var draft: Bool?
    /// Where a move takes the work; its title is the agent's reason.
    var machine: String?
    /// The agent's call stopped waiting: Lasagna does it on Approve.
    var later: Bool?
    /// Once answered: approved, declined, auto or failed, what happened,
    /// and the PR's or ticket's link.
    var state: String?
    var outcome: String?
    var url: String?
    var decided: Int64?

    var isPR: Bool { kind == ApprovalKind.pr }
    var isMove: Bool { kind == ApprovalKind.move }
    var isSecrets: Bool { kind == ApprovalKind.secrets }
}

enum ApprovalKind {
    static let pr = "pr_create"
    static let ticket = "ticket_create"
    static let move = "work_move"
    /// The main offering to copy a cloned repo's .env and git-crypt key
    /// to the machine it was cloned on.
    static let secrets = "repo_secrets"
}

enum ApprovalState {
    static let approved = "approved"
    static let declined = "declined"
    static let failed = "failed"
}

struct Node: Codable, Hashable, Identifiable {
    var id: String
    var name: String
    var connected: Bool
    var version: String?
    var warning: String?
    var logins: [String]?
    /// What it said it can do when it connected ("update", "move"); an
    /// older node says nothing.
    var features: [String]?
    /// Runs an older release than this machine, or the latest one known.
    var behind: Bool?
    /// An update started from here, under way or just ended.
    var update: NodeUpdate?

    func has(_ feature: String) -> Bool { features?.contains(feature) ?? false }
    var isBehind: Bool { behind ?? false }
    /// Behind, connected and able to be updated from here.
    var canUpdate: Bool { connected && isBehind && has("update") }
    var isUpdating: Bool { update?.isRunning ?? false }
}

/// An update of a joined machine started from the main.
struct NodeUpdate: Codable, Hashable {
    var state: String
    var from: String?
    var to: String?
    var note: String?
    var error: String?
    var started: Int64?

    var isRunning: Bool { state == "updating" || state == "restarting" }

    /// One line for the machine's card.
    var label: String {
        switch state {
        case "updating": return "Updating…"
        case "restarting": return "Restarting on the new version…"
        case "updated": return "Updated to \(to ?? "the latest")"
        case "unsupported": return error ?? "Update it on that machine"
        default: return error.map { "Update failed: \($0)" } ?? "Update failed"
        }
    }
}

/// What an event on GET /events is about.
enum EventType: String, Codable {
    case snapshot, created, updated, removed, status, chat, box, prompt
    case nodes, update, workflows, workflow, teammates, pair, notify, appearance, delivery, use, areas, voice, stages, setups, intakes, projects
    /// A newer daemon's event, which the app skips.
    case unknown

    init(from decoder: Decoder) throws {
        self = EventType(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
    }
}

/// One message on GET /events. Types the app doesn't know are skipped.
struct Event: Codable {
    var type: EventType
    var works: [Work]?
    var work: Work?
    var id: String?
    var status: String?
    var detail: String?
    var items: [ChatItem]?
    var nativeTurn: NativeTurn?
    var nativeReset: NativeReset?
    var prompt: Prompt?
    var boxActivity: BoxActivity?
    /// The machine's new mode and theme, on an "appearance" event.
    var appearance: AppearanceInfo?
    /// The machine's new Your Lasagna setting, on a "use" event.
    var use: UseInfo?
    /// What a workflow tells the user, on a "notify" event.
    var notice: Notice?
    /// The workflows' new list, on a "workflows" event.
    var workflows: WorkflowList?
    /// A workflow's firing, on a "workflow" event.
    var run: WorkflowRun?
    /// The teammates' new list, on a "teammates" event.
    var teammates: TeammateList?
    /// A work's pairing, new or changed, on a "pair" event.
    var pair: Pairing?
    /// A message Lasagna sends an agent, on a "delivery" event. The cards
    /// it was sent for come again on their own events.
    var delivery: Delivery?
    /// The areas and works' places, on an "areas" event and the snapshot.
    var areas: Areas?
    /// Every task's place on the workshop board, on a "stages" event and
    /// the snapshot.
    var stages: TaskStages?
    /// What agents can check on their own, per repo.
    var setups: Setups?
    /// Every task sent to intake, on an "intakes" event and the snapshot.
    var intakes: Intakes?
    /// Every workshop project's plan and subtasks, on a "projects" event
    /// and the snapshot.
    var projects: Projects?
    /// The machine's speech-to-text, on a "voice" event.
    var voice: VoiceInfo?
}

/// What a work's build box is doing for it now: commands running there,
/// and whether it's being woken for one ("box" events).
struct BoxActivity: Codable, Hashable {
    var box: String
    var running: Int
    var waking: Bool?

    var isWaking: Bool { waking ?? false }
    var isBusy: Bool { running > 0 || isWaking }
}

enum ChatKind {
    static let user = "user"
    static let assistant = "assistant"
    static let tools = "tools"
    static let question = "question"
    static let note = "note"
    static let workflow = "workflow"
    static let prereview = "prereview"
    static let pair = "pair"
    static let approved = "approved"
}

struct ChatItem: Codable, Hashable, Identifiable {
    var id: String
    var kind: String
    var at: String?
    var text: String?
    var images: Int?
    var markdown: String?
    var tookMs: Int64?
    var calls: [ChatCall]?
    var artifacts: [ChatArtifact]?
    var prompt: String?
    var options: [String]?
    var multi: Bool?
    var answered: Bool?
    var truncated: Bool?
    /// A workflow's firing, on a workflow item.
    var workflow: WorkflowRun?
    /// A teammate's take, on a prereview item.
    var prereview: PreReview?
    /// A question to a teammate and their answer, on a pair item.
    var pair: PairItem?
    /// An answered approval, on an approved item.
    var approved: Approval?
    /// "queued" on a user message Claude holds until its current step ends.
    var queue: String?
}

struct ChatCall: Codable, Hashable {
    enum Outcome: Equatable {
        case running, succeeded, failed, exitStatusUnavailable
    }

    var tool: String
    var summary: String
    var ok: Bool
    var running: Bool?
    /// When the call was made, for a running call's timer.
    var at: String?
    /// A file edit's file, and the lines it added and removed.
    var path: String?
    var added: Int?
    var removed: Int?
    /// The subagent a Task or Agent call started.
    var agent: ChatAgent?
    /// A brigade run: a helper model doing a task for the agent.
    var helper: ChatHelper?
    /// The call's id in the transcript.
    var id: String?
    /// The build box a routed command ran on (the daemon's record: the
    /// transcript keeps Claude's command, not the rewritten one).
    var box: String?
    /// Why a heavy command ran on this Mac instead of the work's box.
    var local: String?
    /// Public tool details and web destinations prepared by the daemon.
    var detail: String?
    var links: [String]?
    var exitCode: Int?
    var background: Bool?
    var artifacts: [ChatArtifact]?

    var isRunning: Bool { running ?? false }
    var outcome: Outcome {
        if isRunning { return .running }
        if ok { return .succeeded }
        if background == true && exitCode == nil && summary == "Exit status unavailable" {
            return .exitStatusUnavailable
        }
        return .failed
    }

    var webLinks: [URL] {
        var seen: Set<URL> = []
        return (links ?? []).compactMap(SafeURL.web).filter { $0.user == nil && $0.password == nil && seen.insert($0).inserted }
    }

    /// The build box this call ran on: the daemon's mark, or a command
    /// that still reads `lasagna box exec` (an older daemon).
    func ranOn(_ workBox: String?) -> String? {
        if let b = box, !b.isEmpty { return b }
        if tool == "Bash", BoxCommand.inner(summary) != nil { return workBox ?? "build box" }
        return nil
    }
    var date: Date? { ChatItem.parse(at) }
}

struct ArtifactIndex: Decodable {
    var artifacts: [ChatArtifact]
    var truncated: Bool
}

struct ArtifactHistory: Decodable {
    var versions: [ChatArtifact]
}

struct ChatArtifact: Codable, Hashable, Identifiable {
    static let maxBytes = 20 * 1024 * 1024
    private static let previewTypes: Set<String> = ["image/png", "image/jpeg", "image/gif", "image/webp"]

    var id: String
    var name: String
    var contentType: String
    var size: Int

    var title: String?
    var url: String?
    var revision: Int?
    var savedAt: String?
    var savedOnly: Bool?
    var sourceSession: String?

    var savedDate: Date? { ChatItem.parse(savedAt) }

    var liveFile: Self {
        var file = self
        file.revision = nil
        file.savedAt = nil
        return file
    }

    var displayName: String { title.nonEmpty ?? name }

    var webLink: URL? {
        guard let url, let link = SafeURL.web(url), link.user == nil, link.password == nil,
              !SafeURL.isLoopback(link) || SafeURL.preview(url) != nil else { return nil }
        return link
    }

    var canShow: Bool { canFetch || webLink != nil }

    static func match(_ link: URL, in files: [ChatArtifact]) -> ChatArtifact? {
        guard link.scheme == nil || link.isFileURL || link.scheme == "sandbox",
              link.host?.isEmpty != false, link.query == nil, link.fragment == nil else { return nil }
        let matches = files.filter { $0.canFetch && $0.name == link.lastPathComponent }
        return matches.count == 1 ? matches.first : nil
    }

    var canFetch: Bool {
        url == nil && id.utf8.count == 32 && id.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
            && (0...Self.maxBytes).contains(size) && revision.map { $0 > 0 } != false
    }

    var canPreview: Bool { canFetch && Self.previewTypes.contains(contentType) }
}

/// A subagent's run: its type and task, its latest calls (`more` came
/// before them), how long it ran, and whether it still runs.
/// One brigade run: the helper (e.g. sol), the CLI and model that ran it,
/// its task, and once it ended, how and with what reply.
struct ChatHelper: Codable, Hashable {
    var name: String
    var run: String?
    var harness: String?
    var model: String?
    var task: String?
    var status: String?
    var reply: String?
    var tookMs: Int64?
    var running: Bool?

    var isRunning: Bool { running ?? false }
}

struct ChatAgent: Codable, Hashable {
    var type: String?
    var description: String?
    var calls: [ChatCall]
    var more: Int?
    var tookMs: Int64?
    var running: Bool?
}

struct NativeInteraction: Decodable, Equatable {
    static let interruptAction = "interrupt"

    enum GuardStatus: Equatable {
        case observed, unverified

        var title: String {
            switch self {
            case .observed: "Repository hook seen"
            case .unverified: "Repository hook unverified"
            }
        }

        var detail: String {
            switch self {
            case .observed: "Lasagna observed the repository hook during this agent launch."
            case .unverified: "Review any hook prompt in Terminal. A task started before the hook was installed may need to be resumed."
            }
        }
    }

    struct Action: Decodable, Equatable, Identifiable {
        var key: String
        var label: String
        var selected: Bool?
        var id: String { key }
    }

    struct Reply: Encodable, Equatable {
        var seen: String
        var action: String
        var text: String? = nil
    }

    var state: String
    var kind: String?
    var title: String?
    var body: String?
    var seen: String?
    var actions: [Action]?
    var input: String?
    var background: String?
    var status: String?
    var guardStatus: String?

    var repositoryGuard: GuardStatus? {
        switch guardStatus {
        case "observed": .observed
        case "unverified": .unverified
        default: nil
        }
    }

    var promptActions: [Action] { (actions ?? []).filter { $0.key != Self.interruptAction } }

    var interruptReply: Reply? {
        guard state == "working" else { return nil }
        return reply(action: Self.interruptAction)
    }

    /// Keep task controls close to the composer. Actual prompts and the
    /// selected Muse task still need their title, body and response area.
    var compactBackground: String? {
        guard kind.nonEmpty == nil, title.nonEmpty == nil, body.nonEmpty == nil,
              input.nonEmpty == nil, promptActions.allSatisfy({
                  ["jobs", "stop-jobs", "select-task"].contains($0.key)
              }) else { return nil }
        return background.nonEmpty
    }

    var statusOnly: String? {
        guard kind.nonEmpty == nil, title.nonEmpty == nil, body.nonEmpty == nil,
              background.nonEmpty == nil, input.nonEmpty == nil, promptActions.isEmpty else { return nil }
        return status.nonEmpty
    }

    var hasContent: Bool {
        kind.nonEmpty != nil || title.nonEmpty != nil || body.nonEmpty != nil
            || status.nonEmpty != nil || background.nonEmpty != nil || input.nonEmpty != nil || !promptActions.isEmpty
    }

    func reply(action: String, text: String? = nil) -> Reply? {
        guard let seen = seen.nonEmpty else { return nil }
        if action == Self.interruptAction, state != "working" { return nil }
        if let text {
            let answer = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard action == "text", input.nonEmpty != nil, !answer.isEmpty, answer.utf8.count <= 4096,
                  answer.unicodeScalars.allSatisfy({ $0.properties.generalCategory != .control }) else { return nil }
            return Reply(seen: seen, action: action, text: answer)
        }
        guard actions?.contains(where: { $0.key == action }) == true else { return nil }
        return Reply(seen: seen, action: action)
    }
}

/// GET /works/{id}/mode: the model the agent last answered with, and
/// Claude Code's permission mode as its screen shows it.
struct AgentState: Codable, Hashable {
    var model: String?
    var mode: String?
}

struct NativeModels: Decodable, Equatable {
    struct Choice: Decodable, Equatable, Identifiable {
        var id: String
        var label: String
    }

    struct Selection: Encodable {
        var agentSessionId: String
        var model: String
    }

    var agentSessionId: String
    var current: String?
    var choices: [Choice]
    var terminal: Bool?

    var currentLabel: String? {
        guard let current = current.nonEmpty else { return nil }
        return choices.first { $0.id == current }.map(\.label).nonEmpty ?? current
    }
}

enum PermissionMode {
    static let normal = "default"
    static let acceptEdits = "accept-edits"
    static let plan = "plan"
    static let auto = "auto"
    static let bypass = "bypass"
}

/// GET /works/{id}/diff.
struct Diff: Codable, Hashable {
    var repos: [RepoDiff]
}

struct RepoDiff: Codable, Hashable, Identifiable {
    var repo: String
    var branch: String?
    var base: String?
    var files: [FileDiff]
    var added: Int
    var removed: Int
    var uncommitted: Int
    var unpushed: Int
    var truncated: Bool?
    var error: String?

    var id: String { repo }
}

struct FileDiff: Codable, Hashable, Identifiable {
    var path: String
    var from: String?
    var status: String
    var added: Int
    var removed: Int
    var binary: Bool?
    var hunks: [DiffHunk]
    var truncated: Bool?

    var id: String { path }
}

struct DiffHunk: Codable, Hashable {
    var header: String
    var oldStart: Int
    var newStart: Int
    var lines: [String]
}

/// The body of POST /works/{id}/prs: open a PR from the work's branch of a
/// repo, committing what isn't committed first when `commit` is given.
struct NewPR: Codable {
    var repo: String
    var title: String
    var body: String?
    var draft: Bool?
    var commit: String?
}

struct OpenedPR: Codable {
    var repo: String
    var url: String
}

struct NativeReset: Codable {
    var session: String
    var cursor: String
}

struct NativeTurn: Codable, Equatable {
    var session: String
    var working: Bool
}

struct ChatPage: Codable {
    struct QueuedMessage: Codable {
        var id: String
        var session: String
        var text: String
    }
    var outbox: [QueuedMessage]?
    var items: [ChatItem]
    var cursor: String
    var nativeTurn: NativeTurn?
}

struct NativeOutboxPage: Decodable {
    var outbox: [ChatPage.QueuedMessage]?
}

enum PromptKind {
    static let permission = "permission"
    static let question = "question"
    /// Claude Code's plan approval: input is the plan, options the ways to
    /// approve it, other the row that takes feedback to keep planning.
    static let plan = "plan"
}

extension Prompt {
    var isPlan: Bool { kind == PromptKind.plan }

    /// The plan dialog's way to approve that keeps asking about edits,
    /// else its first: approving never turns on a looser mode.
    var approveKey: String {
        let opts = options ?? []
        if let o = opts.first(where: { $0.label.lowercased().contains("manually") }) { return o.key }
        return opts.first(where: { $0.label.hasPrefix("Yes") })?.key ?? opts.first?.key ?? "1"
    }
}

/// A dialog Claude Code shows in a work's agent pane. An empty one (`{}`)
/// means there is none.
struct Prompt: Codable, Hashable {
    var kind: String?
    var tool: String?
    var input: String?
    var prompt: String?
    var options: [PromptOption]?
    var multi: Bool?
    var other: String?
    var subagent: String?
    var seen: String?

    var isEmpty: Bool { (kind ?? "").isEmpty }
}

struct PromptOption: Codable, Hashable {
    var key: String
    var label: String
    var description: String?
    var checked: Bool?
}

struct Answer: Codable {
    var seen: String
    var choose: String?
    var text: String?
}

struct CreateWork: Codable, Equatable {
    var summary: String
    var jiraSpace: String?
    var hold: Bool?
    var node: String?
    /// Helpers on or off for this work; nil takes the machine's default.
    var helpers: Bool?
    /// The build box its heavy commands run on; nil is this Mac.
    var buildBox: BuildBox?
    /// Starts the agent in plan mode: a plan before any code.
    var planMode: Bool?
    /// A teammate (a login) to pair with from the start.
    var pair: String?
    /// The sidebar area it starts in, by id; nil is Unsorted.
    var area: String?
    /// Nil takes the execution machine's selected default.
    var agent: String?
    /// Workshop: the agent stops in Needs you with its plan before building.
    var reviewPlan: Bool?
    /// What the agent starts from, when it's more than the summary.
    var handoff: String?
    /// Starts it in the workshop.
    var workshop: Bool?
    /// Gives it a room of its own: it proposes PRs before any is built.
    var project: Bool?
    /// The priority it starts at; nil is the Backlog.
    var priority: String?

    /// Puts it where new work goes in the sidebar's view: Now by priority,
    /// Unsorted by area.
    mutating func place(byPriority: Bool) {
        if byPriority, priority == nil { priority = Priority.now.rawValue }
    }
}

/// Where a work's heavy commands run: a cloud machine at a provider. An
/// empty id, sent in a PATCH, moves them back to this Mac.
struct BuildBox: Codable, Hashable {
    var provider: String
    var id: String
    var name: String?
    /// "local" runs a command on this Mac when the box can't wake; nil
    /// fails it with the reason.
    var fallback: String?

    var title: String { name.nonEmpty ?? id }
    static let thisMac = BuildBox(provider: "", id: "")
    /// Back to a box of its own, made when it needs one.
    static let own = BuildBox(provider: "own", id: "")
}

/// A build box's sync for the works building on it: their ids, the ports
/// forwarded from it, each sync session's state, and commands running.
struct BoxSync: Codable, Hashable {
    var works: [String]?
    var ports: [BoxPort]?
    var health: [SyncHealth]?
    var busy: Int?
}

/// A port the box listens on, forwarded to local on this Mac.
struct BoxPort: Codable, Hashable {
    var remote: Int
    var local: Int
}

/// One sync session's state, as Mutagen reports it.
struct SyncHealth: Codable, Hashable {
    var name: String
    var status: String
    var conflicts: Int?
    var error: String?
    var paused: Bool?
}

/// GET /helpers: the other models a work's agent can hand tasks to through
/// brigade on a machine.
struct Helpers: Codable, Hashable {
    var tools: [HelperTool]
    var roster: [HelperAgent]
    var enabled: Bool
    var allowed: [String]?
    var ready: Bool
    var error: String?

    func tool(_ name: String) -> HelperTool? { tools.first { $0.name == name } }
}

struct HelperTool: Codable, Hashable {
    var name: String
    var title: String
    var installed: Bool
    var loggedIn: Bool?
    var path: String?
    var version: String?
    var outdated: Bool?
    /// brigade's newest release, once the daemon has looked it up.
    var latest: HelperLatest?
}

/// A CLI's newest release, the notes since the installed version (newest
/// first), and how to update: auto when the daemon runs the command itself
/// (mise or cargo), else a command to copy.
struct HelperLatest: Codable, Hashable {
    var version: String
    var newer: Bool
    var notes: [HelperReleaseNote]?
    var url: String?
    var method: String
    var command: String
    var auto: Bool
    var checked: Int64?
}

struct HelperReleaseNote: Codable, Hashable {
    var version: String
    var body: String
}

/// POST /helpers/brigade/update: whether it ran, the version before and
/// after, and on a failure the error and the end of the command's output.
struct HelperUpdate: Codable, Hashable {
    var ran: Bool
    var from: String?
    var version: String?
    var command: String?
    var error: String?
    var output: String?
    var helpers: Helpers
}

struct HelperAgent: Codable, Hashable, Identifiable {
    var name: String
    var description: String?
    var bestFor: String?
    var harness: String?
    var product: String?
    var model: String?
    var free: Bool
    var state: String?
    var running: Int?
    var costPerTask: Double?
    /// ready, busy, limited, not_installed or not_signed_in, from the
    /// daemon; older daemons leave it out.
    var status: String?
    var detail: String?

    var id: String { name }
}

struct WebStatus: Codable, Hashable {
    var enabled: Bool
    var listening: String?
    var urlLocal: String?
    var urlNetwork: String?
    /// The addresses another device may open it on, each with its link,
    /// while it is served.
    var addresses: [WebAddress]?
    var error: String?

    /// The link to give a browser: the network one when it is served.
    var url: String { urlNetwork.nonEmpty ?? urlLocal ?? "" }
}

/// One address the web UI is served on for other devices: an interface
/// (en0) or the configured web.host, and its sign-in link.
struct WebAddress: Codable, Hashable, Identifiable {
    var interface: String
    var host: String
    var url: String

    var id: String { interface + "|" + host }
}

struct NodeInvite: Codable, Hashable {
    var code: String
    var main: String
    var command: String
    var expires: Int64?
    var warning: String?
}

struct Unsaved: Codable, Hashable {
    var repo: String
    var branch: String
    var reason: String
}

/// One entry of a work's output folder.
struct OutputFile: Codable, Hashable {
    var name: String
    var size: Int64
    var modified: Int64
    var dir: Bool?
}

/// Something a work runs at a web address: named by its agent, or found
/// listening in its processes.
struct WorkServer: Codable, Hashable {
    var command: String?
    var folder: String?
    var name: String
    var url: String
    var up: Bool
    var detected: Bool?
}

struct CompleteRefused: Codable {
    var unsaved: [Unsaved]
}

enum JSON {
    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }()
}

extension ChatItem {
    /// When the item was said, from its RFC 3339 `at`.
    var date: Date? { Self.parse(at) }

    static func parse(_ at: String?) -> Date? {
        guard let at else { return nil }
        if let d = plain.date(from: at) { return d }
        return fractional.date(from: at)
    }

    /// An item the app puts in a chat itself, from a daemon's answer,
    /// until the chat's own copy of it comes.
    static func synthetic(id: String, kind: String, at date: Date) -> ChatItem {
        ChatItem(id: id, kind: kind, at: plain.string(from: date))
    }

    /// Made once: a formatter is slow to make, and chat views read times
    /// as they draw. ISO8601DateFormatter is safe to share across threads.
    private static let plain = ISO8601DateFormatter()
    private static let fractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
}

/// A machine Lasagna can run works on (GET /machines).
struct Machine: Codable, Hashable, Identifiable {
    var name: String
    /// "lasagna" (a Mac or server running Lasagna, with Claude and agents)
    /// or "build" (a build box: compute only). Older daemons leave it out.
    var kind: String?
    var version: String?
    var this: Bool?
    var online: Bool
    var lastSeen: Int64?
    var stats: MachineStats?
    /// Set for a cloud machine Lasagna made at a provider.
    var cloud: CloudBox?

    var id: String { cloud?.id ?? name }
    var isThis: Bool { this ?? false }
    /// A build box: compute only, no Claude or Lasagna on it.
    var isBuildBox: Bool { (kind == "build" || cloud != nil) && !isCloudMachine }
    /// A cloud Lasagna machine: a box at a provider, or an SSH host, that
    /// runs agents.
    var isCloudMachine: Bool { cloud?.isLasagnaMachine ?? false }
}

/// A cloud provider (GET /providers). The key itself never comes back.
struct Provider: Codable, Hashable, Identifiable {
    var name: String
    var title: String
    var configured: Bool
    var source: String?
    var ok: Bool
    var error: String?
    var account: String?
    var maxVcpu: Int?
    var maxMemoryGib: Int?
    var pricePerVcpu: Double
    var pricePerGibMem: Double
    /// Disk, billed while a machine is stopped too: per GiB-hour past the
    /// free part. nil when the provider's disk price is unknown.
    var pricePerGibDisk: Double?
    var freeDiskGib: Int?
    var keyUrl: String?
    /// AWS: the chosen profile and region, and whether its sign-in ran
    /// out.
    var profile: String?
    var region: String?
    var needsSignIn: Bool?

    var id: String { name }
    /// Set up and accepted by the provider.
    var ready: Bool { configured && ok }
}

/// One thing a cloud machine needs: a tool or a service, its version and
/// the repo files that said so.
struct Need: Codable, Hashable, Identifiable {
    var kind: String
    var name: String
    var version: String?
    var from: [String]?

    var id: String { kind + "/" + name }
}

/// What the chosen repos need, and the size the scan suggests.
struct ScanResult: Codable, Hashable {
    var needs: [Need]
    var vcpu: Int
    var memoryGib: Int
    var why: String
}

/// POST /machines/new.
struct NewMachineRequest: Codable, Hashable {
    var provider: String
    var name: String
    var repos: [String]
    var needs: [Need]
    var vcpu: Int
    var memoryGib: Int
    var autoStopMinutes: Int
}

/// A cloud machine: where, how big, what it costs, how far it is.
struct CloudBox: Codable, Hashable {
    var id: String
    var provider: String
    var state: String
    var phase: String?
    /// The install's step while installing ("3/6 installing java 21"), and
    /// what it installed once ready.
    var setupStep: String?
    var versions: String?
    /// An action under way (starting, stopping, deleting) since
    /// pendingSince, and the last action's failure.
    var pending: String?
    var pendingSince: Int64?
    var actionError: String?
    var vcpu: Int
    var memoryGib: Int
    var diskGib: Int
    var repos: [String]?
    var pricePerHour: Double
    /// What it costs an hour while stopped (its disk); nil from an older
    /// daemon.
    var stoppedPerHour: Double?
    var costSoFar: Double
    var autoStopMinutes: Int?
    var createdAt: Int64?
    var startedAt: Int64?
    var error: String?
    var logTail: String?
    /// The works building on it, its sync and forwarded ports.
    var sync: BoxSync?
    /// A resize under way, or the last one that failed.
    var resize: BoxResize?
    /// "machine" for a Lasagna machine (agents run there), else "build".
    var role: String?
    /// A machine Lasagna let sleep until it has work.
    var asleep: Bool?
    /// A Lasagna machine's stages, connection and sign-ins.
    var machine: MachineSetup?

    /// A resize is running: the box's other actions wait for it.
    var isResizing: Bool { resize.map { $0.state != "failed" } ?? false }
}

/// A build box being replaced by one of a new size (providers can't resize
/// a box): made, set up, the works moved over, the old box deleted.
struct BoxResize: Codable, Hashable {
    var state: String
    var vcpu: Int
    var memoryGib: Int
    var newId: String?
    var newName: String?
    var step: String?
    var error: String?
    var started: Int64?

    /// What it's doing, for the box's card.
    var label: String {
        let target = "\(vcpu) vCPU, \(memoryGib) GiB"
        switch state {
        case "creating": return "Resizing to \(target): making the new box…"
        case "installing":
            let name = newName ?? "the new box"
            return "Resizing to \(target): setting up \(name)" + (step.map { " (\($0))…" } ?? "…")
        case "moving": return "Resizing to \(target): moving its tasks to \(newName ?? "the new box")…"
        case "deleting": return "Resizing to \(target): deleting the old box…"
        default: return "Resize to \(target) failed: \(error ?? "unknown error")"
        }
    }
}

/// POST /machines/cloud/{provider}/{id}/resize.
struct ResizeRequest: Codable, Hashable {
    var vcpu: Int
    var memoryGib: Int
}

/// GET /build-box/commands: which commands run on a work's build box.
struct BoxCommands: Codable, Hashable {
    var defaults: [HeavyCommand]
    var extra: [String]
    var macOnly: [String]
    /// Every task builds on a box of its own, never on this Mac.
    var everyTask: Bool?
}

/// One of Lasagna's own heavy commands, and whether it's on.
struct HeavyCommand: Codable, Hashable, Identifiable {
    var name: String
    var subcommands: [String]?
    var on: Bool

    var id: String { name }
}

/// POST /build-box/commands.
struct SetBoxCommands: Codable, Hashable {
    var off: [String]
    var extra: [String]
    /// Nil leaves it as it is.
    var everyTask: Bool?
}

/// How much a machine has and uses (GET /machine).
struct MachineStats: Codable, Hashable {
    var name: String
    var version: String?
    var os: String?
    var cores: Int
    var load1: Double
    var load5: Double?
    var memTotal: UInt64
    var memUsed: UInt64
    var memPressure: String?
    var diskFree: UInt64
    var diskTotal: UInt64
    var battery: Battery?
    var works: Int?
    var working: Int?
    var waiting: Int?
    var agents: Int?
    var agentMem: UInt64?
    var room: Int
    var roomReason: String?
    /// The Claude Code its agents launch, and what's wrong with its
    /// install. An older daemon leaves it out.
    var claude: ClaudeInstall?
}

/// A machine's Claude Code: the absolute path its daemon launches, its
/// version, and each problem found (a second install with another version,
/// macOS's quarantine flag) with the command that fixes it.
struct ClaudeInstall: Codable, Hashable {
    var path: String?
    var version: String?
    var issues: [ClaudeIssue]?
}

struct ClaudeIssue: Codable, Hashable {
    var problem: String
    var fix: String
}

struct Battery: Codable, Hashable {
    var onBattery: Bool
    var percent: Int
}

/// A repo in the work dir (GET /repos).
struct RepoName: Codable, Hashable, Identifiable {
    var name: String
    var path: String

    var id: String { name }
}

/// A branch the machine a work moves to already has, with commits origin
/// doesn't: the move stops for it unless it replaces the branch.
struct BranchConflict: Codable, Hashable {
    var repo: String
    var branch: String
    var unpushed: Int
    var log: [String]?
    /// Where it's checked out there, if anywhere.
    var worktree: String?
    /// Why it can't be replaced either, such as uncommitted changes.
    var blocker: String?
}

/// What would stop a move, found before anything is pushed or made.
struct MoveCheck: Codable, Hashable {
    var machine: String
    var conflicts: [BranchConflict]?
}

/// A branch a move replaced, and the local branch its old tip is kept on.
struct BranchBackup: Codable, Hashable {
    var repo: String
    var branch: String
    var backup: String
}
