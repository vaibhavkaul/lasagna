import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Opening files that came from a work: an attachment's name and bytes can
/// come from a box we don't trust, so nothing that could run is opened, and
/// only images and PDFs open straight away. Anything else is shown in Finder.
enum SafeFile {
    /// Extensions that run code, install things or point somewhere else
    /// when opened, whatever UTType says about them.
    static let refusedExtensions: Set<String> = [
        "app", "command", "tool", "sh", "pkg", "mpkg", "dmg", "terminal",
        "webloc", "inetloc", "fileloc", "workflow", "scpt", "scptd", "applescript",
        "jar", "action", "prefpane", "kext", "osax", "bundle", "plugin",
    ]

    /// Whether a file name's type could run code when opened.
    static func runsCode(_ name: String) -> Bool {
        let ext = (name as NSString).pathExtension.lowercased()
        if refusedExtensions.contains(ext) { return true }
        guard let t = UTType(filenameExtension: ext) else { return false }
        return [.executable, .applicationBundle, .script, .package].contains { t.conforms(to: $0) }
    }

    /// Why a file won't be opened, or nil if it may be.
    static func refusal(_ url: URL) -> String? {
        let name = url.lastPathComponent
        if runsCode(name) { return "Lasagna won't open \u{201C}\(name)\u{201D}: it could run code." }
        var dir: ObjCBool = false
        if FileManager.default.fileExists(atPath: url.path, isDirectory: &dir) {
            if dir.boolValue { return "Lasagna won't open \u{201C}\(name)\u{201D}: it's a folder." }
            if FileManager.default.isExecutableFile(atPath: url.path) {
                return "Lasagna won't open \u{201C}\(name)\u{201D}: it could run code."
            }
        }
        return nil
    }

    /// Images (but not SVG, which can carry script) and PDFs open in their
    /// viewer; everything else is only shown.
    static func opensDirectly(_ url: URL) -> Bool {
        guard let t = UTType(filenameExtension: url.pathExtension.lowercased()) else { return false }
        if t.conforms(to: .svg) { return false }
        return t.conforms(to: .image) || t.conforms(to: .pdf)
    }

    /// The name a remote attachment is saved under: its last part only, and
    /// nil when that's empty, a dot name, or a type that could run code.
    static func remoteName(_ name: String) -> String? {
        let last = (name as NSString).lastPathComponent
        guard !last.isEmpty, last != "/", !last.hasPrefix("."), !last.contains("\0"), !runsCode(last) else { return nil }
        return last
    }

    /// Writes a remote attachment's bytes to a folder of its own, marked as
    /// downloaded so Gatekeeper checks it like any other download.
    static func saveRemote(name: String, data: Data, in base: URL = FileManager.default.temporaryDirectory) -> URL? {
        guard let name = remoteName(name) else { return nil }
        let dir = base.appendingPathComponent(UUID().uuidString)
        let url = dir.appendingPathComponent(name)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try data.write(to: url)
            try quarantine(url)
        } catch {
            try? FileManager.default.removeItem(at: dir)
            return nil
        }
        return url
    }

    /// Sets com.apple.quarantine on the file, as a browser does.
    static func quarantine(_ url: URL) throws {
        var values = URLResourceValues()
        values.quarantineProperties = [
            kLSQuarantineAgentNameKey as String: "Lasagna",
            kLSQuarantineTypeKey as String: kLSQuarantineTypeOtherDownload as String,
        ]
        var u = url
        try u.setResourceValues(values)
    }

    /// A local attachment's file: the path under the work's folder, with
    /// symlinks resolved, and nil if that lands outside the folder.
    static func inside(folder: String, path: String) -> URL? {
        let base = URL(fileURLWithPath: folder).standardizedFileURL.resolvingSymlinksInPath()
        let file = base.appendingPathComponent(path).standardizedFileURL.resolvingSymlinksInPath()
        let root = base.path.hasSuffix("/") ? base.path : base.path + "/"
        return file.path.hasPrefix(root) ? file : nil
    }

    /// Opens an image or PDF; shows anything else in Finder. Returns why it
    /// refused, if it did.
    @MainActor @discardableResult
    static func open(_ url: URL) -> String? {
        if let why = refusal(url) { return why }
        if opensDirectly(url) {
            NSWorkspace.shared.open(url)
        } else {
            NSWorkspace.shared.activateFileViewerSelecting([url])
        }
        return nil
    }
}

