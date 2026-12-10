import Foundation

/// A teammate: how someone the user works with reviews and writes code,
/// built from what the user's gh login can see (GET /teammates).
struct Teammate: Codable, Hashable, Identifiable {
    var login: String
    var name: String?
    var avatarUrl: String?
    /// A copy of the GitHub avatar is kept by the daemon.
    var avatar: Bool?
    var repos: [String]?
    var since: String?
    var comments: Bool?
    var prs: Bool?
    var readComments: Int?
    var readPrs: Int?
    var capped: String?
    var updated: Int64?
    var asks: [ProfileLine]?
    var style: [ProfileLine]?
    var blocks: [ProfileLine]?
    var areas: [ProfileArea]?
    var build: TeammateBuild?
    var error: String?
    /// org (or nil, from before guests) or guest: from public GitHub.
    var source: String?
    /// A guest's "What they review": PR topics they approve, apart from
    /// the asks their comments make.
    var reviews: [ProfileLine]?
    /// A guest's languages and topics, in place of areas.
    var expertise: [Expertise]?
    /// Where a guest fits the user's repos.
    var fits: [GuestFit]?
    /// strong, medium or thin: how much written review it rests on.
    var strength: String?
    /// Their own replies on their own PRs, left out as noise.
    var filtered: Int?
    /// Why Lasagna suggested them, when added from a suggestion.
    var suggested: String?

    var id: String { login }

    var isGuest: Bool { source == TeammateSource.guest }

    /// "Go, Rust, storage": the first few languages then topics.
    var expertiseLine: String {
        let e = expertise ?? []
        let langs = e.filter { $0.kind == ExpertiseKind.language }.map(\.name)
        let topics = e.filter { $0.kind != ExpertiseKind.language }.map { $0.name.lowercased() }
        return Array((langs + topics).prefix(3)).joined(separator: ", ")
    }

    /// "quill-db/quill, quill-db/quill-go" for a guest's repos.
    var repoList: String { (repos ?? []).joined(separator: ", ") }

    var display: String {
        let n = (name ?? "").trimmingCharacters(in: .whitespaces)
        return n.isEmpty ? login : n
    }

    var firstName: String { display.split(separator: " ").first.map(String.init) ?? login }

    var hasAvatar: Bool { avatar ?? false }
    var isBuilding: Bool { build != nil }
    var isBuilt: Bool { (updated ?? 0) > 0 }
    var hasProfile: Bool { !(asks ?? []).isEmpty || !(style ?? []).isEmpty || !(blocks ?? []).isEmpty }

    /// "84 review comments and 31 PRs".
    var counts: String {
        func n(_ v: Int, _ one: String, _ many: String) -> String { v == 1 ? "1 \(one)" : "\(v) \(many)" }
        return n(readComments ?? 0, "review comment", "review comments") + " and " + n(readPrs ?? 0, "PR", "PRs")
    }

    /// The repos' short names: "billing-service, api".
    var repoNames: String {
        (repos ?? []).map { $0.split(separator: "/").last.map(String.init) ?? $0 }.joined(separator: ", ")
    }

    /// What the profile learns from: "last 12 months · appian-server, api".
    var settings: String {
        var parts = [TeammateRange.short(since)]
        if !repoNames.isEmpty { parts.append(repoNames) }
        if comments == false { parts.append("PRs only") } else if prs == false { parts.append("review comments only") }
        return parts.joined(separator: " · ")
    }

    var updatedDate: Date? { updated.flatMap { $0 > 0 ? Date(timeIntervalSince1970: TimeInterval($0)) : nil } }

    func lines(_ section: String) -> [ProfileLine] {
        switch section {
        case ProfileSection.asks: return asks ?? []
        case ProfileSection.style: return style ?? []
        case ProfileSection.reviews: return reviews ?? []
        default: return blocks ?? []
        }
    }

    static func initials(_ name: String) -> String {
        let parts = name.split(whereSeparator: { $0 == " " || $0 == "-" || $0 == "_" })
        let letters = parts.prefix(2).compactMap(\.first).map { String($0).uppercased() }
        return letters.isEmpty ? "?" : letters.joined()
    }
}

enum ProfileSection {
    static let asks = "asks"
    static let style = "style"
    static let blocks = "blocks"
    /// A guest's "What they review".
    static let reviews = "reviews"
}

