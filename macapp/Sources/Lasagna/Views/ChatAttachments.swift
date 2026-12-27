import ImageIO
import SwiftUI

extension Attachments {
    nonisolated static func thumbnail(_ bytes: Data) -> CGImage? {
        let options = [
            kCGImageSourceShouldCache: false,
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 1200,
        ] as CFDictionary
        guard let source = CGImageSourceCreateWithData(bytes as CFData, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, options)
    }
}

/// The agent and stored drafts still use file references. Only resolve whole
/// tokens backed by this work's metadata, never paths supplied as free text.
struct ChatAttachmentParts {
    var text: String
    var files: [Attachment] = []

    init(_ raw: String, work: Work?) {
        text = raw
        guard raw.contains("attachments/"), let work, let known = work.attachments, !known.isEmpty else { return }
        let prefix = work.folder.nonEmpty.map { $0.hasSuffix("/") ? String($0.dropLast()) : $0 } ?? ""
        let folder = prefix.isEmpty ? "" : "(?:" + NSRegularExpression.escapedPattern(for: prefix + "/") + ")?"
        let pattern = #"(?<!\S)(`?)\#(folder)(attachments/([0-9]+)-[a-zA-Z0-9._-]+\.(?:png|jpg|jpeg|gif|webp|pdf))\1(?=\s|$|[.,!?;:](?:\s|$))"#
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return }
        let source = raw as NSString
        var offset = 0
        var result = ""
        for match in regex.matches(in: raw, range: NSRange(location: 0, length: source.length)) {
            let path = source.substring(with: match.range(at: 2))
            guard let n = Int(source.substring(with: match.range(at: 3))), n > 0,
                  let file = known.first(where: { $0.n == n && $0.path == path }) else { continue }
            files.append(file)
            result += source.substring(with: NSRange(location: offset, length: match.range.location - offset))
            offset = NSMaxRange(match.range)
            if result.hasSuffix(" "), offset < source.length, source.character(at: offset) == 32 { offset += 1 }
        }
        if !files.isEmpty {
            text = (result + source.substring(from: offset)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }

    private static func path(_ file: Attachment, _ work: Work) -> String {
        guard !work.isRemote, let folder = work.folder.nonEmpty else { return file.path }
        return (folder as NSString).appendingPathComponent(file.path)
    }

    static func message(text: String, files: [Attachment], work: Work) -> String {
        guard !files.isEmpty else { return text }
        let paths = files.map { file in
            let ref = path(file, work)
            return ref.hasPrefix("/") || ref.contains(where: \.isWhitespace) ? "`\(ref)`" : ref
        }
        return ([text].filter { !$0.isEmpty } + paths).joined(separator: " ")
    }
}

/// Cache downsampled images only, scoped to one app connection.
@MainActor
final class ChatThumbnails {
    private let images = NSCache<NSString, CGImage>()

    init() {
        images.totalCostLimit = 48 * 1024 * 1024
    }

    private func key(_ id: String, _ file: Attachment) -> NSString {
        "\(id)/\(file.n)/\(file.path)" as NSString
    }

    func image(_ id: String, _ file: Attachment) -> CGImage? {
        images.object(forKey: key(id, file))
    }

    @discardableResult
    func remember(_ data: Data, id: String, file: Attachment) async -> CGImage? {
        guard !file.path.hasSuffix(".pdf"),
              let image = await Task.detached(priority: .userInitiated, operation: {
                  Attachments.thumbnail(data)
              }).value else { return nil }
        images.setObject(image, forKey: key(id, file), cost: image.bytesPerRow * image.height)
        return image
    }
}

struct ChatAttachmentPreview: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let file: Attachment
    var remove: (() -> Void)?
    @State private var image: CGImage?
    @State private var expanded = false
    @State private var failed = false
    @State private var retry = 0

    var body: some View {
        Group {
            if file.path.hasSuffix(".pdf") {
                label("doc.fill")
            } else if let image = image ?? store.thumbnails.image(work.id, file) {
                let picture = Image(decorative: image, scale: 1)
                    .resizable().scaledToFit()
                    .clipShape(RoundedRectangle(cornerRadius: Theme.r(8)))
                if remove != nil {
                    picture.frame(maxWidth: 90, maxHeight: 68)
                        .accessibilityLabel(file.name)
                } else {
                    Button { expanded.toggle() } label: {
                        picture.frame(maxWidth: expanded ? .infinity : 240,
                                      maxHeight: expanded ? 640 : 168, alignment: .trailing)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(file.name)
                    .help(expanded ? "Collapse image" : "Expand image")
                }
            } else if work.isOffline {
                label("icloud.slash")
            } else if failed {
                Button { retry += 1 } label: { label("arrow.clockwise") }
                    .buttonStyle(.plain)
                    .help("Retry image preview")
            } else {
                ProgressView().controlSize(.small).frame(width: 80, height: 60)
            }
        }
        .overlay(alignment: .topTrailing) {
            if let remove {
                Button(action: remove) {
                    Image(systemName: "xmark.circle.fill")
                        .symbolRenderingMode(.palette).foregroundStyle(.white, .black.opacity(0.8))
                        .font(.system(size: 17))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Remove \(file.name)")
                .padding(3)
            }
        }
        .task(id: "\(work.id)/\(file.path)/\(work.isOffline)/\(retry)") {
            image = store.thumbnails.image(work.id, file)
            guard image == nil, !work.isOffline, !file.path.hasSuffix(".pdf") else { return }
            failed = false
            do {
                let bytes = try await store.client.attachmentImage(work.id, file: file)
                try Task.checkCancellation()
                let preview = await store.thumbnails.remember(bytes, id: work.id, file: file)
                try Task.checkCancellation()
                image = preview
                failed = image == nil
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
    }

    private func label(_ symbol: String) -> some View {
        Label(file.name, systemImage: symbol)
            .font(Theme.meta).lineLimit(1).truncationMode(.middle)
            .padding(10).padding(.trailing, remove == nil ? 0 : 20)
            .frame(maxWidth: 220)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
    }
}
