import AppKit
import MarkdownUI
import SwiftUI

/// The edge between two panes: a hairline with a wider grip to drag. It
/// changes the pane's width within its limits, and a double-click puts the
/// default back.
struct ResizeHandle: View {
    @Binding var width: Double
    let pane: PaneWidth
    /// 1 when dragging right widens the pane (the sidebar), -1 when it
    /// narrows it (the details panel, on the right).
    let direction: Double
    @State private var start: Double?
    @State private var hovering = false

    var body: some View {
        Rectangle()
            .fill(hovering || start != nil ? Palette.input : Palette.border)
            .frame(width: 1)
            .frame(maxHeight: .infinity)
            .overlay {
                Color.clear
                    .frame(width: 9)
                    .contentShape(Rectangle())
                    .onHover { inside in
                        guard inside != hovering else { return }
                        hovering = inside
                        if inside { NSCursor.resizeLeftRight.push() } else { NSCursor.pop() }
                    }
                    .gesture(
                        DragGesture(minimumDistance: 1, coordinateSpace: .global)
                            .onChanged { v in
                                let from = start ?? width
                                start = from
                                width = pane.clamp(from + direction * v.translation.width)
                            }
                            .onEnded { _ in start = nil }
                    )
                    .onTapGesture(count: 2) { width = pane.standard }
                    .help("Drag to resize. Double-click to reset.")
            }
            .zIndex(1)
    }
}

/// Over the window while the app has lost the daemon's live updates: says
/// so, keeps trying on its own, and offers to try now.
struct ConnectionBanner: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text("Lost connection to Lasagna, reconnecting…")
                .font(.ui(size: 13, weight: .semibold))
                .foregroundStyle(Palette.text)
            Button("Retry") { store.retry() }
                .buttonStyle(LasagnaButton(kind: .secondary))
        }
        .padding(.leading, 14)
        .padding(.trailing, 8)
        .padding(.vertical, 6)
        .surface(Palette.card, radius: 12, stroke: Palette.warning.opacity(0.6))
        .shadow(color: .black.opacity(0.18), radius: 12, y: 4)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Lost connection to Lasagna, reconnecting")
    }
}

/// ⌘K: find any open work by its summary, ticket, repo or PR, and Return
/// to open it. Up and down move, Esc closes.
struct QuickSwitcher: View {
    @Environment(AppStore.self) private var store
    @State private var query: String
    @State private var index = 0
    @FocusState private var focused: Bool

    init(query: String = "") {
        _query = State(initialValue: query)
    }

    var body: some View {
        let found = Array(StoreState.filter(store.works, query).prefix(50))
        let at = found.isEmpty ? 0 : min(index, found.count - 1)
        ZStack(alignment: .top) {
            Color.black.opacity(0.28)
                .ignoresSafeArea()
                .onTapGesture { store.showSwitcher = false }
            VStack(spacing: 0) {
                HStack(spacing: 9) {
                    Image(systemName: "magnifyingglass").foregroundStyle(Palette.muted)
                    TextField("", text: $query, prompt: Text("Go to a task: summary, ticket, repo or PR").foregroundStyle(Palette.faint))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 15))
                        .foregroundStyle(Palette.text)
                        .focused($focused)
                        .accessibilityLabel("Find a task")
                        .onSubmit { open(found, at) }
                        .onKeyPress(.downArrow) {
                            if !found.isEmpty { index = (at + 1) % found.count }
                            return .handled
                        }
                        .onKeyPress(.upArrow) {
                            if !found.isEmpty { index = (at - 1 + found.count) % found.count }
                            return .handled
                        }
                        .onKeyPress(.escape) {
                            store.showSwitcher = false
                            return .handled
                        }
                        .onChange(of: query) { index = 0 }
                }
                .padding(.horizontal, 16)
                .frame(height: 48)
                Rectangle().fill(Palette.border).frame(height: 1)
                if found.isEmpty {
                    Text(store.works.isEmpty ? "No tasks yet" : "Nothing matches “\(query)”")
                        .font(.ui(size: 13))
                        .foregroundStyle(Palette.muted)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 22)
                } else {
                    ScrollViewReader { proxy in
                        ScrollView {
                            VStack(spacing: 2) {
                                ForEach(Array(found.enumerated()), id: \.element.id) { i, w in
                                    SwitcherRow(work: w, on: i == at)
                                        .id(w.id)
                                        .contentShape(Rectangle())
                                        .onTapGesture { open(found, i) }
                                }
                            }
                            .padding(6)
                        }
                        .frame(maxHeight: 360)
                        .fixedSize(horizontal: false, vertical: true)
                        .onChange(of: at) { proxy.scrollTo(found[at].id) }
                    }
                }
            }
            .frame(maxWidth: 580)
            .surface(Palette.card, radius: 14)
            .shadow(color: .black.opacity(0.3), radius: 24, y: 8)
            .padding(.horizontal, 20)
            .padding(.top, 84)
        }
        .onAppear { focused = true }
    }

    private func open(_ found: [Work], _ i: Int) {
        guard i < found.count else { return }
        store.showSwitcher = false
        // A work in its own window has that window brought forward.
        store.select(found[i].id)
    }
}

