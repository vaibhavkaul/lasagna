import SwiftUI

/// The right panel: the work's details and, while a teammate pairs on it,
/// a tab for them (Details | Dana). Without a pair there's no tab bar.
struct RightPanel: View, Equatable {
    @Environment(AppStore.self) private var store
    let work: Work

    /// Like the details, the panel doesn't show the work's status.
    static func == (a: RightPanel, b: RightPanel) -> Bool { DetailsPanel(work: a.work) == DetailsPanel(work: b.work) }

    var body: some View {
        if let pair = work.pair, !work.isRemote {
            let tab = PairPanel.shown(store.slot(work.id).rightTab, pair: pair)
            VStack(spacing: 0) {
                PairTabBar(work: work, pair: pair, tab: tab)
                if tab == .details {
                    DetailsPanel(work: work, top: 8).equatable()
                } else {
                    PairTab(work: work, pair: pair)
                }
            }
            .background(Palette.canvas)
            .task(id: work.id) { await store.loadPair(work.id) }
        } else {
            DetailsPanel(work: work).equatable()
        }
    }
}

/// Details | <Name>, with the pair's avatar and how much they said since
/// the user last looked, and the pairing's menu.
struct PairTabBar: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let pair: WorkPair
    let tab: RightTab

    var body: some View {
        let unread = tab == .pair ? 0 : store.pairUnread(work.id)
        HStack(spacing: 4) {
            tabButton(.details) { Text("Details") }
            tabButton(.pair) {
                HStack(spacing: 6) {
                    TeammateAvatar(login: pair.login, name: pair.name, has: pair.avatar ?? false, size: 16)
                    Text(Teammate.profile(pair.firstName))
                    if unread > 0 {
                        Text("\(unread)")
                            .font(.ui(size: 10, weight: .bold))
                            .foregroundStyle(Palette.onPrimary)
                            .padding(.horizontal, 4)
                            .frame(minWidth: 16, minHeight: 16)
                            .background(Palette.primary, in: Capsule())
                            .accessibilityLabel("\(unread) new")
                    }
                }
            }
            Spacer(minLength: 0)
            Menu {
                PairMenuItems(work: work)
                Divider()
                Button("Open \(Teammate.possessive(pair.firstName)) Review Profile") { store.openTeammates(login: pair.login) }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.ui(size: 13, weight: .medium))
                    .foregroundStyle(Palette.muted)
                    .frame(width: 28, height: 28)
            }
            .modifier(ThemedMenuStyle())
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel("Pairing options")
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 8)
        .frame(height: Theme.topBar, alignment: .bottom)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    private func tabButton(_ t: RightTab, @ViewBuilder label: () -> some View) -> some View {
        let on = t == tab
        return Button { store.slot(work.id).rightTab = t } label: {
            label()
                .font(.ui(size: 13, weight: on ? .semibold : .regular))
                .foregroundStyle(on ? Palette.text : Palette.muted)
                .padding(.horizontal, 12)
                .frame(height: 28)
                .background(on ? Palette.raised : .clear, in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? [.isSelected] : [])
    }
}

