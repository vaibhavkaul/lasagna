import XCTest
@testable import Lasagna

@MainActor
final class ArtifactPaneTests: XCTestCase {
    private let file = ChatArtifact(id: String(repeating: "a", count: 32), name: "index.html",
                                    contentType: "application/octet-stream", size: 128)

    func testWindowSelectionAndDetailsAreIndependent() {
        let main = WorkPane(showDetails: false)
        let popout = WorkPane(popout: "w1")
        main.openArtifacts(for: "w1", file: file)
        XCTAssertNil(popout.selectedArtifact)
        popout.openArtifacts(for: "w2", file: file)
        XCTAssertNil(popout.artifactWorkID)
        main.openArtifacts(for: "w2")
        XCTAssertNil(main.selectedArtifact)
        XCTAssertEqual(main.artifactWorkID, "w2")
        main.closeArtifacts()
        XCTAssertFalse(main.showDetails)
        main.openArtifacts(for: "w1", file: file)
        main.toggleDetails(for: "w1")
        XCTAssertNil(main.artifactWorkID)
        XCTAssertNil(main.selectedArtifact)
        XCTAssertTrue(main.showDetails)
    }

    func testLayoutPreservesSpaceForChatOrCoversIt() {
        XCTAssertNil(WorkArea.previewWidth(available: 799, preferred: 600))
        XCTAssertEqual(WorkArea.previewWidth(available: 800, preferred: 600), 340)
        XCTAssertEqual(WorkArea.previewWidth(available: 1250, preferred: 600), 600)
    }

    func testIndexUsesLatestMetadataAndRejectsInvalidIDsAndURLs() {
        var latest = file
        latest.size = 256
        var bad = file
        bad.id = "../"
        var link = file
        link.id = String(repeating: "b", count: 32)
        link.url = "http://localhost:8123/"
        XCTAssertFalse(link.canFetch)
        XCTAssertTrue(link.canShow)
        for raw in ["javascript:alert(1)", "https://user:pass@example.org", "file:///tmp/secret", "http://localhost"] {
            bad.url = raw
            XCTAssertFalse(bad.canShow)
        }
        let items = [ChatItem(id: "first", kind: ChatKind.assistant, artifacts: [file]),
                     ChatItem(id: "last", kind: ChatKind.tools, artifacts: [link, latest, bad])]
        XCTAssertEqual(ArtifactList.files(in: items), [link, latest])
    }

    func testPresentationAndReplyShareOneCardPerTurn() {
        let tool = ChatItem(id: "tool", kind: ChatKind.tools, artifacts: [file])
        let message = ChatItem(id: "reply", kind: ChatKind.assistant, markdown: "[Site](index.html)", artifacts: [file])
        let next = ChatItem(id: "other", kind: ChatKind.assistant, artifacts: [file])
        let layout = ChatRows()
        var thread = ChatThread(items: [tool])
        _ = layout.rows(thread)
        _ = thread.merge([message, ChatItem(id: "user", kind: ChatKind.user), next])
        _ = layout.rows(thread)
        XCTAssertNil(layout.repeated[tool.id])
        XCTAssertEqual(layout.repeated[message.id], [file.id])
        XCTAssertNil(layout.repeated[next.id])
    }

    func testLinkOnlyOpensAnUnambiguousArtifactFromItsOwnRow() throws {
        let local = try XCTUnwrap(URL(string: "sandbox:/output/index.html"))
        XCTAssertEqual(ChatArtifact.match(local, in: [file]), file)
        XCTAssertNil(ChatArtifact.match(local, in: []))
        XCTAssertNil(ChatArtifact.match(local, in: [file, file]))
        XCTAssertNil(ChatArtifact.match(try XCTUnwrap(URL(string: "https://example.org/index.html")), in: [file]))
    }
}
