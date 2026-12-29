import SwiftUI

/// The New machine wizard's state, kept apart from its views so it can be
/// tested: where the machine comes from, what it's for, the choices so far,
/// and what each step needs before it can go on.
struct NewMachineDraft: Equatable {
    enum Step: Int, CaseIterable {
        case provider, purpose, access, account, host, repos, needs, size, review

        var title: String {
            switch self {
            case .provider: "Where"
            case .purpose: "What for"
            case .access: "Access"
            case .account: "Account"
            case .host: "Host"
            case .repos: "Repos"
            case .needs: "Needs"
            case .size: "Size"
            case .review: "Review"
            }
        }
    }

    var step: Step = .provider
    /// "daytona", "aws" or "ssh".
    var provider: String?
    /// A build box or a Lasagna machine. A box you can SSH to is always a
    /// machine.
    var role = MachineRole.build
    private(set) var agent: RemoteMachineAgent = .claude
    private(set) var agents: Set<RemoteMachineAgent> = [.claude]
    var developerTools: Set<DeveloperTool> = []
    var repos: Set<String> = []
    var needs: [Need] = []
    var skipped: Set<String> = []
    var scanned: ScanResult?
    var vcpu = 2
    var memoryGib = 4
    var name = ""
    var autoStopMinutes = 60
    var sleepMinutes = 60
    var applySecurityUpdates = true
    /// AWS: the profile and where its machines go, and whether the account
    /// check found nothing blocking.
    var aws = AWSSettings(profile: "")
    var awsChecked = false
    /// SSH: the host from ~/.ssh/config, the key it showed, and whether
    /// the person confirmed that key is the host's.
    var sshHost: String? {
        didSet { if sshHost != oldValue { sshHostKey = nil; sshKeyConfirmed = false } }
    }
    var sshHostKey: SSHHostKey?
    var sshKeyConfirmed = false

    var isSSH: Bool { provider == "ssh" }
    var isAWS: Bool { provider == "aws" }
    var supportsSecurityUpdates: Bool {
        isAWS && isMachine && (aws.ami ?? "").isEmpty && (aws.sshUser ?? "").isEmpty
    }
    var isMachine: Bool { isSSH || role == MachineRole.machine }

    /// The steps for these choices: AWS asks which access and checks the
    /// account, SSH asks which host. A build box asks which repos it
    /// builds and what they need; a machine clones each repo when a work
    /// first needs it there.
    var steps: [Step] {
        if isSSH { return [.provider, .host, .review] }
        var s: [Step] = [.provider, .purpose]
        if isAWS { s += [.access, .account] }
        if !isMachine { s += [.repos, .needs] }
        s += [.size, .review]
        return s
    }

    var nextStep: Step? { steps.firstIndex(of: step).flatMap { $0 + 1 < steps.count ? steps[$0 + 1] : nil } }
    var previousStep: Step? { steps.firstIndex(of: step).flatMap { $0 > 0 ? steps[$0 - 1] : nil } }

    enum DeveloperTool: String, CaseIterable, Identifiable {
        case mise
        case gitCrypt = "git-crypt"

        var id: String { rawValue }

        static func installedOnMac(path: String = ProcessInfo.processInfo.environment["PATH"] ?? "",
                                   home: String = FileManager.default.homeDirectoryForCurrentUser.path,
                                   isExecutable: (String) -> Bool = FileManager.default.isExecutableFile(atPath:)) -> Set<Self> {
            let paths = path.split(separator: ":").map(String.init) + [
                "\(home)/.local/bin", "\(home)/bin", "\(home)/.nix-profile/bin",
                "/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin",
            ]
            return Set(allCases.filter { tool in paths.contains { isExecutable("\($0)/\(tool.rawValue)") } })
        }
    }

    mutating func useLocalAgentDefault(_ local: AgentList) {
        let choice = RemoteMachineAgent(rawValue: local.defaultAgent)
            ?? RemoteMachineAgent.allCases.first { local.choice($0.rawValue)?.installed == true }
        if let choice {
            agent = choice
            agents = [choice]
        }
    }

