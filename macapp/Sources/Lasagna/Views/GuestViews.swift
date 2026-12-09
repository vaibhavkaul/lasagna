import SwiftUI

/// What opens the add sheet: on which tab, and pre-filled from a
/// suggestion or a login.
struct AddSheetRequest: Identifiable, Hashable {
    var guest: Bool
    var suggestion: GuestSuggestion?
    var login: String?

    var id: String { (guest ? "guest-" : "org-") + (suggestion?.login ?? login ?? "") }
}

/// "GUEST": on every surface a guest shows on.
struct GuestBadge: View {
    var small = false

    var body: some View {
        Text("GUEST")
            .font(.ui(size: small ? 8.5 : 9.5, weight: .bold))
            .tracking(0.4)
            .foregroundStyle(Palette.primary)
            .padding(.horizontal, small ? 4 : 5)
            .frame(height: small ? 13 : 16)
            .background(Palette.primary.opacity(0.16), in: RoundedRectangle(cornerRadius: Theme.r(5), style: .continuous))
            .fixedSize()
            .accessibilityLabel("guest, simulated from public reviews")
            .help(TeammateSource.simulated)
    }
}

/// The badge for a login when it's a guest; nothing for a teammate.
struct GuestTag: View {
    @Environment(AppStore.self) private var store: AppStore?
    let login: String
    var small = true

    var body: some View {
        if store?.teammate(login)?.isGuest == true { GuestBadge(small: small) }
    }
}

extension AppStore {
    func isGuest(_ login: String) -> Bool { teammate(login)?.isGuest == true }

    /// A name for a menu item: "Mira Kovacs (guest)".
    func menuName(_ t: Teammate) -> String { t.isGuest ? t.display + " (guest)" : t.display }
}

/// How much written review a guest rests on: a short bar and its words.
struct StrengthBar: View {
    let strength: String?
    var detail: String? = nil

    private var color: Color { strength == GuestStrength.strong ? Palette.success : Palette.warning }
    private var width: CGFloat {
        switch strength {
        case GuestStrength.strong: return 44
        case GuestStrength.medium: return 30
        default: return 16
        }
    }

    var body: some View {
        HStack(spacing: 6) {
            Capsule().fill(color).frame(width: width, height: 5)
            Text(text).font(.ui(size: 11)).foregroundStyle(strength == GuestStrength.thin ? Palette.warning : Palette.muted)
                .lineLimit(1)
        }
    }

    private var text: String {
        let base: String
        switch strength {
        case GuestStrength.strong: base = "Strong profile"
        case GuestStrength.medium: base = "Medium profile"
        case GuestStrength.thin: base = "Thin profile: few public reviews, takes will be light"
        default: base = "Profile"
        }
        guard let d = detail, !d.isEmpty, strength != GuestStrength.thin else { return base }
        return base + " · " + d
    }
}

// MARK: the Teammates page's guest parts

/// "9 people review the open source you use": over Your team, the first
/// time suggestions are ready.
struct SuggestionsBanner: View {
    @Environment(AppStore.self) private var store
    let see: () -> Void
    let notNow: () -> Void

    var body: some View {
        let s = store.openSuggestions
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 4) {
                Text("\(s.count) \(s.count == 1 ? "person reviews" : "people review") the open source you use")
                    .font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Add one as a guest and get their take on your work, simulated from their public reviews.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                HStack(spacing: -6) {
                    ForEach(s.prefix(3)) { g in
                        TeammateAvatar(login: g.login, name: g.name, size: 22, url: g.avatarUrl)
                            .overlay(Circle().strokeBorder(Palette.card, lineWidth: 2))
                    }
                    Text(Self.names(s)).font(.ui(size: 12)).foregroundStyle(Palette.text2).padding(.leading, 12)
                }
                .padding(.top, 2)
            }
            Spacer(minLength: 8)
            Button("See suggestions", action: see).buttonStyle(LasagnaButton(kind: .primary))
            Button("Not now", action: notNow).buttonStyle(LasagnaButton(kind: .quiet))
        }
        .padding(Theme.large)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.primary.opacity(0.07), radius: 12, stroke: Palette.primary.opacity(0.35))
    }

    /// "Hana Sato, Ade Okafor, Lena Vogel and 6 more".
    static func names(_ s: [GuestSuggestion]) -> String {
        let first = s.prefix(3).map(\.display)
        let more = s.count - first.count
        if more <= 0 { return ListFormatter.localizedString(byJoining: first) }
        return first.joined(separator: ", ") + " and \(more) more"
    }
}

