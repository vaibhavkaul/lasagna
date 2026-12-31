import SwiftUI

/// Keep the work mounted when a narrow window needs all its space for a file.
/// Opening a preview leaves the window's previous Details preference intact.
struct WorkArea: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let pane: WorkPane
    let detailsWidth: Double

    static func previewWidth(available: Double, preferred: Double) -> Double? {
        let room = available - 460
        return room >= PaneWidth.artifacts.min ? min(room, preferred) : nil
    }

    var body: some View {
        @Bindable var store = store
        let artifacts = pane.artifactWorkID == work.id
        GeometryReader { geometry in
            let width = Self.previewWidth(available: geometry.size.width, preferred: store.artifactWidth)
            let covered = artifacts && width == nil
            HStack(spacing: 0) {
                WorkView(work: work)
                    .disabled(covered)
                    .opacity(covered ? 0 : 1)
                    .allowsHitTesting(!covered)
                    .accessibilityHidden(covered)
                if !artifacts && pane.showDetails && store.use.show.results {
                    ResizeHandle(width: $store.detailsWidth, pane: .details, direction: -1)
                    inspector(artifacts: false)
                        .frame(width: detailsWidth)
                }
            }
            .padding(.trailing, artifacts ? width ?? 0 : 0)
            .overlay(alignment: .trailing) {
                if artifacts {
                    HStack(spacing: 0) {
                        if !covered {
                            ResizeHandle(width: $store.artifactWidth, pane: .artifacts, direction: -1)
                        }
                        inspector(artifacts: true, covered: covered)
                    }
                    .frame(width: width ?? geometry.size.width)
                }
            }
        }
    }

    private func inspector(artifacts: Bool, covered: Bool = false) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: Theme.small) {
                if store.use.show.results {
                    Picker("Task inspector", selection: Binding(get: { artifacts }, set: { show in
                        if show { pane.openArtifacts(for: work.id) }
                        else { pane.toggleDetails(for: work.id) }
                    })) {
                        Text("Details").tag(false)
                        Text("Artifacts").tag(true)
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .frame(maxWidth: 230)
                } else {
                    Label("Artifacts", systemImage: "doc.on.doc").font(Theme.title)
                }
                if artifacts {
                    Spacer(minLength: 0)
                    IconButton(symbol: "xmark", help: "Close Artifacts") { pane.closeArtifacts() }
                }
            }
            .padding(.horizontal, Theme.medium)
            .padding(.leading, covered && (pane.isPopout || store.sidebarCollapsed) ? 72 : 0)
            .frame(height: Theme.topBar)
            if artifacts {
                Divider()
                ArtifactContent(work: work, pane: pane)
            } else {
                RightPanel(work: work).equatable()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(Palette.canvas)
    }
}

/// The file or running app that's open, or the list of the task's files.
private struct ArtifactContent: View {
    let work: Work
    let pane: WorkPane

    var body: some View {
        if let target = pane.liveTarget {
            LiveAppPane(work: work, target: target) { pane.openArtifacts(for: work.id) }.id(target)
        } else if let file = pane.selectedArtifact {
            ArtifactViewer(work: work, file: file) { pane.openArtifacts(for: work.id) }.id(file)
        } else {
            ArtifactList(work: work) { pane.openArtifacts(for: work.id, file: $0) }
        }
    }
}

/// An agent's files beside its chat in the workshop.
struct ArtifactPanel: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Label("Artifacts", systemImage: "doc.on.doc").font(Theme.title)
                Spacer(minLength: 0)
                IconButton(symbol: "xmark", help: "Close Artifacts") { store.main.closeArtifacts() }
            }
            .padding(.horizontal, Theme.medium).frame(height: 44)
            Divider()
            ArtifactContent(work: work, pane: store.main)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .background(Palette.canvas)
    }
}

