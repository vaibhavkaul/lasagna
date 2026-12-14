import SwiftUI

/// One work in the sidebar, laid out like a thread in T3 Code: its repo and
/// status on top, the summary, then its branch or ticket and age.
struct WorkRow: View {
    let work: Work
    var lastActive: Date?
    var selected = false
    /// The work is open in a window of its own; clicking brings it forward.
    var inWindow = false
    @State private var hovering = false

    /// The selected row's text, when the theme gives it a colour of its
    /// own (a navy highlight with white text); nil keeps each line's.
    private var selectedText: Color? { selected && Palette.customSelection ? Palette.selFG : nil }

    var body: some View {
        let _ = RenderCount.hit("WorkRow")
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                if let first = work.repoNames.first {
                    RepoBadge(name: first)
                    Text(Self.repoLine(work))
                        .lineLimit(1)
                        .foregroundStyle(selectedText ?? Palette.muted)
                } else {
                    Text(work.isRemote ? (work.node ?? "") : "No repo yet")
                        .foregroundStyle(selectedText ?? Palette.faint)
                }
                Spacer(minLength: 6)
                if inWindow {
                    Image(systemName: "macwindow")
                        .font(.ui(size: 10, weight: .semibold))
                        .foregroundStyle(selectedText ?? Palette.muted)
                        .help("In its own window: click to bring it forward")
                        .accessibilityLabel("In its own window")
                }
                if let pair = work.pair {
                    PairDot(pair: pair)
                }
                if work.isPinned {
                    Image(systemName: "pin.fill")
                        .font(.ui(size: 9, weight: .semibold))
                        .foregroundStyle(selectedText ?? Palette.faint)
                        .rotationEffect(.degrees(45))
                        .help("Pinned")
                }
                StatusPill(work: work, age: Self.age(work, last: lastActive))
            }
            .font(.ui(size: 12))

            Text(work.summary)
                .font(.ui(size: 14, weight: selected ? .medium : .regular))
                .foregroundStyle(selectedText ?? (work.isOffline ? Palette.muted : Palette.text))
                .lineLimit(1)
                .truncationMode(.tail)

            HStack(spacing: 5) {
                Image(systemName: Self.secondIcon(work))
                    .font(.ui(size: 10, weight: .medium))
                Text(Self.secondLine(work))
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .font(.ui(size: 12))
            .foregroundStyle(selectedText ?? (work.isRemote ? Palette.node : Palette.faint))
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous)
                .fill(selected ? Palette.selBG : hovering ? Palette.hover : .clear)
            if selected, Theme.bevel {
                Bevel()
            } else if selected {
                RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous).strokeBorder(Palette.border)
            }
        }
        .opacity(work.isOffline ? 0.6 : 1)
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
    }

    /// The repos line: the first repo's name, and "+1" for more.
    static func repoLine(_ w: Work) -> String {
        let names = w.repoNames
        guard let first = names.first else { return "" }
        return names.count > 1 ? "\(first) +\(names.count - 1)" : first
    }

    /// A repo's two-letter badge: the initials of its name's words, or its
    /// first two letters.
    static func initials(_ name: String) -> String {
        let words = name.split { "-_. ".contains($0) }
        if words.count >= 2 {
            return String(words.prefix(2).compactMap(\.first)).uppercased()
        }
        return String(name.prefix(2)).uppercased()
    }

    static func secondIcon(_ w: Work) -> String {
        if w.isRemote { return "desktopcomputer" }
        if w.tickets?.isEmpty == false { return "ticket" }
        if (w.repos ?? []).isEmpty && !(w.linkedPrs ?? []).isEmpty { return "arrow.triangle.pull" }
        return "arrow.triangle.branch"
    }

    static func secondLine(_ w: Work) -> String {
        if w.isRemote { return "on \(w.node ?? "")" }
        if let t = w.tickets?.first { return t.key + (t.title.map { " · " + $0 } ?? "") }
        if let b = w.repos?.first?.branch, !b.isEmpty { return b }
        if let prs = w.linkedPrs, !prs.isEmpty { return prs.prefix(3).map { "#\($0.number)" }.joined(separator: " · ") }
        return w.statusDetail ?? ""
    }

    /// How long since the work last did something: what the app heard,
    /// or else when it was made.
    static func age(_ w: Work, last: Date? = nil, now: Date = Date()) -> String {
        let at = last?.timeIntervalSince1970 ?? TimeInterval(w.created ?? 0)
        guard at > 0 else { return "" }
        let s = Int(now.timeIntervalSince1970 - at)
        switch s {
        case ..<60: return "now"
        case ..<3600: return "\(s / 60)m"
        case ..<86400: return "\(s / 3600)h"
        default: return "\(s / 86400)d"
        }
    }
}

/// The status at a row's top right: an icon and word when the work wants
/// something or changed state, else how long ago it last did something.
struct StatusPill: View {
    let work: Work
    var age = ""

    enum Kind: Equatable { case asked, working, done, error, offline, other }

    static func kind(_ w: Work) -> Kind {
        if w.isOffline { return .offline }
        if w.waitsOnUser { return .asked }
        if w.isWorking { return .working }
        if w.error != nil && !(w.error ?? "").isEmpty { return .error }
        if w.status == Status.ended { return .error }
        if w.status == Status.idle { return .done }
        return .other
    }

    var body: some View {
        let _ = RenderCount.hit("StatusPill")
        switch Self.kind(work) {
        case .asked where work.planReady:
            label("Plan ready", symbol: "list.bullet.clipboard", Palette.warning)
        case .asked where !(work.approvals ?? []).isEmpty:
            ApproveBadge(count: work.approvals?.count ?? 1)
        case .asked:
            label(work.approvals?.isEmpty == false || work.statusDetail?.hasPrefix("asks permission") == true
                ? "Approval" : "Asked",
                symbol: work.approvals?.isEmpty == false || work.statusDetail?.hasPrefix("asks permission") == true
                ? "checkmark.shield" : "questionmark.circle", Palette.warning)
        case .working:
            HStack(spacing: 5) {
                ProgressView().controlSize(.mini).scaleEffect(0.8)
                Text(age).foregroundStyle(Palette.faint)
            }
        case .done:
            HStack(spacing: 6) {
                Text(age).foregroundStyle(Palette.faint)
                Circle().fill(Palette.success).frame(width: 6, height: 6)
            }
        case .error:
            label(work.status == Status.ended ? "Ended" : "Error", symbol: "exclamationmark.circle", Palette.danger)
                .help(work.error ?? "The agent ended")
        case .offline:
            label("Offline", symbol: "wifi.slash", Palette.faint)
        case .other:
            Text(work.status.capitalized).foregroundStyle(Palette.faint)
        }
    }

    private func label(_ text: String, symbol: String, _ color: Color) -> some View {
        HStack(spacing: 4) {
            Image(systemName: symbol).font(.ui(size: 11, weight: .semibold))
            Text(text).font(.ui(size: 12, weight: .medium))
        }
        .foregroundStyle(color)
    }
}
