import XCTest
@testable import Lasagna

/// v0.3.0: live progress, file changes, subagents, the model and mode,
/// diffs and pins.
final class LiveTests: XCTestCase {
    private func golden(_ name: String) throws -> [ChatItem] {
        try JSON.decoder.decode([ChatItem].self, from: Data(contentsOf: Fixtures.testdata.appendingPathComponent(name)))
    }

    /// The daemon's chat with file edits and a subagent decodes, and each
    /// turn's edits add up per file; a failed edit counts nothing.
    func testEditsAndSubagentFromTheDaemon() throws {
        let items = try golden("edits/chat.golden.json")
        let calls = items.flatMap { $0.calls ?? [] }
        let agent = try XCTUnwrap(calls.first { $0.tool == "Agent" }?.agent)
        XCTAssertEqual(agent.type, "general-purpose")
        XCTAssertEqual(agent.calls.map(\.tool), ["Grep", "Bash"])
        XCTAssertEqual(agent.tookMs, 26000)
        XCTAssertNotNil(calls.first?.date)

        let changes = StoreState.turnChanges(items)
        XCTAssertEqual(changes.count, 1)
        let files = try XCTUnwrap(changes[items.last!.id])
        XCTAssertEqual(files.map { ($0.path as NSString).lastPathComponent }, ["limit.go", "routes.go"])
        XCTAssertEqual(files.map(\.added), [4, 2])
        XCTAssertEqual(files.map(\.removed), [0, 1])
        XCTAssertEqual(try golden("edits/session.golden.json").count, items.count)
    }

    /// A card goes after each turn that edited files, edits to one file
    /// add up, and a subagent's edits count for its turn.
    func testTurnChanges() {
        let edit = { (p: String, a: Int, r: Int) in ChatCall(tool: "Edit", summary: p, ok: true, path: p, added: a, removed: r) }
        let items = [
            ChatItem(id: "u1", kind: ChatKind.user, at: "2026-11-20T10:00:00Z", text: "one"),
            ChatItem(id: "t1", kind: ChatKind.tools, calls: [edit("a.go", 3, 1), edit("a.go", 2, 0)]),
            ChatItem(id: "a1", kind: ChatKind.assistant, markdown: "done"),
            ChatItem(id: "u2", kind: ChatKind.user, at: "2026-11-20T10:05:00Z", text: "two"),
            ChatItem(id: "a2", kind: ChatKind.assistant, markdown: "nothing to change"),
            ChatItem(id: "u3", kind: ChatKind.user, at: "2026-11-20T10:09:00Z", text: "three"),
            ChatItem(id: "t3", kind: ChatKind.tools, calls: [
                ChatCall(tool: "Agent", summary: "x", ok: true, agent: ChatAgent(calls: [edit("b.go", 7, 0)])),
            ]),
        ]
        let changes = StoreState.turnChanges(items)
        XCTAssertEqual(Set(changes.keys), ["a1", "t3"])
        XCTAssertEqual(changes["a1"], [FileChange(path: "a.go", added: 5, removed: 1)])
        XCTAssertEqual(changes["t3"], [FileChange(path: "b.go", added: 7, removed: 0)])
        XCTAssertEqual(StoreState.turnStart(items), ChatItem.parse("2026-11-20T10:09:00Z"))
        XCTAssertEqual(ChangesCard.shortPath("/work/w-1/api/x.go", folder: "/work/w-1"), "api/x.go")
        XCTAssertEqual(ChangesCard.shortPath("/elsewhere/x.go", folder: "/work/w-1"), "/elsewhere/x.go")
    }

    /// The chat's rows, worked out again only from the first change, match
    /// working them out whole, through appends, grown tool groups, edits
    /// far up the chat, older pages in front and items that draw nothing.
    func testChatRowsMatchAWholeRecount() {
        let edit = { (p: String, a: Int) in ChatCall(tool: "Edit", summary: p, ok: true, path: p, added: a, removed: 0) }
        var rng = SystemRandomNumberGenerator()
        func item(_ n: Int) -> ChatItem {
            switch Int.random(in: 0..<5, using: &rng) {
            case 0: return ChatItem(id: "i\(n)", kind: ChatKind.user, text: "u\(n)")
            case 1, 2: return ChatItem(id: "i\(n)", kind: ChatKind.tools, calls: [edit("f\(n % 4).go", n % 7 + 1)])
            case 3: return ChatItem(id: "i\(n)", kind: n % 9 == 0 ? "from-a-newer-daemon" : ChatKind.assistant, markdown: "a\(n)")
            default: return ChatItem(id: "i\(n)", kind: ChatKind.note, text: "n\(n)")
            }
        }
        let rows = ChatRows()
        var thread = ChatThread(items: (0..<40).map(item), cursor: nil, loaded: true)
        var next = 40
        for step in 0..<400 {
            switch step % 5 {
            case 0, 1:
                thread.merge([item(next)])
                next += 1
            case 2:
                // A tool group near the end grows.
                if let i = thread.items.lastIndex(where: { $0.kind == ChatKind.tools }) {
                    var t = thread.items[i]
                    t.calls = (t.calls ?? []) + [edit("g.go", step % 3 + 1)]
                    thread.merge([t])
                }
            case 3:
                // Something far up the chat changes.
                let i = Int.random(in: 0..<thread.items.count, using: &rng)
                var t = item(next)
                t.id = thread.items[i].id
                next += 1
                thread.merge([t])
            default:
                if step % 50 == 4 {
                    thread.prepend(ChatPage(items: (0..<5).map { item(100_000 + step * 10 + $0) }, cursor: ""))
                } else if step % 50 == 29 {
                    // More changes than the chat's log keeps.
                    for _ in 0..<40 {
                        thread.merge([item(next)])
                        next += 1
                    }
                } else if step % 50 == 39 {
                    // The same work's chat loaded again.
                    thread = ChatThread(items: thread.items, cursor: nil, loaded: true)
                }
            }
            let got = rows.rows(thread)
            let changes = StoreState.turnChanges(thread.items)
            XCTAssertEqual(got.changes, changes, "step \(step)")
            XCTAssertEqual(got.items.map(\.id), thread.items.filter { ChatItemView.draws($0) || changes[$0.id] != nil }.map(\.id),
                           "step \(step)")
            XCTAssertEqual(got.items, thread.items.filter { ChatItemView.draws($0) || changes[$0.id] != nil }, "step \(step)")
        }
    }