/// The dashed "Add a guest from anywhere on GitHub" tile.
struct AddGuestTile: View {
    @Environment(AppStore.self) private var store
    @State private var hovering = false

    var body: some View {
        Button { store.addSheet = AddSheetRequest(guest: true) } label: {
            VStack(spacing: 6) {
                Image(systemName: "plus").font(.ui(size: 16, weight: .medium)).foregroundStyle(Palette.text2)
                Text("Add a guest from anywhere on GitHub").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                Text("A maintainer you learn from, a friend's open source work").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .multilineTextAlignment(.center)
            }
            .frame(maxWidth: .infinity, minHeight: 120)
            .padding(Theme.large)
            .background(hovering ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous)
                .strokeBorder(Palette.border, style: StrokeStyle(lineWidth: 1, dash: [4, 4])))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
    }
}

/// Suggested guests, in three columns: from the user's dependencies, plus
/// a few featured picks.
struct SuggestedGuests: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let open = store.openSuggestions
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text("Suggested guests").font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("People who review the open source you depend on, plus a few picks. Checked weekly in the background.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
                Button("Hide suggestions") { store.hideSuggestions(true) }
                    .buttonStyle(LasagnaButton(kind: .quiet)).controlSize(.small)
            }
            HStack(alignment: .top, spacing: 12) {
                ForEach(GuestGroup.all, id: \.tag) { g in
                    VStack(alignment: .leading, spacing: 8) {
                        SectionLabel(text: g.label.uppercased())
                        let people = open.filter { $0.group == g.tag }
                        if people.isEmpty {
                            Text("No one here yet.").font(.ui(size: 12)).foregroundStyle(Palette.faint)
                        }
                        ForEach(people) { SuggestionCard(suggestion: $0) }
                    }
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
            }
            footnote
        }
    }

    @ViewBuilder private var footnote: some View {
        let thin = store.suggestions.thin ?? []
        VStack(alignment: .leading, spacing: 3) {
            if !thin.isEmpty {
                Text("Left out as thin: " + thin.map { "@\($0.login) (\($0.blurb.map { $0 + ": " } ?? "")\($0.thin ?? "few public reviews"))" }
                    .joined(separator: " · "))
                    .font(.ui(size: 11)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
            }
            if let n = store.suggestions.note, !n.isEmpty {
                Text(n).font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
            Text("Counts include approvals; the profile build reads only written reviews.")
                .font(.ui(size: 11)).foregroundStyle(Palette.faint)
        }
    }
}

/// One suggested guest: who, why, how strong, and Add.
struct SuggestionCard: View {
    @Environment(AppStore.self) private var store
    let suggestion: GuestSuggestion

    var body: some View {
        let s = suggestion
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 8) {
                TeammateAvatar(login: s.login, name: s.name, size: 28, url: s.avatarUrl)
                VStack(alignment: .leading, spacing: 1) {
                    Text(s.display).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                    Text("@\(s.login)" + (s.blurb.map { " · " + $0 } ?? "")).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(1)
                }
                Spacer(minLength: 4)
                Button("Add") { store.addGuest(from: s) }
                    .buttonStyle(LasagnaButton(kind: .secondary)).controlSize(.small)
            }
            Text(s.reason).font(.ui(size: 12)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 6) {
                Capsule().fill(s.strength == GuestStrength.strong ? Palette.success : Palette.warning)
                    .frame(width: s.strength == GuestStrength.strong ? 28 : 18, height: 4)
                Text(s.strengthLine).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(2)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
        .contextMenu {
            Button("Add as guest…") { store.addGuest(from: s) }
            Button("Open on GitHub") { store.open("https://github.com/" + s.login) }
            Divider()
            Button("Don't suggest \(s.firstName)") { store.dismissSuggestion(s.login) }
        }
    }
}

/// Suggestions folded to chips while a guest builds, so the page doesn't
/// keep selling.
struct SuggestionChips: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let open = store.openSuggestions
        VStack(alignment: .leading, spacing: 8) {
            SectionLabel(text: "SUGGESTED GUESTS · \(open.count) LEFT")
            ChipFlow(spacing: 6) {
                ForEach(open.prefix(3)) { s in
                    Button { store.addGuest(from: s) } label: {
                        HStack(spacing: 6) {
                            TeammateAvatar(login: s.login, name: s.name, size: 18, url: s.avatarUrl)
                            Text(s.display).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text)
                            if let b = s.blurb { Text(b).font(.ui(size: 11)).foregroundStyle(Palette.muted) }
                        }
                        .padding(.horizontal, 8).frame(height: 28)
                        .surface(Palette.card, radius: 8)
                    }
                    .buttonStyle(.plain)
                }
                if open.count > 3 {
                    Text("+\(open.count - 3) more").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        .padding(.horizontal, 8).frame(height: 28)
                }
            }
        }
    }
}