struct ArtifactList: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let open: (ChatArtifact) -> Void
    @State private var index: ArtifactIndex?
    @State private var failed = false
    @State private var refresh = 0
    @State private var cachedFiles: [ChatArtifact] = []
    @State private var cachedScope: ArtifactPreviewCache.Scope?

    /// Older daemons and offline works still have the files in loaded turns.
    static func files(in items: [ChatItem]) -> [ChatArtifact] {
        var seen = Set<String>()
        return items.reversed().flatMap { item in
            (item.calls ?? []).flatMap { $0.artifacts ?? [] } + (item.artifacts ?? [])
        }.filter { $0.canShow && seen.insert($0.id).inserted }
    }

    private struct Request: Equatable {
        var offline: Bool
        var refresh: Int
        var revision: Int
    }

    private struct CacheRequest: Equatable {
        var offline: Bool
        var refresh: Int
        var scope: ArtifactPreviewCache.Scope?
    }

    var body: some View {
        let thread = store.thread(work.id)
        let request = Request(offline: work.isOffline, refresh: refresh, revision: thread.revision)
        let scope = ArtifactPreviewCache.Scope(work: work, store: store)
        let cacheRequest = CacheRequest(offline: work.isOffline, refresh: refresh, scope: scope)
        let fallback = work.isOffline || failed
        let cached = fallback && scope == cachedScope ? cachedFiles : []
        let indexed = index?.artifacts ?? Self.files(in: thread.items)
        let files = cached + indexed.filter { file in !cached.contains { $0.id == file.id } }
        VStack(spacing: 0) {
            HStack {
                Label(work.node.nonEmpty ?? "This Mac", systemImage: work.isRemote ? "server.rack" : "laptopcomputer")
                    .lineLimit(1)
                Spacer()
                if index?.truncated == true { Text("Recent files only") }
                IconButton(symbol: "arrow.clockwise", help: "Refresh artifacts") { refresh += 1 }
                    .disabled(work.isOffline)
            }
            .font(Theme.meta)
            .foregroundStyle(Palette.muted)
            .padding(Theme.medium)
            if fallback {
                Text(work.isOffline ? offlineNote(hasCache: !cached.isEmpty) :
                        "Couldn’t refresh artifacts. Showing previously loaded files.")
                    .font(Theme.meta)
                    .foregroundStyle(Palette.warning)
                    .padding(.horizontal, Theme.medium)
            }
            if !files.isEmpty {
                ScrollView {
                    LazyVStack(spacing: Theme.small) {
                        ForEach(files) { file in
                            if let url = file.webLink {
                                ArtifactLink(file: file, url: url)
                                    .environment(\.openURL, store.chatOpenURL(work.id))
                            } else {
                                fileRow(file, cached: cached.contains { $0.id == file.id })
                            }
                        }
                    }
                    .padding(Theme.medium)
                }
            } else if index == nil && !failed && !work.isOffline {
                ProgressView("Loading artifacts…").controlSize(.small)
            } else if !failed && !work.isOffline {
                EmptyNote(symbol: "doc.on.doc", title: "No artifacts yet",
                          detail: "Files your agent shares in Chat will appear here.")
                    .frame(maxHeight: .infinity)
            }
        }
        .task(id: request) {
            guard !work.isOffline else { return }
            do {
                if index != nil { try await Task.sleep(for: .milliseconds(300)) }
                var result = try await store.client.artifactIndex(work.id)
                guard !Task.isCancelled else { return }
                var seen = Set<String>()
                result.artifacts = result.artifacts.filter { $0.canShow && seen.insert($0.id).inserted }
                index = result
                failed = false
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
        .task(id: cacheRequest) {
            guard let scope = cacheRequest.scope else { return }
            let files = await ArtifactPreviewCache.shared.versions(in: scope)
            guard !Task.isCancelled else { return }
            cachedFiles = files
            cachedScope = scope
        }
    }

    private func offlineNote(hasCache: Bool) -> String {
        hasCache ? "Machine offline. Cached previews are available." : "Machine offline. Previews will resume when it reconnects."
    }

    private func fileRow(_ file: ChatArtifact, cached: Bool) -> some View {
        Button {
            // The live index reports the current file's size. History supplies
            // the exact metadata when a saved version is selected.
            open(cached || file.savedOnly == true ? file : file.liveFile)
        } label: {
            HStack(spacing: Theme.medium) {
                Image(systemName: ArtifactKind(file).symbol)
                    .foregroundStyle(Palette.primary)
                    .frame(width: 24)
                VStack(alignment: .leading, spacing: 4) {
                    Text(file.displayName).font(Theme.title).lineLimit(1).truncationMode(.middle)
                    Text(ByteCountFormatter.string(fromByteCount: Int64(file.size), countStyle: .file))
                        .font(Theme.meta).foregroundStyle(Palette.muted)
                    if cached || file.revision != nil {
                        Text(versionNote(file, cached: cached))
                            .font(Theme.meta).foregroundStyle(Palette.muted)
                            .lineLimit(1)
                    }
                }
                Spacer()
                Image(systemName: "chevron.right").foregroundStyle(Palette.muted)
            }
            .padding(Theme.medium)
            .surface(Palette.card, radius: 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(file.name)
    }

    private func versionNote(_ file: ChatArtifact, cached: Bool) -> String {
        let version = cached ? "Cached version" : "Saved version"
        let title = file.revision.map { "\(version) \($0)" } ?? version
        guard let date = file.savedDate else { return title }
        return title + " · " + date.formatted(date: .abbreviated, time: .shortened)
    }
}
