import AppKit
import Foundation

/// Help > Copy Work Diagnostics: the works the app lists next to the ones
/// the daemon lists (GET /works), for pasting into a bug report when a work
/// shows that shouldn't, or the other way round.
enum WorkDiagnostics {
    static func text(app: [Work], daemon: Result<[Work], Error>, connection: String, now: Date = Date()) -> String {
        var out = ["Lasagna work diagnostics, " + ISO8601DateFormatter().string(from: now),
                   "Connection: " + connection, ""]
        out.append("App (\(app.count)):")
        out += app.map(line)
        out.append("")
        switch daemon {
        case .failure(let e):
            out.append("Daemon GET /works failed: " + e.localizedDescription)
        case .success(let listed):
            out.append("Daemon GET /works (\(listed.count)):")
            out += listed.map(line)
            let theirs = Dictionary(listed.map { ($0.id, $0) }) { a, _ in a }
            let ours = Dictionary(app.map { ($0.id, $0) }) { a, _ in a }
            let onlyApp = app.filter { theirs[$0.id] == nil }
            let onlyDaemon = listed.filter { ours[$0.id] == nil }
            let differ = app.filter { w in theirs[w.id].map { $0.status != w.status } ?? false }
            out.append("")
            out.append("Only in the app: " + (onlyApp.isEmpty ? "none" : onlyApp.map(\.id).joined(separator: ", ")))
            out.append("Only in the daemon: " + (onlyDaemon.isEmpty ? "none" : onlyDaemon.map(\.id).joined(separator: ", ")))
            out.append("Status differs: " + (differ.isEmpty ? "none" : differ.map { w in
                "\(w.id) app \(w.status), daemon \(theirs[w.id]?.status ?? "")"
            }.joined(separator: ", ")))
        }
        return out.joined(separator: "\n") + "\n"
    }

    private static func line(_ w: Work) -> String {
        var parts = ["  " + w.id, w.status]
        if let n = w.node, !n.isEmpty { parts.append("node " + n) }
        if w.offline == true { parts.append("offline") }
        if let e = w.error, !e.isEmpty { parts.append("error: " + e) }
        parts.append("\"" + w.summary + "\"")
        return parts.joined(separator: "  ")
    }
}

extension AppStore {
    /// Copies the diagnostics to the clipboard.
    func copyDiagnostics() async {
        let daemon: Result<[Work], Error>
        do { daemon = .success(try await client.works()) } catch { daemon = .failure(error) }
        let text = WorkDiagnostics.text(app: state.works, daemon: daemon, connection: "\(connection)")
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        notice = "Copied work diagnostics to the clipboard."
    }
}
