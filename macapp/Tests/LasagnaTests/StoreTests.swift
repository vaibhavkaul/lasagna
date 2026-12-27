import XCTest
@testable import Lasagna

final class StoreTests: XCTestCase {
    func work(_ id: String, _ status: String = Status.idle, approvals: [Approval]? = nil, offline: Bool? = nil) -> Work {
        Work(id: id, summary: "work \(id)", status: status, approvals: approvals, offline: offline)
    }

    func item(_ id: String, _ text: String = "") -> ChatItem {
        ChatItem(id: id, kind: ChatKind.user, at: "2026-12-01T10:00:00Z", text: text)
    }

    func testReducer() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a"), work("b")]))
        XCTAssertEqual(s.works.map(\.id), ["a", "b"])
        s.apply(Event(type: .created, work: work("c")))
        s.apply(Event(type: .updated, work: Work(id: "a", summary: "renamed", status: Status.idle)))
        XCTAssertEqual(s.works.map(\.id), ["a", "b", "c"])
        XCTAssertEqual(s.works[0].summary, "renamed")
        s.apply(Event(type: .status, id: "b", status: Status.needsInput, detail: "asks permission: Bash"))
        XCTAssertEqual(s.works[1].status, Status.needsInput)
        XCTAssertEqual(s.works[1].statusDetail, "asks permission: Bash")
        s.apply(Event(type: .removed, id: "c"))
        XCTAssertEqual(s.works.map(\.id), ["a", "b"])
        // A newer daemon's event changes nothing.
        let before = s
        s.apply(Event(type: .unknown, id: "a", status: Status.ended))
        XCTAssertEqual(s, before)
    }

    /// The store's narrow readers (each work's slot, the sidebar's ids
    /// and the waiting list) follow every kind of event, and agree with the
    /// whole state.
    @MainActor
    func testSlotsFollowEvents() {
        let store = SampleData.store()
        store.receive(Event(type: .snapshot, works: [work("a"), work("b"), work("c")]))
        let a = store.slot("a"), b = store.slot("b")
        XCTAssertEqual(store.sidebarIDs, ["a", "b", "c"])
        XCTAssertEqual(a.work?.summary, "work a")

        store.receive(Event(type: .status, id: "b", status: Status.needsInput))
        XCTAssertEqual(b.work?.status, Status.needsInput)
        XCTAssertEqual(store.waitingIDs, ["b"])
        XCTAssertEqual(store.works.first { $0.id == "b" }?.status, Status.needsInput)
        XCTAssertEqual(store.waiting.map(\.id), ["b"])

        var pinned = work("c")
        pinned.pinned = true
        store.receive(Event(type: .updated, work: pinned))
        XCTAssertEqual(store.sidebarIDs, ["c", "a", "b"])
        XCTAssertEqual(store.works.map(\.id), ["c", "a", "b"])

        store.mutate { $0.chats["a"] = ChatThread(items: [item("1")], loaded: true) }
        XCTAssertEqual(a.thread.items.map(\.id), ["1"])
        store.receive(Event(type: .chat, id: "a", items: [item("2")]))
        XCTAssertEqual(a.thread.items.map(\.id), ["1", "2"])
        XCTAssertEqual(store.state.chats["a"]?.items.map(\.id), ["1", "2"])
        XCTAssertNotNil(a.lastActive)

        let p = Prompt(kind: PromptKind.question, prompt: "Which?", seen: "x")
        store.receive(Event(type: .prompt, id: "b", prompt: p))
        XCTAssertEqual(store.prompt("b"), p)
        store.receive(Event(type: .box, id: "a", boxActivity: BoxActivity(box: "crispy-rigatoni", running: 1)))
        XCTAssertEqual(store.box("a")?.running, 1)

        store.diffs["a"] = Diff(repos: [])
        store.receive(Event(type: .removed, id: "a"))
        XCTAssertNil(a.work)
        XCTAssertTrue(a.thread.items.isEmpty)
        XCTAssertNil(store.box("a"))
        XCTAssertEqual(store.sidebarIDs, ["c", "b"])
        // What was kept for it goes with it.
        XCTAssertNil(store.diffs["a"])
        XCTAssertFalse(store.slot("a") === a)

        // Writing the whole state reaches the slots too.
        store.state.works[0].summary = "changed"
        XCTAssertEqual(store.work(store.state.works[0].id)?.summary, "changed")
    }

    /// Events from the live stream are taken in together a moment later,
    /// in the order they came.
    @MainActor
    func testEnqueuedEventsKeepTheirOrder() {
        let store = SampleData.store()
        store.receive(Event(type: .snapshot, works: [work("a")]))
        store.mutate { $0.chats["a"] = ChatThread(loaded: true) }
        for n in 0..<50 { store.enqueue(Event(type: .chat, id: "a", items: [item("\(n)")])) }
        store.enqueue(Event(type: .status, id: "a", status: Status.working))
        store.enqueue(Event(type: .status, id: "a", status: Status.idle))
        XCTAssertTrue(store.thread("a").items.isEmpty, "not taken in at once")
        let deadline = Date().addingTimeInterval(2)
        while store.thread("a").items.count < 50 || store.work("a")?.status != Status.idle, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertEqual(store.thread("a").items.map(\.id), (0..<50).map { "\($0)" })
        XCTAssertEqual(store.work("a")?.status, Status.idle)
    }

    func testChatEvents() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a")]))
        // Not opened yet: nothing kept, it loads whole when opened.
        s.apply(Event(type: .chat, id: "a", items: [item("1")]))
        XCTAssertNil(s.chats["a"])
        var t = ChatThread()
        t.items = [item("1", "one"), item("2", "two")]
        t.loaded = true
        s.chats["a"] = t
        var grown = item("2", "two, grown")
        grown.kind = ChatKind.tools
        s.apply(Event(type: .chat, id: "a", items: [grown, item("3", "three")]))
        XCTAssertEqual(s.chats["a"]?.items.map(\.id), ["1", "2", "3"])
        XCTAssertEqual(s.chats["a"]?.items[1].text, "two, grown")
        s.apply(Event(type: .removed, id: "a"))
        XCTAssertNil(s.chats["a"])
    }

    func testNativeSessionChangeClearsHistoryAndAcceptsNewEvents() {
        var s = StoreState()
        var w = Work(id: "a", summary: "Native session", status: Status.running, agent: "codex", nativeChat: true)
        s.apply(Event(type: .snapshot, works: [w]))
        s.chats[w.id] = ChatThread(loaded: true)
        w.agentSessionId = "first"
        s.apply(Event(type: .updated, work: w))
        XCTAssertNil(s.chats[w.id], "The blank session's chat is fetched again when its ID arrives")

        s.chats[w.id] = ChatThread(loading: true, nativeSource: w.nativeChatSource)
        s.apply(Event(type: .chat, id: w.id, items: [item("first:1"), item("first:1"), item("second:1")]))
        XCTAssertEqual(s.chats[w.id]?.items.map(\.id), ["first:1"])

        s.apply(Event(type: .snapshot, works: [w]))
        XCTAssertEqual(s.chats[w.id]?.items.map(\.id), ["first:1"])
        w.agentSessionId = "second"
        s.apply(Event(type: .snapshot, works: [w]))
        XCTAssertNil(s.chats[w.id], "A new native session has its own transcript and cursor")
        s.chats[w.id] = ChatThread(loaded: true, nativeSource: w.nativeChatSource)
        s.apply(Event(type: .chat, id: w.id, items: [item("first:2"), item("second:1")]))
        XCTAssertEqual(s.chats[w.id]?.items.map(\.id), ["second:1"])
    }

    func testNativeModelRefreshTracksOnlyNewRepliesFromCurrentSession() {
        let source = Work.NativeChatSource(agent: "muse", node: nil, session: "current")
        var thread = ChatThread(loaded: true, nativeSource: source)
        thread.merge([ChatItem(id: "current:1:0", kind: ChatKind.user), ChatItem(id: "old:2:0", kind: ChatKind.assistant)])
        XCTAssertNil(thread.latestNativeReplyID)
        thread.merge([ChatItem(id: "current:3:0", kind: ChatKind.assistant)])
        XCTAssertEqual(thread.latestNativeReplyID, "current:3:0")
        XCTAssertFalse(thread.merge([ChatItem(id: "current:3:0", kind: ChatKind.assistant)]))
        thread.merge([ChatItem(id: "current:4:0", kind: ChatKind.assistant)])
        XCTAssertEqual(thread.latestNativeReplyID, "current:4:0")
    }

    func testNativeToolEventsReplaceInPlaceAndIgnoreStaleStarts() {
        let source = Work.NativeChatSource(agent: "codex", node: nil, session: "current")
        let start = ChatItem(id: "current:2:0", kind: ChatKind.tools,
                             calls: [ChatCall(tool: "Bash", summary: "make", ok: false, running: true)])
        let done = ChatItem(id: start.id, kind: ChatKind.tools, tookMs: 2500,
                            calls: [ChatCall(tool: "Bash", summary: "make", ok: false)])
        let prompt = item("current:1:0")
        let reply = ChatItem(id: "current:3:0", kind: ChatKind.assistant)
        var state = StoreState()
        state.chats["a"] = ChatThread(loaded: true, nativeSource: source)
        state.apply(Event(type: .chat, id: "a", items: [prompt, start, reply]))
        let before = state.chats["a"]!
        XCTAssertTrue(state.apply(Event(type: .chat, id: "a", items: [done])))
        let after = state.chats["a"]!
        XCTAssertEqual(after.items, [prompt, done, reply])
        XCTAssertEqual(after.firstChange(since: before.revision, token: before.token), 1)
        XCTAssertFalse(state.apply(Event(type: .chat, id: "a", items: [start])))
        XCTAssertEqual(state.chats["a"]?.revision, after.revision)

        var batched = ChatThread(loaded: true, nativeSource: source)
        batched.merge([prompt, start, reply, done, start])
        XCTAssertEqual(batched.items, after.items)
        var terminalFirst = ChatThread(loaded: true, nativeSource: source)
        terminalFirst.merge([done, start])
        XCTAssertEqual(terminalFirst.items, [done])
    }

    func testNativeBackgroundJobAdvancesAcrossEventsAndPages() {
        let source = Work.NativeChatSource(agent: "codex", node: nil, session: "current")
        let id = "current:2:0"
        func shell(_ call: ChatCall) -> ChatItem {
            ChatItem(id: id, kind: ChatKind.tools, calls: [call])
        }
        let foreground = shell(ChatCall(tool: "Bash", summary: "make", ok: true, exitCode: 0))
        let background = shell(ChatCall(tool: "Bash", summary: "make", ok: false, running: true, background: true))
        let unavailable = shell(ChatCall(tool: "Bash", summary: "Exit status unavailable", ok: false, background: true))
        let exited = shell(ChatCall(tool: "Bash", summary: "Exit code 0", ok: true, exitCode: 0, background: true))
        let withOutput = shell(ChatCall(tool: "Bash", summary: "Exit code 0", ok: true, detail: "Output\nReady",
                                        exitCode: 0, background: true))
        let withLink = shell(ChatCall(tool: "Bash", summary: "Exit code 0", ok: true, detail: "Output\nReady",
                                      links: ["https://example.com/result"], exitCode: 0, background: true))
        let reply = ChatItem(id: "current:3:0", kind: ChatKind.assistant)

        for (earlier, later) in [(foreground, background), (background, unavailable), (unavailable, exited),
                                 (exited, withOutput), (withOutput, withLink), (foreground, withLink)] {
            var streamed = ChatThread(items: [earlier, reply], loaded: true, nativeSource: source)
            XCTAssertTrue(streamed.merge([later]))
            XCTAssertFalse(streamed.merge([earlier]))
            XCTAssertEqual(streamed.items, [later, reply])

            var paged = ChatThread(items: [earlier, reply], loaded: true, nativeSource: source)
            paged.prepend(ChatPage(items: [later], cursor: ""))
            paged.prepend(ChatPage(items: [earlier], cursor: ""))
            XCTAssertEqual(paged.items, streamed.items)
        }
    }

    func testNativeResetDropsMissingRowsAndAcceptsReusedIDs() {
        let source = Work.NativeChatSource(agent: "codex", node: nil, session: "s")
        var state = StoreState()
        let done = ChatItem(id: "s:1:0", kind: ChatKind.tools, calls: [ChatCall(tool: "Bash", summary: "", ok: true)])
        let running = ChatItem(id: done.id, kind: ChatKind.tools, calls: [ChatCall(tool: "Read", summary: "", ok: false, running: true)])
        state.chats["a"] = ChatThread(items: [done, item("s:2:0")], loading: true, nativeSource: source)
        let previous = state.chats["a"]!.token
        XCTAssertFalse(state.apply(Event(type: .chat, id: "a", nativeReset: NativeReset(session: "old", cursor: ""))))
        XCTAssertTrue(state.apply(Event(type: .chat, id: "a", items: [running], nativeReset: NativeReset(session: "s", cursor: done.id))))
        XCTAssertEqual(state.chats["a"]?.items, [running])
        XCTAssertNotEqual(state.chats["a"]?.token, previous)
        XCTAssertEqual(state.chats["a"]?.cursor, done.id)
        XCTAssertTrue(state.apply(Event(type: .chat, id: "a", nativeReset: NativeReset(session: "s", cursor: ""))))
        XCTAssertEqual(state.chats["a"]?.items, [])
        XCTAssertNil(state.chats["a"]?.cursor)
    }

    func testNativeToolResultsSurvivePaginationAndInitialLoad() {
        let source = Work.NativeChatSource(agent: "muse", node: nil, session: "current")
        let start = ChatItem(id: "current:2:0", kind: ChatKind.tools,
                             calls: [ChatCall(tool: "Read", summary: "", ok: false, running: true)])
        let done = ChatItem(id: start.id, kind: ChatKind.tools,
                            calls: [ChatCall(tool: "Read", summary: "", ok: true)])
        let prompt = item("current:1:0")
        let reply = ChatItem(id: "current:3:0", kind: ChatKind.assistant)
        let expected = [prompt, done, reply]
        for (page, live) in [(start, done), (done, start)] {
            var reloaded = ChatThread(loaded: true, nativeSource: source)
            reloaded.merge([prompt, page, reply])
            reloaded.merge([live])
            XCTAssertEqual(reloaded.items, expected)

            var paged = ChatThread(items: [live, reply], cursor: live.id, loaded: true, nativeSource: source)
            paged.prepend(ChatPage(items: [prompt, page], cursor: ""))
            XCTAssertEqual(paged.items, expected)
            XCTAssertNil(paged.cursor)
        }

        var paged = ChatThread(items: [reply], cursor: reply.id, loaded: true, nativeSource: source)
        paged.prepend(ChatPage(items: [prompt, start, done, start], cursor: ""))
        XCTAssertEqual(paged.items, expected)
    }

    func testPrompts() {
        var s = StoreState()
        s.apply(Event(type: .snapshot, works: [work("a")]))
        let p = Prompt(kind: PromptKind.permission, tool: "Bash", options: [PromptOption(key: "1", label: "Yes")], seen: "x")
        s.apply(Event(type: .prompt, id: "a", prompt: p))
        XCTAssertEqual(s.prompts["a"], p)
        s.apply(Event(type: .prompt, id: "a", prompt: Prompt()))
        XCTAssertNil(s.prompts["a"])
        s.apply(Event(type: .prompt, id: "a", prompt: p))
        s.apply(Event(type: .prompt, id: "a"))
        XCTAssertNil(s.prompts["a"])
        s.apply(Event(type: .prompt, id: "a", prompt: p))
        s.apply(Event(type: .snapshot, works: [work("b")]))
        XCTAssertNil(s.prompts["a"], "a prompt of a work gone from the snapshot")
    }

    func testPaging() {
        var t = ChatThread()
        t.items = [item("3"), item("4")]
        t.cursor = "3"
        t.prepend(ChatPage(items: [item("1"), item("2"), item("3")], cursor: ""))
        XCTAssertEqual(t.items.map(\.id), ["1", "2", "3", "4"])
        XCTAssertNil(t.cursor)
    }

    func testSidebarOrder() {
        let ask = Approval(id: "a-1", work: "e", kind: "pr_create", summary: "open a PR")
        let works = [
            work("a", Status.idle), work("b", Status.working), work("c", Status.needsInput),
            work("d", Status.ended), work("e", Status.idle, approvals: [ask]), work("f", Status.starting),
            work("g", Status.needsInput, offline: true),
        ]
        // Status doesn't reorder: only pinning does.
        XCTAssertEqual(StoreState.sidebarOrder(works).map(\.id), ["a", "b", "c", "d", "e", "f", "g"])
        var pinned = works
        pinned[3].pinned = true
        XCTAssertEqual(StoreState.sidebarOrder(pinned).map(\.id), ["d", "a", "b", "c", "e", "f", "g"])
    }

    func testFilter() {
        var w = work("a")
        w.summary = "Speed up login"
        w.tickets = [Ticket(key: "B2B-7", title: "Slow")]
        w.linkedPrs = [PR(number: 815, title: "Cache tokens", url: "https://github.com/acme/tb/pull/815")]
        let other = work("b")
        XCTAssertEqual(StoreState.filter([w, other], "login").map(\.id), ["a"])
        XCTAssertEqual(StoreState.filter([w, other], "b2b-7").map(\.id), ["a"])
        XCTAssertEqual(StoreState.filter([w, other], "#815").map(\.id), ["a"])
        XCTAssertEqual(StoreState.filter([w, other], "cache").map(\.id), ["a"])
        XCTAssertEqual(StoreState.filter([w, other], "  ").count, 2)
    }

    func testBackoff() {
        var b = Backoff(min: 0.5, max: 4)
        XCTAssertEqual([b.fail(), b.fail(), b.fail(), b.fail(), b.fail()], [0.5, 1, 2, 4, 4])
        b.reset()
        XCTAssertEqual(b.fail(), 0.5)
    }
}