/// A guest just built: what it read, and a way to try them at once.
struct GuestReadyCard: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate

    var body: some View {
        let t = teammate
        let work = store.tryWork(for: t)
        let repo = work?.repoNames.first ?? (t.fits ?? []).first(where: \.fit)?.repo
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, size: 30, url: t.avatarUrl)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text("\(t.firstName) is ready").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                        GuestBadge(small: true)
                    }
                    Text("Built from \(t.readComments ?? 0) public review comments in \(t.repoList)")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                }
                Spacer()
                Button("Open profile") { store.openTeammates(login: t.login) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                IconButton(symbol: "xmark", help: "Done") { store.seenReady.insert(t.login.lowercased()) }
            }
            VStack(alignment: .leading, spacing: 8) {
                SectionLabel(text: "TRY IT NOW")
                if let w = work {
                    HStack(spacing: 8) {
                        if let r = w.repoNames.first { RepoBadge(name: r) }
                        Text(w.summary).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                        Spacer(minLength: 6)
                        Button("Get \(t.firstName)'s take on it") {
                            store.seenReady.insert(t.login.lowercased())
                            store.take(w.id, StartPreReview(login: t.login))
                            store.select(w.id)
                        }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(store.takeBlocker(w, t) != nil)
                    }
                } else {
                    Text("No open work fits \(t.firstName) yet. Start one, or get a take on any work from the profile.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                HStack(spacing: 8) {
                    Text("Or keep \(t.firstName) around").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    Button("Pair with \(t.firstName) on new \(repo ?? "") work") { store.pairOnNewWork(t.login) }
                        .buttonStyle(LasagnaButton(kind: .secondary)).controlSize(.small)
                    if let repo {
                        Button("Before a PR in \(repo), get \(t.firstName)'s take") { store.composeBeforePR(t, repo: repo) }
                            .buttonStyle(LasagnaButton(kind: .secondary)).controlSize(.small)
                    }
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.raised, radius: 10, stroke: .clear)
        }
        .padding(Theme.large)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12, stroke: Palette.success.opacity(0.5))
    }
}

extension AppStore {
    /// New work, paired with someone from the start.
    func pairOnNewWork(_ login: String) {
        newWorkPair = login
        sheet = .newWork
    }

    /// The Workflows page with a Before-PR sentence written, ready to read
    /// and turn on.
    func composeBeforePR(_ t: Teammate, repo: String) {
        composeRule = "Before a PR is opened in \(repo), get a take from \(t.firstName), then fix, then open"
        showTeammates = false
        showWorkflows = true
    }
}

// MARK: the guest profile