/// The pair's tab: what they chimed in with and the questions put to them,
/// oldest first like a chat, and a box to ask them.
struct PairTab: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let pair: WorkPair
    @State private var question = ""
    @FocusState private var asking: Bool
    /// How many were waiting when auto-send was turned on: it offers to
    /// send them too.
    @State private var offerWaiting = 0

    var body: some View {
        let _ = RenderCount.hit("PairTab")
        let p = store.slot(work.id).pair
        let items = p?.items ?? []
        VStack(spacing: 0) {
            header(p?.chattiness ?? pair.chattiness ?? Chattiness.normal)
            PairSendBar(waiting: PairPanel.sendable(items).count, autoSend: p?.autoSend ?? false,
                        offline: work.isOffline, sendAll: { store.sendAllPair(work.id) }) { on in
                let waiting = PairPanel.sendable(items).count
                store.setPairAutoSend(work.id, on)
                if on && waiting > 0 { offerWaiting = waiting }
            }
            .equatable()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 10) {
                    if items.isEmpty {
                        Text("\(Teammate.possessive(pair.firstName)) review profile watches the work as it goes and notes what \(pair.firstName) usually raises: on the plan, as code lands, before commits and PRs, and when the agent looks stuck. Ask it anything below.")
                            .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, 6)
                    }
                    ForEach(items) { it in
                        PairItemView(item: it, work: work, newest: it.id == items.last(where: { !$0.isAnswer })?.id)
                            .id(it.id)
                    }
                    if let watching = p?.watching, !watching.isEmpty {
                        Thinking(pair: pair, text: "\(Teammate.profile(pair.firstName)) is \(Self.reading(watching))…")
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
            }
            .defaultScrollAnchor(.bottom)
            .scrollIndicators(.never)
            askBox
        }
        .onAppear { store.markPairSeen(work.id) }
        .onChange(of: PairPanel.newest(items)) { store.markPairSeen(work.id) }
        .alert(offerWaiting == 1 ? "Send the 1 waiting too?" : "Send the \(offerWaiting) waiting too?",
               isPresented: Binding(get: { offerWaiting > 0 }, set: { if !$0 { offerWaiting = 0 } })) {
            Button("Send Them") { store.sendAllPair(work.id) }
            Button("Not Now", role: .cancel) {}
        } message: {
            Text("Auto-send takes what \(Teammate.profile(pair.firstName)) raises from now on. What already waits can go now, as one checklist.")
        }
    }

    static func reading(_ trigger: String) -> String {
        switch trigger {
        case "plan": return "reading the plan"
        case "commit": return "looking before the commit"
        case "pr": return "looking before the PR"
        case "stuck": return "looking at what keeps failing"
        default: return "reading the changes"
        }
    }

    private func header(_ chattiness: String) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) {
                headerLabel
                Spacer(minLength: 4)
                chattinessPicker(chattiness)
            }
            VStack(alignment: .leading, spacing: 6) {
                headerLabel
                chattinessPicker(chattiness)
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 10)
        .padding(.bottom, 4)
    }

    private var headerLabel: some View {
        Text("Pairing · \(Teammate.possessive(pair.firstName)) review profile (simulated)")
            .font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).fixedSize()
            .help("A simulation from \(Teammate.possessive(pair.firstName)) GitHub reviews, not \(pair.firstName). Nothing is posted anywhere as them.")
    }

    private func chattinessPicker(_ chattiness: String) -> some View {
            HStack(spacing: 0) {
                ForEach(Chattiness.all, id: \.self) { c in
                    let on = c == chattiness
                    Button { if !on { store.startPair(work.id, pair.login, chattiness: c) } } label: {
                        Text(Chattiness.label(c))
                            .font(.ui(size: 11, weight: on ? .semibold : .regular))
                            .foregroundStyle(on ? Palette.text : Palette.muted)
                            .padding(.horizontal, 7)
                            .frame(height: 20)
                            .background(on ? Palette.raised : .clear, in: RoundedRectangle(cornerRadius: Theme.r(5), style: .continuous))
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(Chattiness.help(c))
                }
            }
            .padding(2)
            .surface(Palette.card, radius: 7)
            .fixedSize()
    }

    private var askBox: some View {
        HStack(spacing: 8) {
            TextField("", text: $question, prompt: Text("Ask \(Teammate.profile(pair.firstName))…").foregroundStyle(Palette.faint))
                .textFieldStyle(.plain)
                .font(.ui(size: 13))
                .foregroundStyle(Palette.text)
                .focused($asking)
                .onSubmit(ask)
                .disabled(work.isOffline)
            if asking && !question.isEmpty {
                Text("Return").font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
        }
        .padding(.horizontal, 12)
        .frame(height: 36)
        .surface(Palette.card, radius: 10, stroke: asking ? Palette.input : Palette.border)
        .padding(.horizontal, 12)
        .padding(.top, 10)
        .padding(.bottom, 14)
        .overlay(alignment: .top) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    private func ask() {
        let q = question.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return }
        store.askPair(work.id, q, via: AskVia.tab)
        question = ""
    }
}

/// Under the pair tab's header: the Auto-send switch and Send all (N).
/// It takes plain values, so it redraws only when they change.
struct PairSendBar: View, Equatable {
    let waiting: Int
    let autoSend: Bool
    let offline: Bool
    let sendAll: () -> Void
    let setAuto: (Bool) -> Void

    static func == (a: PairSendBar, b: PairSendBar) -> Bool {
        a.waiting == b.waiting && a.autoSend == b.autoSend && a.offline == b.offline
    }

    var body: some View {
        HStack(spacing: 8) {
            Toggle(isOn: Binding(get: { autoSend }, set: setAuto)) {
                Text("Auto-send").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            .toggleStyle(.switch)
            .controlSize(.mini)
            .disabled(offline)
            .help("Send each new concern or question to the agent on its own, together as one checklist at its next prompt. Nice points are never sent on their own.")
            .accessibilityLabel("Auto-send")
            Spacer(minLength: 4)
            Button(waiting > 0 ? "Send all (\(waiting))" : "Send all") { sendAll() }
                .buttonStyle(LasagnaButton(kind: waiting > 0 ? .primary : .secondary))
                .controlSize(.small)
                .fixedSize()
                .disabled(waiting == 0 || offline)
                .help("Send every concern and question not sent yet to the agent as one checklist")
        }
        .padding(.horizontal, 14)
        .padding(.bottom, 6)
    }
}

/// "<Name> is thinking…", with their avatar.
struct Thinking: View {
    let pair: WorkPair
    let text: String

    var body: some View {
        HStack(spacing: 8) {
            TeammateAvatar(login: pair.login, name: pair.name, has: pair.avatar ?? false, size: 22)
            Text(text).font(.ui(size: 12)).foregroundStyle(Palette.muted)
        }
    }
}

/// One item in the pair's tab.
struct PairItemView: View {
    let item: PairItem
    let work: Work
    /// The latest chime-in gets the accent border.
    var newest = false

    var body: some View {
        if !item.isAnswer {
            PairNoteCard(item: item, work: work, newest: newest)
        } else if item.via == AskVia.agent {
            PairAgentCard(item: item)
        } else {
            PairQA(item: item, work: work)
        }
    }
}

/// The pair's colour: Lasagna's merged purple, a little lighter for text.
enum PairTint {
    static var accent: Color { Palette.merged }
    static var surface: Color { Palette.merged.opacity(0.10) }
    static var border: Color { Palette.merged.opacity(0.35) }
}

/// A chime-in: CONCERN · sender.go:88 · just now, what they say, the
/// profile line it's based on, and Send to agent / Ask why / Ignore.
struct PairNoteCard: View {
    @Environment(AppStore.self) private var store
    let item: PairItem
    let work: Work
    var newest = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 4) {
                Text(item.label).font(.ui(size: 11, weight: .bold)).foregroundStyle(Self.color(item.kind))
                if let p = item.place {
                    Text("· " + p).font(.ui(size: 11)).foregroundStyle(Palette.muted).help(item.file ?? "")
                }
                Text("· " + Formatting.ago(item.date)).font(.ui(size: 11)).foregroundStyle(Palette.muted)
            }
            .lineLimit(1)
            Text(item.say ?? "").font(.ui(size: 13)).foregroundStyle(Palette.text)
                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            if let from = item.fromText, !from.isEmpty {
                Text("From \(item.firstName)'s profile: “\(from)”").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if item.whyThinking {
                Text("\(Teammate.profile(item.firstName)) is thinking…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            } else if let why = item.why, !why.isEmpty {
                PairWhy(text: why, evidence: item.evidence ?? [])
            } else if item.whyState == "failed" {
                Text("Couldn't get an answer. Try again.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
            }
            HStack(spacing: 6) {
                SendToAgent(item: item, work: work)
                if (item.why ?? "").isEmpty {
                    Button("Ask why") { store.pairItem(item, "why") }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                        .fixedSize()
                        .disabled(item.whyThinking)
                }
                Button("Ignore") { store.pairItem(item, "ignore") }
                    .buttonStyle(LasagnaButton(kind: .quiet))
                    .fixedSize()
            }
            .controlSize(.small)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10, stroke: newest && !item.isSent ? Palette.primary : Palette.border)
    }

    static func color(_ kind: String) -> Color {
        switch kind {
        case PairKind.concern: return Palette.warning
        case PairKind.nice: return Palette.success
        default: return Palette.primary
        }
    }
}

/// "Ask why"'s answer, under the item, with the links it rests on.
struct PairWhy: View {
    @Environment(AppStore.self) private var store
    let text: String
    let evidence: [String]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(text).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            if !evidence.isEmpty {
                HStack(spacing: 6) {
                    Text("e.g.").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    ForEach(evidence, id: \.self) { u in
                        Button(Self.short(u)) { store.open(u) }
                            .buttonStyle(.plain)
                            .font(.ui(size: 11)).foregroundStyle(Palette.primary)
                            .help(u)
                    }
                }
            }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(PairTint.surface, in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
    }

    /// "billing-service #640" for a PR's address.
    static func short(_ u: String) -> String {
        let parts = (URL(string: u)?.pathComponents ?? []).filter { $0 != "/" }
        if parts.count >= 4, parts[2] == "pull" { return "\(parts[1]) #\(parts[3])" }
        return u
    }
}

/// Send to agent, or once sent, how that went.
struct SendToAgent: View {
    @Environment(AppStore.self) private var store
    let item: PairItem
    let work: Work

    var body: some View {
        if item.isSent {
            DeliveryLine(delivery: item.delivery, ref: item.id, work: work)
        } else if item.queued == true {
            Label("Queued for the agent's next prompt", systemImage: "clock")
                .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                .lineLimit(1).fixedSize()
                .help("Auto-send is on: this goes with the others as one checklist once the agent is at its prompt")
        } else {
            Button("Send to agent") { store.pairItem(item, "send") }
                .buttonStyle(LasagnaButton(kind: .primary))
                .fixedSize()
                .disabled(work.isOffline || (item.say ?? "").isEmpty)
        }
    }
}

/// A question asked in the tab or from the composer, and the answer.
struct PairQA: View {
    let item: PairItem
    let work: Work

    var body: some View {
        let pair = WorkPair(login: item.login, name: item.name, avatar: work.pair?.avatar)
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Spacer(minLength: 30)
                Text(item.question ?? "")
                    .font(.ui(size: 13)).foregroundStyle(Palette.text)
                    .textSelection(.enabled)
                    .padding(.horizontal, 12).padding(.vertical, 7)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous))
            }
            if item.isThinking {
                Thinking(pair: pair, text: "\(Teammate.profile(item.firstName)) is thinking…")
            } else {
                HStack(alignment: .top, spacing: 8) {
                    TeammateAvatar(login: item.login, name: item.name, has: pair.avatar ?? false, size: 22)
                    VStack(alignment: .leading, spacing: 6) {
                        if item.isFailed {
                            Text(item.error ?? "No answer came.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                        } else {
                            PairBubble(item: item)
                            SendToAgent(item: item, work: work).controlSize(.small)
                        }
                    }
                }
            }
        }
    }
}

