import Foundation

/// Pairing: a teammate, simulated from their review profile, watching a
/// work and chiming in. Mirrors internal/api/pairing.go.

enum PairKind {
    static let concern = "concern"
    static let question = "question"
    static let nice = "nice"
    static let answer = "answer"
}

enum Chattiness {
    static let quiet = "quiet"
    static let normal = "normal"
    static let chatty = "chatty"
    static let all = [quiet, normal, chatty]

    static func label(_ c: String) -> String { c.prefix(1).uppercased() + c.dropFirst() }

    static func help(_ c: String) -> String {
        switch c {
        case quiet: return "Only concerns they'd hold a PR for"
        case chatty: return "Everything, small points and good calls included"
        default: return "Concerns and questions, no small points"
        }
    }
}

/// Who asked a question.
enum AskVia {
    static let tab = "tab"
    static let composer = "composer"
    static let agent = "agent"
}

/// Who pairs on a work, on the work itself.
struct WorkPair: Codable, Hashable {
    var login: String
    var name: String?
    var avatar: Bool?
    var chattiness: String?

    var display: String {
        let n = (name ?? "").trimmingCharacters(in: .whitespaces)
        return n.isEmpty ? login : n
    }
    var firstName: String { display.split(separator: " ").first.map(String.init) ?? login }
}

/// A work's pair and the items its tab shows (GET /works/{id}/pair).
struct Pairing: Codable, Hashable {
    var work: String
    var login: String?
    var name: String?
    var avatar: Bool?
    var chattiness: String?
    var started: Int64?
    /// What the pair is reading now, while a chime-in runs.
    var watching: String?
    /// New concerns and questions go to the agent on their own, as one
    /// checklist at its next prompt.
    var autoSend: Bool?
    var items: [PairItem]?
    /// Why the work can't have a pair, when it can't.
    var why: String?

    var isOn: Bool { !(login ?? "").isEmpty }
}

/// One thing in a pair's thread: a chime-in, or a question and its answer.
struct PairItem: Codable, Hashable, Identifiable {
    var id: String
    var work: String
    var login: String
    var name: String?
    var kind: String
    var at: Int64
    var say: String?
    var file: String?
    var line: Int?
    var from: String?
    var fromText: String?
    var important: Bool?
    var nit: Bool?
    var trigger: String?
    var question: String?
    var via: String?
    var state: String?
    var error: String?
    var why: String?
    var whyState: String?
    var evidence: [String]?
    var sent: Bool?
    var ignored: Bool?
    /// How sending it to the agent went.
    var delivery: DeliveryStatus?
    /// Auto-send sends it at the agent's next prompt.
    var queued: Bool?

    var display: String {
        let n = (name ?? "").trimmingCharacters(in: .whitespaces)
        return n.isEmpty ? login : n
    }
    var firstName: String { display.split(separator: " ").first.map(String.init) ?? login }
    var isAnswer: Bool { kind == PairKind.answer }
    var isThinking: Bool { state == "thinking" }
    var isFailed: Bool { state == "failed" }
    var whyThinking: Bool { whyState == "thinking" }
    var isSent: Bool { sent ?? false }
    var date: Date { Date(timeIntervalSince1970: TimeInterval(at)) }

    /// "sender.go:88", the file's last part and the line.
    var place: String? {
        guard let f = file, !f.isEmpty else { return nil }
        let name = (f as NSString).lastPathComponent
        if let l = line, l > 0 { return "\(name):\(l)" }
        return name
    }

    /// The label over a chime-in: CONCERN, QUESTION, NICE.
    var label: String {
        switch kind {
        case PairKind.answer where via == AskVia.agent: return "ANSWERED THE AGENT"
        case PairKind.answer: return "ANSWER"
        default: return kind.uppercased()
        }
    }
}

struct StartPair: Codable {
    var login: String
    var chattiness: String?
}

struct PatchPair: Codable {
    var autoSend: Bool?
}

struct AskPair: Codable {
    var login: String?
    var question: String
    var via: String?
}

/// The right panel's tabs.
enum RightTab: String {
    case details, pair
}

/// The right panel's tab logic, apart from its views so it can be tested.
enum PairPanel {
    /// The tabs: none (no tab bar, just the details) while no one pairs.
    static func tabs(_ pair: WorkPair?) -> [RightTab] { pair == nil ? [] : [.details, .pair] }

