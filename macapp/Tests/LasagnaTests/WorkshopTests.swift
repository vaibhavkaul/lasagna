import AppKit
import SwiftUI
import XCTest
@testable import Lasagna

@MainActor
final class WorkshopTests: XCTestCase {
    /// A project (p) with a linked task, one being built, and two queued
    /// behind it; and a task of the user's own (mine).
    override func setUp() { _ = NSApplication.shared }

    private func shop(area: String?) throws -> AppStore {
        let works = [("p", "idle"), ("a", "working"), ("b", "queued"), ("c", "queued"), ("mine", "idle")]
            .map { #"{"id":"\#($0.0)","summary":"Task \#($0.0)","status":"\#($0.1)"}"# }.joined(separator: ",")
        let place = area.map { #""p":{"area":"\#($0)","position":1}"# } ?? ""
        let json = """
        {"type":"snapshot","works":[\(works)],
         "stages":{"stages":{"p":{"stage":"building"},"a":{"stage":"building"},"b":{"stage":"queued"},"c":{"stage":"queued"}}},
         "areas":{"areas":[{"id":"ar-1","name":"Sign-in","color":"#3fb950","position":1}],"places":{\(place)}},
         "projects":{"projects":{"p":{"id":"p","subtasks":[
           {"key":"L","title":"Linked","linked":true,"work_id":"mine"},
           {"key":"A","title":"A","work_id":"a","stage":"building","status":"working","depends_on":["L"],"heavy":true,
            "note":"Builds on this Mac: today's box budget ($25) is spent"},
           {"key":"B","title":"B","work_id":"b","stage":"queued","status":"queued","depends_on":["A"]},
           {"key":"C","title":"C","work_id":"c","stage":"queued","status":"queued","depends_on":["B"]}]}}}}
        """
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        return store
    }

    /// The workshop's tasks have their own section, not Unsorted or
    /// Backlog; by area, a project in an area takes its subtasks there.
    func testSidebar() throws {
        let loose = try shop(area: nil)
        XCTAssertEqual(loose.sidebarWorkshop(byPriority: false), [AreaGroup(id: "p", ids: ["a", "b", "c"])])
        XCTAssertEqual(loose.areaGroups.map(\.ids), [["mine"], []])

        let placed = try shop(area: "ar-1")
        XCTAssertEqual(placed.sidebarWorkshop(byPriority: false), [])
        XCTAssertEqual(placed.areaGroups.map { Set($0.ids) }, [["mine"], ["p", "a", "b", "c"]])
        XCTAssertEqual(placed.sidebarWorkshop(byPriority: true), [AreaGroup(id: "p", ids: ["a", "b", "c"])])
        XCTAssertEqual(placed.priorityGroups.flatMap(\.ids), ["mine"])
    }

    /// In the workshop the sidebar lists projects; the open one shows who
    /// needs you, then who's at work, and folds the rest.
    func testShopSidebar() throws {
        let store = try shop(area: nil)
        store.stages.stages?["b"] = TaskStage(stage: "building", needs: "blocked", reason: "Which limit?")
        let room = try XCTUnwrap(store.shopProjects.open.first)
        XCTAssertEqual(room.id, "p")
        let t = store.shopTasks(room)
        XCTAssertEqual(t.live.map(\.id), ["B", "L", "A"])
        XCTAssertEqual(t.waiting.map(\.id), ["C"])
        store.openShopTask(t.live[0], in: room)
        XCTAssertEqual([store.workshopRoom, store.boardDetail], ["p", "b"])
        // One nobody is on opens what will happen in it.
        store.openShopTask(t.waiting[0], in: room)
        XCTAssertNil(store.boardDetail)
        XCTAssertEqual(store.planPick, .step("C"))
    }

    /// A task opened from outside its project goes back to that project,
    /// and one opened inside it goes back to the page it was on.
    func testLeaveTask() throws {
        let store = try shop(area: nil)
        store.boardDetail = "b"
        XCTAssertEqual(store.shownRoom, "p")
        store.leaveTask()
        XCTAssertEqual(store.workshopRoom, "p")
        store.showPage(.verify, of: "p")
        store.boardDetail = "b"
        store.leaveTask()
        XCTAssertNil(store.boardDetail)
        XCTAssertEqual(store.roomTab, .verify)
    }

    /// The bar's switch sits in the middle, and moves over rather than
    /// under the actions when there's no room for that.
    func testBarLayout() {
        XCTAssertEqual(BarLayout.place(1200, middle: 400, actions: 300).middle, 400)
        let tight = BarLayout.place(640, middle: 400, actions: 110)
        XCTAssertEqual([tight.middle, tight.name], [112, 94])
    }

    /// A task says whether another task or capacity holds it, and how many
    /// wait behind it.
    func testWaits() throws {
        let store = try shop(area: nil)
        XCTAssertEqual(store.waitReason(try XCTUnwrap(store.work("b"))), .tasks(["A"]))
        XCTAssertEqual(store.waitReason(try XCTUnwrap(store.work("a"))), .noBox("today's box budget ($25) is spent"))
        XCTAssertEqual(store.workshopProjects.heldUp(by: "a"), 2)
    }

    /// A plan is drawn a lane per repo. Each PR says what sets it off, and
    /// fills in as it opens and merges.
    func testPRPlan() throws {
        let json = """
        {"type":"snapshot","works":[
          {"id":"p","summary":"Lab","status":"idle"},
          {"id":"a","summary":"A","status":"working","repos":[{"name":"web","prs":[{"number":7,"url":"https://github.com/acme/web/pull/7","state":"MERGED"}]}]},
          {"id":"b","summary":"B","status":"working","repos":[{"name":"web","prs":[{"number":8,"url":"https://github.com/acme/web/pull/8","state":"OPEN"}]}]}],
         "stages":{"stages":{"p":{"stage":"planning"},"a":{"stage":"building"},"b":{"stage":"building"}}},
         "projects":{"projects":{"p":{"id":"p","subtasks":[
           {"key":"A","title":"A","work_id":"a","repos":["web"],"ready":true},
           {"key":"B","title":"B","work_id":"b","repos":["web"],"depends_on":["A"]},
           {"key":"C","title":"C","repos":["web"],"depends_on":["B"],"proposed":true},
           {"key":"D","title":"D","repos":["acme/server"],"depends_on":["B"],"proposed":true},
           {"key":"E","title":"E","repos":["acme/server"],"depends_on":["A"],"proposed":true}]}}}}
        """
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        let subs = try XCTUnwrap(store.workshopProjects.of("p")?.subtasks)
        XCTAssertEqual(subs.map { store.progress($0, in: subs) }, [
            PRProgress(step: .merged, text: "Merged"), PRProgress(step: .open, text: "PR open, building"),
            PRProgress(step: .planned, text: "Stacks on B"), PRProgress(step: .planned, text: "After B"),
            PRProgress(step: .planned, text: "Starts straight away"),
        ])
        XCTAssertEqual(store.startsNow(subs).map(\.key), ["E"])
        let plan = PRPlan(subs, repo: store.planRepo)
        XCTAssertEqual(plan.lanes.map(\.repo), ["web", "server"])
        XCTAssertEqual(plan.lanes.map { $0.nodes.map { "\($0.id)\($0.column)\($0.row)" } }, [["A00", "B10", "C20"], ["E10", "D20"]])
        XCTAssertEqual(store.workshopRooms.map(\.title), ["Lab"])
    }

    /// Phases go left to right, each after the one before, gray until they're
    /// going and green when they're done; a held one doesn't start.
    func testPhases() throws {
        let json = """
        {"type":"snapshot","works":[{"id":"p","summary":"Lab","status":"idle"},{"id":"b","summary":"B","status":"queued"}],
         "stages":{"stages":{"p":{"stage":"building"},"b":{"stage":"queued"}}},
         "projects":{"projects":{"p":{"id":"p","approved":5,"phases":[{"key":"1","title":"One"},{"key":"2","title":"Two"},{"key":"3","title":"Three"}],"subtasks":[
           {"key":"A","title":"A","phase":"1","finished":true},
           {"key":"B","title":"B","work_id":"b","phase":"2","depends_on":["A"]},
           {"key":"D","title":"D","phase":"2","depends_on":["B"],"work_id":"d"},
           {"key":"C","title":"C","phase":"3","proposed":true,"held_by":"phase 2"}]}}}}
        """
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        var p = try XCTUnwrap(store.workshopProjects.of("p"))
        let phases = try XCTUnwrap(p.phases)
        XCTAssertEqual(phases.map { store.progress(of: $0, in: p).text }, ["Done", "Being built", "Proposed"])
        XCTAssertEqual(store.progress(p.subtasks![3], in: p.subtasks!), PRProgress(step: .planned, text: "After phase 2"))
        XCTAssertEqual(store.startsNow(p.subtasks!), [])
        XCTAssertEqual(store.phaseNow(p), "Phase 2 of 3")
        p.phaseStates = ["1": "live", "2": "live", "3": "building"]
        XCTAssertEqual(store.phaseNow(p), "Phase 3 of 3")
        p.phaseStates = nil
        XCTAssertEqual(PRPlan(p.subtasks!, phases: phases, repo: store.planRepo).spans.map { [$0.from, $0.to] }, [[0, 1], [1, 3], [3, 4]])
        p.subtasks![1].heldBy = "phase 1"
        store.workshopProjects.projects?["p"] = p
        XCTAssertEqual(store.waitReason(try XCTUnwrap(store.work("b"))), .phase("phase 1"))
    }

    /// The page beside an open step settles: its panel is sized from the
    /// space the page is given, not from what's in it, or it would lay
    /// itself out for ever.
    func testStepPanelSettles() throws {
        let json = """
        {"type":"snapshot","works":[{"id":"p","summary":"Lab","status":"idle"}],"stages":{"stages":{"p":{"stage":"planning"}}},
         "projects":{"projects":{"p":{"id":"p","priority":"safety","phases":[{"key":"1","title":"One"}],"subtasks":[
           {"key":"A","title":"A","phase":"1","proposed":true,"what":"It adds the table"},{"key":"B","title":"B","phase":"1","proposed":true,"depends_on":["A"]}]}}}}
        """
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        store.connection = .live
        store.openBoard()
        store.openRoom("p")
        store.planPick = .step("A")
        let window = NSWindow(contentRect: NSRect(x: -5000, y: -5000, width: 1512, height: 920), styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = NSHostingView(rootView: RootView().environment(store).frame(width: 1512, height: 920))
        RunLoop.main.run(until: Date().addingTimeInterval(0.3))
        let before = RenderCount.counts["RoomPage", default: 0]
        RunLoop.main.run(until: Date().addingTimeInterval(0.5))
        XCTAssertLessThan(RenderCount.counts["RoomPage", default: 0] - before, 5)
    }

    /// Work that was under way before the plan shows where it stands like
    /// any other PR, not just that it isn't Lasagna's.
    func testLinkedPRs() throws {
        let pr = { (n: Int, rest: String) in #"{"number":\#(n),"url":"https://github.com/acme/web/pull/\#(n)","state":"OPEN","base":"main"\#(rest)}"# }
        let link = { (n: Int, now: String) in #"{"key":"\#(n)","title":"T","linked":true,"pr":"https://github.com/acme/web/pull/\#(n)"\#(now)}"# }
        let json = """
        {"type":"snapshot","works":[
          {"id":"p","summary":"Lab","status":"idle"},
          {"id":"a","summary":"A","status":"idle","repos":[{"name":"web","prs":[\(pr(1, #","ci":"passing""#)),\(pr(2, #","conflict":true"#))]}]},
          {"id":"b","summary":"B","status":"working","repos":[{"name":"web","prs":[\(pr(3, ""))]}]}],
         "stages":{"stages":{"p":{"stage":"planning"}}},
         "projects":{"projects":{"p":{"id":"p","subtasks":[\(link(1, "")),\(link(2, "")),\(link(3, "")),
           \(link(4, #","pr_now":"# + pr(4, #","ci":"failing""#)))]}}}}
        """
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        let subs = try XCTUnwrap(store.workshopProjects.of("p")?.subtasks)
        XCTAssertEqual(subs.map { store.progress($0, in: subs).text }, ["Ready to verify", "Conflicts with main", "PR open, building", "Checks failing"])
        XCTAssertEqual(subs.map { store.planAgent($0)?.id }, ["a", "a", "b", nil])
    }

    /// A finished step's PR isn't yours to review before its phase is
    /// verified, and the project says when a phase is yours.
    func testVerifiedFirst() throws {
        let read = { (state: String) throws -> AppStore in
            let json = #"""
            {"type":"snapshot","works":[{"id":"p","summary":"P","status":"idle"},{"id":"v","summary":"V","status":"working","parent_id":"p"},{"id":"a","summary":"A","status":"idle"}],
             "stages":{"stages":{"p":{"stage":"building"},"v":{"stage":"planning"},"a":{"stage":"testing"}}},
             "projects":{"projects":{"p":{"id":"p","approved":1,"verifier":"v","phases":[{"key":"p1","title":"One"},{"key":"p2","title":"Two"}],"phase_states":{"p1":"\#(state)"},
               "subtasks":[{"key":"a","title":"A","work_id":"a","stage":"testing","phase":"p1"}],
               "trial":{"checks":[{"key":"x","phase":"p1","title":"X","tested":"works","result":"works"},{"key":"y","phase":"p1","title":"Y","tested":"works"}]}}}}}
            """#
            let store = AppStore()
            store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
            return store
        }
        for (state, step, pulse) in [("testing", "Ready to verify", "Phase 1 is ready to verify"), ("yours", "Yours to check", "Phase 1 is yours to check"), ("review", "Ready for your review", "Phase 1 is ready for your review")] {
            let store = try read(state)
            let p = try XCTUnwrap(store.workshopProjects.of("p"))
            XCTAssertEqual(store.progress(p.subtasks![0], in: p.subtasks!).text, step)
            XCTAssertEqual(store.workshopRooms.map(\.id), ["p"], "the verifier is in its project's room")
            XCTAssertEqual(store.pulse(store.workshopRooms[0]).lines, ["1 working", pulse])
            XCTAssertFalse(store.pulse(store.workshopRooms[0]).wantsYou, "ready for you isn't needing you")
            XCTAssertEqual(p.yours, state == "yours" ? 1 : 0)
        }
    }

    /// Only what holds the work up needs you: not a later phase's question
    /// while the first is with you or being built, nor what's only for
    /// checking it or going live, nor a question you just answered.
    func testNeedsYou() throws {
        var ready = false
        let calls = { (phase1: String, one: String, a: String, step: String, needs: String, b: String) throws -> Bool in
            let json = #"""
            {"type":"snapshot","works":[{"id":"p","summary":"P","status":"idle"},{"id":"a","summary":"A","status":"\#(a)"},{"id":"b","summary":"B","status":"\#(b)"}],
             "stages":{"stages":{"p":{"stage":"building"},"a":{"stage":"building"\#(one)},"b":{"stage":"\#(step)","needs":"\#(needs)","reason":"R"}}},
             "projects":{"projects":{"p":{"id":"p","approved":1,"phases":[{"key":"p1","title":"One"},{"key":"p2","title":"Two"}],"phase_states":{"p1":"\#(phase1)","p2":"building"},
               "subtasks":[{"key":"a","title":"A","work_id":"a","phase":"p1","ready":\#(ready)},{"key":"b","title":"B","work_id":"b","phase":"p2"}]}}}}
            """#
            let store = AppStore()
            store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
            let on = store.pulse(store.workshopRooms[0]).wantsYou
            XCTAssertEqual(store.needsYouCount, on ? 1 : 0)
            return on
        }
        XCTAssertFalse(try calls("building", "", "working", "building", "blocked", "idle"), "phase 1 is being built")
        XCTAssertFalse(try calls("testing", "", "idle", "building", "blocked", "idle"), "phase 1 is with you")
        XCTAssertTrue(try calls("building", "", "idle", "building", "blocked", "idle"), "nothing else goes on")
        XCTAssertTrue(try calls("live", "", "idle", "building", "blocked", "idle"), "its phase has come")
        XCTAssertFalse(try calls("live", "", "idle", "testing", "setup", "idle"), "only for checking it")
        XCTAssertFalse(try calls("live", "", "idle", "building", "live", "idle"), "only for going live")
        XCTAssertFalse(try calls("live", "", "idle", "building", "blocked", "working"), "you answered")
        XCTAssertFalse(try calls("live", "", "idle", "queued", "blocked", "idle"), "it hasn't started")
        XCTAssertTrue(try calls("building", #","needs":"blocked","reason":"R""#, "idle", "queued", "blocked", "idle"), "the phase you're at")
        ready = true
        XCTAssertFalse(try calls("building", "", "idle", "building", "blocked", "idle"), "phase 1 only waits on its PRs")
    }

    /// A task that split its work up says how many parts need you, brings them
    /// into its project's room, and isn't "building" when nobody is.
    func testSplitTask() throws {
        let json = { (b: String, needs: String) in #"{"type":"snapshot","works":[{"id":"p","summary":"P","status":"idle"},{"id":"a","summary":"A","status":"idle"},{"id":"b","summary":"B","status":"\#(b)","parent_id":"a"},{"id":"c","summary":"C","status":"idle","parent_id":"a"}],"stages":{"stages":{"p":{"stage":"building"},"a":{"stage":"building"},"b":{"stage":"building"},"c":{"stage":"verified"\#(needs)}}},"projects":{"projects":{"p":{"id":"p","subtasks":[{"key":"a","title":"A","work_id":"a"}]}}}}"# }
        let text = { (b: String, needs: String) throws -> String in
            let store = AppStore()
            store.receive(try JSON.decoder.decode(Event.self, from: Data(json(b, needs).utf8)))
            XCTAssertEqual(store.workshopRooms.first?.works.map(\.id), ["p", "a", "b", "c"])
            let subs = try XCTUnwrap(store.workshopProjects.of("p")?.subtasks)
            let room = store.pulse(try XCTUnwrap(store.workshopRooms.first))
            XCTAssertEqual(room.wrong, needs.contains("stopped") && b == "idle" ? "lint is failing" : nil)
            return [store.progress(subs[0], in: subs).text, store.headline(try XCTUnwrap(store.work("a"))), room.lines.joined(separator: ", ")].joined(separator: " / ")
        }
        XCTAssertEqual(try text("working", #","needs":"blocked","reason":"R""#), "1 of 2 inside need you / Building, 1 of 2 inside need you / 1 needs you, 1 working")
        XCTAssertEqual(try text("working", ""), "Building / Building, working now / 1 working")
        XCTAssertEqual(try text("idle", ""), "Building / Building / Nobody at work", "quiet, and nothing is known to be wrong")
        XCTAssertEqual(try text("idle", #","idle":"Waits for its checks""#), "Waits for its checks / Building, waits for its checks / Nobody at work")
        XCTAssertEqual(try text("idle", #","idle":"lint is failing","stopped":true"#), "lint is failing / Building, lint is failing / 1 stopped")
        XCTAssertEqual(try text("working", #","idle":"lint is failing","stopped":true"#), "Building / Building, working now / 1 working")

        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json("needs_input", "").replacingOccurrences(of: #""status":"needs_input""#, with: #""status":"needs_input","status_detail":"asked: Push it?""#).utf8)))
        let b = try XCTUnwrap(store.work("b"))
        XCTAssertEqual(store.question(b), "Push it?")
        XCTAssertTrue(store.showsAsk(b))
        XCTAssertEqual(store.pulse(store.workshopRooms[0]).reason, "Its agent asked: Push it?")
    }

    /// An agent's steps come apart, and an address moves to this Mac's port.
    func testTryIt() throws {
        let test = "1. Open http://127.0.0.1:5207/#/runs (demo, v2. beta). 2. Press Start.\n3. Read it."
        XCTAssertEqual(TryIt.steps(test), ["Open http://127.0.0.1:5207/#/runs (demo, v2. beta).", "Press Start.", "Read it."])
        XCTAssertEqual(TryIt.steps("Open it."), [])
        let app = try XCTUnwrap(URL(string: "http://127.0.0.1:5207/#/runs"))
        XCTAssertEqual(TryIt.moved(app, to: URL(string: "http://127.0.0.1:61000/")!).absoluteString, "http://127.0.0.1:61000/#/runs")
    }

    /// A big sheet opens readable on the work, not at its corner, and its
    /// buttons know how far in it is.
    func testZoomCanvas() async throws {
        let control = ZoomControl()
        let focus = CGRect(x: 1500, y: 1500, width: 200, height: 100)
        let host = NSHostingView(rootView: ZoomCanvas(size: CGSize(width: 2000, height: 2000), focus: focus, control: control) { Text("Words").frame(width: 2000, height: 2000) }.frame(width: 500, height: 400))
        host.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
        let win = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        win.contentView = host
        host.layoutSubtreeIfNeeded()
        func find(_ v: NSView) -> SheetScroll? { (v as? SheetScroll) ?? v.subviews.lazy.compactMap(find).first }
        let sheet = try XCTUnwrap(find(host))
        try await Task.sleep(for: .milliseconds(50))
        XCTAssertEqual(control.zoom, 0.8, accuracy: 0.001)
        XCTAssertTrue(sheet.contentView.bounds.contains(focus))
        sheet.magnification = 2
        try await Task.sleep(for: .milliseconds(50))
        XCTAssertEqual(control.zoom, 2, accuracy: 0.001)
        // The words are drawn at twice the size, not stretched to it.
        try await Task.sleep(for: .milliseconds(150))
        let words = try XCTUnwrap((sheet.documentView as? SheetHost)?.subviews.first?.subviews.first)
        XCTAssertEqual(words.frame.width, 4000, accuracy: 1)
        XCTAssertEqual(words.convert(NSSize(width: 1, height: 1), to: nil).width, 1, accuracy: 0.001)
        XCTAssertEqual(SheetScroll.fitting(CGSize(width: 2000, height: 2000), in: CGSize(width: 500, height: 400)), 0.2, accuracy: 0.001)
    }

    /// A click lands on what's drawn under it, however far in the sheet is.
    func testZoomedClick() async throws {
        var hit = 0
        let host = NSHostingView(rootView: ZoomCanvas(size: CGSize(width: 1600, height: 1000), focus: nil, control: ZoomControl()) {
            HStack(spacing: 0) {
                ForEach(0..<16, id: \.self) { i in
                    Button { hit = i } label: { Color.red.frame(width: 100, height: 1000) }.buttonStyle(.plain)
                }
            }
        }.frame(width: 800, height: 600))
        let win = NSWindow(contentRect: NSRect(x: -5000, y: -5000, width: 800, height: 600), styleMask: [.borderless], backing: .buffered, defer: false)
        win.isReleasedWhenClosed = false
        win.contentView = host
        win.orderFrontRegardless()
        defer { win.close() }
        host.layoutSubtreeIfNeeded()
        func find(_ v: NSView) -> SheetScroll? { (v as? SheetScroll) ?? v.subviews.lazy.compactMap(find).first }
        let sheet = try XCTUnwrap(find(host)), doc = try XCTUnwrap(sheet.documentView)
        for zoom in [0.8, 0.5, 1.4] {
            sheet.magnification = zoom
            sheet.contentView.scroll(to: .zero)
            try await Task.sleep(for: .milliseconds(200))
            let at = doc.convert(NSPoint(x: 450, y: 300), to: nil)
            for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
                win.sendEvent(try XCTUnwrap(NSEvent.mouseEvent(with: type, location: at, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: win.windowNumber, context: nil, eventNumber: 1, clickCount: 1, pressure: 1)))
            }
            XCTAssertEqual(hit, 4, "at \(zoom)")
            hit = 0
        }
    }

    /// The bench cue shows only when benches are the limit.
    func testBenchCue() throws {
        let store = try shop(area: nil)
        XCTAssertEqual(store.benchCue, .budget(tasks: 1))
        store.workshopProjects.projects?["p"]?.subtasks?[1].note = nil
        store.machines = try JSON.decoder.decode([Machine].self, from: Data(#"[{"name":"mac","this":true,"online":true,"stats":{"name":"mac","cores":8,"load1":1,"mem_total":1,"mem_used":1,"disk_total":1,"disk_free":1,"room":1}}]"#.utf8))
        XCTAssertNil(store.benchCue)
        store.machines[0].stats?.room = 0
        XCTAssertEqual(store.benchCue, .full(waiting: 1, room: 0))
    }

    /// A project's agents go by name with their role; one without a name
    /// reads as it always did.
    @MainActor func testAgentNames() throws {
        let store = AppStore()
        func work(_ id: String, _ summary: String, _ name: String?) -> Work { var w = Work(id: id, summary: summary, status: Status.working); w.agentName = name; return w }
        let works = [work("p", "Billing", "Maya"), work("v", "Verify Billing", "Omar"), work("t", "Retry webhooks", "Bartholomew-Alexander"), work("x", "Fix a typo", nil)]
        store.receive(Event(type: .snapshot, works: works))
        store.workshopProjects.projects = ["p": Project(id: "p", subtasks: [Subtask(key: "S1", title: "Retry webhooks", workId: "t")], verifier: "v")]
        XCTAssertEqual(works.prefix(3).map(store.agentRole), ["Lead", "Verifier", "Retry webhooks"])
        XCTAssertEqual(works.map(\.titleLine), ["Maya · Billing", "Omar · Verify Billing", "Bartholomew-A… · Retry webhooks", "Fix a typo"])
        XCTAssertEqual(StoreState.filter(works, "omar").map(\.id), ["v"])

        var before = StoreState(), after = StoreState()
        before.works = works; after.works = works.map { var w = $0; w.status = Status.idle; return w }
        XCTAssertEqual(NoteDiff.between(before, after, oldNodes: [], newNodes: [], front: nil).post.map(\.title), works.map(\.titleLine))
    }

    /// Each check reads against the runs before it, and what's shown beside
    /// the latest is the last run that went differently.
    func testVerifyRuns() throws {
        let test = try JSON.decoder.decode(Trial.PhaseTest.self, from: Data(#"""
        {"key":"p1","tested":3,"runs":[
         {"n":1,"at":1,"commits":{"u":"abc"},"checks":[{"key":"a","title":"A","result":"works"},{"key":"b","title":"B","result":"wrong"},{"key":"old","title":"Old","result":"works"}]},
         {"n":2,"at":2,"checks":[{"key":"a","title":"A","result":"works","from":1},{"key":"b","title":"B","result":"works"},{"key":"c","title":"C","result":"not_tested","saw":"No build"}]},
         {"n":3,"at":3,"checks":[{"key":"a","title":"A","result":"wrong","user_note":"no"},{"key":"b","title":"B","result":"works","from":2},{"key":"c","title":"C","result":"not_tested"}]}]}
        """#.utf8))
        let checks = ["a", "b", "c"].map { Trial.Check(key: $0, title: $0.uppercased(), tested: "works") }
        let r = VerifyRuns(checks: checks, test: test)
        XCTAssertEqual(r.rows.map(\.key), ["a", "b", "c", "old"])
        XCTAssertEqual((1...3).map { r.word("a", in: $0) }, [.works, .from(1, works: true), .again])
        XCTAssertEqual((1...3).map { r.word("b", in: $0) }, [.wrong, .fixed, .from(2, works: true)])
        XCTAssertEqual((1...3).map { r.word("c", in: $0) }, [nil, .notTested, .notTested])
        XCTAssertEqual([r.pair("a", picked: nil), r.pair("a", picked: 1), r.pair("b", picked: nil), r.pair("c", picked: nil), r.pair("old", picked: nil)], [[3, 2], [3, 1], [3, 1], [3, 2], [1]])
        XCTAssertEqual(r.summary, "1 of 3 work, 1 doesn't, 1 not tested yet in run 3")
        // A daemon from before there were runs: today's result is the one run.
        let one = VerifyRuns(checks: checks, test: nil)
        XCTAssertEqual([one.runs.count, one.runs[0].checks.count], [1, 3])
        XCTAssertEqual([1100, 760, 560].map { VerifyRuns.columns(5, width: $0) }, [3, 2, 1])
    }

    /// The arrows go round one run's screenshots, and each has a name.
    func testProofShow() {
        var s = ProofShow(title: "A", run: 1, word: .works, paths: ["/x/r5-gb-again.png", "/x/0123456789abcdef.png"], at: 0)
        s.step(-1)
        XCTAssertEqual(s.at, 1)
        s.step(1)
        XCTAssertEqual(s.at, 0)
        XCTAssertEqual(s.paths.enumerated().map { ProofShow.caption($1, $0) }, ["Gb again", "Screenshot 2"])
    }

    private func planned(_ phases: String, _ steps: [String], _ more: String = "") throws -> AppStore {
        let store = AppStore()
        let j = #"{"type":"snapshot","works":[{"id":"p","summary":"Saved cards","status":"idle"}],"projects":{"projects":{"p":{"id":"p","plan":"x","phases":[\#(phases)],"subtasks":[\#(steps.joined(separator: ","))]\#(more)}}}}"#
        store.receive(try JSON.decoder.decode(Event.self, from: Data(j.utf8)))
        return store
    }

    /// The diagram beside the details: many steps go on to more rows, one in
    /// no phase has a lane, and no box covers another.
    func testLanes() throws {
        let steps = (0..<7).map { #"{"key":"s\#($0)","title":"Step","phase":"\#($0 < 6 ? "a" : "gone")","depends_on":[\#($0 == 0 ? "" : "\"s\($0 - 1)\",\"s0\"")]}"# }
        let store = try planned(#"{"key":"a","title":"First"},{"key":"b","title":"Empty"}"#, steps)
        let p = try XCTUnwrap(store.workshopProjects.of("p"))
        let plan = LanePlan(p.lanes, width: 520)
        XCTAssertEqual(plan.lanes.map(\.id), ["a", "b", ""])
        XCTAssertGreaterThan(Set((0..<6).compactMap { plan.place["s\($0)"]?.minY }).count, 1)
        for (k, r) in plan.place {
            XCTAssertTrue(plan.lanes.first { $0.id == (k == "s6" ? "" : "a") }!.frame.contains(r))
            XCTAssertFalse(plan.place.contains { $0.key != k && $0.value.intersects(r) })
        }
        // What a step waits for through another isn't drawn again.
        XCTAssertEqual(Set(plan.lines.map(\.id)), Set((1..<7).map { "s\($0 - 1)>s\($0)" }))
        XCTAssertEqual(PlanShow.both.fits(PlanShow.room - 1, chat: false), .diagram)
        XCTAssertEqual(PlanShow.details.fits(PlanShow.room, chat: true), .both)
    }

    /// A step picked opens its phase; changing something starts a message
    /// under what you had written, once, and sends nothing.
    func testPlanPicks() throws {
        let store = try planned(#"{"key":"a","title":"First"},{"key":"b","title":"Second"}"#, [#"{"key":"s","title":"Step","phase":"b"}"#])
        let p = try XCTUnwrap(store.workshopProjects.of("p"))
        store.planSection = .history
        store.pickPlan(.step("s"))
        XCTAssertEqual(store.planOpen(p), "b")
        XCTAssertEqual(store.planSection, .phases)
        XCTAssertTrue(store.planOver)
        store.drafts.set("p", "Mine")
        defer { store.drafts.set("p", ""); UserDefaults.standard.removeObject(forKey: "roomChat") }
        store.startChat("p", "Change it: ")
        store.startChat("p", "Change it: ")
        XCTAssertEqual(store.drafts.text("p"), "Mine\n\nChange it: ")
        XCTAssertFalse(store.planOver)
    }

    /// A plan from before leads gave short versions is read from its words.
    func testPlanWithoutShortWords() throws {
        let words = PlanWords("# Plan\n\n## Goal\ncustomers save a card. It has:\n- a table\n\n## Out of scope\nWallets.")
        XCTAssertEqual(words.summary, "Customers save a card.")
        XCTAssertEqual(words.out, "Wallets.")
        XCTAssertEqual(PlanWords.name("Server: save and list cards, behind a flag"), "Save and list cards")

        let d = TaskDecision(decision: "Tokens", why: "Safer. Option passed over: keep the numbers. Cheap too.")
        let c = PlanChoice(d, id: "1")
        XCTAssertEqual(c.why, "Safer. Cheap too.")
        XCTAssertEqual(c.over, "Keep the numbers")

        let store = try planned(#"{"key":"a","title":"First"}"#, [#"{"key":"s","title":"Cards table","phase":"a"}"#],
                                #","changes":[{"at":1767348000,"what":"Added s: Cards table. Took off x, y"}]"#)
        let p = try XCTUnwrap(store.workshopProjects.of("p"))
        let line = PlanChangeLine(try XCTUnwrap(p.changes?.first), in: p)
        XCTAssertEqual(line.title, "Added “Cards table”, took off 2 steps")
        XCTAssertEqual(line.phases, ["a"])
    }

    func testTaskName() {
        XCTAssertEqual(TaskName("ABC-12 server: add members (draft PR)"), TaskName("Server: add members", key: "ABC-12"))
    }
}