enum TeammateSource {
    static let org = "org"
    static let guest = "guest"
    /// Said on every surface a guest shows on.
    static let simulated = "guest · simulated from public reviews"
}

enum ExpertiseKind {
    static let language = "language"
    static let topic = "topic"
}

struct Expertise: Codable, Hashable {
    var name: String
    var kind: String
    var count: Int?
}

struct GuestFit: Codable, Hashable {
    var repo: String
    var why: String
    var fit: Bool
}

/// How much written review a guest rests on.
enum GuestStrength {
    static let strong = "strong"
    static let medium = "medium"
    static let thin = "thin"

    static func label(_ s: String?) -> String {
        switch s {
        case strong: return "Strong"
        case medium: return "Medium"
        case thin: return "Thin"
        default: return "Unknown"
        }
    }
}

struct ProfileLine: Codable, Hashable, Identifiable {
    var id: String
    var text: String
    var count: Int?
    var evidence: [String]?
    /// The user's own edit.
    var mine: Bool?

    var isMine: Bool { mine ?? false }
}

struct ProfileArea: Codable, Hashable {
    var repo: String
    var path: String
    var count: Int
}

struct TeammateBuild: Codable, Hashable {
    var stage: String
    var done: Int
    var total: Int
    var message: String
    var started: Int64?

    /// How far along, 0...1: finding, reading, then Claude.
    var fraction: Double {
        let part = total > 0 ? Double(done) / Double(total) : 0
        switch stage {
        case "comments": return 0.05 + 0.6 * part
        case "prs": return 0.65 + 0.25 * part
        case "claude": return 0.92
        default: return 0.03
        }
    }
}

struct TeammateList: Codable, Hashable {
    var teammates: [Teammate]
}

struct AddTeammate: Codable {
    var login: String
    var repos: [String]
    var since: String
    var comments: Bool
    var prs: Bool
    /// Build from public reviews: a guest. Suggested is the suggestion's
    /// reason, when added from one.
    var guest: Bool? = nil
    var suggested: String? = nil
}

/// POST /teammates/{login}/refresh: what to learn from from now on. Left
/// out (nil) stays as saved; all nil builds it again as it was.
struct RefreshTeammate: Codable, Equatable {
    var repos: [String]?
    var since: String?
    var comments: Bool?
    var prs: Bool?
}

/// The ranges a profile reads back over, for the pickers.
enum TeammateRange {
    static let all: [(tag: String, label: String)] = [("3m", "3 months"), ("6m", "6 months"), ("1y", "1 year"), ("2y", "2 years")]

    /// "last 12 months".
    static func short(_ s: String?) -> String {
        switch s {
        case "3m": return "last 3 months"
        case "1y": return "last 12 months"
        case "2y": return "last 2 years"
        default: return "last 6 months"
        }
    }
}

struct TeammateLookup: Codable, Hashable {
    var login: String
    var name: String?
    var avatarUrl: String?
    var since: String
    var repos: [TeammateRepoHit]
    var reviewed: Int
    var authored: Int
    /// A lookup of public GitHub, for a guest.
    var guest: Bool? = nil
    /// PRs reviewed per calendar year, oldest first.
    var years: [YearCount]? = nil
    var written: Int? = nil
    var strength: String? = nil
    /// The user's org they already review in: a teammate, not a guest.
    var inOrg: String? = nil
}

struct YearCount: Codable, Hashable {
    var year: Int
    var reviewed: Int
}

struct TeammateRepoHit: Codable, Hashable, Identifiable {
    var name: String
    var repo: String
    var reviewed: Int?
    var authored: Int?
    var error: String?
    var written: Int? = nil
    /// Tick it at first; why says so: "the library you use".
    var picked: Bool? = nil
    var why: String? = nil

    var id: String { name }
    var active: Bool { (reviewed ?? 0) + (authored ?? 0) > 0 }
}

struct ProfileEdit: Codable {
    var section: String
    var id: String?
    var text: String?
    var delete: Bool?
}

struct WorkReviewer: Codable, Hashable, Identifiable {
    var login: String
    var name: String?
    var avatar: Bool?
    var source: String
    var why: String

    var id: String { login }
}

struct WorkReviewers: Codable, Hashable {
    var reviewers: [WorkReviewer]
    var removed: [String]?
    /// A suggested guest whose area the work's diff touches.
    var guest: GuestHint? = nil
    /// Why there are none to show for now: a joined machine's work that is
    /// offline, or on a machine to update first.
    var note: String?
}

