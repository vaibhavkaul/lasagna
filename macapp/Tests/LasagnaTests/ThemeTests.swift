import AppKit
import SwiftUI
import XCTest
@testable import Lasagna

/// The daemon's GET /appearance, as written by internal/theme (regenerate
/// appearance.json when the themes change).
enum ThemeFixture {
    static let info: AppearanceInfo = {
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("appearance.json")
        return try! AppearanceInfo.decode(try! Data(contentsOf: url))
    }()

    /// Makes the app draw in a theme, as when the daemon says so.
    static func use(_ id: String, mode: String = "system") {
        ThemeStore.shared.apply(AppearanceInfo(mode: mode, theme: id, themes: info.themes), cache: false)
    }
}

final class ThemeTests: XCTestCase {
    func testDecodesAppearance() throws {
        let a = ThemeFixture.info
        XCTAssertEqual(a.mode, "system")
        XCTAssertEqual(a.themes?.map(\.name).first, "Lasagna")
        XCTAssertEqual(a.themes?.count, 14)
        let win95 = try XCTUnwrap(a.themes?.first { $0.id == "win95" })
        XCTAssertEqual(win95.bevel, true)
        XCTAssertEqual(win95.light.colors["title_bg"], "#000080")
        XCTAssertEqual(win95.dark.ansi?.count, 16)
        let nyc = try XCTUnwrap(a.themes?.first { $0.id == "nyc" })
        XCTAssertEqual(nyc.name, "NyC")
        XCTAssertEqual(nyc.light.colors["canvas"], "#fcfbf7")
        XCTAssertEqual(nyc.dark.colors["sel_bg"], "#ffdd14")
        XCTAssertEqual(nyc.dark.ansi?.count, 16)
    }

    @MainActor
    func testPaletteReadsTheTheme() throws {
        defer { ThemeFixture.use("lasagna") }
        ThemeFixture.use("msdos")
        XCTAssertEqual(ThemeStore.shared.palette.id, "msdos")
        XCTAssertTrue(ThemeStore.shared.traits.square)
        let canvas = NSColor(Palette.canvas)
        var dark: NSColor?, light: NSColor?
        NSAppearance(named: .darkAqua)!.performAsCurrentDrawingAppearance { dark = canvas.usingColorSpace(.sRGB) }
        NSAppearance(named: .aqua)!.performAsCurrentDrawingAppearance { light = canvas.usingColorSpace(.sRGB) }
        XCTAssertEqual(dark?.hexString, "0000aa")
        XCTAssertEqual(light?.hexString, "aaaaaa")
        XCTAssertEqual(Theme.r(12), 0)

        // Lasagna is the app's own palette, not the daemon's copy.
        ThemeFixture.use("lasagna")
        XCTAssertEqual(ThemeStore.shared.palette.id, "lasagna")
        XCTAssertEqual(Theme.r(12), 12)
    }
}

extension NSColor {
    var hexString: String {
        String(format: "%02x%02x%02x", Int((redComponent * 255).rounded()), Int((greenComponent * 255).rounded()),
               Int((blueComponent * 255).rounded()))
    }
}
