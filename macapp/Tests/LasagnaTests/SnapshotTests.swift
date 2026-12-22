import AppKit
import SwiftUI
import XCTest
@testable import Lasagna

/// Renders the app's main views with SampleData to PNG files, light and
/// dark, so their look can be checked without opening the app. The window
/// is drawn offscreen and never shown. Set LASAGNA_SNAPSHOTS to a folder to
/// keep the images; without it the test only checks the views render.
@MainActor
final class SnapshotTests: XCTestCase {
    private var folder: URL? {
        ProcessInfo.processInfo.environment["LASAGNA_SNAPSHOTS"].map { URL(fileURLWithPath: $0) }
    }

    func testRenderMainWindow() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let cases: [(String, AppStore)] = [
            ("chat", SampleData.store()),
            ("permission", SampleData.store(prompt: SampleData.permission)),
            ("question", SampleData.store(prompt: SampleData.question)),
            ("plan-takes", SampleData.planStore()),
            ("plan-held", SampleData.heldPlanStore()),
            ("live-progress", SampleData.store(selected: "mini:w-92fa")),
            ("asking", SampleData.store(selected: "w-1a2b")),
            ("build-box-work", SampleData.store(selected: "w-cac8")),
            ("build-box-building", {
                let s = SampleData.store(selected: "w-cac8")
                s.state.boxes["w-cac8"] = BoxActivity(box: "crispy-rigatoni", running: 1)
                return s
            }()),
        ]
        let down = SampleData.store()
        down.daemonDown = true
        let lost = SampleData.store()
        lost.everLive = true
        lost.connection = .down("the connection closed")
        let switching = SampleData.store()
        switching.showSwitcher = true
        let sheets: [(String, AnyView, CGSize)] = [
            ("offline", AnyView(RootView().environment(down)), CGSize(width: 1100, height: 700)),
            ("reconnecting", AnyView(RootView().environment(lost)), CGSize(width: 1360, height: 700)),
            ("switcher", AnyView(RootView().environment(switching)), CGSize(width: 1360, height: 700)),
            ("switcher-query", AnyView(QuickSwitcher(query: "billing").frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Palette.canvas).environment(SampleData.store())), CGSize(width: 760, height: 440)),
            ("tool-groups-collapsed", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.chat[1])
                ToolGroup(item: SampleData.markedChat)
                ToolGroup(item: SampleData.liveChat[1])
                ToolGroup(item: SampleData.runningOnBox)
                Spacer()
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(\.buildBoxName, "crispy-rigatoni")
            .environment(SampleData.store(selected: "w-cac8"))), CGSize(width: 760, height: 330)),
            ("new-work", AnyView(NewWorkSheet().environment(SampleData.store())), CGSize(width: 520, height: 420)),
            ("history-empty", AnyView(HistoryView().environment(SampleData.store())), CGSize(width: 600, height: 520)),
            ("new-machine-where-setup", AnyView(NewMachineWizard(draft: NewMachineDraft(), repos: SampleData.repoNames, live: false) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.store(providers: SampleData.providersEmpty))), CGSize(width: 640, height: 620)),
            ("new-machine-repos", AnyView(NewMachineWizard(draft: SampleData.draft(.repos), repos: SampleData.repoNames, live: false) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.store())), CGSize(width: 640, height: 620)),
            ("new-machine-needs", AnyView(NewMachineWizard(draft: SampleData.draft(.needs), repos: SampleData.repoNames, live: false) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.store())), CGSize(width: 640, height: 620)),
            ("new-machine-size", AnyView(NewMachineWizard(draft: SampleData.draft(.size), repos: SampleData.repoNames, live: false) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.store())), CGSize(width: 640, height: 620)),
            ("new-machine-review", AnyView(NewMachineWizard(draft: SampleData.draft(.review), repos: SampleData.repoNames, live: false) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.store())), CGSize(width: 640, height: 620)),
            ("machines-this", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.thisMac)
                .environment(SampleData.store())), CGSize(width: 820, height: 600)),
            ("machines-box", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("sb-1"))
                .environment(SampleData.store())), CGSize(width: 820, height: 640)),
            ("machines-installing", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("sb-2"))
                .environment(SampleData.store())), CGSize(width: 820, height: 600)),
            ("machines-deleting", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("sb-3"))
                .environment(SampleData.store(extraMachines: [SampleData.deleting]))), CGSize(width: 820, height: 600)),
            ("machines-resizing", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("sb-1"))
                .environment(SampleData.store(extraMachines: []).withResizing())), CGSize(width: 820, height: 640)),
            ("machines-node", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.node("mini"))
                .environment(SampleData.store())), CGSize(width: 820, height: 600)),
            ("move-work", AnyView(MoveSheet(workID: "w-324c", machine: "mini").environment(SampleData.store())), CGSize(width: 500, height: 520)),
            ("move-conflict", AnyView(MoveSheet(workID: "w-324c", machine: "mini", preview: MoveCheck(machine: "mini", conflicts: [
                BranchConflict(repo: "billing-service", branch: "BIL-77-release", unpushed: 3,
                               log: ["4f2a9c1 Retry the invoice PDF upload", "b81e0d7 Log the tax id lookup", "09c3f55 WIP release notes"],
                               worktree: "/work/w-11aa/billing-service")]))
                .environment(SampleData.store())), CGSize(width: 500, height: 600)),
            ("resize-box", AnyView(ResizeBoxSheet(name: "crispy-rigatoni", box: SampleData.machines.compactMap(\.cloud)[0], live: false) {}
                .environment(SampleData.store())), CGSize(width: 600, height: 520)),
            ("box-commands", AnyView(BoxCommandsPanel(live: false, commands: SampleData.boxCommands).padding(20)
                .background(Palette.card).environment(SampleData.store())), CGSize(width: 620, height: 820)),
            ("machines-provider", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.provider("daytona"))
                .environment(SampleData.store(providers: SampleData.providersEmpty))), CGSize(width: 820, height: 600)),
            ("new-work-room", AnyView(NewWorkSheet().environment(SampleData.store())), CGSize(width: 520, height: 470)),
            ("slash-menu", AnyView(VStack {
                Spacer()
                Composer(work: SampleData.works[1], blocked: false, draft: "/re")
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 560)),
            ("changes-card", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.chat[7], open: true)
                ChatItemView(item: SampleData.chat[8], work: SampleData.works[1])
                ChangesCard(changes: StoreState.turnChanges(SampleData.chat)["c9"] ?? [], work: SampleData.works[1], open: true)
                Spacer()
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 560)),
            ("subagent", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.liveChat[1])
                ToolGroup(item: SampleData.liveChat[3])
                ToolGroup(item: SampleData.liveChat[3], open: true)
                WorkingLine(since: Date().addingTimeInterval(-568))
                Spacer()
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.store(selected: "mini:w-92fa"))), CGSize(width: 760, height: 560)),
            ("composer-chips", AnyView(VStack {
                Spacer()
                Composer(work: SampleData.works[1], blocked: false)
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 220)),
            ("diff", AnyView(DiffSheet(workID: "w-324c").environment(SampleData.store())), CGSize(width: 1100, height: 720)),
            ("ship", AnyView(ShipSheet(workID: "w-cac8").environment(SampleData.store())), CGSize(width: 520, height: 560)),
            ("models-settings", AnyView(ModelsSettings(preview: SampleData.helpers, previewSelection: "codex").environment(SampleData.store())),
             CGSize(width: 780, height: 560)),
            ("models-settings-missing", AnyView(ModelsSettings(preview: SampleData.helpers, previewSelection: "agy").environment(SampleData.store())),
             CGSize(width: 780, height: 560)),
            ("brigade-update-available", AnyView(BrigadeDetail(tool: SampleData.oldBrigade, check: {}, preview: true).padding(20)
                .frame(maxHeight: .infinity, alignment: .top).background(Palette.canvas)), CGSize(width: 560, height: 260)),
            ("brigade-updating", AnyView(BrigadeDetail(tool: SampleData.oldBrigade, check: {}, phase: .updating, preview: true).padding(20)
                .frame(maxHeight: .infinity, alignment: .top).background(Palette.canvas)), CGSize(width: 560, height: 200)),
            ("brigade-update-failed", AnyView(BrigadeDetail(tool: SampleData.oldBrigade, check: {},
                                                            phase: .failed(error: "mise exited with status 1",
                                                                           output: "mise ERROR failed to install github:sddamico/brigade@0.20.0\nmise ERROR HTTP 403 rate limit exceeded",
                                                                           command: "mise use -g github:sddamico/brigade@0.20.0"),
                                                            preview: true).padding(20)
                .frame(maxHeight: .infinity, alignment: .top).background(Palette.canvas)), CGSize(width: 560, height: 320)),
            ("brigade-up-to-date", AnyView(BrigadeDetail(tool: {
                var t = SampleData.oldBrigade
                t.version = "0.20.0"
                t.latest?.newer = false
                return t
            }(), check: {}, preview: true).padding(20)
                .frame(maxHeight: .infinity, alignment: .top).background(Palette.canvas)), CGSize(width: 560, height: 200)),
            ("helper-run", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.helperChat)
                Spacer()
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 560)),
            ("box-running", AnyView(VStack(alignment: .leading, spacing: 14) {
                ToolGroup(item: SampleData.runningOnBox)
                WorkingLine(since: Date().addingTimeInterval(-568))
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(\.buildBoxName, "crispy-rigatoni")
            .environment(\.boxActivity, BoxActivity(box: "crispy-rigatoni", running: 1))
            .environment(SampleData.store(selected: "w-cac8"))), CGSize(width: 760, height: 140)),
            ("box-waking", AnyView(VStack(alignment: .leading, spacing: 14) {
                ToolGroup(item: SampleData.runningOnBox)
                WorkingLine(since: Date().addingTimeInterval(-40))
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(\.buildBoxName, "crispy-rigatoni")
            .environment(\.boxActivity, BoxActivity(box: "crispy-rigatoni", running: 0, waking: true))
            .environment(SampleData.store(selected: "w-cac8"))), CGSize(width: 760, height: 140)),
            ("box-group-done", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.markedChat)
                ToolGroup(item: SampleData.markedChat, open: true)
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(\.buildBoxName, "crispy-rigatoni")
            .environment(SampleData.store(selected: "w-cac8"))), CGSize(width: 760, height: 330)),
            ("routed-command", AnyView(VStack(alignment: .leading, spacing: 18) {
                ToolGroup(item: SampleData.routedChat, open: true)
                Spacer()
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(\.buildBoxName, "crispy-rigatoni")
            .environment(SampleData.store(selected: "w-cac8"))), CGSize(width: 760, height: 300)),
            ("workflows-page", AnyView(RootView().environment({
                let s = SampleData.store()
                s.showWorkflows = true
                s.revealRule = "wf-2"
                return s
            }())), CGSize(width: 1360, height: 820)),
            ("workflows-empty", AnyView(RootView().environment({
                let s = SampleData.store()
                s.showWorkflows = true
                s.workflows = []
                s.workflowsOn = 0
                return s
            }())), CGSize(width: 1360, height: 820)),
            ("workflows-draft-ok", AnyView(WorkflowsPage(previewDraft: SampleData.draftOK, previewSentence: SampleData.draftOK.workflow.sentence ?? "")
                .environment(SampleData.store())), CGSize(width: 1000, height: 640)),
            ("workflows-draft-invalid", AnyView(WorkflowsPage(previewDraft: SampleData.draftInvalid,
                                                              previewSentence: SampleData.draftInvalid.workflow.sentence ?? "")
                .environment(SampleData.store())), CGSize(width: 1000, height: 640)),
            ("workflows-chat", AnyView(VStack(alignment: .leading, spacing: 18) {
                ForEach(SampleData.workflowChat) { ChatItemView(item: $0, work: SampleData.works[1]) }
                Spacer()
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 420)),
            ("workflows-before-rule", AnyView(WorkflowsPage(previewDraft: SampleData.draftBefore,
                                                            previewSentence: SampleData.draftBefore.workflow.sentence ?? "")
                .environment(SampleData.store())), CGSize(width: 1000, height: 900)),
            ("workflows-plan-rule", AnyView(WorkflowsPage(previewDraft: SampleData.draftPlan,
                                                          previewSentence: SampleData.draftPlan.workflow.sentence ?? "")
                .environment(SampleData.store())), CGSize(width: 1000, height: 900)),
            ("workflows-before-chat", AnyView(VStack(alignment: .leading, spacing: 18) {
                ForEach(SampleData.beforeChat) { ChatItemView(item: $0, work: SampleData.works[1]) }
                Spacer()
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(SampleData.store())), CGSize(width: 760, height: 360)),
            ("new-work-helpers", AnyView(NewWorkSheet(previewHelpers: SampleData.helpers).environment(SampleData.store())),
             CGSize(width: 520, height: 540)),
            ("new-work-plan", AnyView(NewWorkSheet(previewPlanMode: true).environment(SampleData.store())),
             CGSize(width: 520, height: 500)),
            ("plan-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: SampleData.planPrompt, previewRound: SampleData.planRun)
            }
            .padding(24)
            .frame(width: 784)
            .background(Palette.canvas)
            .environment(SampleData.planStore())), CGSize(width: 784, height: 640)),
            ("plan-held-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: nil, previewRound: SampleData.heldPlanRun)
            }
            .padding(24)
            .frame(width: 784)
            .background(Palette.canvas)
            .environment(SampleData.heldPlanStore())), CGSize(width: 784, height: 640)),
            ("plan-after-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: nil, previewRound: SampleData.afterPlanRun,
                         previewError: "Couldn't tell the agent: the work's session isn't running")
            }
            .padding(24)
            .frame(width: 784)
            .background(Palette.canvas)
            .environment(SampleData.withTeammates(SampleData.store()))), CGSize(width: 784, height: 420)),
            ("update-available", AnyView(UpdateWindow().environment(updateStore(.available))), CGSize(width: 640, height: 500)),
            ("update-downloading", AnyView(UpdateWindow().environment(updateStore(.working(UpdateProgress(
                step: .downloading, done: 13_002_342, total: 32_505_856, detail: "Lasagna.app.zip", version: "v0.5.0"))))),
             CGSize(width: 520, height: 210)),
            ("update-error", AnyView(UpdateWindow().environment(updateStore(.failed(
                "Lasagna.app.zip doesn't match the release's checksum; nothing was installed", retry: .install)))),
             CGSize(width: 520, height: 260)),
            ("update-up-to-date", AnyView(UpdateWindow().environment(updateStore(.upToDate, latest: nil))), CGSize(width: 440, height: 140)),
            ("settings-updates", AnyView(Form { UpdateSettingsSection() }.formStyle(.grouped)
                .environment(updateStore(.idle))), CGSize(width: 620, height: 400)),
            ("teammates-page", AnyView(RootView().environment({
                let s = SampleData.withTeammates(SampleData.store())
                s.showTeammates = true
                return s
            }())), CGSize(width: 1360, height: 820)),
            ("teammates-add", AnyView(AddTeammateSheet(preview: SampleData.lookup).environment(SampleData.withTeammates(SampleData.store()))),
             CGSize(width: 560, height: 520)),
            ("teammate-refresh", AnyView(RefreshTeammateSheet(teammate: SampleData.dana, preview: SampleData.lookup.repos)
                .environment(SampleData.withTeammates(SampleData.store()))), CGSize(width: 560, height: 520)),
            ("teammate-profile", AnyView(RootView().environment({
                let s = SampleData.withTeammates(SampleData.store())
                s.showTeammates = true
                s.openTeammate = "dortiz"
                return s
            }())), CGSize(width: 1360, height: 900)),
            ("teammate-take", AnyView(VStack(alignment: .leading, spacing: 18) {
                TakeCard(take: SampleData.takeOnPR, work: SampleData.works[1])
                TakeCard(take: SampleData.takeOnPlan, work: SampleData.works[1])
                Spacer()
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(SampleData.withTeammates(SampleData.store()))), CGSize(width: 760, height: 720)),
            ("teammates-work", AnyView(RootView().environment({
                let s = SampleData.withTeammates(SampleData.store())
                s.state.chats["w-324c"]?.merge([SampleData.takeItem(SampleData.takeOnPR)])
                return s
            }())), CGSize(width: 1440, height: 900)),
            ("sidebar-collapsed", AnyView(RootView().environment({
                let s = SampleData.withTeammates(SampleData.store())
                s.sidebarCollapsed = true
                return s
            }())), CGSize(width: 1200, height: 760)),
            ("footer-restart-to-update", AnyView(Sidebar().environment(updateStore(.idle, staged: true))), CGSize(width: 280, height: 560)),
            ("work-window", AnyView(WorkWindowContent(workID: "w-324c", pane: WorkPane(popout: "w-324c", showDetails: false))
                .environment(popped(["w-324c"]))), CGSize(width: 920, height: 780)),
            ("work-window-details", AnyView(WorkWindowContent(workID: "w-cac8", pane: WorkPane(popout: "w-cac8", showDetails: true))
                .environment(popped(["w-cac8"]))), CGSize(width: 1100, height: 780)),
            ("sidebar-in-window", AnyView(Sidebar().environment(popped(["w-324c", "mini:w-92fa"]))), CGSize(width: 300, height: 620)),
            ("sidebar-area-editor", AnyView(Sidebar().environment(areaStore(editing: true))), CGSize(width: 300, height: 1180)),
            ("sidebar-area-collapsed", AnyView(Sidebar().environment(areaStore(editing: false))), CGSize(width: 300, height: 860)),
            ("settings-general", AnyView(GeneralSettings().environment(SampleData.store())), CGSize(width: 620, height: 640)),
        ]
        for (name, view, size) in sheets {
            for dark in [true, false] {
                let png = try render(view, size: size, dark: dark)
                if let folder {
                    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                    try png.write(to: folder.appendingPathComponent("\(name)-\(dark ? "dark" : "light").png"))
                }
            }
        }
        for (name, store) in cases {
            for dark in [true, false] {
                let png = try render(RootView().environment(store), size: CGSize(width: 1440, height: 900), dark: dark)
                XCTAssertGreaterThan(png.count, 10_000, name)
                if let folder {
                    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                    try png.write(to: folder.appendingPathComponent("\(name)-\(dark ? "dark" : "light").png"))
                }
            }
        }
    }

    /// Cloud Lasagna machines: their pages in Settings > Machines, the
    /// sign-in cards, the repos and Claude setup steps, the New machine
    /// wizard's new steps, AWS's screens, the SSH host picker, and a
    /// sleeping machine in New work, the sidebar and the chat.
    func testRenderCloudMachines() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let cloud = SampleData.cloudStore()
        func settings(_ id: String, _ s: AppStore? = nil) -> AnyView {
            AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud(id)).environment(s ?? SampleData.cloudStore()))
        }
        func card(_ m: Machine, _ change: (inout MachineSetup) -> Void) -> AnyView {
            var m = m
            change(&m.cloud!.machine!)
            return AnyView(ScrollView {
                LasagnaMachineCard(machine: m, box: m.cloud!, live: false,
                                   previewRepos: SampleData.repoOptions, previewClaude: SampleData.claudeItems)
                    .padding(20)
            }
            .background(Palette.card).environment(SampleData.cloudStore()))
        }
        func wizard(_ d: NewMachineDraft) -> AnyView {
            AnyView(NewMachineWizard(draft: d, repos: SampleData.repoNames, live: false, preview: SampleData.wizardPreview) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card).environment(SampleData.cloudStore()))
        }
        let wide = CGSize(width: 860, height: 760)
        let tall = CGSize(width: 860, height: 1000)
        let sheet = CGSize(width: 640, height: 620)
        var awsWhere = SampleData.machineDraft(.size, provider: "aws")
        awsWhere.aws.subnetId = nil
        var where_ = NewMachineDraft()
        where_.provider = "aws"
        var purpose = NewMachineDraft()
        purpose.provider = "daytona"
        purpose.role = MachineRole.machine
        purpose.step = .purpose
        var access = SampleData.machineDraft(.access, provider: "aws")
        access.awsChecked = false
        var account = SampleData.machineDraft(.account, provider: "aws")
        account.aws.tags = nil
        let shots: [(String, AnyView, CGSize)] = [
            ("machines-cloud-asleep", settings("sb-7"), wide),
            ("machines-cloud-signin", settings("i-0a1b2c3d4e5f60718"), tall),
            ("machines-cloud-failed", settings("sb-9"), tall),
            ("machines-cloud-ssh", settings("devbox"), wide),
            ("machines-cloud-build-box", settings("sb-1", cloud), wide),
            ("machine-destroying", { () -> AnyView in
                var m = SampleData.alDente
                m.cloud!.pending = "deleting"
                return AnyView(LasagnaMachineCard(machine: m, box: m.cloud!, live: false).padding(20)
                    .frame(width: 820).background(Palette.card).environment(SampleData.cloudStore()))
            }(), wide),
            ("machine-claude-signin", card(SampleData.alDente) { m in
                m.signin.github = SampleData.signedIn.github
                m.signin.claude = SignIn(state: SignInState.waiting, url: "https://claude.ai/oauth/authorize?code=true")
            }, CGSize(width: 820, height: 900)),
            ("machine-signin-expired", card(SampleData.devbox) { m in
                m.signin.claude = SignIn(state: SignInState.signedOut)
            }, CGSize(width: 820, height: 900)),
            ("machine-repos", card(SampleData.alDente) { m in
                m.stages = SampleData.stages(done: 3)
                m.signin = SampleData.signedIn
            }, CGSize(width: 820, height: 1000)),
            ("machine-claude-setup", card(SampleData.alDente) { m in
                m.stages = SampleData.stages(done: 4)
                m.signin = SampleData.signedIn
            }, CGSize(width: 820, height: 1000)),
            ("make-machine", AnyView(MakeMachineSheet(name: "crispy-rigatoni", provider: "daytona", id: "sb-1", works: 1, live: false) { _ in }
                .environment(cloud)), CGSize(width: 560, height: 520)),
            ("adopt-sandbox", AnyView(AdoptSandboxSheet(live: false, preview: SampleData.adoptable) { _ in }
                .environment(cloud)), CGSize(width: 560, height: 360)),
            ("new-machine-where", wizard(where_), sheet),
            ("new-machine-what-for", wizard(purpose), sheet),
            ("new-machine-aws-access", wizard(access), sheet),
            ("new-machine-aws-account", wizard(account), sheet),
            ("new-machine-aws-where", wizard(awsWhere), sheet),
            ("new-machine-ssh-host", wizard(SampleData.machineDraft(.host, provider: "ssh")), sheet),
            ("new-machine-machine-repos", wizard(SampleData.machineDraft(.repos)), sheet),
            ("new-machine-claude", wizard(SampleData.machineDraft(.claude)), sheet),
            ("new-machine-machine-review", wizard(SampleData.machineDraft(.review)), sheet),
            ("new-machine-aws-review", wizard(SampleData.machineDraft(.review, provider: "aws")), sheet),
            ("aws-sso", AnyView(AWSSSOSheet(live: false) { _ in }.environment(cloud)), CGSize(width: 520, height: 520)),
            ("aws-keys", AnyView(AWSKeysSheet(live: false) { _ in }.environment(cloud)), CGSize(width: 480, height: 500)),
            ("aws-provider", AnyView(ScrollView {
                AWSProviderPanel(provider: SampleData.aws, live: false, preview: SampleData.wizardPreview).padding(20)
            }.background(Palette.card).environment(cloud)), CGSize(width: 600, height: 860)),
            ("token-sheet", AnyView(TokenSheet(tool: "claude", machine: "al-dente") { _, _ in }.environment(cloud)), CGSize(width: 480, height: 360)),
            ("new-work-cloud", AnyView(NewWorkSheet(previewNode: "zesty-orzo").environment(cloud)), CGSize(width: 520, height: 500)),
            ("sidebar-waking", AnyView(Sidebar().environment(SampleData.cloudStore(waking: true))), CGSize(width: 300, height: 660)),
            ("chat-waking", AnyView(RootView().environment(SampleData.cloudStore(selected: SampleData.orzoWork.id, waking: true))),
             CGSize(width: 1440, height: 900)),
            ("chat-asleep", AnyView(RootView().environment(SampleData.cloudStore(selected: SampleData.orzoWork.id))),
             CGSize(width: 1440, height: 900)),
        ]
        for (name, view, size) in shots {
            for dark in [true, false] {
                let png = try render(view, size: size, dark: dark)
                XCTAssertGreaterThan(png.count, 10_000, name)
                try keep(png, "cloud/\(name)-\(dark ? "dark" : "light")")
            }
        }
    }

    /// Pairing: the right panel's two tabs, asking in the tab, the @ list,
    /// the chat's cards and the New work chip.
    func testRenderPairing() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let paired = SampleData.works.first { $0.id == SampleData.pairID }.map { w -> Work in
            var w = w
            w.pair = SampleData.danaPair
            return w
        }!
        let views: [(String, AnyView, CGSize)] = [
            ("pair-tab", AnyView(RootView().environment(SampleData.withPairing(SampleData.store()))), CGSize(width: 1440, height: 900)),
            ("pair-details-tab", AnyView(RootView().environment(SampleData.withPairing(SampleData.store(), tab: .details))),
             CGSize(width: 1440, height: 900)),
            ("pair-ask", AnyView(PairTab(work: paired, pair: SampleData.danaPair).frame(width: 340)
                .environment(SampleData.withPairing(SampleData.store()))), CGSize(width: 340, height: 860)),
            ("pair-mention", AnyView(VStack {
                Spacer()
                Composer(work: paired, blocked: false, draft: "@")
            }
            .padding(24)
            .background(Palette.canvas)
            .environment(SampleData.withPairing(SampleData.store()))), CGSize(width: 760, height: 420)),
            ("pair-chat-cards", AnyView(VStack(alignment: .leading, spacing: 18) {
                ForEach(SampleData.pairChat, id: \.id) { ChatItemView(item: $0, work: paired) }
                Spacer()
            }
            .padding(24)
            .frame(width: 760, alignment: .leading)
            .background(Palette.canvas)
            .environment(SampleData.withPairing(SampleData.store()))), CGSize(width: 760, height: 420)),
            ("pair-new-work", AnyView(NewWorkSheet(previewPair: "dortiz").environment(SampleData.withTeammates(SampleData.store()))),
             CGSize(width: 520, height: 720)),
            ("pair-auto-send", AnyView(PairTab(work: paired, pair: SampleData.danaPair).frame(width: 340)
                .environment({
                    let s = SampleData.withPairing(SampleData.store())
                    s.slot(SampleData.pairID).pair?.autoSend = true
                    s.slot(SampleData.pairID).pair?.items?[4].queued = true
                    return s
                }())), CGSize(width: 340, height: 860)),
            ("pair-send-all", AnyView(PairTab(work: paired, pair: SampleData.danaPair).frame(width: 340)
                .environment(SampleData.withPairing(SampleData.store()))), CGSize(width: 340, height: 300)),
            ("phone-sheet", AnyView(PhoneSheet(workID: SampleData.pairID, preview: WebStatus(enabled: true, listening: "0.0.0.0:7433", addresses: [
                WebAddress(interface: "en0", host: "192.0.2.10", url: "http://192.0.2.10:7433/?token=sample-token"),
                WebAddress(interface: "en7", host: "192.0.2.77", url: "http://192.0.2.77:7433/?token=sample-token"),
            ])).environment(SampleData.store())), CGSize(width: 420, height: 620)),
            ("phone-sheet-off", AnyView(PhoneSheet(workID: nil, preview: WebStatus(enabled: false)).environment(SampleData.store())),
             CGSize(width: 420, height: 300)),
        ]
        for (name, view, size) in views {
            for dark in [true, false] {
                let png = try render(view, size: size, dark: dark)
                XCTAssertGreaterThan(png.count, 10_000, name)
                if let folder {
                    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                    try png.write(to: folder.appendingPathComponent("\(name)-\(dark ? "dark" : "light").png"))
                }
            }
        }
    }

    /// A card that sent the agent something, in each state: sending,
    /// delivered (with the quiet Send again), didn't reach the agent (with
    /// Send again), and an old round with no delivery kept.
    func testRenderDeliveryStates() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let work = SampleData.works.first { $0.id == "w-324c" }!
        func before(_ id: String, _ d: DeliveryStatus?) -> WorkflowRun {
            var r = SampleData.beforeRun(id, phase: "sent", ago: 120)
            r.delivery = d
            return r
        }
        let runs = [
            before("wr-21", DeliveryStatus(id: "dl-1", state: DeliveryState.sending, attempts: 1)),
            before("wr-22", DeliveryStatus(id: "dl-2", state: DeliveryState.delivered, attempts: 1)),
            before("wr-23", DeliveryStatus(id: "dl-3", state: DeliveryState.failed,
                                           error: "it was typed in, but no turn with it appeared", attempts: 3)),
            before("wr-24", nil),
        ]
        let view = VStack(alignment: .leading, spacing: 14) {
            ForEach(runs, id: \.id) { WorkflowChatCard(run: $0, work: work) }
            Spacer()
        }
        .padding(24)
        .frame(width: 760, alignment: .leading)
        .background(Palette.canvas)
        .environment(SampleData.store())
        for dark in [true, false] {
            let png = try render(view, size: CGSize(width: 760, height: 760), dark: dark)
            XCTAssertGreaterThan(png.count, 10_000)
            try keep(png, "delivery-states-\(dark ? "dark" : "light")")
        }
    }

    /// The approval bar: one waiting, in the main window over another work,
    /// and three stacked and opened; then Settings > Approvals.
    func testRenderApprovals() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let one = SampleData.approvalStore(1)
        let three = SampleData.approvalStore(3)
        let cases: [(String, AnyView, CGSize)] = [
            ("approval-bar-one", AnyView(RootView().environment(one)), CGSize(width: 1360, height: 700)),
            ("approval-bar-stacked", AnyView(RootView().environment(three)), CGSize(width: 1360, height: 700)),
            ("approval-bar-stacked-open", AnyView(VStack {
                ApprovalBar(open: true)
                Spacer()
            }
            .padding(.top, 16)
            .background(Palette.canvas)
            .environment(three)), CGSize(width: 900, height: 230)),
            ("settings-approvals", AnyView(ApprovalsSettings(live: false, settings: SampleData.approvalSettings,
                                                             repos: SampleData.repoNames.map(\.name))
                .environment(one)), CGSize(width: 820, height: 600)),
        ]
        XCTAssertEqual(three.pendingApprovals.map(\.id), ["a-11", "a-12", "mini:a-3"])
        for (name, view, size) in cases {
            for dark in [true, false] {
                let png = try render(view, size: size, dark: dark)
                XCTAssertGreaterThan(png.count, 10_000, name)
                try keep(png, "\(name)-\(dark ? "dark" : "light")")
            }
        }
    }

    /// The README's pictures, at the sizes and in the modes the README uses.
    /// Regenerate them with
    /// `LASAGNA_SNAPSHOTS=../docs/images swift test --filter SnapshotTests/testRenderReadme`
    /// and shrink them: full windows to 1600px wide, the rest to 1200px and
    /// the themes to 800px.
    func testRenderReadme() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        defer {
            ThemeFixture.use("lasagna")
            PaneWidth.details.save(PaneWidth.details.standard)
        }
        let window = CGSize(width: 1600, height: 1000)
        func root(_ s: AppStore) -> AnyView { AnyView(RootView().environment(s)) }
        func chatColumn(_ s: AppStore, @ViewBuilder _ content: () -> some View) -> AnyView {
            AnyView(VStack(alignment: .leading, spacing: 18) { content(); Spacer(minLength: 0) }
                .padding(24).frame(width: 760, alignment: .leading).background(Palette.canvas).environment(s))
        }
        let paired = SampleData.works.first { $0.id == SampleData.pairID }.map { w -> Work in
            var w = w
            w.pair = SampleData.danaPair
            return w
        }!
        let hero = SampleData.withPairing(SampleData.store())
        hero.detailsWidth = 340
        let collapsed = SampleData.withTeammates(SampleData.store())
        collapsed.sidebarCollapsed = true
        let workflows = SampleData.store()
        workflows.showWorkflows = true
        workflows.revealRule = "wf-2"
        let teammates = SampleData.withTeammates(SampleData.store())
        teammates.showTeammates = true
        let profile = SampleData.withTeammates(SampleData.store())
        profile.showTeammates = true
        profile.openTeammate = "dortiz"
        let approvals = SampleData.approvalStore(3)
        let autoSend = SampleData.withPairing(SampleData.store())
        autoSend.slot(SampleData.pairID).pair?.autoSend = true
        autoSend.slot(SampleData.pairID).pair?.items?[4].queued = true
        let deliveryWork = SampleData.works.first { $0.id == "w-324c" }!
        let deliveries: [WorkflowRun] = [
            ("wr-21", DeliveryStatus(id: "dl-1", state: DeliveryState.sending, attempts: 1)),
            ("wr-22", DeliveryStatus(id: "dl-2", state: DeliveryState.delivered, attempts: 1)),
            ("wr-23", DeliveryStatus(id: "dl-3", state: DeliveryState.failed,
                                         error: "it was typed in, but no turn with it appeared", attempts: 3)),
        ].map { id, d in
            var r = SampleData.beforeRun(id, phase: "sent", ago: 120)
            r.delivery = d
            return r
        }
        let quickStore = SampleData.withTeammates(SampleData.store())
        let quick = QuickNewWork(store: quickStore, draft: NewWorkDraft(planMemory: PlanModeMemory(defaults: {
            let d = UserDefaults(suiteName: "readme-quick-new-work")!
            d.removePersistentDomain(forName: "readme-quick-new-work")
            return d
        }())))
        quick.draft.summary = "Add retries with backoff to the billing-service webhook client, and a test for the 503 case"
        quick.draft.setPlanMode(true)
        quick.draft.pair = "dortiz"
        quick.draft.images = [("screenshot.png", Data())]
        let phone = WebStatus(enabled: true, listening: "0.0.0.0:7433", addresses: [
            WebAddress(interface: "en0", host: "192.0.2.10", url: "http://192.0.2.10:7433/?token=sample-token"),
            WebAddress(interface: "utun4", host: "100.101.102.103", url: "http://100.101.102.103:7433/?token=sample-token"),
        ])
        let shots: [(String, AnyView, CGSize, Bool)] = [
            ("hero-pair", root(hero), window, true),
            ("chat", root(SampleData.withTeammates(SampleData.store())), window, false),
            ("live-progress", root(SampleData.store(selected: "mini:w-92fa")), window, true),
            ("slash-menu", AnyView(VStack {
                Spacer()
                Composer(work: SampleData.works[1], blocked: false, draft: "/re")
            }.padding(24).background(Palette.canvas).environment(SampleData.store())), CGSize(width: 760, height: 560), true),
            ("diff", AnyView(DiffSheet(workID: "w-324c").environment(SampleData.store())), CGSize(width: 1100, height: 720), true),
            ("work-window", AnyView(WorkWindowContent(workID: "w-324c", pane: WorkPane(popout: "w-324c", showDetails: false))
                .environment(popped(["w-324c"]))), CGSize(width: 920, height: 780), true),
            ("sidebar-collapsed", root(collapsed), CGSize(width: 1200, height: 780), true),
            ("sidebar-areas", AnyView(Sidebar().environment(areaStore(editing: false))), CGSize(width: 300, height: 860), true),
            ("workflows-page", root(workflows), CGSize(width: 1360, height: 820), true),
            ("plan-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: SampleData.planPrompt, previewRound: SampleData.planRun)
            }.padding(24).frame(width: 784).background(Palette.canvas).environment(SampleData.planStore())),
             CGSize(width: 784, height: 640), true),
            ("plan-held-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: nil, previewRound: SampleData.heldPlanRun)
            }.padding(24).frame(width: 784).background(Palette.canvas).environment(SampleData.heldPlanStore())),
             CGSize(width: 784, height: 640), true),
            ("plan-after-card", AnyView(VStack {
                Spacer()
                PlanCard(work: SampleData.planWork, prompt: nil, previewRound: SampleData.afterPlanRun)
            }.padding(24).frame(width: 784).background(Palette.canvas).environment(SampleData.withTeammates(SampleData.store()))),
             CGSize(width: 784, height: 380), true),
            ("new-work-plan", AnyView(NewWorkSheet(previewPlanMode: true).environment(SampleData.store())),
             CGSize(width: 520, height: 530), true),
            ("workflows-before-rule", AnyView(WorkflowsPage(previewDraft: SampleData.draftBefore,
                                                            previewSentence: SampleData.draftBefore.workflow.sentence ?? "")
                .environment(SampleData.store())), CGSize(width: 1000, height: 900), false),
            ("workflows-before-chat", chatColumn(SampleData.store()) {
                ForEach(SampleData.beforeChat) { ChatItemView(item: $0, work: SampleData.works[1]) }
            }, CGSize(width: 760, height: 360), true),
            ("teammates-page", root(teammates), CGSize(width: 1360, height: 820), true),
            ("teammate-profile", root(profile), CGSize(width: 1360, height: 900), true),
            ("teammate-take", chatColumn(SampleData.withTeammates(SampleData.store())) {
                TakeCard(take: SampleData.takeOnPR, work: SampleData.works[1])
                TakeCard(take: SampleData.takeOnPlan, work: SampleData.works[1])
            }, CGSize(width: 760, height: 720), true),
            ("pair-chat-cards", chatColumn(SampleData.withPairing(SampleData.store())) {
                ForEach(SampleData.pairChat, id: \.id) { ChatItemView(item: $0, work: paired) }
            }, CGSize(width: 760, height: 400), true),
            ("pair-new-work", AnyView(NewWorkSheet(previewPair: "dortiz").environment(SampleData.withTeammates(SampleData.store()))),
             CGSize(width: 520, height: 640), true),
            ("machines", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.thisMac)
                .environment(SampleData.store())), CGSize(width: 820, height: 600), true),
            ("new-work-room", AnyView(NewWorkSheet().environment(SampleData.store())), CGSize(width: 520, height: 470), true),
            ("machines-box", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("sb-1"))
                .environment(SampleData.store())), CGSize(width: 820, height: 640), true),
            ("update-available", AnyView(UpdateWindow().environment(updateStore(.available))), CGSize(width: 640, height: 500), true),
            ("settings-general", AnyView(GeneralSettings().environment(SampleData.store())), CGSize(width: 620, height: 688), false),
            ("approval-bar", AnyView(ApprovalBar(open: true)
                .padding(.vertical, 16)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                .background(Palette.canvas)
                .ignoresSafeArea()
                .environment(approvals)), CGSize(width: 860, height: 136), true),
            ("settings-approvals", AnyView(ApprovalsSettings(live: false, settings: SampleData.approvalSettings,
                                                             repos: SampleData.repoNames.map(\.name))
                .environment(approvals)), CGSize(width: 820, height: 520), true),
            ("delivery", chatColumn(SampleData.store()) {
                ForEach(deliveries, id: \.id) { WorkflowChatCard(run: $0, work: deliveryWork) }
            }, CGSize(width: 760, height: 548), true),
            ("pair-auto-send", AnyView(PairTab(work: paired, pair: SampleData.danaPair).frame(width: 400)
                .frame(maxWidth: .infinity, maxHeight: .infinity).background(Palette.canvas)
                .environment(autoSend)), CGSize(width: 400, height: 700), true),
            ("quick-new-work", AnyView(GlassStandIn(dark: true, radius: QuickMetrics.radius) { QuickNewWorkView(model: quick) }
                .environment(quickStore)), CGSize(width: 780, height: 300), true),
            ("cloud-machine-signin", AnyView(MachinesSettings(live: false, previewSelection: MachinesSelection.cloud("i-0a1b2c3d4e5f60718"))
                .environment(SampleData.cloudStore())), CGSize(width: 860, height: 1000), true),
            ("new-machine-where", AnyView(NewMachineWizard(draft: {
                var d = NewMachineDraft()
                d.provider = "aws"
                return d
            }(), repos: SampleData.repoNames, live: false, preview: SampleData.wizardPreview) { _ in }
                .padding(22).frame(width: 640, height: 620).background(Palette.card)
                .environment(SampleData.cloudStore())), CGSize(width: 640, height: 620), true),
            ("new-work-cloud", AnyView(NewWorkSheet(previewNode: "zesty-orzo").environment(SampleData.cloudStore())),
             CGSize(width: 520, height: 500), true),
            ("phone-sheet", AnyView(PhoneSheet(workID: SampleData.pairID, preview: phone)
                .frame(maxHeight: .infinity, alignment: .top).background(Palette.card.ignoresSafeArea())
                .environment(SampleData.store())), CGSize(width: 420, height: 548), true),
        ]
        for (name, view, size, dark) in shots {
            let png = try render(view, size: size, dark: dark)
            XCTAssertGreaterThan(png.count, 10_000, name)
            try keep(png, "\(name)-\(dark ? "dark" : "light")")
        }
        for (id, dark) in [("lasagna", true), ("lasagna", false), ("terminal", true),
                           ("msdos", true), ("win95", false), ("comrade", true)] {
            ThemeFixture.use(id)
            let png = try render(RootView().environment(SampleData.store()),
                                 size: CGSize(width: 1200, height: 760), dark: dark)
            XCTAssertGreaterThan(png.count, 10_000, id)
            try keep(png, "themes/\(id)-\(dark ? "dark" : "light")")
        }
    }

    /// The sample store's areas: with the new area editor open for a
    /// dragged work, or with Web collapsed while a work there needs you.
    private func areaStore(editing: Bool) -> AppStore {
        let s = SampleData.store()
        if editing {
            s.areaEditor = AreaEditing(id: nil, work: "mini:w-d426")
        } else {
            s.areas.areas?[1].collapsed = true
        }
        return s
    }

    /// The sample store with works open in windows of their own.
    private func popped(_ ids: [String]) -> AppStore {
        let s = SampleData.store()
        s.popouts = ids
        return s
    }

    /// The main window in a few themes, and the theme picker.
    func testRenderThemes() throws {
        _ = NSApplication.shared
        defer { ThemeFixture.use("lasagna") }
        for (id, dark) in [("lasagna", true), ("win95", false), ("msdos", true), ("terminal", true),
                           ("win95", true), ("c64", true), ("solarized", false)] {
            ThemeFixture.use(id)
            let png = try render(RootView().environment(SampleData.store(selected: "w-1a2b")),
                                 size: CGSize(width: 1440, height: 900), dark: dark)
            XCTAssertGreaterThan(png.count, 10_000, id)
            try keep(png, "theme-\(id)-\(dark ? "dark" : "light")")
        }
        ThemeFixture.use("win95")
        let picker = try render(AppearanceSettings(preview: ThemeFixture.info.themes).environment(SampleData.store()),
                                size: CGSize(width: 820, height: 600), dark: false)
        try keep(picker, "theme-picker-light")
    }

    /// A theme from the daemon restyles an open window in place: the same
    /// hosting view draws the new canvas without being rebuilt.
    func testThemeSwitchesLive() throws {
        _ = NSApplication.shared
        defer { ThemeFixture.use("lasagna") }
        ThemeFixture.use("lasagna")
        let size = CGSize(width: 900, height: 600)
        let host = NSHostingView(rootView: RootView().environment(SampleData.store(selected: "w-1a2b")).frame(width: size.width, height: size.height))
        host.appearance = NSAppearance(named: .darkAqua)
        let window = NSWindow(contentRect: CGRect(origin: .zero, size: size), styleMask: [.titled], backing: .buffered, defer: false)
        window.contentView = host
        func canvas() throws -> String {
            for _ in 0..<5 { RunLoop.main.run(until: Date().addingTimeInterval(0.1)) }
            host.layoutSubtreeIfNeeded()
            let rep = try XCTUnwrap(host.bitmapImageRepForCachingDisplay(in: host.bounds))
            host.cacheDisplay(in: host.bounds, to: rep)
            // A spot of empty canvas in the chat, above its empty-state note.
            return try XCTUnwrap(rep.colorAt(x: rep.pixelsWide * 55 / 100, y: rep.pixelsHigh * 3 / 10)?.usingColorSpace(.sRGB)).hexString
        }
        XCTAssertEqual(try canvas(), "000000")
        ThemeFixture.use("msdos")
        // MS-DOS blue (#0000aa, give or take the display's colour space).
        let rgb = try XCTUnwrap(UInt32(try canvas(), radix: 16))
        XCTAssertLessThan(rgb >> 16, 0x20)
        XCTAssertGreaterThan(rgb & 0xff, 0x90)
    }

    /// The Quick new work panel and the toast after a start, dark and light.
    /// The system blur doesn't draw offscreen, so a soft fill over a
    /// wallpaper stands in for it; the tint, edge and highlight are real.
    func testRenderQuickNewWork() throws {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        let store = SampleData.withTeammates(SampleData.store())
        let d = UserDefaults(suiteName: "quick-new-work-snapshots")!
        d.removePersistentDomain(forName: "quick-new-work-snapshots")
        let model = QuickNewWork(store: store, draft: NewWorkDraft(planMemory: PlanModeMemory(defaults: d)))
        model.draft.summary = "Add retries with backoff to the billing-service webhook client, and a test for the 503 case"
        model.draft.setPlanMode(true)
        model.draft.pair = "dortiz"
        model.draft.images = [("screenshot.png", Data())]
        let toast = WorkStartedToast(workID: "w-1", planning: true,
                                     summary: "Add retries with backoff to the billing-service webhook client, and a test for the 503 case",
                                     detail: "billing-service · This Mac")
        for dark in [true, false] {
            let panel = try render(GlassStandIn(dark: dark, radius: QuickMetrics.radius) { QuickNewWorkView(model: model) }
                .environment(store), size: CGSize(width: 780, height: 300), dark: dark)
            XCTAssertGreaterThan(panel.count, 10_000)
            try keep(panel, "quick-new-work-\(dark ? "dark" : "light")")
            let note = try render(GlassStandIn(dark: dark, radius: ToastMetrics.radius) { WorkStartedToastView(toast: toast) }
                .environment(store), size: CGSize(width: 420, height: 140), dark: dark)
            try keep(note, "quick-new-work-toast-\(dark ? "dark" : "light")")
        }
    }

    /// The sample store with an update in the given state.
    private func updateStore(_ phase: UpdatePhase, latest: String? = "v0.5.0", staged: Bool = false) -> AppStore {
        let s = SampleData.store()
        var st = SampleData.updateStatus
        st.latest = latest
        if latest == nil { st.current = "v0.5.0" }
        st.notice = latest != nil
        if staged {
            st.staged = latest
            st.settings.autoInstall = true
        }
        s.updates.status = st
        s.updates.phase = phase
        return s
    }

    private func keep(_ png: Data, _ name: String) throws {
        guard let folder else { return }
        let url = folder.appendingPathComponent(name + ".png")
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try png.write(to: url)
    }

    private func render(_ view: some View, size: CGSize, dark: Bool) throws -> Data {
        let host = NSHostingView(rootView: view.frame(width: size.width, height: size.height))
        host.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        let window = NSWindow(contentRect: CGRect(origin: .zero, size: size),
                              styleMask: [.titled, .fullSizeContentView], backing: .buffered, defer: false)
        window.titlebarAppearsTransparent = true
        window.appearance = host.appearance
        window.contentView = host
        host.layoutSubtreeIfNeeded()
        // Let SwiftUI lay out, load fonts and settle lists.
        for _ in 0..<5 { RunLoop.main.run(until: Date().addingTimeInterval(0.1)) }
        host.layoutSubtreeIfNeeded()
        let rep = try XCTUnwrap(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: rep)
        return try XCTUnwrap(rep.representation(using: .png, properties: [:]))
    }
}

/// A wallpaper with a soft fill where the system blur would be, for
/// drawing glass offscreen.
private struct GlassStandIn<Content: View>: View {
    let dark: Bool
    let radius: CGFloat
    @ViewBuilder let content: () -> Content

    var body: some View {
        ZStack {
            LinearGradient(colors: dark ? [Color(red: 0.12, green: 0.16, blue: 0.30), Color(red: 0.35, green: 0.18, blue: 0.30)]
                                        : [Color(red: 0.62, green: 0.76, blue: 0.95), Color(red: 0.95, green: 0.78, blue: 0.70)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
                .ignoresSafeArea()
            content()
                .background(RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .fill(dark ? Color(white: 0.13, opacity: 0.82) : Color(white: 0.96, opacity: 0.78)))
                .shadow(color: .black.opacity(0.35), radius: 24, y: 12)
        }
    }
}
