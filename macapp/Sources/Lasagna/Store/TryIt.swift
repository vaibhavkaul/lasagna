import Foundation

/// How to try a finished task: its agent's steps, and the app it left
/// running.
enum TryIt {
    /// "1. Open it. 2. Press Start." as steps; empty when it isn't a list.
    static func steps(_ test: String) -> [String] {
        var marks: [Range<String.Index>] = []
        var from = test.startIndex
        while let r = test.range(of: #"(?<!\S)\#(marks.count + 1)[.)]\s+"#, options: .regularExpression, range: from..<test.endIndex) {
            marks.append(r)
            from = r.upperBound
        }
        guard marks.count > 1 else { return [] }
        return marks.indices.map { i in
            let end = i + 1 < marks.count ? marks[i + 1].lowerBound : test.endIndex
            return test[marks[i].upperBound..<end].trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }

    /// The agent's address, at the place this Mac reaches it.
    static func moved(_ url: URL, to local: URL) -> URL {
        var c = URLComponents(url: url, resolvingAgainstBaseURL: false)
        c?.host = local.host
        c?.port = local.port
        return c?.url ?? local
    }
}

extension AppStore {
    /// Where this Mac reaches an app a task left running: as it is, or
    /// through the tunnel to the task's machine. Nil until there is one.
    func tunnel(_ work: Work, _ app: URL) -> URL? {
        portForwards.forWork(work.id).first { $0.remote.port == app.port }?.local.map { TryIt.moved(app, to: $0) }
    }
}
