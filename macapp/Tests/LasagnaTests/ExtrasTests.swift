import Carbon.HIToolbox
import XCTest
@testable import Lasagna

final class NoteTests: XCTestCase {
    func state(_ works: [Work], prompts: [String: Prompt] = [:]) -> StoreState {
        var s = StoreState()
        s.works = works
        s.prompts = prompts
        return s
    }

    let permission = Prompt(kind: PromptKind.permission, tool: "Bash", input: "gh pr merge 1",
                            options: [PromptOption(key: "1", label: "Yes"), PromptOption(key: "2", label: "Yes, and don't ask again"),
                                      PromptOption(key: "3", label: "No")], seen: "s1")

    func testPermissionNoteOncePerDialog() {
        let w = Work(id: "a", summary: "Merge it", status: Status.needsInput)
        let none = state([w])
        let asking = state([w], prompts: ["a": permission])
        let d = NoteDiff.between(none, asking, oldNodes: [], newNodes: [], front: nil)
        XCTAssertEqual(d.post.count, 1)
        let n = d.post[0]
        XCTAssertEqual(n.id, "prompt-a")
        XCTAssertEqual(n.category, NoteCategory.permission)
        XCTAssertEqual(n.info, ["seen": "s1", "allow": "1", "decline": "3"])
        XCTAssertTrue(n.body.contains("gh pr merge 1"))
        // The same dialog again: nothing new.
        XCTAssertEqual(NoteDiff.between(asking, asking, oldNodes: [], newNodes: [], front: nil), NoteDiff())
        // A new dialog replaces it under the same id.
        var next = permission
        next.seen = "s2"
        let d2 = NoteDiff.between(asking, state([w], prompts: ["a": next]), oldNodes: [], newNodes: [], front: nil)
        XCTAssertEqual(d2.post.map(\.id), ["prompt-a"])
        // Answered: taken away.
        let d3 = NoteDiff.between(asking, none, oldNodes: [], newNodes: [], front: nil)
        XCTAssertEqual(d3.post, [])
        XCTAssertEqual(d3.remove, ["prompt-a"])
        // The work in front gets none.
        XCTAssertEqual(NoteDiff.between(none, asking, oldNodes: [], newNodes: [], front: "a").post, [])
    }

    func testQuestionAndApprovalNotes() {
        let q = Prompt(kind: PromptKind.question, prompt: "Which repo?", options: [PromptOption(key: "1", label: "a")], seen: "q")
        let w = Work(id: "a", summary: "Pick", status: Status.needsInput)
        let d = NoteDiff.between(state([w]), state([w], prompts: ["a": q]), oldNodes: [], newNodes: [], front: nil)
        XCTAssertEqual(d.post.first?.category, NoteCategory.open)
        XCTAssertEqual(d.post.first?.body, "Asks: Which repo?")

        let ask = Approval(id: "a-1", work: "a", kind: "pr_create", summary: "Open a PR in tb")
        var withApproval = w
        withApproval.approvals = [ask]
        let d2 = NoteDiff.between(state([w]), state([withApproval]), oldNodes: [], newNodes: [], front: nil)
        XCTAssertEqual(d2.post.map(\.id), ["approval-a-1"])
        XCTAssertEqual(d2.post.first?.info, ["approval": "a-1"])
        XCTAssertEqual(NoteDiff.between(state([withApproval]), state([w]), oldNodes: [], newNodes: [], front: nil).remove, ["approval-a-1"])
    }

