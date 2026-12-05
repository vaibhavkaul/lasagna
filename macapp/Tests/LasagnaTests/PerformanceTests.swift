import AppKit
import SwiftUI
import XCTest
@testable import Lasagna

/// Benchmarks of the Mac app's views with StressFixture's big workload,
/// drawn offscreen as the snapshot tests are (the window is never shown).
/// Each prints its time against the budget it is meant to stay under, and
/// fails only past three times that budget, so a slow CI machine doesn't
/// flake but a large regression shows. Set LASAGNA_PERF_OUT to a file to
/// have the numbers written there as a Markdown table too.
///
///     swift test --filter PerformanceTests
@MainActor
final class PerformanceTests: XCTestCase {
    /// What each benchmark measured, for the table printed at the end.
    nonisolated(unsafe) static var results: [(String, Double, Double, String)] = []
    static let slack = 3.0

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

        /// Waits for lists and fonts to settle, untimed.
        func settle() {
            for _ in 0..<5 { RunLoop.main.run(until: Date().addingTimeInterval(0.05)) }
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
    func record(_ name: String, _ value: Double, budget: Double, _ note: String = "",
                file: StaticString = #filePath, line: UInt = #line) {
        Self.results.append((name, value, budget, note))
        print(String(format: "PERF %@: %.1f ms (budget %.0f ms) %@", name, value, budget, note))
        XCTAssertLessThan(value, budget * Self.slack, "\(name) took \(value) ms, over 3x its \(budget) ms budget",
                          file: file, line: line)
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
        record("b. Switch to the 5,000-item work", median(toLong), budget: 100)
        record("b. Switch to a small work", median(toSmall), budget: 100)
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
        for n in 0..<5 {
            RenderCount.reset()
            applies.append(ms { store.receive(StressFixture.chatEvent(n)) })
            draws.append(ms { stage.render() })
            if n == 4 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Chat event: store update", median(applies), budget: 2)
        record("c. Chat event: store update + redraw", median(zip(applies, draws).map(+)), budget: 8,
               "bodies: " + counts)

        applies = []
        draws = []
        for n in 0..<5 {
            RenderCount.reset()
            applies.append(ms { store.receive(StressFixture.statusEvent(n)) })
            draws.append(ms { stage.render() })
            if n == 4 { counts = describe(renders()) }
            stage.settle()
        }
        record("c. Status event (other work): store update", median(applies), budget: 2)
        record("c. Status event (other work): store update + redraw", median(zip(applies, draws).map(+)), budget: 8,
               "bodies: " + counts)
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
        var last = CFAbsoluteTimeGetCurrent()
        var longest = 0.0
        let observer = CFRunLoopObserverCreateWithHandler(nil, CFRunLoopActivity.allActivities.rawValue, true, 0) { _, _ in
            let t = CFAbsoluteTimeGetCurrent()
            longest = max(longest, t - last)
            last = t
        }
        CFRunLoopAddObserver(CFRunLoopGetMain(), observer, .commonModes)
        RenderCount.reset()
        var delivered = false
        let total = ms {
            last = CFAbsoluteTimeGetCurrent()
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
        }
        CFRunLoopRemoveObserver(CFRunLoopGetMain(), observer, .commonModes)
        let chats = RenderCount.counts["ChatView"] ?? 0
        record("d. 200-event burst: longest main-thread block", longest * 1000, budget: 50,
               "whole burst \(Int(total)) ms; ChatView bodies \(chats)")
        XCTAssertEqual(store.thread(StressFixture.longID).items.count, 5000 + 50 + 34)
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
        store.drafts.clear(StressFixture.longID)
        record("e. Composer keystroke", median(times), budget: 8,
               others.isEmpty ? "only the composer redrew" : "also redrew: " + describe(others))
        XCTAssertEqual(others, [:], "a keystroke should redraw only the composer")
    }

    // MARK: (f) the long chat

    func testF_ScrollLongChat() throws {
        let store = StressFixture.store()
        let stage = Stage(RootView().environment(store))
        stage.firstDraw()
        stage.settle()
        let scroll = try XCTUnwrap(stage.find(NSScrollView.self).max {
            ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0)
        }, "the chat's scroll view")
        let clip = scroll.contentView
        RenderCount.reset()
        var steps: [Double] = []
        var y = clip.bounds.origin.y
        for _ in 0..<30 {
            y = max(0, y - 700)
            steps.append(ms {
                clip.scroll(to: NSPoint(x: 0, y: y))
                scroll.reflectScrolledClipView(clip)
                stage.render()
            })
        }
        let items = RenderCount.counts["ChatItemView"] ?? 0
        record("f. Scroll the long chat, per 700 pt step", median(steps), budget: 16,
               "worst step \(Int(steps.max() ?? 0)) ms; \(items) item bodies over 30 steps")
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

        RenderCount.reset()
        let event = ms {
            store.receive(StressFixture.chatEvent(1, work: ids[1]))
            main.render()
            for s in stages { s.render() }
        }
        let chats = RenderCount.counts["ChatView"] ?? 0
        record("h. Chat event with 3 pop-outs open", event, budget: 8, "ChatView bodies \(chats) (1 is ideal)")
    }
}
