import SwiftUI

/// A sidebar area: a named, coloured group of works. The main machine
/// keeps them, so every Mac and browser shows the same.
struct Area: Codable, Identifiable, Hashable {
    var id: String
    var name: String
    var color: String
    var position: Int
    var collapsed: Bool?

    var isCollapsed: Bool { collapsed ?? false }
}

/// Where a work is: its area ("" or nil is Unsorted), its place there,
/// and its priority (nil when it has none).
struct Place: Codable, Hashable {
    var area: String?
    var position: Int?
    var priority: String?
}

/// How soon a work matters: Now, Next or Later. A work can have none.
enum Priority: String, CaseIterable, Identifiable {
    case now, next, later

    var id: String { rawValue }
    var title: String { rawValue.capitalized }
    var color: Color {
        switch self {
        case .now: AreaColor.color("#f0883e")
        case .next: AreaColor.color("#4c8dff")
        case .later: AreaColor.color("#8b8b90")
        }
    }

    /// Where a work sorts by priority: Now, Next, Later, then Backlog
    /// (none).
    static func rank(_ p: Priority?) -> Int {
        switch p {
        case .now: 0
        case .next: 1
        case .later: 2
        case nil: 3
        }
    }

    /// The sidebar's priority groups' ids: "p:now", "p:next", "p:later"
    /// and "p:" (Backlog: none), in that order.
    static let groupIDs = ["p:now", "p:next", "p:later", "p:"]
    static func group(_ p: Priority?) -> String { "p:" + (p?.rawValue ?? "") }
    /// The priority a group id stands for; nil for none or an area's id.
    static func of(group id: String) -> Priority?? {
        guard id.hasPrefix("p:") else { return nil }
        return .some(Priority(rawValue: String(id.dropFirst(2))))
    }
}

/// The areas, in order, and every work's place (GET /areas and the
/// "areas" event).
struct Areas: Codable, Hashable {
    var areas: [Area]?
    var places: [String: Place]?

    var list: [Area] { areas ?? [] }
    func place(_ id: String) -> Place { places?[id] ?? Place() }
    func area(of id: String) -> String { place(id).area ?? "" }
    func priority(of id: String) -> Priority? { place(id).priority.flatMap(Priority.init(rawValue:)) }

    /// The sidebar's groups for the works given, by id, in the sidebar's order:
    /// Unsorted (id "") first, then each area. Works keep their order
    /// within a group by position, then by the order given. A work in an
    /// area that's gone is in Unsorted.
    func groups(_ ids: [String]) -> [AreaGroup] {
        let known = Set(list.map(\.id))
        var by: [String: [(offset: Int, id: String)]] = [:]
        for (i, id) in ids.enumerated() {
            let a = area(of: id)
            by[known.contains(a) ? a : "", default: []].append((i, id))
        }
        // Now first, then Next, Later and Backlog; then by position.
        let sorted = { (ws: [(offset: Int, id: String)]) -> [String] in
            ws.sorted {
                let (pa, pb) = (Priority.rank(priority(of: $0.id)), Priority.rank(priority(of: $1.id)))
                if pa != pb { return pa < pb }
                let (a, b) = (place($0.id).position ?? 0, place($1.id).position ?? 0)
                return a == b ? $0.offset < $1.offset : a < b
            }.map(\.id)
        }
        return [AreaGroup(id: "", ids: sorted(by[""] ?? []))] + list.map { AreaGroup(id: $0.id, ids: sorted(by[$0.id] ?? [])) }
    }

    /// The sidebar's groups by priority: Now, Next, Later and Backlog (ids as
    /// Priority.groupIDs). Works keep the areas' order inside each:
    /// Unsorted, then each area, by position.
    func priorityGroups(_ ids: [String]) -> [AreaGroup] {
        let ordered = groups(ids).flatMap(\.ids)
        var by: [String: [String]] = [:]
        for id in ordered { by[Priority.group(priority(of: id)), default: []].append(id) }
        return Priority.groupIDs.map { AreaGroup(id: $0, ids: by[$0] ?? []) }
    }
}

/// One of the sidebar's groups: an area, or Unsorted (id ""), with its
/// works' ids in order.
struct AreaGroup: Identifiable, Equatable {
    var id: String
    var ids: [String]
}

/// The eight area colours, as the daemon takes them.
enum AreaColor {
    static let all: [(hex: String, name: String)] = [
        ("#f0883e", "Orange"), ("#4c8dff", "Blue"), ("#3fb950", "Green"), ("#b083f0", "Purple"),
        ("#f778ba", "Pink"), ("#e3b341", "Yellow"), ("#39c5cf", "Teal"), ("#8b8b90", "Grey"),
    ]

    /// The first colour no area uses yet, else the one after the last.
    static func next(after areas: [Area]) -> String {
        let used = Set(areas.map(\.color))
        return all.first { !used.contains($0.hex) }?.hex ?? all[areas.count % all.count].hex
    }

    static func color(_ hex: String) -> Color {
        let h = hex.hasPrefix("#") ? String(hex.dropFirst()) : hex
        let v = UInt32(h, radix: 16) ?? 0x8b8b90
        return Color(red: Double((v >> 16) & 0xff) / 255, green: Double((v >> 8) & 0xff) / 255, blue: Double(v & 0xff) / 255)
    }
}

/// The body of POST /areas.
struct NewAreaRequest: Codable {
    var name: String
    var color: String
    var work: String?
}

/// The body of PATCH /areas/{id}: only what's set changes.
struct EditAreaRequest: Codable {
    var name: String?
    var color: String?
    var collapsed: Bool?
}