/// The Details panel's dashed "Suggested: ..." line.
struct GuestHint: Codable, Hashable {
    var login: String
    var name: String?
    var avatarUrl: String?
    var why: String
    var repo: String

    var display: String { (name ?? "").isEmpty ? login : name! }
}

/// Someone worth adding as a guest.
struct GuestSuggestion: Codable, Hashable, Identifiable {
    var login: String
    var name: String?
    var avatarUrl: String?
    var group: String
    var blurb: String?
    var reason: String
    var repo: String?
    var forRepo: String?
    var dep: String?
    var languages: [String]?
    var featured: Bool?
    var reviewed: Int
    var thisYear: Int?
    var strength: String
    var thin: String?

    var id: String { login }
    var display: String { (name ?? "").isEmpty ? login : name! }
    var firstName: String { display.split(separator: " ").first.map(String.init) ?? login }

    /// "Strong · 6,732 reviewed · 2,093 this year"; a medium one says
    /// takes will be lighter.
    var strengthLine: String {
        var parts = [GuestStrength.label(strength), Self.number(reviewed) + " reviewed"]
        if strength == GuestStrength.medium {
            parts[1] += ": takes will be lighter"
        } else if let y = thisYear, y > 0 {
            parts.append(Self.number(y) + " this year")
        }
        return parts.joined(separator: " · ")
    }

    static func number(_ n: Int) -> String {
        let f = NumberFormatter()
        f.numberStyle = .decimal
        return f.string(from: NSNumber(value: n)) ?? "\(n)"
    }
}

enum GuestGroup {
    static let security = "security"
    static let frontend = "frontend"
    static let backend = "backend"
    static let all: [(tag: String, label: String)] = [(security, "Security"), (frontend, "Front end"), (backend, "Back end")]
}

struct GuestSuggestions: Codable, Hashable {
    var suggestions: [GuestSuggestion]
    var thin: [GuestSuggestion]?
    var updated: Int64?
    var running: Bool?
    var note: String?
    var hidden: Bool?
    /// Ready and not shown yet: the sidebar pill and the first-visit banner.
    var new: Bool?

    static let empty = GuestSuggestions(suggestions: [])
}

struct HideSuggestions: Codable { var hidden: Bool }
struct DismissSuggestion: Codable { var repo: String? }

struct SetReviewer: Codable {
    var login: String
    var remove: Bool?
}

/// What a teammate's take reviewed.
enum TakeStage {
    static let plan = "plan"
    static let changes = "changes"
    static let pr = "pr"
    static let message = "message"
}

enum TakeState {
    static let running = "running"
    static let done = "done"
    static let failed = "failed"
    static let fixing = "fixing"
    static let dismissed = "dismissed"
}

/// A teammate's take on a work: its plan, changes or PR, read against
/// their profile ("prereview" chat items).
struct PreReview: Codable, Hashable, Identifiable {
    var id: String
    var work: String
    var stage: String?
    var pr: Int?
    var prUrl: String?
    var excerpt: String?
    var login: String
    var name: String?
    var avatar: Bool?
    var helper: String?
    var state: String
    var findings: [PreReviewFinding]?
    /// "guest" for a guest's take.
    var source: String? = nil
    var explains: [TakeExplain]?
    var fixed: [String]?
    var error: String?
    var created: Int64
    var updated: Int64?

    var display: String {
        let n = (name ?? "").trimmingCharacters(in: .whitespaces)
        return n.isEmpty ? login : n
    }

    var firstName: String { display.split(separator: " ").first.map(String.init) ?? login }

    /// Findings about code get "Fix the checked ones"; about a plan or a
    /// message, "Send to the agent".
    var isCode: Bool { stage == TakeStage.changes || stage == TakeStage.pr }

    /// "on the plan", "on the changes", "on PR #815", "on a message".
    var on: String {
        switch stage {
        case TakeStage.plan: return "on the plan"
        case TakeStage.pr: return pr.map { "on PR #\($0)" } ?? "on the PR"
        case TakeStage.message: return "on a message"
        case TakeStage.changes: return "on the changes"
        default: return ""
        }
    }

    var primaryLabel: String { isCode ? "Fix the checked ones" : "Send to the agent" }

    var isGuest: Bool { source == TeammateSource.guest }
}

