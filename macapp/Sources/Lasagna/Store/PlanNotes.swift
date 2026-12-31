import Foundation

/// How the Plan page is laid out.
enum PlanShow: String, CaseIterable, Identifiable {
    case diagram, both, details

    var id: String { rawValue }
    var title: String {
        switch self {
        case .diagram: "Diagram"
        case .both: "Side by side"
        case .details: "Details"
        }
    }

    /// The least width the diagram and the details fit in beside each other.
    static let room: CGFloat = 860

    /// What there's room for. The chat covers the details, so the diagram
    /// stays beside it.
    func fits(_ width: CGFloat, chat: Bool) -> PlanShow {
        if width < Self.room { return self == .details ? .details : .diagram }
        return self == .details && chat ? .both : self
    }
}

/// The written half of a plan.
enum PlanSection: String, CaseIterable, Identifiable {
    case summary, phases, decisions, history

    var id: String { rawValue }
    var title: String { rawValue.capitalized }
}

/// A phase as the Plan page lists it. Its key is "" for the steps in no
/// phase, and for a plan that has none.
struct PlanLane: Identifiable {
    var phase: Phase
    /// Which phase it is, from 0; -1 for none.
    var number: Int
    var steps: [Subtask]
    var id: String { phase.key }
}

extension Project {
    var lanes: [PlanLane] {
        let phases = phases ?? [], all = subtasks ?? []
        if phases.isEmpty { return [PlanLane(phase: Phase(key: "", title: "The whole project"), number: -1, steps: all)] }
        let by = Dictionary(grouping: all, by: lane)
        var out = phases.enumerated().map { PlanLane(phase: $1, number: $0, steps: by[$1.key] ?? []) }
        if let loose = by[""] { out.append(PlanLane(phase: Phase(key: "", title: "In no phase"), number: -1, steps: loose)) }
        return out
    }

    /// The key of the lane a step is in.
    func lane(of t: Subtask) -> String { phases?.contains { $0.key == t.phase } == true ? t.phase! : "" }
}

/// Where the steps go when the diagram runs top to bottom: a lane per
/// phase, its steps left to right in the order they can start and on to
/// another row when they don't fit.
struct LanePlan {
    struct Lane: Identifiable {
        var lane: PlanLane
        var frame: CGRect
        var id: String { lane.id }
    }

    struct Line: Identifiable {
        var from: String
        var to: String
        var points: [CGPoint]
        /// The phases' own order says it already, or it's a long way: shown
        /// while you're on one of its ends, or every line would cross.
        var quiet = false
        var id: String { from + ">" + to }
    }

    static let left: CGFloat = 40, right: CGFloat = 16, head: CGFloat = 34
    static let gap: CGFloat = 12, foot: CGFloat = 18, between: CGFloat = 11
    static let least: CGFloat = 150, most: CGFloat = 232

    /// Taller when a step has no short name, for two lines of its title.
    let box: CGFloat
    var lanes: [Lane] = []
    var place: [String: CGRect] = [:]
    var lines: [Line] = []
    var height: CGFloat = 0

    init(_ all: [PlanLane], width: CGFloat) {
        let steps = all.flatMap(\.steps)
        let box: CGFloat = steps.allSatisfy { $0.short.nonEmpty != nil } ? 62 : 78
        self.box = box
        let order = Self.order(steps)
        let space = width - Self.left - Self.right
        let fit = max(1, Int((space + Self.gap) / (Self.least + Self.gap)))
        var row: [String: Int] = [:], rows = 0, laneOf: [String: Int] = [:], first = Set<String>()
        for (n, l) in all.enumerated() {
            let mine = l.steps.enumerated().sorted { (order[$0.element.key]?.depth ?? 0, $0.offset) < (order[$1.element.key]?.depth ?? 0, $1.offset) }.map(\.element)
            let across = min(fit, max(mine.count, 1))
            let wide = min(Self.most, ((space - Self.gap * CGFloat(across - 1)) / CGFloat(across)).rounded(.down))
            let deep = max(1, (mine.count + across - 1) / across)
            for (i, t) in mine.enumerated() {
                place[t.key] = CGRect(x: Self.left + CGFloat(i % across) * (wide + Self.gap),
                                      y: height + Self.head + CGFloat(i / across) * (box + Self.foot), width: wide, height: box)
                row[t.key] = rows + i / across
                laneOf[t.key] = n
                if i == 0 { first.insert(t.key) }
            }
            let high = mine.isEmpty ? Self.head + 4 : Self.head + CGFloat(deep) * (box + Self.foot)
            lanes.append(Lane(lane: l, frame: CGRect(x: 0, y: height, width: width, height: high)))
            height += high + Self.between
            rows += deep
        }
        height = max(0, height - Self.between)
        for t in steps {
            let wants = (t.dependsOn ?? []).filter { place[$0] != nil }
            // One it waits for anyway, through another, says nothing new.
            for d in Set(wants).sorted() where !wants.contains(where: { $0 != d && order[$0]?.before.contains(d) == true }) {
                guard let a = place[d], let b = place[t.key], let from = row[d], let to = row[t.key] else { continue }
                let apart = laneOf[t.key]! - laneOf[d]!
                lines.append(Line(from: d, to: t.key, points: Self.path(a, b, rows: to - from, inside: apart == 0, edge: width - 7),
                                  quiet: apart != 0 && (apart != 1 || first.contains(t.key))))
            }
        }
    }

