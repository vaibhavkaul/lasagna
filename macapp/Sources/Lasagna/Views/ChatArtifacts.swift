import AppKit
import ImageIO
import SwiftUI

private struct ChatArtifactWorkID: EnvironmentKey {
    static let defaultValue: String? = nil
}

extension EnvironmentValues {
    var chatArtifactWorkID: String? {
        get { self[ChatArtifactWorkID.self] }
        set { self[ChatArtifactWorkID.self] = newValue }
    }
}

struct ChatArtifacts: View {
    @Environment(\.chatArtifactWorkID) private var workID
    let artifacts: [ChatArtifact]?

    var body: some View {
        if let workID, let artifacts {
            let valid = artifacts.filter(\.canFetch)
            ForEach(valid, id: \.self) { artifact in
                ChatArtifactView(artifact: artifact, workID: workID)
            }
        }
    }
}

private struct ChatArtifactView: View {
    @Environment(AppStore.self) private var store
    let artifact: ChatArtifact
    let workID: String
    @State private var image: CGImage?
    @State private var previewError = false
    @State private var previewVersion = 0
    @State private var saving = false
    @State private var saveError: String?

    private var name: String { artifact.name.isEmpty ? "Artifact" : artifact.name }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let image {
                Image(image, scale: 1, label: Text("Preview of \(name)"))
                    .resizable()
                    .scaledToFit()
                    .frame(maxHeight: 320, alignment: .leading)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
            }
            HStack(spacing: 8) {
                Label(name, systemImage: artifact.canPreview ? "photo" : "doc")
                    .font(.ui(size: 13, weight: .medium))
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .help(name)
                Text(ByteCountFormatter.string(fromByteCount: Int64(artifact.size), countStyle: .file))
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                Spacer(minLength: 0)
                Button("Download…") { save() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .disabled(saving)
                    .accessibilityLabel("Download \(name)")
            }
            if artifact.canPreview && image == nil {
                if previewError {
                    HStack(spacing: 8) {
                        Text("Preview unavailable")
                        Button("Retry preview") { previewVersion &+= 1 }
                            .buttonStyle(LasagnaButton(kind: .quiet))
                    }
                    .font(Theme.meta)
                } else {
                    ProgressView().controlSize(.small).accessibilityLabel("Loading \(name) preview")
                }
            }
            if let saveError { ErrorText(saveError) }
        }
        .padding(10)
        .surface(Palette.card, radius: 10)
        .task(id: previewVersion) {
            guard artifact.canPreview, image == nil else { return }
            previewError = false
            do {
                let bytes = try await store.client.chatArtifact(artifact, workID: workID, download: false)
                let thumbnail = await Task.detached { Self.thumbnail(bytes) }.value
                if !Task.isCancelled {
                    image = thumbnail
                    previewError = thumbnail == nil
                }
            } catch {
                if !Task.isCancelled { previewError = true }
            }
        }
    }

    private nonisolated static func thumbnail(_ bytes: Data) -> CGImage? {
        let options = [
            kCGImageSourceShouldCache: false,
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: 1200,
        ] as CFDictionary
        guard let source = CGImageSourceCreateWithData(bytes as CFData, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, options)
    }

    private func save() {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = SafeFile.remoteName(name) ?? "Artifact-\(artifact.id.prefix(8))"
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let destination = panel.url else { return }
        saving = true
        saveError = nil
        Task {
            defer { saving = false }
            do {
                let bytes = try await store.client.chatArtifact(artifact, workID: workID, download: true)
                let files = FileManager.default
                let staging = try files.url(for: .itemReplacementDirectory, in: .userDomainMask,
                                            appropriateFor: destination, create: true)
                defer { try? files.removeItem(at: staging) }
                let temporary = staging.appendingPathComponent(destination.lastPathComponent)
                try bytes.write(to: temporary)
                try SafeFile.quarantine(temporary)
                if files.fileExists(atPath: destination.path) {
                    _ = try files.replaceItemAt(destination, withItemAt: temporary, options: .usingNewMetadataOnly)
                } else {
                    try files.moveItem(at: temporary, to: destination)
                }
            } catch {
                saveError = "Couldn’t download \(name). \(error.localizedDescription)"
            }
        }
    }
}
