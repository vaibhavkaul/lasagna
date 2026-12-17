import Foundation

/// Cloud Lasagna machines for previews and snapshots: zesty-orzo at
/// Daytona (ready and asleep), al-dente at AWS (waiting on its GitHub
/// sign-in), devbox over SSH (ready), and tangy-farfalle (stopped at its
/// Repos stage). Names, accounts and numbers are made up.
extension SampleData {
    static func stages(done: Int, then state: String = StageState.waiting, step: String? = nil,
                       error: String? = nil, log: String? = nil) -> [MachineStage] {
        StageName.all.enumerated().map { i, n in
            if i < done { return MachineStage(name: n, state: StageState.done, started: Int64(now - 600), ended: Int64(now - 300)) }
            if i == done { return MachineStage(name: n, state: state, step: step, error: error, logTail: log, started: Int64(now - 60)) }
            return MachineStage(name: n, state: StageState.pending)
        }
    }

    static let signedIn = MachineSignIns(github: SignIn(state: SignInState.signedIn, account: "dana-codes", via: "device"),
                                         claude: SignIn(state: SignInState.signedIn, account: "dana@example.com", via: "link"))

    static let orzo = Machine(name: "zesty-orzo", kind: "lasagna", version: "v0.4.0", online: false, lastSeen: Int64(now - 40 * 60),
                              cloud: CloudBox(
        id: "sb-7", provider: "daytona", state: "stopped", phase: "ready", vcpu: 4, memoryGib: 8, diskGib: 20,
        repos: ["billing-service"], pricePerHour: 0.27, stoppedPerHour: 0.00162, costSoFar: 2.41,
        createdAt: Int64(now - 3 * 86400), role: MachineRole.machine, asleep: true,
        machine: MachineSetup(provider: "daytona", id: "sb-7", name: "zesty-orzo", stages: stages(done: 6), node: "n3",
                              connected: false, transport: "relay", transportUp: false, sleepMinutes: 30, canSleep: true,
                              asleep: true, lastBusy: Int64(now - 40 * 60), signin: signedIn,
                              repos: ["billing-service", "web"], claude: ["claude-md", "skills", "permissions", "plugins"])))

    static let alDente = Machine(name: "al-dente", kind: "lasagna", version: "v0.4.0", online: true, cloud: CloudBox(
        id: "i-0a1b2c3d4e5f60718", provider: "aws", state: "running", phase: "ready", vcpu: 4, memoryGib: 16, diskGib: 50,
        pricePerHour: 0.17, stoppedPerHour: 0.0055, costSoFar: 0.08, createdAt: Int64(now - 420),
        role: MachineRole.machine,
        machine: MachineSetup(provider: "aws", id: "i-0a1b2c3d4e5f60718", name: "al-dente", stages: stages(done: 2), node: "n5",
                              connected: true, transport: "tunnel", transportUp: true, sleepMinutes: 30, canSleep: true,
                              asleep: false, signin: MachineSignIns(
                                  github: SignIn(state: SignInState.waiting, code: "4F2C-9A1D", url: "https://github.com/login/device"),
                                  claude: SignIn(state: SignInState.signedOut)))))

    static let devbox = Machine(name: "devbox", kind: "lasagna", version: "v0.4.0", online: true, stats: MachineStats(
        name: "devbox", version: "v0.4.0", os: "linux/amd64", cores: 16, load1: 0.4, load5: 0.6,
        memTotal: 64 << 30, memUsed: 9 << 30, memPressure: "normal", diskFree: 300 << 30, diskTotal: 500 << 30,
        works: 1, working: 0, waiting: 0, agents: 1, agentMem: 1 << 30, room: 9),
        cloud: CloudBox(id: "devbox", provider: "ssh", state: "running", phase: "ready", vcpu: 16, memoryGib: 64, diskGib: 500,
                        pricePerHour: 0, costSoFar: 0, role: MachineRole.machine,
                        machine: MachineSetup(provider: "ssh", id: "devbox", name: "devbox", stages: stages(done: 6), node: "n4",
                                              connected: true, transport: "tunnel", transportUp: true, systemd: true,
                                              sleepMinutes: 0, canSleep: false, asleep: false, signin: signedIn,
                                              repos: ["api"], claude: ["claude-md"])))

