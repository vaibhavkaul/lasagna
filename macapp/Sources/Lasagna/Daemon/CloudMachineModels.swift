import Foundation

// Cloud Lasagna machines: a box at a provider (Daytona, AWS) or a host from
// ~/.ssh/config that runs agents, not only builds. The daemon's types are
// in internal/api/lasagnamachines.go and the AWS ones in internal/api/api.go;
// docs/cloud-machines.md and docs/aws-provider.md list the calls.

/// Roles, stages and their states, as the daemon names them.
enum MachineRole {
    static let build = "build"
    static let machine = "machine"
}

enum StageName {
    static let install = "install"
    static let connect = "connect"
    static let signIn = "signin"
    static let repos = "repos"
    static let claude = "claude"
    static let check = "check"
    static let all = [install, connect, signIn, repos, claude, check]
}

enum StageState {
    static let pending = "pending"
    static let running = "running"
    static let waiting = "waiting"
    static let done = "done"
    static let failed = "failed"
}

/// One stage of a box becoming a Lasagna machine.
struct MachineStage: Codable, Hashable, Identifiable {
    var name: String
    var state: String
    /// What it's doing now ("3/8 installing Claude Code"), and what it found
    /// once done ("tmux 3.5a, claude 2.1.348").
    var step: String?
    var detail: String?
    var error: String?
    /// The end of its output when it failed.
    var logTail: String?
    var started: Int64?
    var ended: Int64?

    var id: String { name }
}

/// A Lasagna machine's own state: its stages, connection, sleep and
/// sign-ins (GET /machines/cloud/{p}/{id}/machine).
struct MachineSetup: Codable, Hashable {
    var provider: String
    var id: String
    var name: String
    var stages: [MachineStage]
    var node: String?
    var connected: Bool
    var transport: String?
    var transportUp: Bool
    var transportError: String?
    var systemd: Bool?
    var sleepMinutes: Int
    var canSleep: Bool
    var asleep: Bool
    var lastBusy: Int64?
    var signin: MachineSignIns
    var repos: [String]?
    var claude: [String]?
    var checks: [MachineCheck]?

    func stage(_ name: String) -> MachineStage? { stages.first { $0.name == name } }

    /// The stage under way, waiting on the person or failed: the first
    /// that isn't done.
    var current: MachineStage? { stages.first { $0.state != StageState.done } }
    var ready: Bool { stages.allSatisfy { $0.state == StageState.done } }
    var failed: MachineStage? { stages.first { $0.state == StageState.failed } }
}

struct MachineSignIns: Codable, Hashable {
    var github: SignIn
    var claude: SignIn
}

/// Sign-in states.
enum SignInState {
    static let signedOut = "signed-out"
    static let waiting = "waiting"
    static let signedIn = "signed-in"
    static let failed = "failed"
}

/// One sign-in on a machine. While waiting, GitHub's has the device code to
/// enter at url; Claude's has the url to open, and the code its page shows
/// goes back with sendClaudeCode.
struct SignIn: Codable, Hashable {
    var state: String
    var code: String?
    var url: String?
    var account: String?
    /// "device", "web" or "token".
    var via: String?
    var error: String?

    var isSignedIn: Bool { state == SignInState.signedIn }
    var isWaiting: Bool { state == SignInState.waiting }
}

/// One setup check run on the machine. Optional ones don't hold it back.
struct MachineCheck: Codable, Hashable, Identifiable {
    var name: String
    var ok: Bool
    var optional: Bool?
    var detail: String?
    var fix: String?

    var id: String { name }
}

/// POST /machines/lasagna: make a box a Lasagna machine. One of id (a box
/// or sandbox in the account), alias (an SSH host) or new is set.
struct MakeMachine: Codable, Hashable {
    var provider: String
    var id: String?
    var alias: String?
    var new: NewMachineRequest?
    var sleepMinutes: Int?
    /// An SSH host's key, as the person confirmed it: Lasagna pins it and
    /// requires it on every connection.
    var hostKey: String?
}