    mutating func setAgent(_ choice: RemoteMachineAgent, selected: Bool) {
        if selected {
            agents.insert(choice)
        } else if agents.count > 1 {
            agents.remove(choice)
            if agent == choice, let next = RemoteMachineAgent.allCases.first(where: agents.contains) {
                agent = next
            }
        }
    }

    mutating func setDefaultAgent(_ choice: RemoteMachineAgent) {
        if agents.contains(choice) { agent = choice }
    }

    func canContinue(_ providers: [Provider]) -> Bool {
        switch step {
        case .provider:
            switch provider {
            case "ssh"?, "aws"?: return true
            case let p?: return providers.first { $0.name == p }?.ready == true
            case nil: return false
            }
        case .purpose: return true
        case .access: return !aws.profile.isEmpty
        case .account: return awsChecked
        case .host: return sshHost != nil && sshHostKey?.alias == sshHost && sshKeyConfirmed
        case .repos: return !repos.isEmpty
        case .needs: return true
        case .size: return vcpu >= 1 && memoryGib >= 1
        case .review: return isSSH || !name.trimmingCharacters(in: .whitespaces).isEmpty || !isMachine
        }
    }

    /// Takes in the scan's needs and size suggestion.
    mutating func apply(_ scan: ScanResult) {
        scanned = scan
        needs = scan.needs
        skipped = []
        vcpu = max(scan.vcpu, 1)
        memoryGib = max(scan.memoryGib, 1)
    }

    func request() -> NewMachineRequest {
        NewMachineRequest(provider: provider ?? "", name: name.trimmingCharacters(in: .whitespaces),
                          repos: repos.sorted(), needs: needs.filter { !skipped.contains($0.id) },
                          vcpu: vcpu, memoryGib: memoryGib, autoStopMinutes: autoStopMinutes)
    }

    /// POST /machines/lasagna for a new Lasagna machine.
    func machineRequest() -> MakeMachine {
        let selected = RemoteMachineAgent.allCases.filter(agents.contains).map(\.rawValue)
        let tools = DeveloperTool.allCases.filter(developerTools.contains).map(\.rawValue)
        if isSSH {
            return MakeMachine(provider: "ssh", alias: sshHost, hostKey: sshKeyConfirmed ? sshHostKey?.key : nil,
                               agent: agent.rawValue, agents: selected, developerTools: tools)
        }
        return MakeMachine(provider: provider ?? "", new: request(), sleepMinutes: sleepMinutes,
                           agent: agent.rawValue, agents: selected, developerTools: tools,
                           applySecurityUpdates: supportsSecurityUpdates ? applySecurityUpdates : nil)
    }
}

/// Sample answers for the wizard's steps in previews and snapshots.
struct NewMachinePreview {
    var profiles: [AWSProfile] = []
    var identity: AWSIdentity?
    var perms: AWSPermReport?
    var vpcs: [AWSVPC] = []
    var hosts: [SSHHostOption] = []
}

/// + New machine: where it comes from (Daytona, AWS or a box you can SSH
/// to), what it's for (a build box or a Lasagna machine), AWS's access and
/// account check or the SSH host, a build box's repos and what they need,
/// how big, and a review with the price, then Create.
struct NewMachineWizard: View {
    @Environment(AppStore.self) private var store
    @State var draft: NewMachineDraft
    var live = true
    let done: (MachinesSelection.Pending?) -> Void
    private let useLocalSoftware: Bool
    @State private var repoList: [RepoName] = []
    @State private var profiles: [AWSProfile] = []
    @State private var identity: AWSIdentity?
    @State private var perms: AWSPermReport?
    @State private var vpcs: [AWSVPC] = []
    @State private var hosts: [SSHHostOption] = []
    @State private var loading = false
    @State private var keyLoading = false
    @State private var keyError: String?
    @State private var signingIn: String?
    @State private var failedSignInProfile: String?
    @State private var sheet: AWSSheet?
    @State private var scanning = false
    @State private var creating = false
    @State private var loadingLocalAgent: Bool
    @State private var editedAgents = false
    @State private var developerToolsExpanded = false
    @State private var error: String?

