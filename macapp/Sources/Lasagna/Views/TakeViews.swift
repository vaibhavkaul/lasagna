import SwiftUI

/// A teammate's take in a work's chat: who, what it reviewed, and what they
/// would likely say, each with a box to check; then Fix the checked ones
/// (code) or Send to the agent (a plan or message), and Dismiss.
struct TakeCard: View {
    @Environment(AppStore.self) private var store
    let take: PreReview
    let work: Work
    @State private var unchecked: Set<String> = []

    var body: some View {
        let _ = RenderCount.hit("TakeCard")
        if take.state == TakeState.dismissed {
            dismissed
        } else {
            card
        }
    }

    private var findings: [PreReviewFinding] { take.findings ?? [] }
    private var checked: [String] { findings.map(\.id).filter { !unchecked.contains($0) } }

    private var card: some View {
        let busy = store.busyTakes.contains(take.id)
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                TeammateAvatar(login: take.login, name: take.name, has: take.avatar ?? false, size: 24)
                Text("\(take.firstName) would likely say").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                if take.isGuest || store.isGuest(take.login) {
                    GuestBadge(small: true)
                    Text("simulated from public reviews").font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1)
                }
                Text(headline).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
                Spacer(minLength: 6)
                Text(RuleText.ago(Date(timeIntervalSince1970: TimeInterval(take.created)))).font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
            if let ex = take.excerpt, !ex.isEmpty, !take.isCode {
                Text("“\(ex)”").font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
            }
            switch take.state {
            case TakeState.running:
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Reading the work against \(take.firstName)'s profile…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            case TakeState.failed:
                Text(take.error ?? "It didn't finish.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            default:
                if findings.isEmpty {
                    Text("Nothing stood out against \(take.firstName)'s profile.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                ForEach(findings) { f in finding(f) }
                if let ex = take.explains, !ex.isEmpty { explains(ex) }
                if take.state == TakeState.fixing {
                    Label("Sent \((take.fixed ?? []).count) to the agent", systemImage: "checkmark")
                        .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.success)
                }
                HStack(spacing: Theme.small) {
                    if !findings.isEmpty && take.state == TakeState.done {
                        Button(take.primaryLabel) { store.fixTake(take, ids: checked) }
                            .buttonStyle(LasagnaButton(kind: .primary))
                            .disabled(checked.isEmpty || busy || work.isOffline)
                            .help(work.isOffline ? "\(work.node ?? "That machine") is offline"
                                  : checked.isEmpty ? "Check at least one finding" : "")
                    }
                    Button("Dismiss") { store.dismissTake(take) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .disabled(busy)
                    if busy { ProgressView().controlSize(.small) }
                    Spacer()
                    Button("\(take.firstName)'s profile") { store.openTeammates(login: take.login) }
                        .buttonStyle(.plain)
                        .font(.ui(size: 12)).foregroundStyle(Palette.primary)
                }
            }
        }
        .padding(.horizontal, Theme.medium)
        .padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(take.state == TakeState.failed ? Palette.dangerSurface : Palette.card, radius: 12,
                 stroke: take.state == TakeState.failed ? Palette.danger.opacity(0.5) : Palette.border)
    }

    /// "3 things on the changes, from her profile".
    private var headline: String {
        var s = take.on
        if take.state == TakeState.done || take.state == TakeState.fixing {
            let n = findings.count
            s = (n == 1 ? "1 thing " : "\(n) things ") + s
        }
        if let h = take.helper, !h.isEmpty { s += " · by \(h)" }
        return s
    }

    private func finding(_ f: PreReviewFinding) -> some View {
        let on = !unchecked.contains(f.id)
        return HStack(alignment: .top, spacing: 8) {
            Toggle("", isOn: Binding(get: { on }, set: { v in
                if v { unchecked.remove(f.id) } else { unchecked.insert(f.id) }
            }))
            .toggleStyle(.checkbox)
            .labelsHidden()
            .disabled(take.state != TakeState.done)
            VStack(alignment: .leading, spacing: 2) {
                if let p = f.place {
                    Text(p).font(Theme.mono).foregroundStyle(Palette.muted).lineLimit(1).truncationMode(.middle)
                }
                Text(f.say).font(.ui(size: 13)).foregroundStyle(Palette.text)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                Text("From: “\(f.fromText)”").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func explains(_ ex: [TakeExplain]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("What \(take.firstName) meant on the PR").font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.text2)
            ForEach(ex, id: \.url) { e in
                VStack(alignment: .leading, spacing: 2) {
                    Button { store.open(e.url) } label: {
                        Text("“\(e.comment)”").font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                            .multilineTextAlignment(.leading)
                    }
                    .buttonStyle(.plain)
                    .help(e.url)
                    Text(e.means).font(.ui(size: 12)).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.raised, radius: 8, stroke: .clear)
    }

    private var dismissed: some View {
        HStack(spacing: 6) {
            TeammateAvatar(login: take.login, name: take.name, has: take.avatar ?? false, size: 16)
            Text("\(take.firstName)'s take \(take.on), dismissed").font(.ui(size: 12)).foregroundStyle(Palette.faint)
            Spacer()
        }
    }
}

/// "Get a teammate's take" entries for a menu: the work's likely reviewers
/// first, then everyone else, and the same on a helper instead.
struct TakeMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let people = store.likely(for: work.id)
        let reviewers = Set((store.reviewers[work.id]?.reviewers ?? []).map(\.login))
        if let why = store.takeBlocker(work) {
            // Menus don't show help: the reason is the item.
            Button(why) {}.disabled(true)
        } else if people.isEmpty {
            if store.teammates.isEmpty {
                Button("Add a teammate…") { store.openTeammates() }
            } else {
                Button("No teammate's profile is built yet") {}.disabled(true)
                Button("Open Teammates…") { store.openTeammates() }
            }
        } else {
            let first = people.filter { reviewers.contains($0.login) }
            let rest = people.filter { !reviewers.contains($0.login) }
            if !first.isEmpty {
                Section("Likely reviewers") {
                    ForEach(first) { t in TakePersonButton(work: work, teammate: t) }
                }
            }
            if !rest.isEmpty {
                Section(first.isEmpty ? "Teammates" : "Everyone else") {
                    ForEach(rest) { t in TakePersonButton(work: work, teammate: t) }
                }
            }
            if !store.takeHelpers.isEmpty {
                Divider()
                ForEach(store.takeHelpers, id: \.self) { h in
                    Menu("Run with \(h) instead of the agent") {
                        ForEach(people) { t in TakePersonButton(work: work, teammate: t, helper: h) }
                    }
                }
            }
        }
    }
}

/// One teammate in a take menu. While their take on the work is still
/// running, the item says so instead of starting another.
struct TakePersonButton: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let teammate: Teammate
    var helper: String? = nil
    var label: String? = nil
    var request: StartPreReview? = nil

    var body: some View {
        let _ = RenderCount.hit("TakePersonButton")
        let why = store.takeBlocker(work, teammate)
        let title = label ?? store.menuName(teammate)
        Button(why == nil ? title : "\(title) (\(why!))") {
            store.take(work.id, request ?? StartPreReview(login: teammate.login, helper: helper))
        }
        .disabled(why != nil)
        .help(why ?? "")
    }
}

/// The work header's "Get a teammate's take" menu.
struct TakeButton: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let _ = RenderCount.hit("TakeButton")
        Menu {
            TakeMenuItems(work: work)
        } label: {
            HStack(spacing: 5) {
                Image(systemName: TeammateSymbol.name).font(.ui(size: 11, weight: .medium))
                Text("Take")
                Image(systemName: "chevron.down").font(.ui(size: 9, weight: .semibold))
            }
            .font(.ui(size: 12, weight: .medium))
            .foregroundStyle(Palette.text2)
            .padding(.horizontal, 9)
            .frame(height: 26)
            .surface(Palette.card, radius: 8, stroke: Palette.input)
        }
        .modifier(ThemedMenuStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Get a teammate's take")
        .help(store.takeBlocker(work) ?? "Get a teammate's take: review the work's plan, changes or PR the way they would")
        .task(id: work.id) { await store.loadReviewers(work.id) }
    }
}

