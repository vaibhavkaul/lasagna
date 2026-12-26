import AppKit
import SwiftUI
import XCTest
@testable import Lasagna

/// Benchmarks of the Mac app's views with StressFixture's big workload,
/// drawn offscreen as the snapshot tests are (the window is never shown).
/// Each prints its time against the budget it is meant to stay under. A
/// few can't get under theirs offscreen (SwiftUI's own layout of the chat
/// is most of their time); those name a ceiling, what they took when the
/// benchmark was written. The failure limit is the larger of the two
/// times the configured slack, unless the benchmark sets an absolute
/// CI limit. Set LASAGNA_PERF_OUT to a file to have the numbers
/// written there as a Markdown table too.
///
///     swift test --filter PerformanceTests
@MainActor
final class PerformanceTests: XCTestCase {
    /// What each benchmark measured, for the table printed at the end.
    nonisolated(unsafe) static var results: [(String, Double, Double, String)] = []
    /// How far past its budget a benchmark may go before it fails: 3x, or
    /// LASAGNA_PERF_SLACK. CI sets more, as GitHub's macOS runners are
    /// about three times slower than a developer's Mac.
    static let slack = ProcessInfo.processInfo.environment["LASAGNA_PERF_SLACK"].flatMap(Double.init) ?? 3.0
    static let isCI = ProcessInfo.processInfo.environment["CI"] == "true"

    override class func tearDown() {
        let rows = results.map { name, ms, budget, note in
            "| \(name) | \(String(format: "%.1f", ms)) ms | \(String(format: "%.0f", budget)) ms | \(note) |"
        }
        let table = (["| Scenario | Measured | Budget | Notes |", "|---|---|---|---|"] + rows).joined(separator: "\n")
        print("\nPERF RESULTS\n" + table + "\n")
        if let out = ProcessInfo.processInfo.environment["LASAGNA_PERF_OUT"] {
            try? table.write(toFile: out, atomically: true, encoding: .utf8)
        }
        super.tearDown()
    }

    override func setUp() {
        super.setUp()
        _ = NSApplication.shared
        ThemeFixture.use("lasagna")
        RenderCount.reset()
    }

    // MARK: harness

    /// A view in an offscreen window, laid out and drawn on demand.
    final class Stage {
        let host: NSView
        let window: NSWindow

        init(_ view: some View, size: CGSize = CGSize(width: 1440, height: 900)) {
            let host = NSHostingView(rootView: view.frame(width: size.width, height: size.height))
            host.appearance = NSAppearance(named: .darkAqua)
            window = NSWindow(contentRect: CGRect(origin: .zero, size: size),
                              styleMask: [.titled, .fullSizeContentView], backing: .buffered, defer: false)
            window.titlebarAppearsTransparent = true
            window.appearance = host.appearance
            window.contentView = host
            self.host = host
        }

        /// Lets SwiftUI take in what changed, then lays out and draws.
        func render() {
            for _ in 0..<2 { CFRunLoopRunInMode(.defaultMode, 0, true) }
            host.layoutSubtreeIfNeeded()
            host.displayIfNeeded()
            CATransaction.flush()
        }

        /// The first full draw, as on opening the window.
        func firstDraw() {
            host.layoutSubtreeIfNeeded()
            render()
            if let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) {
                host.cacheDisplay(in: host.bounds, to: rep)
            }
        }

        /// Waits for lists, fonts and short animations to settle, untimed.
        func settle() {
            for _ in 0..<8 { RunLoop.main.run(until: Date().addingTimeInterval(0.05)) }
            render()
        }

