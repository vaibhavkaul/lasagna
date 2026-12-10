import SwiftUI

/// The symbol Teammates uses everywhere.
enum TeammateSymbol {
    static let name = "person.2"
}

/// Someone's GitHub avatar, round, falling back to their initials on a
/// tint of their own.
struct TeammateAvatar: View {
    @Environment(AppStore.self) private var store
    let login: String
    var name: String?
    var has: Bool = false
    var size: CGFloat = 36
    /// GitHub's address for the picture, for someone not saved yet (the
    /// lookup when adding them).
    var url: String?

    var body: some View {
        Group {
            if let img = store.avatar(login, has: has) {
                Image(nsImage: img).resizable().interpolation(.high).aspectRatio(contentMode: .fill)
            } else if let url, url.hasPrefix("https://"), let u = URL(string: url) {
                AsyncImage(url: u) { phase in
                    if let img = phase.image {
                        img.resizable().interpolation(.high).aspectRatio(contentMode: .fill)
                    } else {
                        initials
                    }
                }
            } else {
                initials
            }
        }
        .frame(width: size, height: size)
        .clipShape(Circle())
        .overlay(Circle().strokeBorder(Palette.border.opacity(0.6), lineWidth: 0.5))
        .accessibilityLabel(name ?? login)
    }

    private var initials: some View {
        let tint = Palette.repo(login)
        return Text(Teammate.initials(name?.isEmpty == false ? name! : login))
            .font(.ui(size: size * 0.36, weight: .bold))
            .foregroundStyle(tint)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(tint.opacity(0.18))
    }
}

/// The Teammates page: how the people the user works with review and write
/// code, as cards; one opens as a profile.
struct TeammatesPage: View {
    @Environment(AppStore.self) private var store
    /// The first-visit banner: kept up for this visit once seen.
    @State private var banner = false

    static let privacy = "Built only from what your GitHub login can already see, and kept on this Mac. Profiles describe how someone reviews and writes code; they don't rate anyone."

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                Group {
                    if let login = store.openTeammate, let t = store.teammate(login) {
                        if t.isGuest { GuestProfile(teammate: t) } else { TeammateProfile(teammate: t) }
                    } else {
                        list(proxy)
                    }
                }
                .frame(maxWidth: 900, alignment: .leading)
                .padding(.horizontal, 24)
                .padding(.top, 20)
                .padding(.bottom, 32)
                .frame(maxWidth: .infinity, alignment: .center)
            }
        }
        .padding(.top, Theme.topBar - 20)
        .background(Palette.canvas)
        .task {
            // The sidebar's pill clears once the page opens; the banner
            // stays for this visit.
            if store.suggestions.new == true {
                banner = true
                await store.seeSuggestions()
            }
        }
    }

    private var showBanner: Bool {
        (banner || store.suggestions.new == true) && store.suggestions.hidden != true && !store.openSuggestions.isEmpty
            && store.openTeammate == nil
    }

    private var columns: [GridItem] {
        [GridItem(.flexible(), spacing: 12, alignment: .top), GridItem(.flexible(), spacing: 12, alignment: .top),
         GridItem(.flexible(), spacing: 12, alignment: .top)]
    }

    private func list(_ proxy: ScrollViewProxy) -> some View {
        VStack(alignment: .leading, spacing: 22) {
            HStack(alignment: .top, spacing: Theme.large) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Teammates").font(.ui(size: 22, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("How the people you work with review and write code. Lasagna uses it when your agents plan, and to get their take on your work the way they would.")
                        .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer()
                Button { store.addSheet = AddSheetRequest(guest: false) } label: { Label("Add teammate", systemImage: "plus") }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .help("Build a profile from someone's GitHub reviews and PRs: from your org, or anyone on GitHub as a guest")
            }
            if showBanner {
                SuggestionsBanner(see: {
                    banner = false
                    Task { await store.seeSuggestions() }
                    withAnimation { proxy.scrollTo("suggested", anchor: .top) }
                }, notNow: {
                    banner = false
                    Task { await store.seeSuggestions() }
                })
            }
            if let ready = store.readyGuest() { GuestReadyCard(teammate: ready) }
            section("Your team", detail: store.team.isEmpty ? nil : "from your org · \(store.team.count)") {
                if store.team.isEmpty {
                    EmptyNote(symbol: TeammateSymbol.name, title: "No teammates yet",
                              detail: "Add the people who review your PRs. Lasagna reads how they review and write code and keeps it as a profile you can edit.")
                        .frame(maxWidth: .infinity)
                        .surface(Palette.card, radius: 12)
                } else {
                    LazyVGrid(columns: columns, alignment: .leading, spacing: 12) {
                        ForEach(store.team) { t in TeammateCard(teammate: t) }
                    }
                }
            }
            section("Guests", detail: "from public GitHub · simulated from their public reviews · \(store.guests.count)") {
                LazyVGrid(columns: columns, alignment: .leading, spacing: 12) {
                    ForEach(store.guests) { t in TeammateCard(teammate: t) }
                    AddGuestTile()
                }
            }
            suggestions.id("suggested")
            Text(Self.privacy + " Guests are read only from public GitHub, and Lasagna never posts, mentions or contacts them.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    @ViewBuilder private var suggestions: some View {
        if store.suggestions.hidden == true {
            Button("Show suggested guests") { store.hideSuggestions(false) }
                .buttonStyle(LasagnaButton(kind: .quiet)).controlSize(.small)
        } else if !store.openSuggestions.isEmpty {
            if store.guests.contains(where: \.isBuilding) {
                SuggestionChips()
            } else {
                SuggestedGuests()
            }
        }
    }

    private func section(_ title: String, detail: String?, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                if let detail { Text(detail).font(.ui(size: 12)).foregroundStyle(Palette.muted) }
            }
            content()
        }
    }
}

