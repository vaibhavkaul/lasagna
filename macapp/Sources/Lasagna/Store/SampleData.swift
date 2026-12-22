import Foundation

/// Example works, chat and prompts, for previews and the snapshot tests
/// that render the app's views to images.
enum SampleData {
    static let now = Date().timeIntervalSince1970

    /// A moment some seconds ago, as the daemon writes times.
    static func ago(_ seconds: Double) -> String {
        ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: now - seconds))
    }

    static let works: [Work] = [
        Work(id: "w-1a2b", summary: "Add rate limits to the public search endpoint", status: Status.needsInput,
             statusDetail: "asks permission: Bash", created: Int64(now - 120),
             tickets: [Ticket(key: "API-318", title: "Rate limit search", status: "In Progress")],
             repos: [WorkRepo(name: "api", branch: "API-318-rate-limit")]),
        Work(id: "w-324c", summary: "Land the four PRs for the billing release", folder: "/work/w-324c", status: Status.idle,
             created: Int64(now - 1440),
             tickets: [Ticket(key: "BIL-77", title: "Billing release", status: "In Review",
                              url: "https://example.atlassian.net/browse/BIL-77")],
             repos: [WorkRepo(name: "billing-service", worktree: "/work/w-324c/billing-service", branch: "BIL-77-release", prs: [
                 PR(number: 812, title: "Prorate plan changes", state: "MERGED", url: "https://github.com/acme/billing-service/pull/812", ci: "passing"),
                 PR(number: 815, title: "Retry failed invoices", state: "OPEN", url: "https://github.com/acme/billing-service/pull/815", ci: "pending"),
                 PR(number: 819, title: "Tax lines on receipts", state: "OPEN", url: "https://github.com/acme/billing-service/pull/819", ci: "passing"),
                 PR(number: 821, title: "Invoice PDF footer", state: "OPEN", draft: true, url: "https://github.com/acme/billing-service/pull/821"),
             ])],
             links: [Link(n: 1, url: "https://docs.google.com/spreadsheets/d/x", title: "Release checklist", kind: "doc"),
                     Link(n: 2, url: "https://claude.ai/artifact/sampleRetryPlan", title: "Webhook retry plan", kind: "artifact"),
                     Link(n: 3, url: "https://acme.atlassian.net/wiki/spaces/ENG/pages/1/Billing+runbook", title: "Billing runbook", kind: "wiki")],
             pinned: true, workflows: 2),
        Work(id: "mini:w-92fa", summary: "BIL-81: address review comments on #815", status: Status.working,
             created: Int64(now - 2460),
             tickets: [Ticket(key: "BIL-81", title: "Invoice retries", status: "In Progress")],
             repos: [WorkRepo(name: "billing-service", branch: "BIL-81-retries")], node: "mini"),
        Work(id: "w-cac8", summary: "Speed up login on the web app", status: Status.idle,
             created: Int64(now - 3 * 3600),
             repos: [WorkRepo(name: "web", worktree: "/work/w-cac8/web", branch: "WEB-142-login"),
                     WorkRepo(name: "api", worktree: "/work/w-cac8/api", branch: "WEB-142-login")],
             buildBox: BuildBox(provider: "daytona", id: "sb-1", name: "crispy-rigatoni")),
        // A work that never edited code: it only tracks PRs in two repos.
        Work(id: "w-7e10", summary: "Merge the release PRs once they're green", status: Status.idle,
             created: Int64(now - 4 * 3600),
             linkedPrs: [PR(repo: "acme/billing-service", number: 822, title: "Release notes", state: "OPEN",
                            url: "https://github.com/acme/billing-service/pull/822", ci: "passing"),
                         PR(number: 4710, title: "Release banner", state: "OPEN",
                            url: "https://github.com/acme/web/pull/4710", ci: "pending")]),
        Work(id: "mini:w-d426", summary: "Nightly cleanup job stopped running", status: Status.idle,
             created: Int64(now - 5 * 3600), node: "mini", offline: true),
    ]

    static let chat: [ChatItem] = [
        ChatItem(id: "c1", kind: ChatKind.user, text: "where are the release PRs at?"),
        ChatItem(id: "c2", kind: ChatKind.tools, tookMs: 23000, calls: [
            ChatCall(tool: "Bash", summary: "gh pr view 815 --json state,reviews", ok: true),
            ChatCall(tool: "Bash", summary: "gh pr checks 819", ok: true),
        ]),
        ChatItem(id: "c3", kind: ChatKind.assistant, markdown: """
        One of the four has merged. Here's where each one stands:

        | PR | Status |
        |---|---|
        | #812 Prorate plan changes | Merged |
        | #815 Retry failed invoices | Approved, CI running |
        | #819 Tax lines on receipts | Needs one more review |
        | #821 Invoice PDF footer | Draft |

        **#815** can merge once CI is green, and #819 is waiting on a code-owner review.
        """),
        ChatItem(id: "c4", kind: ChatKind.note, text: "Running scheduled check (2:50pm)"),
        ChatItem(id: "c5", kind: ChatKind.tools, tookMs: 12000, calls: [
            ChatCall(tool: "Bash", summary: "gh pr checks 815", ok: true),
        ]),
        ChatItem(id: "c6", kind: ChatKind.assistant, markdown: "No new reviews yet. #815's CI moved on: `build` passed and the integration tests are running."),
        ChatItem(id: "c7", kind: ChatKind.user, text: "add the company footer to the invoice PDF while we wait"),
        ChatItem(id: "c8", kind: ChatKind.tools, tookMs: 41000, calls: [
            ChatCall(tool: "Read", summary: "/work/w-324c/billing-service/pdf/invoice.go", ok: true),
            ChatCall(tool: "Edit", summary: "/work/w-324c/billing-service/pdf/invoice.go", ok: true,
                     path: "/work/w-324c/billing-service/pdf/invoice.go", added: 38, removed: 2),
            ChatCall(tool: "Write", summary: "/work/w-324c/billing-service/pdf/footer.go", ok: true,
                     path: "/work/w-324c/billing-service/pdf/footer.go", added: 27, removed: 0),
            ChatCall(tool: "Edit", summary: "/work/w-324c/billing-service/pdf/invoice_test.go", ok: true,
                     path: "/work/w-324c/billing-service/pdf/invoice_test.go", added: 6, removed: 0),
            ChatCall(tool: "Bash", summary: "go test ./pdf/...", ok: true),
        ]),
        ChatItem(id: "c9", kind: ChatKind.assistant, markdown: "The footer is on every invoice page now, with the company address and VAT number. The PDF tests pass."),
    ]

    /// A turn on a work that builds on a box: its heavy commands went there.
    static let routedChat = ChatItem(id: "r1", kind: ChatKind.tools, tookMs: 94_000, calls: [
        ChatCall(tool: "Edit", summary: "/work/w-cac8/web/src/login/session.ts", ok: true,
                 path: "/work/w-cac8/web/src/login/session.ts", added: 12, removed: 4),
        ChatCall(tool: "Bash", summary: "lasagna box exec --work w-cac8 -- 'pnpm test -- src/login'", ok: true),
        ChatCall(tool: "Bash", summary: "git status --short", ok: true),
        ChatCall(tool: "Bash", summary: "lasagna box exec --work w-cac8 -- 'pnpm build'", ok: false, running: true, at: ago(41)),
    ])

    /// The same turn as the daemon marks it now: the transcript keeps the
    /// commands as Claude wrote them, and the calls carry the box (or why
    /// one stayed on this Mac).
    static let markedChat = ChatItem(id: "m1", kind: ChatKind.tools, tookMs: 252_000, calls: [
        ChatCall(tool: "Edit", summary: "/work/w-cac8/web/src/login/session.ts", ok: true,
                 path: "/work/w-cac8/web/src/login/session.ts", added: 12, removed: 4),
        ChatCall(tool: "Bash", summary: "pnpm test -- src/login", ok: true, box: "crispy-rigatoni"),
        ChatCall(tool: "Bash", summary: "pnpm lint", ok: true, box: "crispy-rigatoni"),
        ChatCall(tool: "Bash", summary: "pnpm test && open coverage/index.html", ok: true,
                 local: "it also runs open, which needs this Mac"),
        ChatCall(tool: "Bash", summary: "pnpm build", ok: true, box: "crispy-rigatoni"),
    ])

    /// One routed command still running on the box.
    static let runningOnBox = ChatItem(id: "m2", kind: ChatKind.tools, tookMs: 0, calls: [
        ChatCall(tool: "Bash", summary: "./gradlew test", ok: false, running: true, at: ago(130), box: "crispy-rigatoni"),
    ])

    /// A turn in progress on another machine: a reply, then a subagent
    /// still running, with a long test run under it.
    static let liveChat: [ChatItem] = [
        ChatItem(id: "l1", kind: ChatKind.user, at: ago(568), text: "address the review comments on #815"),
        ChatItem(id: "l2", kind: ChatKind.tools, at: ago(560), tookMs: 21000, calls: [
            ChatCall(tool: "Bash", summary: "gh pr view 815 --comments", ok: true, at: ago(560)),
            ChatCall(tool: "Read", summary: "billing/retry.go", ok: true, at: ago(548)),
        ]),
        ChatItem(id: "l3", kind: ChatKind.assistant, at: ago(530),
                 markdown: "Two comments ask for changes: cap the retry backoff at one hour, and log the invoice id on each attempt. I'll make both, then have a subagent run the slow integration suite."),
        ChatItem(id: "l4", kind: ChatKind.tools, at: ago(520), calls: [
            ChatCall(tool: "Edit", summary: "billing/retry.go", ok: true, at: ago(520), path: "billing/retry.go", added: 12, removed: 3),
            ChatCall(tool: "Agent", summary: "Run the integration suite", ok: false, running: true, at: ago(392),
                     agent: ChatAgent(type: "general-purpose", description: "Run the integration suite", calls: [
                         ChatCall(tool: "Grep", summary: "func TestRetry", ok: true, at: ago(388)),
                         ChatCall(tool: "Bash", summary: "go test -tags integration ./billing/...", ok: false, running: true, at: ago(380)),
                     ], tookMs: 12000, running: true)),
        ]),
    ]

    static let diff = Diff(repos: [RepoDiff(
        repo: "billing-service", branch: "BIL-77-release", base: "origin/main",
        files: [
            FileDiff(path: "pdf/invoice.go", status: "modified", added: 38, removed: 2, hunks: [
                DiffHunk(header: "@@ -41,9 +41,12 @@ func Render(inv Invoice) ([]byte, error) {", oldStart: 41, newStart: 41, lines: [
                    " \tdoc := pdf.New(pdf.A4)",
                    " \tdoc.SetTitle(inv.Number)",
                    "-\tdoc.SetFooter(\"\")",
                    "-\trenderLines(doc, inv.Lines)",
                    "+\tdoc.SetFooterFunc(func(page int) {",
                    "+\t\tfooter(doc, inv.Company, page)",
                    "+\t})",
                    "+\trenderLines(doc, inv.Lines)",
                    "+\trenderTax(doc, inv.TaxLines)",
                    " \treturn doc.Bytes()",
                    " }",
                ]),
            ]),
            FileDiff(path: "pdf/footer.go", status: "added", added: 27, removed: 0, hunks: [
                DiffHunk(header: "@@ -0,0 +1,6 @@", oldStart: 0, newStart: 1, lines: [
                    "+package pdf",
                    "+",
                    "+// footer draws the company's address and VAT number on a page.",
                    "+func footer(doc *Doc, c Company, page int) {",
                    "+\tdoc.Text(c.Address + \" · VAT \" + c.VAT)",
                    "+}",
                ]),
            ]),
            FileDiff(path: "pdf/invoice_test.go", status: "modified", added: 6, removed: 0, hunks: []),
            FileDiff(path: "docs/old-footer.png", status: "deleted", added: 0, removed: 0, binary: true, hunks: []),
        ],
        added: 71, removed: 2, uncommitted: 3, unpushed: 0)])

    static let permission = Prompt(kind: PromptKind.permission, tool: "Bash", input: "gh pr merge 815 --squash --delete-branch",
                                   options: [PromptOption(key: "1", label: "Yes"),
                                             PromptOption(key: "2", label: "Yes, and don't ask again for gh pr merge"),
                                             PromptOption(key: "3", label: "No, and tell Claude what to do differently")],
                                   seen: "s1")

    static let question = Prompt(kind: PromptKind.question, prompt: "Which branch should the fix go on?",
                                 options: [PromptOption(key: "1", label: "BIL-81-retries", description: "The open PR's branch"),
                                           PromptOption(key: "2", label: "A new branch", description: "Stacked on main")],
                                 other: "3", seen: "s2")

    /// A newer release on the stable channel, as GET /updates says.
    static let updateStatus = UpdateStatus(
        current: "v0.4.2", latest: "v0.5.0", name: "v0.5.0",
        notes: """
        ## What's new
        - **Software Update**: Lasagna > Check for Updates… shows what's new and installs it in place.
        - Workflows can now ask before they run.
        - The sidebar foot keeps Completed, Workflows and Machines together.

        ## Fixes
        - A work's chat no longer jumps when an approval arrives.
        - `lasagna update` checks every file before it replaces anything.
        """,
        url: "https://github.com/vaibhavkaul/lasagna/releases/tag/v0.5.0",
        checked: Int64(Date().addingTimeInterval(-25 * 60).timeIntervalSince1970),
        previous: "v0.4.1",
        settings: UpdateSettings(autoCheck: true, autoInstall: false, channel: UpdateSettings.stable))

    static let nodes = [Node(id: "n1", name: "mini", connected: true, version: "v0.3.0", features: ["update", "move"], behind: true),
                        Node(id: "n2", name: "studio", connected: false, version: "v0.2.1")]

    static let machines: [Machine] = [
        Machine(name: "laptop", kind: "lasagna", version: "v0.3.0", this: true, online: true, stats: MachineStats(
            name: "laptop", version: "v0.3.0", os: "darwin/arm64", cores: 12, load1: 4.2, load5: 3.8,
            memTotal: 36 << 30, memUsed: 29 << 30, memPressure: "normal", diskFree: 410 << 30, diskTotal: 994 << 30,
            battery: Battery(onBattery: true, percent: 64), works: 5, working: 2, waiting: 1,
            agents: 3, agentMem: 3 << 30, room: 2, roomReason: "memory 81% used")),
        Machine(name: "mini", kind: "lasagna", version: "v0.3.0", online: true, stats: MachineStats(
            name: "mini", version: "v0.3.0", os: "darwin/arm64", cores: 14, load1: 1.1, load5: 1.4,
            memTotal: 64 << 30, memUsed: 18 << 30, memPressure: "normal", diskFree: 1500 << 30, diskTotal: 1800 << 30,
            works: 2, working: 1, waiting: 0, agents: 2, agentMem: 2 << 30, room: 23)),
        Machine(name: "studio", kind: "lasagna", version: "v0.2.1", online: false, lastSeen: Int64(now - 3 * 3600)),
        Machine(name: "crispy-rigatoni", kind: "build", online: true, cloud: CloudBox(
            id: "sb-1", provider: "daytona", state: "running", phase: "ready",
            versions: "java  temurin-21.0.5\nnode  22.11.0\npnpm  9.12.0\npsql (PostgreSQL) 16.4",
            vcpu: 8, memoryGib: 16, diskGib: 20,
            repos: ["api", "web"], pricePerHour: 0.66, stoppedPerHour: 0.00162, costSoFar: 1.32, autoStopMinutes: 60,
            createdAt: Int64(now - 7200), startedAt: Int64(now - 7200),
            sync: BoxSync(works: ["w-cac8"], ports: [BoxPort(remote: 5173, local: 5173), BoxPort(remote: 8080, local: 8081)],
                          health: [SyncHealth(name: "lasagna-w-cac8-web", status: "Watching for changes"),
                                   SyncHealth(name: "lasagna-w-cac8-api", status: "Watching for changes", conflicts: 1)],
                          busy: 1))),
        Machine(name: "saucy-fusilli", kind: "build", online: true, cloud: CloudBox(
            id: "sb-2", provider: "daytona", state: "running", phase: "installing tools", setupStep: "3/6 installing java 21",
            vcpu: 4, memoryGib: 8, diskGib: 20,
            repos: ["billing-service"], pricePerHour: 0.33, stoppedPerHour: 0.00162, costSoFar: 0, autoStopMinutes: 30,
            createdAt: Int64(now - 120), startedAt: Int64(now - 90))),
    ]

    /// A build box being destroyed: the provider hasn't confirmed yet.
    static let deleting = Machine(name: "molten-ravioli", kind: "build", online: true, cloud: CloudBox(
        id: "sb-3", provider: "daytona", state: "running", phase: "ready", pending: "deleting", pendingSince: Int64(now - 20),
        vcpu: 2, memoryGib: 4, diskGib: 20, repos: ["web"], pricePerHour: 0.17, stoppedPerHour: 0.00162, costSoFar: 0.4,
        autoStopMinutes: 60, createdAt: Int64(now - 3600), startedAt: Int64(now - 3600)))

    /// Daytona, not set up yet.
    static let providersEmpty = [Provider(name: "daytona", title: "Daytona", configured: false, ok: false,
                                          pricePerVcpu: 0.0504, pricePerGibMem: 0.0162, pricePerGibDisk: 0.000108, freeDiskGib: 5,
                                          keyUrl: "https://app.daytona.io/dashboard/keys")]

    /// Daytona, connected.
    static let providersConnected = [Provider(name: "daytona", title: "Daytona", configured: true, source: "file", ok: true,
                                              account: "Sample Org / default", maxVcpu: 16, maxMemoryGib: 32,
                                              pricePerVcpu: 0.0504, pricePerGibMem: 0.0162, pricePerGibDisk: 0.000108, freeDiskGib: 5,
                                              keyUrl: "https://app.daytona.io/dashboard/keys")]

    static let repoNames = [RepoName(name: "api", path: "/code/api"), RepoName(name: "web", path: "/code/web"),
                            RepoName(name: "billing-service", path: "/code/billing-service")]

    static let scan = ScanResult(needs: [
        Need(kind: "tool", name: "node", version: "22", from: ["web/package.json"]),
        Need(kind: "tool", name: "pnpm", version: "9.12.0", from: ["web/package.json"]),
        Need(kind: "tool", name: "java", version: "21", from: ["api/build.gradle.kts"]),
        Need(kind: "tool", name: "gradle", version: "9.1.0", from: ["api/gradle/wrapper/gradle-wrapper.properties"]),
        Need(kind: "service", name: "postgres", version: "16", from: ["web/compose.yaml"]),
    ], vcpu: 8, memoryGib: 16, why: "Gradle or Maven builds want more cores and memory")

    /// The New machine wizard at a step, with the sample scan taken in.
    static func draft(_ step: NewMachineDraft.Step) -> NewMachineDraft {
        var d = NewMachineDraft()
        d.provider = "daytona"
        d.repos = ["api", "web"]
        d.apply(scan, provider: providersConnected[0])
        d.skipped = ["service/postgres"]
        d.name = "crispy-rigatoni"
        d.step = step
        return d
    }

    /// A machine's helpers: brigade and Codex set up, Antigravity's CLI
    /// missing, so neon waits.
    static let helpers = Helpers(
        tools: [HelperTool(name: "brigade", title: "brigade", installed: true, path: "/opt/tools/brigade"),
                HelperTool(name: "codex", title: "Codex CLI", installed: true, loggedIn: true, path: "/opt/tools/codex"),
                HelperTool(name: "agy", title: "Antigravity CLI", installed: false)],
        roster: [HelperAgent(name: "opus", description: "Claude Opus", bestFor: "agentic coding and knowledge work", harness: "claude",
                             product: "Claude Code", model: "opus", free: true, state: "free", costPerTask: 10.04, status: "ready"),
                 HelperAgent(name: "sonnet", description: "Claude Sonnet", bestFor: "well-scoped everyday tasks", harness: "claude",
                             product: "Claude Code", model: "sonnet", free: true, state: "free", costPerTask: 10.02, status: "ready"),
                 HelperAgent(name: "sol", description: "GPT-6.2 Sol", bestFor: "efficient everyday work", harness: "codex",
                             product: "Codex", model: "gpt-6.2-sol", free: true, state: "free", running: 1, costPerTask: 1.01,
                             status: "ready", detail: "1 running"),
                 HelperAgent(name: "astra", description: "GPT-6.2 Astra", bestFor: "hard reasoning and reviews", harness: "codex",
                             product: "Codex", model: "gpt-6.2-astra", free: false, state: "limited until 15:00", costPerTask: 3.4,
                             status: "limited", detail: "until 15:00"),
                 HelperAgent(name: "neon", description: "Gemini 4 Neon", bestFor: "long research across many sources", harness: "agy",
                             product: "Antigravity", model: "gemini-4-neon", free: false, state: "unset_var", costPerTask: 0.62,
                             status: "not_installed")],
        enabled: true, allowed: ["opus", "sol", "astra", "neon"], ready: true)

    /// brigade installed with mise at 0.18.0 while 0.20.0 is out.
    static let oldBrigade = HelperTool(
        name: "brigade", title: "brigade", installed: true, path: "/Users/pat/.local/share/mise/shims/brigade", version: "0.18.0",
        latest: HelperLatest(version: "0.20.0", newer: true,
                             notes: [HelperReleaseNote(version: "0.20.0", body: "- Version 0.20.0\n- Split the orchestrate skill out of the brigade skill"),
                                     HelperReleaseNote(version: "0.19.1", body: "- Version 0.19.1\n- Move astra to a newer model")],
                             method: "mise", command: "mise use -g github:sddamico/brigade@0.20.0", auto: true))

    /// A tool group in which the agent asked two helpers: one done, one
    /// still running.
    static let helperChat = ChatItem(id: "h1", kind: ChatKind.tools, at: ago(300), tookMs: 130_000, calls: [
        ChatCall(tool: "mcp__brigade__run", summary: "sol", ok: true, at: ago(300),
                 helper: ChatHelper(name: "sol", run: "r-7f3a", harness: "codex", model: "gpt-6.2-sol",
                                    task: "Review the invoice retry change for edge cases", status: "done",
                                    reply: "Two things: the retry loop never backs off past the first failure, and a 4xx from the payment provider is retried when it should fail fast. Cap the backoff at an hour and stop on 4xx.",
                                    tookMs: 130_000)),
        ChatCall(tool: "mcp__brigade__run", summary: "astra", ok: true, running: true, at: ago(95),
                 helper: ChatHelper(name: "astra", harness: "codex", task: "Check how other services in the org cap retries",
                                    running: true)),
    ])

    /// A work's commands: Claude's own plus some of the user's, a
    /// project's and a plugin's.
    static let commands: [SlashCommand] = SlashMenu.builtins + [
        SlashCommand(name: "release-checklist", description: "Walk through the release checklist", source: "project"),
        SlashCommand(name: "review-pr", description: "Review a pull request against our conventions", source: "yours"),
        SlashCommand(name: "kit:triage", description: "Triage an alert from the on-call channel", source: "kit"),
        SlashCommand(name: "kit:retro", description: "Draft an incident retro", source: "kit"),
    ]

    /// The heavy-command list as the daemon sends it, with a default
    /// turned off and one added.
    static let boxCommands = BoxCommands(defaults: [
        HeavyCommand(name: "bun", subcommands: ["install", "i", "add", "test", "run", "build", "x"], on: true),
        HeavyCommand(name: "cargo", subcommands: ["build", "test", "check", "run", "clippy", "bench"], on: true),
        HeavyCommand(name: "dotnet", subcommands: ["build", "test", "run", "restore", "publish", "pack"], on: true),
        HeavyCommand(name: "gradle", on: true),
        HeavyCommand(name: "gradlew", on: true),
        HeavyCommand(name: "make", on: false),
        HeavyCommand(name: "npm", subcommands: ["install", "i", "ci", "test", "t", "run", "build"], on: true),
        HeavyCommand(name: "pytest", on: true),
    ], extra: ["just"], macOnly: ["aws", "brew", "claude", "curl", "docker", "gh", "git", "open", "ssh"])

    // MARK: workflows

    static let catalog: WorkflowCatalog = {
        var c = WorkflowCatalog.standard
        c.helpers = ["codex", "sol"]
        c.repos = ["api", "billing-service", "web"]
        c.machines = ["studio", "mini"]
        c.boxes = ["This Mac", "crispy-rigatoni"]
        c.teammates = ["dortiz", "pshah"]
        c.teammateNames = ["dortiz": "Dana Ortiz", "pshah": "Priya Shah"]
        return c
    }()

    static func run(_ id: String, rule: String, name: String, why: String, ref: String, state: String,
                    plan: [String] = [], did: [String] = [], ago seconds: Double) -> WorkflowRun {
        WorkflowRun(id: id, rule: rule, ruleName: name, work: "w-324c", workSummary: "Land the four PRs for the billing release",
                    trigger: "pr_opened", why: why, ref: ref, state: state, plan: plan, did: did,
                    created: Int64(now - seconds))
    }

    /// A Before-PR round on api: Dana flagged two things, Priya none.
    static func beforeRun(_ id: String, phase: String, ago seconds: Double) -> WorkflowRun {
        var r = run(id, rule: "wf-6", name: "Pre-review before PR", why: "the agent went to open a PR", ref: "api",
                    state: phase == "holding" ? "running" : "done", ago: seconds)
        r.trigger = "before_pr"
        r.before = BeforeRound(kind: "pr", repo: "api", phase: phase, takes: [
            BeforeTake(login: "dortiz", name: "Dana Ortiz", state: "done", findings: 2, prereview: "pr-" + id + "-1"),
            BeforeTake(login: "pshah", name: "Priya Shah", state: "done", findings: 0, prereview: "pr-" + id + "-2"),
        ])
        return r
    }

    /// The Before-PR round as the chat shows it: findings sent, then the
    /// fixed PR opened.
    static let beforeChat: [ChatItem] = [beforeRun("wr-12", phase: "sent", ago: 300), beforeRun("wr-13", phase: "fixed", ago: 60)].map { r in
        var i = ChatItem(id: "wf-" + r.id, kind: ChatKind.workflow, at: ago(Double(Int64(now) - r.created)))
        i.workflow = r
        return i
    }

    /// A Before-PR rule being made: two teammates' takes, and the daemon's
    /// note on where it runs.
    static let draftBefore: NewRuleDraft = {
        var w = workflows[0]
        w.id = ""
        w.lastRun = nil
        w.sentence = "before a PR opens on api, get Dana and Priya's take and fix what they find"
        return NewRuleDraft(workflow: w, parts: [
            WorkflowPart(text: "before a PR opens on api", role: "trigger", mapped: true, as: "Before a PR is opened"),
            WorkflowPart(text: "get Dana and Priya's take", role: "action", mapped: true, as: "Get a review profile's take"),
        ], notes: ["Before-PR rules run for works on this Mac."])
    }()

    static let workflows: [Workflow] = {
        func rule(_ id: String, _ name: String, _ trigger: String, status: String? = nil, scope: WorkflowScope = WorkflowScope(),
                  _ actions: [WorkflowAction], ask: Bool = false, on: Bool = true, last: WorkflowRun? = nil) -> Workflow {
            var w = Workflow()
            w.id = id
            w.name = name
            w.on = on
            w.trigger = WorkflowTrigger(kind: trigger, status: status)
            w.scope = scope
            w.actions = actions
            w.askFirst = ask
            w.lastRun = last
            return w
        }
        return [
            rule("wf-6", "Pre-review before PR", "before_pr", scope: WorkflowScope(kind: "repo", value: "api"), [
                WorkflowAction(kind: "prereview", outcome: "fix", teammates: ["dortiz", "pshah"]),
            ], last: beforeRun("wr-11", phase: "sent", ago: 140)),
            rule("wf-1", "Codex review", "pr_opened", [
                WorkflowAction(kind: "review_helper", helper: "codex", outcome: "fix"),
                WorkflowAction(kind: "tell_agent", text: "Fix what Codex found"),
                WorkflowAction(kind: "notify", text: "Codex reviewed {pr}"),
            ], last: run("wr-1", rule: "wf-1", name: "Codex review", why: "a PR was opened (#815)", ref: "billing-service #815",
                         state: "done", ago: 720)),
            rule("wf-5", "Second opinion on ready", "pr_ready", [
                WorkflowAction(kind: "review_helper", helper: "sol", outcome: "comment"),
            ]),
            rule("wf-2", "Fix CI", "checks_failed", [
                WorkflowAction(kind: "tell_agent", text: "Read the failing checks ({ci_failures}) and fix them"),
            ], last: run("wr-2", rule: "wf-2", name: "Fix CI", why: "checks failed (#412)", ref: "web #412", state: "done", ago: 26 * 3600)),
            rule("wf-3", "Ticket to Done on merge", "merged", scope: WorkflowScope(kind: "ticket_prefix", value: "BIL-"), [
                WorkflowAction(kind: "move_ticket", status: "Done"),
                WorkflowAction(kind: "notify", text: "{ticket} is done"),
                WorkflowAction(kind: "unpin"),
            ], on: false),
            rule("wf-4", "Address review comments", "review_comments", scope: WorkflowScope(kind: "repo", value: "billing-service"), [
                WorkflowAction(kind: "tell_agent", text: "Address each review comment and reply on the PR"),
            ], ask: true),
        ]
    }()

    /// A new rule read from a sentence Lasagna can do.
    static let draftOK: NewRuleDraft = {
        var w = workflows.first { $0.id == "wf-1" }!
        w.id = ""
        w.lastRun = nil
        w.sentence = "when a PR opens, have codex review it, tell the agent to fix what it found and let me know"
        return NewRuleDraft(workflow: w, parts: [
            WorkflowPart(text: "when a PR opens", role: "trigger", mapped: true, as: "PR opened"),
            WorkflowPart(text: "have codex review it", role: "action", mapped: true, as: "Review with another agent"),
        ])
    }()

    /// A sentence with a part Lasagna can't do.
    static let draftInvalid: NewRuleDraft = {
        var w = Workflow()
        w.name = "Summarize on mention"
        w.sentence = "when someone mentions me in slack, have the agent summarize the PR thread"
        w.actions = [WorkflowAction(kind: "tell_agent", text: "Summarize the PR thread")]
        return NewRuleDraft(workflow: w, parts: [
            WorkflowPart(text: "when someone mentions me in slack", role: "trigger", mapped: false,
                         reason: "Lasagna doesn't watch Slack.", closest: ["New review comments", "Changes requested"]),
            WorkflowPart(text: "have the agent summarize the PR thread", role: "action", mapped: true, as: "Tell the agent"),
        ], problems: ["part of it isn't something Lasagna can do", "choose a trigger"])
    }()

    static let workflowChat: [ChatItem] = {
        func item(_ r: WorkflowRun) -> ChatItem {
            var i = ChatItem(id: "wf-" + r.id, kind: ChatKind.workflow, at: ago(Double(Int64(now) - r.created)))
            i.workflow = r
            return i
        }
        return [
            ChatItem(id: "a1", kind: ChatKind.assistant, at: ago(70), markdown: "Tests pass and the PR is up: billing-service #815."),
            item(run("wr-7", rule: "wf-1", name: "Codex review", why: "a PR was opened (#815)", ref: "billing-service #815",
                     state: "done", did: ["Asked the agent to have codex review #815",
                                          "Told the agent: \"Fix what Codex found and reply on the PR.\""], ago: 50)),
            ChatItem(id: "a2", kind: ChatKind.assistant, at: ago(30),
                     markdown: "Codex flagged 3 things on #815. Fixing the missing retry header first, then the two test gaps."),
            item({
                var r = run("wr-9", rule: "wf-3", name: "Ticket to Done on merge", why: "the PR was merged (#810)",
                            ref: "billing-service #810", state: "failed", did: [], ago: 40)
                r.error = "Move BIL-77 to Done: acli: no transition to Done from In Review"
                return r
            }()),
            item(run("wr-8", rule: "wf-4", name: "Address review comments", why: "3 new review comments (#815)",
                     ref: "billing-service #815", state: "pending",
                     plan: ["Tell the agent: \"Address each review comment and reply on the PR.\""], ago: 5)),
        ]
    }()

    /// Two areas, with one work left in Unsorted.
    static let areas = Areas(
        areas: [Area(id: "ar-1", name: "Billing release", color: "#f0883e", position: 1),
                Area(id: "ar-2", name: "Web", color: "#4c8dff", position: 2)],
        places: ["w-324c": Place(area: "ar-1", position: 1), "mini:w-92fa": Place(area: "ar-1", position: 2),
                 "w-7e10": Place(area: "ar-1", position: 3), "w-cac8": Place(area: "ar-2", position: 1),
                 "w-1a2b": Place(area: "ar-2", position: 2)])

    @MainActor
    static func store(selected: String = "w-324c", prompt: Prompt? = nil, terminal: Bool = false,
                      providers: [Provider] = providersConnected, extraMachines: [Machine] = []) -> AppStore {
        // Nothing listens there, so nothing reaches a real daemon.
        let s = AppStore(client: DaemonClient(config: DaemonConfig(
            home: FileManager.default.temporaryDirectory.appendingPathComponent("lasagna-sample"),
            addr: "127.0.0.1:9", token: "sample")))
        s.remembersSidebar = false
        s.sidebarCollapsed = false
        s.state.works = works
        s.areas = areas
        for w in works {
            let items = w.id == "w-324c" ? chat : w.id == "mini:w-92fa" ? liveChat : w.id == "w-cac8" ? [routedChat] : []
            s.state.chats[w.id] = ChatThread(items: items, cursor: nil, loaded: true)
        }
        s.agentStates["w-324c"] = AgentState(model: "claude-opus-5-5", mode: PermissionMode.plan)
        s.agentStates["mini:w-92fa"] = AgentState(model: "claude-sonnet-5-5", mode: PermissionMode.acceptEdits)
        s.diffs["w-324c"] = diff
        s.diffs["w-cac8"] = Diff(repos: [
            RepoDiff(repo: "web", branch: "WEB-142-login", base: "origin/main", files: [], added: 54, removed: 19, uncommitted: 2, unpushed: 1),
            RepoDiff(repo: "api", branch: "WEB-142-login", base: "origin/main", files: [], added: 0, removed: 0, uncommitted: 0, unpushed: 0),
        ])
        if let p = prompt { s.state.prompts[selected] = p }
        s.selectedID = selected
        s.connection = .live
        s.nodes = nodes
        s.machines = machines + extraMachines
        s.providers = providers
        s.completedCount = 12
        s.workflows = workflows
        s.workflowsOn = workflows.filter(\.on).count
        s.catalog = catalog
        s.showTerminal = terminal
        for w in works { s.commands[w.id] = commands }
        return s
    }
}

