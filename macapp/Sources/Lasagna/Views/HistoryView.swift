import SwiftUI

enum CompletedFilter: String, CaseIterable, Identifiable {
    case all, pullRequests, tickets, unlinked

    var id: Self { self }

    var title: String {
        switch self {
        case .all: "All"
        case .pullRequests: "Has PR"
        case .tickets: "Has ticket"
        case .unlinked: "No links"
        }
    }

    var symbol: String {
        switch self {
        case .all: "checkmark.circle"
        case .pullRequests: "arrow.triangle.pull"
        case .tickets: "ticket"
        case .unlinked: "link"
        }
    }

    func includes(_ work: Work) -> Bool {
        switch self {
        case .all: true
        case .pullRequests: !work.allPRs.isEmpty
        case .tickets: work.tickets?.isEmpty == false
        case .unlinked: work.allPRs.isEmpty && work.tickets?.isEmpty != false && work.links?.isEmpty != false
        }
    }

    static func matching(_ works: [Work], query: String) -> [Work] {
        let terms = query.split(whereSeparator: \.isWhitespace)
        guard !terms.isEmpty else { return works }
        return works.filter { work in
            var fields = [work.summary] + work.repoNames
            for ticket in work.tickets ?? [] {
                fields.append(contentsOf: [ticket.key, ticket.title ?? "", ticket.url ?? ""])
            }
            for (repo, pr) in work.allPRs {
                fields.append(contentsOf: [repo, pr.repo ?? "", "#\(pr.number)", pr.title ?? "", pr.url])
            }
            return terms.allSatisfy { term in fields.contains { $0.localizedStandardContains(String(term)) } }
        }
    }

    static func newestFirst(_ works: [Work]) -> [Work] {
        works.sorted { ($0.completed ?? 0) > ($1.completed ?? 0) }
    }
}

/// Completed works and their saved details.
struct HistoryView: View {
    @Environment(AppStore.self) private var store
    private let preview: [Work]?
    @State private var works: [Work]?
    @State private var error: String?
    @State private var loading = false
    @State private var filter: CompletedFilter = .all
    @State private var query = ""
    @State private var selectedWork: Work?

    init(preview: [Work]? = nil) {
        self.preview = preview
        _works = State(initialValue: preview.map(CompletedFilter.newestFirst))
    }

    private var search: Binding<String> {
        Binding(get: { query }, set: {
            guard query != $0 else { return }
            query = $0
            selectedWork = nil
        })
    }

    var body: some View {
        let matches = works.map { CompletedFilter.matching($0, query: query) }
        let shown = matches?.filter(filter.includes)
        let inDetail = selectedWork != nil
        let back = { if selectedWork != nil { selectedWork = nil } else { store.closePage() } }
        PageNavigation(title: inDetail ? "Task details" : "Completed", prompt: "Search completed", query: search,
                       backTitle: inDetail ? "Back to Completed" : nil,
                       back: back, submit: {
                           selectedWork = CompletedFilter.matching(works ?? [], query: query).first(where: filter.includes)
                       }) {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(CompletedFilter.allCases) { option in
                    PageNavigationRow(active: filter == option, action: {
                        filter = option
                        selectedWork = nil
                    }) {
                        Image(systemName: option.symbol).frame(width: 19).accessibilityHidden(true)
                        Text(option.title).lineLimit(1).minimumScaleFactor(0.85)
                        if let matches {
                            Spacer(minLength: 0)
                            Text("\(matches.filter(option.includes).count)")
                                .font(.ui(size: 12).monospacedDigit())
                                .foregroundStyle(Palette.muted)
                        }
                    }
                }
            }
        } detail: {
            if let selectedWork {
                CompletedWorkDetail(work: selectedWork)
                    .id(selectedWork.id)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("Completed").font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                                .accessibilityAddTraits(.isHeader)
                            Text("Browse completed tasks, saved conversations, and links.")
                                .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                        }
                        results(shown)
                    }
                    .frame(maxWidth: 820, alignment: .leading)
                    .padding(.horizontal, 34)
                    .padding(.vertical, 25)
                    .frame(maxWidth: .infinity)
                }
            }
        }
        .task { if preview == nil { await load() } }
    }

    @ViewBuilder private func results(_ shown: [Work]?) -> some View {
        if let shown {
            if shown.isEmpty {
                if works?.isEmpty == true {
                    EmptyNote(symbol: "checkmark.circle", title: "Nothing completed yet")
                        .frame(maxWidth: .infinity)
                } else {
                    EmptyNote(symbol: "magnifyingglass", title: "No matching tasks")
                        .frame(maxWidth: .infinity)
                }
            } else {
                LazyVStack(spacing: 10) {
                    ForEach(shown) { work in
                        Button { selectedWork = work } label: {
                            HistoryRow(work: work)
                        }
                        .buttonStyle(.plain)
                        .accessibilityHint("Opens completed task details")
                        .help(work.completedTitle)
                    }
                }
            }
        } else if let error {
            VStack(alignment: .leading, spacing: 8) {
                ErrorText(error)
                Button("Retry") { Task { await load() } }.buttonStyle(LasagnaButton())
            }
        } else {
            ProgressView("Loading completed tasks…")
        }
    }

    private func load() async {
        guard !loading else { return }
        loading = true
        error = nil
        defer { loading = false }
        do {
            works = CompletedFilter.newestFirst(try await store.client.completed())
        } catch {
            if !Task.isCancelled {
                self.error = "Couldn't load completed tasks. " + error.localizedDescription
            }
        }
    }
}