/// One teammate on the page: who, from what, and their top asks; or how
/// far their profile's build got.
struct TeammateCard: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate
    @State private var hovering = false
    @State private var refreshing = false

    var body: some View {
        let t = teammate
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, url: t.avatarUrl)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        Text(t.display).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                        if t.isGuest { GuestBadge() }
                    }
                    Text(Self.subtitle(t))
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
                }
                Spacer(minLength: 6)
                if !t.isBuilding, !t.isGuest, let d = t.updatedDate {
                    Text(RuleText.ago(d)).font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
            }
            if let b = t.build {
                Text("Building profile: " + b.message).font(.ui(size: 12)).foregroundStyle(Palette.warning).lineLimit(2)
                ProgressBar(fraction: b.fraction)
                if t.isGuest {
                    Text("You can leave this page; it keeps going.").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                }
                Button("Stop") { store.stopTeammate(t.login) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
            } else {
                if t.isBuilt {
                    Text("From " + t.counts).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                if let e = t.error, !e.isEmpty {
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).lineLimit(3)
                        .fixedSize(horizontal: false, vertical: true)
                    Button("Refresh…") { refresh(t) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .controlSize(.small)
                        .help("Change how far back and which repos, then build again (option-click: build again as it is)")
                }
                let asks = Array((t.asks ?? []).prefix(3))
                if !asks.isEmpty {
                    ChipFlow(spacing: 6) {
                        ForEach(asks) { a in
                            Text(a.text).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                                .lineLimit(1)
                                .padding(.horizontal, 8).padding(.vertical, 3)
                                .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
                        }
                    }
                } else if t.isBuilt && (t.error ?? "").isEmpty {
                    Text("Nothing to sum up yet in what was read.").font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
                if t.isGuest && t.isBuilt {
                    StrengthBar(strength: t.strength, detail: t.expertiseLine)
                }
            }
        }
        .padding(Theme.large)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(hovering && !t.isBuilding ? Palette.hover : Palette.card, radius: 12)
        .contentShape(Rectangle())
        .onHover { hovering = $0 }
        .onTapGesture { if !t.isBuilding { store.openTeammate = t.login } }
        .contextMenu {
            Button("Open Profile") { store.openTeammate = t.login }
            Button("Refresh…") { refreshing = true }.disabled(t.isBuilding)
            Button("Refresh Now") { store.refreshTeammate(t.login) }.disabled(t.isBuilding)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .sheet(isPresented: $refreshing) { RefreshTeammateSheet(teammate: t) }
    }

    private func refresh(_ t: Teammate) {
        if NSEvent.modifierFlags.contains(.option) { store.refreshTeammate(t.login) } else { refreshing = true }
    }

    /// "@dortiz · billing-service, api"; a guest's "@mkovacs · quill-db/quill
    /// · 382 comments".
    static func subtitle(_ t: Teammate) -> String {
        guard t.isGuest else { return "@\(t.login)" + (t.repoNames.isEmpty ? "" : " · " + t.repoNames) }
        var s = "@" + t.login
        if let r = t.repos?.first { s += " · " + r }
        if t.isBuilt { s += " · \(t.readComments ?? 0) comments" } else if t.isBuilding { s += " · building" }
        return s
    }
}

/// A thin bar for a build's progress.
struct ProgressBar: View {
    let fraction: Double

    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.border)
                Capsule().fill(Palette.primary).frame(width: max(4, g.size.width * min(max(fraction, 0), 1)))
            }
        }
        .frame(height: 4)
    }
}

