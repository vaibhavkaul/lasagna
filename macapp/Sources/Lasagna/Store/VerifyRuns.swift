import Foundation

/// A phase's checks against every run of it: what the Verify page's grid
/// shows. An older daemon keeps one result a check; that is one run.
struct VerifyRuns {
    enum Word: Equatable {
        case works, fixed, wrong, again, notTested, unknown
        /// Not tested in this run: how it went in an earlier one.
        case from(Int, works: Bool)
    }

    struct Row: Identifiable, Equatable {
        let key: String
        let title: String
        /// The check as it is now; nil for one that's no longer made.
        let check: Trial.Check?
        var id: String { key }
    }

    let runs: [Trial.Run]
    let rows: [Row]
    var last: Trial.Run? { runs.last }

    init(checks: [Trial.Check], test: Trial.PhaseTest?) {
        if let r = test?.runs, !r.isEmpty {
            runs = r
        } else {
            let done = checks.compactMap { c in
                c.tested.nonEmpty.map { Trial.RunCheck(key: c.key, title: c.title, result: $0, saw: c.saw, proof: c.proof, user: c.result, userNote: c.note) }
            }
            runs = done.isEmpty ? [] : [Trial.Run(n: 1, at: test?.tested ?? 0, commits: test?.heads, checks: done)]
        }
        var rows = checks.map { Row(key: $0.key, title: $0.title, check: $0) }
        for c in runs.reversed().flatMap(\.checks) where !rows.contains(where: { $0.key == c.key }) {
            rows.append(Row(key: c.key, title: c.title, check: nil))
        }
        self.rows = rows
    }

    func result(_ key: String, in n: Int) -> Trial.RunCheck? {
        runs.first { $0.n == n }?.checks.first { $0.key == key }
    }

    /// How a check went in a run, against the runs before it.
    func word(_ key: String, in n: Int) -> Word? {
        guard let c = result(key, in: n) else { return nil }
        let works = c.result == Trial.Check.works
        if let from = c.from, from > 0, works || c.result == Trial.Check.wrong { return .from(from, works: works) }
        let before = runs.filter { $0.n < n }.compactMap { result(key, in: $0.n) }
            .filter { ($0.from ?? 0) == 0 && [Trial.Check.works, Trial.Check.wrong].contains($0.result) }.map(\.result)
        switch c.result {
        case Trial.Check.works: return before.last == Trial.Check.wrong ? .fixed : .works
        case Trial.Check.wrong: return before.contains(Trial.Check.works) ? .again : .wrong
        case Trial.Check.notTested: return .notTested
        default: return .unknown
        }
    }

    /// The runs an open check shows side by side, the latest first: with the
    /// one picked, or the last that went differently (or the one before).
    func pair(_ key: String, picked: Int?) -> [Int] {
        let has = runs.map(\.n).filter { result(key, in: $0) != nil }
        guard let last = has.last else { return [] }
        if let picked, has.contains(picked), picked != last { return [last, picked] }
        let now = result(key, in: last)
        // Carried over from an earlier run, that one would say the same again.
        let before = has.last { result(key, in: $0)?.result != now?.result } ?? ((now?.from ?? 0) > 0 ? nil : has.dropLast().last)
        return [last] + (before.map { [$0] } ?? [])
    }

    /// "9 of 10 work, 1 not tested yet in run 2".
    var summary: String? { last.map { Self.words($0) + " in run \($0.n)" } }

    static func words(_ run: Trial.Run) -> String {
        func count(_ r: String) -> Int { run.checks.filter { $0.result == r }.count }
        let works = count(Trial.Check.works), wrong = count(Trial.Check.wrong), untested = count(Trial.Check.notTested)
        let unknown = run.checks.count - works - wrong - untested
        return (["\(works) of \(run.checks.count) work"] + (wrong > 0 ? ["\(wrong) \(wrong == 1 ? "doesn't" : "don't")"] : []) + (untested > 0 ? ["\(untested) not tested yet"] : []) + (unknown > 0 ? ["\(unknown) not known"] : []))
            .joined(separator: ", ")
    }

    /// How many of the latest runs get a column of their own: up to three,
    /// fewer when a check's name wouldn't have room beside them.
    static func columns(_ count: Int, width: CGFloat) -> Int {
        var n = min(3, count)
        while n > 1, width - you - latest - earlier * CGFloat(n - 1) - (n < count ? folded(count - n) : 0) < name { n -= 1 }
        return n
    }
    static let name: CGFloat = 240, earlier: CGFloat = 148, latest: CGFloat = 156, you: CGFloat = 56
    /// The most earlier runs shown as dots.
    static let dots = 6
    static func folded(_ n: Int) -> CGFloat { max(78, CGFloat(min(n, dots)) * 20 + 16) }
}

/// One check's screenshots from one run, open over the whole window.
struct ProofShow: Equatable {
    let title: String
    let run: Int
    let word: VerifyRuns.Word
    let paths: [String]
    var at: Int

    mutating func step(_ by: Int) { at = (at + by + paths.count) % paths.count }

    /// What a picture is called: its file's name made readable, or its
    /// place when the name is only a fingerprint of what it holds.
    static func caption(_ path: String, _ i: Int) -> String {
        var name = ((path as NSString).lastPathComponent as NSString).deletingPathExtension
        name = name.replacingOccurrences(of: #"^[0-9a-f]{16}(-|$)"#, with: "", options: .regularExpression)
        name = name.replacingOccurrences(of: #"^[a-z]?\d+[a-z]?[-_ ]+"#, with: "", options: .regularExpression)
        name = name.replacingOccurrences(of: #"[-_]+"#, with: " ", options: .regularExpression).trimmingCharacters(in: .whitespaces)
        return name.first.map { $0.uppercased() + name.dropFirst() } ?? "Screenshot \(i + 1)"
    }
}
