import SwiftUI

/// The work's details, right of the chat: tickets, repos, PRs by repo, docs
/// and attachments, and where it runs.
struct DetailsPanel: View, Equatable {
    @Environment(AppStore.self) private var store
    let work: Work
    /// Room above the first section: the window's top bar, or under the
    /// pairing tabs, a little.
    var top: CGFloat = Theme.topBar - 8

    /// The panel doesn't show the work's status: a turn starting or ending
    /// doesn't redraw it.
    static func == (a: DetailsPanel, b: DetailsPanel) -> Bool {
        var x = a.work, y = b.work
        x.status = ""
        y.status = ""
        x.statusDetail = nil
        y.statusDetail = nil
        x.activity = nil
        y.activity = nil
        return x == y
    }

    var body: some View {
        let _ = RenderCount.hit("DetailsPanel")
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                if !(work.tickets ?? []).isEmpty {
                section("Tickets") {
                    ForEach(work.tickets ?? [], id: \.key) { t in
                        Button { if let u = t.url { store.open(u) } } label: {
                            VStack(alignment: .leading, spacing: 1) {
                                HStack {
                                    Image(systemName: "ticket").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                                    Text(t.key).font(.ui(size: 13, weight: .semibold))
                                    Spacer()
                                    if let s = t.status, !s.isEmpty {
                                        Text(s).font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.muted)
                                            .padding(.horizontal, 7).frame(height: 18)
                                            .background(Palette.raised, in: Pill())
                                    }
                                }
                                if let title = t.title, !title.isEmpty {
                                    Text(title).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                                        .padding(.leading, 19)
                                }
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
                }
                if store.use.showsRepos(work) {
                section("Repos") {
                    if (work.repos ?? []).isEmpty { none }
                    ForEach(work.repos ?? [], id: \.name) { r in
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 7) {
                                RepoBadge(name: r.name)
                                Text(r.name).font(.ui(size: 13, weight: .medium))
                            }
                            if let b = r.branch, !b.isEmpty, store.use.show.branches {
                                HStack(spacing: 5) {
                                    Image(systemName: "arrow.triangle.branch").font(.ui(size: 10))
                                    Text(b).font(Theme.mono).textSelection(.enabled).lineLimit(1).truncationMode(.middle).help(b)
                                }
                                .foregroundStyle(Palette.muted)
                                .padding(.leading, 23)
                            }
                        }
                    }
                }
                }
                if !work.allPRs.isEmpty {
                section("Pull requests") {
                    let prs = work.allPRs
                    ForEach(Self.byRepo(prs), id: \.repo) { group in
                        Text(group.repo).font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.faint)
                        ForEach(PR.stacks(group.prs), id: \.pr.url) { s in
                            PRRow(pr: s.pr, depth: s.depth, canRemove: !work.isOffline) { store.removePR(work.id, s.pr) }
                        }
                    }
                }
                }
                if work.hasClaudeControls, !work.isRemote, let list = store.reviewers[work.id]?.reviewers, !list.isEmpty {
                    ReviewersSection(work: work, list: list)
                }
                RunningSection(work: work)
                section("Docs") {
                    if (work.links ?? []).isEmpty && (work.attachments ?? []).isEmpty { none }
                    ForEach(work.links ?? [], id: \.n) { l in
                        Button { store.openWorkLink(l.url, for: work) } label: {
                            HStack(spacing: 7) {
                                DocIcon(kind: l.kind, url: l.url)
                                Text(l.title.nonEmpty ?? l.url).lineLimit(1)
                                Spacer(minLength: 0)
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(l.title.nonEmpty.map { "\($0) · \(l.url)" } ?? l.url)
                        .contextMenu {
                            Button("Rename…") { store.sheet = .renameLink(work.id, l.n) }
                                .disabled(work.isOffline)
                            Button("Remove") { store.removeLink(work.id, l) }
                                .disabled(work.isOffline)
                        }
                    }
                    ForEach(work.attachments ?? [], id: \.n) { a in
                        Button { openAttachment(a) } label: {
                            HStack(spacing: 7) {
                                Image(systemName: "photo").font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 12)
                                Text(a.name).lineLimit(1).truncationMode(.middle)
                                Spacer(minLength: 0)
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(a.name)
                    }
                    Button { store.sheet = .addLink(work.id) } label: {
                        HStack(spacing: 7) {
                            Image(systemName: "plus").font(.ui(size: 11, weight: .semibold)).frame(width: 12)
                            Text("Add link")
                        }
                        .foregroundStyle(Palette.muted)
                    }
                    .buttonStyle(.plain)
                    .disabled(work.isOffline)
                }
                if let out = work.output, !out.isEmpty {
                    section("Standalone files") {
                        HStack(spacing: 7) {
                            Image(systemName: "folder").font(.ui(size: 11)).foregroundStyle(Palette.muted).frame(width: 12)
                            Text((out as NSString).abbreviatingWithTildeInPath).lineLimit(1).truncationMode(.middle)
                                .textSelection(.enabled).help(out)
                        }
                        if !work.isRemote {
                            Button("Show in Finder") { store.showOutput(work) }
                                .buttonStyle(.link)
                        }
                    }
                }
                section("Run on") {
                    HStack(spacing: 7) {
                        Image(systemName: work.isRemote ? "desktopcomputer" : "laptopcomputer")
                            .font(.ui(size: 11)).foregroundStyle(work.isRemote ? Palette.node : Palette.muted).frame(width: 12)
                        Text(work.isRemote ? (work.node ?? "") : "This Mac")
                    }
                }
                if let b = work.buildBox {
                    section("Builds run on") {
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 7) {
                                Image(systemName: "server.rack")
                                    .font(.ui(size: 11)).foregroundStyle(Palette.primary).frame(width: 12)
                                Text(b.title)
                            }
                            let ports = store.buildBoxes.first { $0.cloud?.id == b.id }?.cloud?.sync?.ports ?? []
                            ForEach(ports, id: \.remote) { p in
                                Button {
                                    store.open("http://localhost:\(p.local)")
                                } label: {
                                    Text(verbatim: "localhost:\(p.local)")
                                        .font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.primary)
                                }
                                .buttonStyle(.plain)
                                .help("Port \(String(p.remote)) on the box")
                            }
                        }
                    }
                }
                if let e = work.error, !e.isEmpty {
                    ErrorText(e)
                }
            }
            .padding(.horizontal, 14)
            .padding(.top, 8)
            .padding(.bottom, 16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .scrollIndicators(.never)
        .padding(.top, top)
        .background(Palette.canvas)
        .task(id: work.id) { if !work.isRemote { await store.loadReviewers(work.id) } }
    }

