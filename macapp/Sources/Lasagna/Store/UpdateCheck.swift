import AppKit
import Foundation

/// Versions, and running `lasagna update`: the CLI is the one update
/// engine. With --json it reports each stage on a line of its own, which
/// the update window shows as it goes.
enum UpdateCheck {
    /// A version's numbers ("v1.2.3", "1.2.3", "v1.2.3.1" or "v1.2.3-beta.1"),
    /// always four of them (v1.2.3 is 1.2.3.0), or nil when it isn't one. A
    /// fourth number is a bug-fix release: v1.2.3.1 comes before v1.2.4.
    static func parse(_ v: String) -> [Int]? {
        let s = v.hasPrefix("v") ? String(v.dropFirst()) : v
        let core = s.split(separator: "-", maxSplits: 1).first.map(String.init) ?? s
        let parts = core.split(separator: ".", omittingEmptySubsequences: false).map { Int($0) }
        guard parts.count == 3 || parts.count == 4, parts.allSatisfy({ ($0 ?? -1) >= 0 }) else { return nil }
        return parts.map { $0! } + (parts.count == 3 ? [0] : [])
    }

    private static func suffix(_ v: String) -> String {
        let parts = v.split(separator: "-", maxSplits: 1)
        return parts.count == 2 ? String(parts[1]) : ""
    }

    /// Whether a is a newer version than b. A version that can't be read
    /// (a dev build) is never older. A beta comes before its release.
    static func newer(_ a: String, than b: String) -> Bool {
        guard let x = parse(a), let y = parse(b) else { return false }
        if x != y { return !x.lexicographicallyPrecedes(y) }
        let (sa, sb) = (suffix(a), suffix(b))
        if sa == sb { return false }
        if sa.isEmpty { return true }
        if sb.isEmpty { return false }
        return sa.compare(sb, options: .numeric) == .orderedDescending
    }

    /// The app's full version. bundle.sh writes it to CFBundleVersion, since
    /// macOS wants only three numbers in CFBundleShortVersionString and a
    /// bug-fix release has four.
    static var appVersion: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "dev"
    }

    /// "v1.2.3" for "1.2.3"; a dev build stays as it is.
    static func tagged(_ v: String) -> String { parse(v) != nil && !v.hasPrefix("v") ? "v" + v : v }

    /// Runs `lasagna update --json` (with extra arguments, such as
    /// --revert), handing each event over as it comes. It returns the last
    /// error the update reported, or nil when it finished.
    static func run(_ extra: [String] = [], onEvent: @escaping @MainActor (UpdateEvent) -> Void) async -> String? {
        guard let bin = DaemonLauncher.binary() else {
            return "Can't find the lasagna command to update with."
        }
        return await Task.detached { () -> String? in
            let p = Process()
            p.executableURL = URL(fileURLWithPath: bin)
            p.arguments = ["update", "--json"] + extra
            let out = Pipe()
            let errPipe = Pipe()
            p.standardOutput = out
            p.standardError = errPipe
            do {
                try p.run()
            } catch {
                return error.localizedDescription
            }
            // Read stderr while stdout is read: a full stderr pipe would
            // stop the update and leave both sides waiting.
            let errHandle = errPipe.fileHandleForReading
            let errRead = Task.detached { errHandle.readDataToEndOfFile() }
            var lastError: String?
            var other: [String] = []
            do {
                for try await line in out.fileHandleForReading.bytes.lines {
                    if let ev = try? JSON.decoder.decode(UpdateEvent.self, from: Data(line.utf8)) {
                        if ev.stage == "error" { lastError = ev.error }
                        await onEvent(ev)
                    } else if !line.isEmpty {
                        other.append(line)
                    }
                }
            } catch {
                lastError = lastError ?? error.localizedDescription
            }
            let errData = await errRead.value
            p.waitUntilExit()
            if p.terminationStatus == 0 { return nil }
            let stderr = String(decoding: errData, as: UTF8.self)
            let said = (other + [stderr]).joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
            return lastError ?? (said.isEmpty ? "lasagna update stopped (\(p.terminationStatus))." : said)
        }.value
    }
}