    /// Straight across to the next box or down to the next row of its lane.
    /// Else along the lanes' edges, clear of the boxes and names between.
    private static func path(_ a: CGRect, _ b: CGRect, rows: Int, inside: Bool, edge: CGFloat) -> [CGPoint] {
        if rows == 0, abs(b.minX - a.maxX - gap) < 1 { return [CGPoint(x: a.maxX, y: a.midY), CGPoint(x: b.minX, y: b.midY)] }
        let out = CGPoint(x: a.maxX - 26, y: a.maxY), into = CGPoint(x: b.minX + 26, y: b.minY)
        let low = a.maxY + foot / 2, high = b.minY - 5
        if rows == 1, inside { return [out, CGPoint(x: out.x, y: low), CGPoint(x: into.x, y: low), into] }
        if b.minX == left { return [out, CGPoint(x: out.x, y: low), CGPoint(x: 30, y: low), CGPoint(x: 30, y: b.midY), CGPoint(x: left, y: b.midY)] }
        return [out, CGPoint(x: out.x, y: low), CGPoint(x: edge, y: low), CGPoint(x: edge, y: high), CGPoint(x: into.x, y: high), into]
    }

    /// How deep in the plan each step is, and all that comes before it.
    private static func order(_ steps: [Subtask]) -> [String: (depth: Int, before: Set<String>)] {
        let by = Dictionary(steps.map { ($0.key, $0.dependsOn ?? []) }) { a, _ in a }
        var out: [String: (depth: Int, before: Set<String>)] = [:]
        // The path guards against a cycle.
        func visit(_ k: String, _ path: Set<String>) -> (depth: Int, before: Set<String>) {
            if let done = out[k] { return done }
            var mine = (depth: 0, before: Set<String>())
            for d in by[k] ?? [] where by[d] != nil && !path.contains(d) {
                let up = visit(d, path.union([k]))
                mine.depth = max(mine.depth, up.depth + 1)
                mine.before.formUnion(up.before.union([d]))
            }
            out[k] = mine
            return mine
        }
        for t in steps { _ = visit(t.key, []) }
        return out
    }
}

/// What a plan's own words say, for one whose lead gave no short version.
struct PlanWords: Equatable {
    var summary: String?
    var out: String?

    init(_ plan: String) {
        summary = Self.part(plan, ["goal", "summary", "what it is", "overview"]).map { Self.short($0) }
            ?? plan.components(separatedBy: "\n\n").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .first { !$0.isEmpty && !$0.hasPrefix("#") && !$0.hasPrefix("-") && !$0.hasPrefix("|") && !$0.hasPrefix("```") }.map { Self.short($0) }
        out = Self.part(plan, ["out of scope", "not in scope", "non-goals"])
    }