    private var none: some View {
        Text("None yet").font(.ui(size: 13)).foregroundStyle(Palette.faint)
    }

    /// A titled group: its label, then its rows on one card.
    private func section(_ title: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            SectionLabel(text: title).padding(.leading, 4)
            VStack(alignment: .leading, spacing: 9) {
                content()
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.text)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        }
    }

    private func openAttachment(_ a: Attachment) {
        if !work.isRemote, let f = work.folder, !f.isEmpty {
            guard let url = SafeFile.inside(folder: f, path: a.path) else {
                store.error = "Lasagna won't open \u{201C}\(a.name)\u{201D}: it's outside the work's folder."
                return
            }
            if let why = SafeFile.open(url) { store.error = why }
            return
        }
        // The name and bytes come from the box: only a plain name of a type
        // that can't run code, saved in a folder of its own and quarantined.
        guard SafeFile.remoteName(a.name) != nil else {
            store.error = "Lasagna won't open \u{201C}\(a.name)\u{201D} from \(work.node ?? "the box"): it could run code or has an unsafe name."
            return
        }
        Task {
            let req = store.client.request("GET", store.client.work(work.id) + "/attachments/\(a.n)")
            guard let data = try? await store.client.send(req),
                  let url = SafeFile.saveRemote(name: a.name, data: data) else { return }
            if let why = SafeFile.open(url) { store.error = why }
        }
    }

    static func byRepo(_ prs: [(repo: String, pr: PR)]) -> [(repo: String, prs: [PR])] {
        var order: [String] = []
        var by: [String: [PR]] = [:]
        for (r, p) in prs {
            if by[r] == nil { order.append(r) }
            by[r, default: []].append(p)
        }
        return order.map { ($0, by[$0]!) }
    }

    /// The work pane's glyphs: merged ◆, closed ✕, draft ◌, otherwise CI.
    static func glyph(_ p: PR) -> String {
        switch (p.state ?? "").uppercased() {
        case "MERGED": return "◆"
        case "CLOSED": return "✕"
        default: break
        }
        if p.draft == true { return "◌" }
        switch p.ci ?? "" {
        case "passing": return "✓"
        case "failing": return "✗"
        case "pending": return "●"
        default: return "·"
        }
    }

    static func glyphColor(_ p: PR) -> Color {
        switch glyph(p) {
        case "◆": return Palette.merged
        case "✕", "◌", "·": return Palette.faint
        case "✓": return Palette.success
        case "✗": return Palette.danger
        default: return Palette.warning
        }
    }

}

