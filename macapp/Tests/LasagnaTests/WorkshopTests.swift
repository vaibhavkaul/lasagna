import AppKit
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