extension SampleData {
    /// Lasagna approvals waiting on three works: a PR, a ticket the agent
    /// stopped waiting on, and a draft PR on a joined machine.
    static let approvals: [Approval] = [
        Approval(id: "a-11", work: "w-324c", kind: ApprovalKind.pr,
                 summary: "Open a PR in billing-service from BIL-77-release: \"[BIL-77] Release notes for the March billing run\"",
                 detail: "needs your OK: open PR in billing-service", created: Int64(now - 300),
                 repo: "billing-service", title: "[BIL-77] Release notes for the March billing run"),
        Approval(id: "a-12", work: "w-cac8", kind: ApprovalKind.ticket,
                 summary: "Create a ticket in WEB: \"Login takes four seconds on a cold cache\"",
                 detail: "needs your OK: create ticket in WEB", created: Int64(now - 200),
                 space: "WEB", title: "Login takes four seconds on a cold cache", later: true),
        Approval(id: "mini:a-3", work: "mini:w-92fa", kind: ApprovalKind.pr,
                 summary: "Open a draft PR in billing-service from BIL-81-retries: \"BIL-81 Retry invoices with backoff\"",
                 detail: "needs your OK: open PR in billing-service", created: Int64(now - 100),
                 repo: "billing-service", title: "BIL-81 Retry invoices with backoff", draft: true),
    ]

    /// The sample store with the first n of those approvals waiting.
    @MainActor static func approvalStore(_ n: Int, selected: String = "w-1a2b") -> AppStore {
        let s = store(selected: selected)
        let waiting = Array(approvals.prefix(n))
        s.state.works = works.map { w in
            var w = w
            let mine = waiting.filter { $0.work == w.id }
            if let first = mine.first {
                w.approvals = mine
                w.status = Status.needsInput
                w.statusDetail = first.detail
            }
            return w
        }
        return s
    }

    /// Settings > Approvals as someone who auto-approves drafts in two repos.
    static let approvalSettings = ApprovalSettings(prs: "drafts", tickets: "ask", repos: ["billing-service", "web"], spaces: ["WEB"])
}

extension AppStore {
    /// The sample store with crispy-rigatoni being resized, for previews.
    func withResizing() -> AppStore {
        machines = machines.map { m in
            guard var box = m.cloud, box.id == "sb-1" else { return m }
            box.resize = BoxResize(state: "installing", vcpu: 8, memoryGib: 32, newId: "sb-9", newName: "al-dente-penne",
                                   step: "3/5 installing java 21")
            var m = m
            m.cloud = box
            return m
        }
        return self
    }
}