    func testElapsed() {
        let now = Date()
        XCTAssertEqual(Elapsed.text(now.addingTimeInterval(-392), now: now), "6m 32s")
        XCTAssertEqual(Elapsed.text(now.addingTimeInterval(5), now: now), "0s")
        XCTAssertEqual(Elapsed.text(nil, now: now), "")
    }

    /// Pinned works lead the sidebar, before those waiting on the user.
    func testPinnedFirst() throws {
        var a = Work(id: "a", summary: "a", status: Status.idle)
        let b = Work(id: "b", summary: "b", status: Status.needsInput)
        a.pinned = true
        XCTAssertEqual(StoreState.sidebarOrder([b, a]).map(\.id), ["a", "b"])
        let ev = try JSON.decoder.decode(Event.self, from: Data(#"{"type":"updated","work":{"id":"b","summary":"b","status":"idle","pinned":true}}"#.utf8))
        var st = StoreState(works: [a, b])
        st.apply(ev)
        XCTAssertEqual(st.works.first { $0.id == "b" }?.isPinned, true)
    }

    func testModelNames() {
        XCTAssertEqual(ModelName.short("claude-opus-5-5"), "Opus 5.5")
        XCTAssertEqual(ModelName.short("claude-sonnet-5-5[1m]"), "Sonnet 5.5")
        XCTAssertEqual(ModelName.short("claude-haiku-4-5-20251001"), "Haiku 4.5")
        XCTAssertEqual(ModelName.short(nil), "Model")
        XCTAssertEqual(ModeSwitch.label(PermissionMode.acceptEdits), "Accept edits")
        XCTAssertEqual(ModeSwitch.label(""), "Mode")
    }

    /// After a Shift+Tab the mode is read again until the screen moves off
    /// the old one.
    func testModeSettles() async throws {
        var reads = ["default", "default", "accept-edits"]
        let got = try await ModeSwitch.settle(from: "default", poll: 1_000_000) { reads.removeFirst() }
        XCTAssertEqual(got, "accept-edits")
        var never = Array(repeating: "plan", count: 8)
        let stuck = try await ModeSwitch.settle(from: "plan", poll: 1_000_000) { never.removeFirst() }
        XCTAssertEqual(stuck, "plan")
    }

    /// The daemon's diff and mode decode, and a hunk's lines get their old
    /// and new numbers.
    func testDiffAndMode() throws {
        let json = #"""
        {"repos":[{"repo":"web","branch":"WEB-1","base":"origin/main","added":2,"removed":1,"uncommitted":1,"unpushed":0,
          "files":[{"path":"a.ts","status":"modified","added":2,"removed":1,
            "hunks":[{"header":"@@ -10,3 +10,4 @@","old_start":10,"new_start":10,"lines":[" x","-y","+y2","+z"," w"]}]}]}]}
        """#
        let d = try JSON.decoder.decode(Diff.self, from: Data(json.utf8))
        let h = d.repos[0].files[0].hunks[0]
        let lines = FileDiffView.numbered(h, from: 0)
        XCTAssertEqual(lines.map { $0.old }, [10, 11, nil, nil, 12])
        XCTAssertEqual(lines.map { $0.new }, [10, nil, 11, 12, 13])
        XCTAssertEqual(DiffSheet.pending(d.repos[0]), "1 uncommitted")
        let st = try JSON.decoder.decode(AgentState.self, from: Data(#"{"model":"claude-opus-5-5","mode":"plan"}"#.utf8))
        XCTAssertEqual(st.mode, PermissionMode.plan)
    }

    @MainActor
    func testShipDefaults() {
        let w = SampleData.works[1]
        XCTAssertEqual(ShipSheet.defaultTitle(w), "BIL-77 Land the four PRs for the billing release")
        XCTAssertEqual(ShipSheet.repos(w).map(\.name), ["billing-service"])
        XCTAssertTrue(ShipButton.canShip(w))
        XCTAssertFalse(ShipButton.canShip(SampleData.works[2]), "another machine's work")
    }

    // A reload keeps only items heard while it loaded: an older page held
    // from before must not land after the newest items.
    func testReloadKeepsOnlyItemsHeardWhileLoading() {
        let old = ChatItem(id: "old", kind: ChatKind.user, text: "scrolled to earlier")
        let recent = ChatItem(id: "recent", kind: ChatKind.assistant, markdown: "in the page")
        let heard = ChatItem(id: "heard", kind: ChatKind.assistant, markdown: "arrived during the load")
        let kept = ChatThread.heardDuringLoad([old, recent, heard], held: ["old", "recent"], page: [recent])
        XCTAssertEqual(kept.map(\.id), ["heard"])
    }
}
