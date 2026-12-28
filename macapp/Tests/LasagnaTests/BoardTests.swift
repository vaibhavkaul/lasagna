import XCTest
@testable import Lasagna

@MainActor
final class BoardTests: XCTestCase {
    /// A stages event lands on the board: a task stays in the stage it
    /// stopped at while it needs you, and works with no stage show where
    /// what they're doing puts them.
    func testStagesEvent() throws {
        let json = #"{"type":"stages","stages":{"stages":{"w-1":{"stage":"verified","since":10,"needs":"blocked","reason":"Dropping a table can't be undone","needs_since":20}}}}"#
        let ev = try JSON.decoder.decode(Event.self, from: Data(json.utf8))
        XCTAssertEqual(ev.type, .stages)
        let store = AppStore()
        store.applyStages(try XCTUnwrap(ev.stages))
        XCTAssertEqual(store.boardStage(Work(id: "w-1", summary: "Drop the old table", status: Status.idle)), .verified)
        XCTAssertEqual(store.needs("w-1")?.kind, .blocked)
        XCTAssertEqual(store.boardStage(Work(id: "w-2", summary: "Waiting", status: Status.queued)), .queued)
        XCTAssertEqual(store.boardStage(Work(id: "w-3", summary: "Going", status: Status.working)), .building)
    }
}
