import XCTest
@testable import Lasagna

final class SlashMenuTests: XCTestCase {
    let list = [
        SlashCommand(name: "review", description: "Review a pull request", source: "built-in"),
        SlashCommand(name: "resume", description: "Resume an earlier conversation", source: "built-in", interactive: true),
        SlashCommand(name: "pr-comments", description: "Get a pull request's comments", source: "built-in"),
        SlashCommand(name: "kit:release", description: "Cut a release", source: "kit"),
        SlashCommand(name: "model", description: "Choose the model", source: "built-in", interactive: true),
    ]

    // The menu shows while a command's name is typed; names starting with
    // the text come first, then a plugin command's own part, then (from
    // three letters) descriptions.
    func testQueryAndRanking() {
        XCTAssertEqual(SlashMenu.query("/re"), "re")
        XCTAssertNil(SlashMenu.query("/review 815"))
        XCTAssertNil(SlashMenu.query("fix it"))
        XCTAssertEqual(SlashMenu.matches("re", in: list).map(\.name), ["resume", "review", "kit:release"])
        XCTAssertEqual(SlashMenu.matches("pull", in: list).map(\.name), ["review", "pr-comments"])
        XCTAssertEqual(SlashMenu.complete(list[0]), "/review ")
    }

    // A command with a screen of its own sends the app to the terminal.
    func testOpensTerminal() {
        XCTAssertTrue(SlashMenu.opensTerminal("/model", commands: list))
        XCTAssertTrue(SlashMenu.opensTerminal(" /resume ", commands: list))
        XCTAssertFalse(SlashMenu.opensTerminal("/review 815", commands: list))
        XCTAssertFalse(SlashMenu.opensTerminal("what does /model do?", commands: list))
        XCTAssertTrue(SlashMenu.opensTerminal("/mcp", commands: []))
    }

    func testNativeCommandSyntaxSeparatesCommandsFromPaths() {
        XCTAssertTrue(SlashMenu.isCommand(" /model "))
        XCTAssertTrue(SlashMenu.isCommand("/Plugin:do_this\targument"))
        XCTAssertFalse(SlashMenu.isCommand("/Users/me/project"))
        XCTAssertFalse(SlashMenu.isCommand("/.config"))
        XCTAssertFalse(SlashMenu.isCommand("run /model"))
    }

    func testDiscoveredSkillInsertsItsNativeToken() throws {
        let command = try JSON.decoder.decode(SlashCommand.self, from: Data(
            #"{"name":"release-review","source":"skill","insert_text":"$release-review"}"#.utf8
        ))
        XCTAssertEqual(SlashMenu.matches("release", in: [command]).first, command)
        XCTAssertEqual(SlashMenu.complete(command), "$release-review ")
        XCTAssertTrue(SlashMenu.isCommand("$release-review arguments"))
        XCTAssertFalse(SlashMenu.isCommand("Budget $10"))
        XCTAssertEqual(SlashMenu.skills(for: " /skills ", in: list + [command]), [command])
        XCTAssertTrue(SlashMenu.skills(for: "/skills extra", in: [command]).isEmpty)
        XCTAssertTrue(SlashMenu.skills(for: "/skills", in: list).isEmpty)
    }
}
