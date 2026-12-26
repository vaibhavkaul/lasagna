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

/// Completed works, with the original PR-first link behavior.
struct HistoryView: View {
    @Environment(AppStore.self) private var store
    private let preview: [Work]?
    @State private var works: [Work]?
    @State private var error: String?
    @State private var loading = false
    @State private var filter: CompletedFilter = .all
    @State private var query = ""

    init(preview: [Work]? = nil) {
        self.preview = preview
        _works = State(initialValue: preview.map(CompletedFilter.newestFirst))
    }

    static func link(_ w: Work) -> String? {
        w.allPRs.first?.pr.url ?? w.tickets?.first(where: { $0.url != nil })?.url
    }

    var body: some View {
        let matches = works.map { CompletedFilter.matching($0, query: query) }
        PageNavigation(title: "Completed", prompt: "Search completed", query: $query, back: { store.closePage() }, submit: {}) {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(CompletedFilter.allCases) { option in
                    PageNavigationRow(active: filter == option, action: { filter = option }) {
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
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Completed").font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                            .accessibilityAddTraits(.isHeader)
                        Text("Browse completed work and open its pull requests and tickets.")
                            .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    }
                    results(matches?.filter(filter.includes))
                }
                .frame(maxWidth: 820, alignment: .leading)
                .padding(.horizontal, 34)
                .padding(.vertical, 25)
                .frame(maxWidth: .infinity)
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
                    EmptyNote(symbol: "magnifyingglass", title: "No matching work")
                        .frame(maxWidth: .infinity)
                }
            } else {
                LazyVStack(spacing: 0) {
                    ForEach(shown) { work in
                        let link = Self.link(work)
                        if let link {
                            Button { store.open(link) } label: {
                                HistoryRow(work: work, linked: true)
                            }
                            .buttonStyle(.plain)
                            .help(work.summary + "\nOpen linked PR or ticket")
                        } else {
                            HistoryRow(work: work, linked: false)
                                .help(work.summary + "\nNo linked PR or ticket")
                        }
                        if work.id != shown.last?.id {
                            Palette.border.frame(height: 1).accessibilityHidden(true)
                        }
                    }
                }
                .surface()
            }
        } else if let error {
            VStack(alignment: .leading, spacing: 8) {
                ErrorText(error)
                Button("Retry") { Task { await load() } }.buttonStyle(LasagnaButton())
            }
        } else {
            ProgressView("Loading completed work…")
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
                self.error = "Couldn't load completed work. " + error.localizedDescription
            }
        }
    }
}

struct HistoryRow: View {
    let work: Work
    let linked: Bool
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 10) {
            if let repo = work.repoNames.first { RepoBadge(name: repo) }
            VStack(alignment: .leading, spacing: 3) {
                Text(work.summary).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(2)
                let details = ([work.repoNames.first, work.tickets?.first?.key] + work.allPRs.prefix(3).map { "#\($0.pr.number)" })
                    .compactMap { $0 }.joined(separator: " · ")
                if !details.isEmpty {
                    Text(details)
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
                }
            }
            Spacer(minLength: 4)
            if linked { Image(systemName: "arrow.up.right").foregroundStyle(Palette.muted) }
            if let completed = work.completed, completed > 0 {
                Text(Date(timeIntervalSince1970: TimeInterval(completed)), style: .date)
                    .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                    .fixedSize()
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(linked && hovering ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }
}
