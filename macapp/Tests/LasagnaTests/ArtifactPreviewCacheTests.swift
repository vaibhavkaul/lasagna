import Foundation
import XCTest
@testable import Lasagna

final class ArtifactPreviewCacheTests: XCTestCase {
    private let scope = ArtifactPreviewCache.Scope(installation: "/test/lasagna", machineID: "machine-a", workID: "work-a")
    private let saved = ChatArtifact(id: String(repeating: "a", count: 32), name: "index.html",
                                     contentType: "application/octet-stream", size: 3,
                                     revision: 1, savedAt: "2026-12-26T12:00:00.123Z")
    private let original = Data("raw".utf8)

    func testCachePersistsSavedPreviewsAcrossInstancesAndSeparatesIdentities() async {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let cache = ArtifactPreviewCache(root: root)
        let staticHTML = Data("static HTML".utf8)
        let storedOriginal = await cache.store(original, in: scope, file: saved, html: false)
        let storedHTML = await cache.store(staticHTML, in: scope, file: saved, html: true)
        XCTAssertTrue(storedOriginal)
        XCTAssertTrue(storedHTML)

        let reopened = ArtifactPreviewCache(root: root)
        let versions = await reopened.versions(in: scope)
        let raw = await reopened.bytes(in: scope, file: saved, html: false)
        let html = await reopened.bytes(in: scope, file: saved, html: true)
        XCTAssertEqual(versions, [saved])
        XCTAssertEqual(raw, original)
        XCTAssertEqual(html, staticHTML)

        let otherMachine = ArtifactPreviewCache.Scope(installation: scope.installation, machineID: "machine-b", workID: scope.workID)
        let otherWork = ArtifactPreviewCache.Scope(installation: scope.installation, machineID: scope.machineID, workID: "work-b")
        let otherInstallation = ArtifactPreviewCache.Scope(installation: "/test/other", machineID: scope.machineID, workID: scope.workID)
        for other in [otherMachine, otherWork, otherInstallation] {
            let data = await reopened.bytes(in: other, file: saved, html: true)
            let list = await reopened.versions(in: other)
            XCTAssertNil(data)
            XCTAssertTrue(list.isEmpty)
        }

        var reusedNumber = saved
        reusedNumber.savedAt = "2026-12-26T12:04:00Z"
        let stale = await reopened.bytes(in: scope, file: reusedNumber, html: true)
        let storedLive = await cache.store(original, in: scope, file: saved.liveFile, html: false)
        XCTAssertNil(stale)
        XCTAssertFalse(storedLive)
    }

    func testReconcileRemovesPrunedRevisionsAndRetainsOtherArtifacts() async {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let cache = ArtifactPreviewCache(root: root)
        var next = saved
        next.revision = 2
        next.savedAt = "2026-12-26T12:01:00Z"
        var other = saved
        other.id = String(repeating: "b", count: 32)
        for file in [saved, next, other] {
            await cache.store(original, in: scope, file: file, html: false)
            await cache.store(original, in: scope, file: file, html: true)
        }

        await cache.reconcile([next], in: scope, artifactID: saved.id)
        let former = await cache.bytes(in: scope, file: saved, html: true)
        let newest = await cache.bytes(in: scope, file: next, html: true)
        let unrelated = await cache.bytes(in: scope, file: other, html: true)
        let versions = await cache.versions(in: scope, artifactID: saved.id)
        XCTAssertNil(former)
        XCTAssertEqual(newest, original)
        XCTAssertEqual(unrelated, original)
        XCTAssertEqual(versions, [next])

        await cache.discard(next, in: scope)
        let removed = await cache.versions(in: scope, artifactID: saved.id)
        XCTAssertTrue(removed.isEmpty)
    }

    func testCacheCapAndTransportOnlyFallback() async {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: root) }
        let cache = ArtifactPreviewCache(root: root, budget: 1024)
        let data = Data(repeating: 1, count: 640)
        var second = saved
        second.revision = 2
        second.savedAt = "2026-12-26T12:01:00Z"
        await cache.store(data, in: scope, file: saved, html: true)
        await cache.store(data, in: scope, file: second, html: true)
        let versions = await cache.versions(in: scope, artifactID: saved.id)
        XCTAssertEqual(versions, [second])
        XCTAssertTrue(ArtifactPreviewCache.canFallback(after: DaemonError.unreachable("offline")))
        XCTAssertTrue(ArtifactPreviewCache.canFallback(after: DaemonError.http(503, "offline")))
        XCTAssertFalse(ArtifactPreviewCache.canFallback(after: DaemonError.http(404, "gone")))
    }

    func testOnlyBoundedOriginalUTF8CanBeUsedForInteractiveHTML() {
        let html = "<script>document.title = 'Test'</script>"
        XCTAssertEqual(ArtifactInteractiveSource.html(Data(html.utf8)), html)
        XCTAssertNil(ArtifactInteractiveSource.html(Data()))
        XCTAssertNil(ArtifactInteractiveSource.html(Data([0xff, 0xfe, 0x61, 0x00])))
        XCTAssertNil(ArtifactInteractiveSource.html(Data([0x61, 0x00])))
        XCTAssertNil(ArtifactInteractiveSource.html(Data(repeating: 0x61, count: ArtifactInteractiveSource.maxBytes + 1)))
    }
}
