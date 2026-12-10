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

    /// Guest teammates: the page with guests and suggestions, the add
    /// sheet's states, building and ready, the profile, and guests where
    /// teammates show (the details line, a plan card, the pair tab).
    func testRenderGuests() throws {
        for (name, view, size, dark) in guestShots() {
            let png = try render(view, size: size, dark: dark)
            XCTAssertGreaterThan(png.count, 10_000, name)
            if let folder {
                try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                try png.write(to: folder.appendingPathComponent("\(name)-\(dark ? "dark" : "light").png"))
            }
        }
    }

    /// The guest pictures the README shows. Regenerate with
    /// `LASAGNA_SNAPSHOTS=../docs/images swift test --filter SnapshotTests/testRenderReadmeGuests`
    /// and shrink them to 1200px wide (full windows 1600px).
    func testRenderReadmeGuests() throws {
        let readme: Set<String> = ["teammates-guests", "guest-suggested", "guest-add", "guest-add-suggested", "guest-profile",
                                   "guest-ready", "guest-details-line"]
        for (name, view, size, dark) in guestShots() where dark && readme.contains(name) {
            let png = try render(view, size: size, dark: true)
            XCTAssertGreaterThan(png.count, 10_000, name)
            try keep(png, "\(name)-dark")
        }
    }

    private func guestShots() -> [(String, AnyView, CGSize, Bool)] {
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        func page(_ s: AppStore) -> AppStore {
            s.showTeammates = true
            return s
        }
        let profile = page(SampleData.withGuests(SampleData.store()))
        profile.openTeammate = "mkovacs"
        let hidden = page(SampleData.withGuests(SampleData.store()))
        hidden.suggestions.hidden = true
        hidden.suggestions.new = false
        var guestRound = SampleData.afterPlanRun
        guestRound.planning?.takes = [PlanTake(login: "mkovacs", name: "Mira Kovacs", state: "done", concerns: [
            PreReviewFinding(id: "f1", say: "Step 3 drops fsync. In quill-db Mira has blocked that unless it's behind a flag; say what a crash mid-batch loses.",
                             from: "b-m2", fromText: "fsync skipped \"for speed\" without a flag"),
        ])]
        let miraPair = WorkPair(login: "mkovacs", name: "Mira Kovacs", avatar: false, chattiness: Chattiness.normal)
        let paired = SampleData.withGuests(SampleData.withPairing(SampleData.store()))
        paired.mutate { st in
            if let i = st.works.firstIndex(where: { $0.id == SampleData.pairID }) { st.works[i].pair = miraPair }
        }
        let full = CGSize(width: 1360, height: 1000)
        var shots: [(String, AnyView, CGSize, Bool)] = []
        for dark in [true, false] {
            shots += [
                ("teammates-guests", AnyView(RootView().environment(page(SampleData.withGuests(SampleData.store())))), CGSize(width: 1360, height: 1400), dark),
                ("guest-suggested", AnyView(ScrollView { SuggestedGuests().padding(24) }.frame(width: 960).background(Palette.canvas)
                    .environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 960, height: 560), dark),
                ("guest-building", AnyView(RootView().environment({
                    let s = page(SampleData.withGuests(SampleData.store(), building: true))
                    s.suggestions.new = false
                    return s
                }())), full, dark),
                ("guest-ready", AnyView(RootView().environment({
                    let s = page(SampleData.withGuests(SampleData.store(), ready: true))
                    s.suggestions.new = false
                    return s
                }())), full, dark),
                ("guest-suggestions-hidden", AnyView(RootView().environment(hidden)), full, dark),
                ("guest-add", AnyView(AddGuestSheet(preview: SampleData.guestLookup).environment(SampleData.withGuests(SampleData.store()))),
                 CGSize(width: 600, height: 690), dark),
                ("guest-add-suggested", AnyView(AddGuestSheet(suggestion: SampleData.hanaSuggestion, preview: SampleData.suggestedLookup)
                    .environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 600, height: 580), dark),
                ("guest-add-in-org", AnyView(AddGuestSheet(preview: SampleData.inOrgLookup).environment(SampleData.withGuests(SampleData.store()))),
                 CGSize(width: 600, height: 400), dark),
                ("guest-add-tabs", AnyView(AddPeopleSheet(request: AddSheetRequest(guest: true), previewGuest: SampleData.guestLookup)
                    .environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 600, height: 820), dark),
                ("guest-profile", AnyView(RootView().environment(profile)), CGSize(width: 1360, height: 1150), dark),
                ("guest-details-line", AnyView(ReviewersSection(work: SampleData.works[3]).padding(16)
                    .frame(width: 340, height: 222, alignment: .top)
                    .background(Palette.canvas).environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 340, height: 222), dark),
                ("guest-plan-card", AnyView(VStack {
                    Spacer()
                    PlanCard(work: SampleData.planWork, prompt: nil, previewRound: guestRound)
                }
                .padding(24).frame(width: 784).background(Palette.canvas)
                .environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 784, height: 260), dark),
                ("guest-pair-tab", AnyView(RootView().environment(paired)), CGSize(width: 1440, height: 900), dark),
                ("guest-sidebar-pill", AnyView(Sidebar().environment(SampleData.withGuests(SampleData.store()))), CGSize(width: 280, height: 560), dark),
            ]
        }
        return shots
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