/// Opening links that came from a work (PRs, tickets, docs, terminal
/// links): only web pages, never file:, app or other custom schemes.
enum SafeURL {
    /// The link as an http(s) URL with a host, or nil.
    static func web(_ link: String) -> URL? {
        guard let u = URL(string: link.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = u.scheme?.lowercased(), scheme == "http" || scheme == "https",
              let host = u.host, !host.isEmpty else { return nil }
        return u
    }

    /// The link as an https URL on one of these hosts (or, for a host
    /// written "*.example.com", a subdomain of it), or nil.
    static func web(_ link: String, hosts: [String]) -> URL? {
        guard let u = web(link), u.scheme?.lowercased() == "https", let host = u.host?.lowercased() else { return nil }
        let ok = hosts.contains { h in
            h.hasPrefix("*.") ? host.hasSuffix(h.dropFirst(1)) : host == h
        }
        return ok ? u : nil
    }

    /// Where a remote machine's sign-ins may send the browser.
    static let gitHubSignIn = ["github.com"]
    static let claudeSignIn = ["claude.ai", "anthropic.com", "*.anthropic.com"]

    static func agentDeviceSignIn(_ link: String, agent: RemoteMachineAgent) -> URL? {
        let host: String
        let path: String
        switch agent {
        case .codex: (host, path) = ("auth.openai.com", "/codex/device")
        case .muse: (host, path) = ("auth.meta.com", "/oauth/device")
        case .claude: return nil
        }
        guard let url = web(link, hosts: [host]), url.user == nil, url.password == nil, url.port == nil,
              let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
              components.percentEncodedPath == path || components.percentEncodedPath == path + "/" else { return nil }
        return url
    }

    /// For links in the agent's markdown: web pages open, the rest don't.
    static let action = OpenURLAction { url in
        web(url.absoluteString) == nil ? .discarded : .systemAction
    }

    static func isLoopback(_ url: URL) -> Bool {
        guard let host = url.host?.lowercased() else { return false }
        return ["localhost", "127.0.0.1", "::1", "[::1]"].contains(host)
    }

    // Browsers normalize alternate loopback spellings. Never send one of
    // these to the system browser as a public link from a remote work.
    static func isLocalAddress(_ url: URL) -> Bool {
        guard let raw = url.host?.lowercased() else { return false }
        let host = raw.trimmingCharacters(in: CharacterSet(charactersIn: "[]."))
        if host == "localhost" || host.hasSuffix(".localhost") { return true }
        var v4 = in_addr()
        if inet_aton(host, &v4) == 1 {
            let ip = UInt32(bigEndian: v4.s_addr)
            return ip == 0 || ip >> 24 == 127
        }
        var v6 = in6_addr()
        guard inet_pton(AF_INET6, host, &v6) == 1 else { return false }
        let bytes = withUnsafeBytes(of: v6) { Array($0) }
        return bytes.prefix(15).allSatisfy { $0 == 0 } && bytes[15] <= 1
            || bytes.prefix(10).allSatisfy { $0 == 0 } && bytes[10] == 255 && bytes[11] == 255 && bytes[12] == 127
    }

    static func preview(_ link: String) -> URL? {
        guard let url = web(link), url.scheme?.lowercased() == "http", isLoopback(url),
              url.user == nil, url.password == nil, let port = url.port, (1024...65535).contains(port) else { return nil }
        return url
    }

    private static let urlPattern = try! NSRegularExpression(pattern: #"(?i)https?://[^\s<>"'`]+"#)

    /// Link preview addresses in otherwise plain tool output.
    static func linkPreviews(in text: String) -> AttributedString {
        var result = AttributedString()
        var start = text.startIndex
        for match in urlPattern.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
            guard let range = Range(match.range, in: text) else { continue }
            let raw = text[range]
            var end = raw.endIndex
            while end > raw.startIndex, ".,;:)]}".contains(raw[raw.index(before: end)]) {
                end = raw.index(before: end)
            }
            let token = String(text[range.lowerBound..<end])
            guard let url = preview(token) else { continue }
            result.append(AttributedString(String(text[start..<range.lowerBound])))
            var linked = AttributedString(token)
            linked.link = url
            result.append(linked)
            start = end
        }
        result.append(AttributedString(String(text[start...])))
        return result
    }

    /// Opens the link in the browser if it's a web page; otherwise nothing.
    @MainActor static func open(_ link: String) {
        if let u = web(link) { NSWorkspace.shared.open(u) }
    }
}

extension AppStore {
    func openWorkLink(_ link: String, for work: Work) {
        guard let url = SafeURL.web(link) else { return }
        if (work.isRemote || work.id.contains(":")) && SafeURL.isLocalAddress(url) {
            chatOpenURL(work.id)(url)
        } else { open(link) }
    }

    func chatOpenURL(_ workID: String, files: [ChatArtifact]? = nil, pane: WorkPane? = nil) -> OpenURLAction {
        OpenURLAction { url in
            // Resolve only to an ID the daemon supplied for this exact row.
            // The link itself never grants access to a filesystem path.
            if let pane, let files, let file = ChatArtifact.match(url, in: files) {
                pane.openArtifacts(for: workID, file: file)
                return .handled
            }
            guard let web = SafeURL.web(url.absoluteString), web.user == nil, web.password == nil else { return .discarded }
            guard SafeURL.isLocalAddress(web) else { return .systemAction }
            guard let target = SafeURL.preview(web.absoluteString) else { return .discarded }
            if workID.contains(":") || self.work(workID)?.isRemote == true {
                (pane ?? self.pane(for: workID)).openLivePreview(for: workID, target: target)
            } else {
                Task {
                    do {
                        let preview = try await self.client.chatPreview(workID, url: target)
                        NSWorkspace.shared.open(preview)
                    } catch {
                        self.error = "Couldn’t open this preview. \(error.localizedDescription)"
                    }
                }
            }
            return .handled
        }
    }
}
