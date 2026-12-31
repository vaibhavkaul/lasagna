import XCTest
@testable import Lasagna

final class MachinesTests: XCTestCase {
    func testAWSBrowserSignInProfileKinds() throws {
        let response = """
        [{"name":"dev","kind":"login","region":"us-east-1","signed_in":false,"expires":100},
         {"name":"team","kind":"sso","signed_in":false},
         {"name":"ci","kind":"keys"}]
        """
        let profiles = try JSON.decoder.decode([AWSProfile].self, from: Data(response.utf8))
        XCTAssertEqual(profiles.map(CloudMachineFormat.awsSignInCommand), [
            "aws login --profile dev", "aws sso login --profile team", nil,
        ])
        XCTAssertEqual(CloudMachineFormat.awsLine(profiles[0]), "AWS login · us-east-1")
        XCTAssertEqual(profiles.map(CloudMachineFormat.needsSignIn), [false, true, false])
    }

    func testAWSLoginWaitsForNewCachedCredentials() {
        let previous = AWSProfile(name: "dev", kind: "login", signedIn: true, expires: 100)
        var current = previous
        XCTAssertFalse(current.confirmsSignIn(comparedTo: previous))
        current.expires = 200
        XCTAssertTrue(current.confirmsSignIn(comparedTo: previous))
        current.signedIn = false
        XCTAssertFalse(current.confirmsSignIn(comparedTo: previous))
    }

    func testAWSReauthenticationResponse() {
        XCTAssertTrue(AWSSignInError.requiresSignIn(DaemonError.http(403, "AWS sign-in required")))
        XCTAssertFalse(AWSSignInError.requiresSignIn(DaemonError.http(401, "Unauthorized")))
        XCTAssertFalse(AWSSignInError.requiresSignIn(DaemonError.http(500, "AWS permission denied")))
    }

    func testAWSSizeAboveSliderRangeStillUsesMatchingInstanceType() {
        XCTAssertEqual(AWSFormat.pick(vcpu: 30, memoryGib: 100)?.name, "m7i.8xlarge")
        XCTAssertNil(AWSFormat.price(vcpu: 65, memoryGib: 256))
        XCTAssertEqual(AWSFormat.instanceType(vcpu: 65, memoryGib: 256), "65 vCPU · 256 GiB")
    }

    func testDecodeMachines() throws {
        let json = """
        [{"name":"laptop","version":"v0.3.0","this":true,"online":true,"stats":{"name":"laptop","os":"darwin/arm64",
          "cores":12,"load1":4.2,"load5":3.8,"mem_total":38654705664,"mem_used":31138512896,"mem_pressure":"normal",
          "disk_free":440234147840,"disk_total":1067299864576,"battery":{"on_battery":true,"percent":64},
          "works":5,"working":2,"waiting":1,"agents":3,"agent_mem":3221225472,"room":2,"room_reason":"memory 81% used"}},
         {"name":"studio","version":"v0.2.1","online":false,"last_seen":1796000000}]
        """
        let m = try JSON.decoder.decode([Machine].self, from: Data(json.utf8))
        XCTAssertEqual(m.count, 2)
        XCTAssertTrue(m[0].isThis)
        XCTAssertEqual(m[0].stats?.memTotal, 38654705664)
        XCTAssertEqual(m[0].stats?.battery, Battery(onBattery: true, percent: 64))
        XCTAssertEqual(m[0].stats?.roomReason, "memory 81% used")
        XCTAssertNil(m[1].stats)
        XCTAssertEqual(m[1].lastSeen, 1796000000)
    }