/// GET /machines/adoptable: a box in a provider's account that can become a
/// Lasagna machine: a Lasagna build box, or a sandbox made elsewhere.
struct AdoptableBox: Codable, Hashable, Identifiable {
    var provider: String
    var id: String
    var name: String
    var state: String
    var vcpu: Int
    var memoryGib: Int
    var diskGib: Int
    var lasagna: Bool?
    var role: String?
    /// Loses its disk on a stop: can't be adopted.
    var ephemeral: Bool?
    var pricePerHour: Double
}

/// GET /machines/ssh-hosts: an alias in ~/.ssh/config.
struct SSHHostOption: Codable, Hashable, Identifiable {
    var alias: String
    var host: String
    var user: String?
    var port: Int
    var proxy: Bool?
    var added: Bool?
    /// Its ssh port answered just now; nil when it wasn't tried (behind a
    /// proxy).
    var reachable: Bool?

    var id: String { alias }
}

/// POST /machines/ssh-hosts/hostkey: the key an SSH host shows now, for
/// the person to check before it's added. Pinned says Lasagna already pins
/// this key; changed says it pins a different one.
struct SSHHostKey: Codable, Hashable {
    var alias: String
    var key: String
    var type: String
    var fingerprint: String
    var pinned: Bool?
    var changed: Bool?
}

/// GET /machines/repo-options: a repo on this Mac, with the secrets it could
/// take along to a machine.
struct RepoOption: Codable, Hashable, Identifiable {
    var name: String
    var origin: String?
    var gitCrypt: Bool?
    var unlocked: Bool?
    var envFiles: [String]?

    var id: String { name }
}

/// POST .../machine/repos.
struct MachineRepos: Codable, Hashable {
    var repos: [MachineRepo]
}

struct MachineRepo: Codable, Hashable {
    var name: String
    var gitCryptKey: Bool?
    var envFiles: [String]?
}

/// One thing in ~/.claude that a machine can get. default is never set for
/// one with a secret or a path on this Mac.
struct ClaudeItem: Codable, Hashable, Identifiable {
    var id: String
    var kind: String
    var name: String
    var detail: String?
    var hasSecret: Bool?
    var macPath: Bool?
    var `default`: Bool
    var size: Int64?
}

struct ClaudeInventory: Codable, Hashable {
    var items: [ClaudeItem]
}

/// Kinds of Claude setup item.
enum ClaudeKind {
    static let claudeMD = "claude-md"
    static let skill = "skill"
    static let agent = "agent"
    static let command = "command"
    static let plugin = "plugin"
    static let permissions = "permissions"
    static let mcp = "mcp"
    static let hook = "hook"
}

struct StartSignIn: Codable, Hashable {
    var token: String?
    var tokenKind: String?
}

// MARK: - AWS

/// GET /providers/aws/profiles: one profile from ~/.aws.
struct AWSProfile: Codable, Hashable, Identifiable {
    var name: String
    /// "sso", "keys", "role", "process" or "unknown".
    var kind: String
    var region: String?
    var ssoSession: String?
    var ssoRole: String?
    var signedIn: Bool?
    /// Until when an SSO sign-in is good (Unix seconds).
    var expires: Int64?
    var roleName: String?
    var through: String?

    var id: String { name }
}

/// Where AWS machines go: PUT /providers/aws, and the body of the check
/// calls.
struct AWSSettings: Codable, Hashable {
    var profile: String
    var region: String?
    var subnetId: String?
    var ami: String?
    var arch: String?
    var ssm: Bool?
    var instanceProfile: String?
    var sshUser: String?
    var tags: [String: String]?
}

/// POST /providers/aws/check: who a profile acts as.
struct AWSIdentity: Codable, Hashable {
    var account: String
    var alias: String?
    var principal: String?
    var region: String
}

enum PermStatus {
    static let ok = "ok"
    static let warn = "warn"
    static let blocked = "blocked"
}

struct AWSPerm: Codable, Hashable, Identifiable {
    var id: String
    var title: String
    var status: String
    var detail: String?
}

/// POST /providers/aws/perms.
struct AWSPermReport: Codable, Hashable {
    var perms: [AWSPerm]
    var requiredTags: [String]?
    var useSsm: Bool?
    var policy: String
}

