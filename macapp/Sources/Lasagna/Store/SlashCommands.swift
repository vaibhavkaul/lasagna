import Foundation

/// A slash command the work's agent knows, as GET /works/{id}/commands
/// lists it.
struct SlashCommand: Codable, Hashable, Identifiable {
    var name: String
    var description: String?
    var source: String?
    var interactive: Bool?
    var insertText: String?

    var token: String { insertText.nonEmpty ?? "/\(name)" }
    var id: String { token }
    var opensTerminal: Bool { interactive ?? false }
}

/// The "/" menu's logic, apart from its view so it can be tested.
enum SlashMenu {
    struct Scope: Hashable {
        let agent: String
        let node: String?
        let folder: String?

        init(_ work: Work) {
            agent = work.agentID
            node = work.node
            folder = work.folder
        }
    }

    /// What the menu filters by: the text after a leading "/", while the
    /// command's name is still being typed. Nil when the menu shouldn't show.
    static func query(_ text: String) -> String? {
        guard text.hasPrefix("/") else { return nil }
        let rest = text.dropFirst()
        if rest.contains(where: \.isWhitespace) { return nil }
        return String(rest)
    }

    /// The commands matching a query, best first: names starting with it,
    /// then a plugin's commands whose own part does (kit:retro for "re"),
    /// then names containing it, then, from three letters, descriptions
    /// containing it. Each group is in name order, shorter names first.
    static func matches(_ query: String, in commands: [SlashCommand]) -> [SlashCommand] {
        let q = query.lowercased()
        if q.isEmpty { return commands.sorted { $0.name < $1.name } }
        func tier(_ c: SlashCommand) -> Int? {
            let name = c.name.lowercased()
            if name.hasPrefix(q) { return 0 }
            if let part = name.split(separator: ":").last, name.contains(":"), part.hasPrefix(q) { return 1 }
            if name.contains(q) { return 2 }
            if q.count >= 3, (c.description ?? "").lowercased().contains(q) { return 3 }
            return nil
        }
        return commands.compactMap { c in tier(c).map { (c, $0) } }
            .sorted { a, b in (a.1, a.0.name.count, a.0.name) < (b.1, b.0.name.count, b.0.name) }
            .map(\.0)
    }

    /// The text after choosing a command: its name and a space, ready for
    /// any arguments.
    static func complete(_ command: SlashCommand) -> String { "\(command.token) " }

    static func skills(for message: String, in commands: [SlashCommand]) -> [SlashCommand] {
        guard message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "/skills" else { return [] }
        return matches("", in: commands.filter { $0.insertText.nonEmpty != nil && !$0.opensTerminal })
    }

    static func isCommand(_ message: String) -> Bool {
        let text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.range(of: #"^[/\$][a-zA-Z][a-zA-Z0-9_:-]*(?:\s|$)"#, options: .regularExpression) != nil
    }

    static func isSlashCommand(_ message: String) -> Bool {
        message.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix("/") && isCommand(message)
    }

    /// Whether a message about to be sent runs a command that opens its own
    /// screen in Claude's terminal, so the app should show the terminal.
    static func opensTerminal(_ message: String, commands: [SlashCommand]) -> Bool {
        let t = message.trimmingCharacters(in: .whitespacesAndNewlines)
        let token = t.prefix { !$0.isWhitespace }
        let known = commands.isEmpty ? builtins : commands
        return known.first { $0.token == token }?.opensTerminal ?? false
    }

    /// Claude Code's own commands, for a daemon too old to list them. The
    /// daemon's list (internal/commands/builtins.go) is the one kept current.
    static let builtins: [SlashCommand] = [
        ("add-dir", "Add a working directory", false), ("agents", "Manage subagents", true),
        ("clear", "Clear the conversation and start fresh", false),
        ("compact", "Summarise the conversation to free up context", false),
        ("config", "Open settings", true), ("context", "Show what's using the context window", true),
        ("cost", "Show this session's cost and duration", true), ("doctor", "Check Claude Code's installation", true),
        ("export", "Export the conversation", true), ("help", "Show help and commands", true),
        ("hooks", "Manage hooks", true), ("ide", "Connect to an IDE", true),
        ("init", "Write a CLAUDE.md for this project", false), ("login", "Sign in to your Anthropic account", true),
        ("mcp", "Manage MCP servers", true), ("memory", "Edit Claude's memory files", true),
        ("model", "Choose the model", true), ("permissions", "View and edit permission rules", true),
        ("plugin", "Manage plugins", true), ("pr-comments", "Get a pull request's comments", false),
        ("resume", "Resume an earlier conversation", true), ("review", "Review a pull request", false),
        ("rewind", "Rewind the conversation or code", true),
        ("security-review", "Review the branch's changes for security issues", false),
        ("status", "Show version, model and account", true), ("theme", "Change the colour theme", true),
        ("todos", "Show the to-do list", true), ("usage", "Show plan usage and limits", true),
    ].map { SlashCommand(name: $0.0, description: $0.1, source: "built-in", interactive: $0.2) }
}