/// A PR in the details panel: Return or a click opens it; the × that
/// shows on hover, or Remove from Work in its menu, takes it off the work.
/// A PR found from the work's branch stays hidden after that.
struct PRRow: View {
    @Environment(AppStore.self) private var store
    let pr: PR
    /// How deep in a stack: 0 is a PR on its own or a stack's root.
    var depth = 0
    let canRemove: Bool
    let remove: () -> Void
    @State private var hovering = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 7) {
            Button { store.open(pr.url) } label: {
                HStack(alignment: .firstTextBaseline, spacing: 7) {
                    if depth > 0 {
                        Text("└")
                            .foregroundStyle((pr.state ?? "").uppercased() == "OPEN" ? Palette.muted : Palette.faint)
                            .frame(width: 10)
                            .padding(.leading, CGFloat(depth - 1) * 14)
                            .accessibilityHidden(true)
                    }
                    Text(DetailsPanel.glyph(pr)).foregroundStyle(DetailsPanel.glyphColor(pr)).frame(width: 12)
                    Text("#\(pr.number)").font(.ui(size: 13, weight: .medium).monospacedDigit())
                    Text(pr.title ?? "").foregroundStyle(Palette.text2).lineLimit(1)
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if canRemove {
                Button(action: remove) {
                    Image(systemName: "xmark")
                        .font(.ui(size: 9, weight: .bold))
                        .foregroundStyle(Palette.muted)
                        .frame(width: 18, height: 18)
                        .background(Palette.hover, in: RoundedRectangle(cornerRadius: Theme.r(5)))
                }
                .buttonStyle(.plain)
                .opacity(hovering ? 1 : 0)
                .help("Remove #\(pr.number) from this work (the PR itself stays)")
                .accessibilityLabel("Remove #\(pr.number) from this work")
            }
        }
        .onHover { hovering = $0 }
        .contextMenu {
            Button("Open in Browser") { store.open(pr.url) }
            Button("Copy Link") {
                Pasteboard.copy(pr.url)
            }
            Divider()
            Button("Remove from Work", action: remove).disabled(!canRemove)
        }
    }
}

/// The app owns the remote connections. This pane adds names and ordinary
/// server links, including local work and services that are currently down.
struct RunningSection: View {
    @Environment(AppStore.self) private var store
    let work: Work
    @State private var servers: [WorkServer] = []

