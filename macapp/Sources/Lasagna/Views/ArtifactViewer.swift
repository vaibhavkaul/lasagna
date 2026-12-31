import AppKit
import SwiftUI

struct ArtifactViewer: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let file: ChatArtifact
    let back: () -> Void
    @State private var source = false
    @State private var phone = false
    @State private var refreshCount = 0
    @State private var historyCount = 0
    @State private var history: [ChatArtifact]?
    @State private var historyError: String?
    @State private var hasHistory = true
    @State private var selection: VersionChoice
    @State private var comparison: Int?
    @State private var showingComparison = false
    @State private var loaded: LoadedPreview?
    @State private var original: OriginalHTML?
    @State private var running: OriginalHTML?
    @State private var savingVersion = false
    @State private var deletingVersion = false
    @State private var askDelete = false
    @State private var actionError: String?

    private enum VersionChoice: Hashable {
        case live
        case saved(Int)
    }

    private struct PreviewRequest: Hashable {
        let workID: String
        let file: ChatArtifact
        let offline: Bool
        let cacheScope: ArtifactPreviewCache.Scope?
        let html: Bool
        let refresh: Int
    }

    private struct HistoryRequest: Hashable {
        let workID: String
        let offline: Bool
        let cacheScope: ArtifactPreviewCache.Scope?
        let refresh: Int
        let chatRevision: Int
    }

    private enum PreviewResult {
        case data(Data, copy: CachedCopy?)
        case offline
        case failed(String)
    }

    private enum CachedCopy: String {
        case available = "Cached on this Mac"
        case offline = "Offline copy on this Mac"
    }

    private struct LoadedPreview {
        let request: PreviewRequest
        let result: PreviewResult
    }

    private struct OriginalHTML {
        let request: PreviewRequest
        let html: String
    }

    init(work: Work, file: ChatArtifact, back: @escaping () -> Void) {
        self.work = work
        self.file = file
        self.back = back
        _selection = State(initialValue: file.revision.map(VersionChoice.saved) ?? .live)
    }

    private var versions: [ChatArtifact] {
        history ?? (file.revision == nil ? [] : [file])
    }

    private var savedOnly: Bool {
        history?.first.map { $0.savedOnly == true } ?? (file.savedOnly == true)
    }

    private var displayedFile: ChatArtifact? {
        if showingComparison, let comparison {
            return versions.first { $0.revision == comparison }
        }
        switch selection {
        case .live: return savedOnly ? nil : file.liveFile
        case .saved(let revision): return versions.first { $0.revision == revision }
        }
    }

    private var savedSelection: Int? {
        if case .saved(let revision) = selection { return revision }
        return nil
    }

    private var name: String { file.name.isEmpty ? "Artifact" : file.name }
    private var updatingHistory: Bool { savingVersion || deletingVersion }
    private var cacheScope: ArtifactPreviewCache.Scope? { .init(work: work, store: store) }

    var body: some View {
        let file = displayedFile
        let kind = file.map(ArtifactKind.init)
        let showingSource = kind?.supportsSource == true && source
        let showingHTML = kind == .html && !showingSource
        let scope = cacheScope
        let request = file.map {
            PreviewRequest(workID: work.id, file: $0, offline: work.isOffline, cacheScope: scope,
                           html: showingHTML, refresh: refreshCount)
        }
        let originalRequest = file.flatMap { selected -> PreviewRequest? in
            guard !work.isRemote, !work.isOffline, kind == .html, selected.canFetch,
                  selected.revision == nil || (1...ArtifactInteractiveSource.maxBytes).contains(selected.size) else { return nil }
            return PreviewRequest(workID: work.id, file: selected, offline: false, cacheScope: nil,
                                  html: false, refresh: refreshCount)
        }
        let historyRequest = HistoryRequest(workID: work.id, offline: work.isOffline, cacheScope: scope,
                                            refresh: historyCount, chatRevision: store.thread(work.id).revision)
        let playing = running.flatMap { $0.request == originalRequest ? $0 : nil }
        let ready = original.flatMap { $0.request == originalRequest ? $0 : nil }

        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: Theme.small) {
                header(file)
                historyControls
                if comparison != nil, let savedSelection { comparisonControls(savedSelection) }
                if let historyError { ErrorText(historyError) }
                if let actionError { ErrorText(actionError) }
                if playing == nil, let kind, kind.supportsSource {
                    controls(showingHTML: showingHTML, ready: ready)
                }
                if playing == nil, showingHTML {
                    Label("Static HTML · Scripts disabled", systemImage: "shield")
                        .font(Theme.meta)
                        .foregroundStyle(Palette.muted)
                }
            }
            .padding(Theme.medium)
            Divider()
            Group {
                if let playing, let file {
                    InteractiveArtifactBrowser(work: work, file: file, html: playing.html, onClose: { running = nil }, phone: $phone)
                        .id(playing.request)
                } else {
                    preview(request, kind: kind, showingSource: showingSource)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .task(id: historyRequest) { await loadHistory(historyRequest) }
        .task(id: request) { await load(request) }
        .task(id: originalRequest) { await loadOriginal(originalRequest) }
        .onChange(of: originalRequest) { running = nil }
        .confirmationDialog("Delete saved version?", isPresented: $askDelete, presenting: file) { selected in
            Button("Delete Version", role: .destructive) { deleteVersion(selected) }
        } message: { selected in
            Text("\(versionTitle(selected)) will be deleted from \(work.node.nonEmpty ?? "this Mac").")
        }
    }

    private func header(_ selected: ChatArtifact?) -> some View {
        HStack(spacing: Theme.small) {
            IconButton(symbol: "chevron.left", help: "Back to artifacts", action: back)
            VStack(alignment: .leading, spacing: 2) {
                Text(file.title.nonEmpty ?? name)
                    .font(Theme.title)
                    .foregroundStyle(Palette.text)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .help(name)
                Text((file.title.nonEmpty == nil ? "" : name + " · ") + (work.node.nonEmpty ?? "This Mac"))
                    .font(Theme.meta)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            IconButton(symbol: "arrow.clockwise", help: "Refresh artifact and history", action: refresh)
                .disabled(work.isOffline)
            if let selected {
                ArtifactDownloadButton(file: selected, workID: work.id) { actionError = $0 }
                    .disabled(work.isOffline)
            }
        }
    }

    @ViewBuilder
    private var historyControls: some View {
        if hasHistory || !versions.isEmpty {
            HStack(spacing: Theme.small) {
                if displayedFile != nil || !versions.isEmpty {
                    Picker("Artifact version", selection: Binding(get: { selection }, set: choose)) {
                        if !savedOnly { Text("Live").tag(VersionChoice.live) }
                        ForEach(versions, id: \.revision) { version in
                            if let revision = version.revision { Text(versionTitle(version)).tag(VersionChoice.saved(revision)) }
                        }
                    }
                    .labelsHidden()
                    .controlSize(.small)
                }
                Spacer(minLength: 0)
                if !savedOnly, hasHistory {
                    Button(savingVersion ? "Saving…" : "Save Version", action: saveVersion)
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .disabled(work.isOffline || updatingHistory)
                        .fixedSize()
                }
                if versions.count > 1 || displayedFile?.revision != nil {
                    Menu {
                        if versions.count > 1 {
                            Button(comparison == nil ? "Compare Versions" : "Stop Comparing", action: toggleCompare)
                        }
                        if displayedFile?.revision != nil {
                            Button("Delete Version…", role: .destructive) { askDelete = true }
                                .disabled(work.isOffline || updatingHistory)
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .accessibilityLabel("Version actions")
                    }
                    .menuStyle(.borderlessButton)
                    .fixedSize()
                    .help("Version actions")
                }
            }
            Text("Up to 10 versions per artifact · 100 MiB per task")
                .font(Theme.meta)
                .foregroundStyle(Palette.muted)
        }
    }

    private func comparisonControls(_ first: Int) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Theme.small) {
                comparePicker(first).fixedSize()
                compareSwitch(first).fixedSize()
            }
            VStack(alignment: .leading, spacing: Theme.small) {
                comparePicker(first)
                compareSwitch(first)
            }
        }
    }

    private func comparePicker(_ first: Int) -> some View {
        Picker("Compare with", selection: $comparison) {
            ForEach(versions.filter { $0.revision != first }, id: \.revision) { other in
                Text(versionTitle(other)).tag(other.revision)
            }
        }
        .controlSize(.small)
    }

    private func compareSwitch(_ first: Int) -> some View {
        Picker("Comparison preview", selection: $showingComparison) {
            Text("Version \(first)").tag(false)
            if let comparison { Text("Version \(comparison)").tag(true) }
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .controlSize(.small)
    }

    private func controls(showingHTML: Bool, ready: OriginalHTML?) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Theme.small) {
                modePicker.fixedSize()
                if showingHTML { viewportPicker.fixedSize() }
                if let ready { runButton(ready).fixedSize() }
            }
            VStack(alignment: .leading, spacing: Theme.small) {
                modePicker
                if showingHTML { viewportPicker }
                if let ready { runButton(ready) }
            }
        }
    }

    private func runButton(_ ready: OriginalHTML) -> some View {
        Button { running = ready } label: {
            Label("Run", systemImage: "play.fill")
        }
        .buttonStyle(LasagnaButton(kind: .secondary))
        .help("Run this local HTML with scripts enabled")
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
    private func preview(_ request: PreviewRequest?, kind: ArtifactKind?, showingSource: Bool) -> some View {
        if let request, let kind {
            if !request.file.canFetch {
                status("Artifact unavailable", symbol: "doc")
            } else if kind == .unsupported {
                status("Preview unavailable", symbol: "doc", detail: "Download the artifact to view this file.")
            } else if let loaded, loaded.request == request {
                switch loaded.result {
                case .data(let bytes, let copy):
                    VStack(spacing: 0) {
                        if let copy {
                            Label(copy.rawValue, systemImage: "internaldrive")
                                .font(Theme.meta)
                                .foregroundStyle(Palette.muted)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, Theme.medium)
                                .padding(.vertical, Theme.small)
                        }
                        ArtifactRenderer(kind: kind, bytes: bytes, source: showingSource, phone: request.html && phone)
                            .id(request)
                    }
                case .offline:
                    status("\(work.node.nonEmpty ?? "The machine") is offline", symbol: "icloud.slash",
                           detail: "This preview will be available when the machine reconnects.")
                case .failed(let detail):
                    status("Couldn’t load preview", symbol: "exclamationmark.circle", detail: detail, retry: true)
                }
            } else {
                ProgressView("Loading preview…").controlSize(.small).font(Theme.meta)
            }
        } else {
            status("Artifact unavailable", symbol: "doc", detail: "There are no saved versions to show.")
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

    private func versionTitle(_ version: ChatArtifact) -> String {
        let title = "Version \(version.revision ?? 0)"
        guard let date = version.savedDate else { return title }
        return title + " · " + date.formatted(date: .abbreviated, time: .shortened)
    }

    private func refresh() {
        refreshCount &+= 1
        historyCount &+= 1
    }

    private func choose(_ choice: VersionChoice) {
        selection = choice
        running = nil
        showingComparison = false
        if choice == .live || savedSelection == comparison { comparison = nil }
    }

    private func toggleCompare() {
        running = nil
        showingComparison = false
        if comparison != nil {
            comparison = nil
        } else if let first = savedSelection ?? versions.first?.revision {
            selection = .saved(first)
            comparison = versions.first { $0.revision != first }?.revision
        }
    }

    private func updateVersions(_ versions: [ChatArtifact]) {
        history = versions
        if let savedSelection, !versions.contains(where: { $0.revision == savedSelection }) {
            if let first = versions.first?.revision {
                choose(.saved(first))
            } else {
                choose(.live)
            }
        } else if selection == .live, savedOnly,
                  let first = versions.first?.revision {
            choose(.saved(first))
        }
        if let comparison, !versions.contains(where: { $0.revision == comparison }) {
            self.comparison = nil
            showingComparison = false
        }
    }

    @MainActor
    private func loadHistory(_ request: HistoryRequest) async {
        guard !updatingHistory else { return }
        if request.offline {
            _ = await restoreCachedVersions(request)
            guard !Task.isCancelled else { return }
            historyError = nil
            return
        }

        do {
            if history != nil { try await Task.sleep(for: .milliseconds(250)) }
            guard store.work(request.workID)?.isOffline != true else { return }
            let versions = try await store.client.artifactVersions(file, workID: request.workID)
            guard !Task.isCancelled, !updatingHistory else { return }
            updateVersions(versions)
            hasHistory = true
            historyError = nil
            if let scope = request.cacheScope {
                await ArtifactPreviewCache.shared.reconcile(versions, in: scope, artifactID: file.id)
            }
        } catch {
            guard !Task.isCancelled, !updatingHistory else { return }
            if (error as? DaemonError)?.status == 404 {
                hasHistory = false
                historyError = nil
            } else if ArtifactPreviewCache.canFallback(after: error), await restoreCachedVersions(request) {
                historyError = nil
            } else {
                guard !Task.isCancelled else { return }
                historyError = "Couldn’t load saved versions. \(error.localizedDescription)"
            }
        }
    }

    @MainActor
    private func restoreCachedVersions(_ request: HistoryRequest) async -> Bool {
        guard let scope = request.cacheScope else { return false }
        let cached = await ArtifactPreviewCache.shared.versions(in: scope, artifactID: file.id)
        guard !Task.isCancelled, !updatingHistory, let newest = cached.first?.revision else { return false }
        var known = Set<Int>()
        let combined = (cached + versions).filter { version in
            guard let revision = version.revision else { return false }
            return known.insert(revision).inserted
        }.sorted { ($0.revision ?? 0) > ($1.revision ?? 0) }
        if selection == .live { choose(.saved(newest)) }
        updateVersions(combined)
        return true
    }

    @MainActor
    private func saveVersion() {
        guard !savedOnly, !updatingHistory, !work.isOffline, store.work(work.id)?.isOffline != true else { return }
        savingVersion = true
        actionError = nil
        Task {
            defer {
                savingVersion = false
                historyCount &+= 1
            }
            do {
                var live = file.liveFile
                live.savedOnly = nil
                let saved = try await store.client.saveArtifactVersion(live, workID: work.id)
                updateVersions([saved] + versions.filter { $0.revision != saved.revision })
                if let revision = saved.revision { choose(.saved(revision)) }
            } catch {
                actionError = "Couldn’t save version. \(error.localizedDescription)"
            }
        }
    }

    @MainActor
    private func deleteVersion(_ selected: ChatArtifact) {
        guard !updatingHistory, !work.isOffline, store.work(work.id)?.isOffline != true else { return }
        deletingVersion = true
        actionError = nil
        running = nil
        let scope = cacheScope
        Task {
            defer {
                deletingVersion = false
                historyCount &+= 1
            }
            do {
                try await store.client.deleteArtifactVersion(selected, workID: work.id)
                updateVersions(versions.filter { $0.revision != selected.revision })
                if let scope { await ArtifactPreviewCache.shared.discard(selected, in: scope) }
            } catch {
                actionError = "Couldn’t delete version. \(error.localizedDescription)"
            }
        }
    }

    @MainActor
    private func load(_ request: PreviewRequest?) async {
        guard !Task.isCancelled else { return }
        loaded = nil
        guard let request, request.file.canFetch, ArtifactKind(request.file) != .unsupported else { return }
        let result = await fetchPreview(request)
        guard !Task.isCancelled else { return }
        loaded = LoadedPreview(request: request, result: result)
    }

    @MainActor
    private func fetchPreview(_ request: PreviewRequest) async -> PreviewResult {
        let cache = ArtifactPreviewCache.shared
        let file = request.file
        let offline = request.offline || store.work(request.workID)?.isOffline == true
        if offline {
            if let scope = request.cacheScope,
               let bytes = await cache.bytes(in: scope, file: file, html: request.html) {
                return .data(bytes, copy: .offline)
            }
            return .offline
        }
        do {
            let bytes = try await store.client.artifactPreview(file, workID: request.workID, html: request.html)
            if !Task.isCancelled, let scope = request.cacheScope, file.revision != nil {
                let cached = await cache.store(bytes, in: scope, file: file, html: request.html)
                return .data(bytes, copy: cached ? .available : nil)
            }
            return .data(bytes, copy: nil)
        } catch {
            if ArtifactPreviewCache.canFallback(after: error), let scope = request.cacheScope,
               let bytes = await cache.bytes(in: scope, file: file, html: request.html) {
                return .data(bytes, copy: .offline)
            }
            return .failed(error.localizedDescription)
        }
    }

    @MainActor
    private func loadOriginal(_ request: PreviewRequest?) async {
        guard !Task.isCancelled else { return }
        original = nil
        guard let request, store.work(request.workID)?.isOffline != true,
              store.work(request.workID)?.isRemote != true else { return }
        do {
            let bytes = try await store.client.artifactPreview(request.file, workID: request.workID, html: false)
            guard !Task.isCancelled, let html = ArtifactInteractiveSource.html(bytes) else { return }
            original = OriginalHTML(request: request, html: html)
        } catch {
            // Static Preview and Source each report their own load failures.
        }
    }
}

/// The browser only receives explicit, bounded original HTML. Static preview
/// bytes are never passed through this path.
enum ArtifactInteractiveSource {
    static let maxBytes = 2 * 1024 * 1024

    static func html(_ bytes: Data) -> String? {
        guard (1...maxBytes).contains(bytes.count), let html = String(data: bytes, encoding: .utf8),
              !html.utf8.contains(0) else { return nil }
        return html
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
