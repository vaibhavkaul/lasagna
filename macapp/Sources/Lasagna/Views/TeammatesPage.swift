import SwiftUI

/// The symbol Teammates uses everywhere.
enum TeammateSymbol {
    static let name = "person.2"
}

/// A review profile's avatar: the person's GitHub picture, round, falling
/// back to their initials on a tint of their own, with a robot badge on
/// its top-right so it never reads as the person themselves.
struct TeammateAvatar: View {
    @Environment(AppStore.self) private var store
    let login: String
    var name: String?
    var has: Bool = false
    var size: CGFloat = 36
    /// GitHub's address for the picture, for someone not saved yet (the
    /// lookup when adding them).
    var url: String?
    /// Whether this stands for the simulated profile (the badge); false
    /// only for the real GitHub account found while adding someone.
    var simulated: Bool = true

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
        .overlay(alignment: .topTrailing) {
            if simulated { BotBadge(avatar: size).offset(x: BotBadge.diameter(size) * 0.28, y: -BotBadge.diameter(size) * 0.28) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(simulated ? Teammate.profileLabel(name.nonEmpty ?? login) : (name ?? login))
    }

    private var initials: some View {
        let tint = Palette.repo(login)
        return Text(Teammate.initials(name.nonEmpty ?? login))
            .font(.ui(size: size * 0.36, weight: .bold))
            .foregroundStyle(tint)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(tint.opacity(0.18))
    }
}

/// The robot badge on a review profile's avatar: 🤖 in a small circle with
/// a ring in the canvas colour, so it stands off the picture at any size,
/// light or dark.
struct BotBadge: View {
    let avatar: CGFloat

    /// The badge's size for an avatar's: about 60% of a small avatar, a
    /// third of a large one, never under 10 points.
    static func diameter(_ avatar: CGFloat) -> CGFloat { max(10, min(avatar * 0.6, 8 + avatar * 0.24)).rounded() }

    var body: some View {
        let d = Self.diameter(avatar)
        let ring = max(1, (d * 0.1).rounded())
        Text(verbatim: "🤖")
            .font(.system(size: d * 0.74))
            .frame(width: d, height: d)
            .background(Circle().fill(Palette.raised))
            .overlay(Circle().strokeBorder(Palette.canvas, lineWidth: ring).padding(-ring))
            .overlay(Circle().strokeBorder(Palette.border, lineWidth: 0.5))
            .accessibilityHidden(true)
    }
}

/// Review profiles and their creation form share the page's detail area.
struct TeammatesPage: View {
    @Environment(AppStore.self) private var store
    @State private var adding = false
    @State private var query = ""
    @State private var action: ProfileAction?

    private enum ProfileAction: Equatable {
        case refresh(String), pickWork(String)

        var login: String {
            switch self {
            case .refresh(let login), .pickWork(let login): login
            }
        }
    }

    static let privacy = "Built only from what your GitHub login can already see, and kept on this Mac. Profiles describe how someone reviews and writes code; they don't rate anyone. What a profile says is simulated: it is never posted anywhere as the person."

    private var matches: [Teammate] {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
            .trimmingCharacters(in: CharacterSet(charactersIn: "@"))
        guard !term.isEmpty else { return store.teammates }
        return store.teammates.filter {
            $0.display.localizedCaseInsensitiveContains(term) || $0.login.localizedCaseInsensitiveContains(term)
        }
    }

