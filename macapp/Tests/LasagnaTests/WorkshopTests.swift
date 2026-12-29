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
    }

    /// The running app holds some of the PRs: the ones finished since are
    /// offered, the ones left out on purpose aren't, and those in it wait for
    /// your word.
    func testTrial() throws {
        let sub = { (k: String, stage: String) in #"{"key":"\#(k)","title":"T","work_id":"\#(k)","stage":"\#(stage)"}"# }
        let json = #"""
        {"type":"snapshot","works":[{"id":"p","summary":"P","status":"idle"},{"id":"a","summary":"T","status":"idle"},{"id":"b","summary":"T","status":"idle"},{"id":"c","summary":"T","status":"idle"},{"id":"d","summary":"T","status":"working"}],
         "stages":{"stages":{"p":{"stage":"building"},"a":{"stage":"testing","since":5},"b":{"stage":"testing","since":5},"c":{"stage":"testing","since":20},"d":{"stage":"building","since":5}}},
         "projects":{"projects":{"p":{"id":"p","subtasks":[\#(sub("a", "testing")),\#(sub("b", "testing")),\#(sub("c", "testing")),\#(sub("d", "building"))],
           "trial":{"apps":[{"name":"App","url":"http://127.0.0.1:1/"}],"includes":["a"],"left_out":"b","updated":10}}}}}
        """#
        let store = AppStore()
        store.receive(try JSON.decoder.decode(Event.self, from: Data(json.utf8)))
        let p = try XCTUnwrap(store.workshopProjects.of("p"))
        XCTAssertEqual(store.notInTrial(p).map(\.key), ["c"])
        XCTAssertEqual(store.toVerify(p).map(\.key), ["a"])
        XCTAssertEqual((p.subtasks ?? []).map { store.onIt($0)?.id }, [nil, nil, nil, "d"])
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
            return [store.progress(subs[0], in: subs).text, store.headline(try XCTUnwrap(store.work("a"))), room.lines.joined(separator: ", ")].joined(separator: " / ")
        }
        XCTAssertEqual(try text("working", #","needs":"setup","reason":"R""#), "1 of 2 inside need you / Building, 1 of 2 inside need you / 1 needs you, 1 working")
        XCTAssertEqual(try text("working", ""), "Building / Building, working now / 1 working")
        XCTAssertEqual(try text("idle", ""), "Agent stopped / Building, agent stopped / 1 stopped")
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
        let host = NSHostingView(rootView: ZoomCanvas(size: CGSize(width: 2000, height: 2000), focus: focus, control: control) { Color.clear }.frame(width: 500, height: 400))
        host.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
        let win = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: true)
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
        XCTAssertEqual(SheetScroll.fitting(CGSize(width: 2000, height: 2000), in: CGSize(width: 500, height: 400)), 0.2, accuracy: 0.001)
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

    func testTaskName() {
        XCTAssertEqual(TaskName("ABC-12 server: add members (draft PR)"), TaskName("Server: add members", key: "ABC-12"))
    }
}