    func testRemoteMachineAgentDecoding() throws {
        let response = """
        {"provider":"ssh","id":"dev","name":"dev","stages":[],"connected":true,"transport_up":true,
         "sleep_minutes":30,"can_sleep":false,"asleep":false,
         "signin":{"github":{"state":"signed-in"},"claude":{"state":"signed-out"}}
        }
        """

        let oldSetup = try JSON.decoder.decode(MachineSetup.self, from: Data(response.utf8))
        XCTAssertEqual(oldSetup.selectedAgent, .claude)
        XCTAssertEqual(oldSetup.signin.forAgent(oldSetup.selectedAgent).state, SignInState.signedOut)
        XCTAssertFalse(oldSetup.signin.forAgent(.codex).isKnown)
        XCTAssertFalse(oldSetup.signin.forAgent(.muse).isKnown)

        let signIns = """
        {"github":{"state":"signed-in"},"claude":{"state":""},
         "codex":{"state":"waiting","code":"CODEX","url":"https://auth.openai.com/codex/device","via":"device"},
         "muse":{"state":"signed-in","account":"sample","via":"device"}}
        """
        let decoded = try JSON.decoder.decode(MachineSignIns.self, from: Data(signIns.utf8))
        var setup = oldSetup
        setup.signin = decoded
        setup.agent = ""
        XCTAssertEqual(setup.selectedAgent, .claude)
        setup.agent = "codex"
        XCTAssertEqual(setup.selectedAgent, .codex)
        XCTAssertTrue(setup.signin.forAgent(setup.selectedAgent).isWaiting)
        XCTAssertEqual(setup.signin.forAgent(setup.selectedAgent).code, "CODEX")
        setup.agent = "muse"
        XCTAssertEqual(setup.selectedAgent, .muse)
        XCTAssertTrue(setup.signin.forAgent(setup.selectedAgent).isSignedIn)
    }

    func testRemoteAgentCreationWithOlderDaemon() async {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [OlderMachineDaemon.self]
        let client = DaemonClient(config: DaemonConfig(home: URL(fileURLWithPath: "/tmp"), addr: "127.0.0.1:9", token: "sample"),
                                  session: URLSession(configuration: config))
        for agent in [nil, "", "claude", "muse", "codex"] {
            do {
                _ = try await client.makeLasagnaMachine(MakeMachine(provider: "ssh", alias: "dev", agent: agent))
                XCTFail("Expected the stub daemon to return an error")
            } catch {
                switch agent {
                case "muse"?, "codex"?:
                    XCTAssertTrue(error.localizedDescription.hasPrefix("Update the Lasagna daemon"))
                default:
                    XCTAssertEqual(error.localizedDescription, "Original endpoint reached")
                }
            }
        }
        do {
            _ = try await client.makeLasagnaMachine(MakeMachine(provider: "ssh", alias: "dev", agent: "claude",
                                                                 agents: ["claude", "codex"], developerTools: []))
            XCTFail("Expected the stub daemon to reject the options route")
        } catch {
            XCTAssertEqual(error.localizedDescription, "Update the Lasagna daemon on this Mac to choose agents and developer tools.")
        }
    }

    /// What qol-2's daemon adds: a box's resize, a joined machine's
    /// features and update, the heavy-command list, and which works can
    /// move where.
    func testDecodeResizeUpdateCommandsAndMove() throws {
        let box = try JSON.decoder.decode(CloudBox.self, from: Data("""
        {"id":"sb-1","provider":"daytona","state":"running","vcpu":4,"memory_gib":8,"disk_gib":20,"price_per_hour":0.3,
         "cost_so_far":1,"resize":{"state":"installing","vcpu":8,"memory_gib":32,"new_id":"sb-2","new_name":"crispy-rigatoni","step":"2/5 installing mise"}}
        """.utf8))
        XCTAssertTrue(box.isResizing)
        XCTAssertEqual(box.resize?.label, "Resizing to 8 vCPU, 32 GiB: setting up crispy-rigatoni (2/5 installing mise)…")
        let nodes = try JSON.decoder.decode([Node].self, from: Data("""
        [{"id":"n1","name":"mini","connected":true,"version":"v1.0.0","features":["update","move"],"behind":true,
          "update":{"state":"restarting","from":"v1.0.0"}},
         {"id":"n2","name":"studio","connected":true,"version":"v0.9.0","behind":true}]
        """.utf8))
        XCTAssertTrue(nodes[0].canUpdate && nodes[0].isUpdating)
        XCTAssertFalse(nodes[1].canUpdate)
        let cmds = try JSON.decoder.decode(BoxCommands.self, from: Data("""
        {"defaults":[{"name":"npm","subcommands":["install","test"],"on":true},{"name":"make","on":false}],"extra":["just"],"mac_only":["git"],"every_task":true}
        """.utf8))
        XCTAssertEqual(BoxCommandsPanel.off(cmds), ["make"])
        XCTAssertEqual(BoxCommandsPanel.uses(cmds.defaults[1]), "every use")
        XCTAssertEqual(cmds.everyTask, true)

        var w = SampleData.works[0]
        w.node = nil
        w.status = Status.working
        let machines = [Machine(name: "laptop", this: true, online: true), Machine(name: "mini", kind: "lasagna", online: true),
                        Machine(name: "gone", online: false), SampleData.deleting]
        XCTAssertTrue(w.buildsOnMac(every: false))
        XCTAssertFalse(w.buildsOnMac(every: true))
        w.buildsHere = true
        XCTAssertTrue(w.buildsOnMac(every: true))
        XCTAssertEqual(WorkMove.targets(w, machines: machines), ["mini"])
        XCTAssertFalse(WorkMove.canMove(w))
        w.status = Status.idle
        XCTAssertTrue(WorkMove.canMove(w))
    }