    static let farfalle = Machine(name: "tangy-farfalle", kind: "lasagna", version: "v0.4.0", online: true, cloud: CloudBox(
        id: "sb-9", provider: "daytona", state: "running", phase: "ready", vcpu: 2, memoryGib: 4, diskGib: 20,
        pricePerHour: 0.17, stoppedPerHour: 0.00162, costSoFar: 0.03, createdAt: Int64(now - 900), role: MachineRole.machine,
        machine: MachineSetup(provider: "daytona", id: "sb-9", name: "tangy-farfalle",
                              stages: stages(done: 3, then: StageState.failed, step: "cloning web",
                                             error: "git clone web failed: Repository not found. Is GitHub signed in as someone who can see acme/web?",
                                             log: "Cloning into '/root/work/api'...\ndone.\nCloning into '/root/work/web'...\nremote: Repository not found.\nfatal: repository 'https://github.com/acme/web.git/' not found"),
                              node: "n6", connected: true, transport: "relay", transportUp: true, sleepMinutes: 30, canSleep: true,
                              asleep: false, signin: signedIn)))

    static let cloudNodes = [Node(id: "n3", name: "zesty-orzo", connected: false, version: "v0.4.0"),
                             Node(id: "n4", name: "devbox", connected: true, version: "v0.4.0"),
                             Node(id: "n5", name: "al-dente", connected: true, version: "v0.4.0")]

    /// A work on zesty-orzo, which is asleep.
    static let orzoWork = Work(id: "zesty-orzo:w-5b1e", summary: "Retry failed invoices with backoff", status: Status.idle,
                               created: Int64(now - 2 * 3600),
                               repos: [WorkRepo(name: "billing-service", branch: "BIL-90-retry-backoff")],
                               node: "zesty-orzo", offline: true)

    /// The sample store with the cloud machines, their nodes and a work on
    /// the sleeping one; waking marks zesty-orzo as waking.
    @MainActor
    static func cloudStore(selected: String = "w-324c", waking: Bool = false, providers: [Provider] = providersConnected + [aws]) -> AppStore {
        let s = store(selected: selected, providers: providers, extraMachines: [orzo, alDente, devbox, farfalle])
        s.nodes = nodes + cloudNodes
        s.state.works.insert(orzoWork, at: 2)
        s.state.chats[orzoWork.id] = ChatThread(items: [
            ChatItem(id: "o1", kind: ChatKind.user, text: "Retry failed invoices with backoff"),
            ChatItem(id: "o2", kind: ChatKind.assistant, markdown: "I'll add exponential backoff to the invoice retry job, capped at an hour, and a test for it."),
        ], cursor: nil, loaded: true)
        if waking { s.wakingMachines.insert("zesty-orzo") }
        return s
    }

    /// AWS through the experiments profile.
    static let aws = Provider(name: "aws", title: "AWS", configured: true, source: "profile", ok: true,
                              account: "Experiments (1234…7890)", pricePerVcpu: 0, pricePerGibMem: 0,
                              profile: "experiments", region: "us-east-1")

    static let awsProfiles = [
        AWSProfile(name: "experiments", kind: "sso", region: "us-east-1", ssoSession: "acme", ssoRole: "Admin", signedIn: true,
                   expires: Int64(now + 7.4 * 3600)),
        AWSProfile(name: "personal", kind: "keys", region: "us-west-2"),
        AWSProfile(name: "prod-readonly", kind: "sso", region: "us-east-1", ssoSession: "acme", ssoRole: "ReadOnly", signedIn: false),
        AWSProfile(name: "sandbox", kind: "role", region: "us-east-1", roleName: "LasagnaSandbox", through: "personal"),
    ]

    static let awsIdentity = AWSIdentity(account: "1234…7890", alias: "Experiments", principal: "Admin role, through SSO", region: "us-east-1")

    static let awsPerms = AWSPermReport(perms: [
        AWSPerm(id: "instances", title: "Start, stop and delete instances", status: PermStatus.ok),
        AWSPerm(id: "tags", title: "Tag what it makes", status: PermStatus.ok),
        AWSPerm(id: "ssm", title: "Session Manager", status: PermStatus.ok, detail: "Reach the box with no open port. Lasagna will use it."),
        AWSPerm(id: "ingress", title: "Open port 22 to your IP", status: PermStatus.warn,
                detail: "Blocked by your organisation. Not needed with Session Manager."),
    ], requiredTags: ["cost-center", "owner"], useSsm: true, policy: "{\n  \"Version\": \"2012-10-17\"\n}")

