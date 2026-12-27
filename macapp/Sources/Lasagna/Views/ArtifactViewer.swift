import AppKit
import SwiftUI

struct ArtifactViewer: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let file: ChatArtifact
    let back: () -> Void
    @State private var source = false
    @State private var phone = false
    @State private var revision = 0
    @State private var loaded: LoadedPreview?
    @State private var saveError: String?

    private struct PreviewRequest: Hashable {
        let workID: String
        let file: ChatArtifact
        let offline: Bool
        let html: Bool
        let revision: Int
    }

    private struct LoadedPreview {
        let request: PreviewRequest
        let result: Result<Data, Error>
    }

    private var kind: ArtifactKind { ArtifactKind(file) }
    private var name: String { file.name.isEmpty ? "Artifact" : file.name }
    private var showingSource: Bool { kind.supportsSource && source }
    private var showingHTML: Bool { kind == .html && !showingSource }
    private var canPreview: Bool { file.canFetch && kind != .unsupported }

    var body: some View {
        let request = PreviewRequest(workID: work.id, file: file, offline: work.isOffline,
                                     html: showingHTML, revision: revision)
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: Theme.small) {
                header
                if let saveError { ErrorText(saveError) }
                if kind.supportsSource { controls }
                if showingHTML {
                    Label("Static HTML · Scripts disabled", systemImage: "shield")
                        .font(Theme.meta)
                        .foregroundStyle(Palette.muted)
                }
            }
            .padding(Theme.medium)
            Divider()
            preview(request)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .task(id: request) { await load(request) }
    }

    private var header: some View {
        HStack(spacing: Theme.small) {
            IconButton(symbol: "chevron.left", help: "Back to artifacts", action: back)
            VStack(alignment: .leading, spacing: 2) {
                Text(file.title.nonEmpty ?? name)
                    .font(Theme.title)
                    .foregroundStyle(Palette.text)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .help(name)
                Text((file.title.nonEmpty == nil ? "" : name + " · ") + (work.node ?? "This Mac"))
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            IconButton(symbol: "arrow.clockwise", help: "Refresh preview", action: refresh)
                .disabled(work.isOffline || !canPreview)
            ArtifactDownloadButton(file: file, workID: work.id) { saveError = $0 }
                .disabled(work.isOffline)
        }
    }

    @ViewBuilder
    private var controls: some View {
        if showingHTML {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Theme.small) {
                    modePicker.fixedSize()
                    viewportPicker.fixedSize()
                }
                VStack(alignment: .leading, spacing: Theme.small) {
                    modePicker
                    viewportPicker
                }
            }
        } else {
            modePicker.fixedSize()
        }
    }

    private var modePicker: some View {
        Picker("Artifact view", selection: $source) {
            Text("Preview").tag(false)
            Text("Source").tag(true)
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .controlSize(.small)
    }

    private var viewportPicker: some View {
        Picker("Preview viewport", selection: $phone) {
            Text("Desktop").tag(false)
            Text("Phone").tag(true)
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .controlSize(.small)
        .help("Desktop fits the pane. Phone uses a 390-point viewport.")
    }

    @ViewBuilder
    private func preview(_ request: PreviewRequest) -> some View {
        if request.offline {
            status("\(work.node.nonEmpty ?? "The machine") is offline", symbol: "icloud.slash",
                   detail: "Preview resumes when the machine reconnects.")
        } else if !file.canFetch {
            status("Artifact unavailable", symbol: "doc")
        } else if kind == .unsupported {
            status("Preview unavailable", symbol: "doc", detail: "Download the artifact to view this file.")
        } else if let loaded, loaded.request == request {
            switch loaded.result {
            case .success(let bytes):
                ArtifactRenderer(kind: kind, bytes: bytes, source: showingSource, phone: showingHTML && phone)
                    .id(showingSource)
                    .id(request)
            case .failure(let error):
                status("Couldn’t load preview", symbol: "exclamationmark.circle",
                       detail: error.localizedDescription, retry: true)
            }
        } else {
            ProgressView("Loading preview…")
                .controlSize(.small)
                .font(Theme.meta)
        }
    }

    private func status(_ title: String, symbol: String, detail: String? = nil, retry: Bool = false) -> some View {
        VStack(spacing: Theme.small) {
            Image(systemName: symbol)
                .font(.system(size: 23))
                .foregroundStyle(Palette.muted)
                .accessibilityHidden(true)
            Text(title)
                .font(Theme.title)
                .foregroundStyle(Palette.text)
            if let detail {
                Text(detail)
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                    .textSelection(.enabled)
            }
            if retry {
                Button("Retry", action: refresh)
                    .buttonStyle(LasagnaButton(kind: .secondary))
            }
        }
        .multilineTextAlignment(.center)
        .padding(Theme.large)
    }

    private func refresh() { revision &+= 1 }

    @MainActor
    private func load(_ request: PreviewRequest) async {
        guard !Task.isCancelled else { return }
        loaded = nil
        guard canPreview, !request.offline, store.work(request.workID)?.isOffline != true else { return }
        do {
            let bytes = try await store.client.artifactPreview(request.file, workID: request.workID, html: request.html)
            try Task.checkCancellation()
            loaded = LoadedPreview(request: request, result: .success(bytes))
        } catch {
            if !Task.isCancelled {
                loaded = LoadedPreview(request: request, result: .failure(error))
            }
        }
    }
}

struct ArtifactDownloadButton: View {
    @Environment(AppStore.self) private var store
    let file: ChatArtifact
    let workID: String
    var onError: ((String?) -> Void)? = nil
    @State private var saving = false
    @State private var saveError: String?

    private var name: String { file.name.isEmpty ? "Artifact" : file.name }
    private var offline: Bool { store.work(workID)?.isOffline == true }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button(saving ? "Downloading…" : "Download…", action: save)
                .buttonStyle(LasagnaButton(kind: .secondary))
                .disabled(saving || offline || !file.canFetch)
                .fixedSize()
                .accessibilityLabel(saving ? "Downloading \(name)" : "Download \(name)")
            if let saveError { ErrorText(saveError) }
        }
    }

    private func save() {
        guard !saving, !offline, file.canFetch else { return }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = SafeFile.remoteName(name) ?? "Artifact-\(file.id.prefix(8))"
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let destination = panel.url else { return }
        saving = true
        report(nil)
        Task {
            defer { saving = false }
            guard !offline else {
                report("Couldn’t download \(name). The machine is offline.")
                return
            }
            do {
                let bytes = try await store.client.chatArtifact(file, workID: workID, download: true)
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
                report("Couldn’t download \(name). \(error.localizedDescription)")
            }
        }
    }

    private func report(_ error: String?) {
        if let onError {
            onError(error)
        } else {
            saveError = error
        }
    }
}
