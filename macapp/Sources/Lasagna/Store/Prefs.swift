import Foundation

/// The widths of the sidebar and the details panel, dragged by the user and
/// kept in UserDefaults. Each stays between its own min and max; a
/// double-click on its edge puts it back to the default.
struct PaneWidth: Equatable {
    let key: String
    let standard: Double
    let min: Double
    let max: Double

    static let sidebar = PaneWidth(key: "sidebarWidth", standard: 300, min: 220, max: 440)
    static let artifacts = PaneWidth(key: "artifactWidth", standard: 540, min: 340, max: 1100)
    static let details = PaneWidth(key: "detailsWidth", standard: 280, min: 220, max: 480)

    /// Keep the user's preferred widths for larger windows. At the main
    /// window minimum, leave room for the composer and both resize handles.
    static func fitting(window: Double, left: Double, right: Double) -> (left: Double, right: Double) {
        let available = Swift.max(0, window - 460)
        let leftMin = Swift.min(left, sidebar.min)
        let rightMin = Swift.min(right, details.min)
        let extra = left + right - leftMin - rightMin
        guard left + right > available, extra > 0 else { return (left, right) }
        let fraction = Swift.max(0, available - leftMin - rightMin) / extra
        return (leftMin + ((left - leftMin) * fraction).rounded(.down),
                rightMin + ((right - rightMin) * fraction).rounded(.down))
    }

    func clamp(_ w: Double) -> Double {
        guard w.isFinite else { return standard }
        return Swift.min(Swift.max(w, min), max)
    }

    func load(_ defaults: UserDefaults = .standard) -> Double {
        let w = defaults.double(forKey: key)
        return w == 0 ? standard : clamp(w)
    }

    func save(_ w: Double, _ defaults: UserDefaults = .standard) {
        if clamp(w) == standard {
            defaults.removeObject(forKey: key)
        } else {
            defaults.set(clamp(w), forKey: key)
        }
    }
}

/// Half-typed composer messages, one per work, kept across switching works
/// and restarts. An attached image is already uploaded and its path is in
/// the text, so it comes back with the draft.
struct Drafts {
    static let key = "composerDrafts"
    var defaults: UserDefaults = .standard

    private var all: [String: String] {
        defaults.dictionary(forKey: Self.key) as? [String: String] ?? [:]
    }

    func text(_ work: String) -> String { all[work] ?? "" }

    /// Keeps the work's draft; blank text forgets it.
    func set(_ work: String, _ text: String) {
        var d = all
        if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            guard d[work] != nil else { return }
            d[work] = nil
        } else {
            guard d[work] != text else { return }
            d[work] = text
        }
        if d.isEmpty {
            defaults.removeObject(forKey: Self.key)
        } else {
            defaults.set(d, forKey: Self.key)
        }
    }

    func clear(_ work: String) { set(work, "") }

    /// Forgets the drafts of works that are gone.
    func keep(only works: Set<String>) {
        let d = all.filter { works.contains($0.key) }
        if d.count != all.count {
            if d.isEmpty { defaults.removeObject(forKey: Self.key) } else { defaults.set(d, forKey: Self.key) }
        }
    }
}

/// Moving between works from the keyboard, on the sidebar's list as shown.
enum WorkNav {
    /// The work ⌘<n> picks (n from 1): the nth in the list, or nil.
    static func numbered(_ n: Int, in list: [Work]) -> String? {
        n >= 1 && n <= list.count ? list[n - 1].id : nil
    }

    /// The work before (step -1) or after (step 1) the selected one,
    /// wrapping at the ends. With none selected, the first or the last.
    static func neighbour(of selected: String?, step: Int, in list: [Work]) -> String? {
        guard !list.isEmpty else { return nil }
        guard let at = list.firstIndex(where: { $0.id == selected }) else {
            return step >= 0 ? list.first?.id : list.last?.id
        }
        return list[((at + step) % list.count + list.count) % list.count].id
    }
}