    /// A branch in the way of a move is described from the target's side:
    /// "This Mac" only when the target is the machine the app runs on.
    func testMoveConflictWording() throws {
        let check = try JSON.decoder.decode(MoveCheck.self, from: Data("""
        {"machine":"mini","conflicts":[{"repo":"tb","branch":"B2B-7-login","unpushed":3,"log":["4f2a9c1 Try a cache"],"worktree":"/w/tb"}]}
        """.utf8))
        let c = try XCTUnwrap(check.conflicts?.first)
        XCTAssertEqual(WorkMove.conflictLine(c, at: WorkMove.place("laptop", this: "laptop")),
                       "This Mac already has its own B2B-7-login branch in tb, with 3 commits that were never pushed")
        XCTAssertEqual(WorkMove.replaceTitle([c], at: WorkMove.place("mini", this: "laptop")), "Replace mini's branch and move")
        XCTAssertEqual(WorkMove.backupHint([c]), "Those commits are kept on a backup branch, lasagna/backup/B2B-7-login-…")
    }

    func testRoomHint() {
        XCTAssertEqual(RoomHint(nil).text, "")
        XCTAssertEqual(RoomHint(stats(room: 0)).text, "no room")
        XCTAssertTrue(RoomHint(stats(room: 0)).full)
        XCTAssertEqual(RoomHint(stats(room: 3)).text, "room for 3")
        XCTAssertEqual(MachineFormat.room(stats(room: 1)), "Room for about 1 more agent")
    }

    /// A work that never edited code is named by its linked PRs' repos:
    /// the PR's repo field, else the name in its URL.
    func testRepoNamesFromLinkedPRs() {
        var w = Work(id: "w-1", summary: "Merge the release", status: Status.idle)
        XCTAssertEqual(w.repoNames, [])
        XCTAssertEqual(WorkRow.repoLine(w), "")
        w.linkedPrs = [PR(repo: "acme/billing-service", number: 1, url: "https://github.com/acme/billing-service/pull/1"),
                       PR(number: 2, url: "https://github.com/acme/web/pull/2"),
                       PR(number: 3, url: "https://github.com/acme/web/pull/3")]
        XCTAssertEqual(w.repoNames, ["billing-service", "web"])
        XCTAssertEqual(WorkRow.repoLine(w), "billing-service +1")
        XCTAssertEqual(WorkRow.secondLine(w), "#1 · #2 · #3")
        w.repos = [WorkRepo(name: "api")]
        XCTAssertEqual(w.repoNames, ["api"])
        // A linked PR (owner/name) joins its repo's group with the work's own PRs.
        w.repos = [WorkRepo(name: "web", prs: [PR(number: 4, url: "https://github.com/acme/web/pull/4")])]
        w.linkedPrs = [PR(repo: "acme/web", number: 5, url: "https://github.com/acme/web/pull/5")]
        XCTAssertEqual(DetailsPanel.byRepo(w.allPRs).map { $0.repo }, ["web"])
    }

    /// Stacked PRs go under the PR whose branch they merge into; a PR on
    /// its own stays flat, and duplicate heads or a cycle leave the list
    /// as it was.
    func testPRStacks() {
        func pr(_ n: Int, _ base: String, _ head: String) -> PR {
            PR(number: n, url: "https://github.com/acme/web/pull/\(n)", base: base, head: head)
        }
        func stacked(_ prs: [PR]) -> String { PR.stacks(prs).map { "\($0.pr.number):\($0.depth)" }.joined(separator: " ") }
        XCTAssertEqual(stacked([pr(3, "b", "c"), pr(9, "main", "x"), pr(1, "main", "a"), pr(2, "a", "b"), pr(4, "a", "d")]),
                       "9:0 1:0 2:1 3:2 4:1")
        XCTAssertEqual(stacked([pr(1, "main", "a"), pr(2, "main", "a"), pr(3, "a", "c")]), "1:0 2:0 3:0")
        XCTAssertEqual(stacked([pr(1, "b", "a"), pr(2, "a", "b"), pr(3, "main", "c")]), "1:0 2:0 3:0")
    }

