import XCTest
@testable import Lasagna

final class ChatAttachmentTests: XCTestCase {
    let shot = Attachment(n: 3, name: "my shot.png", path: "attachments/3-my-shot.png")
    let pdf = Attachment(n: 4, name: "notes.pdf", path: "attachments/4-notes.pdf")

    func testDraftRestoresFilesAndSendsOnlyRemainingReferences() {
        var work = Work(id: "a", summary: "Review", folder: "/tmp/My Code (1)", status: "active")
        work.attachments = [shot, pdf]
        let text = "Compare these\non mobile"
        let draft = ChatAttachmentParts.message(text: text, files: [pdf, shot], work: work)
        XCTAssertEqual(draft, text + " `/tmp/My Code (1)/attachments/4-notes.pdf` `/tmp/My Code (1)/attachments/3-my-shot.png`")
        let restored = ChatAttachmentParts(draft, work: work)
        XCTAssertEqual(restored.files, [pdf, shot])
        XCTAssertEqual(restored.text, text)
        XCTAssertEqual(ChatAttachmentParts.message(text: "", files: [shot], work: work),
                       "`/tmp/My Code (1)/attachments/3-my-shot.png`")
        XCTAssertEqual(ChatAttachmentParts.message(text: text, files: [], work: work), text)
        let legacy = ChatAttachmentParts("look /tmp/My Code (1)/attachments/3-my-shot.png here", work: work)
        XCTAssertEqual(legacy.text, "look here")
        XCTAssertEqual(legacy.files, [shot])
    }

    func testRemoteAndImageOnly() {
        var work = Work(id: "node:a", summary: "Review", folder: "/tmp/other", status: "active")
        work.node = "node"
        work.attachments = [shot]
        let wire = ChatAttachmentParts.message(text: "", files: [shot], work: work)
        XCTAssertEqual(wire, shot.path)
        let parts = ChatAttachmentParts(wire, work: work)
        XCTAssertEqual(parts.files, [shot])
        XCTAssertTrue(parts.text.isEmpty)
    }

    func testOtherPathsRemainLiteral() {
        var work = Work(id: "a", summary: "Review", folder: "/tmp/a", status: "active")
        work.attachments = [shot, Attachment(n: 5, name: "bad", path: "attachments/5-../file.png")]
        for text in ["https://example.org/" + shot.path, "../" + shot.path, "/tmp/b/" + shot.path,
                     shot.path + ".bak", "attachments/5-../file.png", pdf.path, "Read   this\n"] {
            let parts = ChatAttachmentParts(text, work: work)
            XCTAssertEqual(parts.text, text)
            XCTAssertTrue(parts.files.isEmpty)
        }
    }

    func testBackgroundControlsAreCompactAndKeepTheirReplyIdentity() {
        let jobs = "2 background terminals running"
        var panel = NativeInteraction(state: "done", seen: "turn", actions: [
            .init(key: "jobs", label: "View background terminals"),
            .init(key: "stop-jobs", label: "Stop all background terminals")
        ], background: jobs, status: "Context · 72% used · Warnings available")
        XCTAssertEqual(panel.compactBackground, jobs)
        XCTAssertEqual(panel.reply(action: "jobs")?.seen, "turn")
        XCTAssertEqual(panel.reply(action: "stop-jobs")?.action, "stop-jobs")
        panel.kind = "permission"
        XCTAssertNil(panel.compactBackground)
        panel.kind = nil
        panel.actions = [.init(key: "select-task", label: "Select task")]
        XCTAssertEqual(panel.compactBackground, jobs)
        panel.actions = [.init(key: "approve", label: "Approve")]
        XCTAssertNil(panel.compactBackground)
    }

    func testPassiveStatusIsCompactButPromptsKeepTheirControls() {
        let status = "Context · 39% used · Warnings available"
        XCTAssertEqual(NativeInteraction(state: "done", status: status).statusOnly, status)
        XCTAssertNil(NativeInteraction(state: "waiting", kind: "permission", status: status).statusOnly)
        XCTAssertNil(NativeInteraction(state: "waiting", body: "Review this", status: status).statusOnly)
        XCTAssertNil(NativeInteraction(state: "waiting", input: "Answer", status: status).statusOnly)
        XCTAssertNil(NativeInteraction(state: "working", background: "Build", status: status).statusOnly)
        XCTAssertNil(NativeInteraction(state: "waiting", actions: [.init(key: "yes", label: "Yes")], status: status).statusOnly)
    }
}
