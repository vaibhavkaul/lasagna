import CryptoKit
import Foundation

/// A small, disposable cache for saved previews viewed on this Mac. The
/// daemon owns version history. Cache files never become live artifacts.
actor ArtifactPreviewCache {
    struct Scope: Hashable, Sendable {
        let installation: String
        let machineID: String
        let workID: String

        @MainActor
        init?(work: Work, store: AppStore) {
            guard let name = work.node.nonEmpty,
                  let node = store.nodes.first(where: { $0.name == name }), !node.id.isEmpty else { return nil }
            self.init(installation: store.client.config.home.standardizedFileURL.path,
                      machineID: node.id, workID: work.id)
        }

        init(installation: String, machineID: String, workID: String) {
            self.installation = installation
            self.machineID = machineID
            self.workID = workID
        }

        fileprivate var directory: String { ArtifactPreviewCache.key([installation, machineID, workID]) }
    }

    private struct Record: Codable {
        let file: ChatArtifact
        let html: Bool
        let size: Int

        var key: String? { Self.key(file, html: html) }

        static func key(_ file: ChatArtifact, html: Bool) -> String? {
            guard file.canFetch, let revision = file.revision, let savedAt = file.savedAt,
                  file.savedDate != nil else { return nil }
            return ArtifactPreviewCache.key([file.id, String(revision), savedAt, html ? "static" : "original"])
        }

        func accepts(_ count: Int) -> Bool {
            count == size && (html ? (0...12 * 1024 * 1024).contains(count) : count == file.size)
        }
    }

    static let shared = ArtifactPreviewCache(root: FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("com.github.vaibhavkaul.lasagna-artifact-previews-v1", isDirectory: true))

    private static let fileKeys: Set<URLResourceKey> = [.isRegularFileKey, .isDirectoryKey, .isSymbolicLinkKey,
                                                      .fileSizeKey, .contentModificationDateKey]
    private static let maxAge: TimeInterval = 30 * 24 * 60 * 60

    private let root: URL
    private let budget: Int
    private let files = FileManager.default

    init(root: URL, budget: Int = 100 * 1024 * 1024) {
        self.root = root
        self.budget = budget
    }

    static func canFallback(after error: Error) -> Bool {
        switch error as? DaemonError {
        case .unreachable: true
        case .http(let status, _): [502, 503, 504].contains(status)
        default: false
        }
    }

    func bytes(in scope: Scope, file: ChatArtifact, html: Bool) -> Data? {
        guard let folder = directory(for: scope), let key = Record.key(file, html: html),
              let record = record(in: folder, key: key) else { return nil }
        let url = payload(in: folder, key: key)
        guard let data = try? Data(contentsOf: url), record.accepts(data.count),
              html || data.count == file.size else { return nil }
        try? files.setAttributes([.modificationDate: Date()], ofItemAtPath: url.path)
        return data
    }

    @discardableResult
    func store(_ data: Data, in scope: Scope, file: ChatArtifact, html: Bool) -> Bool {
        let record = Record(file: file, html: html, size: data.count)
        guard !Task.isCancelled, let key = record.key, record.accepts(data.count), data.count <= budget,
              let folder = directory(for: scope, create: true) else { return false }
        do {
            try data.write(to: payload(in: folder, key: key), options: .atomic)
            try JSONEncoder().encode(record).write(to: metadata(in: folder, key: key), options: .atomic)
            prune()
            return self.record(in: folder, key: key) != nil
        } catch {
            remove(in: folder, key: key)
            return false
        }
    }

    /// Every cached revision for one artifact, or the newest cached revision
    /// of each artifact when restoring the work's list offline.
    func versions(in scope: Scope, artifactID: String? = nil) -> [ChatArtifact] {
        prune()
        guard let folder = directory(for: scope) else { return [] }
        let found = records(in: folder).map(\.file)
            .filter { artifactID == nil || $0.id == artifactID }
            .sorted { ($0.savedDate ?? .distantPast) > ($1.savedDate ?? .distantPast) }
        var seen = Set<String>()
        return found.filter { file in
            let identity = artifactID == nil ? file.id : "\(file.revision ?? 0)"
            return seen.insert(identity).inserted
        }
    }

    /// An authoritative online history also removes locally cached copies of
    /// versions deleted or evicted on the owning machine.
    func reconcile(_ versions: [ChatArtifact], in scope: Scope, artifactID: String) {
        guard let folder = directory(for: scope) else { return }
        let validKeys = Set(versions.flatMap { file in
            [Record.key(file, html: false), Record.key(file, html: true)].compactMap { $0 }
        })
        for record in records(in: folder) where record.file.id == artifactID {
            guard let key = record.key, !validKeys.contains(key) else { continue }
            remove(in: folder, key: key)
        }
    }

    func discard(_ file: ChatArtifact, in scope: Scope) {
        guard let folder = directory(for: scope) else { return }
        for html in [false, true] {
            if let key = Record.key(file, html: html) { remove(in: folder, key: key) }
        }
    }

    private static func key(_ parts: [String]) -> String {
        // Length prefixes make every tuple unambiguous even for arbitrary work names.
        let framed = parts.map { "\($0.utf8.count):\($0)" }.joined()
        return SHA256.hash(data: Data(framed.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    private func directory(for scope: Scope, create: Bool = false) -> URL? {
        let folder = root.appendingPathComponent(scope.directory, isDirectory: true)
        for url in [root, folder] {
            if create { try? files.createDirectory(at: url, withIntermediateDirectories: false,
                                                   attributes: [.posixPermissions: 0o700]) }
            guard let values = try? url.resourceValues(forKeys: Self.fileKeys),
                  values.isDirectory == true, values.isSymbolicLink != true else { return nil }
        }
        return folder
    }

    private func metadata(in folder: URL, key: String) -> URL { folder.appendingPathComponent(key + ".json") }
    private func payload(in folder: URL, key: String) -> URL { folder.appendingPathComponent(key + ".data") }

    private func children(of folder: URL) -> [URL] {
        (try? files.contentsOfDirectory(at: folder, includingPropertiesForKeys: Array(Self.fileKeys),
                                        options: .skipsHiddenFiles)) ?? []
    }

    private func fileValues(_ url: URL) -> URLResourceValues? {
        guard let values = try? url.resourceValues(forKeys: Self.fileKeys),
              values.isRegularFile == true, values.isSymbolicLink != true else { return nil }
        return values
    }

    private func record(in folder: URL, key: String) -> Record? {
        let index = metadata(in: folder, key: key)
        guard let info = fileValues(index), (info.fileSize ?? .max) <= 128 * 1024,
              let data = try? Data(contentsOf: index),
              let record = try? JSONDecoder().decode(Record.self, from: data), record.key == key,
              let bytes = fileValues(payload(in: folder, key: key)),
              let count = bytes.fileSize, record.accepts(count),
              let date = bytes.contentModificationDate, Date().timeIntervalSince(date) < Self.maxAge else { return nil }
        return record
    }

    private func records(in folder: URL) -> [Record] {
        children(of: folder).filter { $0.pathExtension == "json" }.compactMap { url in
            let key = url.deletingPathExtension().lastPathComponent
            return isKey(key) ? record(in: folder, key: key) : nil
        }
    }

    private func remove(in folder: URL, key: String) {
        for url in [metadata(in: folder, key: key), payload(in: folder, key: key)] where fileValues(url) != nil {
            try? files.removeItem(at: url)
        }
    }

    private func isKey(_ name: String) -> Bool {
        name.utf8.count == 64 && name.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    private func prune() {
        guard let values = try? root.resourceValues(forKeys: Self.fileKeys),
              values.isDirectory == true, values.isSymbolicLink != true else { return }
        var kept: [(folder: URL, key: String, size: Int, date: Date)] = []
        var folders: [URL] = []
        for folder in children(of: root) where isKey(folder.lastPathComponent) {
            guard let values = try? folder.resourceValues(forKeys: Self.fileKeys),
                  values.isDirectory == true, values.isSymbolicLink != true else { continue }
            folders.append(folder)
            for url in children(of: folder) where ["data", "json"].contains(url.pathExtension) {
                let key = url.deletingPathExtension().lastPathComponent
                guard isKey(key), fileValues(url) != nil else { continue }
                guard let bytes = fileValues(payload(in: folder, key: key)), let date = bytes.contentModificationDate,
                      Date().timeIntervalSince(date) < Self.maxAge,
                      let index = fileValues(metadata(in: folder, key: key)) else {
                    remove(in: folder, key: key)
                    continue
                }
                if url.pathExtension == "data" {
                    kept.append((folder, key, (bytes.fileSize ?? 0) + (index.fileSize ?? 0), date))
                }
            }
        }
        var used = 0
        for (position, entry) in kept.sorted(by: { $0.date > $1.date }).enumerated() {
            if position >= 500 || entry.size > budget - used {
                remove(in: entry.folder, key: entry.key)
            } else {
                used += entry.size
            }
        }
        for folder in folders where (try? files.contentsOfDirectory(atPath: folder.path).isEmpty) == true {
            try? files.removeItem(at: folder)
        }
    }
}
