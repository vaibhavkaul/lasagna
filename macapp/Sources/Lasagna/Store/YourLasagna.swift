import Foundation

/// GET /use, Settings > Your Lasagna: how this machine's Lasagna is used
/// (Everyday work or Developer), what the apps show, and how new works
/// start. The daemon keeps it, so the web UI and the phone match.
struct UseInfo: Codable, Equatable {
    var mode: String
    var show: UseShow
    /// A switch differs from the mode's preset.
    var custom: Bool
    /// Where works start when Repos is off.
    var folder: String
    /// The kinds of work New work suggests.
    var kinds: [WorkKind]?

    static let everyday = "everyday"
    static let developer = "developer"

    /// Until the daemon says otherwise: Developer, the app as it was.
    static let initial = UseInfo(mode: developer, show: UseShow(results: true, repos: true, changes: true, prs: true, branches: true, terminal: true),
                                 custom: false, folder: "", kinds: [])

    static func title(_ mode: String) -> String { mode == everyday ? "Everyday work" : "Developer" }

    // A part that is off still shows on a work that has it. (A work's PR
    // card shows only when it has PRs anyway.)

    func showsChanges(_ w: Work) -> Bool { show.changes || w.hasWorktree }
    func showsShip(_ w: Work) -> Bool { show.prs || w.hasWorktree }
    func showsRepos(_ w: Work) -> Bool { show.repos || !(w.repos ?? []).isEmpty }
}

/// What the apps show. Repos off also starts new works in a plain folder.
struct UseShow: Codable, Equatable {
    var results: Bool
    var repos: Bool
    var changes: Bool
    var prs: Bool
    var branches: Bool
    var terminal: Bool
}

/// A kind of work New work suggests: its label, and how the summary starts.
struct WorkKind: Codable, Equatable, Hashable {
    var label: String
    var prompt: String

    /// The summary with k's start in front, in place of another kind's.
    static func start(_ k: WorkKind, summary: String, kinds: [WorkKind]) -> String {
        let rest = kinds.first { summary.hasPrefix($0.prompt) }.map { String(summary.dropFirst($0.prompt.count)) } ?? summary
        return k.prompt + rest
    }
}

extension UseInfo {
    var isEveryday: Bool { mode == Self.everyday }

    /// The folder a plain work with this summary gets inside root, as the
    /// daemon names it (before any number for a name already taken).
    static func folderName(_ summary: String) -> String {
        var s = ""
        for c in summary.lowercased().unicodeScalars {
            if ("a"..."z").contains(c) || ("0"..."9").contains(c) {
                s.unicodeScalars.append(c)
            } else if !s.isEmpty && !s.hasSuffix("-") {
                s += "-"
            }
        }
        while s.hasSuffix("-") { s.removeLast() }
        if s.count > 40 {
            s = String(s.prefix(40))
            if let i = s.lastIndex(of: "-"), s.distance(from: s.startIndex, to: i) > 20 { s = String(s[..<i]) }
            while s.hasSuffix("-") { s.removeLast() }
        }
        return s.isEmpty ? "new-work" : s
    }
}

extension Work {
    /// It has a worktree of a repo: its code changes and PR button matter.
    var hasWorktree: Bool { (repos ?? []).contains { !($0.worktree ?? "").isEmpty } }
}