    /// Every new approval gets a notification naming the repo and PR title
    /// (or the Jira space and summary), except the one whose work is shown
    /// in Lasagna's frontmost window; and that window is only a front one
    /// while Lasagna is active.
    func testApprovalNotesLeaveOutOnlyTheVisibleWork() {
        let a = Work(id: "w-d4f0", summary: "Require 2FA", status: Status.working)
        let b = Work(id: "w-77ab", summary: "Tidy logs", status: Status.working)
        var a2 = a, b2 = b
        a2.approvals = [Approval(id: "a-1", work: a.id, kind: ApprovalKind.pr, summary: "Open a PR",
                                 repo: "appian-server", title: "[B2B-3910] Require 2FA")]
        b2.approvals = [Approval(id: "a-2", work: b.id, kind: ApprovalKind.ticket, summary: "Create a ticket",
                                 space: "B2B", title: "Rotate the logs")]
        let front = AppStore.frontWork(active: true, keyPopout: nil, keyIsMain: true, mainShowsWork: true, selected: a.id)
        let d = NoteDiff.between(state([a, b]), state([a2, b2]), oldNodes: [], newNodes: [], front: front)
        XCTAssertEqual(d.post.map(\.id), ["approval-a-2"])
        XCTAssertEqual(d.post[0].title, "w-77ab wants to create a ticket in Jira B2B")
        XCTAssertEqual(d.post[0].body, "Rotate the logs")
        XCTAssertEqual(d.post[0].category, NoteCategory.approval)

        let none = AppStore.frontWork(active: false, keyPopout: nil, keyIsMain: true, mainShowsWork: true, selected: a.id)
        let all = NoteDiff.between(state([a, b]), state([a2, b2]), oldNodes: [], newNodes: [], front: none)
        XCTAssertEqual(Set(all.post.map(\.id)), ["approval-a-1", "approval-a-2"])
        XCTAssertEqual(all.post.first { $0.id == "approval-a-1" }?.title, "w-d4f0 wants to open a PR in appian-server")

        // A pop-out in front shows its own work; Settings or a page in front shows none.
        XCTAssertEqual(AppStore.frontWork(active: true, keyPopout: b.id, keyIsMain: false, mainShowsWork: true, selected: a.id), b.id)
        XCTAssertNil(AppStore.frontWork(active: true, keyPopout: nil, keyIsMain: false, mainShowsWork: true, selected: a.id))
        XCTAssertNil(AppStore.frontWork(active: true, keyPopout: nil, keyIsMain: true, mainShowsWork: false, selected: a.id))
    }

    func testDoneErrorAndNodeNotes() {
        let working = Work(id: "a", summary: "Build", status: Status.working)
        var idle = working
        idle.status = Status.idle
        var ended = working
        ended.status = Status.ended
        XCTAssertEqual(NoteDiff.between(state([working]), state([idle]), oldNodes: [], newNodes: [], front: nil).post.map(\.id), ["done-a"])
        XCTAssertEqual(NoteDiff.between(state([working]), state([idle]), oldNodes: [], newNodes: [], front: "a").post, [])
        XCTAssertEqual(NoteDiff.between(state([working]), state([ended]), oldNodes: [], newNodes: [], front: nil).post.map(\.kind), [.error])
        let on = Node(id: "n1", name: "mini", connected: true)
        var off = on
        off.connected = false
        var loggedOut = on
        loggedOut.logins = ["claude logged out"]
        let s = state([])
        XCTAssertEqual(NoteDiff.between(s, s, oldNodes: [on], newNodes: [off], front: nil).post.first?.body, "mini is offline")
        XCTAssertEqual(NoteDiff.between(s, s, oldNodes: [on], newNodes: [loggedOut], front: nil).post.first?.body, "mini: claude logged out")
    }
}

final class ExtrasTests: XCTestCase {
    func testVersions() {
        XCTAssertTrue(UpdateCheck.newer("v0.8.1", than: "0.8.1-rc.1"))
        XCTAssertFalse(UpdateCheck.newer("v0.8.0", than: "0.8.1-rc.1"))
        XCTAssertTrue(UpdateCheck.newer("v0.8.1-rc.10", than: "0.8.1-rc.2"))
        XCTAssertTrue(UpdateCheck.newer("v0.2.0", than: "0.1.12"))
        XCTAssertTrue(UpdateCheck.newer("v1.0.0", than: "v0.9.9"))
        XCTAssertFalse(UpdateCheck.newer("v0.1.12", than: "0.1.12"))
        XCTAssertFalse(UpdateCheck.newer("v0.1.11", than: "0.1.12"))
        XCTAssertFalse(UpdateCheck.newer("v0.2.0", than: "dev"), "a dev build is never offered an update")
        XCTAssertTrue(UpdateCheck.newer("v0.9.1.1", than: "0.9.1"))
        XCTAssertTrue(UpdateCheck.newer("v0.9.1.10", than: "0.9.1.2"))
        XCTAssertFalse(UpdateCheck.newer("v0.9.1.3", than: "0.9.2"))
    }

    /// `lasagna update --json` events move the window through Downloading
    /// (bytes of bytes), Verifying, Installing and Relaunching.
    func testRelaunchNeedsKnownIdleLocalMachine() {
        XCTAssertFalse(Updater.canQuitSilently(nil, allowedInBackground: false))
        XCTAssertTrue(Updater.canQuitSilently([], allowedInBackground: false))
        XCTAssertTrue(Updater.canQuitSilently(nil, allowedInBackground: true), "allowed in the background, quitting stops nothing")
        var w = Work(id: "a", summary: "Review", status: Status.running)
        w.node = "remote"
        let remote = w
        w.node = nil
        for status in [Status.running, Status.idle, Status.working, Status.starting, Status.needsInput, "unknown"] {
            w.status = status
            XCTAssertFalse(Updater.canQuitSilently([remote, w], allowedInBackground: false), status)
        }
        for status in [Status.ended, Status.completed, Status.queued] {
            w.status = status
            XCTAssertTrue(Updater.canQuitSilently([remote, w], allowedInBackground: false), status)
        }
    }