    /// The text under a heading, or after its name in bold: up to the next
    /// heading, or the end of its paragraph.
    private static func part(_ plan: String, _ names: [String]) -> String? {
        let lines = plan.components(separatedBy: "\n")
        for (i, line) in lines.enumerated() {
            let head = line.hasPrefix("#")
            let bare = line.trimmingCharacters(in: CharacterSet(charactersIn: "#* \t"))
            guard head || line.hasPrefix("**"), let name = names.first(where: { bare.lowercased().hasPrefix($0) }) else { continue }
            let rest = String(bare.dropFirst(name.count)).trimmingCharacters(in: CharacterSet(charactersIn: ":* "))
            var found = rest.isEmpty ? [] : [rest]
            for next in lines[(i + 1)...] {
                if next.hasPrefix("#") || next.hasPrefix("**") { break }
                if !head, next.trimmingCharacters(in: .whitespaces).isEmpty, !found.isEmpty { break }
                found.append(next)
            }
            let text = found.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            if !text.isEmpty { return text }
        }
        return nil
    }

    /// A step's title for its box: without what it's filed under, up to
    /// where its first thought ends. The rest is in the details.
    static func name(_ title: String) -> String {
        guard title.count > 24 else { return title }
        var out = title
        if let r = out.range(of: ": "), out[r.upperBound...].count > 12 { out = String(out[r.upperBound...]) }
        let from = out.index(out.startIndex, offsetBy: 12, limitedBy: out.endIndex) ?? out.endIndex
        let ends = [", ", " (", ": ", "; ", ". ", " and ", " with ", " so ", " that "].compactMap { out.range(of: $0, range: from..<out.endIndex)?.lowerBound }
        if let end = ends.min() { out = String(out[..<end]) }
        return capital(out)
    }