struct PreReviewFinding: Codable, Hashable, Identifiable {
    var id: String
    var file: String?
    var line: Int?
    var say: String
    var from: String
    var fromText: String

    /// "billing/retry.go:42", or nothing for a concern about a plan.
    var place: String? {
        guard let f = file, !f.isEmpty else { return nil }
        if let l = line, l > 0 { return "\(f):\(l)" }
        return f
    }
}

struct TakeExplain: Codable, Hashable {
    var url: String
    var file: String?
    var comment: String
    var means: String
}

/// POST /works/{id}/prereview. message is set from a chat message's menu:
/// the take reads exactly that message.
struct StartPreReview: Codable, Equatable {
    var login: String
    var helper: String?
    var message: String?
    var messageId: String?

    /// The request for "Get <name>'s take on this" on a chat message.
    static func on(_ item: ChatItem, as login: String) -> StartPreReview {
        StartPreReview(login: login, message: item.markdown ?? item.text ?? "", messageId: item.id)
    }
}

struct FixFindings: Codable {
    var ids: [String]
}

extension DaemonClient {
    func teammates() async throws -> TeammateList { try await get("/teammates") }
    func lookUpTeammate(_ login: String, since: String) async throws -> TeammateLookup {
        try await get("/teammates/lookup", query: [URLQueryItem(name: "login", value: login), URLQueryItem(name: "since", value: since)])
    }
    func addTeammate(_ req: AddTeammate) async throws -> Teammate { try await call("POST", "/teammates", req) }
    func teammatePath(_ login: String) -> String { "/teammates/" + Self.escape(login) }
    func refreshTeammate(_ login: String, _ req: RefreshTeammate = RefreshTeammate()) async throws -> Teammate {
        try await call("POST", teammatePath(login) + "/refresh", req)
    }
    func stopTeammate(_ login: String) async throws {
        _ = try await send(request("POST", teammatePath(login) + "/stop", body: Data("{}".utf8)))
    }
    func removeTeammate(_ login: String) async throws {
        _ = try await send(request("DELETE", teammatePath(login)))
    }
    func editTeammate(_ login: String, _ e: ProfileEdit) async throws -> Teammate {
        try await call("POST", teammatePath(login) + "/edits", e)
    }
    func lookUpGuest(_ login: String, since: String, repo: String? = nil) async throws -> TeammateLookup {
        var q = [URLQueryItem(name: "login", value: login), URLQueryItem(name: "since", value: since), URLQueryItem(name: "guest", value: "1")]
        if let repo, !repo.isEmpty { q.append(URLQueryItem(name: "repo", value: repo)) }
        return try await get("/teammates/lookup", query: q)
    }
    func guestSuggestions() async throws -> GuestSuggestions { try await get("/teammates/suggestions") }
    func seeSuggestions() async throws -> GuestSuggestions { try await call("POST", "/teammates/suggestions/seen", [String: String]()) }
    func hideSuggestions(_ hidden: Bool) async throws -> GuestSuggestions {
        try await call("POST", "/teammates/suggestions/hide", HideSuggestions(hidden: hidden))
    }
    func refreshSuggestions() async throws -> GuestSuggestions { try await call("POST", "/teammates/suggestions/refresh", [String: String]()) }
    func dismissSuggestion(_ login: String, repo: String? = nil) async throws -> GuestSuggestions {
        try await call("POST", "/teammates/suggestions/" + Self.escape(login) + "/dismiss", DismissSuggestion(repo: repo))
    }
    func avatar(_ login: String) async throws -> Data { try await send(request("GET", teammatePath(login) + "/avatar")) }
    func reviewers(_ id: String) async throws -> WorkReviewers { try await get(work(id) + "/reviewers") }
    func setReviewer(_ id: String, _ r: SetReviewer) async throws -> WorkReviewers {
        try await call("POST", work(id) + "/reviewers", r)
    }
    func startTake(_ id: String, _ req: StartPreReview) async throws -> PreReview {
        try await call("POST", work(id) + "/prereview", req)
    }
    func fixTake(_ id: String, _ pid: String, ids: [String]) async throws -> PreReview {
        try await call("POST", work(id) + "/prereviews/" + Self.escape(pid) + "/fix", FixFindings(ids: ids))
    }
    func dismissTake(_ id: String, _ pid: String) async throws -> PreReview {
        try await call("POST", work(id) + "/prereviews/" + Self.escape(pid) + "/dismiss", [String: String]())
    }
}