    var body: some View {
        PageNavigation(title: "Review profiles", prompt: "Search profiles", query: $query, back: { store.closePage() }) {
            if let first = matches.first { select(first.login) }
        } sidebar: {
            sidebar
        } detail: {
            GeometryReader { proxy in
                ScrollView {
                    detail
                        .frame(maxWidth: 820, alignment: .leading)
                        .padding(.horizontal, proxy.size.width < 500 ? 20 : 34)
                        .padding(.vertical, 25)
                        .frame(maxWidth: .infinity)
                }
            }
        }
        .onChange(of: store.openTeammate) { _, login in
            if login != nil { adding = false }
            if action?.login != login { action = nil }
        }
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 4) {
            PageNavigationRow(active: !adding && store.openTeammate == nil, action: { select(nil) }) {
                Image(systemName: TeammateSymbol.name).frame(width: 20).accessibilityHidden(true)
                Text("Overview")
            }
            ForEach(matches) { teammate in
                let selected = store.openTeammate?.caseInsensitiveCompare(teammate.login) == .orderedSame
                PageNavigationRow(active: !adding && selected, action: { select(teammate.login) }) {
                    TeammateAvatar(login: teammate.login, name: teammate.name, has: teammate.hasAvatar,
                                   size: 20, url: teammate.avatarUrl)
                        .accessibilityHidden(true)
                    Text(teammate.display).lineLimit(1).truncationMode(.middle)
                }
                .help("@\(teammate.login)")
                .accessibilityLabel(Teammate.profile(teammate.display))
            }
            if !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && matches.isEmpty {
                Text("No matching profiles")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 12).padding(.vertical, 6)
            }
            PageNavigationRow(active: adding, action: addProfile) {
                Image(systemName: "plus").frame(width: 20).accessibilityHidden(true)
                Text("Add profile")
            }
        }
    }

    @ViewBuilder private var detail: some View {
        if let login = store.openTeammate {
            if let teammate = store.teammate(login) {
                if action == .refresh(teammate.login) {
                    RefreshTeammateSheet(teammate: teammate, onFinish: {
                        if action == .refresh(teammate.login) { action = nil }
                    })
                        .id(teammate.login)
                } else if action == .pickWork(teammate.login) {
                    PickWorkSheet(teammate: teammate, onFinish: { action = nil })
                        .id(teammate.login)
                } else {
                    TeammateProfile(teammate: teammate,
                                    onRefresh: { action = .refresh(teammate.login) },
                                    onPickWork: { action = .pickWork(teammate.login) })
                        .id(teammate.login)
                }
            } else {
                VStack(alignment: .leading, spacing: 18) {
                    ProfilePageHeading(title: "Review profile", summary: "@\(login)")
                    EmptyNote(symbol: TeammateSymbol.name, title: "Profile unavailable",
                              detail: "Open Overview to see the profiles available on this Mac.")
                        .frame(maxWidth: .infinity)
                        .surface(Palette.card, radius: 12)
                }
            }
        } else if adding {
            AddTeammateSheet(onCancel: { select(nil) }, onBuilt: { login in
                if adding {
                    query = ""
                    select(login)
                }
            })
        } else {
            overview
        }
    }

    private var overview: some View {
        VStack(alignment: .leading, spacing: 18) {
            ProfilePageHeading(title: "Review profiles",
                               summary: "Simulate how the people you work with review and write code. Pair a Claude Code work with a profile for review notes, or ask a profile for a take on a work.")
            Button(action: addProfile) { Label("Add profile", systemImage: "plus") }
                .buttonStyle(LasagnaButton(kind: .primary))
                .help("Build a profile from someone's GitHub reviews and pull requests")
            if store.teammates.isEmpty {
                EmptyNote(symbol: TeammateSymbol.name, title: "No review profiles yet",
                          detail: "Add someone who reviews your pull requests to create a profile you can edit.")
                    .frame(maxWidth: .infinity)
                    .surface(Palette.card, radius: 12)
            } else if matches.isEmpty {
                EmptyNote(symbol: "magnifyingglass", title: "No matching profiles",
                          detail: "Search by name or GitHub username.")
                    .frame(maxWidth: .infinity)
                    .surface(Palette.card, radius: 12)
            } else {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 290), spacing: 12, alignment: .top)],
                          alignment: .leading, spacing: 12) {
                    ForEach(matches) { teammate in
                        TeammateCard(teammate: teammate, onRefresh: {
                            select(teammate.login)
                            action = .refresh(teammate.login)
                        })
                    }
                }
            }
            Text(Self.privacy).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func addProfile() {
        store.openTeammate = nil
        action = nil
        adding = true
    }

    private func select(_ login: String?) {
        adding = false
        action = nil
        store.openTeammate = login
    }
}

