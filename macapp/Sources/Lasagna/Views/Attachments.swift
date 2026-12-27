import AppKit
import UniformTypeIdentifiers

/// Files attached to a message or a new work, however they come (picked,
/// dropped or pasted): supported images and PDFs, read off the main thread.
enum Attachments {
    static let types: [UTType] = [.png, .jpeg, .gif, .webP, .pdf]
    static let maxBytes = 20 * 1024 * 1024

    struct Batch {
        var files: [(name: String, data: Data)] = []
        var errors: [String] = []
    }

    /// What the clipboard holds to attach: files, or an image as PNG.
    enum Pasted {
        case files([URL])
        case png(Data)
    }

    static func accepts(_ url: URL) -> Bool {
        guard url.isFileURL, let type = UTType(filenameExtension: url.pathExtension) else { return false }
        return types.contains { type.conforms(to: $0) }
    }

    static func load(_ urls: [URL]) async -> [(name: String, data: Data)] {
        await read(.files(urls)).files
    }

    static func load(_ pasted: Pasted) async -> [(name: String, data: Data)] {
        await read(pasted).files
    }

    static func read(_ pasted: Pasted) async -> Batch {
        return await Task.detached {
            var batch = Batch()
            switch pasted {
            case .files(let urls):
                for url in urls where accepts(url) {
                    let name = url.lastPathComponent
                    do {
                        let values = try url.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey])
                        guard values.isRegularFile == true else {
                            batch.errors.append("Couldn’t read \(name).")
                            continue
                        }
                        if let size = values.fileSize, size > maxBytes {
                            batch.errors.append("\(name) exceeds 20 MB.")
                            continue
                        }
                        let file = try FileHandle(forReadingFrom: url)
                        defer { try? file.close() }
                        let data = try file.read(upToCount: maxBytes + 1) ?? Data()
                        add(name: name, data: data, to: &batch)
                    } catch {
                        batch.errors.append("Couldn’t read \(name).")
                    }
                }
            case .png(let data):
                add(name: "screenshot.png", data: data, to: &batch)
            }
            return batch
        }.value
    }

    private static func add(name: String, data: Data, to batch: inout Batch) {
        if data.isEmpty {
            batch.errors.append("\(name) is empty.")
        } else if data.count > maxBytes {
            batch.errors.append("\(name) exceeds 20 MB.")
        } else {
            batch.files.append((name, data))
        }
    }

    /// Something on the clipboard to attach, or nil. Files are only named
    /// here; load reads them.
    static func pasted() -> Pasted? {
        let pb = NSPasteboard.general
        if let urls = pb.readObjects(forClasses: [NSURL.self]) as? [URL] {
            let files = urls.filter(accepts)
            if !files.isEmpty { return .files(files) }
        }
        if let data = pb.data(forType: .png) { return .png(data) }
        if let tiff = pb.data(forType: .tiff), let rep = NSBitmapImageRep(data: tiff),
           let png = rep.representation(using: .png, properties: [:]) {
            return .png(png)
        }
        return nil
    }
}