/// A guest's profile: the teammate sections, plus What they review,
/// Expertise, where they fit the user's code and how to use them.
struct GuestProfile: View {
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
                Label(e, systemImage: "exclamationmark.circle.fill").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(alignment: .top, spacing: 12) {
                VStack(alignment: .leading, spacing: 12) {
                    ProfileSectionView(teammate: t, section: ProfileSection.asks, title: "What they ask for", ranked: true)
                    ProfileSectionView(teammate: t, section: ProfileSection.reviews, title: "What they review", ranked: true)
                    ProfileSectionView(teammate: t, section: ProfileSection.blocks, title: "What they've blocked PRs for", ranked: false)
                    ProfileSectionView(teammate: t, section: ProfileSection.style, title: "How they write code", ranked: false)
                }
                .frame(maxWidth: .infinity)
                VStack(alignment: .leading, spacing: 12) {
                    expertise(t)
                    fits(t)
                    use(t)
                }
                .frame(width: 300)
            }
            Text("“What they review” comes from the PRs they approve, silent approvals included; “What they ask for” only from what they write. Your edits stay when the profile refreshes.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
        .confirmationDialog("Remove \(t.display)?", isPresented: $confirmRemove) {
            Button("Remove guest", role: .destructive) { store.removeTeammate(t.login) }
        } message: {
            Text("Their profile and your edits are deleted from this Mac, and they come off every work.")
        }
        .sheet(isPresented: $picking) { PickWorkSheet(teammate: t) }
        .sheet(isPresented: $refreshing) { RefreshTeammateSheet(teammate: t) }
        .onAppear { store.seenReady.insert(t.login.lowercased()) }
    }

