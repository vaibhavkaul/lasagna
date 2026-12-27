import Foundation

struct AgentList: Decodable, Equatable {
    var defaultAgent: String
    var agents: [AgentChoice]

    enum CodingKeys: String, CodingKey {
        case defaultAgent = "default"
        case agents
    }

    var installed: [AgentChoice] { agents.filter(\.installed) }

    func choice(_ id: String) -> AgentChoice? { agents.first { $0.id == id } }
}

struct AgentChoice: Decodable, Equatable, Identifiable {
    var id: String
    var name: String
    var installed: Bool
    var version: String?
    var signIn: String
    var chat: Bool

    var isExperimental: Bool { id == "agy" }

    var settingsName: String {
        guard isExperimental, name.lowercased().hasSuffix(" (experimental)") else { return name }
        return String(name.dropLast(" (experimental)".count))
    }

    var pickerName: String {
        Self.pickerName(for: id, fallback: settingsName)
    }

    static func pickerName(for id: String, fallback: String? = nil) -> String {
        let name = fallback ?? name(for: id)
        return id == "agy" ? "\(name) (experimental, Terminal only)" : name
    }

    var shortName: String { Self.shortName(for: id, fallback: name) }

    static func shortName(for id: String, fallback: String? = nil) -> String {
        switch id {
        case "claude": return "Claude"
        case "agy": return "AGY"
        default: return fallback ?? name(for: id)
        }
    }

    var status: String {
        guard installed else { return "Not installed" }
        switch signIn {
        case "signed_in": return "Signed in"
        case "signed_out": return "Signed out"
        default: return "Sign-in unknown"
        }
    }

    func guidance(on machine: String) -> String? {
        if !installed { return "Install \(name) on \(machine), then refresh." }
        if signIn == "signed_out" { return "Run \(id) in a terminal on \(machine) to sign in, then refresh." }
        return nil
    }

    static func name(for id: String) -> String {
        switch id {
        case "claude": return "Claude Code"
        case "codex": return "Codex"
        case "muse": return "Muse"
        case "agy": return "Antigravity"
        default: return id
        }
    }
}
