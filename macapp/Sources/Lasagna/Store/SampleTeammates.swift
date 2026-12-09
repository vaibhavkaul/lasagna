import AppKit
import Foundation

/// Made-up teammates for previews and the snapshot tests.
extension SampleData {
    static func line(_ id: String, _ text: String, _ n: Int? = nil, pr: Int = 0, mine: Bool = false) -> ProfileLine {
        ProfileLine(id: id, text: text, count: n,
                    evidence: pr == 0 ? nil : ["https://github.com/acme/billing-service/pull/\(pr)#discussion_r1",
                                               "https://github.com/acme/api/pull/\(pr + 37)#discussion_r2"],
                    mine: mine)
    }

    static let dana = Teammate(
        login: "dortiz", name: "Dana Ortiz", avatar: true, repos: ["acme/billing-service", "acme/api"], since: "6m",
        comments: true, prs: true, readComments: 84, readPrs: 31, updated: Int64(now - 3 * 86400),
        asks: [
            line("a-1", "Log every new error path, with the invoice id", 12, pr: 781, mine: true),
            line("a-2", "Small, single-purpose PRs", 9, pr: 744),
            line("a-3", "Tests for the unhappy path", 8, pr: 802),
            line("a-4", "Cap retries and back off", 5, pr: 790),
            line("a-5", "Say what support will notice in the PR", 3, mine: true),
        ],
        style: [
            line("s-1", "Small PRs, one purpose each; about 180 lines changed on average."),
            line("s-2", "Descriptive names, few comments; comments explain why, not what."),
            line("s-3", "A test per branch, including the failure path."),
            line("s-4", "PR descriptions: what changed, how it was tested, what support will notice."),
        ],
        blocks: [
            line("b-1", "Retries without a cap or backoff", 3, pr: 777),
            line("b-2", "A migration without a statement timeout", 2, pr: 760),
        ],
        areas: [ProfileArea(repo: "acme/billing-service", path: "billing/", count: 40)])

    static let priya = Teammate(
        login: "pshah", name: "Priya Shah", avatar: true, repos: ["acme/api"], since: "6m", comments: true, prs: true,
        readComments: 52, readPrs: 40, updated: Int64(now - 8 * 86400),
        asks: [line("a-6", "Names over comments", 11, pr: 700), line("a-7", "Query in the repository layer", 7, pr: 711),
               line("a-8", "PR says what support will see", 4, pr: 720)],
        style: [line("s-5", "Medium PRs with a migration and its rollback.")], blocks: [], areas: [])

    static let marcus = Teammate(
        login: "mlee", name: "Marcus Lee", avatar: false, repos: ["acme/web"], since: "6m", comments: true, prs: true,
        build: TeammateBuild(stage: "comments", done: 61, total: 140, message: "read 214 review comments in 61 of 140 PRs"))

    static let teammates = [dana, priya, marcus]

    static let lookup = TeammateLookup(login: "dortiz", name: "Dana Ortiz", since: "6m", repos: [
        TeammateRepoHit(name: "billing-service", repo: "acme/billing-service", reviewed: 58, authored: 19),
        TeammateRepoHit(name: "api", repo: "acme/api", reviewed: 26, authored: 12),
        TeammateRepoHit(name: "web", repo: "acme/web", reviewed: 0, authored: 0),
    ], reviewed: 84, authored: 31)

    static let reviewers = WorkReviewers(reviewers: [
        WorkReviewer(login: "dortiz", name: "Dana Ortiz", avatar: true, source: "suggested", why: "owns billing/"),
        WorkReviewer(login: "pshah", name: "Priya Shah", avatar: true, source: "added", why: "you added"),
    ])

    static let takeOnPR = PreReview(
        id: "pr-1", work: "w-324c", stage: "pr", pr: 815, prUrl: "https://github.com/acme/billing-service/pull/815",
        login: "dortiz", name: "Dana Ortiz", avatar: true, state: "done",
        findings: [
            PreReviewFinding(id: "f1", file: "billing/webhooks/retry.go", line: 42,
                             say: "Log the failure before you retry, with the invoice id, so support can find it.",
                             from: "a-1", fromText: "Log every new error path, with the invoice id"),
            PreReviewFinding(id: "f2", file: "billing/webhooks/retry.go", line: 58,
                             say: "This retries forever. Cap it at five tries and back off between them.",
                             from: "b-1", fromText: "Retries without a cap or backoff"),
            PreReviewFinding(id: "f3", file: "billing/webhooks/retry_test.go", line: 12,
                             say: "Add a test for the provider timing out, not just the happy path.",
                             from: "a-3", fromText: "Tests for the unhappy path"),
        ],
        explains: [TakeExplain(url: "https://github.com/acme/billing-service/pull/815#discussion_r9", file: "billing/webhooks/retry.go",
                               comment: "What happens on the sixth try?",
                               means: "She wants a hard cap on attempts and a clear failure state once it's reached.")],
        created: Int64(now - 120))