/// Lays chips out in rows that wrap.
struct ChipFlow: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var x: CGFloat = 0, y: CGFloat = 0, row: CGFloat = 0, widest: CGFloat = 0
        for v in subviews {
            let s = v.sizeThatFits(ProposedViewSize(width: width, height: nil))
            if x > 0 && x + s.width > width {
                y += row + spacing
                x = 0
                row = 0
            }
            x += s.width + spacing
            row = max(row, s.height)
            widest = max(widest, x - spacing)
        }
        return CGSize(width: proposal.width ?? widest, height: y + row)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX, y = bounds.minY, row: CGFloat = 0
        for v in subviews {
            let s = v.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
            if x > bounds.minX && x + s.width > bounds.maxX {
                y += row + spacing
                x = bounds.minX
                row = 0
            }
            v.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: min(s.width, bounds.width), height: s.height))
            x += s.width + spacing
            row = max(row, s.height)
        }
    }
}

/// One teammate's profile: what they ask for, how they write, what
/// they've blocked; each line editable, with links to where it came from.
struct TeammateProfile: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate
    @State private var confirmRemove = false
    @State private var picking = false
    @State private var refreshing = false

    var body: some View {
        let t = teammate
        VStack(alignment: .leading, spacing: 18) {
            Button { store.openTeammate = nil } label: {
                Label("Teammates", systemImage: "chevron.left").font(.ui(size: 12, weight: .medium))
            }
            .buttonStyle(.plain)
            .foregroundStyle(Palette.muted)
            header(t)
            if let b = t.build {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Building profile: " + b.message).font(.ui(size: 12)).foregroundStyle(Palette.warning)
                    ProgressBar(fraction: b.fraction)
                }
            }
            if let e = t.error, !e.isEmpty, !t.isBuilding {
                HStack(spacing: 10) {
                    Label(e, systemImage: "exclamationmark.circle.fill").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                        .fixedSize(horizontal: false, vertical: true)
                    Button("Refresh…") { refresh(t) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .controlSize(.small)
                }
            }
            ProfileSectionView(teammate: t, section: ProfileSection.asks, title: "What \(t.firstName) asks for in reviews", ranked: true)
            HStack(alignment: .top, spacing: 12) {
                ProfileSectionView(teammate: t, section: ProfileSection.style, title: "How \(t.firstName) writes code", ranked: false)
                ProfileSectionView(teammate: t, section: ProfileSection.blocks, title: "Has blocked a PR for", ranked: false)
            }
            Text("Your edits stay when the profile refreshes. Lines link to the comments they came from. " + TeammatesPage.privacy)
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .confirmationDialog("Remove \(t.display)?", isPresented: $confirmRemove) {
            Button("Remove", role: .destructive) { store.removeTeammate(t.login) }
        } message: {
            Text("Their profile and your edits to it are deleted from this Mac, and they come off every work's reviewers.")
        }
        .sheet(isPresented: $picking) { PickWorkSheet(teammate: t) }
        .sheet(isPresented: $refreshing) { RefreshTeammateSheet(teammate: t) }
    }

    /// Opens the refresh sheet; option-click builds again as it is.
    private func refresh(_ t: Teammate) {
        if NSEvent.modifierFlags.contains(.option) { store.refreshTeammate(t.login) } else { refreshing = true }
    }

    private func header(_ t: Teammate) -> some View {
        HStack(alignment: .center, spacing: 14) {
            TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, size: 52, url: t.avatarUrl)
            VStack(alignment: .leading, spacing: 3) {
                Text(t.display).font(.ui(size: 22, weight: .semibold)).foregroundStyle(Palette.text)
                Text(subtitle(t)).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                Text(t.settings).font(.ui(size: 12)).foregroundStyle(Palette.faint)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 12)
            Button("Refresh…") { refresh(t) }
                .buttonStyle(LasagnaButton(kind: .secondary))
                .disabled(t.isBuilding)
                .help("Change how far back and which repos, then read their reviews and PRs again (option-click: as it is; also every two weeks)")
            Button("Get \(t.firstName)'s take on a work…") { picking = true }
                .buttonStyle(LasagnaButton(kind: .primary))
                .disabled(!t.hasProfile)
            Menu {
                Button("Refresh now") { store.refreshTeammate(t.login) }.disabled(t.isBuilding)
                Button("Open on GitHub") { store.open("https://github.com/" + t.login) }
                Divider()
                Button("Remove \(t.firstName)…", role: .destructive) { confirmRemove = true }
            } label: {
                Image(systemName: "ellipsis").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.muted)
                    .frame(width: 28, height: 28)
            }
            .modifier(ThemedMenuStyle())
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel("More")
        }
    }

    private func subtitle(_ t: Teammate) -> String {
        var s = "@" + t.login
        if t.isBuilt {
            s += " · from " + t.counts
            if !t.repoNames.isEmpty { s += " in " + t.repoNames }
            if let d = t.updatedDate { s += " · updated " + RuleText.ago(d) }
        }
        if let c = t.capped, !c.isEmpty { s += " · read " + c }
        return s
    }
}

