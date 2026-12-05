import AppKit
import Foundation
@testable import Lasagna

/// A big, made-up workload for the performance tests: 200 works across
/// this Mac and two joined machines, one work with a 5,000-item chat (mixed
/// Markdown, code blocks, tool groups with box pills, takes and workflow
/// cards), 10 teammates with avatars and 20 workflow rules.
enum StressFixture {
    static let longID = "w-0000"
    static let machines = ["", "mini", "studio"]
    static let now = Date().timeIntervalSince1970

    static func ago(_ s: Double) -> String {
        ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: now - s))
    }

    static let repoNames = ["api", "web", "billing-service", "search", "mobile", "infra", "docs", "payments"]
    static let words = ["rate limits", "login flow", "invoice retries", "search ranking", "push tokens", "cache warmup",
                        "billing export", "webhook backoff", "audit log", "session expiry", "tax lines", "CSV import"]
    static let statuses = [Status.idle, Status.working, Status.needsInput, Status.idle, Status.idle, Status.ended]

    static let works: [Work] = (0..<200).map { i in
        let node = machines[i % 3]
        let local = "w-\(String(format: "%04d", i))"
        let id = node.isEmpty ? local : node + ":" + local
        let repo = repoNames[i % repoNames.count]
        var w = Work(id: id, summary: "Fix \(words[i % words.count]) in \(repo) (\(i))", status: statuses[i % statuses.count],
                     created: Int64(now - Double(i * 600)))
        w.folder = node.isEmpty ? "/work/\(local)" : nil
        w.repos = [WorkRepo(name: repo, worktree: node.isEmpty ? "/work/\(local)/\(repo)" : nil, branch: "TK-\(100 + i)-fix",
                            prs: i % 4 == 0 ? [PR(number: 1000 + i, title: "Fix \(words[i % words.count])", state: "OPEN",
                                                  url: "https://example.com/acme/\(repo)/pull/\(1000 + i)", ci: "passing")] : nil)]
        if i % 3 == 0 { w.tickets = [Ticket(key: "TK-\(100 + i)", title: words[i % words.count].capitalized, status: "In Progress")] }
        w.node = node.isEmpty ? nil : node
        if i % 7 == 0 { w.pinned = true }
        if i % 5 == 0 { w.workflows = 2 }
        if i == 0 {
            w.status = Status.working
            w.buildBox = BuildBox(provider: "daytona", id: "sb-1", name: "crispy-rigatoni")
        }
        return w
    }

    static let markdowns = [
        """
        Here's the plan for the **rate limiter**:

        1. Add a token bucket per API key.
        2. Return `429` with a `Retry-After` header.
        3. Cover the edge cases in tests.

        ```go
        func (b *Bucket) Take() bool {
            b.mu.Lock()
            defer b.mu.Unlock()
            b.refill(time.Now())
            if b.tokens < 1 {
                return false
            }
            b.tokens--
            return true
        }
        ```

        That keeps the hot path to one lock.
        """,
        """
        The tests pass. Where each PR stands:

        | PR | Status | CI |
        |---|---|---|
        | #812 | Merged | passing |
        | #815 | Open | pending |
        | #819 | Open | passing |

        > One review comment is still open on #815.
        """,
        "Done: the retry now backs off at most an hour, and each attempt logs the invoice id.",
        """
        ### What changed

        - `billing/retry.go`: cap the backoff
        - `billing/retry_test.go`: a test for the cap
        - `docs/billing.md`: a note on retries

        Run `go test ./billing/...` to check.
        """,
    ]

    static func item(_ n: Int) -> ChatItem {
        let id = "s\(n)"
        let at = ago(Double(5000 - n) * 20)
        switch n % 10 {
        case 0:
            return ChatItem(id: id, kind: ChatKind.user, at: at, text: "Next: handle the \(words[n % words.count]) case (\(n)).")
        case 1, 4, 7:
            var calls = [
                ChatCall(tool: "Read", summary: "billing/retry.go", ok: true, at: at),
                ChatCall(tool: "Edit", summary: "billing/retry.go", ok: true, at: at, path: "/work/w-0000/billing/retry.go",
                         added: n % 13, removed: n % 5),
                ChatCall(tool: "Bash", summary: "go test ./billing/...", ok: true, at: at, box: "crispy-rigatoni"),
            ]
            if n % 20 == 1 { calls.append(ChatCall(tool: "Bash", summary: "open coverage.html", ok: true, local: "it opens a browser")) }
            return ChatItem(id: id, kind: ChatKind.tools, at: at, tookMs: Int64(1000 + n * 7), calls: calls)
        case 9 where n % 50 == 9:
            var item = ChatItem(id: id, kind: ChatKind.prereview, at: at)
            var p = SampleData.takeOnPR
            p.id = "take-\(n)"
            p.work = longID
            p.login = teammates[n % teammates.count].login
            p.name = teammates[n % teammates.count].name
            item.prereview = p
            return item
        case 9 where n % 50 == 19:
            var item = ChatItem(id: id, kind: ChatKind.workflow, at: at)
            var r = SampleData.workflowChat[1].workflow!
            r.id = "run-\(n)"
            r.work = longID
            item.workflow = r
            return item
        case 9 where n % 50 == 29:
            return ChatItem(id: id, kind: ChatKind.note, at: at, text: "Running scheduled task")
        default:
            return ChatItem(id: id, kind: ChatKind.assistant, at: at, markdown: markdowns[n % markdowns.count] + "\n\n(\(n))")
        }
    }

    static let longChat: [ChatItem] = (0..<5000).map(item)

    static let teammates: [Teammate] = (0..<10).map { i in
        var t = SampleData.dana
        t.login = "mate\(i)"
        t.name = ["Ana", "Ben", "Cleo", "Dev", "Eli", "Fay", "Gus", "Hana", "Ivo", "Jun"][i] + " Example"
        return t
    }

    static var avatars: [String: NSImage] {
        let colours: [NSColor] = [.systemPurple, .systemPink, .systemTeal, .systemGreen, .systemOrange, .systemBlue]
        var out: [String: NSImage] = [:]
        for (i, t) in teammates.enumerated() {
            out[t.login] = SampleData.avatarImage(colours[i % colours.count], colours[(i + 1) % colours.count])
        }
        return out
    }

    static let workflows: [Workflow] = (0..<20).map { i in
        var w = SampleData.workflows[i % SampleData.workflows.count]
        w.id = "wf-s\(i)"
        w.name += " \(i)"
        return w
    }

    /// The store with the whole workload, the long work selected.
    @MainActor static func store(selected: String = longID) -> AppStore {
        let s = SampleData.store(selected: selected)
        s.state.works = works
        s.state.chats = [:]
        for w in works {
            let items: [ChatItem] = w.id == longID ? longChat : (0..<12).map { item($0) }
            s.state.chats[w.id] = ChatThread(items: items, cursor: nil, loaded: true)
        }
        s.state.prompts = [:]
        s.teammates = teammates
        s.avatars = avatars
        s.reviewers[longID] = WorkReviewers(reviewers: [
            WorkReviewer(login: "mate1", name: "Ben Example", avatar: true, source: "suggested", why: "owns billing/"),
        ])
        s.workflows = workflows
        s.workflowsOn = workflows.filter(\.on).count
        s.nodes = SampleData.nodes + [Node(id: "n2", name: "studio", connected: true, features: ["update", "move", "takes"])]
        s.selectedID = selected
        for w in works { s.commands[w.id] = SampleData.commands }
        return s
    }

    // MARK: events

    static func chatEvent(_ n: Int, work: String = longID) -> Event {
        var ev = Event(type: "chat")
        ev.id = work
        ev.items = [ChatItem(id: "live-\(n)", kind: ChatKind.assistant, at: ago(0), markdown: markdowns[n % markdowns.count])]
        return ev
    }

    /// A tool group that grows: the same id with one more call.
    static func growEvent(_ n: Int, work: String = longID) -> Event {
        var ev = Event(type: "chat")
        ev.id = work
        let calls = (0...n % 6).map { k in ChatCall(tool: "Bash", summary: "go test ./pkg\(k)/...", ok: true, box: "crispy-rigatoni") }
        ev.items = [ChatItem(id: "grow-\(n / 6)", kind: ChatKind.tools, at: ago(0), tookMs: 1000, calls: calls)]
        return ev
    }

    static func statusEvent(_ n: Int) -> Event {
        var ev = Event(type: "status")
        ev.id = works[(n * 7 + 3) % works.count].id
        ev.status = n % 2 == 0 ? Status.working : Status.idle
        ev.detail = n % 2 == 0 ? "running tests" : nil
        return ev
    }

    /// A mixed burst like a busy agent's: chat lines, growing tool groups
    /// and status changes across works.
    static func burst(_ count: Int = 200) -> [Event] {
        (0..<count).map { n in
            switch n % 4 {
            case 0: chatEvent(10_000 + n)
            case 1, 2: growEvent(n)
            default: statusEvent(n)
            }
        }
    }
}
