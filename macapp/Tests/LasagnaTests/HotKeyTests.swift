import Carbon.HIToolbox
import XCTest
@testable import Lasagna

/// Two hotkeys: a press runs only its own action. Carbon calls every
/// installed hotkey handler on any press, so each must check whose it is.
final class HotKeyTests: XCTestCase {
    func testEachHotKeyRunsOnlyItsOwnAction() throws {
        var fired: [String] = []
        let a = HotKey { fired.append("a") }
        let b = HotKey { fired.append("b") }
        // Unlikely combos, so a real app's shortcut isn't taken.
        let all = UInt32(cmdKey | optionKey | controlKey | shiftKey)
        guard a.register(.init(keyCode: UInt32(kVK_F17), modifiers: all)),
              b.register(.init(keyCode: UInt32(kVK_F18), modifiers: all)) else {
            throw XCTSkip("the system didn't register hotkeys here")
        }
        XCTAssertTrue(HotKey.fire(b.id))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertEqual(fired, ["b"])
        b.unregister()
        XCTAssertFalse(HotKey.fire(b.id), "an unregistered hotkey still fires")
        a.unregister()
    }
}