    /// Its first paragraph, as many whole sentences of it as are read at a
    /// glance.
    static func short(_ text: String, most: Int = 320) -> String {
        let lines = text.components(separatedBy: "\n\n")[0].components(separatedBy: "\n")
        // A list reads badly in a line, and so does what leads up to it.
        let list = lines.firstIndex { $0.range(of: #"^\s*([-*]|\d+[.)]) "#, options: .regularExpression) != nil }
        var first = lines[..<(list ?? lines.count)].joined(separator: " ").trimmingCharacters(in: .whitespaces)
        if first.isEmpty { first = lines.joined(separator: " ") }
        if list != nil || first.hasSuffix(":"), !first.hasSuffix("."), let end = first.range(of: ". ", options: .backwards) { first = first[..<end.lowerBound] + "." }
        var out = ""
        first.enumerateSubstrings(in: first.startIndex..., options: .bySentences) { s, _, _, stop in
            guard let s else { return }
            if !out.isEmpty, out.count + s.count > most { stop = true } else { out += s }
        }
        return capital(out.isEmpty ? first : out.trimmingCharacters(in: .whitespaces))
    }

    static func capital(_ s: String) -> String { s.prefix(1).uppercased() + s.dropFirst() }
}

/// A change to the plan, in a line.
struct PlanChangeLine: Equatable {
    var title: String
    var phases: [String]

    /// Without a title of its own it's made from what changed, which names
    /// every step in full.
    init(_ c: PlanChange, in p: Project) {
        let all = (p.subtasks ?? []) + (p.retired ?? [])
        let by = Dictionary(all.map { ($0.key, $0) }) { a, _ in a }
        var added: [String] = [], changed: [String] = [], off: [String] = [], back: [String] = [], other: [String] = []
        var phasesToo = false, keys: [String] = []
        for part in Self.parts(c.what) {
            func key(_ verb: String) -> String { String(part.dropFirst(verb.count).prefix { $0 != ":" }) }
            func list(_ verb: String) -> [String] { part.dropFirst(verb.count).components(separatedBy: ", ").filter { !$0.hasPrefix("replaced by ") } }
            if part == "Changed the phases" { phasesToo = true }
            else if part.hasPrefix("Added ") { added.append(key("Added ")) }
            else if part.hasPrefix("Changed ") { changed.append(key("Changed ")) }
            else if part.hasPrefix("Took off ") { off += list("Took off ") }
            else if part.hasPrefix("Put back ") { back += list("Put back ") }
            else if part.hasPrefix("Puts ") { other.append(part) }
            else { other.append(part) }
        }
        keys = added + changed + off + back
        func named(_ verb: String, _ ks: [String]) -> String? {
            guard let k = ks.first else { return nil }
            if ks.count > 1 { return "\(verb) \(ks.count) steps" }
            // A key we don't know is better said as it was.
            return verb + " " + (by[k].map { "\u{201C}" + ($0.short.nonEmpty ?? PlanWords.name(TaskName($0.title, key: k).text)) + "\u{201D}" } ?? k)
        }
        let steps = phasesToo ? (changed.isEmpty ? "Changed the phases" : "Changed the phases and \(changed.count) step\(changed.count == 1 ? "" : "s")") : named("Changed", changed)
        let said = [named("Added", added), steps, named("Took off", off), named("Put back", back)].compactMap { $0 } + other
        title = c.title.nonEmpty ?? said.enumerated().map { $0 == 0 ? $1 : $1.prefix(1).lowercased() + $1.dropFirst() }.joined(separator: ", ")
        let order = (p.phases ?? []).map(\.key)
        let touched = Set(c.phases ?? keys.compactMap { by[$0]?.phase })
        phases = order.filter(touched.contains)
    }

    /// The changes made at once, one after the other in a line.
    private static func parts(_ what: String) -> [String] {
        let marked = what.replacingOccurrences(of: #"\. (?=(Added|Changed|Took off|Put back|Puts) )"#, with: "\u{0}", options: .regularExpression)
        return marked.components(separatedBy: "\u{0}")
    }
}

/// A decision, with what was passed over apart from why.
struct PlanChoice: Identifiable, Equatable {
    var id: String
    var decision: String
    var why: String?
    var over: String?

    init(_ d: TaskDecision, id: String) {
        (self.id, decision, why, over) = (id, d.decision, d.why.nonEmpty, d.over.nonEmpty)
        // Before there was a place for it, agents ended the reason with it.
        guard over == nil, let why, let r = why.range(of: Self.said, options: .regularExpression) else { return }
        let rest = why[r.upperBound...]
        let end = rest.range(of: ". ")?.lowerBound ?? rest.endIndex
        let what = rest[..<end].trimmingCharacters(in: CharacterSet(charactersIn: " .:"))
        guard !what.isEmpty else { return }
        over = what.prefix(1).uppercased() + what.dropFirst()
        var kept = why[..<r.lowerBound].trimmingCharacters(in: CharacterSet(charactersIn: " ;,.:"))
        if !kept.isEmpty { kept += "." }
        let after = end == rest.endIndex ? "" : String(rest[rest.index(end, offsetBy: 2)...])
        self.why = Optional([kept, after].filter { !$0.isEmpty }.joined(separator: " ")).nonEmpty
    }

    private static let said = #"(?i)(?<=^|[.;] )(the )?(option passed over|other option|alternative|option)( was|:|,)? |(?<=^|[.;] )(i )?passed over:? "#
}

/// The decisions of a phase, and of the plan as a whole ("" for its key
/// when it has phases).
struct PlanChoices: Identifiable {
    var lane: PlanLane?
    var choices: [PlanChoice]
    var id: String { lane?.id ?? "all" }
}

/// What a page works out from the plan's words, kept so that nothing is
/// read twice.
@MainActor enum PlanNotes {
    private static var words: [String: PlanWords] = [:]
    /// Which steps there are, and in which phase, goes into a line too.
    private struct At: Hashable { var project: String, rev: Int64?, change: PlanChange }
    private static var lines: [At: PlanChangeLine] = [:]
    private static var choices: [TaskDecision: PlanChoice] = [:]

    static func words(_ plan: String) -> PlanWords { keep(&words, plan) { PlanWords(plan) } }
    static func choice(_ d: TaskDecision, id: String) -> PlanChoice {
        var c = keep(&choices, d) { PlanChoice(d, id: id) }
        c.id = id
        return c
    }
    static func line(_ c: PlanChange, in p: Project) -> PlanChangeLine { keep(&lines, At(project: p.id, rev: p.rev, change: c)) { PlanChangeLine(c, in: p) } }

    private static func keep<K: Hashable, V>(_ kept: inout [K: V], _ k: K, _ make: () -> V) -> V {
        if let v = kept[k] { return v }
        if kept.count > 1000 { kept.removeAll(keepingCapacity: true) }
        let v = make()
        kept[k] = v
        return v
    }
}

/// One thing in a project that needs you, and where it's answered.
struct PlanNeed: Identifiable, Equatable {
    enum Where: Equatable { case step(String), lead, verify }
    var id: String
    /// Its phase, from 0; -1 for none.
    var number = -1
    var text: String
    /// Nothing waits for it.
    var later = false
    var at: Where
}

extension AppStore {
    /// Shows a phase or step of the plan, over the chat.
    func pickPlan(_ pick: PlanPick) {
        planPick = pick
        planSection = .phases
        planShut = false
        planOver = true
    }

    func closePlanPick() {
        planPick = nil
        planOver = false
    }

    /// The phase that's open in the plan's details: the one picked, else the
    /// one you're at.
    func planOpen(_ p: Project) -> String {
        switch planPick {
        case .phase(let k)?: k
        case .step(let k)?: p.subtasks?.first { $0.key == k }.map(p.lane) ?? ""
        case nil: phaseAt(p)?.key ?? p.phases?.last?.key ?? ""
        }
    }

    /// Opens the lead's chat with a message started for you to finish. What
    /// you had written there stays above it.
    func startChat(_ project: String, _ text: String) {
        let kept = drafts.text(project)
        let all = kept.isEmpty ? text : kept.hasSuffix(text) ? kept : kept + "\n\n" + text
        drafts.set(project, all)
        slot(project).composerFill = all
        planOver = false
        UserDefaults.standard.set(true, forKey: "roomChat")
    }

    /// What needs you in a project, by the same rules as its badge.
    func planNeeds(_ room: ShopRoom, _ p: Project) -> [PlanNeed] {
        var out: [PlanNeed] = []
        let numbers = Dictionary((p.phases ?? []).enumerated().map { ($1.key, $0) }) { a, _ in a }
        let waits = planWaits(room.id)
        if waits { out.append(PlanNeed(id: "plan", text: "The plan waits for your answer", at: .lead)) }
        for w in room.works where stopped(w) != nil && !(waits && w.id == room.id) {
            let step = place(w)?.step
            let why = stages.of(w.id)?.reason.nonEmpty ?? stopped(w)!
            out.append(PlanNeed(id: w.id, number: numbers[step?.phase ?? ""] ?? -1, text: (w.agentName.nonEmpty.map { $0 + ": " } ?? "") + why,
                                at: w.id == room.id ? .lead : step.map { .step($0.key) } ?? .verify))
        }
        if let next = pulse(room).next {
            out.append(PlanNeed(id: "next", number: phaseIndex(p) ?? -1, text: next + ", whenever you want", later: true, at: .verify))
        }
        return out
    }

    func openNeed(_ n: PlanNeed, in room: ShopRoom) {
        switch n.at {
        case .step(let k): pickPlan(.step(k))
        case .lead: planOver = false; UserDefaults.standard.set(true, forKey: "roomChat")
        case .verify: showPage(.verify, of: room.id)
        }
    }

    /// The plan's decisions by phase: the lead's for it, then its steps'.
    /// The ones about all of it come first.
    func planChoices(_ p: Project, _ lanes: [PlanLane]) -> [PlanChoices] {
        let lead = stages.of(p.id)?.decisions ?? []
        let known = Set((p.phases ?? []).map(\.key))
        func mine(_ ds: [TaskDecision], _ of: String) -> [PlanChoice] { ds.enumerated().map { PlanNotes.choice($1, id: "\(of) \($0)") } }
        let whole = mine(lead.filter { !known.contains($0.phase ?? "") }, p.id)
        let by = lanes.map { l in
            PlanChoices(lane: l, choices: (l.phase.key.isEmpty ? [] : mine(lead.filter { $0.phase == l.phase.key }, "lead " + l.id))
                + l.steps.flatMap { t in t.workId.map { mine(stages.of($0)?.decisions ?? [], t.key) } ?? [] })
        }
        return ([PlanChoices(lane: nil, choices: whole)] + by).filter { !$0.choices.isEmpty }
    }
}

/// How far along the way to live a phase is.
struct PhaseRail: Equatable {
    var names = ["Built", "Tested", "You checked", "Merged", "Live"]
    var reached: Int

    /// Without a verifier nobody says it was tested, or is live.
    init(_ state: PhaseState?, built: Bool, merged: Bool) {
        guard let state else {
            names = ["Built", "Merged"]
            reached = merged ? 2 : built ? 1 : 0
            return
        }
        reached = switch state {
        case .building: 0
        case .next, .testing, .fixing: 1
        case .yours: 2
        case .review: 3
        case .live: 4
        case .done: 5
        }
    }
}
