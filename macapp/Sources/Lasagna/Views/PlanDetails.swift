import SwiftUI

/// The plan in words: what it is, its phases, what was decided and what
/// changed.
struct PlanDetails: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project
    /// How wide the text is when it has the page to itself.
    var column: CGFloat?

    var body: some View {
        let lanes = project.lanes
        let choices = store.planChoices(project, lanes)
        VStack(spacing: 0) {
            HStack(spacing: 22) {
                ForEach(PlanSection.allCases) { tab($0, count($0, choices)) }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 22)
            .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
            ScrollViewReader { scroll in
                ScrollView {
                    Group {
                        switch store.planSection {
                        case .summary: PlanSummary(room: room, project: project, lanes: lanes)
                        case .phases:
                            VStack(spacing: 0) {
                                ForEach(lanes) { PhaseRow(room: room, project: project, lane: $0, choices: choices) }
                            }
                        case .decisions: decisions(choices)
                        case .history: PlanHistory(project: project)
                        }
                    }
                    .frame(maxWidth: column ?? .infinity, alignment: .topLeading)
                    .padding(.horizontal, 22).padding(.top, 8).padding(.bottom, 22)
                    .frame(maxWidth: .infinity)
                }
                .id(store.planSection)
                .onAppear { show(scroll) }
                .onChange(of: store.planPick) { show(scroll) }
            }
        }
        .surface(Palette.card, radius: 8)
    }

    /// Brings what you picked on the drawing into view.
    private func show(_ scroll: ScrollViewProxy) {
        guard store.planSection == .phases, let pick = store.planPick else { return }
        Task { @MainActor in
            switch pick {
            case .phase(let k): scroll.scrollTo("phase " + k, anchor: .top)
            case .step(let k): scroll.scrollTo("step " + k)
            }
        }
    }

    private func count(_ s: PlanSection, _ choices: [PlanChoices]) -> Int {
        switch s {
        case .summary: store.pulse(room).needs
        case .phases: project.phases?.count ?? 0
        case .decisions: choices.reduce(0) { $0 + $1.choices.count }
        case .history: project.changes?.count ?? 0
        }
    }

    private func tab(_ s: PlanSection, _ n: Int) -> some View {
        let on = store.planSection == s
        return Button { store.planSection = s } label: {
            HStack(spacing: 6) {
                Text(s.title).font(.ui(size: 14.5, weight: .semibold)).foregroundStyle(on ? Palette.text : Palette.muted)
                // On the summary it's how much needs you.
                if n > 0 { Text("\(n)").font(.ui(size: 14.5, weight: .medium)).monospacedDigit().foregroundStyle(s == .summary ? NeedsKind.amber : Palette.muted) }
            }
            .frame(height: 46)
            .overlay(alignment: .bottom) { if on { Rectangle().fill(Palette.text).frame(height: 2) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain).fixedSize()
        .accessibilityAddTraits(on ? .isSelected : [])
        .accessibilityHint(s == .summary && n > 0 ? "\(n) need you" : "")
    }

    /// Every decision, the phase you're looking at first.
    @ViewBuilder private func decisions(_ all: [PlanChoices]) -> some View {
        let open = store.planOpen(project)
        let first = all.filter { $0.lane != nil && $0.id == open }
        if all.isEmpty { PlanNote("None written down yet.") }
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(first + all.filter { a in !first.contains { $0.id == a.id } }) { g in
                VStack(alignment: .leading, spacing: 0) {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        if let n = g.lane?.number, n >= 0 { Text("\(n + 1)").foregroundStyle(PhaseInk.page(n) ?? Palette.muted) }
                        Text(g.lane?.phase.title ?? "The whole plan").foregroundStyle(Palette.text)
                    }
                    .font(.ui(size: 15, weight: .semibold)).padding(.top, 8).padding(.bottom, 9)
                    .accessibilityAddTraits(.isHeader)
                    ForEach(g.choices) { ChoiceRow(project: project.id, choice: $0) }
                }
                .padding(.bottom, 14)
            }
        }
    }
}

/// A heading in the details.
private struct PlanHead: View {
    let title: String
    init(_ title: String) { self.title = title }

    var body: some View {
        Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.muted).accessibilityAddTraits(.isHeader)
    }
}

