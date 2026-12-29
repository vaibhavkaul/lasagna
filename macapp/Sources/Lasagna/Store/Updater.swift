import AppKit
import Foundation
import ServiceManagement

/// `lasagna update` doesn't replace the app while it runs: it leaves the new
/// one beside it, as .Lasagna-next.app (already checked), and the app swaps
/// it in through a helper that waits for it to quit: right away after
/// Install and Relaunch, or when it next starts.
enum Updater {
    static let stagedName = ".Lasagna-next.app"

    static func staged(beside bundle: URL) -> URL {
        bundle.deletingLastPathComponent().appendingPathComponent(stagedName)
    }

    // macOS may terminate the app's entire process coalition on quit when
    // background activity is disabled. Even detached tmux panes can belong
    // to it. Never equate an unavailable daemon with an empty session list.
    // Once Lasagna is allowed to run in the background (its login item is
    // on), macOS leaves them running, so there's nothing to warn about.
    static func canQuitSilently(_ works: [Work]?, allowedInBackground: Bool = LoginItem.isOn) -> Bool {
        if allowedInBackground { return true }
        guard let works else { return false }
        return !works.contains { work in
            !work.isRemote && ![Status.ended, Status.completed, Status.queued].contains(work.status)
        }
    }

    /// The daemon's works, waiting a few seconds for one that is restarting
    /// (after an update or a reinstall). nil if it never answers.
    static func localWorks(wait: Duration = .seconds(5)) async -> [Work]? {
        let end = ContinuousClock.now + wait
        while true {
            if let works = try? await DaemonClient().works() { return works }
            if ContinuousClock.now >= end { return nil }
            try? await Task.sleep(for: .milliseconds(250))
        }
    }

    @MainActor static private(set) var relaunching = false

    /// Set by "Don't ask again" on the quit warning.
    static let quitQuietlyKey = "quitWithoutAsking"

    @MainActor
    static func confirmQuit(works: [Work]?, restarting: Bool) -> Bool {
        if canQuitSilently(works) || (!restarting && UserDefaults.standard.bool(forKey: quitQuietlyKey)) { return true }
        let alert = NSAlert()
        alert.messageText = works == nil ? "Lasagna could not check for local sessions."
            : "Local sessions may stop if Lasagna quits."
        alert.informativeText = "When background activity is disabled, macOS can stop agents and servers on this Mac. "
            + (restarting ? "You can leave the update ready for later." : "Close the window to keep Lasagna running.")
        alert.addButton(withTitle: "Keep Lasagna Open")
        let proceed = alert.addButton(withTitle: restarting ? "Restart Anyway" : "Quit Anyway")
        proceed.hasDestructiveAction = true
        alert.informativeText += "\n\nTo review access, open Login Items & Extensions and find Lasagna under Allow in the Background."
        alert.addButton(withTitle: "Open Login Items…")
        // Restarting for an update keeps its own warning.
        alert.showsSuppressionButton = !restarting
        alert.suppressionButton?.title = "Don't ask again"
        let answer = alert.runModal()
        if answer == .alertSecondButtonReturn, alert.suppressionButton?.state == .on {
            UserDefaults.standard.set(true, forKey: quitQuietlyKey)
        }
        if answer == .alertThirdButtonReturn { SMAppService.openSystemSettingsLoginItems() }
        return answer == .alertSecondButtonReturn
    }

    /// An automatic handoff must never interrupt local work. Check after
    /// daemon startup, before relying on the UI's first event snapshot.
    @MainActor
    static func finishStagedUpdate() async {
        let bundle = Bundle.main.bundleURL
        guard bundle.pathExtension == "app",
              FileManager.default.fileExists(atPath: staged(beside: bundle).appendingPathComponent("Contents/Info.plist").path)
        else { return }
        guard canQuitSilently(await localWorks()) else { return }
        relaunch()
    }

    /// The helper: waits for the app ($0, a pid) to quit, swaps the staged
    /// app ($2) in for it ($1) in two renames, putting the old one back if
    /// the second fails, and opens it again. The app is always either the
    /// old one or the new one.
    static let swapScript = """
    while kill -0 "$0" 2>/dev/null; do sleep 0.2; done
    if [ -f "$2/Contents/Info.plist" ]; then
        rm -rf "$1.old"
        if mv "$1" "$1.old"; then
            if mv "$2" "$1"; then rm -rf "$1.old"; else mv "$1.old" "$1"; fi
        fi
    fi
    open "$1"
    """

    /// Quits and opens the app again, after swapping in an update staged
    /// beside it.
    @MainActor
    static func relaunch() {
        let bundle = Bundle.main.bundleURL
        guard bundle.pathExtension == "app" else { return }
        let script = swapScript
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", script, String(ProcessInfo.processInfo.processIdentifier), bundle.path,
                       staged(beside: bundle).path]
        do {
            try p.run()
        } catch {
            return
        }
        relaunching = true
        NSApp.terminate(nil)
    }
}
