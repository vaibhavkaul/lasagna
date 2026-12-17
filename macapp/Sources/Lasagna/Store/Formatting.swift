import Foundation

/// How times and durations read across the app.
enum Formatting {
    /// "12 min ago", "3h ago", "yesterday", "4 days ago".
    static func ago(_ d: Date, now: Date = Date()) -> String {
        let s = Int(now.timeIntervalSince(d))
        switch s {
        case ..<60: return "just now"
        case ..<3600: return "\(s / 60) min ago"
        case ..<86400: return "\(s / 3600)h ago"
        case ..<172_800: return "yesterday"
        default: return "\(s / 86400) days ago"
        }
    }

    /// A short age: "now", "5m", "2h", "3d".
    static func age(seconds s: Int) -> String {
        switch s {
        case ..<60: return "now"
        case ..<3600: return "\(s / 60)m"
        case ..<86400: return "\(s / 3600)h"
        default: return "\(s / 86400)d"
        }
    }

    /// How long something took: "23s", "2m 14s", "1h 5m".
    static func duration(seconds s: Int) -> String {
        if s < 60 { return "\(s)s" }
        if s < 3600 { return "\(s / 60)m \(s % 60)s" }
        return "\(s / 3600)h \(s % 3600 / 60)m"
    }

    static func duration(ms: Int64?) -> String { duration(seconds: Int((ms ?? 0) / 1000)) }

    /// "30 minutes", "1 hour", "90 minutes", "2 hours".
    static func minutes(_ m: Int) -> String {
        if m % 60 == 0 { return m == 60 ? "1 hour" : "\(m / 60) hours" }
        return m == 1 ? "1 minute" : "\(m) minutes"
    }

    /// "2 hours ago", in full words, as the system says it.
    @MainActor static func relative(_ d: Date, now: Date = Date()) -> String {
        relativeFormatter.localizedString(for: d, relativeTo: now)
    }

    @MainActor private static let relativeFormatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        return f
    }()
}