private struct PlanNote: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text).font(.ui(size: 13.5)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            .padding(.vertical, 9).frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct PlanLine: ViewModifier {
    func body(content: Content) -> some View {
        content.overlay(alignment: .top) { Rectangle().fill(Palette.border).frame(height: 1) }
    }
}

private struct PlanLink: View {
    let title: String
    let act: () -> Void

    var body: some View {
        Button(action: act) { Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.accent).padding(.vertical, 2).contentShape(Rectangle()) }
            .buttonStyle(.plain).fixedSize()
    }
}

/// What was decided and why, and what it was instead of.
private struct ChoiceRow: View {
    @Environment(AppStore.self) private var store
    let project: String
    let choice: PlanChoice

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text(choice.decision.inlineMarkdown).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
                PlanLink(title: "Change") { store.startChat(project, "Change this decision in the plan: \(choice.decision.trimmingCharacters(in: CharacterSet(charactersIn: ". "))). Instead: ") }
                    .accessibilityLabel("Change: \(choice.decision)")
            }
            if let why = choice.why { Text(why.inlineMarkdown).font(.ui(size: 13.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true) }
            if let over = choice.over { Text("Instead of: \(over)").font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true) }
        }
        .lineSpacing(2).textSelection(.enabled)
        .padding(.vertical, 10)
        .modifier(PlanLine())
    }
}

/// One phase, a line until it's open.
private struct PhaseRow: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project
    let lane: PlanLane
    let choices: [PlanChoices]

    var body: some View {
        let on = !store.planShut && store.planOpen(project) == lane.id
        VStack(alignment: .leading, spacing: 0) {
            Button { if on { store.planShut = true } else { store.pickPlan(.phase(lane.id)) } } label: {
                HStack(spacing: 12) {
                    if lane.number >= 0 { Text("\(lane.number + 1)").font(.ui(size: 15, weight: .bold)).foregroundStyle(PhaseInk.page(lane.number) ?? Palette.muted).frame(width: 14, alignment: .leading) }
                    Text(lane.phase.title).font(.ui(size: on ? 17 : 15, weight: on ? .semibold : .medium)).foregroundStyle(Palette.text)
                        .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 8)
                    PhaseWord(progress: store.progress(of: lane.phase, in: project))
                    Image(systemName: "chevron.down").font(.ui(size: 11, weight: .semibold)).foregroundStyle(Palette.muted).rotationEffect(.degrees(on ? 0 : -90))
                }
                .padding(.vertical, 6).frame(minHeight: 46)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(on ? "Open" : "Closed")
            if on { PhaseBody(room: room, project: project, lane: lane, choices: choices).padding(.leading, lane.number >= 0 ? 26 : 0).padding(.top, 6).padding(.bottom, 24) }
        }
        .id("phase " + lane.id)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }
}

/// A state in words, in the page's colours.
private struct PhaseWord: View {
    let progress: PRProgress

    var body: some View {
        Text(progress.text).font(.ui(size: 12.5, weight: .semibold)).foregroundStyle(progress.pageColor).lineLimit(1).fixedSize()
    }
}