/// A section of a profile, its lines editable in place.
struct ProfileSectionView: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate
    let section: String
    let title: String
    let ranked: Bool
    @State private var editing: String?
    @State private var draft = ""
    @State private var adding = false

    var body: some View {
        let lines = teammate.lines(section)
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
            if lines.isEmpty && !adding {
                Text(teammate.isBuilding ? "Reading…" : "Nothing yet.").font(.ui(size: 13)).foregroundStyle(Palette.faint)
            }
            ForEach(lines) { l in
                if editing == l.id {
                    editor(save: {
                        store.editTeammate(teammate.login, ProfileEdit(section: section, id: l.id, text: draft))
                        editing = nil
                    })
                } else {
                    row(l)
                }
            }
            if adding {
                editor(save: {
                    store.editTeammate(teammate.login, ProfileEdit(section: section, text: draft))
                    adding = false
                })
            } else {
                Button { draft = ""; editing = nil; adding = true } label: { Label("Add a line", systemImage: "plus") }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                    .controlSize(.small)
            }
        }
        .padding(Theme.large)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .surface(Palette.card, radius: 12)
    }

    private func row(_ l: ProfileLine) -> some View {
        HStack(alignment: .top, spacing: 10) {
            if ranked || l.count != nil {
                Text("\(l.count ?? 0)")
                    .font(.ui(size: 11, weight: .bold).monospacedDigit())
                    .foregroundStyle(Palette.text2)
                    .frame(minWidth: 22, minHeight: 20)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(6), style: .continuous))
                    .opacity(l.count == nil ? 0 : 1)
            }
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(l.text).font(.ui(size: 13)).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                    if l.isMine {
                        Text("YOUR EDIT").font(.ui(size: 9, weight: .bold)).foregroundStyle(Palette.primary)
                            .padding(.horizontal, 5).frame(height: 15)
                            .background(Palette.primary.opacity(0.12), in: RoundedRectangle(cornerRadius: Theme.r(4)))
                    }
                }
                let ev = l.evidence ?? []
                if !ev.isEmpty {
                    HStack(spacing: 4) {
                        Text("e.g.").foregroundStyle(Palette.faint)
                        ForEach(Array(ev.enumerated()), id: \.offset) { n, u in
                            Button(Self.label(u)) { store.open(u) }
                                .buttonStyle(.plain)
                                .foregroundStyle(Palette.primary)
                                .help(u)
                            if n < ev.count - 1 { Text(",").foregroundStyle(Palette.faint) }
                        }
                    }
                    .font(.ui(size: 12))
                }
            }
            Spacer(minLength: 4)
            IconButton(symbol: "pencil", help: "Edit this line") {
                draft = l.text
                adding = false
                editing = l.id
            }
            .accessibilityLabel("Edit this line")
        }
        .contextMenu {
            Button("Edit") { draft = l.text; editing = l.id }
            Button("Delete", role: .destructive) {
                store.editTeammate(teammate.login, ProfileEdit(section: section, id: l.id, delete: true))
            }
        }
    }

    private func editor(save: @escaping () -> Void) -> some View {
        HStack(spacing: 6) {
            TextField("", text: $draft, prompt: Text("A short line, e.g. Log every new error path").foregroundStyle(Palette.faint))
                .textFieldStyle(.plain)
                .font(.ui(size: 13))
                .padding(.horizontal, 8)
                .frame(height: 28)
                .surface(Palette.canvas, radius: 7, stroke: Palette.input)
                .onSubmit { if !draft.trimmingCharacters(in: .whitespaces).isEmpty { save() } }
                .onExitCommand { editing = nil; adding = false }
            Button("Save", action: save)
                .buttonStyle(LasagnaButton(kind: .primary))
                .controlSize(.small)
                .disabled(draft.trimmingCharacters(in: .whitespaces).isEmpty)
            Button("Cancel") { editing = nil; adding = false }
                .buttonStyle(LasagnaButton(kind: .quiet))
                .controlSize(.small)
        }
    }

    /// "#815" for a link to a PR or one of its comments.
    static func label(_ url: String) -> String {
        if let r = url.range(of: "/pull/") {
            let rest = url[r.upperBound...]
            let n = rest.prefix { $0.isNumber }
            if !n.isEmpty { return "#" + n }
        }
        return "comment"
    }
}