struct AWSVPC: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
    var cidr: String
    var `default`: Bool?
    var subnets: [AWSSubnet]
}

struct AWSSubnet: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
    var zone: String
    var cidr: String
    var `public`: Bool?
    var `default`: Bool?
}

/// POST /providers/aws/sso.
struct AWSSSOSetup: Codable, Hashable {
    var profile: String
    var session: String?
    var startUrl: String
    var ssoRegion: String
    var accountId: String
    var roleName: String
    var region: String?
}

/// POST /providers/aws/keys. Lasagna writes them to ~/.aws/credentials and
/// never sends them back.
struct AWSKeys: Codable, Hashable {
    var accessKeyId: String
    var secretAccessKey: String
    var sessionToken: String?
    var region: String?
}

struct AWSSignInStarted: Codable, Hashable {
    var started: Bool
    var output: String?
}

// MARK: - Client

extension DaemonClient {
    func machinePath(_ provider: String, _ id: String) -> String {
        "/machines/cloud/" + Self.escape(provider) + "/" + Self.escape(id) + "/machine"
    }

    func makeLasagnaMachine(_ req: MakeMachine) async throws -> MachineSetup { try await call("POST", "/machines/lasagna", req) }
    func adoptableBoxes() async throws -> [AdoptableBox] { (try await get("/machines/adoptable") as [AdoptableBox]?) ?? [] }
    func sshHosts() async throws -> [SSHHostOption] { (try await get("/machines/ssh-hosts") as [SSHHostOption]?) ?? [] }
    func sshHostKey(_ alias: String) async throws -> SSHHostKey {
        try await call("POST", "/machines/ssh-hosts/hostkey", ["alias": alias])
    }
    func repoOptions() async throws -> [RepoOption] { (try await get("/machines/repo-options") as [RepoOption]?) ?? [] }
    func claudeInventory() async throws -> ClaudeInventory { try await get("/machines/claude-setup") }
    func resumeMachine(_ provider: String, _ id: String) async throws -> MachineSetup {
        try await call("POST", machinePath(provider, id) + "/resume", [String: String]())
    }
    func wakeMachine(_ provider: String, _ id: String) async throws -> MachineSetup {
        var req = request("POST", machinePath(provider, id) + "/wake", body: Data("{}".utf8))
        req.timeoutInterval = 300
        return try JSON.decoder.decode(MachineSetup.self, from: try await send(req))
    }
    func sleepMachineNow(_ provider: String, _ id: String, force: Bool = false) async throws -> MachineSetup {
        var req = request("POST", machinePath(provider, id) + "/sleep-now",
                          query: force ? [URLQueryItem(name: "force", value: "1")] : [], body: Data("{}".utf8))
        req.timeoutInterval = 180
        return try JSON.decoder.decode(MachineSetup.self, from: try await send(req))
    }
    func setMachineSleep(_ provider: String, _ id: String, minutes: Int) async throws -> MachineSetup {
        try await call("PUT", machinePath(provider, id) + "/sleep", ["sleep_minutes": minutes])
    }
    func machineSignIns(_ provider: String, _ id: String, probe: Bool = false) async throws -> MachineSignIns {
        try await get(machinePath(provider, id) + "/signin", query: probe ? [URLQueryItem(name: "probe", value: "1")] : [])
    }
    /// Starts GitHub's or Claude's sign-in on the box; with a token, signs
    /// in with it. The token goes to the box only.
    func startSignIn(_ provider: String, _ id: String, tool: String, _ req: StartSignIn = StartSignIn()) async throws -> SignIn {
        var r = request("POST", machinePath(provider, id) + "/signin/" + tool, body: try JSON.encoder.encode(req))
        r.timeoutInterval = 120
        return try JSON.decoder.decode(SignIn.self, from: try await send(r))
    }
    func sendClaudeCode(_ provider: String, _ id: String, code: String) async throws -> SignIn {
        var r = request("POST", machinePath(provider, id) + "/signin/claude/code", body: try JSON.encoder.encode(["code": code]))
        r.timeoutInterval = 120
        return try JSON.decoder.decode(SignIn.self, from: try await send(r))
    }
    func cloneRepos(_ provider: String, _ id: String, _ req: MachineRepos) async throws -> MachineSetup {
        try await call("POST", machinePath(provider, id) + "/repos", req)
    }
    func copyClaude(_ provider: String, _ id: String, items: [String]) async throws -> MachineSetup {
        try await call("POST", machinePath(provider, id) + "/claude-setup", ["items": items])
    }
    func fixMachineCheck(_ provider: String, _ id: String, name: String) async throws -> MachineSetup {
        try await call("POST", machinePath(provider, id) + "/check/fix", ["name": name])
    }