    static let takeOnPlan = PreReview(
        id: "pr-2", work: "w-324c", stage: "plan", excerpt: "Plan: 1. Add a retry table. 2. A worker that resends failed webhooks. 3. Tests.",
        login: "pshah", name: "Priya Shah", avatar: true, state: "done",
        findings: [
            PreReviewFinding(id: "f1", say: "Where will the retry queries live? Keep them in the repository layer.", from: "a-7",
                             fromText: "Query in the repository layer"),
            PreReviewFinding(id: "f2", say: "What will support see while a webhook is waiting to be resent?", from: "a-8",
                             fromText: "PR says what support will see"),
        ],
        created: Int64(now - 60))

    static func takeItem(_ p: PreReview) -> ChatItem {
        var item = ChatItem(id: "pre-" + p.id, kind: ChatKind.prereview)
        item.at = ago(Double(Int64(now) - p.created))
        item.prereview = p
        return item
    }

    // MARK: guests (made-up people and projects)

    static func gline(_ id: String, _ text: String, _ n: Int? = nil, pr: Int = 0, repo: String = "quill-db/quill") -> ProfileLine {
        ProfileLine(id: id, text: text, count: n,
                    evidence: pr == 0 ? nil : ["https://github.com/\(repo)/pull/\(pr)#discussion_r1"])
    }

    static let mira = Teammate(
        login: "mkovacs", name: "Mira Kovacs", avatar: false, repos: ["quill-db/quill", "quill-db/quill-go"], since: "1y",
        comments: true, prs: true, readComments: 382, readPrs: 50, updated: Int64(now - 2 * 86400),
        asks: [
            gline("a-m1", "A benchmark with every performance claim, before and after numbers in the PR", 38, pr: 2210),
            gline("a-m2", "No allocations in hot loops; reuse buffers", 24, pr: 2198),
            gline("a-m3", "Fuzz tests for anything that parses input", 17, pr: 311, repo: "quill-db/quill-go"),
            gline("a-m4", "Say what happens on a crash halfway through a write", 12, pr: 2087),
        ],
        style: [gline("s-m1", "Small functions with the error path first"), gline("s-m2", "Comments say why, never what"),
                gline("s-m3", "Commit messages with numbers")],
        blocks: [gline("b-m1", "A format change with no migration or version byte", 5, pr: 1990),
                 gline("b-m2", "fsync skipped \"for speed\" without a flag", 3, pr: 2032)],
        areas: [],
        source: "guest",
        reviews: [gline("r-m1", "Storage format and WAL changes, often approved after one round", 61, pr: 2240),
                  gline("r-m2", "Compaction and memory tuning PRs, many approved without a comment", 44, pr: 2251),
                  gline("r-m3", "Go client API additions in quill-go", 19, pr: 318, repo: "quill-db/quill-go")],
        expertise: [Expertise(name: "Go", kind: "language", count: 120), Expertise(name: "Rust", kind: "language", count: 64),
                     Expertise(name: "Storage engines", kind: "topic"), Expertise(name: "Performance", kind: "topic"),
                     Expertise(name: "Crash safety", kind: "topic")],
        fits: [GuestFit(repo: "billing-service", why: "Go, write path, crash safety", fit: true),
               GuestFit(repo: "api", why: "Go, hot loops", fit: true),
               GuestFit(repo: "web", why: "TypeScript, UI", fit: false)],
        strength: "strong", filtered: 27)