    enum AWSSheet: String, Identifiable {
        case sso, keys
        var id: String { rawValue }
    }

    init(draft: NewMachineDraft? = nil, repos: [RepoName] = [], live: Bool = true,
         preview: NewMachinePreview? = nil, done: @escaping (MachinesSelection.Pending?) -> Void) {
        _draft = State(initialValue: draft ?? NewMachineDraft())
        _repoList = State(initialValue: repos)
        _loadingLocalAgent = State(initialValue: live && draft == nil)
        if let p = preview {
            _profiles = State(initialValue: p.profiles)
            _identity = State(initialValue: p.identity)
            _perms = State(initialValue: p.perms)
            _vpcs = State(initialValue: p.vpcs)
            _hosts = State(initialValue: p.hosts)
        }
        self.live = live
        self.done = done
        useLocalSoftware = draft == nil
    }

    private var provider: Provider? { store.providers.first { $0.name == draft.provider } }
    private var awsSignInRequired: Set<String> {
        Set([failedSignInProfile, provider?.needsSignIn == true ? provider?.profile : nil].compactMap { $0 })
    }
    private var waitingForLocalAgent: Bool { draft.isMachine && loadingLocalAgent && !editedAgents }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 8) {
                Text(title).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                StepDots(step: draft.step, steps: draft.steps)
            }
            VStack(alignment: .leading, spacing: 12) {
                switch draft.step {
                case .provider: providerStep
                case .purpose: purposeStep
                case .access: accessStep
                case .account: accountStep
                case .host: hostStep
                case .repos: reposStep
                case .needs: needsStep
                case .size: sizeStep
                case .review:
                    ScrollView { reviewStep }
                        .disabled(creating)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            if let error {
                ErrorText(error)
            }
            HStack(spacing: 8) {
                Button("Cancel") { done(nil) }.buttonStyle(LasagnaButton(kind: .quiet)).disabled(creating)
                Spacer()
                if draft.previousStep != nil {
                    Button("Back") { back() }.buttonStyle(LasagnaButton()).disabled(creating)
                }
                if draft.step == .review {
                    Button(creating ? "Creating…" : draft.isMachine ? "Create machine" : "Create build box") { create() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(creating || waitingForLocalAgent || !draft.canContinue(store.providers))
                } else {
                    Button(scanning ? "Scanning…" : loading ? "Checking…" : "Continue") { next() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(scanning || loading || (draft.step == .access && signingIn == draft.aws.profile)
                                  || !draft.canContinue(store.providers))
                        .keyboardShortcut(.defaultAction)
                }
            }
        }
        .task(id: draft.step) { await enter(draft.step) }
        .task(id: signingIn) { await waitForSignIn() }
        .task {
            guard live, useLocalSoftware else { return }
            defer { loadingLocalAgent = false }
            draft.developerTools = NewMachineDraft.DeveloperTool.installedOnMac()
            if let agents = try? await store.client.agents(), !editedAgents, !creating, !Task.isCancelled {
                draft.useLocalAgentDefault(agents)
            }
        }
        .interactiveDismissDisabled(creating)
        .task {
            guard live else { return }
            await store.refreshProviders()
            if let r = try? await store.client.repos() { repoList = r }
            if let p = try? await store.client.awsProfiles() { profiles = p }
        }
        .sheet(item: $sheet) { s in
            Group {
                switch s {
                case .sso: AWSSSOSheet(live: live) { p in took(p) }
                case .keys: AWSKeysSheet(live: live) { p in took(p) }
                }
            }
            .environment(store)
        }
    }

    private var title: String {
        guard draft.step != .provider, draft.step != .purpose else { return "New machine" }
        return draft.isMachine ? "New Lasagna machine" : "New build box"
    }

    // MARK: Steps

    // Where: Daytona, AWS or a box you can SSH to.
    @ViewBuilder private var providerStep: some View {
        Text("Where should the machine come from?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        let daytona = store.providers.first { $0.name == "daytona" }
        VStack(spacing: 8) {
            OptionCard(title: "Daytona", detail: "Fast sandboxes. Paste an API key. Sleeps and wakes in about 30s.",
                       tag: daytona?.ready == true ? "connected" : "key", on: draft.provider == "daytona") {
                draft.provider = "daytona"
            }
            OptionCard(title: "AWS", detail: "An EC2 instance in your account, through an AWS profile on this Mac.",
                       tag: profiles.isEmpty ? "no profiles yet" : "\(profiles.count) profile\(profiles.count == 1 ? "" : "s") found",
                       on: draft.provider == "aws") {
                draft.provider = "aws"
            }
            OptionCard(title: "A box you can SSH to", detail: "Any Linux server in your ~/.ssh/config. Lasagna can't start or stop it.",
                       tag: "ssh", on: draft.provider == "ssh") {
                draft.provider = "ssh"
                draft.role = MachineRole.machine
            }
        }
        if draft.provider == "daytona", let p = daytona, !p.ready {
            Text("Set up Daytona first. Your key stays on this Mac.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            ProviderSetupPanel(provider: p)
        } else if draft.provider == "daytona", let p = daytona, let account = p.account {
            Text("Using Daytona as \(account).").font(.ui(size: 12)).foregroundStyle(Palette.faint)
        }
    }

    // What for: a build box or a Lasagna machine.
    @ViewBuilder private var purposeStep: some View {
        Text("What is it for?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        VStack(spacing: 8) {
            OptionCard(title: "A build box", detail: "Heavy commands run there while your agent stays on this Mac.",
                       on: draft.role == MachineRole.build) { draft.role = MachineRole.build }
            OptionCard(title: "A Lasagna machine",
                       detail: "Runs the agents you choose, with its own agent and GitHub sign-ins. You can send it tasks like any other machine.",
                       on: draft.role == MachineRole.machine) { draft.role = MachineRole.machine }
        }
        if draft.role == MachineRole.machine {
            Text("It sleeps when its tasks are idle and wakes when you send it something.")
                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
        }
    }

    // AWS › Which access?
    @ViewBuilder private var accessStep: some View {
        Text("Which AWS access?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        ScrollView {
            AWSProfileList(profiles: profiles, chosen: Binding(get: { draft.aws.profile.isEmpty ? nil : draft.aws.profile },
                                                              set: { draft.aws.profile = $0 ?? ""; draft.awsChecked = false; identity = nil; perms = nil }),
                           signingIn: signingIn, signInRequired: awsSignInRequired,
                           signIn: awsSignIn, setUpSSO: { sheet = .sso }, pasteKeys: { sheet = .keys })
        }
    }

    // AWS › <profile>: the account and what the access can do.
    @ViewBuilder private var accountStep: some View {
        Text("AWS › \(draft.aws.profile)").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        ScrollView {
            AWSAccountCheck(profile: draft.aws.profile, identity: identity, report: perms, tags: draft.aws.tags ?? [:],
                            checking: loading, addTags: { keys in
                                var t = draft.aws.tags ?? [:]
                                for k in keys where t[k] == nil { t[k] = "" }
                                draft.aws.tags = t
                            })
        }
        if let blocked = perms?.perms.first(where: { $0.status == PermStatus.blocked }) {
            Text("\(blocked.title) is blocked, so Lasagna can't make machines with this access. Hand an admin the IAM policy, or pick a box you can SSH to.")
                .font(.ui(size: 12)).foregroundStyle(Palette.danger)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    // SSH: which host.
    @ViewBuilder private var hostStep: some View {
        Text("Which box?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        ScrollView {
            SSHHostPicker(hosts: hosts, chosen: $draft.sshHost, loading: loading)
        }
        if draft.sshHost != nil {
            SSHHostKeyCheck(key: draft.sshHostKey, loading: keyLoading, error: keyError, confirmed: $draft.sshKeyConfirmed)
                .task(id: draft.sshHost) { await fetchHostKey() }
        }
    }

    /// The key the chosen host shows, for the person to check.
    private func fetchHostKey() async {
        guard live, let alias = draft.sshHost, draft.sshHostKey?.alias != alias else { return }
        keyLoading = true
        keyError = nil
        do {
            let k = try await store.client.sshHostKey(alias)
            if draft.sshHost == alias { draft.sshHostKey = k }
        } catch {
            if !Task.isCancelled { keyError = error.localizedDescription }
        }
        keyLoading = false
    }

    // Repos: which of the repos Lasagna knows a build box is for.
    @ViewBuilder private var reposStep: some View {
        Text("Which repos will you build there?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        ScrollView {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(repoList) { r in
                    Button {
                        if draft.repos.contains(r.name) { draft.repos.remove(r.name) } else { draft.repos.insert(r.name) }
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: draft.repos.contains(r.name) ? "checkmark.square.fill" : "square")
                                .foregroundStyle(draft.repos.contains(r.name) ? Palette.primary : Palette.muted)
                            RepoBadge(name: r.name)
                            Text(r.name).foregroundStyle(Palette.text)
                            Spacer()
                        }
                        .font(.ui(size: 13))
                        .padding(.vertical, 6).padding(.horizontal, 8)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
                if repoList.isEmpty {
                    Text("No repos yet. Lasagna learns each repo the first time a task edits in it.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
        }
    }

    // Needs: what the scan found, each one on or off.
    @ViewBuilder private var needsStep: some View {
        Text("It will install these at first boot").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
        Text("Read from the repos' version files, package.json, Gradle, compose files and Dockerfiles. Untick what you don't want.")
            .font(.ui(size: 12)).foregroundStyle(Palette.muted)
        ScrollView {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(draft.needs) { n in
                    Toggle(isOn: Binding(get: { !draft.skipped.contains(n.id) },
                                         set: { on in if on { draft.skipped.remove(n.id) } else { draft.skipped.insert(n.id) } })) {
                        HStack(spacing: 8) {
                            Image(systemName: n.kind == "service" ? "server.rack" : n.kind == "docker" ? "shippingbox" : "wrench.and.screwdriver")
                                .font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 14)
                            Text(n.kind == "docker" ? "Docker (for compose, Testcontainers and image builds)" : n.name + (n.version.map { " \($0)" } ?? "")).foregroundStyle(Palette.text)
                            Text((n.from ?? []).joined(separator: ", ")).foregroundStyle(Palette.faint).lineLimit(1)
                        }
                        .font(.ui(size: 13))
                    }
                    .toggleStyle(.checkbox)
                    .padding(.vertical, 4)
                }
                if draft.needs.isEmpty {
                    Text("Nothing to install beyond the base image.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
        }
    }

    // Size: CPU and memory with a price;
    // AWS adds the network, image and tags.
    @ViewBuilder private var sizeStep: some View {
        if draft.isAWS {
            Text("Where it lives").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
            ScrollView {
                AWSWhereStep(vpcs: vpcs, settings: $draft.aws, vcpu: $draft.vcpu, memoryGib: $draft.memoryGib,
                             provider: provider, requiredTags: perms?.requiredTags ?? [])
            }
            Text("Only what a company commonly locks down. Everything else is Lasagna's default.")
                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
        } else {
            Text("How big?").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
            if let why = draft.scanned?.why {
                Text("Suggested from the repos: \(why).").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            BoxSizePicker(vcpu: $draft.vcpu, memoryGib: $draft.memoryGib, provider: provider, diskGib: Self.diskGib)
        }
    }

    // Review: name, when it stops or sleeps, and the price.
    @ViewBuilder private var reviewStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            if !draft.isSSH {
                VStack(alignment: .leading, spacing: 6) {
                    SectionLabel(text: "Name")
                    HStack(spacing: 8) {
                        TextField("", text: $draft.name, prompt: Text("crispy-rigatoni").foregroundStyle(Palette.faint)).lasagnaField()
                        Button { shuffleName() } label: {
                            Image(systemName: "dice").font(.ui(size: 15))
                                .frame(width: 34, height: 34)
                        }
                        .buttonStyle(.plain)
                        .surface(Palette.canvas, radius: 9, stroke: Palette.input)
                        .help("Another name")
                    }
                    if !draft.repos.isEmpty {
                        Text("For " + draft.repos.sorted().joined(separator: ", ")).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 8) {
                reviewRow("Where", whereText)
                if draft.isMachine {
                    agentSelection
                    developerToolSelection
                    if draft.supportsSecurityUpdates { securityUpdatesSelection }
                } else {
                    reviewRow("Installs", draft.request().needs.map { $0.name + ($0.version.map { " \($0)" } ?? "") }.joined(separator: ", "))
                }
                if !draft.isSSH {
                    reviewRow("Size", draft.isAWS ? AWSFormat.instanceType(vcpu: draft.vcpu, memoryGib: draft.memoryGib)
                              : "\(draft.vcpu) vCPU · \(draft.memoryGib) GiB memory · \(Self.diskGib) GiB disk")
                    reviewRow("Cost", costText)
                    if draft.isMachine {
                        HStack {
                            Text("Sleeps after").font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
                            Picker("", selection: $draft.sleepMinutes) {
                                ForEach(LasagnaMachineCard.sleepChoices(draft.sleepMinutes), id: \.self) { m in
                                    Text("\(Formatting.minutes(m)) idle").tag(m)
                                }
                            }
                            .labelsHidden()
                            .fixedSize()
                            Spacer()
                        }
                    } else {
                        HStack {
                            Text("Stops itself after").font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
                            Picker("", selection: $draft.autoStopMinutes) {
                                Text("15 minutes idle").tag(15)
                                Text("30 minutes idle").tag(30)
                                Text("1 hour idle").tag(60)
                                Text("2 hours idle").tag(120)
                                Text("4 hours idle").tag(240)
                            }
                            .labelsHidden()
                            .fixedSize()
                            Spacer()
                        }
                    }
                }
            }
            .padding(14)
            .surface(Palette.canvas, radius: 12)
            Text(footnote)
                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var securityUpdatesSelection: some View {
        VStack(alignment: .leading, spacing: 4) {
            Toggle("Apply security updates", isOn: $draft.applySecurityUpdates)
                .toggleStyle(.checkbox)
                .font(.ui(size: 13))
            Text("Installs Debian security updates during first setup on the default AWS image. This can make setup take longer.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.leading, 20)
        }
    }

    private var agentSelection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text("Agents to install").font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
                HStack(spacing: 12) {
                    ForEach(RemoteMachineAgent.allCases) { choice in
                        Toggle(choice.name, isOn: Binding(get: { draft.agents.contains(choice) }, set: { selected in
                            editedAgents = true
                            draft.setAgent(choice, selected: selected)
                        }))
                        .toggleStyle(.checkbox)
                        .disabled(draft.agents == [choice])
                    }
                }
            }
            HStack {
                Text("Default agent").font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
                Picker("Default agent", selection: Binding(get: { draft.agent }, set: { choice in
                    editedAgents = true
                    draft.setDefaultAgent(choice)
                })) {
                    ForEach(RemoteMachineAgent.allCases.filter(draft.agents.contains)) { choice in
                        Text(choice.name).tag(choice)
                    }
                }
                .labelsHidden()
                .fixedSize()
                if waitingForLocalAgent { ProgressView().controlSize(.small) }
            }
        }
    }

    private var developerToolSelection: some View {
        DisclosureGroup(isExpanded: $developerToolsExpanded) {
            HStack(spacing: 12) {
                ForEach(NewMachineDraft.DeveloperTool.allCases) { tool in
                    Toggle(tool.rawValue, isOn: Binding(get: { draft.developerTools.contains(tool) }, set: { selected in
                        if selected { draft.developerTools.insert(tool) } else { draft.developerTools.remove(tool) }
                    }))
                    .toggleStyle(.checkbox)
                }
            }
            .padding(.top, 6)
        } label: {
            Text("Developer tools").font(.ui(size: 13)).foregroundStyle(Palette.muted)
        }
    }

    private var whereText: String {
        if draft.isSSH { return (draft.sshHost ?? "") + (hosts.first { $0.alias == draft.sshHost }.map { ", " + CloudMachineFormat.sshLine($0) } ?? "") }
        if draft.isAWS {
            return "AWS, \(draft.aws.profile)" + (identity.map { " · \($0.account) · \($0.region)" } ?? "")
        }
        return provider?.title ?? ""
    }

    private var costText: String {
        guard let p = draft.isAWS ? AWSFormat.price(vcpu: draft.vcpu, memoryGib: draft.memoryGib)
            : CloudFormat.price(provider, vcpu: draft.vcpu, memoryGib: draft.memoryGib) else {
            return "No matching AWS instance type"
        }
        if draft.isMachine { return "about " + CloudMachineFormat.perHourAwake(p) + ", disk only while asleep" }
        return "about \(CloudFormat.hourly(p)) while it runs, " + CloudFormat.whileStopped(provider, diskGib: Self.diskGib)
    }

    private var footnote: String {
        if draft.isMachine {
            return "The machine installs Lasagna and the selected software, then connects to this Mac. Sign in to GitHub and \(draft.agent.signInName) during setup."
        }
        return "No agent and no secrets go to the machine. Its tools install at first boot, which takes a few minutes."
    }

    private func reviewRow(_ k: String, _ v: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(k).font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
            Text(v.isEmpty ? "None" : v).font(.ui(size: 13)).foregroundStyle(Palette.text).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            Spacer()
        }
    }

    /// The disk every new machine gets.
    static let diskGib = 20

    // MARK: Actions

    /// Loads what a step shows the first time it's reached.
    private func enter(_ step: NewMachineDraft.Step) async {
        if step == .review && draft.name.isEmpty && !draft.isSSH { shuffleName() }
        guard live else { return }
        switch step {
        case .host where hosts.isEmpty:
            loading = true
            if let h = try? await store.client.sshHosts() { hosts = h }
            loading = false
        case .size where draft.isAWS && vpcs.isEmpty:
            let profile = draft.aws.profile
            do {
                vpcs = try await store.client.awsNetworks(profile: profile, region: draft.aws.region)
            } catch where AWSSignInError.requiresSignIn(error) {
                if draft.step == .size { requireAWSSignIn(profile) }
            } catch {
                // Keep the size step usable without a network list.
            }
        default: break
        }
    }

    /// Another pasta name from the daemon, which knows the names in use.
    private func shuffleName() {
        guard live else { return }
        Task {
            if let n = try? await store.client.machineName() { draft.name = n }
        }
    }

    private func back() {
        error = nil
        if let p = draft.previousStep { draft.step = p }
    }

    private func next() {
        error = nil
        switch draft.step {
        case .access:
            checkAWS()
            return
        case .repos:
            guard !draft.repos.isEmpty else { break }
            scan()
            return
        default: break
        }
        if let n = draft.nextStep { draft.step = n }
    }

    /// Who the profile is and what it may do, before anything is made.
    private func checkAWS() {
        guard live else {
            draft.step = .account
            return
        }
        loading = true
        let profile = draft.aws.profile
        identity = nil
        perms = nil
        draft.step = .account
        Task {
            do {
                let id = try await store.client.awsCheck(draft.aws)
                identity = id
                if draft.aws.region == nil { draft.aws.region = id.region }
                let report = try await store.client.awsPermissions(draft.aws)
                perms = report
                if report.useSsm == true { draft.aws.ssm = true }
                draft.awsChecked = !report.perms.contains { $0.status == PermStatus.blocked }
                if failedSignInProfile == profile { failedSignInProfile = nil }
            } catch where AWSSignInError.requiresSignIn(error) {
                if draft.step == .account { requireAWSSignIn(profile) }
            } catch {
                self.error = error.localizedDescription
            }
            loading = false
        }
    }

    private func scan() {
        guard live else {
            if let n = draft.nextStep { draft.step = n }
            return
        }
        scanning = true
        Task {
            do {
                let scan = try await store.client.scan(repos: draft.repos.sorted())
                draft.apply(scan)
                if let n = draft.nextStep { draft.step = n }
            } catch {
                self.error = error.localizedDescription
            }
            scanning = false
        }
    }

    private func awsSignIn(_ profile: String) {
        guard live, signingIn == nil else { return }
        error = nil
        signingIn = profile
    }

    private func requireAWSSignIn(_ profile: String) {
        guard draft.aws.profile == profile else { return }
        failedSignInProfile = profile
        draft.awsChecked = false
        draft.step = .access
    }

    /// Waits for the browser sign-in that awsSignIn started. It's the
    /// task of signingIn, so it stops when the sheet goes away.
    private func waitForSignIn() async {
        guard let profile = signingIn else { return }
        do {
            try await store.client.awsSignIn(profile: profile) { profiles = $0 }
            if failedSignInProfile == profile { failedSignInProfile = nil }
            await store.refreshProviderAfterAWSSignIn(profile)
        } catch {
            if Task.isCancelled { return }
            self.error = error.localizedDescription
        }
        signingIn = nil
    }

    /// A profile just set up: list it and choose it.
    private func took(_ p: AWSProfile?) {
        sheet = nil
        guard let p else { return }
        profiles.removeAll { $0.name == p.name }
        profiles.append(p)
        draft.aws.profile = p.name
        draft.awsChecked = false
    }

    private func create() {
        guard live, !creating, !waitingForLocalAgent else { return }
        creating = true
        let profile = draft.aws.profile
        error = nil
        Task {
            do {
                if draft.isAWS { _ = try await store.client.setAWS(draft.aws) }
                if draft.isMachine {
                    let setup = try await store.client.makeLasagnaMachine(draft.machineRequest())
                    done(MachinesSelection.Pending(id: setup.id, name: setup.name, provider: setup.provider))
                } else {
                    let box = try await store.client.newMachine(draft.request())
                    done(MachinesSelection.Pending(id: box.id, name: draft.request().name, provider: box.provider, build: true))
                }
            } catch where draft.isAWS && AWSSignInError.requiresSignIn(error) {
                requireAWSSignIn(profile)
            } catch {
                // The provider's own answer, e.g. a size over the plan's limits.
                self.error = error.localizedDescription
            }
            creating = false
        }
    }
}

/// One choice as a card: a title, what it means, and a tag.
struct OptionCard: View {
    let title: String
    let detail: String
    var tag: String?
    let on: Bool
    let pick: () -> Void

    var body: some View {
        Button(action: pick) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: on ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(on ? Palette.primary : Palette.muted)
                    .padding(.top, 1)
                VStack(alignment: .leading, spacing: 3) {
                    Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Text(detail).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if let tag { TagChip(text: tag) }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(on ? Palette.primary.opacity(0.07) : Palette.canvas, in: RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(on ? Palette.primary.opacity(0.6) : Palette.border))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// The wizard's steps as dots, the current one lit.
struct StepDots: View {
    let step: NewMachineDraft.Step
    var steps: [NewMachineDraft.Step] = NewMachineDraft().steps

    var body: some View {
        let at = steps.firstIndex(of: step) ?? 0
        HStack(spacing: 10) {
            ForEach(Array(steps.enumerated()), id: \.element) { i, s in
                HStack(spacing: 4) {
                    Circle().fill(i <= at ? Palette.primary : Palette.raised).frame(width: 7, height: 7)
                    Text(s.title).font(.ui(size: 11, weight: s == step ? .semibold : .regular))
                        .foregroundStyle(s == step ? Palette.text : Palette.faint)
                        .fixedSize()
                }
            }
        }
    }
}