/// "Get <name>'s take on this" for one chat message.
struct MessageTakeItems: View {
    @Environment(AppStore.self) private var store
    let item: ChatItem
    let work: Work

    var body: some View {
        let people = store.likely(for: work.id)
        if !people.isEmpty {
            Divider()
            if let why = store.takeBlocker(work) {
                Button("Get a teammate's take (\(why))") {}.disabled(true)
            } else {
                ForEach(people.prefix(6)) { t in
                    TakePersonButton(work: work, teammate: t, label: "Get \(t.firstName)'s take on this",
                                     request: StartPreReview.on(item, as: t.login))
                }
            }
        }
    }
}

/// "Who will review this" in the details panel: suggested from what the
/// work changes, asked on its PR, or added by the user; each one's habits
/// are in the agent's CLAUDE.md.
struct ReviewersSection: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let list = store.reviewers[work.id]?.reviewers ?? []
        let others = store.teammates.filter { t in t.hasProfile && !list.contains(where: { $0.login == t.login }) }
        VStack(alignment: .leading, spacing: 7) {
            SectionLabel(text: "Who will review this").padding(.leading, 4)
            VStack(alignment: .leading, spacing: 9) {
                if let note = store.reviewers[work.id]?.note, !note.isEmpty {
                    Text(note).font(.ui(size: 12)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
                } else if list.isEmpty {
                    Text(store.teammates.isEmpty ? "Add teammates to see who will likely review this." : "No one yet. Lasagna suggests reviewers once the work changes files they look after.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(list) { r in ReviewerRow(work: work, reviewer: r) }
                if let g = store.reviewers[work.id]?.guest, store.teammate(g.login) == nil { GuestHintRow(hint: g) }
                HStack {
                    if store.teammates.isEmpty {
                        Button("Add a teammate…") { store.openTeammates() }
                            .buttonStyle(LasagnaButton(kind: .quiet)).controlSize(.small)
                    } else {
                        Menu {
                            ForEach(others) { t in Button(store.menuName(t)) { store.setReviewer(work.id, t.login, remove: false) } }
                        } label: {
                            Label("Add reviewer", systemImage: "plus").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                        }
                        .modifier(ThemedMenuStyle())
                        .menuIndicator(.hidden)
                        .fixedSize()
                        .disabled(others.isEmpty || store.takeBlocker(work) != nil)
                        .help(store.takeBlocker(work) ?? (others.isEmpty ? "Every teammate with a profile is on it already" : "Add a teammate to this work's reviewers"))
                    }
                    Spacer()
                }
                if !list.isEmpty {
                    Text("Their preferences are in the agent's instructions, so it plans and writes with them in mind.")
                        .font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.text)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        }
        .task(id: work.id) { await store.loadReviewers(work.id) }
    }
}

struct ReviewerRow: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let reviewer: WorkReviewer
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 8) {
            TeammateAvatar(login: reviewer.login, name: reviewer.name, has: reviewer.avatar ?? false, size: 20)
            Button((reviewer.name?.isEmpty == false ? reviewer.name! : reviewer.login)) { store.openTeammates(login: reviewer.login) }
                .buttonStyle(.plain)
                .lineLimit(1)
            GuestTag(login: reviewer.login)
            Text(reviewer.why).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(1)
            Spacer(minLength: 0)
            Button { store.setReviewer(work.id, reviewer.login, remove: true) } label: {
                Image(systemName: "xmark").font(.ui(size: 9, weight: .bold)).foregroundStyle(Palette.muted)
                    .frame(width: 18, height: 18)
                    .background(Palette.hover, in: RoundedRectangle(cornerRadius: Theme.r(5)))
            }
            .buttonStyle(.plain)
            .opacity(hovering ? 1 : 0)
            .help("Take \(reviewer.login) off this work's reviewers")
            .accessibilityLabel("Remove \(reviewer.login)")
        }
        .onHover { hovering = $0 }
        .contextMenu {
            let first = reviewer.name?.split(separator: " ").first.map(String.init) ?? reviewer.login
            if let t = store.teammate(reviewer.login) {
                TakePersonButton(work: work, teammate: t, label: "Get \(first)'s take")
            } else {
                Button("Get \(first)'s take (no profile yet)") {}.disabled(true)
            }
            Button("Remove", role: .destructive) { store.setReviewer(work.id, reviewer.login, remove: true) }
        }
    }
}

