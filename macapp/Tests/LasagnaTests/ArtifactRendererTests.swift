import ImageIO
import UniformTypeIdentifiers
import XCTest
@testable import Lasagna

final class ArtifactRendererTests: XCTestCase {
    private func kind(_ name: String, mime: String = "application/octet-stream") -> ArtifactKind {
        ArtifactKind(.init(id: String(repeating: "a", count: 32), name: name, contentType: mime, size: 1))
    }

    func testPreviewKindFallsBackToTheFilenameForOlderDaemons() {
        XCTAssertEqual(kind("REPORT.HTML"), .html)
        XCTAssertEqual(kind("notes.markdown"), .markdown)
        XCTAssertEqual(kind("guide.PDF"), .pdf)
        XCTAssertEqual(kind("settings.json"), .text)
        XCTAssertEqual(kind("output.log"), .text)
        XCTAssertEqual(kind("bundle.zip"), .unsupported)
        XCTAssertEqual(kind("drawing.svg"), .unsupported)
        XCTAssertEqual(kind("fake.png"), .unsupported)
        XCTAssertEqual(kind("payload.bin"), .unsupported)
    }

    func testCommonSourceFilesPreviewAsInertTextWithGenericMIME() {
        let names = [
            "main.Go", "main.rS", "app.tS", "app.Tsx", "app.jS", "app.Jsx", "module.mJs",
            "styles.Css", "settings.jSon", "main.pY", "main.rB", "Main.jAva", "main.C",
            "main.cPp", "main.Swift", "query.sQl", "setup.sH", "config.Yaml", "config.yMl",
            "config.tOml", "output.LoG", "data.xMl", "Main.Kt", "index.pHp", "Main.cS",
            "App.vUe", "App.Svelte", "main.dArt", "DoCkErFiLe",
        ]
        for mime in ["application/octet-stream", "", "text/plain"] {
            for name in names {
                XCTAssertEqual(kind(name, mime: mime), .text, "\(name) with MIME '\(mime)'")
            }
        }
    }

    func testSpecificMIMETypeAndSourceAvailability() {
        XCTAssertEqual(kind("diagram", mime: "image/webp"), .image)
        XCTAssertEqual(kind("file", mime: "Text/Markdown; charset=utf-8"), .markdown)
        XCTAssertEqual(kind("file", mime: "application/pdf"), .pdf)
        XCTAssertEqual(kind("file", mime: "text/plain"), .text)
        XCTAssertEqual(kind("notes.md", mime: "application/zip"), .unsupported)
        XCTAssertEqual(kind("main.go", mime: "image/png"), .image)
        XCTAssertEqual(kind("app.tsx", mime: "application/zip"), .unsupported)
        XCTAssertEqual(kind("data.xml", mime: "image/svg+xml"), .unsupported)
        XCTAssertEqual(kind("Dockerfile", mime: "application/pdf"), .pdf)
        XCTAssertTrue(ArtifactKind.markdown.supportsSource)
        XCTAssertTrue(ArtifactKind.html.supportsSource)
        XCTAssertFalse(ArtifactKind.text.supportsSource)
        XCTAssertFalse(ArtifactKind.pdf.supportsSource)
    }

    func testTextDecodingRejectsBinaryAndPartialCharacters() {
        let text = "First line\nSecond line ⚡"
        XCTAssertEqual(ArtifactPreviewData.text(Data(text.utf8)), text)
        XCTAssertEqual(text.data(using: .utf16).flatMap(ArtifactPreviewData.text), text)
        XCTAssertNil(ArtifactPreviewData.text(Data([0x78, 0x00, 0x79])))
        XCTAssertNil(ArtifactPreviewData.text(Data([0xe2, 0x9a])))
    }

    func testRasterPreviewRejectsTruncatedBytes() throws {
        let pixels = try XCTUnwrap(CGContext(
            data: nil, width: 2, height: 2, bitsPerComponent: 8, bytesPerRow: 8,
            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue
        )?.makeImage())
        let data = NSMutableData()
        let destination = try XCTUnwrap(CGImageDestinationCreateWithData(
            data, UTType.png.identifier as CFString, 1, nil))
        CGImageDestinationAddImage(destination, pixels, nil)
        XCTAssertTrue(CGImageDestinationFinalize(destination))
        let png = data as Data
        XCTAssertNotNil(ArtifactPreviewData.image(png))
        XCTAssertNil(ArtifactPreviewData.image(Data(png.prefix(20))))
        XCTAssertNil(ArtifactPreviewData.image(Data("<html></html>".utf8)))
    }

    func testPDFNeedsBothFileMarkers() {
        XCTAssertTrue(ArtifactPreviewData.hasPDFMarkers(Data("%PDF-1.7\n0\n%%EOF\n".utf8)))
        XCTAssertFalse(ArtifactPreviewData.hasPDFMarkers(Data("%PDF-1.7\n".utf8)))
        XCTAssertFalse(ArtifactPreviewData.hasPDFMarkers(Data("%%EOF\n".utf8)))
    }

    func testHTMLPolicyPrecedesTheArtifact() throws {
        let input = #"<img src="data:image/png;base64,example" alt="Diagram">"#
        let document = ArtifactHTML.document("<!DOCTYPE HTML>" + input)
        XCTAssertTrue(document.hasPrefix("<!doctype html>"))
        XCTAssertEqual(document.lowercased().components(separatedBy: "<!doctype html>").count, 2)
        let policy = try XCTUnwrap(document.range(of: "default-src 'none'; img-src data:; style-src 'unsafe-inline'"))
        XCTAssertLessThan(policy.upperBound, try XCTUnwrap(document.range(of: input)).lowerBound)
    }
}