/// One work in the switcher: its repo, summary, and ticket or PRs.
struct SwitcherRow: View {
    let work: Work
    let on: Bool

    var body: some View {
        HStack(spacing: 10) {
            if let r = work.repoNames.first {
                RepoBadge(name: r, size: 18)
            } else {
                Image(systemName: "square.stack.3d.up").font(.ui(size: 11)).foregroundStyle(Palette.faint).frame(width: 18)
            }
            VStack(alignment: .leading, spacing: 1) {
                Text.agent(work.agentName, work.summary, weight: .bold).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                Text(Self.detail(work)).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
            }
            Spacer(minLength: 0)
            if work.isPinned {
                Image(systemName: "pin.fill").font(.ui(size: 9)).foregroundStyle(Palette.faint)
            }
        }
        .padding(.horizontal, 10)
        .frame(height: 44)
        .background(on ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(8)))
    }

    /// "web +1 · WEB-142 · #812 #815".
    static func detail(_ w: Work) -> String {
        var parts: [String] = []
        let repo = WorkRow.repoLine(w)
        if !repo.isEmpty { parts.append(repo) }
        if let t = w.tickets?.first { parts.append(t.key) }
        let prs = w.allPRs.prefix(3).map { "#\($0.pr.number)" }
        if !prs.isEmpty { parts.append(prs.joined(separator: " ")) }
        if let n = w.node, !n.isEmpty { parts.append("on " + n) }
        return parts.joined(separator: " · ")
    }
}

/// A small copy button: "Copied" for a moment after a click.
struct CopyButton: View {
    let text: String
    var help = "Copy"
    @State private var copied = false

    var body: some View {
        Button {
            Pasteboard.copy(text)
            copied = true
            Task {
                try? await Task.sleep(nanoseconds: 1_400_000_000)
                copied = false
            }
        } label: {
            HStack(spacing: 4) {
                Image(systemName: copied ? "checkmark" : "doc.on.doc").font(.ui(size: 10, weight: .semibold))
                if copied { Text("Copied") }
            }
            .font(.ui(size: 11, weight: .medium))
            .foregroundStyle(copied ? Palette.success : Palette.muted)
            .padding(.horizontal, 6)
            .frame(height: 20)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(5), style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
        .accessibilityLabel(copied ? "Copied" : help)
    }
}

/// A code block in a reply, with a copy button at its top right while the
/// pointer is over it.
struct CodeBlockView: View {
    let configuration: CodeBlockConfiguration
    @State private var hovering = false

    var body: some View {
        ScrollView(.horizontal) {
            configuration.label
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .relativeLineSpacing(.em(0.25))
                .markdownTextStyle {
                    FontFamilyVariant(.monospaced)
                    FontSize(.em(0.86))
                    BackgroundColor(nil)
                }
                .padding(14)
        }
        .surface(Palette.card, radius: 10)
        .overlay(alignment: .topTrailing) {
            if hovering {
                CopyButton(text: configuration.content, help: "Copy code").padding(6)
            }
        }
        .onHover { hovering = $0 }
        .accessibilityAction(named: Text("Copy code")) { Pasteboard.copy(configuration.content) }
        .markdownMargin(top: 0, bottom: 12)
    }
}
