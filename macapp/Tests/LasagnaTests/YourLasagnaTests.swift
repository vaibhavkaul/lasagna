import XCTest
@testable import Lasagna

extension UseInfo {
    /// Everyday work as the daemon sends it, with Terminal turned on.
    static let everydaySample = try! JSON.decoder.decode(UseInfo.self, from: Data("""
    {"mode":"everyday","custom":true,"folder":"/Users/sam/Documents/Lasagna",
     "show":{"results":true,"repos":false,"changes":false,"prs":false,"branches":false,"terminal":true},
     "kinds":[{"label":"Research","prompt":"Research "},{"label":"Write a doc","prompt":"Write a doc about "}]}
    """.utf8))
}

final class YourLasagnaTests: XCTestCase {
    /// Parts Everyday hides still show on a work that has them, and a
    /// kind's start replaces another's in the summary.
    func testHiddenPartsShowWhereNeeded() {
        let use = UseInfo.everydaySample
        let doc = Work(id: "w-1", summary: "Research offsites", status: "idle")
        var code = doc
        code.repos = [WorkRepo(name: "web", worktree: "/work/w-1/web", branch: "w-1-login")]
        XCTAssertFalse(use.showsChanges(doc))
        XCTAssertFalse(use.showsShip(doc))
        XCTAssertFalse(use.showsRepos(doc))
        XCTAssertTrue(use.showsChanges(code))
        XCTAssertTrue(use.showsShip(code))
        XCTAssertTrue(use.showsRepos(code))
        let kinds = use.kinds ?? []
        XCTAssertEqual(WorkKind.start(kinds[1], summary: "Research venues", kinds: kinds), "Write a doc about venues")
    }

    /// Everyday New work starts with an empty box, and sends no Plan mode,
    /// pair or Jira whatever the draft held.
    @MainActor func testEverydayStartsBlank() {
        let d = NewWorkDraft()
        d.setPlanMode(true)
        d.pair = "dortiz"
        d.space = "OPS"
        XCTAssertFalse(d.canCreate)
        d.everyday = true
        d.saveIn = "/Users/sam/Notes"
        XCTAssertTrue(d.canCreate)
        let r = d.request(buildBoxes: [])
        XCTAssertEqual(r.createWork, CreateWork(summary: "", jiraSpace: nil, hold: nil, node: nil, helpers: nil, buildBox: nil,
                                                planMode: nil, pair: nil, folder: "/Users/sam/Notes"))
        XCTAssertEqual(UseInfo.folderName(""), "new-work")
        XCTAssertEqual(UseInfo.folderName("Research team offsites!"), "research-team-offsites")
    }
}