    private func header(_ t: Teammate) -> some View {
        HStack(alignment: .center, spacing: 14) {
            TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, size: 52, url: t.avatarUrl)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 8) {
                    Text(t.display).font(.ui(size: 22, weight: .semibold)).foregroundStyle(Palette.text)
                    GuestBadge()
                }
                Text(Self.subtitle(t)).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    StrengthBar(strength: t.strength)
                    if let f = t.filtered, f > 0 {
                        Text("\(f) \(f == 1 ? "reply" : "replies") on their own PRs filtered out")
                            .font(.ui(size: 11)).foregroundStyle(Palette.faint)
                            .help("Comments they wrote on their own PRs (\"Rebased again\", \"Fixed in …\") aren't reviews, so the profile leaves them out.")
                    }
                }
            }
            Spacer(minLength: 12)
            Button("Refresh…") { refreshing = true }
                .buttonStyle(LasagnaButton(kind: .secondary))
                .disabled(t.isBuilding)
            Button("Open on GitHub") { store.open("https://github.com/" + t.login) }
                .buttonStyle(LasagnaButton(kind: .secondary))
        }
    }

    /// "@mkovacs · simulated from 382 public review comments and 50 PRs in
    /// quill-db/quill, quill-db/quill-go · last 12 months · built Dec 9".
    static func subtitle(_ t: Teammate) -> String {
        var s = "@" + t.login
        if t.isBuilt {
            s += " · simulated from \(t.readComments ?? 0) public review comments and \(t.readPrs ?? 0) PRs"
            if !t.repoList.isEmpty { s += " in " + t.repoList }
            s += " · " + TeammateRange.short(t.since)
            if let d = t.updatedDate { s += " · built " + d.formatted(.dateTime.month(.abbreviated).day()) }
        } else {
            s += " · " + TeammateSource.simulated
        }
        return s
    }

    private func panel(_ title: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
            content()
        }
        .padding(Theme.large)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    private func expertise(_ t: Teammate) -> some View {
        panel("Expertise") {
            let e = t.expertise ?? []
            if e.isEmpty {
                Text(t.isBuilding ? "Reading…" : "Nothing yet.").font(.ui(size: 13)).foregroundStyle(Palette.faint)
            }
            ChipFlow(spacing: 6) {
                ForEach(e, id: \.self) { x in
                    Text(x.name).font(.ui(size: 12, weight: x.kind == ExpertiseKind.language ? .semibold : .regular))
                        .foregroundStyle(x.kind == ExpertiseKind.language ? Palette.primary : Palette.text2)
                        .padding(.horizontal, 8).padding(.vertical, 3)
                        .background(x.kind == ExpertiseKind.language ? Palette.primary.opacity(0.12) : Palette.raised,
                                    in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
                }
            }
            Text("Guests have no areas in your repos, so expertise takes their place: languages and topics from where they review.")
                .font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func fits(_ t: Teammate) -> some View {
        panel("Where \(t.firstName) fits your code") {
            let f = t.fits ?? []
            if f.isEmpty {
                Text("Worked out when the profile is built.").font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
            ForEach(f, id: \.self) { x in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(x.repo).font(.ui(size: 13, weight: .medium)).foregroundStyle(x.fit ? Palette.text : Palette.muted)
                        Text(x.why).font(.ui(size: 11)).foregroundStyle(Palette.muted)
                    }
                    Spacer(minLength: 4)
                    Text(x.fit ? "good fit" : "outside their expertise").font(.ui(size: 11, weight: .medium))
                        .foregroundStyle(x.fit ? Palette.success : Palette.faint)
                }
            }
            Text("Lasagna suggests a guest only where they fit; you can still ask anyone.")
                .font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func use(_ t: Teammate) -> some View {
        panel("Use \(t.firstName)") {
            Button("Get a take on a work…") { picking = true }
                .buttonStyle(LasagnaButton(kind: .primary)).disabled(!t.hasProfile)
            Button("Pair with \(t.firstName) on new work…") { store.pairOnNewWork(t.login) }
                .buttonStyle(LasagnaButton(kind: .secondary)).disabled(!t.hasProfile)
            Button("Add to a workflow…") { store.composeBeforePR(t, repo: (t.fits ?? []).first(where: \.fit)?.repo ?? "any repo") }
                .buttonStyle(LasagnaButton(kind: .secondary)).disabled(!t.hasProfile)
            Text("\(t.firstName)'s takes read as a lens: “In \(Self.project(t)), \(t.firstName) asks for…”. They never claim to know your code or your team's history. Lasagna never posts, mentions or contacts \(t.firstName).")
                .font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            Button("Remove guest", role: .destructive) { confirmRemove = true }
                .buttonStyle(.plain).font(.ui(size: 12)).foregroundStyle(Palette.danger)
        }
    }

    /// The project a guest's takes speak from: their first repo's owner,
    /// "quill-db".
    static func project(_ t: Teammate) -> String {
        guard let r = t.repos?.first else { return "their projects" }
        return r.split(separator: "/").first.map(String.init) ?? r
    }
}

// MARK: adding a guest

/// The add sheet: from the user's org, or anyone on GitHub.
struct AddPeopleSheet: View {
    @Environment(AppStore.self) private var store
    @State private var guest: Bool
    @State private var orgLogin: String
    let request: AddSheetRequest
    var previewGuest: TeammateLookup?

    init(request: AddSheetRequest, previewGuest: TeammateLookup? = nil) {
        self.request = request
        self.previewGuest = previewGuest
        _guest = State(initialValue: request.guest)
        _orgLogin = State(initialValue: request.guest ? "" : (request.login ?? ""))
    }

    var body: some View {
        VStack(spacing: 0) {
            if request.suggestion == nil {
                Picker("", selection: $guest) {
                    Text("From your org").tag(false)
                    Text("Anyone on GitHub").tag(true)
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(width: 300)
                .padding(.top, 20)
            }
            if guest {
                AddGuestSheet(suggestion: request.suggestion, login: request.login ?? "", preview: previewGuest) { login in
                    orgLogin = login
                    guest = false
                }
            } else {
                AddTeammateSheet(login: orgLogin).id(orgLogin)
            }
        }
        .background(Palette.card)
    }
}

/// Anyone on GitHub: looked up across public repos, with where they review,
/// a per-year chart for picking the range, and how strong the profile
/// would be.
struct AddGuestSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let suggestion: GuestSuggestion?
    let asTeammate: (String) -> Void
    @State private var login: String
    @State private var lookup: TeammateLookup?
    @State private var looking = false
    @State private var lookError: String?
    @State private var picked: Set<String>
    @State private var comments = true
    @State private var prs = true
    @State private var since: String
    @State private var saving = false
    @State private var saveError: String?
    @State private var lookTask: Task<Void, Never>?
    private let live: Bool

    init(suggestion: GuestSuggestion? = nil, login: String = "", preview: TeammateLookup? = nil, asTeammate: @escaping (String) -> Void = { _ in }) {
        self.suggestion = suggestion
        self.asTeammate = asTeammate
        _login = State(initialValue: preview?.login ?? suggestion?.login ?? login)
        _lookup = State(initialValue: preview)
        _picked = State(initialValue: Self.preselect(preview?.repos ?? []))
        _since = State(initialValue: preview?.since ?? Self.defaultSince(preview?.years))
        live = preview == nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            title
            if suggestion == nil {
                VStack(alignment: .leading, spacing: 6) {
                    Text("GitHub login").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                    TextField("", text: $login, prompt: Text("e.g. mkovacs").foregroundStyle(Palette.faint))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 14))
                        .padding(.horizontal, 10)
                        .frame(height: 34)
                        .surface(Palette.canvas, radius: 8, stroke: Palette.input)
                        .onChange(of: login) { _, v in look(v) }
                }
            }
            found
            if let l = lookup, (l.inOrg ?? "").isEmpty {
                where_(l)
                range(l)
                strength(l)
            }
            if (lookup?.inOrg ?? "").isEmpty { note }
            if let e = saveError {
                Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
                Button(saving ? "Starting…" : "Add guest", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(!canSave)
            }
        }
        .padding(24)
        .frame(width: 600)
        .background(Palette.card)
        .onAppear { if live && !login.isEmpty && lookup == nil { look(login, now: true) } }
    }

    private var canSave: Bool {
        guard let l = lookup, (l.inOrg ?? "").isEmpty else { return false }
        return !picked.isEmpty && (comments || prs) && !saving
    }

    @ViewBuilder private var title: some View {
        if let s = suggestion {
            HStack(spacing: 10) {
                TeammateAvatar(login: s.login, name: s.name, size: 36, url: s.avatarUrl)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Add \(s.display) as a guest").font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("@\(s.login) · public GitHub only").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
                GuestBadge()
            }
            Text("Suggested " + s.reason.prefix(1).lowercased() + s.reason.dropFirst())
                .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                .padding(.horizontal, 10).padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.primary.opacity(0.08), radius: 8, stroke: .clear)
        } else {
            VStack(alignment: .leading, spacing: 4) {
                Text("Add a guest").font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Anyone on GitHub: Lasagna reads their public reviews and sums up how they review, as a profile you can edit.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder private var found: some View {
        if looking {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Reading their public reviews…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if let e = lookError {
            Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger)
        } else if let l = lookup {
            let name = (l.name ?? "").isEmpty ? l.login : l.name!
            if let org = l.inOrg, !org.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 10) {
                        TeammateAvatar(login: l.login, name: l.name, size: 32, url: l.avatarUrl)
                        Text("\(name) reviews in \(org): add them as a teammate instead")
                            .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Text("A teammate's profile reads the repos you share, so it knows your code. A guest only knows their public projects.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                    Button("Add as teammate") { asTeammate(l.login) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.raised, radius: 10, stroke: Palette.primary.opacity(0.4))
            } else if suggestion == nil {
                HStack(spacing: 10) {
                    TeammateAvatar(login: l.login, name: l.name, size: 32, url: l.avatarUrl)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(name).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                        Text("@\(l.login) · not in your org · public activity only").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                    Spacer()
                    GuestBadge()
                }
                .padding(10)
                .surface(Palette.raised, radius: 10, stroke: .clear)
            }
        }
    }

    private func where_(_ l: TeammateLookup) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(suggestion == nil ? "Where they review in public, \(TeammateRange.short(since))" : "Read their reviews in")
                .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
            if l.repos.isEmpty {
                Text("No public reviews found in this range.").font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
            ForEach(l.repos.prefix(6)) { r in
                Toggle(isOn: Binding(get: { picked.contains(r.repo) },
                                     set: { if $0 { picked.insert(r.repo) } else { picked.remove(r.repo) } })) {
                    HStack(spacing: 8) {
                        Text(r.repo).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                        Text(Self.counts(r)).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                        if let w = r.why, !w.isEmpty {
                            Text(w).font(.ui(size: 11)).foregroundStyle(Palette.primary)
                        }
                    }
                }
                .toggleStyle(.checkbox)
            }
            if l.repos.count > 6 {
                Text("\(l.repos.count - 6) more repos with fewer reviews").font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
        }
    }

    /// "318 review comments · 41 PRs reviewed".
    static func counts(_ r: TeammateRepoHit) -> String {
        var parts: [String] = []
        if let w = r.written { parts.append("\(w) review \(w == 1 ? "comment" : "comments")") }
        parts.append("\(r.reviewed ?? 0) reviewed")
        if let a = r.authored, a > 0 { parts.append("\(a) PRs") }
        return parts.joined(separator: " · ")
    }

    private func range(_ l: TeammateLookup) -> some View {
        HStack(alignment: .bottom, spacing: 28) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Read back").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                if let y = l.years, !y.isEmpty { YearChart(years: y, since: since) }
                Picker("Read back", selection: $since) {
                    ForEach(TeammateRange.all, id: \.tag) { r in Text(r.tag).tag(r.tag) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()
                .onChange(of: since) { _, _ in look(login, now: true) }
                if let hint = Self.rangeHint(l.years) {
                    Text(hint).font(.ui(size: 11)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                Toggle("Review comments", isOn: $comments).toggleStyle(.checkbox)
                Toggle("Their PRs", isOn: $prs).toggleStyle(.checkbox)
            }
            .font(.ui(size: 13))
        }
    }

    private func strength(_ l: TeammateLookup) -> some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Profile strength").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                HStack(spacing: 8) {
                    Capsule().fill(l.strength == GuestStrength.strong ? Palette.success : Palette.warning)
                        .frame(width: l.strength == GuestStrength.strong ? 80 : l.strength == GuestStrength.medium ? 50 : 22, height: 6)
                    Text(GuestStrength.label(l.strength)).font(.ui(size: 13, weight: .semibold))
                        .foregroundStyle(l.strength == GuestStrength.thin ? Palette.warning : Palette.text)
                }
            }
            Text(Self.strengthDetail(l)).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.raised, radius: 8, stroke: .clear)
    }

    static func strengthDetail(_ l: TeammateLookup) -> String {
        let n = l.written ?? 0
        switch l.strength {
        case GuestStrength.strong: return "\(n) written review comments: enough for real takes"
        case GuestStrength.medium: return "\(n) written review comments: takes will be lighter"
        default: return "\(n) public review comments found. Some people review on mailing lists or inside companies, not on public GitHub."
        }
    }

    private var note: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "lock").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            Text("Guests are built only from public GitHub. \(guestName) shows as a guest everywhere, labeled “simulated from public reviews”. Lasagna never posts, mentions or contacts anyone as them.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.raised, radius: 8, stroke: .clear)
    }

    private var guestName: String {
        if let s = suggestion { return s.firstName }
        if let l = lookup { return ((l.name ?? "").isEmpty ? l.login : l.name!).split(separator: " ").first.map(String.init) ?? l.login }
        return "They"
    }

    /// The repos ticked at first: what the lookup marked, or else the
    /// three most active.
    static func preselect(_ repos: [TeammateRepoHit]) -> Set<String> {
        let marked = repos.filter { $0.picked == true }.map(\.repo)
        if !marked.isEmpty { return Set(marked) }
        return Set(repos.filter { ($0.reviewed ?? 0) > 0 }.prefix(3).map(\.repo))
    }

    /// The range to start on: a year when they're active now, else two.
    static func defaultSince(_ years: [YearCount]?) -> String {
        guard let y = years, let last = y.last else { return "1y" }
        return last.reviewed > 0 ? "1y" : "2y"
    }

    /// A word on which version of them a range picks, when their activity
    /// moved over the years.
    static func rangeHint(_ years: [YearCount]?) -> String? {
        guard let y = years, y.count >= 3, let peak = y.max(by: { $0.reviewed < $1.reviewed }), let last = y.last else { return nil }
        if peak.year < last.year - 2 && last.reviewed <= peak.reviewed / 2 {
            return "Busiest in \(peak.year); recent ranges read who they are now."
        }
        return last.reviewed > 0 ? "Picked for you: they're active now, so a year is plenty." : nil
    }

    private func look(_ value: String, now: Bool = false) {
        guard live else { return }
        lookTask?.cancel()
        let v = value.trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "@"))
        lookError = nil
        guard !v.isEmpty else { lookup = nil; looking = false; return }
        lookTask = Task {
            if !now { try? await Task.sleep(for: .milliseconds(600)) }
            if Task.isCancelled { return }
            looking = true
            defer { looking = false }
            do {
                let l = try await store.client.lookUpGuest(v, since: since, repo: suggestion?.repo)
                if Task.isCancelled { return }
                lookup = l
                picked = Self.preselect(l.repos)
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
                try await store.addTeammate(AddTeammate(login: l.login, repos: Array(picked).sorted(), since: since, comments: comments,
                                                        prs: prs, guest: true, suggested: suggestion?.reason))
                dismiss()
            } catch {
                saveError = error.localizedDescription
            }
        }
    }
}

