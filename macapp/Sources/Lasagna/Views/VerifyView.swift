import SwiftUI

/// Where a project is verified, phase by phase: the verifier's one running
/// app, what it checks, what it saw, and your own go at the same checks.
/// A phase's code is yours to review only once both are done.
struct VerifyView: View {
    @Environment(AppStore.self) private var store
    let project: Project
    let chat: () -> Void
    /// The phases opened or closed by hand.
    @State private var flipped: Set<String> = []

    var body: some View {
        let phases = project.tested
        let now = phases.first { ![.review, .live, .done].contains(project.state($0.key)) }?.key
        VStack(alignment: .leading, spacing: 14) {
            if let v = project.verifier.flatMap(store.work) {
                if project.trial?.apps?.isEmpty != false {
                    Label(place(v), systemImage: "desktopcomputer").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                }
                VerifierLine(verifier: v, project: project, chat: chat)
                ForEach(project.trial?.apps ?? [], id: \.self) { TrialAppCard(app: $0, verifier: v) }
                ForEach(phases) { ph in
                    let start = ph.key == now || project.state(ph.key) == .review
                    PhaseTestCard(project: project, phase: ph, open: start != flipped.contains(ph.key)) {
                        if flipped.remove(ph.key) == nil { flipped.insert(ph.key) }
                    }
                }
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Nothing to verify yet").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                    Text(project.isApproved ? "Its verifier is opening." : "Once you approve the plan, you get a verifier agent to talk to about testing each phase. What it tests shows here.")
                        .font(.ui(size: 13.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
                }
                .padding(18)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.card, radius: 10)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onDisappear { store.proofShow = nil }
    }

    private func place(_ v: Work) -> String {
        let who = v.agentName.nonEmpty.map { "\($0), the verifier," } ?? "The verifier"
        if v.status == Status.queued, let m = project.machine.nonEmpty { return "\(who) opens on \(m) once that machine can take it" }
        return "\(who) runs on " + (v.placeName == "This Mac" ? "this Mac" : v.placeName)
    }
}

/// What the verifier is doing, or needs.
private struct VerifierLine: View {
    @Environment(AppStore.self) private var store
    let verifier: Work
    let project: Project
    let chat: () -> Void

    var body: some View {
        let needs = store.needs(verifier.id), held = store.asked(verifier) != nil
        if held || verifier.isWorking || verifier.status == Status.starting {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    if !held { ProgressView().controlSize(.small) }
                    Text((verifier.agentName.nonEmpty ?? "The verifier") + (held ? " needs an answer" : " is working")).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                    Spacer(minLength: 8)
                    Button(held ? "Answer it" : "Open its chat", action: chat).buttonStyle(LasagnaButton(kind: held ? .primary : .secondary))
                }
                if let needs { Text(needs.reason.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                else if let q = store.question(verifier) { Text(q.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                else if !held { LiveLines(work: verifier) }
            }
            .padding(18)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 10)
            .task(id: verifier.id) { await store.loadChat(verifier.id) }
        }
    }
}

/// One phase: where it is, and each check of it against every run, with
/// its PRs once they're yours.
private struct PhaseTestCard: View {
    @Environment(AppStore.self) private var store
    let project: Project
    let phase: Phase
    let open: Bool
    let flip: () -> Void
    @State private var width: CGFloat = 1000
    /// The checks opened, or closed where they start open, and the earlier
    /// run each one shows.
    @State private var flipped: Set<String> = []
    @State private var picked: [String: Int] = [:]
    @State private var allNote = false

    var body: some View {
        let state = project.state(phase.key) ?? .building
        let checks = project.checks(of: phase)
        let test = project.trial?.phases?.first { $0.key == phase.key }
        let runs = VerifyRuns(checks: checks, test: test)
        let own = VerifyRuns.columns(runs.runs.count, width: width)
        VStack(alignment: .leading, spacing: 0) {
            header(state, runs, own, test?.retest?.held.nonEmpty ?? says(state, checks, again: !runs.runs.isEmpty))
            if open {
                let note = ([.live, .done, .fixing].contains(state) ? test?.liveNote.nonEmpty : nil) ?? test?.note.nonEmpty
                if note != nil || state == .review || !store.asks(in: phase, of: project).isEmpty {
                    Divider()
                    VStack(alignment: .leading, spacing: 8) {
                        if let note {
                            Text((tester ?? "Verifier") + ": " + note).font(.ui(size: 13)).foregroundStyle(Palette.muted).lineLimit(allNote ? nil : 2).fixedSize(horizontal: false, vertical: true)
                                .onTapGesture { allNote.toggle() }.help(allNote ? "Show less" : "Show all of it")
                        }
                        if state == .review { prs }
                        asks
                    }
                    .padding(.leading, 34).padding(.trailing, 16).padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                ForEach(runs.rows) { r in
                    Divider()
                    CheckRow(project: project.id, row: r, runs: runs, own: own, width: width,
                             yours: [.yours, .review].contains(state) || r.check?.tested == Trial.Check.works,
                             open: flipped.contains(r.key) != runs.runs.isEmpty, picked: picked[r.key],
                             flip: { picked[r.key] = nil; if flipped.remove(r.key) == nil { flipped.insert(r.key) } },
                             pick: { picked[r.key] = $0; if !runs.runs.isEmpty { flipped.insert(r.key) } })
                }
            }
        }
        .surface(Palette.card, radius: 10)
        .onGeometryChange(for: CGFloat.self) { $0.size.width.rounded() } action: { width = $0 }
    }

    private func header(_ state: PhaseState, _ runs: VerifyRuns, _ own: Int, _ says: String) -> some View {
        let number = project.phases?.firstIndex(of: phase), mine = [.yours, .review].contains(state)
        let status = Text(state.title).font(.ui(size: 13, weight: mine ? .semibold : .regular)).foregroundStyle(color(state))
        let grid = open && !runs.runs.isEmpty
        return HStack(spacing: 0) {
            Button(action: flip) {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.muted).rotationEffect(.degrees(open ? 90 : 0))
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(alignment: .firstTextBaseline, spacing: 9) {
                            if let number { Text("Phase \(number + 1)").foregroundStyle(PhaseInk.page(number) ?? Palette.muted).fixedSize() }
                            Text(phase.title).foregroundStyle(Palette.text).lineLimit(open ? 2 : 1).multilineTextAlignment(.leading)
                        }
                        .font(.ui(size: open ? 16 : 14, weight: .semibold))
                        if open {
                            (status + Text(runs.summary.map { "  " + $0 } ?? "").font(.ui(size: 13)).foregroundStyle(Palette.text2))
                                .multilineTextAlignment(.leading).lineLimit(2)
                            Text(says).font(.ui(size: 13)).foregroundStyle(Palette.muted).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    Spacer(minLength: 8)
                    if !open { status.fixedSize() }
                }
                .padding(.horizontal, 14).padding(.vertical, open ? 12 : 13)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(open ? "Hides its checks" : "Shows its checks")
            if grid {
                let old = runs.runs.dropLast(own)
                ForEach(runs.runs.suffix(own).reversed()) { r in
                    let last = r.n == runs.last?.n
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Run \(r.n)").font(.ui(size: 14, weight: .semibold)).foregroundStyle(last ? Palette.text : Palette.text2)
                        if r.at > 0 { Text(RunTime.text(r.at)).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1).minimumScaleFactor(0.85) }
                    }
                    .padding(.horizontal, 12)
                    .frame(width: last ? VerifyRuns.latest : VerifyRuns.earlier, alignment: .leading).frame(maxHeight: .infinity)
                    .background { Rectangle().fill(last ? Palette.hover : .clear) }
                }
                if let first = old.first, let end = old.last {
                    Text(old.count == 1 ? "Run \(first.n)" : "Runs \(end.n)–\(first.n)").font(.ui(size: 12.5, weight: .semibold)).foregroundStyle(Palette.muted).lineLimit(1)
                        .frame(width: VerifyRuns.folded(old.count))
                }
                Text("You").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text).frame(width: VerifyRuns.you)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func color(_ s: PhaseState) -> Color {
        switch s {
        case .yours, .review, .testing: Palette.accent
        case .fixing: Palette.danger
        case .live, .done: Palette.success
        case .building, .next: Palette.muted
        }
    }

    private var tester: String? { project.verifier.flatMap(store.work)?.agentName.nonEmpty }

    private func says(_ s: PhaseState, _ checks: [Trial.Check], again: Bool) -> String {
        let steps = project.steps(of: phase).isEmpty ? project.subtasks ?? [] : project.steps(of: phase)
        let built = steps.filter { [.ready, .merged].contains(store.progress($0, in: project.subtasks ?? []).step) }.count
        let v = tester ?? "the verifier", V = tester ?? "The verifier"
        let lead = store.work(project.id)?.agentName.nonEmpty.map { $0 + ", the lead," } ?? "The lead developer"
        return switch s {
        case .building: "\(built) of \(steps.count) steps are built. " + (again ? "\(V) has tested it already. If its code changes, that counts as an earlier version." : checks.isEmpty ? "Ask \(v) how it would test this." : "This is how \(v) will test it. Tell it in its chat if you want something else.")
        case .next: "Its PRs are green. The phase before it comes first."
        case .testing: again ? "The fixes are in and its PRs are green. \(V) tests it again by itself." : "Its PRs are green. Tell \(v) in the chat when you want it tested."
        case .fixing: "Something didn't work. \(lead) is getting it fixed, then \(v) tests it again by itself."
        case .yours: "Now try each one yourself: \(checks.filter { $0.result == Trial.Check.works }.count) of \(checks.count) done."
        case .review: "You and \(v) both saw it work. Review the code and merge it when you're happy."
        case .live: "Tested and merged. If it runs somewhere live, ask \(v) to check it there."
        case .done: "Merged, and seen working live."
        }
    }

    /// What its agents need from you before it can be checked or go live.
    @ViewBuilder private var asks: some View {
        let asks = store.asks(in: phase, of: project)
        if !asks.isEmpty {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(asks.enumerated()), id: \.element.id) { i, w in
                    if i > 0 { Divider() }
                    if let n = store.needs(w.id) {
                        Button { store.boardDetail = w.id } label: {
                            HStack(alignment: .firstTextBaseline, spacing: 10) {
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(n.kind == .live ? "Before it goes live" : n.kind == .setup ? "To verify it" : (w.agentName.nonEmpty ?? "Its agent") + " asks").font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.muted)
                                    Text(n.reason.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                                }
                                Spacer(minLength: 8)
                                Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.muted)
                            }
                            .padding(14).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .surface(Palette.canvas, radius: 8)
        }
    }

    private var prs: some View {
        let steps = project.steps(of: phase).isEmpty ? project.subtasks ?? [] : project.steps(of: phase)
        return VStack(spacing: 8) {
            ForEach(steps) { t in if let pr = store.planPR(t) { TaskPRRow(repo: store.planRepo(t), pr: pr) } }
        }
    }
}

/// The app to open: whether it's up, and how to get in.
private struct TrialAppCard: View {
    @Environment(AppStore.self) private var store
    let app: Trial.App
    let verifier: Work
    @State private var up: Bool?

    /// Where this Mac reaches it: through the tunnel to the verifier's
    /// machine when it listens there.
    private var reached: URL? {
        guard let url = URL(string: app.url), verifier.isRemote, SafeURL.isLoopback(url) else { return URL(string: app.url) }
        return store.tunnel(verifier, url)
    }

    var body: some View {
        let url = reached
        let place = verifier.placeName == "This Mac" ? "this Mac" : verifier.placeName
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 10) {
                StatusDot(color: up == true ? Palette.success : up == false ? Palette.danger : Palette.faint, size: 8)
                Text(app.name).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1).layoutPriority(1)
                Text(up == true ? "Running on \(place)" : up == false ? "Not running on \(place). Ask \(verifier.agentName.nonEmpty ?? "the verifier") to start it." : "Looking for it on \(place)")
                    .font(.ui(size: 13)).foregroundStyle(up == false ? Palette.danger : Palette.text2).lineLimit(1)
                // Only where all of it has room.
                ViewThatFits(in: .horizontal) {
                    Text(url?.absoluteString ?? app.url).font(.ui(size: 12.5)).foregroundStyle(Palette.muted).textSelection(.enabled).lineLimit(1).fixedSize()
                    Color.clear.frame(width: 0, height: 1)
                }
                .layoutPriority(-1)
                Spacer(minLength: 8)
                Button("Open it") { if let url { NSWorkspace.shared.open(url) } }.buttonStyle(LasagnaButton(kind: .primary)).disabled(up == false || url == nil)
            }
            if let s = app.signIn, !s.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text("Sign in").font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.muted)
                    Text(s).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                }
                .padding(.leading, 18)
            }
        }
        .task(id: url) {
            while !Task.isCancelled {
                if let url { up = await Self.answers(url) } else { up = false }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    /// Whether anything answers there, whatever it says.
    private static func answers(_ url: URL) async -> Bool {
        var r = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 4)
        r.httpMethod = "HEAD"
        return (try? await URLSession.shared.data(for: r, delegate: StayPut.shared)) != nil
    }

    /// A redirect is an answer; it isn't followed.
    private final class StayPut: NSObject, URLSessionTaskDelegate {
        static let shared = StayPut()
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest) async -> URLRequest? { nil }
    }
}