private struct PhaseBody: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project
    let lane: PlanLane
    let choices: [PlanChoices]

    /// How many decisions or changes a phase shows before the rest are in
    /// their own section.
    static let few = 5

    var body: some View {
        let ph = lane.phase
        let all = lane.steps.map { store.progress($0, in: project.subtasks ?? []) }
        let state = project.verifier.nonEmpty == nil ? nil : project.state(ph.key)
        let merged = !all.isEmpty && all.allSatisfy { $0.step == .merged }
        VStack(alignment: .leading, spacing: 22) {
            if project.isApproved, !lane.steps.isEmpty {
                RailView(rail: PhaseRail(state, built: all.allSatisfy { $0.step == .merged || $0.step == .ready }, merged: merged), ink: PhaseInk.page(lane.number) ?? Palette.accent)
            }
            if let goal = ph.goal.nonEmpty {
                Text(goal.inlineMarkdown).font(.ui(size: 15)).lineSpacing(3).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
            let done = ph.done.flatMap { $0.isEmpty ? nil : $0 } ?? ph.doneWhen.nonEmpty.map { [$0] } ?? []
            if !done.isEmpty { finished(done, state == .done || state == nil && merged) }
            VStack(alignment: .leading, spacing: 7) {
                PlanHead("Tasks")
                VStack(spacing: 0) {
                    ForEach(Array(zip(lane.steps, all)), id: \.0.id) { t, p in TaskRow(project: project, subtask: t, progress: p) }
                    if lane.steps.isEmpty { PlanNote("No tasks in it yet.").modifier(PlanLine()) }
                }
            }
            if project.isApproved, !lane.steps.isEmpty, lane.number >= 0 || project.phases?.isEmpty != false { tests(state) }
            let mine = choices.first { $0.lane?.id == lane.id }?.choices ?? []
            if !mine.isEmpty {
                VStack(alignment: .leading, spacing: 7) {
                    PlanHead("Decisions made")
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(mine.prefix(Self.few)) { ChoiceRow(project: project.id, choice: $0) }
                        if mine.count > Self.few { PlanLink(title: "See all \(mine.count)") { store.pickPlan(.phase(lane.id)); store.planSection = .decisions }.padding(.top, 4) }
                    }
                }
            }
            let changed = lane.number < 0 ? [] : (project.changes ?? []).reversed().map { PlanNotes.line($0, in: project) }.filter { $0.phases.contains(lane.id) }
            if !changed.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    PlanHead("Plan changes")
                    ForEach(Array(changed.prefix(Self.few).enumerated()), id: \.offset) { _, c in
                        Text(c.title.inlineMarkdown).font(.ui(size: 13.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
                    }
                    PlanLink(title: changed.count > Self.few ? "See all \(changed.count) in History" : "See why in History") { store.planSection = .history }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func finished(_ lines: [String], _ ok: Bool) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            PlanHead("Finished when")
            ForEach(lines, id: \.self) { x in
                HStack(alignment: .firstTextBaseline, spacing: 9) {
                    Image(systemName: ok ? "checkmark.circle" : "circle").font(.ui(size: 13, weight: .medium)).foregroundStyle(ok ? Palette.success : Palette.muted)
                        .accessibilityLabel(ok ? "Done" : "Not yet")
                    Text(x.inlineMarkdown).font(.ui(size: 14)).lineSpacing(2).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    @ViewBuilder private func tests(_ state: PhaseState?) -> some View {
        let runs = VerifyRuns(checks: project.checks(of: lane.phase), test: project.trial?.phases?.first { $0.key == lane.id }).runs
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline) {
                PlanHead("Test results")
                Spacer(minLength: 8)
                if !runs.isEmpty { PlanLink(title: "Open in Verify") { store.showPage(.verify, of: project.id) } }
            }
            .padding(.bottom, 7)
            ForEach(runs.reversed()) { r in
                let bad = r.checks.contains { $0.result == Trial.Check.wrong }
                let good = r.checks.allSatisfy { $0.result == Trial.Check.works }
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text("Run \(r.n)").fontWeight(.semibold).foregroundStyle(Palette.text).frame(width: 48, alignment: .leading)
                    Text(r.at > 0 ? RunTime.text(r.at) : "").foregroundStyle(Palette.muted).lineLimit(1)
                    Spacer(minLength: 8)
                    Text(VerifyRuns.words(r)).fontWeight(.semibold).foregroundStyle(bad ? Palette.danger : good ? Palette.success : Palette.text2)
                        .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                }
                .font(.ui(size: 13.5)).padding(.vertical, 8)
                .modifier(PlanLine())
            }
            if runs.isEmpty { PlanNote(untested(state)).modifier(PlanLine()) }
        }
    }

    private func untested(_ state: PhaseState?) -> String {
        guard let state, let v = project.verifier.nonEmpty else { return "None yet." }
        let who = store.work(v)?.agentName.nonEmpty
        return switch state {
        case .testing: "None yet. It's built, so tell \(who ?? "the verifier") to test it when you're ready."
        case .building, .next, .fixing: "None yet. \(who ?? "The verifier") can test it once it's built."
        default: "None were kept."
        }
    }
}

/// The way to live, a piece per stop.
private struct RailView: View {
    let rail: PhaseRail
    let ink: Color

    var body: some View {
        HStack(alignment: .top, spacing: 6) {
            ForEach(Array(rail.names.enumerated()), id: \.offset) { i, name in
                let on = i < rail.reached
                VStack(alignment: .leading, spacing: 6) {
                    RoundedRectangle(cornerRadius: Theme.r(3)).fill(on ? ink : Palette.text.opacity(0.14)).frame(height: 5)
                    Text(name).font(.ui(size: 12.5, weight: on ? .semibold : .regular)).foregroundStyle(on ? Palette.text : Palette.muted).lineLimit(1).minimumScaleFactor(0.8)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(rail.reached == 0 ? "Not built yet" : "So far: " + rail.names.prefix(rail.reached).joined(separator: ", "))
    }
}

/// A step in its phase. Picked, it shows what happens in it and leads to
/// its agent and its PR.
private struct TaskRow: View {
    @Environment(AppStore.self) private var store
    let project: Project
    let subtask: Subtask
    let progress: PRProgress

    var body: some View {
        let on = store.planPick == .step(subtask.key)
        VStack(alignment: .leading, spacing: 0) {
            Button { store.pickPlan(on ? .phase(project.lane(of: subtask)) : .step(subtask.key)) } label: {
                HStack(alignment: .firstTextBaseline, spacing: 14) {
                    title.font(.ui(size: 14)).foregroundStyle(Palette.text).lineSpacing(2)
                        .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
                    HStack(spacing: 8) {
                        PhaseWord(progress: progress)
                        if let pr = store.planPR(subtask) { Text(verbatim: "#\(pr.number)").font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize() }
                    }
                }
                .padding(.vertical, 10)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(on ? "Open" : "Closed")
            if on, let work = store.work(project.id) {
                StepBody(subtask: subtask, work: work, project: project, folded: true).padding(.bottom, 14)
            }
        }
        .padding(.horizontal, on ? 10 : 0)
        .background { if on { Rectangle().fill(Palette.text.opacity(0.07)) } }
        .modifier(PlanLine())
        .id("step " + subtask.key)
        .contextMenu { StepMenu(subtask: subtask) }
    }

    private var title: Text {
        let name = store.planTitle(subtask)
        guard let who = store.planAgent(subtask)?.agentName.nonEmpty else { return Text(verbatim: name) }
        return Text(verbatim: who).fontWeight(.semibold) + Text(verbatim: "  " + name)
    }
}

/// The plan at a glance, for someone who has never seen it.
private struct PlanSummary: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project
    let lanes: [PlanLane]
    @State private var hasSketch = false

    var body: some View {
        let words = PlanNotes.words(project.plan ?? "")
        let needs = store.planNeeds(room, project)
        VStack(alignment: .leading, spacing: 24) {
            Text((project.summary.nonEmpty ?? words.summary ?? "The lead hasn't written down what it's for.").inlineMarkdown)
                .font(.ui(size: 17)).lineSpacing(4).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: 7) {
                PlanHead("Needs you")
                VStack(spacing: 0) {
                    ForEach(needs) { NeedRow(need: $0, room: room).frame(maxWidth: .infinity) }
                    if needs.isEmpty { PlanNote("Nothing right now.").modifier(PlanLine()) }
                }
            }
            VStack(alignment: .leading, spacing: 7) {
                PlanHead("Progress")
                VStack(spacing: 0) {
                    ForEach(lanes) { l in
                        Button { store.pickPlan(.phase(l.id)) } label: {
                            HStack(alignment: .firstTextBaseline, spacing: 12) {
                                if l.number >= 0 { Text("\(l.number + 1)").fontWeight(.bold).foregroundStyle(PhaseInk.page(l.number) ?? Palette.muted).frame(width: 14, alignment: .leading) }
                                Text(l.phase.title).foregroundStyle(Palette.text).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                                Spacer(minLength: 8)
                                PhaseWord(progress: store.progress(of: l.phase, in: project))
                            }
                            .font(.ui(size: 14)).padding(.vertical, 10).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain).modifier(PlanLine())
                    }
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                PlanHead("Approach")
                approach.font(.ui(size: 14)).lineSpacing(3).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
            }
            if let out = project.outOfScope.nonEmpty ?? words.out {
                VStack(alignment: .leading, spacing: 6) {
                    PlanHead("Out of scope")
                    PlanProse(out)
                }
            }
            if hasSketch, let work = room.project {
                VStack(alignment: .leading, spacing: 7) {
                    PlanHead("What it will look like")
                    Demo(work: work).frame(height: 260)
                }
            }
            if let plan = project.plan.nonEmpty {
                DisclosureGroup { PlanProse(plan).padding(.top, 8) } label: {
                    Text("The lead's whole write-up").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
                }
            }
        }
        .padding(.top, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: room.id + (room.project?.status ?? "")) {
            hasSketch = ((try? await store.client.artifactIndex(room.id))?.artifacts ?? []).isEmpty == false
        }
    }

    private var approach: Text {
        switch project.priority {
        case Project.safety: Text("Safety first.").fontWeight(.semibold) + Text(" A phase starts once everything in the one before it is merged or done.")
        case Project.speed: Text("Speed first.").fontWeight(.semibold) + Text(" A phase can start before the one before it is checked. If the check changes something, it's redone.")
        default: Text("Not decided.").fontWeight(.semibold) + Text(" Until you pick safety or speed, phases are built ahead.")
        }
    }
}

/// What changed in the plan, by day, and what was taken off it.
private struct PlanHistory: View {
    @Environment(AppStore.self) private var store
    let project: Project

    private struct Item: Identifiable {
        var id: Int
        var at: Int64
        var change: PlanChange?
    }

    var body: some View {
        let changes = project.changes ?? []
        let approved = project.approved.flatMap { $0 > 1 ? [Item(id: -1, at: $0)] : nil } ?? []
        let items = approved + changes.enumerated().map { Item(id: $0, at: $1.at, change: $1) }
        let days = items.reversed().reduce(into: [(name: String, items: [Item])]()) { out, x in
            let day = PlanDay.name(x.at)
            if out.last?.name == day { out[out.count - 1].items.append(x) } else { out.append((day, [x])) }
        }
        LazyVStack(alignment: .leading, spacing: 22) {
            if items.isEmpty { PlanNote("Changes are listed here once you've approved the plan.") }
            ForEach(days, id: \.items.first!.id) { day in
                VStack(alignment: .leading, spacing: 7) {
                    PlanHead(day.name)
                    VStack(spacing: 0) { ForEach(day.items) { row($0) } }
                }
            }
            if let off = project.retired, !off.isEmpty {
                DisclosureGroup {
                    VStack(spacing: 0) { ForEach(off) { taken($0) } }.padding(.top, 8)
                } label: {
                    Text("Taken off the plan  \(off.count)").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
                }
            }
        }
        .padding(.top, 6)
    }

    private func row(_ x: Item) -> some View {
        let line = x.change.map { PlanNotes.line($0, in: project) }
        let numbers = (project.phases ?? []).indices.filter { line?.phases.contains(project.phases![$0].key) == true }
        return HStack(alignment: .firstTextBaseline, spacing: 14) {
            Text(PlanDay.time(x.at)).font(.ui(size: 13)).monospacedDigit().foregroundStyle(Palette.muted).lineLimit(1).frame(width: 62, alignment: .leading)
            VStack(alignment: .leading, spacing: 4) {
                Text((line?.title ?? "Plan approved").inlineMarkdown).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                if let why = x.change?.why.nonEmpty { Text(PlanWords.capital(why).inlineMarkdown).font(.ui(size: 13.5)).foregroundStyle(Palette.text2) }
            }
            .lineSpacing(2).textSelection(.enabled).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: 7) {
                ForEach(numbers, id: \.self) { n in Text("\(n + 1)").font(.ui(size: 13, weight: .bold)).foregroundStyle(PhaseInk.page(n) ?? Palette.muted) }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(numbers.isEmpty ? "" : "Phases " + numbers.map { "\($0 + 1)" }.joined(separator: ", "))
        }
        .padding(.vertical, 11)
        .modifier(PlanLine())
        .help(x.change?.what ?? "")
    }

    private func taken(_ t: Subtask) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(store.planTitle(t)).font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text)
                let by = t.retiredBy.nonEmpty.map { "Replaced by \($0)" }
                let why = [by, t.retiredWhy.nonEmpty].compactMap { $0 }.joined(separator: ": ")
                if !why.isEmpty { Text(why.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.muted) }
            }
            .fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
            if let pr = store.planPR(t) { PRChip(pr: pr) }
            if let id = t.workId, store.work(id) != nil { PlanLink(title: "Its agent") { store.boardDetail = id } }
            PlanLink(title: "Put back") { store.retire(project.id, t.key, undo: true) }
        }
        .padding(.vertical, 10)
        .modifier(PlanLine())
    }
}