/// Picks an open work for a teammate's take, from the profile page.
struct PickWorkSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let teammate: Teammate

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Get \(teammate.firstName)'s take on a work").font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Lasagna reviews the work's plan, changes or PR, whichever it's at, the way \(teammate.firstName) would.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            ScrollView {
                VStack(spacing: 2) {
                    ForEach(store.works) { w in
                        let why = store.takeBlocker(w, teammate)
                        Button {
                            store.take(w.id, StartPreReview(login: teammate.login))
                            dismiss()
                            store.select(w.id)
                        } label: {
                            HStack(spacing: 8) {
                                if let r = w.repoNames.first { RepoBadge(name: r) }
                                Text(w.summary).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(1)
                                Spacer()
                                if let why { Text(why).font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1) }
                                else if let n = w.node { Text(n).font(.ui(size: 11)).foregroundStyle(Palette.node) }
                            }
                            .padding(.horizontal, 10).frame(height: 30)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(why != nil)
                        .help(why ?? "")
                    }
                }
            }
            .frame(maxHeight: 320)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.buttonStyle(LasagnaButton(kind: .secondary)).keyboardShortcut(.cancelAction)
            }
        }
        .padding(22)
        .frame(width: 480)
        .background(Palette.card)
    }
}

/// Adding a teammate: who (looked up on GitHub), which repos, what to
/// learn from and how far back. Building runs in the background.
struct AddTeammateSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var login: String
    @State private var lookup: TeammateLookup?
    @State private var looking = false
    @State private var lookError: String?
    @State private var picked: Set<String>
    @State private var others: [String] = []
    @State private var other = ""
    @State private var addingOther = false
    @State private var comments = true
    @State private var prs = true
    @State private var since = "6m"
    @State private var saving = false
    @State private var saveError: String?
    @State private var lookTask: Task<Void, Never>?
    private let live: Bool

    init(preview: TeammateLookup? = nil, login: String = "") {
        _login = State(initialValue: preview?.login ?? login)
        _lookup = State(initialValue: preview)
        _picked = State(initialValue: Self.preselect(preview?.repos ?? []))
        live = preview == nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Add a teammate").font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Lasagna reads how they review and write code on GitHub and sums it up as a profile you can edit.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("GitHub username").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                TextField("", text: $login, prompt: Text("e.g. dortiz").foregroundStyle(Palette.faint))
                    .textFieldStyle(.plain)
                    .font(.ui(size: 14))
                    .padding(.horizontal, 10)
                    .frame(height: 34)
                    .surface(Palette.canvas, radius: 8, stroke: Palette.input)
                    .onChange(of: login) { _, v in look(v) }
                found
            }
            if let l = lookup {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Learn from these repos").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                    ChipFlow(spacing: 6) {
                        ForEach(l.repos.filter { !$0.repo.isEmpty }) { r in chip(r.name, on: picked.contains(r.name)) { toggle(r.name) } }
                        ForEach(others, id: \.self) { o in chip(o, on: picked.contains(o)) { toggle(o) } }
                        if addingOther {
                            TextField("", text: $other, prompt: Text("owner/name").foregroundStyle(Palette.faint))
                                .textFieldStyle(.plain).font(.ui(size: 12))
                                .padding(.horizontal, 8).frame(width: 150, height: 26)
                                .surface(Palette.canvas, radius: 7, stroke: Palette.input)
                                .onSubmit(addOther)
                        } else {
                            Button("Other repo…") { addingOther = true }
                                .buttonStyle(.plain)
                                .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                                .padding(.horizontal, 10).frame(height: 26)
                                .overlay(RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous)
                                    .strokeBorder(Palette.border, style: StrokeStyle(lineWidth: 1, dash: [3, 3])))
                        }
                    }
                }
                HStack(alignment: .top, spacing: 28) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Learn from").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                        Toggle("Their review comments", isOn: $comments).toggleStyle(.checkbox)
                        Toggle("Their own PRs", isOn: $prs).toggleStyle(.checkbox)
                    }
                    .font(.ui(size: 13))
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Going back").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                        Picker("Going back", selection: $since) {
                            ForEach(TeammateRange.all, id: \.tag) { r in Text("Last " + r.label).tag(r.tag) }
                        }
                        .labelsHidden()
                        .frame(width: 160)
                        .onChange(of: since) { _, _ in look(login, now: true) }
                    }
                }
            }
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "lock").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                Text("Uses your **gh** login, so only what you can already see. The profile stays on this Mac. A few minutes and one Claude pass.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.raised, radius: 8, stroke: .clear)
            if let e = saveError {
                Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
                Button(saving ? "Starting…" : "Build profile", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(!canSave)
            }
        }
        .padding(24)
        .frame(width: 560)
        .background(Palette.card)
        .onAppear { if live && !login.isEmpty && lookup == nil { look(login, now: true) } }
    }

    private var canSave: Bool { lookup != nil && !picked.isEmpty && (comments || prs) && !saving }

    @ViewBuilder private var found: some View {
        if looking {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Looking them up…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if let e = lookError {
            Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger)
        } else if let l = lookup {
            let shared = l.repos.filter(\.active).count
            HStack(spacing: 10) {
                TeammateAvatar(login: l.login, name: l.name, has: false, size: 32, url: l.avatarUrl)
                VStack(alignment: .leading, spacing: 1) {
                    Text(l.name?.isEmpty == false ? l.name! : l.login).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("In \(shared) \(shared == 1 ? "repo" : "repos") you work in · reviewed \(l.reviewed) PRs, opened \(l.authored) in \(Self.range(l.since))")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                }
                Spacer()
                Label("Found", systemImage: "checkmark.circle.fill").font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.success)
            }
            .padding(10)
            .surface(Palette.raised, radius: 10, stroke: .clear)
        }
    }

    /// The repos ticked at first: the five where they were most active.
    /// The rest stay on offer, unticked.
    static func preselect(_ repos: [TeammateRepoHit]) -> Set<String> {
        let active = repos.filter { $0.active && !$0.repo.isEmpty }
            .sorted { ($0.reviewed ?? 0) + ($0.authored ?? 0) > ($1.reviewed ?? 0) + ($1.authored ?? 0) }
        return Set(active.prefix(5).map(\.name))
    }

    static func range(_ s: String) -> String {
        switch s {
        case "3m": return "the last 3 months"
        case "1y": return "the last year"
        case "2y": return "the last 2 years"
        default: return "the last 6 months"
        }
    }

    private func chip(_ name: String, on: Bool, action: @escaping () -> Void) -> some View {
        RepoChip(name: name, on: on, action: action)
    }

    private func toggle(_ n: String) {
        if picked.contains(n) { picked.remove(n) } else { picked.insert(n) }
    }

    private func addOther() {
        let o = other.trimmingCharacters(in: .whitespaces)
        if !o.isEmpty && !others.contains(o) {
            others.append(o)
            picked.insert(o)
        }
        other = ""
        addingOther = false
    }

    /// Looks the login up once typing pauses.
    private func look(_ value: String, now: Bool = false) {
        guard live else { return }
        lookTask?.cancel()
        let v = value.trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "@"))
        lookup = nil
        lookError = nil
        guard !v.isEmpty else { looking = false; return }
        lookTask = Task {
            if !now { try? await Task.sleep(for: .milliseconds(600)) }
            if Task.isCancelled { return }
            looking = true
            defer { looking = false }
            do {
                let l = try await store.client.lookUpTeammate(v, since: since)
                if Task.isCancelled { return }
                lookup = l
                picked = Self.preselect(l.repos).union(others)
            } catch {
                if !Task.isCancelled { lookError = error.localizedDescription }
            }
        }
    }

    private func save() {
        guard let l = lookup else { return }
        saving = true
        saveError = nil
        Task {
            defer { saving = false }
            do {
                try await store.addTeammate(AddTeammate(login: l.login, repos: Array(picked).sorted(), since: since, comments: comments, prs: prs))
                dismiss()
            } catch {
                saveError = error.localizedDescription
            }
        }
    }
}