final class ViewHelperTests: XCTestCase {
    func testInitialsAndAge() {
        XCTAssertEqual(WorkRow.initials("billing-service"), "BS")
        XCTAssertEqual(WorkRow.initials("lasagna"), "LA")
        let w = Work(id: "a", summary: "", status: Status.idle, created: 1000)
        XCTAssertEqual(WorkRow.age(w, now: Date(timeIntervalSince1970: 1030)), "now")
        XCTAssertEqual(WorkRow.age(w, now: Date(timeIntervalSince1970: 1000 + 125 * 60)), "2h")
        XCTAssertEqual(WorkRow.age(w, last: Date(timeIntervalSince1970: 5000), now: Date(timeIntervalSince1970: 5300)), "5m")
        var remote = w
        remote.node = "mini"
        XCTAssertEqual(WorkRow.secondLine(remote), "on mini")
    }

    func testSidebarAgentLabel() {
        var work = Work(id: "a", summary: "", status: Status.running)
        XCTAssertEqual(AgentChoice.shortName(for: work.agentID), "Claude")
        for (id, label) in [("", "Claude"), ("claude", "Claude"), ("codex", "Codex"), ("muse", "Muse"), ("agy", "AGY")] {
            work.agent = id
            XCTAssertEqual(AgentChoice.shortName(for: work.agentID), label)
        }
    }