    private func stats(room: Int) -> MachineStats {
        MachineStats(name: "m", cores: 8, load1: 1, memTotal: 1, memUsed: 0, diskFree: 1, diskTotal: 1, room: room)
    }
}

final class NewMachineDraftTests: XCTestCase {
    /// Each step needs its choice before it goes on. The scan suggests a
    /// size, and skipped needs stay out of the request.
    func testWizard() {
        let p = SampleData.providersConnected[0]
        var d = NewMachineDraft()
        XCTAssertFalse(d.canContinue([p]), "no provider chosen")
        d.provider = "daytona"
        XCTAssertTrue(d.canContinue([p]))
        XCTAssertFalse(d.canContinue(SampleData.providersEmpty), "a provider that isn't set up")
        d.step = .repos
        XCTAssertFalse(d.canContinue([p]))
        d.repos = ["web", "api"]
        XCTAssertTrue(d.canContinue([p]))

        var big = SampleData.scan
        big.vcpu = 64
        big.memoryGib = 512
        d.apply(big)
        XCTAssertEqual(d.vcpu, 64)
        XCTAssertEqual(d.memoryGib, 512)
        XCTAssertEqual(d.name, "", "the daemon suggests a pasta name, not the repos")

        d.skipped = ["service/postgres"]
        let req = d.request()
        XCTAssertEqual(req.vcpu, 64)
        XCTAssertEqual(req.memoryGib, 512)
        XCTAssertEqual(req.repos, ["api", "web"])
        XCTAssertFalse(req.needs.contains { $0.name == "postgres" })
        XCTAssertEqual(req.needs.count, 4)
        XCTAssertEqual(CloudFormat.price(p, vcpu: 8, memoryGib: 16), 8 * 0.0504 + 16 * 0.0162, accuracy: 0.0001)
        XCTAssertEqual(CloudFormat.hourly(0.6624), "$0.66/h")
    }

    func testRemoteSoftwareSelectionAndDefault() throws {
        XCTAssertEqual(RemoteMachineAgent.allCases, [.claude, .muse, .codex])
        var draft = NewMachineDraft()
        draft.role = MachineRole.machine
        draft.provider = "daytona"
        XCTAssertEqual(draft.machineRequest().agent, "claude")

        let local = AgentList(defaultAgent: "muse", agents: [])
        draft.useLocalAgentDefault(local)
        XCTAssertEqual(draft.agents, [.muse])
        draft.setAgent(.muse, selected: false)
        XCTAssertEqual(draft.agents, [.muse])
        draft.setDefaultAgent(.codex)
        XCTAssertEqual(draft.agent, .muse)
        draft.setAgent(.codex, selected: true)
        draft.developerTools = [.mise]
        let cloud = draft.machineRequest()
        XCTAssertNotNil(cloud.new)
        XCTAssertEqual(cloud.agent, "muse")
        XCTAssertEqual(cloud.agents, ["muse", "codex"])
        XCTAssertEqual(cloud.developerTools, ["mise"])
        XCTAssertEqual(cloud.sleepMinutes, 60)
        let requestJSON = try JSONSerialization.jsonObject(with: JSON.encoder.encode(cloud)) as? [String: Any]
        XCTAssertEqual(requestJSON?["agent"] as? String, "muse")
        XCTAssertEqual(requestJSON?["agents"] as? [String], ["muse", "codex"])
        XCTAssertEqual(requestJSON?["developer_tools"] as? [String], ["mise"])

        draft.provider = "ssh"
        draft.sshHost = "dev"
        draft.setAgent(.muse, selected: false)
        draft.developerTools = []
        let ssh = draft.machineRequest()
        XCTAssertEqual(ssh.alias, "dev")
        XCTAssertEqual(ssh.agent, "codex")
        XCTAssertEqual(ssh.agents, ["codex"])
        XCTAssertEqual(ssh.developerTools, [])

        let adopted = MakeMachine(provider: "daytona", id: "sb-1", agent: "muse")
        let object = try JSONSerialization.jsonObject(with: JSON.encoder.encode(adopted)) as? [String: Any]
        XCTAssertEqual(object?["agent"] as? String, "muse")
        XCTAssertEqual(object?["id"] as? String, "sb-1")

        draft.provider = "daytona"
        draft.role = MachineRole.build
        let build = try JSONSerialization.jsonObject(with: JSON.encoder.encode(draft.request())) as? [String: Any]
        XCTAssertNil(build?["agent"])
        XCTAssertNil(build?["agents"])
        XCTAssertNil(build?["developer_tools"])
    }