/// A repo to learn from, ticked or not.
struct RepoChip: View {
    let name: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                if on { Image(systemName: "checkmark").font(.ui(size: 10, weight: .bold)) }
                Text(name)
            }
            .font(.ui(size: 12, weight: .medium))
            .foregroundStyle(on ? Palette.primary : Palette.text2)
            .padding(.horizontal, 10).frame(height: 26)
            .background(on ? Palette.primary.opacity(0.14) : Palette.raised,
                        in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous)
                .strokeBorder(on ? Palette.primary.opacity(0.5) : Palette.border))
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// Refreshing a profile with other settings: how far back, which repos
/// (the saved ones ticked, the others from the add sheet's lookup), and
/// what to learn from. The settings are kept for later refreshes; the
/// user's edits stay.
struct RefreshTeammateSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let teammate: Teammate
    @State private var since: String
    @State private var picked: Set<String>
    @State private var hits: [TeammateRepoHit]?
    @State private var others: [String] = []
    @State private var other = ""
    @State private var addingOther = false
    @State private var comments: Bool
    @State private var prs: Bool
    @State private var saving = false
    @State private var saveError: String?
    private let live: Bool

    init(teammate: Teammate, preview: [TeammateRepoHit]? = nil) {
        self.teammate = teammate
        _since = State(initialValue: teammate.since ?? "6m")
        _picked = State(initialValue: Set((teammate.repos ?? []).map { $0.lowercased() }))
        _hits = State(initialValue: preview)
        _comments = State(initialValue: teammate.comments ?? true)
        _prs = State(initialValue: teammate.prs ?? true)
        live = preview == nil
    }

    /// The chips: the repos Lasagna knows, then saved ones it doesn't, then
    /// ones typed here; each as (owner/name, label).
    static func chips(saved: [String], hits: [TeammateRepoHit], typed: [String]) -> [(repo: String, label: String)] {
        var out: [(repo: String, label: String)] = []
        var seen = Set<String>()
        func add(_ repo: String, _ label: String) {
            if seen.insert(repo.lowercased()).inserted { out.append((repo, label)) }
        }
        for h in hits where !h.repo.isEmpty { add(h.repo, h.name) }
        for r in saved { add(r, r.split(separator: "/").last.map(String.init) ?? r) }
        for r in typed { add(r, r) }
        return out
    }

    var body: some View {
        let t = teammate
        VStack(alignment: .leading, spacing: 18) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Refresh \(t.firstName)'s profile").font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Lasagna reads their reviews and PRs again with these settings and keeps them for the next refresh. Your edits stay.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("Going back").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                Picker("Going back", selection: $since) {
                    ForEach(TeammateRange.all, id: \.tag) { r in Text(r.label).tag(r.tag) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(width: 340)
            }
            VStack(alignment: .leading, spacing: 8) {
                Text("Learn from these repos").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                ChipFlow(spacing: 6) {
                    ForEach(Self.chips(saved: t.repos ?? [], hits: hits ?? [], typed: others), id: \.repo) { c in
                        RepoChip(name: c.label, on: picked.contains(c.repo.lowercased())) { toggle(c.repo) }
                            .help(c.repo)
                    }
                    if hits == nil {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text("Finding other repos…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        }
                        .frame(height: 26)
                    }
                    if addingOther {
                        TextField("", text: $other, prompt: Text("owner/name").foregroundStyle(Palette.faint))
                            .textFieldStyle(.plain).font(.ui(size: 12))
                            .padding(.horizontal, 8).frame(width: 150, height: 26)
                            .surface(Palette.canvas, radius: 7, stroke: Palette.input)
                            .onSubmit(addOther)
                    } else {
                        Button("Other repo…") { addingOther = true }
                            .buttonStyle(.plain)
                            .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                            .padding(.horizontal, 10).frame(height: 26)
                            .overlay(RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous)
                                .strokeBorder(Palette.border, style: StrokeStyle(lineWidth: 1, dash: [3, 3])))
                    }
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("Learn from").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                Toggle("Their review comments", isOn: $comments).toggleStyle(.checkbox)
                Toggle("Their own PRs", isOn: $prs).toggleStyle(.checkbox)
            }
            .font(.ui(size: 13))
            Text("However far back it goes, it reads at most the 400 most recent review comments and 60 PRs.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            if let e = saveError {
                Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
                Button(saving ? "Starting…" : "Refresh profile", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(picked.isEmpty || !(comments || prs) || saving || t.isBuilding)
            }
        }
        .padding(24)
        .frame(width: 560)
        .background(Palette.card)
        .task(id: since) { await look() }
    }

    private func toggle(_ repo: String) {
        let k = repo.lowercased()
        if picked.contains(k) { picked.remove(k) } else { picked.insert(k) }
    }

    private func addOther() {
        let o = other.trimmingCharacters(in: .whitespaces)
        if !o.isEmpty && !others.contains(o) {
            others.append(o)
            picked.insert(o.lowercased())
        }
        other = ""
        addingOther = false
    }

    /// The add sheet's lookup, for the repos on offer and their counts.
    private func look() async {
        guard live else { return }
        do {
            let l = teammate.isGuest ? try await store.client.lookUpGuest(teammate.login, since: since)
                : try await store.client.lookUpTeammate(teammate.login, since: since)
            if !Task.isCancelled { hits = l.repos }
        } catch {
            if !Task.isCancelled && hits == nil { hits = [] }
        }
    }

    private func save() {
        let chosen = Self.chips(saved: teammate.repos ?? [], hits: hits ?? [], typed: others)
            .map(\.repo).filter { picked.contains($0.lowercased()) }
        saving = true
        saveError = nil
        Task {
            defer { saving = false }
            do {
                try await store.refreshTeammate(teammate.login, RefreshTeammate(repos: chosen, since: since, comments: comments, prs: prs))
                dismiss()
            } catch {
                saveError = error.localizedDescription
            }
        }
    }
}