    func testUpdateProgressFromEvents() throws {
        let lines = [
            #"{"stage":"checking","message":"stable"}"#,
            #"{"stage":"downloading","version":"v0.5.0","done":4194304,"total":8388608,"message":"lasagna-darwin-arm64"}"#,
            #"{"stage":"verifying","version":"v0.5.0","message":"lasagna-darwin-arm64"}"#,
            #"{"stage":"installing","version":"v0.5.0","message":"Installing Lasagna.app"}"#,
            #"{"stage":"done","version":"v0.5.0"}"#,
        ]
        var p = UpdateProgress()
        var steps: [UpdateStep] = []
        for line in lines {
            let ev = try JSON.decoder.decode(UpdateEvent.self, from: Data(line.utf8))
            p = p.applying(ev)
            if steps.last != p.step { steps.append(p.step) }
            if ev.stage == "downloading" { XCTAssertEqual(p.fraction, 0.5) }
        }
        XCTAssertEqual(steps, [.downloading, .verifying, .installing, .relaunching])
        XCTAssertEqual(p.version, "v0.5.0")
        XCTAssertTrue(UpdateCheck.newer("v0.5.0", than: "v0.5.0-beta.2"))
        XCTAssertTrue(UpdateCheck.newer("v0.5.0-beta.10", than: "v0.5.0-beta.2"))
    }

    func testJiraVia() {
        XCTAssertEqual(JiraConfig.via(yaml: "workdir: /w\njira:\n    issue_type: Task\n    via: connector\n    checked: x\n"), "connector")
        XCTAssertEqual(JiraConfig.via(yaml: "jira:\n  via: \"none\"\nweb:\n  via: acli\n"), "none")
        XCTAssertEqual(JiraConfig.via(yaml: "jira:\n    issue_type: Task\nweb:\n    via: other\n"), "acli", "no via means acli")
        XCTAssertEqual(JiraConfig.via(yaml: "workdir: /w\n"), "acli")
        XCTAssertEqual(JiraConfig.describe(nil), "Not set up: run lasagna setup")
    }

    /// Dropped files are attached only when they're images or PDFs.
    func testAttachmentsAcceptImagesAndPDFs() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let names = ["shot.png", "spec.pdf", "build.zip", "notes.txt"]
        for n in names { try Data(n.utf8).write(to: dir.appendingPathComponent(n)) }
        let files = await Attachments.load(names.map { dir.appendingPathComponent($0) })
        XCTAssertEqual(files.map(\.name), ["shot.png", "spec.pdf"])
    }

    func testHotKeyCombo() {
        XCTAssertEqual(HotKey.Combo.default.display, "⌥⌘L")
        XCTAssertEqual(HotKey.Combo(keyCode: UInt32(kVK_ANSI_K), modifiers: UInt32(controlKey | shiftKey)).display, "⌃⇧K")
    }

    func testSettingsDefaultsAndPersistence() throws {
        let name = "lasagna-test-\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        let s = AppSettings(defaults: defaults)
        XCTAssertTrue(s.startDaemon)
        XCTAssertEqual(s.hotKey, .default)
        XCTAssertTrue(NoteKind.allCases.allSatisfy { s.notifies($0) })
        s.notify[.done] = false
        s.hotKey = HotKey.Combo(keyCode: UInt32(kVK_ANSI_K), modifiers: UInt32(cmdKey | optionKey))
        let again = AppSettings(defaults: defaults)
        XCTAssertFalse(again.notifies(.done))
        XCTAssertTrue(again.notifies(.prompt))
        XCTAssertEqual(again.hotKey.display, "⌥⌘K")
    }

    func testMenuBarPill() {
        XCTAssertEqual(MenuBarContent.pill(Work(id: "a", summary: "", status: Status.needsInput)), "Asked")
        XCTAssertEqual(MenuBarContent.pill(Work(id: "a", summary: "", status: Status.needsInput,
                                               approvals: [Approval(id: "x", work: "a", kind: "pr_create", summary: "")])), "Approval")
    }
}