    static let tomas = Teammate(
        login: "treyes", name: "Tomas Reyes", avatar: false, repos: ["ripplefs/ripple"], since: "2y", comments: true, prs: true,
        readComments: 41, readPrs: 12, updated: Int64(now - 6 * 86400),
        asks: [gline("a-t1", "Errors wrapped with context", 9, pr: 88, repo: "ripplefs/ripple"),
               gline("a-t2", "Small interfaces", 5, pr: 91, repo: "ripplefs/ripple")],
        style: [], blocks: [], areas: [], source: "guest",
        expertise: [Expertise(name: "Go", kind: "language", count: 30), Expertise(name: "File systems", kind: "topic")],
        strength: "thin")

    static let hanaBuilding = Teammate(
        login: "hsato", name: "Hana Sato", avatar: false, repos: ["petal-js/petal-query"], since: "1y", comments: true, prs: true,
        build: TeammateBuild(stage: "comments", done: 72, total: 160, message: "read 180 of about 400 review comments"),
        source: "guest", suggested: "Because web uses @petal/query")

    static var miraReady: Teammate {
        var t = mira
        t.updated = Int64(now - 60)
        return t
    }

    static let guestSuggestions = GuestSuggestions(suggestions: [
        GuestSuggestion(login: "wkestrel", name: "Wren Kestrel", group: "security", blurb: "supply chain, packaging",
                        reason: "Because ledger-api is Python: reviews in pipkit/pipkit", repo: "pipkit/pipkit", forRepo: "acme/ledger-api",
                        languages: ["Python", "Rust"], reviewed: 6732, thisYear: 2093, strength: "strong"),
        GuestSuggestion(login: "dnair", name: "Devi Nair", group: "security", blurb: "package index security",
                        reason: "Because ledger-api installs from the package index: reviews in pipkit/warehouse", repo: "pipkit/warehouse",
                        reviewed: 2640, strength: "strong"),
        GuestSuggestion(login: "icarrow", name: "Ian Carrow", group: "security", blurb: "HTTP, TLS",
                        reason: "Featured pick for security reviews", featured: true, reviewed: 2178, strength: "strong"),
        GuestSuggestion(login: "hsato", name: "Hana Sato", group: "frontend", blurb: "Petal Query",
                        reason: "Because web uses @petal/query", repo: "petal-js/petal-query", forRepo: "acme/web", dep: "@petal/query",
                        languages: ["TypeScript"], reviewed: 2850, thisYear: 1314, strength: "strong"),
        GuestSuggestion(login: "okafor-dev", name: "Ade Okafor", group: "frontend", blurb: "TypeScript lint",
                        reason: "Because web is TypeScript", languages: ["TypeScript"], reviewed: 6958, thisYear: 1771, strength: "strong"),
        GuestSuggestion(login: "lvogel", name: "Lena Vogel", group: "frontend", blurb: "UI compilers",
                        reason: "Featured pick: reviews in sprig/sprig and on agent workflows", featured: true, reviewed: 423, strength: "medium"),
        GuestSuggestion(login: "jmarlow", name: "Jonah Marlow", group: "backend", blurb: "Kotlin, HTTP clients",
                        reason: "Because billing-service is Kotlin and uses fetchkit", repo: "squarepeg/fetchkit", forRepo: "acme/billing-service",
                        dep: "com.squarepeg:fetchkit", languages: ["Kotlin"], reviewed: 7966, thisYear: 714, strength: "strong"),
        GuestSuggestion(login: "mabbot", name: "Mara Abbot", group: "backend", blurb: "Terraform providers",
                        reason: "Because infra is Terraform", languages: ["HCL"], reviewed: 2036, thisYear: 326, strength: "strong"),
        GuestSuggestion(login: "sruiz", name: "Sol Ruiz", group: "backend", blurb: "Python web framework",
                        reason: "Because ledger-api uses fastweb", repo: "fastweb/fastweb", forRepo: "acme/ledger-api", dep: "fastweb",
                        languages: ["Python"], reviewed: 1062, thisYear: 371, strength: "strong"),
    ], thin: [
        GuestSuggestion(login: "kblum", name: "Kai Blum", group: "backend", blurb: "query DSL", reason: "", reviewed: 88, strength: "thin",
                        thin: "reviews in issues"),
        GuestSuggestion(login: "pfern", name: "Pia Fern", group: "security", blurb: "Go crypto", reason: "", reviewed: 243, strength: "thin",
                        thin: "reviews on Gerrit"),
    ], updated: Int64(now - 86400), new: true)

