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
                             say: "Dana usually asks for the failure to be logged before a retry, with the invoice id, so support can find it.",
                             from: "a-1", fromText: "Log every new error path, with the invoice id"),
            PreReviewFinding(id: "f2", file: "billing/webhooks/retry.go", line: 58,
                             say: "This retries forever. Dana's reviews ask for a cap of about five tries with backoff between them.",
                             from: "b-1", fromText: "Retries without a cap or backoff"),
            PreReviewFinding(id: "f3", file: "billing/webhooks/retry_test.go", line: 12,
                             say: "Dana usually asks for a test of the provider timing out, not just the happy path.",
                             from: "a-3", fromText: "Tests for the unhappy path"),
        ],
        explains: [TakeExplain(url: "https://github.com/acme/billing-service/pull/815#discussion_r9", file: "billing/webhooks/retry.go",
                               comment: "What happens on the sixth try?",
                               means: "Read with her profile: a hard cap on attempts and a clear failure state once it's reached.")],
        created: Int64(now - 120))

    static let takeOnPlan = PreReview(
        id: "pr-2", work: "w-324c", stage: "plan", excerpt: "Plan: 1. Add a retry table. 2. A worker that resends failed webhooks. 3. Tests.",
        login: "pshah", name: "Priya Shah", avatar: true, state: "done",
        findings: [
            PreReviewFinding(id: "f1", say: "Priya usually asks where queries live, and keeps them in the repository layer.", from: "a-7",
                             fromText: "Query in the repository layer"),
            PreReviewFinding(id: "f2", say: "Priya's reviews often ask what support will see while a webhook waits to be resent.", from: "a-8",
                             fromText: "PR says what support will see"),
        ],
        created: Int64(now - 60))

    static func takeItem(_ p: PreReview) -> ChatItem {
        var item = ChatItem(id: "pre-" + p.id, kind: ChatKind.prereview)
        item.at = ago(Double(Int64(now) - p.created))
        item.prereview = p
        return item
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