/// Reviews per year, as small bars; the years the range reads are bright.
struct YearChart: View {
    let years: [YearCount]
    let since: String

    var body: some View {
        let top = max(1, years.map(\.reviewed).max() ?? 1)
        let thisYear = Calendar.current.component(.year, from: Date())
        let back = since == "2y" ? 2 : since == "1y" ? 1 : 0
        HStack(alignment: .bottom, spacing: 3) {
            ForEach(years, id: \.year) { y in
                let inRange = y.year >= thisYear - back
                VStack(spacing: 2) {
                    RoundedRectangle(cornerRadius: 2)
                        .fill(inRange ? Palette.primary : Palette.border)
                        .frame(width: 16, height: max(2, 34 * CGFloat(y.reviewed) / CGFloat(top)))
                    Text("'" + String(y.year % 100)).font(.ui(size: 9).monospacedDigit()).foregroundStyle(Palette.faint)
                }
                .help("\(y.year): \(y.reviewed) PRs reviewed")
            }
        }
        .frame(height: 48, alignment: .bottom)
        .accessibilityLabel("Reviews per year")
    }
}

// MARK: the details panel's suggestion

/// One dashed line under a work's reviewers: a suggested guest whose
/// dependency or language the diff touches.
struct GuestHintRow: View {
    @Environment(AppStore.self) private var store
    let hint: GuestHint

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            TeammateAvatar(login: hint.login, name: hint.name, size: 20, url: hint.avatarUrl)
            VStack(alignment: .leading, spacing: 2) {
                Text(hint.display).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                Text("Suggested: " + hint.why).font(.ui(size: 11)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                Button("Add as guest") {
                    let s = store.suggestions.suggestions.first { $0.login == hint.login }
                        ?? GuestSuggestion(login: hint.login, name: hint.name, avatarUrl: hint.avatarUrl, group: "",
                                           reason: "Because " + hint.why, reviewed: 0, strength: "")
                    store.addGuest(from: s)
                }
                .buttonStyle(.plain)
                .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.primary)
                .padding(.top, 1)
            }
            Spacer(minLength: 4)
            Button { store.dismissSuggestion(hint.login, repo: hint.repo) } label: {
                Image(systemName: "xmark").font(.ui(size: 9, weight: .bold)).foregroundStyle(Palette.muted)
                    .frame(width: 18, height: 18)
            }
            .buttonStyle(.plain)
            .help("Don't suggest \(hint.display) for this repo")
            .accessibilityLabel("Dismiss")
        }
        .padding(8)
        .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous)
            .strokeBorder(Palette.border, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
    }
}