    func testStatusPill() {
        XCTAssertEqual(StatusPill.kind(Work(id: "a", summary: "", status: Status.needsInput)), .asked)
        XCTAssertEqual(StatusPill.kind(Work(id: "a", summary: "", status: Status.working)), .working)
        XCTAssertEqual(StatusPill.kind(Work(id: "a", summary: "", status: Status.idle)), .done)
        XCTAssertEqual(StatusPill.kind(Work(id: "a", summary: "", status: Status.ended)), .error)
        XCTAssertEqual(StatusPill.kind(Work(id: "a", summary: "", status: Status.working, offline: true)), .offline)
    }

    func testPRGlyphs() {
        func pr(_ state: String, draft: Bool = false, ci: String = "") -> PR {
            PR(number: 1, state: state, draft: draft, url: "u", ci: ci)
        }
        XCTAssertEqual(DetailsPanel.glyph(pr("MERGED")), "◆")
        XCTAssertEqual(DetailsPanel.glyph(pr("CLOSED")), "✕")
        XCTAssertEqual(DetailsPanel.glyph(pr("OPEN", draft: true)), "◌")
        XCTAssertEqual(DetailsPanel.glyph(pr("OPEN", ci: "passing")), "✓")
        XCTAssertEqual(DetailsPanel.glyph(pr("OPEN", ci: "failing")), "✗")
        XCTAssertEqual(DetailsPanel.glyph(pr("OPEN", ci: "pending")), "●")
    }

    func testTicketKeysAndTook() {
        XCTAssertEqual(NewWorkSheet.keys("B2B-12 and STA-3 then B2B-12 again, not b2b-4"), ["B2B-12", "STA-3"])
        XCTAssertEqual(Formatting.duration(ms: 23000), "23s")
        XCTAssertEqual(Formatting.duration(ms: 134_000), "2m 14s")
    }

    func testScreenFrameDrawing() {
        let f = ScreenFrame(t: "screen", cols: 10, rows: 2, lines: ["ab", "\u{1b}[1mcd"], cx: 2, cy: 1, cursor: true)
        XCTAssertEqual(f.drawing, "\u{1b}[?25l\u{1b}[H\u{1b}[0mab\u{1b}[0m\u{1b}[K\r\n\u{1b}[0m\u{1b}[1mcd\u{1b}[0m\u{1b}[K\u{1b}[0m\u{1b}[J\u{1b}[2;3H\u{1b}[?25h")
    }

    func testStagedUpdatePath() {
        XCTAssertEqual(Updater.staged(beside: URL(fileURLWithPath: "/Users/x/Applications/Lasagna.app")).path,
                       "/Users/x/Applications/.Lasagna-next.app")
    }
}
