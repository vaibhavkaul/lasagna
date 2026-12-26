import SwiftUI

/// Completed works, newest first. A row opens its first PR, or else its
/// first ticket, in the browser.
struct HistoryView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var works: [Work]?
    @State private var error: String?

    static func link(_ w: Work) -> String? {
        w.allPRs.first?.pr.url ?? w.tickets?.first(where: { $0.url != nil })?.url
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("Completed").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                if let works { Text("\(works.count)").font(.ui(size: 14)).foregroundStyle(Palette.faint) }
                Spacer()
                Button("Done") { dismiss() }
                    .buttonStyle(LasagnaButton())
                    .keyboardShortcut(.cancelAction)
            }
            if let works {
                if works.isEmpty {
                    EmptyNote(symbol: "checkmark.circle", title: "Nothing completed yet",
                              detail: "Completed works show here with their tickets and PRs.")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        LazyVStack(spacing: 2) {
                            ForEach(works) { w in
                                HistoryRow(work: w) { if let l = Self.link(w) { store.open(l) } }
                                    .disabled(Self.link(w) == nil)
                                    .help(Self.link(w) == nil ? "No linked PR or ticket" : "Open linked PR or ticket")
                            }
                        }
                    }
                }
            } else if let error {
                ErrorText(error)
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .padding(22)
        .frame(width: 600, height: 520)
        .background(Palette.card)
        .task {
            do {
                works = try await store.client.completed().sorted { ($0.completed ?? 0) > ($1.completed ?? 0) }
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

struct HistoryRow: View {
    let work: Work
    let open: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: open) {
            HStack(spacing: 10) {
                if let r = work.repoNames.first { RepoBadge(name: r) }
                VStack(alignment: .leading, spacing: 3) {
                    Text(work.summary).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                    let details = ([work.tickets?.first?.key] + work.allPRs.prefix(3).map { "#\($0.pr.number)" })
                        .compactMap { $0 }.joined(separator: "  ·  ")
                    if !details.isEmpty {
                        Text(details)
                            .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
                    }
                }
                Spacer()
                if let c = work.completed, c > 0 {
                    Text(Date(timeIntervalSince1970: TimeInterval(c)), style: .date)
                        .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                        .fixedSize()
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 9)
            .background(hovering ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
    }
}