/// When a run was: "Today, 7:52 AM".
enum RunTime {
    private static let format: DateFormatter = {
        let f = DateFormatter()
        f.doesRelativeDateFormatting = true; f.dateStyle = .medium; f.timeStyle = .short; f.formattingContext = .beginningOfSentence
        return f
    }()
    static func text(_ at: Int64) -> String { format.string(from: Date(timeIntervalSince1970: TimeInterval(at))).replacingOccurrences(of: " at ", with: ", ") }
}

/// One check across the runs, and for you. Open, it shows what to do and
/// see, and an earlier run beside the latest.
private struct CheckRow: View {
    @Environment(AppStore.self) private var store
    let project: String
    let row: VerifyRuns.Row
    let runs: VerifyRuns
    /// How many of the latest runs have a column.
    let own: Int
    /// The card's width: two runs go side by side where they have room.
    let width: CGFloat
    /// It's your turn to try it.
    let yours: Bool
    let open: Bool
    let picked: Int?
    let flip: () -> Void
    let pick: (Int) -> Void
    @State private var telling = false
    @State private var note = ""

    private var works: Bool { row.check?.result == Trial.Check.works }
    private var wrong: Bool { row.check?.result == Trial.Check.wrong }

    var body: some View {
        let pair = runs.pair(row.key, picked: picked)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
                Button(action: flip) {
                    HStack(spacing: 10) {
                        Image(systemName: "chevron.right").font(.ui(size: 9, weight: .semibold)).foregroundStyle(Palette.muted).rotationEffect(.degrees(open ? 90 : 0))
                        Text(row.title).font(.ui(size: 14, weight: .medium)).foregroundStyle(row.check == nil ? Palette.muted : Palette.text).lineLimit(2).multilineTextAlignment(.leading)
                        Spacer(minLength: 4)
                    }
                    .padding(.leading, 14).padding(.vertical, 8).frame(minHeight: 48).contentShape(Rectangle())
                }
                .buttonStyle(.plain).accessibilityHint(open ? "Hides what was seen" : "Shows what was seen")
                if !runs.runs.isEmpty {
                    let old = runs.runs.dropLast(own)
                    ForEach(runs.runs.suffix(own).reversed()) { r in
                        let last = r.n == runs.last?.n
                        cell(r.n, on: open && pair.contains(r.n))
                            .frame(width: last ? VerifyRuns.latest : VerifyRuns.earlier).frame(maxHeight: .infinity)
                            .background { Rectangle().fill(last ? Palette.hover : .clear) }
                    }
                    if !old.isEmpty {
                        HStack(spacing: 0) {
                            ForEach(old.suffix(VerifyRuns.dots).reversed()) { r in
                                let w = runs.word(row.key, in: r.n)
                                Button { pick(r.n) } label: { dot(w).frame(width: 20, height: 40).contentShape(Rectangle()) }
                                    .buttonStyle(.plain).disabled(w == nil)
                                    .help("Run \(r.n): \(w?.text ?? "Not a check then")").accessibilityLabel("Run \(r.n): \(w?.text ?? "Not a check then")")
                            }
                        }
                        .frame(width: VerifyRuns.folded(old.count))
                    }
                    you.frame(width: VerifyRuns.you)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            if open { inside(pair).padding(.leading, 34).padding(.trailing, 16).padding(.top, 6).padding(.bottom, 18) }
        }
        // What you wrote comes back when it couldn't be saved.
        .onChange(of: store.trialDrafts[TrialTick.id(project, row.key)], initial: true) { _, draft in
            if let draft { note = draft; telling = true }
        }
        .background(open && !runs.runs.isEmpty ? Palette.hover.opacity(0.5) : .clear)
    }