    var body: some View {
        let forwards = store.portForwards.forWork(work.id)
        let other = servers.filter { server in
            !forwards.contains { matches(server, $0) }
        }
        Group {
            if !other.isEmpty || !forwards.isEmpty {
                VStack(alignment: .leading, spacing: 7) {
                    SectionLabel(text: "Running").padding(.leading, 4)
                    VStack(alignment: .leading, spacing: 10) {
                        ForEach(forwards) { forward in
                            service(forward, named: servers.first { matches($0, forward) })
                        }
                        ForEach(other, id: \.url) { row($0) }
                    }
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text)
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .surface(Palette.card, radius: 12)
                }
            }
        }
        .task(id: work.id) {
            servers = []
            while !Task.isCancelled {
                if let list = try? await store.client.servers(work.id), !Task.isCancelled { servers = list }
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }

    private func matches(_ server: WorkServer, _ forward: PortForward) -> Bool {
        SafeURL.preview(server.url)?.port == forward.remote.port
    }

    private func service(_ forward: PortForward, named server: WorkServer?) -> some View {
        let target = server?.url ?? forward.remote.absoluteString
        let label = forward.listener.label(named: server)
        return VStack(alignment: .leading, spacing: 4) {
            serviceHeading(label.title, target: target, up: forward.local != nil,
                           status: "Remote \(forward.remote.port ?? 0)")
            serviceDetail(label.detail)
            if let local = forward.local {
                addressRow(String(local.absoluteString.dropLast()))
                    .help("Any app on this Mac can use this address, including for writes.")
            } else {
                Text(forward.retrying ? "Reconnecting…" : "Connecting…")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        }
        .contextMenu {
            if let local = forward.local {
                Button("Copy Local URL") { Pasteboard.copy(String(local.absoluteString.dropLast())) }
            }
            Button("Copy Remote URL") { Pasteboard.copy(target) }
            if let server { removeButton(server) }
        }
    }

    @ViewBuilder private func removeButton(_ s: WorkServer) -> some View {
        if s.detected != true {
            Button("Remove") {
                Task { if let list = try? await store.client.removeServer(work.id, key: s.url) { servers = list } }
            }
            .disabled(work.isOffline)
        }
    }

    private func serviceHeading(_ title: String, target: String, up: Bool, status: String) -> some View {
        Button { store.openWorkLink(target, for: work) } label: {
            HStack(spacing: 6) {
                StatusDot(color: up ? Palette.success : Palette.faint, size: 7)
                Text(title).lineLimit(1).truncationMode(.middle)
                Spacer(minLength: 0)
                Text(status).font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(work.isRemote ? "Open a private preview from \(work.node ?? "the other machine")" : target)
    }

    @ViewBuilder private func serviceDetail(_ detail: String) -> some View {
        if !detail.isEmpty {
            Text(detail)
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .lineLimit(2).truncationMode(.middle)
                .fixedSize(horizontal: false, vertical: true)
                .help(detail)
        }
    }

    private func addressRow(_ address: String) -> some View {
        HStack(spacing: 4) {
            Button { store.open(address) } label: {
                Text(address).font(.ui(size: 12))
                    .lineLimit(1).truncationMode(.middle).minimumScaleFactor(0.8)
            }
            .buttonStyle(.plain)
            .help("Open in your browser")
            Spacer(minLength: 0)
            Button { Pasteboard.copy(address) } label: {
                Image(systemName: "doc.on.doc").frame(width: 22, height: 20)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Copy URL")
            .help("Copy URL")
        }
        .foregroundStyle(Palette.accent)
    }

    @ViewBuilder private func row(_ s: WorkServer) -> some View {
        if !work.isRemote, let url = SafeURL.web(s.url), SafeURL.isLocalAddress(url), let port = url.port {
            let label = s.label
            VStack(alignment: .leading, spacing: 4) {
                serviceHeading(label.title, target: s.url, up: s.up, status: s.up ? "Local \(port)" : "Not running")
                serviceDetail(label.detail)
                addressRow(s.url)
            }
            .contextMenu {
                Button("Copy URL") { Pasteboard.copy(s.url) }
                removeButton(s)
            }
        } else {
            ordinaryLink(s)
        }
    }

    private func ordinaryLink(_ s: WorkServer) -> some View {
        Button { store.openWorkLink(s.url, for: work) } label: {
            HStack(spacing: 7) {
                StatusDot(color: s.up ? Palette.success : Palette.faint, size: 7).frame(width: 12)
                Text(s.name).lineLimit(1).foregroundStyle(s.up ? Palette.text : Palette.muted)
                Text(s.up ? s.url : "\(s.url) · not running")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle)
                if work.isRemote, let node = work.node {
                    Text("on \(node)").font(.ui(size: 12)).foregroundStyle(Palette.faint).lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(work.isRemote && SafeURL.preview(s.url) != nil ? "Open a private preview from \(work.node ?? "the other machine")" : s.url)
        .contextMenu {
            Button("Copy URL") { Pasteboard.copy(s.url) }
            removeButton(s)
        }
    }
}
