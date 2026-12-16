import SwiftUI

/// What a machine's room says at a glance: a short hint and a colour.
struct RoomHint: Equatable {
    let room: Int?
    /// In place of room: a cloud machine asleep, "asleep · wakes in about
    /// 30s".
    var note: String?

    init(_ stats: MachineStats?) { room = stats?.room }

    init(note: String) {
        room = nil
        self.note = note
    }

    /// "room for 3", "no room", or nothing when not known.
    var text: String {
        if let note { return note }
        guard let room else { return "" }
        return room <= 0 ? "no room" : "room for \(room)"
    }

    var full: Bool { (room ?? 1) <= 0 }

    var color: Color {
        guard let room else { return Palette.faint }
        if room <= 0 { return Palette.danger }
        if room <= 2 { return Palette.warning }
        return Palette.success
    }
}

enum MachineFormat {
    /// Bytes as GB, one decimal under 10 GB.
    static func gb(_ b: UInt64) -> String {
        let g = Double(b) / 1_073_741_824
        return g < 10 ? String(format: "%.1f GB", g) : String(format: "%.0f GB", g)
    }

    /// "Room for about 3 more agents", or that none fit.
    static func room(_ st: MachineStats) -> String {
        if st.room <= 0 { return "No room for more agents" }
        return "Room for about \(st.room) more agent\(st.room == 1 ? "" : "s")"
    }

    /// "Seen 3h ago", for a machine that is offline.
    static func seen(_ at: Int64?, now: Date = Date()) -> String {
        guard let at, at > 0 else { return "Never connected" }
        let s = Int(now.timeIntervalSince1970) - Int(at)
        switch s {
        case ..<60: return "Seen just now"
        case ..<3600: return "Seen \(s / 60)m ago"
        case ..<86400: return "Seen \(s / 3600)h ago"
        default: return "Seen \(s / 86400)d ago"
        }
    }
}