    // AWS

    func awsProfiles() async throws -> [AWSProfile] { (try await get("/providers/aws/profiles") as [AWSProfile]?) ?? [] }
    func awsSignIn(profile: String) async throws -> AWSSignInStarted { try await call("POST", "/providers/aws/signin", ["profile": profile]) }

    /// Starts a profile's sign-in in the browser, then lists the profiles
    /// every 3 s, handing each list over, until the profile is signed in or
    /// 3 minutes pass. Cancelling the task stops it.
    func awsSignIn(profile: String, onProfiles: @MainActor ([AWSProfile]) -> Void) async throws {
        _ = try await awsSignIn(profile: profile)
        for _ in 0..<60 {
            try await Task.sleep(for: .seconds(3))
            if let p = try? await awsProfiles() {
                await onProfiles(p)
                if p.first(where: { $0.name == profile })?.signedIn == true { return }
            }
        }
    }
    func awsSetupSSO(_ req: AWSSSOSetup) async throws -> AWSProfile { try await call("POST", "/providers/aws/sso", req) }
    func awsPasteKeys(_ req: AWSKeys) async throws -> AWSProfile { try await call("POST", "/providers/aws/keys", req) }
    func awsCheck(_ s: AWSSettings) async throws -> AWSIdentity { try await call("POST", "/providers/aws/check", s) }
    func awsPermissions(_ s: AWSSettings) async throws -> AWSPermReport {
        var r = request("POST", "/providers/aws/perms", body: try JSON.encoder.encode(s))
        r.timeoutInterval = 120
        return try JSON.decoder.decode(AWSPermReport.self, from: try await send(r))
    }
    func awsNetworks(profile: String, region: String?) async throws -> [AWSVPC] {
        var q = [URLQueryItem(name: "profile", value: profile)]
        if let region, !region.isEmpty { q.append(URLQueryItem(name: "region", value: region)) }
        return (try await get("/providers/aws/networks", query: q) as [AWSVPC]?) ?? []
    }
    func setAWS(_ s: AWSSettings) async throws -> Provider { try await call("PUT", "/providers/aws", s) }
    func awsSettings() async throws -> AWSSettings { try await get("/providers/aws") }
}

// MARK: - What the app shows

extension CloudBox {
    /// A Lasagna machine (agents run there), not only a build box.
    var isLasagnaMachine: Bool { role == MachineRole.machine }
    var isAsleep: Bool { asleep ?? machine?.asleep ?? false }
    /// Destroy was pressed and the daemon is signing it out and deleting
    /// it; it stays so until the box is gone, whichever page is open.
    var isDestroying: Bool { pending == "deleting" || state == "deleting" }
}

/// Words and numbers for cloud machines, in one place.
enum CloudMachineFormat {
    /// "Daytona", "AWS", "SSH".
    static func provider(_ name: String) -> String {
        switch name {
        case "aws": return "AWS"
        case "ssh": return "SSH"
        case "daytona": return "Daytona"
        default: return name.capitalized
        }
    }

    /// "$0.27 an hour while awake".
    static func perHourAwake(_ p: Double) -> String { String(format: "$%.2f an hour while awake", p) }

    /// How long a machine at a provider takes to wake.
    static func wakeTime(_ provider: String) -> String { provider == "aws" ? "about a minute" : "about 30s" }

    static func stageTitle(_ name: String) -> String {
        switch name {
        case StageName.install: return "Install Lasagna, tmux, git, gh and Claude Code"
        case StageName.connect: return "Connect back to this Mac"
        case StageName.signIn: return "Sign in to GitHub and Claude"
        case StageName.repos: return "Clone your repos"
        case StageName.claude: return "Copy your Claude setup"
        case StageName.check: return "Check it like lasagna setup would"
        default: return name.capitalized
        }
    }

