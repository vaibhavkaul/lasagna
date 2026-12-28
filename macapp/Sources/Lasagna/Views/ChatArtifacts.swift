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
            ForEach(artifacts.filter(\.canShow), id: \.self) { artifact in
                if let url = artifact.webLink {
                    ArtifactLink(file: artifact, url: url)
                } else {
                    ChatArtifactView(artifact: artifact, workID: workID)
                }
            }
        }
    }
}

struct ArtifactLink: View {
    let file: ChatArtifact
    let url: URL

    var body: some View {
        SwiftUI.Link(destination: url) {
            HStack(spacing: Theme.medium) {
                Image(systemName: "globe").foregroundStyle(Palette.primary)
                VStack(alignment: .leading, spacing: 4) {
                    Text(file.title.nonEmpty ?? url.host ?? "Open link")
                        .font(Theme.title).lineLimit(1)
                    Text(url.absoluteString).font(Theme.meta).foregroundStyle(Palette.muted)
                        .lineLimit(1).truncationMode(.tail)
                }
                Spacer()
                Image(systemName: "arrow.up.right")
            }
            .padding(Theme.medium)
            .surface(Palette.card, radius: 10)
        }
        .buttonStyle(.plain)
        .help("Open in browser — " + url.absoluteString)
    }
}

private struct ChatArtifactView: View {
    @Environment(AppStore.self) private var store
    let artifact: ChatArtifact
    let workID: String
    @State private var image: CGImage?
    @State private var previewError = false
    @State private var previewVersion = 0
    @Environment(WorkPane.self) private var injectedPane: WorkPane?
    private var kind: ArtifactKind { ArtifactKind(artifact) }

    private func open() {
        (injectedPane ?? store.main).openArtifacts(for: workID, file: artifact)
    }

    private var name: String { artifact.name.isEmpty ? "Artifact" : artifact.name }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let image {
                Image(image, scale: 1, label: Text("Preview of \(name)"))
                    .resizable()
                    .scaledToFit()
                    .frame(maxHeight: 320, alignment: .leading)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                    .onTapGesture(perform: open)
            }
            HStack(spacing: 8) {
                Label(artifact.displayName, systemImage: kind.symbol)
                    .font(.ui(size: 13, weight: .medium))
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .help(name)
                Text(artifact.revision.map { "Version \($0)" }
                     ?? ByteCountFormatter.string(fromByteCount: Int64(artifact.size), countStyle: .file))
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                Spacer(minLength: 0)
                if kind != .unsupported && store.work(workID) != nil {
                    Button("Preview", action: open)
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .accessibilityLabel("Preview \(name)")
                }
                ArtifactDownloadButton(file: artifact, workID: workID)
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
        }
        .padding(10)
        .surface(Palette.card, radius: 10)
        .task(id: previewVersion) {
            guard artifact.canPreview, image == nil else { return }
            previewError = false
            do {
                let bytes = try await store.client.chatArtifact(artifact, workID: workID, download: false)
                let thumbnail = await Task.detached { Attachments.thumbnail(bytes) }.value
                if !Task.isCancelled {
                    image = thumbnail
                    previewError = thumbnail == nil
                }
            } catch {
                if !Task.isCancelled { previewError = true }
            }
        }
    }
}