/// The pair's answer, on their purple, with what it rests on.
struct PairBubble: View {
    @Environment(AppStore.self) private var store
    let item: PairItem

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(item.say ?? "").font(.ui(size: 13)).foregroundStyle(Palette.text)
                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            if let e = item.evidence, !e.isEmpty {
                HStack(spacing: 6) {
                    Text("e.g.").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    ForEach(e, id: \.self) { u in
                        Button(PairWhy.short(u)) { store.open(u) }
                            .buttonStyle(.plain).font(.ui(size: 11)).foregroundStyle(Palette.primary).help(u)
                    }
                }
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(PairTint.surface, in: RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(12), style: .continuous).strokeBorder(PairTint.border))
    }
}

/// The agent asked the pair (ask_teammate): ANSWERED THE AGENT, the
/// question, and the answer.
struct PairAgentCard: View {
    let item: PairItem

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 4) {
                Text(item.label).font(.ui(size: 11, weight: .bold)).foregroundStyle(Palette.primary)
                Text("· " + Formatting.ago(item.date)).font(.ui(size: 11)).foregroundStyle(Palette.muted)
            }
            Text("Asked: “\(item.question ?? "")”").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            if item.isThinking {
                Text("\(Teammate.profile(item.firstName)) is thinking…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            } else if item.isFailed {
                Text(item.error ?? "No answer came.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
            } else {
                Text("“\(item.say ?? "")”").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 10)
    }
}