    func testAWSMachineSecurityUpdatesDefaultAndOptOut() throws {
        var draft = NewMachineDraft()
        draft.provider = "aws"
        draft.role = MachineRole.machine
        let enabled = try JSONSerialization.jsonObject(with: JSON.encoder.encode(draft.machineRequest())) as? [String: Any]
        XCTAssertEqual(enabled?["apply_security_updates"] as? Bool, true)

        draft.aws.ami = "custom"
        XCTAssertNil(draft.machineRequest().applySecurityUpdates)
        draft.aws.ami = nil
        draft.aws.sshUser = "custom"
        XCTAssertNil(draft.machineRequest().applySecurityUpdates)
        draft.aws.sshUser = nil
        draft.applySecurityUpdates = false
        let disabled = try JSONSerialization.jsonObject(with: JSON.encoder.encode(draft.machineRequest())) as? [String: Any]
        XCTAssertEqual(disabled?["apply_security_updates"] as? Bool, false)

        draft.role = MachineRole.build
        let build = try JSONSerialization.jsonObject(with: JSON.encoder.encode(draft.request())) as? [String: Any]
        XCTAssertNil(build?["apply_security_updates"])

        draft.role = MachineRole.machine
        for provider in ["daytona", "ssh"] {
            draft.provider = provider
            let machine = try JSONSerialization.jsonObject(with: JSON.encoder.encode(draft.machineRequest())) as? [String: Any]
            XCTAssertNil(machine?["apply_security_updates"])
        }
    }

    func testUnsupportedLocalDefaultUsesAnInstalledSupportedAgent() {
        var draft = NewMachineDraft()
        let local = AgentList(defaultAgent: "agy", agents: [
            AgentChoice(id: "agy", name: "Antigravity", installed: true, signIn: "signed_in", chat: false),
            AgentChoice(id: "codex", name: "Codex", installed: true, signIn: "signed_in", chat: true),
        ])
        draft.useLocalAgentDefault(local)
        XCTAssertEqual(draft.agent, .codex)
        XCTAssertEqual(draft.agents, [.codex])
    }

    func testDeveloperToolDetectionUsesPathAndMacInstallLocations() {
        let tools = NewMachineDraft.DeveloperTool.installedOnMac(path: "/example/bin:/usr/bin", home: "/Users/example") {
            ["/example/bin/mise", "/opt/homebrew/bin/git-crypt"].contains($0)
        }
        XCTAssertEqual(tools, [.mise, .gitCrypt])
        XCTAssertTrue(NewMachineDraft.DeveloperTool.installedOnMac(path: "", home: "/Users/example") { _ in false }.isEmpty)
    }

    /// An SSH host goes on only once its key is fetched and confirmed, and
    /// that key goes with the request; choosing another host starts over.
    func testSSHHostNeedsAConfirmedKey() {
        var d = NewMachineDraft()
        d.provider = "ssh"
        d.step = .host
        d.sshHost = "hetzner"
        XCTAssertFalse(d.canContinue([]))
        d.sshHostKey = SSHHostKey(alias: "hetzner", key: "ssh-ed25519 AAAAsample", type: "ssh-ed25519", fingerprint: "SHA256:sample")
        XCTAssertFalse(d.canContinue([]), "not confirmed yet")
        d.sshKeyConfirmed = true
        XCTAssertTrue(d.canContinue([]))
        XCTAssertEqual(d.machineRequest().hostKey, "ssh-ed25519 AAAAsample")
        d.sshHost = "old-ci"
        XCTAssertNil(d.sshHostKey)
        XCTAssertFalse(d.canContinue([]))
    }

    func testDestroyConfirmationNamesTheWorks() {
        XCTAssertEqual(destroyWorks(0), "")
        XCTAssertEqual(destroyWorks(1), " 1 task builds here; it'll move back to this Mac.")
        XCTAssertEqual(destroyWorks(2), " 2 tasks build here; they'll move back to this Mac.")
    }
}

/// Emulate the original creation route and the default 404 for the new route.
private final class OlderMachineDaemon: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let status: Int
        let body: String
        switch (request.httpMethod, url.path) {
        case ("POST", "/machines/lasagna"): (status, body) = (400, "Original endpoint reached")
        case ("POST", "/machines/lasagna/agent"), ("POST", "/machines/lasagna/options"):
            (status, body) = (404, "404 page not found")
        default: (status, body) = (500, "Unexpected request")
        }
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
