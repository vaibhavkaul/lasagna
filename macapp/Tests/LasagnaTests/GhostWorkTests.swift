import XCTest
@testable import Lasagna

/// A completed or removed work never comes back into the sidebar: not from
/// an event carrying its completed record, not from a late answer to a
/// client call, and not past a reconcile with the daemon's list.
final class GhostWorkTests: XCTestCase {
    func work(_ id: String, _ status: String = Status.idle) -> Work {
        Work(id: id, summary: "work \(id)", status: status)
    }

    func testCompletedUpdateDoesNotAdd() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a")]))
        var done = work("mini:w-1234", Status.completed)
        done.error = "tb PRs: sample failure"
        s.apply(Event(type: .updated, work: done))
        s.apply(Event(type: .created, work: done))
        XCTAssertEqual(s.works.map(\.id), ["a"])
        // One the app lists goes when its completed record comes.
        s.apply(Event(type: .updated, work: work("a", Status.completed)))
        XCTAssertTrue(s.works.isEmpty)
        // A snapshot keeps only open works.
        s.apply(Event(type: .snapshot, works: [work("b"), done]))
        XCTAssertEqual(s.works.map(\.id), ["b"])
    }

    func testAnswerDoesNotReAddRemoved() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a"), work("b")]))
        s.apply(Event(type: .removed, id: "a"))
        var pinned = work("a")
        pinned.pinned = true
        XCTAssertFalse(s.applyAnswer(pinned))
        XCTAssertEqual(s.works.map(\.id), ["b"])
        // An answer still changes a listed work, and adds a new one.
        var b = work("b")
        b.pinned = true
        s.applyAnswer(b)
        XCTAssertEqual(s.works.first?.pinned, true)
        s.applyAnswer(work("c"))
        XCTAssertEqual(s.works.map(\.id), ["b", "c"])
        // A completed answer removes.
        s.applyAnswer(work("c", Status.completed))
        XCTAssertEqual(s.works.map(\.id), ["b"])
        // The daemon's own event is believed: a work it adds again shows.
        s.apply(Event(type: .updated, work: work("a")))
        XCTAssertEqual(s.works.map(\.id), ["b", "a"])
    }

    func testReconcileDropsWhatTheDaemonDoesNotList() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a"), work("ghost")]))
        let since = s.book.seq
        // Made while the list was being fetched: kept.
        s.apply(Event(type: .created, work: work("new")))
        XCTAssertEqual(s.stale(listed: [work("a")], since: since), ["ghost"])
        // A snapshot that came meanwhile is newer than the list: nothing
        // is dropped on its say.
        let before = s.book.seq
        s.apply(Event(type: .snapshot, works: [work("a"), work("late")]))
        XCTAssertEqual(s.stale(listed: [work("a")], since: before), [])
        // The daemon listing a work as completed counts as not listing it.
        XCTAssertEqual(s.stale(listed: [work("a"), work("late", Status.completed)], since: s.book.seq), ["late"])
    }

    @MainActor
    func testReconcileThroughTheStore() {
        _ = NSApplication.shared
        let store = SampleData.store()
        store.receive(Event(type: .snapshot, works: [work("a"), work("ghost")]))
        store.selectedID = "ghost"
        for id in store.state.stale(listed: [work("a")], since: store.state.book.seq) {
            store.receive(Event(type: .removed, id: id))
        }
        XCTAssertEqual(store.sidebarIDs, ["a"])
        XCTAssertNil(store.slot("ghost").work)
        XCTAssertEqual(store.selectedID, "a")
    }

    func testDiagnostics() {
        let text = WorkDiagnostics.text(app: [work("a"), work("mini:w-1")], daemon: .success([work("a", Status.working)]),
                                        connection: .live, now: Date(timeIntervalSince1970: 0))
        XCTAssertTrue(text.contains("Only in the app: mini:w-1"))
        XCTAssertTrue(text.contains("Only in the daemon: none"))
        XCTAssertTrue(text.contains("a app idle, daemon working"))
    }

    func testDiagnosticsDescribeNativeSessionWithoutPrivateFields() {
        let work = Work(id: "private", summary: "Confidential task", folder: "/secret/project", status: Status.running,
                        error: "private failure", node: "private hostname", offline: true, agent: "codex",
                        agentSessionId: "private session", nativeChat: true, offlineQueueKey: "private queue key")
        let summary = WorkDiagnostics.text(app: [work], daemon: .failure(DaemonError.http(503, "private daemon error")),
                                           connection: .down("private connection error"))
        XCTAssertTrue(summary.contains("codex  remote  offline  launch error  conversation linked  offline queue enabled"))
        XCTAssertTrue(summary.contains("Daemon GET /works failed (HTTP 503)"))
        for field in ["Confidential task", "/secret/project", "private failure", "private hostname",
                      "private session", "private queue key", "private daemon error", "private connection error"] {
            XCTAssertFalse(summary.contains(field))
        }
    }
}
