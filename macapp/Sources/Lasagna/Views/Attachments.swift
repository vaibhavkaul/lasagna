import AppKit
import UniformTypeIdentifiers

/// Files attached to a message or a new work, however they come (picked,
/// dropped or pasted): images and PDFs only, read off the main thread.
enum Attachments {
    static let types: [UTType] = [.image, .pdf]

    /// What the clipboard holds to attach: files, or an image as PNG.
    enum Pasted {
        case files([URL])
        case png(Data)
    }

    static func accepts(_ url: URL) -> Bool {
        guard url.isFileURL, let type = UTType(filenameExtension: url.pathExtension) else { return false }
        return types.contains { type.conforms(to: $0) }
    }

    /// The files it accepts, each read whole; one that can't be read is
    /// left out.
    static func load(_ urls: [URL]) async -> [(name: String, data: Data)] {
        let files = urls.filter(accepts)
        guard !files.isEmpty else { return [] }
        return await Task.detached {
            files.compactMap { u in (try? Data(contentsOf: u)).map { (u.lastPathComponent, $0) } }
        }.value
    }

    static func load(_ pasted: Pasted) async -> [(name: String, data: Data)] {
        switch pasted {
        case .files(let urls): return await load(urls)
        case .png(let data): return [("screenshot.png", data)]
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