// MARK: in the chat

/// A question to a teammate in the main chat. From the composer: the
/// user's @-message, then the teammate's purple card with Send to agent and
/// Reply. From the agent (ask_teammate): "Asked Dana: …" and her answer.
struct PairChatCard: View {
    @Environment(AppStore.self) private var store
    let item: PairItem
    let work: Work

    var body: some View {
        let _ = RenderCount.hit("PairChatCard")
        if item.via == AskVia.agent {
            agent
        } else {
            composer
        }
    }

    private var agent: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                TeammateAvatar(login: item.login, name: item.name, has: work.pair?.avatar ?? false, size: 18)
                    .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 4 }
                Text("Asked \(Teammate.profile(item.firstName)): “\(item.question ?? "")”")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Group {
                if item.isThinking {
                    Text("\(Teammate.profile(item.firstName)) is thinking…").foregroundStyle(Palette.muted)
                } else if item.isFailed {
                    Text(item.error ?? "No answer came.").foregroundStyle(Palette.danger)
                } else {
                    Text("\(Teammate.profile(item.firstName)): “\(item.say ?? "")”").foregroundStyle(Palette.text2)
                        .textSelection(.enabled)
                }
            }
            .font(.ui(size: 13))
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 12).padding(.vertical, 6)
            .overlay(alignment: .leading) { Rectangle().fill(PairTint.border).frame(width: 2) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .help("A simulation from \(Teammate.possessive(item.firstName)) GitHub reviews, not \(item.firstName)")
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Spacer(minLength: 60)
                (Text("@\(item.firstName) ").foregroundColor(PairTint.accent).fontWeight(.semibold) + Text(item.question ?? ""))
                    .font(Theme.body).foregroundStyle(Palette.text)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(16), style: .continuous))
            }
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) {
                    TeammateAvatar(login: item.login, name: item.name, has: store.teammate(item.login)?.hasAvatar ?? false, size: 22)
                    Text(Teammate.profile(item.firstName)).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("simulated").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                        .help("Simulated from \(item.firstName)'s review history. Nothing is posted anywhere as them.")
                    Spacer(minLength: 0)
                }
                if item.isThinking {
                    Text("\(Teammate.profile(item.firstName)) is thinking…").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                } else if item.isFailed {
                    Text(item.error ?? "No answer came.").font(.ui(size: 13)).foregroundStyle(Palette.danger)
                } else {
                    Text(item.say ?? "").font(Theme.body).foregroundStyle(Palette.text)
                        .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    if let e = item.evidence, !e.isEmpty {
                        HStack(spacing: 6) {
                            Text("e.g.").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                            ForEach(e, id: \.self) { u in
                                Button(PairWhy.short(u)) { store.open(u) }
                                    .buttonStyle(.plain).font(.ui(size: 12)).foregroundStyle(Palette.primary).help(u)
                            }
                        }
                    }
                    HStack(spacing: 6) {
                        SendToAgent(item: item, work: work)
                        Button("Reply to \(Teammate.profile(item.firstName))") { store.slot(work.id).composerFill = "@\(item.firstName) " }
                            .buttonStyle(LasagnaButton(kind: .secondary))
                    }
                    .controlSize(.small)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(PairTint.surface, radius: 12, stroke: PairTint.border)
        }
    }
}