/// A small menu on an agent message, on hover: get a teammate's take on
/// exactly this message (a plan, usually).
struct MessageTakeButton: View {
    @Environment(AppStore.self) private var store
    let item: ChatItem
    let work: Work
    @State private var hovering = false

    var body: some View {
        let _ = RenderCount.hit("MessageTakeButton")
        if store.hasTakePeople {
            // The menu is only made while the pointer is over its spot: it
            // can't be seen before then, and a menu for every reply in the
            // chat made each one slow to draw.
            ZStack {
                if hovering {
                    menu
                } else {
                    Color.clear.frame(width: 24, height: 22)
                }
            }
            .contentShape(Rectangle())
            .onHover { hovering = $0 }
            .help("Get a teammate's take on this message")
        }
    }

    private var menu: some View {
        Menu {
            let people = store.likely(for: work.id)
            if let why = store.takeBlocker(work) {
                Button(why) {}.disabled(true)
            } else {
                ForEach(people.prefix(6)) { t in
                    TakePersonButton(work: work, teammate: t, label: "Get \(t.firstName)'s take on this",
                                     request: StartPreReview.on(item, as: t.login))
                }
            }
        } label: {
            Image(systemName: TeammateSymbol.name).font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.muted)
                .frame(width: 24, height: 22)
        }
        .modifier(ThemedMenuStyle())
        .menuIndicator(.hidden)
        .fixedSize()
    }
}

/// Brings the folded sidebar back, at the top left of a page.
struct ShowSidebarButton: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        if store.sidebarCollapsed {
            IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
                .padding(.leading, 80)
                .frame(height: Theme.topBar)
        }
    }
}
