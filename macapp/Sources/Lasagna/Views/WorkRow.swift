import SwiftUI

/// One work in the sidebar, laid out like a thread in T3 Code: its repo and
/// status on top, the summary, then its metadata and agent.
struct WorkRow: View {
    let work: Work
    var lastActive: Date?
    var selected = false
    /// The work is open in a window of its own; clicking brings it forward.
    var inWindow = false
    /// Set for a work on a cloud Lasagna machine: its provider and whether
    /// it sleeps or is waking.
    var cloud: CloudWorkLine?
    /// Your Lasagna's Branches switch: off leaves the branch out.
    var branches = true
    /// Its priority, shown as a chip; nil shows none.
    var priority: Priority?
    /// Its area, shown when the sidebar groups by priority.
    var area: RowArea?
    @State private var hovering = false

    /// A work's area as its row shows it.
    struct RowArea: Equatable {
        var name: String
        var color: String
    }

    /// A work's cloud machine as its row shows it.
    struct CloudWorkLine: Equatable {
        var provider: String
        var asleep: Bool
        var waking: Bool
    }

    @MainActor static func cloudLine(_ w: Work, store: AppStore) -> CloudWorkLine? {
        guard w.isRemote, let box = store.cloudMachine(named: w.node) else { return nil }
        return CloudWorkLine(provider: box.provider, asleep: store.asleepMachine(for: w) != nil, waking: store.isWaking(w))
    }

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
                } else if let out = work.output, !out.isEmpty {
                    Image(systemName: "folder").font(.ui(size: 10, weight: .medium)).foregroundStyle(selectedText ?? Palette.faint)
                    Text((out as NSString).lastPathComponent)
                        .lineLimit(1)
                        .foregroundStyle(selectedText ?? Palette.muted)
                } else if work.plain != true {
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
                if let priority {
                    PriorityChip(priority: priority)
                }
                if let c = cloud, c.asleep || c.waking {
                    CloudSleepPill(waking: c.waking)
                } else {
                    StatusPill(work: work, age: Self.age(work, last: lastActive))
                        .fixedSize()
                }
            }
            .font(.ui(size: 12))

            Text.agent(work.agentName, work.summary)
                .font(.ui(size: 14, weight: selected ? .medium : .regular))
                .foregroundStyle(selectedText ?? (work.isOffline ? Palette.muted : Palette.text))
                .lineLimit(1)
                .truncationMode(.tail)
                .help(work.titleLine)

            HStack(spacing: 5) {
                let line = Self.secondLine(work, branches: branches)
                if !line.isEmpty {
                    Image(systemName: Self.secondIcon(work, branches: branches))
                        .font(.ui(size: 10, weight: .medium))
                }
                Text(line)
                    .lineLimit(1)
                    .truncationMode(.tail)
                if let c = cloud {
                    ProviderChip(provider: c.provider, small: true)
                }
                Spacer(minLength: 0)
                if let area {
                    Text(area.name)
                        .font(.ui(size: 11, weight: .semibold))
                        .foregroundStyle(AreaColor.color(area.color))
                        .lineLimit(1)
                }
                Text(AgentChoice.shortName(for: work.agentID))
                    .font(.ui(size: 11, weight: .semibold))
                    .foregroundStyle(selectedText ?? Palette.muted)
                    .lineLimit(1)
                    .layoutPriority(1)
                    .accessibilityLabel(AgentChoice.name(for: work.agentID))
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
            if selected, Palette.newsprint {
                Newsprint().opacity(0.56)
                    .clipShape(RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
            }
            if selected, Theme.bevel {
                Bevel()
            } else if selected {
                RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous).strokeBorder(Palette.border)
            }
        }
        .overlay(alignment: .leading) {
            if let area {
                Capsule().fill(AreaColor.color(area.color)).frame(width: 3).padding(.vertical, 10).padding(.leading, 2)
            }
        }
        .opacity(work.isOffline && !(cloud?.asleep ?? false) ? 0.6 : 1)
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

    static func secondIcon(_ w: Work, branches: Bool = true) -> String {
        if w.isRemote { return "desktopcomputer" }
        if w.tickets?.isEmpty == false { return "ticket" }
        if (w.repos ?? []).isEmpty && !(w.linkedPrs ?? []).isEmpty { return "arrow.triangle.pull" }
        return branches ? "arrow.triangle.branch" : "text.bubble"
    }

    static func secondLine(_ w: Work, branches: Bool = true) -> String {
        if w.isRemote { return "on \(w.node ?? "")" }
        if let t = w.tickets?.first { return t.key + (t.title.map { " · " + $0 } ?? "") }
        if branches, let b = w.repos?.first?.branch, !b.isEmpty { return b }
        if let prs = w.linkedPrs, !prs.isEmpty { return prs.prefix(3).map { "#\($0.number)" }.joined(separator: " · ") }
        return w.statusDetail ?? ""
    }

    /// How long since the work last did something: what the app heard,
    /// or else when it was made.
    static func age(_ w: Work, last: Date? = nil, now: Date = Date()) -> String {
        let at = last?.timeIntervalSince1970 ?? TimeInterval(w.created ?? 0)
        guard at > 0 else { return "" }
        return Formatting.age(seconds: Int(now.timeIntervalSince1970 - at))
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
                StatusDot(color: Palette.success, size: 6)
            }
        case .error:
            label(work.status == Status.ended ? "Ended" : "Error", symbol: "exclamationmark.circle", Palette.danger)
                .help(work.error ?? "The agent ended")
        case .offline:
            label("Offline", symbol: "wifi.slash", Palette.faint)
        case .other:
            Text(work.activityLabel ?? work.status.capitalized).foregroundStyle(Palette.faint)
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

/// The status at a row's top right for a work whose cloud machine sleeps,
/// or is waking for it.
struct CloudSleepPill: View {
    let waking: Bool

    var body: some View {
        HStack(spacing: 4) {
            if waking {
                ProgressView().controlSize(.mini).scaleEffect(0.8)
                Text("Waking").font(.ui(size: 12, weight: .medium))
            } else {
                Image(systemName: "moon.zzz").font(.ui(size: 11, weight: .semibold))
                Text("Asleep").font(.ui(size: 12, weight: .medium))
            }
        }
        .foregroundStyle(waking ? Palette.warning : Palette.faint)
    }
}

/// A work's priority as a small coloured chip: Now, Next or Later.
struct PriorityChip: View {
    let priority: Priority

    var body: some View {
        Text(priority.title)
            .font(.ui(size: 10, weight: .bold))
            .foregroundStyle(priority.color)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(priority.color.opacity(0.15), in: Capsule())
            .fixedSize()
            .help("Priority: \(priority.title)")
            .accessibilityLabel("Priority \(priority.title)")
    }
}