private extension Work {
    var completedTitle: String {
        summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "Untitled task" : summary
    }
}

private struct HistoryRow: View {
    let work: Work
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 8) {
                    Text(AgentChoice.name(for: work.agentID))
                        .fontWeight(.medium)
                    if let completed = work.completed, completed > 0 {
                        Text("·").accessibilityHidden(true)
                        Text(Date(timeIntervalSince1970: TimeInterval(completed)), style: .date)
                    }
                }
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                Text(work.completedTitle).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(2)
                let details = (Array(work.repoNames.prefix(1)) + (work.tickets ?? []).prefix(2).map(\.key)
                               + work.allPRs.prefix(3).map { "#\($0.pr.number)" }).joined(separator: " · ")
                if !details.isEmpty {
                    Text(details)
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
                }
            }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right")
                .font(.ui(size: 10, weight: .semibold))
                .foregroundStyle(Palette.muted)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 13)
        .surface(hovering ? Palette.hover : Palette.card)
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }
}

private struct CompletedWorkDetail: View {
    @Environment(AppStore.self) private var store
    let work: Work

    // The daemon routes prefixed IDs through its machine proxy, which may wake the machine.
    private var isRemote: Bool { work.isRemote || work.id.contains(":") }

    private var hasLocalOutput: Bool {
        guard !isRemote, let path = work.output, path.hasPrefix("/") else { return false }
        var isDirectory: ObjCBool = false
        return FileManager.default.fileExists(atPath: path, isDirectory: &isDirectory) && isDirectory.boolValue
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                VStack(alignment: .leading, spacing: 8) {
                    Text(work.completedTitle)
                        .font(.ui(size: 24, weight: .bold))
                        .accessibilityAddTraits(.isHeader)
                        .textSelection(.enabled)
                    HStack(spacing: 10) {
                        if let completed = work.completed, completed > 0 {
                            Label {
                                Text(Date(timeIntervalSince1970: TimeInterval(completed)), style: .date)
                            } icon: {
                                Image(systemName: "checkmark.circle")
                            }
                        }
                        Text(AgentChoice.name(for: work.agentID))
                        if let node = work.node.nonEmpty { Text(node) }
                    }
                    .foregroundStyle(Palette.muted)
                    if !work.repoNames.isEmpty {
                        Label(work.repoNames.joined(separator: ", "), systemImage: "folder")
                            .foregroundStyle(Palette.muted)
                            .textSelection(.enabled)
                    }
                }
                links
                if hasLocalOutput {
                    Button { store.showOutput(work) } label: {
                        Label("Show results in Finder", systemImage: "folder")
                    }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                }
                CompletedConversation(work: work, isRemote: isRemote)
            }
            .frame(maxWidth: 820, alignment: .leading)
            .padding(.horizontal, 34)
            .padding(.vertical, 25)
            .frame(maxWidth: .infinity)
        }
    }

    @ViewBuilder private var links: some View {
        let prs = work.allPRs
        let tickets = work.tickets ?? []
        let links = work.links ?? []
        if !prs.isEmpty || !tickets.isEmpty || !links.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("Links").font(.ui(size: 16, weight: .semibold)).accessibilityAddTraits(.isHeader)
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(prs.enumerated()), id: \.offset) { _, entry in
                        linkRow("\(entry.pr.repo ?? entry.repo) #\(entry.pr.number)", detail: entry.pr.title,
                                symbol: "arrow.triangle.pull", url: entry.pr.url)
                    }
                    ForEach(Array(tickets.enumerated()), id: \.offset) { _, ticket in
                        linkRow(ticket.key, detail: ticket.title, symbol: "ticket", url: ticket.url)
                    }
                    ForEach(Array(links.enumerated()), id: \.offset) { _, link in
                        linkRow(link.title.nonEmpty ?? link.url, detail: nil, symbol: "link", url: link.url)
                    }
                }
                .surface()
            }
        }
    }

    @ViewBuilder private func linkRow(_ title: String, detail: String?, symbol: String, url: String?) -> some View {
        if let url, SafeURL.web(url) != nil {
            Button { store.open(url) } label: {
                linkLabel(title, detail: detail, symbol: symbol, opens: true)
            }
            .buttonStyle(.plain)
            .accessibilityHint("Opens in your browser")
            .help(url)
        } else {
            linkLabel(title, detail: detail, symbol: symbol, opens: false)
        }
    }

    private func linkLabel(_ title: String, detail: String?, symbol: String, opens: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: symbol).frame(width: 18).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).fontWeight(.medium).foregroundStyle(opens ? Palette.accent : Palette.text)
                if let detail = detail.nonEmpty { Text(detail).foregroundStyle(Palette.muted) }
            }
            Spacer(minLength: 0)
            if opens { Image(systemName: "arrow.up.right").accessibilityHidden(true) }
        }
        .foregroundStyle(Palette.muted)
        .padding(.horizontal, 14)
        .padding(.vertical, 9)
        .contentShape(Rectangle())
    }
}