    /// The tab shown: the one chosen, while there is a pair to show.
    static func shown(_ chosen: RightTab?, pair: WorkPair?) -> RightTab {
        pair == nil ? .details : (chosen ?? .details)
    }

    /// What counts toward the badge: the pair speaking up, or answering
    /// the agent, since the user last looked. The user's own questions
    /// (from the tab or the composer) don't.
    static func unread(_ items: [PairItem], seen: Int64) -> Int {
        items.filter { it in
            it.at > seen && it.via != AskVia.tab && it.via != AskVia.composer && !it.isThinking
        }.count
    }

    /// What Send all sends: the concerns and questions not sent, put away
    /// or queued for auto-send yet. Nice items go one by one. Mirrors
    /// api.PairSendable.
    static func sendable(_ items: [PairItem]) -> [PairItem] {
        items.filter { it in
            (it.kind == PairKind.concern || it.kind == PairKind.question) && !(it.say ?? "").isEmpty
                && !it.isSent && it.ignored != true && it.delivery == nil && it.queued != true
        }
    }

    /// The newest item's time: looking at the tab sees up to here.
    static func newest(_ items: [PairItem]) -> Int64 { items.map(\.at).max() ?? 0 }
}

/// @mentions in the main composer, apart from the views.
enum PairMention {
    /// What the mention list filters by: the name being typed after a
    /// leading "@", until a space. Nil when the list shouldn't show.
    static func query(_ text: String) -> String? {
        guard text.hasPrefix("@") else { return nil }
        let rest = text.dropFirst()
        if rest.contains(where: { $0 == " " || $0 == "\n" }) { return nil }
        return String(rest)
    }

    /// The teammates the list offers: the pair first, then everyone else
    /// with a profile, whose first name or login starts with the query.
    static func candidates(_ query: String, pair: String?, teammates: [Teammate]) -> [Teammate] {
        let q = query.lowercased()
        let people = teammates.filter(\.hasProfile).filter {
            q.isEmpty || $0.firstName.lowercased().hasPrefix(q) || $0.login.lowercased().hasPrefix(q)
                || $0.display.lowercased().hasPrefix(q)
        }
        let isPair = { (t: Teammate) in t.login.caseInsensitiveCompare(pair ?? "") == .orderedSame }
        return people.filter(isPair) + people.filter { !isPair($0) }
    }

    /// The text after picking someone: their first name, ready for the
    /// question.
    static func complete(_ t: Teammate) -> String { "@\(t.firstName) " }

    /// Where a message goes: to a teammate (login, question) when it
    /// starts with @ and their first name or login, else nil (the agent).
    /// The pair wins a first name two people share.
    static func route(_ text: String, pair: String?, teammates: [Teammate]) -> (login: String, question: String)? {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.hasPrefix("@") else { return nil }
        let name = String(t.dropFirst().prefix { !$0.isWhitespace })
        guard !name.isEmpty else { return nil }
        let matches = teammates.filter(\.hasProfile).filter {
            $0.firstName.caseInsensitiveCompare(name) == .orderedSame || $0.login.caseInsensitiveCompare(name) == .orderedSame
        }
        guard let who = matches.first(where: { $0.login.caseInsensitiveCompare(pair ?? "") == .orderedSame }) ?? matches.first
        else { return nil }
        let question = t.dropFirst(name.count + 1).trimmingCharacters(in: .whitespacesAndNewlines)
        return (who.login, question)
    }
}

extension DaemonClient {
    func pairing(_ id: String) async throws -> Pairing { try await get(work(id) + "/pair") }
    func startPair(_ id: String, _ req: StartPair) async throws -> Pairing { try await call("POST", work(id) + "/pair", req) }
    func endPair(_ id: String) async throws -> Pairing {
        try JSON.decoder.decode(Pairing.self, from: try await send(request("DELETE", work(id) + "/pair")))
    }
    func patchPair(_ id: String, _ req: PatchPair) async throws -> Pairing { try await call("PATCH", work(id) + "/pair", req) }
    func sendAllPair(_ id: String) async throws -> Pairing {
        try await call("POST", work(id) + "/pair/send-all", [String: String]())
    }
    func askPair(_ id: String, _ req: AskPair) async throws -> PairItem { try await call("POST", work(id) + "/pair/ask", req) }
    func pairItem(_ id: String, _ iid: String, _ action: String) async throws -> PairItem {
        try await call("POST", work(id) + "/pair/items/" + Self.escape(iid) + "/" + action, [String: String]())
    }
}