    @ViewBuilder private func cell(_ n: Int, on: Bool) -> some View {
        if let w = runs.word(row.key, in: n) {
            Button { pick(n) } label: {
                HStack(spacing: 8) {
                    Image(systemName: w.symbol).font(.ui(size: 14, weight: .medium))
                    Text(w.text).font(.ui(size: 13, weight: .semibold)).lineLimit(1)
                    Spacer(minLength: 0)
                }
                .foregroundStyle(w == .again ? .white : w.color)
                .padding(.horizontal, 9).frame(maxHeight: .infinity)
                .background(w == .again ? Color(hex: 0xb3261e) : on ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(7)))
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain).padding(3)
            .accessibilityLabel("\(row.title), run \(n): \(w.text)")
        } else {
            Text("–").foregroundStyle(Palette.faint).help("It wasn't a check in run \(n)")
        }
    }

    private func dot(_ w: VerifyRuns.Word?) -> some View {
        ZStack {
            switch w {
            case nil: Color.clear
            case .notTested, .unknown: Circle().strokeBorder(Palette.muted, style: StrokeStyle(lineWidth: 1.5, dash: [2.5, 2]))
            // A ring, so that it isn't told from the rest by colour alone.
            case .wrong, .again, .from(_, works: false): Circle().strokeBorder(Palette.danger, lineWidth: 3)
            case .works, .fixed, .from(_, works: true): Circle().fill(Palette.success.opacity(0.75))
            }
        }
        .frame(width: 10, height: 10)
    }

    @ViewBuilder private var you: some View {
        if wrong {
            Button(action: flip) { Image(systemName: "exclamationmark.circle.fill").font(.ui(size: 17)).foregroundStyle(NeedsKind.amber) }
                .buttonStyle(.plain).help("You said something's off")
        } else if row.check != nil {
            Button { store.checkTrial(project, row.key, works ? "" : Trial.Check.works) } label: {
                Image(systemName: works ? "checkmark.square.fill" : "square").font(.ui(size: 18)).foregroundStyle(works ? Palette.success : yours ? Palette.text : Palette.faint)
                    .frame(width: 34, height: 34).contentShape(Rectangle())
            }
            .buttonStyle(.plain).disabled(!yours)
            .help(yours ? works ? "Take it back" : "It works for you too" : "Yours to tick once it works for the verifier")
            .accessibilityLabel("It works for me: \(row.title)").accessibilityValue(works ? "Ticked" : "Not ticked")
        }
    }

    private func inside(_ pair: [Int]) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            if yours || pair.isEmpty { todo }
            if !pair.isEmpty {
                let sides = width < 560 ? AnyLayout(VStackLayout(alignment: .leading, spacing: 18)) : AnyLayout(HStackLayout(alignment: .top, spacing: 28))
                sides { ForEach(pair, id: \.self) { pane($0).frame(maxWidth: .infinity, alignment: .topLeading) } }
            }
            if !yours, !pair.isEmpty { todo }
            if yours, !works { verdict }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder private var todo: some View {
        if let c = row.check, c.how.nonEmpty != nil || c.expect.nonEmpty != nil {
            VStack(alignment: .leading, spacing: 5) {
                if let h = c.how.nonEmpty { Text("How: " + h).foregroundStyle(yours || runs.runs.isEmpty ? Palette.text2 : Palette.muted) }
                if let e = c.expect.nonEmpty { Text("You should see: " + e).foregroundStyle(Palette.muted) }
            }
            .font(.ui(size: 13)).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
        } else if row.check == nil {
            Text("The verifier no longer checks this.").font(.ui(size: 13)).foregroundStyle(Palette.muted)
        }
    }

    @ViewBuilder private var verdict: some View {
        if telling {
            HStack(alignment: .bottom, spacing: 8) {
                TextField("What's off?", text: $note, axis: .vertical).lineLimit(1...4).lasagnaField().onSubmit(tell)
                Button("Send", action: tell).buttonStyle(LasagnaButton(kind: .primary)).disabled(trimmed.isEmpty)
                Button("Cancel") { telling = false; store.trialDrafts[TrialTick.id(project, row.key)] = nil }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        } else {
            HStack(spacing: 8) {
                Button("Works") { store.checkTrial(project, row.key, Trial.Check.works) }.buttonStyle(LasagnaButton())
                Button("Something's off") { note = ""; telling = true }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
    }

    /// What was seen in one run.
    @ViewBuilder private func pane(_ n: Int) -> some View {
        if let c = runs.result(row.key, in: n), let w = runs.word(row.key, in: n) {
            // The one it came from is the build it was tested on.
            let commits = (runs.runs.first { $0.n == (c.from ?? 0 > 0 ? c.from! : n) }?.commits ?? [:]).sorted { $0.key < $1.key }
            VStack(alignment: .leading, spacing: 9) {
                HStack(spacing: 8) {
                    Text("Run \(n)").foregroundStyle(Palette.text)
                    Label(w.text, systemImage: w.symbol).foregroundStyle(w.color)
                    Text(commits.count > 2 ? "\(commits.count) PRs" : commits.map { String($0.value.prefix(7)) }.joined(separator: ", "))
                        .font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.muted)
                        .help(commits.map { "\($0.key) at \($0.value.prefix(7))" }.joined(separator: "\n"))
                }
                .font(.ui(size: 13.5, weight: .semibold)).lineLimit(1)
                if c.title != row.title { Text("Checked as: " + c.title).font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
                Text(c.saw.nonEmpty ?? "What the verifier saw wasn't kept.").font(.ui(size: 13.5)).lineSpacing(2).foregroundStyle(c.saw.nonEmpty == nil ? Palette.muted : Palette.text).textSelection(.enabled)
                // The latest run's word is the check's own, which shows at once.
                let now = n == runs.last?.n ? row.check : nil
                if (now.map(\.result) ?? c.user) == Trial.Check.wrong { Text("You said: " + ((now.map(\.note) ?? c.userNote).nonEmpty ?? "it doesn't work")).font(.ui(size: 13)).foregroundStyle(NeedsKind.amber) }
                if let proof = c.proof, !proof.isEmpty {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 120, maximum: 158), spacing: 12, alignment: .topLeading)], alignment: .leading, spacing: 12) {
                        ForEach(Array(proof.enumerated()), id: \.offset) { i, path in
                            Button { store.proofShow = ProofShow(title: row.title, run: n, word: w, paths: proof, at: i) } label: {
                                VStack(alignment: .leading, spacing: 6) {
                                    ProofImage(path: path, small: true).clipShape(RoundedRectangle(cornerRadius: Theme.r(6))).frame(maxWidth: .infinity, alignment: .leading).frame(height: 118, alignment: .bottomLeading)
                                    Text(ProofShow.caption(path, i)).font(.ui(size: 12)).foregroundStyle(Palette.text2).lineLimit(2).multilineTextAlignment(.leading)
                                }
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain).help("See it bigger")
                        }
                    }
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var trimmed: String { note.trimmingCharacters(in: .whitespacesAndNewlines) }
    private func tell() {
        guard !trimmed.isEmpty else { return }
        store.checkTrial(project, row.key, Trial.Check.wrong, note: trimmed)
        telling = false
    }
}