// MARK: menus

/// "Pair with ▸" and "End pairing" for a work's menus.
struct PairMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if let why = store.pairBlocker(work) {
            // Menus don't show help: the reason is the item.
            Button("Pair with (\(why))") {}.disabled(true)
        } else {
            Menu("Pair with") {
                ForEach(store.pairPeople(repos: work.repoNames).filter { $0.teammate.login != work.pair?.login }, id: \.teammate.login) { p in
                    Button(p.hint.map { "\(Teammate.profile(p.teammate.display)) · \($0)" } ?? Teammate.profile(p.teammate.display)) {
                        store.startPair(work.id, p.teammate.login)
                    }
                }
            }
            if let pair = work.pair {
                Button("End pairing with \(Teammate.profile(pair.firstName))") { store.endPair(work.id) }
            }
        }
    }
}

extension AppStore {
    /// The teammates who can pair (built profiles), those who know the
    /// repos first, each with a "knows billing/" hint when they do.
    func pairPeople(repos: [String]) -> [(teammate: Teammate, hint: String?)] {
        let short = Set(repos.map { $0.lowercased() })
        let all = teammates.filter(\.hasProfile).map { t -> (teammate: Teammate, hint: String?) in
            let area = (t.areas ?? []).first { a in
                short.contains((a.repo.split(separator: "/").last.map(String.init) ?? a.repo).lowercased())
            }
            return (t, area.map { "knows \($0.path)" })
        }
        return all.filter { $0.hint != nil } + all.filter { $0.hint == nil }
    }
}

/// The pair's avatar on a sidebar row. Drawn without a store too (the
/// row's benchmarks), with initials.
struct PairDot: View {
    @Environment(AppStore.self) private var store: AppStore?
    let pair: WorkPair

