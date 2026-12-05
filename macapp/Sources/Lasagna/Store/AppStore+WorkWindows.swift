import AppKit
import Foundation

/// A pop-out's window, held weakly: AppKit owns it.
final class WeakWindow {
    weak var window: NSWindow?
    init(_ window: NSWindow) { self.window = window }
}

/// Pop-out work windows: a work in a window of its own, with just its
/// header, chat and composer. The store and its event stream are shared, so
/// every window shows the same works live.
extension AppStore {
    func isPoppedOut(_ id: String) -> Bool { popouts.contains(id) }

    /// The pane of a work's pop-out, made when first asked for. Its details
    /// panel starts closed.
    func popoutPane(_ id: String) -> WorkPane {
        if let p = popoutPanes[id] { return p }
        let p = WorkPane(popout: id, showDetails: false)
        popoutPanes[id] = p
        return p
    }

    /// Opens a work in a window of its own, or brings its window forward
    /// when it has one. The main window moves on to another work.
    func popOut(_ id: String) {
        guard work(id) != nil else { return }
        if popouts.contains(id) {
            focusWorkWindow(id)
            return
        }
        // A fresh pane: chat showing, details folded away.
        popoutPanes[id] = nil
        markPoppedOut(id)
        openWorkWindow?(id)
    }

    /// Notes a work as popped out, once: the main window stops showing it.
    func markPoppedOut(_ id: String) {
        guard !popouts.contains(id) else { return }
        popouts.append(id)
        _ = popoutPane(id)
        let next = WorkWindows.mainSelection(selectedID, in: works, poppedOut: Set(popouts))
        if next != selectedID {
            selectedID = next
            editingSummary = false
            if let next { Task { await opened(next) } }
        }
        Task { await opened(id) }
        saveWorkWindows()
    }

    /// A pop-out's window is up: kept to bring forward and arrange, put
    /// where it was last time, and its moves saved.
    func workWindowAppeared(_ id: String, window: NSWindow) {
        // A window for a work that is gone (macOS restoring it, say) is
        // closed rather than kept as a pop-out.
        if restoredWorkWindows, work(id) == nil {
            window.close()
            return
        }
        markPoppedOut(id)
        popoutWindows[id] = WeakWindow(window)
        if let f = popoutFrames[id] {
            window.setFrame(f, display: true)
        }
    }

    /// A pop-out moved or was resized.
    func workWindowMoved(_ id: String, frame: CGRect) {
        guard popouts.contains(id) else { return }
        popoutFrames[id] = frame
        saveWorkWindows()
    }

    /// A pop-out was closed (⌘W, its close button): the work goes back to
    /// the main window, and is selected there unless the main window shows
    /// another work with a message being typed.
    func workWindowClosed(_ id: String) {
        guard !terminating, popouts.contains(id) else { return }
        forget(id)
        guard work(id) != nil else { return }
        let main = selectedID.flatMap { work($0) == nil ? nil : $0 }
        if let pick = WorkWindows.selectionAfterClose(id, mainSelected: main, mainDraft: main.map { drafts.text($0) } ?? "") {
            select(pick)
        }
    }

    /// ↙ and Move Back to Main Window: the work goes back to the main
    /// window, selected, and the main window comes forward.
    func popIn(_ id: String) {
        guard popouts.contains(id) else { return }
        let window = popoutWindows[id]?.window
        forget(id)
        window?.close()
        bringForward()
        select(id)
    }

    private func forget(_ id: String) {
        popouts.removeAll { $0 == id }
        popoutWindows[id] = nil
        popoutPanes[id] = nil
        popoutFrames[id] = nil
        saveWorkWindows()
    }

    /// Brings a pop-out's window forward, opening it again if it isn't up.
    func focusWorkWindow(_ id: String) {
        NSApp?.activate(ignoringOtherApps: true)
        if let w = popoutWindows[id]?.window {
            if w.isMiniaturized { w.deminiaturize(nil) }
            w.makeKeyAndOrderFront(nil)
        } else {
            openWorkWindow?(id)
        }
    }

    /// Closes the pop-outs of works that are gone (completed, removed,
    /// moved to another machine), with a line saying so.
    func closeGoneWorkWindows(before: StoreState) {
        let gone = popouts.filter { work($0) == nil }
        guard !gone.isEmpty else { return }
        for id in gone {
            let window = popoutWindows[id]?.window
            forget(id)
            window?.close()
        }
        let names = gone.compactMap { id in before.works.first { $0.id == id }?.summary }
        let what = names.count == 1 ? "“\(names[0])”" : "\(gone.count) works"
        let message = "Closed the window for \(what): completed or removed."
        notice = message
        Task {
            try? await Task.sleep(nanoseconds: 6_000_000_000)
            if notice == message { notice = nil }
        }
    }

    // MARK: kept across restarts

    func saveWorkWindows() {
        guard restoredWorkWindows, !terminating else { return }
        savedWindows.save(popouts.map { id in
            SavedWorkWindow(work: id, frame: popoutFrames[id] ?? popoutWindows[id]?.window?.frame,
                            details: popoutPanes[id]?.showDetails ?? false)
        })
    }

    /// At launch, once the works are known: reopens last time's pop-outs
    /// where they were, when Settings says to. Completed and gone works
    /// are left out, and frames off every screen are moved onto one.
    func restoreWorkWindows(screens: [CGRect] = NSScreen.screens.map(\.visibleFrame)) {
        restoredWorkWindows = true
        let saved = savedWindows.load()
        guard settings.reopenWorkWindows else {
            savedWindows.save([])
            return
        }
        let plan = WorkWindows.restore(saved, works: state.works, screens: screens)
        for s in plan {
            popoutPane(s.work).showDetails = s.details
            if let f = s.frame { popoutFrames[s.work] = f }
            markPoppedOut(s.work)
            openWorkWindow?(s.work)
        }
        saveWorkWindows()
    }

    /// View > Arrange Work Windows: the pop-outs side by side on the
    /// screen in front. Full-screen ones are left alone.
    func arrangeWorkWindows() {
        let windows = popouts.compactMap { id in popoutWindows[id]?.window.map { (id, $0) } }
            .filter { !$0.1.styleMask.contains(.fullScreen) }
        guard let screen = NSApp?.keyWindow?.screen ?? windows.first?.1.screen ?? NSScreen.main else { return }
        let frames = WorkWindows.sideBySide(windows.count, in: screen.visibleFrame)
        for ((id, w), f) in zip(windows, frames) {
            if w.isMiniaturized { w.deminiaturize(nil) }
            w.setFrame(f, display: true, animate: true)
            w.orderFront(nil)
            popoutFrames[id] = f
        }
        saveWorkWindows()
    }
}