        func find<T: NSView>(_ type: T.Type, in view: NSView? = nil) -> [T] {
            let root = view ?? host
            var out: [T] = []
            for v in root.subviews {
                if let t = v as? T { out.append(t) }
                out += find(type, in: v)
            }
            return out
        }
    }

    func ms(_ block: () -> Void) -> Double {
        let clock = ContinuousClock()
        let d = clock.measure(block)
        return Double(d.components.seconds) * 1000 + Double(d.components.attoseconds) / 1e15
    }

    func median(_ xs: [Double]) -> Double { xs.sorted()[xs.count / 2] }

    /// Records a result and fails only on a large regression.
    func record(_ name: String, _ value: Double, budget: Double, ceiling: Double = 0, ciLimit: Double? = nil,
                _ note: String = "",
                file: StaticString = #filePath, line: UInt = #line) {
        Self.results.append((name, value, budget, note))
        print(String(format: "PERF %@: %.1f ms (budget %.0f ms) %@", name, value, budget, note))
        let limit = (Self.isCI ? ciLimit : nil) ?? max(budget, ceiling) * Self.slack
        XCTAssertLessThan(value, limit, "\(name) took \(value) ms, over its \(limit) ms limit", file: file, line: line)
    }

    /// The longest stretch the main thread spends without coming back to
    /// its run loop while `work` runs, in ms.
    func longestBlock(_ work: () -> Void) -> Double {
        let watch = BlockWatch()
        watch.start()
        work()
        return watch.stop()
    }

    /// Times the stretches between the main run loop's turns, leaving out
    /// the time it sleeps waiting for something to do.
    final class BlockWatch {
        private var last = 0.0
        private var longest = 0.0
        private var observer: CFRunLoopObserver?

        func start() {
            last = CFAbsoluteTimeGetCurrent()
            longest = 0
            let o = CFRunLoopObserverCreateWithHandler(nil, CFRunLoopActivity.allActivities.rawValue, true, 0) { [unowned self] _, activity in
                let t = CFAbsoluteTimeGetCurrent()
                if activity == .afterWaiting {
                    // Woke up: the wait was idle time, not work.
                    last = t
                    return
                }
                longest = max(longest, t - last)
                last = t
            }
            observer = o
            CFRunLoopAddObserver(CFRunLoopGetMain(), o, .commonModes)
        }

        /// Stops watching, and gives the longest stretch in ms.
        func stop() -> Double {
            if let observer { CFRunLoopRemoveObserver(CFRunLoopGetMain(), observer, .commonModes) }
            observer = nil
            longest = max(longest, CFAbsoluteTimeGetCurrent() - last)
            return longest * 1000
        }
    }

    /// Body evaluations since the last reset, without the given views.
    func renders(except: Set<String> = []) -> [String: Int] {
        RenderCount.counts.filter { !except.contains($0.key) && $0.value > 0 }
    }

    func describe(_ c: [String: Int]) -> String {
        c.sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value)" }.joined(separator: " ")
    }

    // MARK: (a) first render

    func testA_FirstRender() {
        var store: AppStore!
        let build = ms { store = StressFixture.store() }
        var stage: Stage!
        let first = ms {
            stage = Stage(RootView().environment(store))
            stage.firstDraw()
        }
        let items = RenderCount.counts["ChatItemView"] ?? 0
        record("a. First render of the main window", first, budget: 1000,
               "fixture built in \(Int(build)) ms; \(items) chat items drawn of 5,000")
        XCTAssertLessThan(items, 1000, "the long chat should lay out lazily")
        _ = stage
    }

    // MARK: (b) switching works

    func testB_SwitchWork() {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        let others = [StressFixture.works[3].id, StressFixture.works[10].id, StressFixture.works[42].id]
        var toLong: [Double] = []
        var toSmall: [Double] = []
        for other in others {
            toSmall.append(ms {
                store.select(other)
                stage.render()
            })
            stage.settle()
            toLong.append(ms {
                store.select(StressFixture.longID)
                stage.render()
            })
            stage.settle()
        }
        record("b. Switch to the 5,000-item work", median(toLong), budget: 100, ceiling: 130)
        record("b. Switch to a small work", median(toSmall), budget: 100, ceiling: 120)
    }

    // MARK: (c) one event

    func testC_SingleEvents() {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()

        var applies: [Double] = []
        var draws: [Double] = []
        var counts = ""
        for n in 0..<9 {
            RenderCount.reset()
            let ev = StressFixture.chatEvent(n)
            applies.append(ms { store.receive(ev) })
            draws.append(ms { stage.render() })
            if n == 8 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Chat event (new reply): store update", median(applies), budget: 2)
        record("c. Chat event (new reply): store update + redraw", median(zip(applies, draws).map(+)),
               budget: 8, ceiling: 20, ciLimit: 200, "bodies: " + counts)

        applies = []
        draws = []
        for n in 0..<9 {
            RenderCount.reset()
            let ev = StressFixture.growEvent(n % 5 + 6)
            applies.append(ms { store.receive(ev) })
            draws.append(ms { stage.render() })
            if n == 8 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Chat event (tool group grows): store update + redraw", median(zip(applies, draws).map(+)), budget: 8, ceiling: 20,
               "bodies: " + counts)

        applies = []
        draws = []
        for n in 0..<9 {
            RenderCount.reset()
            let ev = StressFixture.statusEvent(n)
            applies.append(ms { store.receive(ev) })
            draws.append(ms { stage.render() })
            if n == 8 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Status event (other work): store update", median(applies), budget: 2)
        record("c. Status event (other work): store update + redraw", median(zip(applies, draws).map(+)), budget: 8,
               "bodies: " + counts)

        // The selected work starting and finishing turns.
        draws = []
        for n in 0..<8 {
            RenderCount.reset()
            var ev = Event(type: .status)
            ev.id = StressFixture.longID
            ev.status = n % 2 == 0 ? Status.idle : Status.working
            draws.append(ms {
                store.receive(ev)
                stage.render()
            })
            if n == 7 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Status event (selected work): store update + redraw", median(draws), budget: 8, ceiling: 30, "bodies: " + counts)
    }

    // MARK: (d) a burst of 200 events

    func testD_Burst() {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        let events = StressFixture.burst(200)

        // The longest stretch the main thread spends without coming back
        // to its run loop, as the events arrive the way EventStream hands
        // them over (one main-actor job each) and the window redraws.
        let watch = BlockWatch()
        RenderCount.reset()
        var delivered = false
        var longest = 0.0
        let total = ms {
            watch.start()
            deliver(store, events) { delivered = true }
            let deadline = Date().addingTimeInterval(20)
            while !delivered && Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.001))
                stage.host.layoutSubtreeIfNeeded()
                stage.host.displayIfNeeded()
            }
            for _ in 0..<10 {
                RunLoop.main.run(until: Date().addingTimeInterval(0.005))
                stage.host.layoutSubtreeIfNeeded()
                stage.host.displayIfNeeded()
            }
            longest = watch.stop()
        }
        let chats = RenderCount.counts["ChatView"] ?? 0
        record("d. 200-event burst: longest main-thread block", longest, budget: 50,
               "whole burst \(Int(total)) ms; ChatView bodies \(chats)")
        // On a busy machine the last batches can still be queued here: let
        // them land (outside the timing) before checking every event did.
        let want = 5000 + 50 + 34
        let drainBy = Date().addingTimeInterval(10)
        while store.thread(StressFixture.longID).items.count < want && Date() < drainBy {
            RunLoop.main.run(until: Date().addingTimeInterval(0.005))
        }
        XCTAssertEqual(store.thread(StressFixture.longID).items.count, want)
    }

    /// Hands events to the store as EventStream does: decoded off the main
    /// thread, each handed over with an await on the main actor.
    private func deliver(_ store: AppStore, _ events: [Event], done: @escaping @MainActor () -> Void) {
        let hand: @MainActor (Event) -> Void = { store.enqueue($0) }
        Task.detached {
            for ev in events { await hand(ev) }
            await done()
        }
    }

    // MARK: (e) typing in the composer

    func testE_ComposerKeystroke() throws {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        let editor = try XCTUnwrap(stage.find(NSTextView.self).first { $0.isEditable }, "the composer's text view")
        stage.window.makeFirstResponder(editor)
        stage.settle()
        var times: [Double] = []
        var others: [String: Int] = [:]
        for ch in "hello" {
            RenderCount.reset()
            times.append(ms {
                editor.insertText(String(ch), replacementRange: editor.selectedRange())
                stage.render()
            })
            others.merge(renders(except: ["Composer"])) { $0 + $1 }
            stage.settle()
        }
        // Let the draft be written, then forget it.
        RunLoop.main.run(until: Date().addingTimeInterval(0.6))
        store.drafts.clear(StressFixture.longID)
        record("e. Composer keystroke", median(times), budget: 8, ceiling: 12,
               others.isEmpty ? "only the composer redrew" : "also redrew: " + describe(others))
        XCTAssertEqual(others, [:], "a keystroke should redraw only the composer")
    }

    // MARK: (f) the long chat

    func testF_ScrollLongChat() throws {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        // The chat's scroll view: the widest one (the sidebar's is narrow).
        let scroll = try XCTUnwrap(stage.find(NSScrollView.self).max { $0.frame.width < $1.frame.width },
                                   "the chat's scroll view")
        let clip = scroll.contentView
        RenderCount.reset()
        var steps: [Double] = []
        // Up the chat 700 pt at a time, past the top of what was first
        // shown, letting lists settle between steps as a real scroll would.
        for _ in 0..<60 {
            let y = max(0, clip.bounds.origin.y - 700)
            steps.append(ms {
                clip.scroll(to: NSPoint(x: 0, y: y))
                scroll.reflectScrolledClipView(clip)
                stage.render()
            })
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let items = RenderCount.counts["ChatItemView"] ?? 0
        record("f. Scroll the long chat, per 700 pt step", median(steps), budget: 16, ceiling: 24,
               "worst step \(Int(steps.max() ?? 0)) ms; \(items) item bodies over 60 steps")
        XCTAssertGreaterThan(items, 0, "the chat should have scrolled")
        XCTAssertLessThan(items, 2000, "scrolling should build only the rows coming into view")
    }

    // MARK: (g) theme switch

    func testG_ThemeSwitch() {
        defer { ThemeFixture.use("lasagna") }
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        var times: [Double] = []
        for id in ["msdos", "lasagna", "win95", "lasagna", "solarized"] {
            times.append(ms {
                ThemeFixture.use(id)
                stage.render()
            })
            stage.settle()
        }
        record("g. Live theme switch", median(times), budget: 150, "worst \(Int(times.max() ?? 0)) ms")
    }

    // MARK: (i) one chat row of each kind

    /// What building one row costs, by kind: a new reply costs this as it
    /// scrolls into view (in the app; the offscreen window doesn't run the
    /// scroll's animation).
    func testI_RowCosts() {
        let store = StressFixture.store()
        let work = StressFixture.works[0]
        func perRow(_ make: (Int) -> ChatItem) -> Double {
            let items = (0..<10).map(make)
            var best = Double.infinity
            for _ in 0..<3 {
                best = min(best, ms {
                    let s = Stage(VStack(alignment: .leading, spacing: 18) {
                        ForEach(items) { ChatItemView(item: $0, work: work) }
                        Spacer()
                    }
                    .frame(width: Theme.chatWidth)
                    .environment(store), size: CGSize(width: 800, height: 3000))
                    s.firstDraw()
                })
            }
            return best / Double(items.count)
        }
        func reply(_ md: String) -> (Int) -> ChatItem { { ChatItem(id: "r\($0)", kind: ChatKind.assistant, markdown: md) } }
        func copy(_ n: Int) -> (Int) -> ChatItem { { var i = StressFixture.item(n); i.id = "k\($0)"; return i } }
        record("i. Row: short reply", perRow(reply(StressFixture.markdowns[2])), budget: 16)
        record("i. Row: reply with a code block", perRow(reply(StressFixture.markdowns[0])), budget: 16)
        record("i. Row: reply with a table", perRow(reply(StressFixture.markdowns[1])), budget: 16)
        record("i. Row: tool group with box pills", perRow(copy(1)), budget: 16)
        record("i. Row: teammate's take card", perRow(copy(9)), budget: 16)
        record("i. Row: workflow card", perRow(copy(19)), budget: 16)
    }

    // MARK: (h) pop-outs

    func testH_PopOuts() {
        let store = StressFixture.store(selected: StressFixture.works[5].id)
        let ids = [StressFixture.longID, StressFixture.works[1].id, StressFixture.works[2].id]
        store.popouts = ids
        let main = Stage(RootView().environment(store))
        main.firstDraw()
        main.settle()
        var stages: [Stage] = []
        let open = ms {
            for id in ids {
                let s = Stage(WorkWindowContent(workID: id, pane: store.popoutPane(id)).environment(store),
                              size: CGSize(width: 920, height: 780))
                s.firstDraw()
                stages.append(s)
            }
        }
        record("h. Open 3 pop-out windows' content", open, budget: 600, "one with the 5,000-item chat")
        for s in stages { s.settle() }

        var events: [Double] = []
        var chats = 0
        for n in 0..<5 {
            RenderCount.reset()
            let ev = StressFixture.growEvent(n + 6, work: ids[1])
            events.append(ms {
                store.receive(ev)
                main.render()
                for s in stages { s.render() }
            })
            chats = RenderCount.counts["ChatView"] ?? 0
            main.settle()
            for s in stages { s.settle() }
        }
        let event = median(events)
        record("h. Chat event with 3 pop-outs open", event, budget: 8, ceiling: 10,
               "ChatView bodies \(chats) (1 is ideal); bodies: " + describe(renders()))
    }
}