private struct ProfilePageHeading: View {
    let title: String
    let summary: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)
            Text(summary).font(.ui(size: 13)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One review profile on the page: who, from what, and their top asks; or how
/// far their profile's build got.
struct TeammateCard: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate
    let onRefresh: () -> Void
    @State private var hovering = false

    var body: some View {
        let t = teammate
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, url: t.avatarUrl)
                VStack(alignment: .leading, spacing: 1) {
                    Text(Teammate.profile(t.display)).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                        .help(Teammate.profile(t.display))
                    let scope = "@\(t.login)" + (t.repoNames.isEmpty ? "" : " · " + t.repoNames)
                    Text(scope).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).help(scope)
                }
                Spacer(minLength: 6)
                if !t.isBuilding, let d = t.updatedDate {
                    Text(Formatting.ago(d)).font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
            }
            if let b = t.build {
                Text("Building profile: " + b.message).font(.ui(size: 12)).foregroundStyle(Palette.warning).lineLimit(2)
                ProgressBar(fraction: b.fraction)
                Button("Stop") { store.stopTeammate(t.login) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .controlSize(.small)
            } else {
                if t.isBuilt {
                    Text("From " + t.counts).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                if let e = t.error, !e.isEmpty {
                    ErrorText(e).lineLimit(3)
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
            Button("Refresh…", action: onRefresh).disabled(t.isBuilding)
            Button("Refresh Now") { store.refreshTeammate(t.login) }.disabled(t.isBuilding)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { store.openTeammate = t.login }
    }

    private func refresh(_ t: Teammate) {
        if NSEvent.modifierFlags.contains(.option) { store.refreshTeammate(t.login) } else { onRefresh() }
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

/// One review profile: what they ask for, how they write, what
/// they've blocked; each line editable, with links to where it came from.
struct TeammateProfile: View {
    @Environment(AppStore.self) private var store
    let teammate: Teammate
    let onRefresh: () -> Void
    let onPickWork: () -> Void
    @State private var confirmRemove = false

    var body: some View {
        let t = teammate
        VStack(alignment: .leading, spacing: 18) {
            header(t)
            if let b = t.build {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Building profile: " + b.message).font(.ui(size: 12)).foregroundStyle(Palette.warning)
                    ProgressBar(fraction: b.fraction)
                    Button("Stop") { store.stopTeammate(t.login) }
                        .buttonStyle(LasagnaButton())
                }
                .padding(14)
                .surface(Palette.card, radius: 12)
            }
            if let e = t.error, !e.isEmpty, !t.isBuilding {
                HStack(spacing: 10) {
                    Label(e, systemImage: "exclamationmark.circle.fill").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                        .fixedSize(horizontal: false, vertical: true)
                    Button("Refresh…") { refresh(t) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .controlSize(.small)
                        .fixedSize()
                }
            }
            ProfileSectionView(teammate: t, section: ProfileSection.asks, title: "What \(t.firstName) asks for in reviews", ranked: true)
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 290), spacing: 12, alignment: .top)], spacing: 12) {
                ProfileSectionView(teammate: t, section: ProfileSection.style, title: "How \(t.firstName) writes code", ranked: false)
                ProfileSectionView(teammate: t, section: ProfileSection.blocks, title: "Has blocked a PR for", ranked: false)
            }
            Text("Your edits stay when the profile refreshes. Lines link to the comments they came from. " + TeammatesPage.privacy)
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .confirmationDialog("Remove \(Teammate.possessive(t.display)) review profile?", isPresented: $confirmRemove) {
            Button("Remove", role: .destructive) { store.removeTeammate(t.login) }
        } message: {
            Text("Their profile and your edits to it are deleted from this Mac, and they come off every work's reviewers.")
        }
    }

    /// Option-click refreshes with the saved settings.
    private func refresh(_ t: Teammate) {
        if NSEvent.modifierFlags.contains(.option) { store.refreshTeammate(t.login) } else { onRefresh() }
    }

    private func header(_ t: Teammate) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 14) {
                TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, size: 48, url: t.avatarUrl)
                    .accessibilityHidden(true)
                ProfilePageHeading(title: Teammate.possessive(t.display) + " review profile", summary: subtitle(t))
            }
            if !t.settings.isEmpty {
                Text(t.settings).font(.ui(size: 12)).foregroundStyle(Palette.faint)
                    .fixedSize(horizontal: false, vertical: true)
            }
            FlowLayout(spacing: 8, lineSpacing: 8) {
                Button("Refresh…") { refresh(t) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .disabled(t.isBuilding)
                    .help("Change the time range and repos before refreshing. Option-click to refresh with the saved settings.")
                    .fixedSize()
                Button("Get a take on a work…", action: onPickWork)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(!t.hasProfile)
                    .fixedSize()
                Menu {
                    Button("Refresh now") { store.refreshTeammate(t.login) }.disabled(t.isBuilding)
                    Button("Open on GitHub") { store.open("https://github.com/" + t.login) }
                    Divider()
                    Button("Remove \(Teammate.profile(t.firstName))…", role: .destructive) { confirmRemove = true }
                } label: {
                    Image(systemName: "ellipsis").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.muted)
                        .frame(width: 28, height: 28)
                }
                .modifier(ThemedMenuStyle())
                .menuIndicator(.hidden)
                .fixedSize()
                .accessibilityLabel("More options for \(Teammate.profile(t.display))")
            }
        }
    }

    private func subtitle(_ t: Teammate) -> String {
        var s = "Simulated from @" + t.login + "'s GitHub history"
        if t.isBuilt {
            s += " · from " + t.counts
            if !t.repoNames.isEmpty { s += " in " + t.repoNames }
            if let d = t.updatedDate { s += " · updated " + Formatting.ago(d) }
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
                    FlowLayout(spacing: 5, lineSpacing: 4) {
                        Text("e.g.").foregroundStyle(Palette.faint)
                        ForEach(Array(ev.enumerated()), id: \.offset) { _, u in
                            Button(Self.label(u)) { store.open(u) }
                                .buttonStyle(.plain)
                                .foregroundStyle(Palette.primary)
                                .help(u)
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
            TextField("Profile line", text: $draft, prompt: Text("A short line, e.g. Log every new error path").foregroundStyle(Palette.faint))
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
    var onFinish: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            ProfilePageHeading(title: "Get a take from \(Teammate.profile(teammate.firstName))",
                               summary: "Lasagna reviews the work's plan, changes, or pull request using this profile.")
            if onFinish != nil {
                works
            } else {
                ScrollView { works }.frame(maxHeight: 320)
            }
            HStack {
                Spacer()
                if let onFinish {
                    Button("Cancel", action: onFinish).buttonStyle(LasagnaButton())
                } else {
                    Button("Cancel") { dismiss() }
                        .buttonStyle(LasagnaButton())
                        .keyboardShortcut(.cancelAction)
                }
            }
        }
        .padding(onFinish == nil ? 22 : 0)
        .frame(width: onFinish == nil ? 480 : nil)
        .background(onFinish == nil ? Palette.card : .clear)
    }

    private var works: some View {
        LazyVStack(spacing: 0) {
            if store.works.isEmpty {
                EmptyNote(symbol: "doc.text", title: "No works yet", detail: "Start a work to get a take on its plan or changes.")
            }
            ForEach(store.works) { work in
                let why = store.takeBlocker(work, teammate)
                Button {
                    store.take(work.id, StartPreReview(login: teammate.login))
                    if let onFinish { onFinish() } else { dismiss() }
                    store.select(work.id)
                } label: {
                    HStack(alignment: .top, spacing: 8) {
                        if let repo = work.repoNames.first { RepoBadge(name: repo) }
                        VStack(alignment: .leading, spacing: 3) {
                            Text(work.summary).font(.ui(size: 13)).foregroundStyle(Palette.text)
                                .fixedSize(horizontal: false, vertical: true)
                            if let why {
                                Text(why).font(.ui(size: 11)).foregroundStyle(Palette.muted)
                                    .fixedSize(horizontal: false, vertical: true)
                            } else if let node = work.node {
                                Text(node).font(.ui(size: 11)).foregroundStyle(Palette.node)
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(why != nil)
                if work.id != store.works.last?.id { Palette.border.frame(height: 1) }
            }
        }
        .frame(maxWidth: .infinity)
        .surface(Palette.card, radius: 12)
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
    private let onCancel: (() -> Void)?
    private let onBuilt: ((String) -> Void)?

    init(preview: TeammateLookup? = nil, login: String = "",
         onCancel: (() -> Void)? = nil, onBuilt: ((String) -> Void)? = nil) {
        _login = State(initialValue: preview?.login ?? login)
        _lookup = State(initialValue: preview)
        _picked = State(initialValue: Self.preselect(preview?.repos ?? []))
        live = preview == nil
        self.onCancel = onCancel
        self.onBuilt = onBuilt
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            ProfilePageHeading(title: "Add a review profile",
                               summary: "Build an editable simulation from someone's GitHub reviews and pull requests.")
            inputs
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.card, radius: 12)
                .disabled(saving)
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "lock").font(.ui(size: 12)).foregroundStyle(Palette.muted).accessibilityHidden(true)
                Text("Claude Code builds the profile from reviews and pull requests your GitHub CLI login can access. The profile stays on this Mac.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            if let error = saveError { ErrorText(error) }
            HStack {
                Spacer()
                if let onCancel {
                    Button("Cancel", action: onCancel).buttonStyle(LasagnaButton())
                } else {
                    Button("Cancel") { dismiss() }
                        .buttonStyle(LasagnaButton())
                        .keyboardShortcut(.cancelAction)
                }
                Button(saving ? "Starting…" : "Build profile", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(!canSave)
            }
        }
        .padding(onCancel == nil ? 24 : 0)
        .frame(width: onCancel == nil ? 560 : nil)
        .background(onCancel == nil ? Palette.card : .clear)
        .onDisappear { lookTask?.cancel() }
    }

    private var inputs: some View {
        VStack(alignment: .leading, spacing: 18) {
            VStack(alignment: .leading, spacing: 6) {
                Text("GitHub username").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                TextField("GitHub username", text: $login, prompt: Text("e.g. dortiz").foregroundStyle(Palette.faint))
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
                            TextField("Repository name", text: $other, prompt: Text("owner/name").foregroundStyle(Palette.faint))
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
                FlowLayout(spacing: 24, lineSpacing: 12) {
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
        }
    }

    private var canSave: Bool { lookup != nil && !picked.isEmpty && (comments || prs) && !saving }

    @ViewBuilder private var found: some View {
        if looking {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text("Looking them up…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if let e = lookError {
            ErrorText(e)
        } else if let l = lookup {
            let shared = l.repos.filter(\.active).count
            HStack(spacing: 10) {
                TeammateAvatar(login: l.login, name: l.name, has: false, size: 32, url: l.avatarUrl, simulated: false)
                VStack(alignment: .leading, spacing: 1) {
                    Text(l.name.nonEmpty ?? l.login).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("In \(shared) \(shared == 1 ? "repo" : "repos") you work in · reviewed \(l.reviewed) PRs, opened \(l.authored) in \(Self.range(l.since))")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
                Spacer()
                Label("Found", systemImage: "checkmark.circle.fill")
                    .font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.success).fixedSize()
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
        looking = true
        lookTask = Task {
            if !now { try? await Task.sleep(for: .milliseconds(600)) }
            if Task.isCancelled { return }
            defer { if !Task.isCancelled { looking = false } }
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
        guard canSave, let l = lookup else { return }
        let request = AddTeammate(login: l.login, repos: Array(picked).sorted(), since: since, comments: comments, prs: prs)
        saving = true
        saveError = nil
        Task {
            defer { saving = false }
            do {
                try await store.addTeammate(request)
                if let onBuilt { onBuilt(l.login) } else { dismiss() }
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
    private let onFinish: (() -> Void)?

    init(teammate: Teammate, preview: [TeammateRepoHit]? = nil, onFinish: (() -> Void)? = nil) {
        self.teammate = teammate
        _since = State(initialValue: teammate.since ?? "6m")
        _picked = State(initialValue: Set((teammate.repos ?? []).map { $0.lowercased() }))
        _hits = State(initialValue: preview)
        _comments = State(initialValue: teammate.comments ?? true)
        _prs = State(initialValue: teammate.prs ?? true)
        live = preview == nil
        self.onFinish = onFinish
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
            ProfilePageHeading(title: "Refresh \(Teammate.profile(t.firstName))",
                               summary: "Lasagna keeps these settings for the next refresh and preserves your edits.")
            options
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.card, radius: 12)
                .disabled(saving)
            if let error = saveError { ErrorText(error) }
            HStack {
                Spacer()
                if let onFinish {
                    Button("Cancel", action: onFinish).buttonStyle(LasagnaButton())
                } else {
                    Button("Cancel") { dismiss() }
                        .buttonStyle(LasagnaButton())
                        .keyboardShortcut(.cancelAction)
                }
                Button(saving ? "Starting…" : "Refresh profile", action: save)
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(picked.isEmpty || !(comments || prs) || saving || t.isBuilding)
            }
        }
        .padding(onFinish == nil ? 24 : 0)
        .frame(width: onFinish == nil ? 560 : nil)
        .background(onFinish == nil ? Palette.card : .clear)
        .task(id: since) { await look() }
    }

    private var options: some View {
        VStack(alignment: .leading, spacing: 18) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Going back").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                Picker("Going back", selection: $since) {
                    ForEach(TeammateRange.all, id: \.tag) { r in Text(r.label).tag(r.tag) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(maxWidth: 340)
            }
            VStack(alignment: .leading, spacing: 8) {
                Text("Learn from these repos").font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text2)
                ChipFlow(spacing: 6) {
                    ForEach(Self.chips(saved: teammate.repos ?? [], hits: hits ?? [], typed: others), id: \.repo) { c in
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
                        TextField("Repository name", text: $other, prompt: Text("owner/name").foregroundStyle(Palette.faint))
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
        }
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
            let l = try await store.client.lookUpTeammate(teammate.login, since: since)
            if !Task.isCancelled { hits = l.repos }
        } catch {
            if !Task.isCancelled && hits == nil { hits = [] }
        }
    }

    private func save() {
        guard !saving, !teammate.isBuilding, comments || prs else { return }
        let chosen = Self.chips(saved: teammate.repos ?? [], hits: hits ?? [], typed: others)
            .map(\.repo).filter { picked.contains($0.lowercased()) }
        guard !chosen.isEmpty else { return }
        let request = RefreshTeammate(repos: chosen, since: since, comments: comments, prs: prs)
        saving = true
        saveError = nil
        Task {
            defer { saving = false }
            do {
                try await store.refreshTeammate(teammate.login, request)
                if let onFinish { onFinish() } else { dismiss() }
            } catch {
                saveError = error.localizedDescription
            }
        }
    }
}