    var body: some View {
        Group {
            if let store {
                TeammateAvatar(login: pair.login, name: pair.name, has: pair.avatar ?? false, size: 16).environment(store)
            } else {
                Text(Teammate.initials(pair.display))
                    .font(.ui(size: 6, weight: .bold))
                    .frame(width: 16, height: 16)
                    .background(PairTint.surface, in: Circle())
                    .overlay(alignment: .topTrailing) {
                        BotBadge(avatar: 16).offset(x: BotBadge.diameter(16) * 0.28, y: -BotBadge.diameter(16) * 0.28)
                    }
            }
        }
        .help("Pairing with \(Teammate.profileLabel(pair.display))")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Pairing with \(Teammate.profileLabel(pair.display))")
    }
}

// MARK: @mentions

/// The @ list above the composer: the pair first, then anyone else with a
/// profile for one question.
struct MentionList: View {
    let people: [Teammate]
    let pair: String?
    let selected: Int
    let choose: (Teammate) -> Void

    static let rowHeight: CGFloat = 32

    var body: some View {
        VStack(spacing: 2) {
            ForEach(Array(people.prefix(8).enumerated()), id: \.element.login) { i, t in
                let isPair = t.login.caseInsensitiveCompare(pair ?? "") == .orderedSame
                HStack(spacing: 8) {
                    TeammateAvatar(login: t.login, name: t.name, has: t.hasAvatar, size: 18)
                    Text(Teammate.profile(t.display)).font(.ui(size: 13, weight: .medium)).foregroundStyle(i == selected ? Palette.onPrimary : Palette.text)
                    Spacer(minLength: 8)
                    Text(isPair ? "pairing" : "one question").font(.ui(size: 11))
                        .foregroundStyle(i == selected ? Palette.onPrimary.opacity(0.85) : Palette.muted)
                }
                .padding(.horizontal, 8)
                .frame(height: Self.rowHeight)
                .background(i == selected ? Palette.primary : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6), style: .continuous))
                .contentShape(Rectangle())
                .onTapGesture { choose(t) }
            }
        }
        .padding(5)
        .frame(width: 280)
        .surface(Palette.card, radius: 10, stroke: Palette.input)
        .shadow(color: .black.opacity(0.12), radius: 10, y: 4)
        .accessibilityLabel("Mentions")
    }
}

// MARK: the New work sheet

/// New work's Pair with chip: no one, or a teammate (with a "knows" hint
/// for the repo the summary names), and a note on what pairing does.
struct PairPicker: View {
    @Environment(AppStore.self) private var store
    let repo: String?
    @Binding var login: String

    var body: some View {
        let people = store.pairPeople(repos: repo.map { [$0] } ?? [])
        let picked = people.first { $0.teammate.login == login }?.teammate
        VStack(alignment: .leading, spacing: 8) {
            Menu {
                Section("Pair with") {
                    Button("No one") { login = "" }
                    ForEach(people, id: \.teammate.login) { p in
                        Button(p.hint.map { "\(Teammate.profile(p.teammate.display)) · \($0)" } ?? Teammate.profile(p.teammate.display)) { login = p.teammate.login }
                    }
                }
            } label: {
                HStack(spacing: 6) {
                    // A menu's label draws images at their own size, so
                    // the chip shows the symbol, not the avatar.
                    Image(systemName: TeammateSymbol.name).font(.ui(size: 11))
                    Text(picked.map { "Pair with \(Teammate.profile($0.firstName))" } ?? "Pair with")
                    Image(systemName: "chevron.down").font(.ui(size: 9, weight: .semibold))
                }
                .font(.ui(size: 13, weight: picked == nil ? .medium : .semibold))
                .foregroundStyle(picked == nil ? Palette.muted : Palette.text)
                .padding(.horizontal, 10)
                .frame(height: 30)
                .background(picked == nil ? .clear : Palette.primary.opacity(0.12),
                            in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous)
                    .strokeBorder(picked == nil ? Palette.border : Palette.primary))
            }
            .modifier(ThemedMenuStyle())
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel(picked.map { "Pair with \(Teammate.profileLabel($0.display))" } ?? "Pair with no one")
            if let t = picked {
                Text("\(Teammate.possessive(t.firstName)) review profile watches the work as it goes and notes what \(t.firstName) usually raises: on the plan, as code lands, before commits and PRs. You and the agent can ask it anything. Simulated from \(Teammate.possessive(t.firstName)) GitHub reviews; nothing is posted anywhere as them.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .surface(Palette.canvas, radius: 10)
            }
        }
    }
}