    static let awsVPCs = [
        AWSVPC(id: "vpc-0de1", name: "default", cidr: "172.31.0.0/16", default: true, subnets: [
            AWSSubnet(id: "subnet-0aa1", name: "default-1a", zone: "us-east-1a", cidr: "172.31.0.0/20", public: true, default: true),
        ]),
        AWSVPC(id: "vpc-0b22", name: "dev", cidr: "10.20.0.0/16", subnets: [
            AWSSubnet(id: "subnet-0bb2", name: "dev-private-1a", zone: "us-east-1a", cidr: "10.20.1.0/24", public: false),
        ]),
    ]

    static let sshHosts = [
        SSHHostOption(alias: "devbox", host: "dev-42.internal", user: "dana", port: 22, proxy: true, added: true),
        SSHHostOption(alias: "hetzner", host: "203.0.113.7", user: "root", port: 22, reachable: true),
        SSHHostOption(alias: "old-ci", host: "198.51.100.20", port: 22, reachable: false),
    ]

    static let repoOptions = [
        RepoOption(name: "billing-service", origin: "github.com/acme/billing-service", gitCrypt: true, unlocked: true, envFiles: [".env"]),
        RepoOption(name: "web", origin: "github.com/acme/web", envFiles: [".env.local"]),
        RepoOption(name: "api", origin: "github.com/acme/api", gitCrypt: true, unlocked: false),
    ]

    static let claudeItems = [
        ClaudeItem(id: "claude-md", kind: ClaudeKind.claudeMD, name: "CLAUDE.md", detail: "~/.claude/CLAUDE.md, 4 KB", default: true),
        ClaudeItem(id: "skills", kind: ClaudeKind.skill, name: "Skills, agents and commands", detail: "6 skills, 2 agents, 3 commands", default: true),
        ClaudeItem(id: "plugins", kind: ClaudeKind.plugin, name: "Plugins", detail: "2 plugins, installed from their marketplaces", default: true),
        ClaudeItem(id: "permissions", kind: ClaudeKind.permissions, name: "Permissions", detail: "allow and deny rules from settings.json", default: true),
        ClaudeItem(id: "mcp:issue-tracker", kind: ClaudeKind.mcp, name: "MCP server: issue-tracker", detail: "API key in ISSUE_TRACKER_TOKEN",
                   hasSecret: true, default: false),
        ClaudeItem(id: "hooks", kind: ClaudeKind.hook, name: "Hooks", detail: "2 hooks call /Users/… scripts",
                   macPath: true, default: false),
    ]

    static let adoptable = [
        AdoptableBox(provider: "daytona", id: "sb-31", name: "dana-scratch", state: "started", vcpu: 2, memoryGib: 4, diskGib: 10, pricePerHour: 0.17),
        AdoptableBox(provider: "daytona", id: "sb-32", name: "demo-box", state: "stopped", vcpu: 4, memoryGib: 8, diskGib: 20, ephemeral: true, pricePerHour: 0.33),
    ]

    /// The wizard's sample answers.
    static let wizardPreview = NewMachinePreview(profiles: awsProfiles, identity: awsIdentity, perms: awsPerms, vpcs: awsVPCs,
                                                 hosts: sshHosts, repoOptions: repoOptions, claude: claudeItems)

    /// The wizard at a step, for a Lasagna machine at a provider.
    static func machineDraft(_ step: NewMachineDraft.Step, provider: String = "daytona") -> NewMachineDraft {
        var d = draft(step)
        d.provider = provider
        d.role = MachineRole.machine
        d.name = provider == "aws" ? "al-dente" : "zesty-orzo"
        d.repoChoices = ["billing-service": RepoChoice(on: true, gitCryptKey: true, envFiles: [".env"]), "web": RepoChoice(on: true)]
        d.takeRepoChoices()
        d.claude = ClaudeSetupChecklist.defaults(claudeItems)
        if provider == "aws" {
            d.aws = AWSSettings(profile: "experiments", region: "us-east-1", ssm: true, tags: ["cost-center": "platform", "owner": "dana"])
            d.awsChecked = true
            d.vcpu = 4
            d.memoryGib = 16
        } else if provider == "ssh" {
            d.sshHost = "hetzner"
            d.sshHostKey = SSHHostKey(alias: "hetzner", key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGxhc2FnbmEtc2FtcGxlLWtleS1ub3QtcmVhbC0wMDAw",
                                      type: "ssh-ed25519", fingerprint: "SHA256:k3vQ0sampleSampleSampleSampleSample0pastaXY")
        }
        return d
    }
}
