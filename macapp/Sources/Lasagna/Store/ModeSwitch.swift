import Foundation

/// Claude Code's permission modes as the app shows them, and stepping
/// between them with Shift+Tab.
enum ModeSwitch {
    /// The most presses a change makes before giving up: one more than
    /// the modes there are.
    static let maxPresses = 6

    /// The modes the menu offers, in Shift+Tab's order.
    static let offered = [PermissionMode.normal, PermissionMode.acceptEdits, PermissionMode.plan, PermissionMode.auto]

    static func label(_ mode: String?) -> String {
        switch mode {
        case PermissionMode.normal: return "Default"
        case PermissionMode.acceptEdits: return "Accept edits"
        case PermissionMode.plan: return "Plan"
        case PermissionMode.auto: return "Auto"
        case PermissionMode.bypass: return "Bypass"
        default: return "Mode"
        }
    }

    static func symbol(_ mode: String?) -> String {
        switch mode {
        case PermissionMode.acceptEdits: return "chevron.right.2"
        case PermissionMode.plan: return "pause"
        case PermissionMode.auto, PermissionMode.bypass: return "bolt"
        default: return "hand.raised"
        }
    }

    /// Reads the mode until it moves off `from`, for up to about a second:
    /// the screen takes a moment to redraw after a key.
    static func settle(from: String, poll: UInt64 = 150_000_000, tries: Int = 8,
                       read: () async throws -> String) async throws -> String {
        var now = from
        for _ in 0..<tries {
            try await Task.sleep(nanoseconds: poll)
            now = try await read()
            if now != from && !now.isEmpty { return now }
        }
        return now
    }
}

/// A model the model chip offers: what `/model` is sent, and its label.
struct ModelChoice: Hashable, Identifiable {
    var id: String
    var label: String
}

/// Claude models as the app shows them, and the aliases /model takes.
enum ModelName {
    static let aliases: [(alias: String, label: String)] = [
        ("fable", "Fable"), ("opus", "Opus"), ("sonnet", "Sonnet"), ("haiku", "Haiku"), ("default", "Default"),
    ]

    /// What the model chip offers: Claude Code's aliases, then the models
    /// the user's Claude settings name, then the model the agent is on
    /// now, each once. A model id reads by its short name ("Opus 5.5").
    static func choices(current: String?, settings: ClaudeModels) -> [ModelChoice] {
        var out = aliases.map { ModelChoice(id: $0.alias, label: $0.label) }
        var seen = Set(out.map(\.id))
        func add(_ id: String?) {
            guard let id = id?.trimmingCharacters(in: .whitespaces), !id.isEmpty, !seen.contains(id) else { return }
            seen.insert(id)
            out.append(ModelChoice(id: id, label: aliases.first { $0.alias == id }?.label ?? short(id)))
        }
        add(settings.model)
        settings.available.forEach { add($0) }
        add(current)
        return out
    }

    /// Whether choice is the model the agent is on.
    static func isCurrent(_ choice: ModelChoice, current: String?) -> Bool {
        guard let current, !current.isEmpty else { return false }
        if choice.id == current { return true }
        return aliases.contains { $0.alias == choice.id } && short(current).lowercased().hasPrefix(choice.id)
    }

    /// "claude-opus-5-5" reads "Opus 5.5"; a date at its end is dropped.
    static func short(_ model: String?) -> String {
        guard var m = model, !m.isEmpty else { return "Model" }
        if let r = m.range(of: "[") { m = String(m[..<r.lowerBound]) }
        var parts = m.split(separator: "-").map(String.init)
        if parts.first == "claude" { parts.removeFirst() }
        if let last = parts.last, last.count == 8, Int(last) != nil { parts.removeLast() }
        guard let family = parts.first else { return model ?? "Model" }
        let version = parts.dropFirst().filter { Int($0) != nil }.joined(separator: ".")
        return family.prefix(1).uppercased() + family.dropFirst() + (version.isEmpty ? "" : " " + version)
    }
}

/// The models the user's Claude settings name: its `model` and any
/// available-models list (`availableModels`), read from
/// ~/.claude/settings.json and never written.
struct ClaudeModels: Equatable {
    var model: String?
    var available: [String] = []

    static func read(_ url: URL = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent(".claude/settings.json")) -> ClaudeModels {
        guard let data = try? Data(contentsOf: url) else { return ClaudeModels() }
        return parse(data)
    }

    static func parse(_ data: Data) -> ClaudeModels {
        guard let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return ClaudeModels() }
        let available = (obj["availableModels"] as? [Any])?.compactMap { $0 as? String } ?? []
        return ClaudeModels(model: obj["model"] as? String, available: available)
    }
}