    static let guestLookup = TeammateLookup(login: "mkovacs", name: "Mira Kovacs", since: "1y", repos: [
        TeammateRepoHit(name: "quill", repo: "quill-db/quill", reviewed: 210, authored: 41, written: 318, picked: true),
        TeammateRepoHit(name: "quill-go", repo: "quill-db/quill-go", reviewed: 38, authored: 9, written: 64, picked: true),
        TeammateRepoHit(name: "bench-notes", repo: "mkovacs/bench-notes", reviewed: 0, authored: 12, written: 0),
    ], reviewed: 248, authored: 62, guest: true,
        years: [YearCount(year: 2018, reviewed: 410), YearCount(year: 2019, reviewed: 520), YearCount(year: 2020, reviewed: 60),
                YearCount(year: 2021, reviewed: 12), YearCount(year: 2022, reviewed: 8), YearCount(year: 2023, reviewed: 20),
                YearCount(year: 2024, reviewed: 90), YearCount(year: 2025, reviewed: 230), YearCount(year: 2026, reviewed: 260)],
        written: 382, strength: "strong")

    static let suggestedLookup = TeammateLookup(login: "hsato", name: "Hana Sato", since: "1y", repos: [
        TeammateRepoHit(name: "petal-query", repo: "petal-js/petal-query", reviewed: 640, authored: 22, written: 280, picked: true,
                        why: "the library you use"),
        TeammateRepoHit(name: "lantern", repo: "lanternhq/lantern", reviewed: 210, authored: 3, written: 120, picked: true,
                        why: "most reviews this year"),
        TeammateRepoHit(name: "petal-devtools", repo: "petal-js/petal-devtools", reviewed: 40, authored: 8, written: 12),
    ], reviewed: 890, authored: 33, guest: true,
        years: [YearCount(year: 2022, reviewed: 300), YearCount(year: 2023, reviewed: 820), YearCount(year: 2024, reviewed: 1100),
                YearCount(year: 2025, reviewed: 1250), YearCount(year: 2026, reviewed: 1314)],
        written: 412, strength: "strong")

    static let inOrgLookup = TeammateLookup(login: "pnguyen", name: "Pat Nguyen", since: "1y", repos: [
        TeammateRepoHit(name: "billing-service", repo: "acme/billing-service", reviewed: 44, authored: 10),
    ], reviewed: 44, authored: 10, guest: true, written: 120, strength: "strong", inOrg: "acme")

    static var hanaSuggestion: GuestSuggestion { guestSuggestions.suggestions[3] }

    /// The sample store with teammates, guests and suggestions.
    @MainActor static func withGuests(_ s: AppStore, building: Bool = false, ready: Bool = false) -> AppStore {
        _ = withTeammates(s)
        s.teammates = [dana, priya, ready ? miraReady : mira, tomas] + (building ? [hanaBuilding] : [])
        s.catalog.guests = ["mkovacs", "treyes"]
        s.suggestions = guestSuggestions
        if !ready { s.seenReady.insert("mkovacs") }
        s.reviewers["w-cac8"] = WorkReviewers(reviewers: [], guest: GuestHint(login: "hsato", name: "Hana Sato",
                                                                             why: "this changes usePetalQuery calls", repo: "acme/web"))
        return s
    }

    /// A made-up avatar: a soft gradient with a head and shoulders.
    static func avatarImage(_ a: NSColor, _ b: NSColor) -> NSImage {
        NSImage(size: NSSize(width: 96, height: 96), flipped: false) { r in
            NSGradient(starting: a, ending: b)?.draw(in: r, angle: 60)
            NSColor.white.withAlphaComponent(0.85).setFill()
            NSBezierPath(ovalIn: NSRect(x: 33, y: 46, width: 30, height: 30)).fill()
            NSBezierPath(ovalIn: NSRect(x: 18, y: -10, width: 60, height: 50)).fill()
            return true
        }
    }

    static var avatars: [String: NSImage] {
        ["dortiz": avatarImage(.systemPurple, .systemPink), "pshah": avatarImage(.systemTeal, .systemGreen)]
    }

    /// The sample store with teammates, their avatars and a work's
    /// reviewers.
    @MainActor static func withTeammates(_ s: AppStore) -> AppStore {
        s.teammates = teammates
        s.avatars = avatars
        s.reviewers["w-324c"] = reviewers
        return s
    }
}