    /// What a stage that hasn't started yet will do.
    static func stageHint(_ name: String, transport: String?) -> String {
        switch name {
        case StageName.install: return "At this Mac's versions"
        case StageName.connect:
            return transport == "relay" ? "Through the provider's SSH link, nothing opened to the internet"
                : "An ssh tunnel this Mac opens, nothing opened to the internet"
        case StageName.signIn: return "Sign-ins of its own, approved in this Mac's browser"
        case StageName.repos: return "The repos you pick, with the secrets you tick"
        case StageName.claude: return "The parts of ~/.claude you tick"
        case StageName.check: return "Then it takes work"
        default: return ""
        }
    }

    /// "Asleep", "Waking…", "Becoming a Lasagna machine", "Ready".
    static func status(_ box: CloudBox, waking: Bool = false) -> String {
        if box.isDestroying { return "Destroying…" }
        if waking { return "Waking…" }
        if box.isAsleep { return "Asleep" }
        guard let m = box.machine else { return BoxStatus.short(box) }
        if m.failed != nil { return "Setup stopped" }
        if !m.ready { return m.current?.state == StageState.waiting ? "Waiting on you" : "Becoming a Lasagna machine" }
        if !m.connected { return "Not connected" }
        return "Ready"
    }

    static func dot(_ box: CloudBox, waking: Bool = false) -> Providers.Dot {
        if waking || box.isDestroying { return .warn }
        if box.isAsleep { return .unknown }
        guard let m = box.machine else { return BoxStatus.dot(box) }
        if m.failed != nil || m.current?.state == StageState.waiting { return .warn }
        return m.ready && m.connected ? .ok : .warn
    }

    /// "13 min left", from a GitHub device code shown at started, which
    /// lasts 15 minutes.
    static func expiresIn(since started: Date?, now: Date = Date()) -> String {
        guard let started else { return "The code expires in 15 minutes." }
        let left = max(0, 15 * 60 - Int(now.timeIntervalSince(started)))
        if left == 0 { return "The code has expired: start again." }
        let m = (left + 59) / 60
        return "The code expires in \(m) minute\(m == 1 ? "" : "s")."
    }

    /// "SSO", "keys", "role", "process".
    static func awsKind(_ k: String) -> String {
        switch k {
        case "sso": return "SSO"
        case "keys": return "keys"
        case "role": return "role"
        case "process": return "process"
        default: return "other"
        }
    }

    /// "SSO · Admin · us-east-1 · signed in, 7h left".
    static func awsLine(_ p: AWSProfile, now: Date = Date()) -> String {
        var parts: [String] = []
        switch p.kind {
        case "sso":
            parts.append("SSO")
            if let r = p.ssoRole { parts.append(r) }
        case "keys": parts.append("Access keys")
        case "role": parts.append("Role" + (p.through.map { ", through \($0)" } ?? ""))
        case "process": parts.append("Credential helper")
        default: break
        }
        if let r = p.region { parts.append(r) }
        if p.kind == "sso" {
            if p.signedIn == true, let e = p.expires {
                let h = Int((Double(e) - now.timeIntervalSince1970) / 3600)
                parts.append(h >= 1 ? "signed in, \(h)h left" : "signed in, under an hour left")
            } else {
                parts.append(p.signedIn == true ? "signed in" : "signed out")
            }
        }
        return parts.joined(separator: " · ")
    }

    /// An SSO profile whose sign-in ran out or never happened.
    static func needsSignIn(_ p: AWSProfile) -> Bool { p.kind == "sso" && p.signedIn != true }

    /// "dev-42.internal, through a proxy · admin" for an SSH host.
    static func sshLine(_ h: SSHHostOption) -> String {
        var s = h.host
        if h.port != 22 && h.port != 0 { s += ":\(h.port)" }
        if h.proxy == true { s += ", through a proxy" }
        if let u = h.user, !u.isEmpty { s += " · " + u }
        return s
    }
}