private struct CompletedConversation: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let isRemote: Bool
    @State private var thread = ChatThread()
    @State private var unavailable = false
    @State private var request = 0

    private var terminalOnly: Bool { work.agentID == "agy" }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Saved conversation").font(.ui(size: 16, weight: .semibold)).accessibilityAddTraits(.isHeader)
            if terminalOnly {
                notice("Antigravity runs in Terminal, so there’s no saved conversation to show.")
            } else if isRemote {
                notice("The saved conversation is unavailable from this machine.")
            } else if unavailable {
                notice("A saved conversation is unavailable for this task.")
            } else if thread.loading || (!thread.loaded && thread.error == nil) {
                ProgressView(thread.loaded ? "Loading older messages…" : "Loading saved conversation…")
            } else if let error = thread.error {
                ErrorText(error)
                Button("Retry") { request += 1 }.buttonStyle(LasagnaButton(kind: .secondary))
            } else if thread.cursor != nil {
                Button("Load older messages") { request += 1 }.buttonStyle(LasagnaButton(kind: .secondary))
            }

            let items = thread.items.filter(ChatItemView.draws)
            if thread.loaded, items.isEmpty, thread.cursor == nil, thread.error == nil, !unavailable {
                notice("No saved conversation for this task.")
            }
            LazyVStack(alignment: .leading, spacing: 16) {
                ForEach(items) { item in
                    VStack(alignment: .leading, spacing: 8) {
                        message(item)
                        ChatArtifacts(artifacts: item.artifacts)
                    }
                }
            }
            .environment(\.chatArtifactWorkID, work.id)
            .environment(\.openURL, store.chatOpenURL(work.id))
        }
        .task(id: request) { await load() }
    }

    private func notice(_ text: String) -> some View {
        Text(text).foregroundStyle(Palette.muted)
    }

    @ViewBuilder private func message(_ item: ChatItem) -> some View {
        switch item.kind {
        case ChatKind.user:
            UserBubble(item: item, work: work)
        case ChatKind.assistant:
            AssistantMessage(item: item)
        case ChatKind.tools:
            ToolGroup(item: item, native: work.agentID == "codex" || work.agentID == "muse")
        case ChatKind.question:
            record(item.prompt.nonEmpty ?? "Question", details: item.options ?? [])
        case ChatKind.note:
            NoteItem(item: item)
        case ChatKind.workflow:
            if let run = item.workflow {
                record(run.ruleName, details: [run.why] + (run.plan ?? []) + (run.did ?? []) + [run.error ?? ""])
            }
        case ChatKind.prereview:
            if let take = item.prereview {
                record("\(take.display)’s take \(take.on)", details: (take.findings ?? []).map(\.say) + [take.error ?? ""])
            }
        case ChatKind.pair:
            if let pair = item.pair {
                record(pair.display, details: [pair.question, pair.say, pair.error].compactMap { $0 })
            }
        case ChatKind.approved:
            if let approval = item.approved { ApprovedCard(approval: approval) }
        default:
            EmptyView()
        }
    }

    private func record(_ title: String, details: [String]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).fontWeight(.semibold)
            ForEach(Array(details.enumerated()), id: \.offset) { _, detail in
                if !detail.isEmpty { Text(detail).foregroundStyle(Palette.muted) }
            }
        }
        .textSelection(.enabled)
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface()
    }

    private func load() async {
        guard !isRemote, !terminalOnly else { return }
        thread.loading = true
        thread.error = nil
        let cursor = thread.cursor
        defer { thread.loading = false }
        do {
            let page = try await store.client.chat(work.id, after: cursor, limit: 100)
            try Task.checkCancellation()
            thread.prepend(page)
            if thread.cursor == cursor { thread.cursor = nil }
            thread.loaded = true
        } catch {
            guard !Task.isCancelled else { return }
            let status = (error as? DaemonError)?.status
            if !thread.loaded, status == 404 || status == 409 {
                unavailable = true
            } else {
                thread.error = "Couldn't load the saved conversation. " + error.localizedDescription
            }
        }
    }
}
