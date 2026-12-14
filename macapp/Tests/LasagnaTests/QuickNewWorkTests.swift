import AppKit
import XCTest
@testable import Lasagna

/// The Quick new work panel: its keys make the right work, esc keeps the
/// draft, and it sends what the ⌘N sheet sends.
@MainActor
final class QuickNewWorkTests: XCTestCase {
    private func memory() -> PlanModeMemory {
        let name = "quick-new-work-tests"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return PlanModeMemory(defaults: d)
    }

    func testKeysMapToTheirActions() {
        let ret: UInt16 = 36
        XCTAssertEqual(QuickKey.action(keyCode: ret, modifiers: []), .start(plan: false, open: false))
        XCTAssertEqual(QuickKey.action(keyCode: ret, modifiers: .shift), .start(plan: true, open: false))
        XCTAssertEqual(QuickKey.action(keyCode: ret, modifiers: .command), .start(plan: false, open: true))
        XCTAssertEqual(QuickKey.action(keyCode: ret, modifiers: [.shift, .option]), .newline)
        XCTAssertEqual(QuickKey.action(keyCode: 53, modifiers: []), .close)
        XCTAssertNil(QuickKey.action(keyCode: 0, modifiers: []), "a letter is the text field's")
    }

    /// ↩, ⇧↩ and ⌘↩ each make the work with their flags; esc closes and
    /// keeps the draft. A start empties it.
    func testKeysMakeTheWork() async throws {
        let store = SampleData.store()
        for (mods, plan, open) in [(NSEvent.ModifierFlags(), false, false), (.shift, true, false), (.command, false, true)] {
            let model = QuickNewWork(store: store, draft: NewWorkDraft(planMemory: memory()))
            var sent: CreateWork?
            var hidden = 0, revealed: [String] = [], toasts: [WorkStartedToast] = []
            let made = expectation(description: "made")
            model.make = { d, forcePlan in
                sent = d.request(buildBoxes: [], forcePlan: forcePlan).createWork
                made.fulfill()
                return SampleData.works[0]
            }
            model.hide = { hidden += 1 }
            model.reveal = { revealed.append($0) }
            model.toast = { toasts.append($0) }
            model.draft.summary = "Add retries to the billing-service webhook client"

            XCTAssertTrue(model.perform(.close))
            XCTAssertEqual(hidden, 1)
            XCTAssertEqual(model.draft.summary, "Add retries to the billing-service webhook client", "esc keeps the draft")

            let key = try XCTUnwrap(QuickKey.action(keyCode: 36, modifiers: mods))
            XCTAssertTrue(model.perform(key))
            await fulfillment(of: [made], timeout: 2)
            for _ in 0..<10 where hidden < 2 { await Task.yield() }

            XCTAssertEqual(sent?.planMode, plan ? true : nil)
            XCTAssertEqual(hidden, 2)
            XCTAssertEqual(model.draft.summary, "", "a start empties the draft")
            XCTAssertEqual(revealed, open ? [SampleData.works[0].id] : [])
            XCTAssertEqual(toasts.map(\.planning), open ? [] : [plan])
            XCTAssertEqual(toasts.first?.detail, open ? nil : "billing-service · This Mac")
        }
    }

    /// The sheet and the panel both send their draft's request.
    func testDraftSendsWhatTheSheetSent() {
        let d = NewWorkDraft(planMemory: memory())
        d.summary = "  Fix the WEB-142 login redirect  "
        d.space = "WEB"
        d.node = "mini"
        d.pair = "dortiz"
        d.images = [("screenshot.png", Data([1, 2, 3]))]
        XCTAssertEqual(d.request(buildBoxes: SampleData.machines).createWork,
                       CreateWork(summary: "Fix the WEB-142 login redirect", jiraSpace: nil, hold: true, node: "mini"))

        d.summary = "Tidy the api error pages"
        d.node = ""
        d.images = []
        d.setPlanMode(true)
        XCTAssertEqual(d.request(buildBoxes: SampleData.machines).createWork,
                       CreateWork(summary: "Tidy the api error pages", jiraSpace: "WEB", planMode: true, pair: "dortiz"))
        d.setPlanMode(false)
        XCTAssertEqual(d.request(buildBoxes: [], forcePlan: true).createWork.planMode, true, "⇧↩ plans whatever the switch says")
    }
}
