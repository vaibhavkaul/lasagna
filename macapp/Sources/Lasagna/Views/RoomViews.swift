import MarkdownUI
import SwiftUI

/// The workshop with all its rooms in view.
struct RoomsPage: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let rooms = store.workshopRooms
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                BenchCount()
                BenchCueView()
                BuildBar()
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 380), spacing: 16, alignment: .top)], alignment: .leading, spacing: 16) {
                    ForEach(rooms) { RoomTile(room: $0) }
                }
            }
            .modifier(PageWidth())
        }
    }
}

/// A workshop page's margins, and as wide as it reads well.
private struct PageWidth: ViewModifier {
    func body(content: Content) -> some View {
        content.padding(20).frame(maxWidth: 1400).frame(maxWidth: .infinity)
    }
}

/// How many agents work and how many more fit. A bench is one agent on one
/// task.
struct BenchCount: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let n = store.workshopWorking.count
        HStack(spacing: 8) {
            Image(systemName: n > 0 ? "lamp.desk.fill" : "lamp.desk").foregroundStyle(n > 0 ? Shop.lamp : Palette.faint)
            Text(n == 0 ? "No agents working" : n == 1 ? "1 agent working" : "\(n) agents working")
                .font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
            if let room = store.agentRoom {
                Button(room == 0 ? "No room for more" : "Room for \(room) more") { store.workshopTab = .capacity }
                    .buttonStyle(.plain).font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .help("How many more agents fit on this Mac. Open Capacity.")
            }
            Spacer(minLength: 0)
        }
    }
}

/// Shows only when more benches would make the work go faster: a dashed
/// bench for each one missing, and the way to get it.
struct BenchCueView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        switch store.benchCue {
        case nil: EmptyView()
        case .full(let waiting, let room)?:
            row(missing: waiting - room,
                title: "Time to add benches",
                text: "\(waiting) task\(waiting == 1 ? " is" : "s are") about to start and this Mac has \(room == 0 ? "no room" : "room for \(room)"). A build box takes the heavy builds off it.") {
                Button("Add a machine") { store.showMachines() }.buttonStyle(LasagnaButton(kind: .primary))
                Button("See what's using it") { store.workshopTab = .capacity }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        case .budget(let tasks)?:
            row(missing: tasks,
                title: "Today's cloud boxes are used up",
                text: "\(tasks) task\(tasks == 1 ? " builds" : "s build") on this Mac instead, which is slower"
                    + (store.boxBudget.map { ". \(CostFormat.usd($0.spent)) of \(CostFormat.usd($0.perDay)) spent today." } ?? ".")) {
                if let b = store.boxBudget, b.perDay > 0 {
                    Button("Raise to \(CostFormat.usd(b.perDay * 2)) a day") { store.raiseBoxBudget(to: b.perDay * 2) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .help("Every day from now on, until you change it")
                }
            }
        }
    }

    private func row<B: View>(missing: Int, title: String, text: String, @ViewBuilder _ buttons: () -> B) -> some View {
        HStack(spacing: 16) {
            HStack(spacing: 8) {
                ForEach(0..<min(max(missing, 1), 4), id: \.self) { _ in
                    VStack(spacing: 0) {
                        Image(systemName: "plus").font(.ui(size: 13, weight: .semibold)).foregroundStyle(NeedsKind.amber)
                            .frame(width: 54, height: 30)
                            .overlay(RoundedRectangle(cornerRadius: Theme.r(4)).strokeBorder(NeedsKind.amber, style: StrokeStyle(lineWidth: 1.5, dash: [4, 3])))
                        BenchTop().frame(width: 64)
                    }
                }
            }
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Text(text).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            buttons()
        }
        .padding(14)
        .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
    }
}

/// A room's floor and walls.
private struct RoomWalls: ViewModifier {
    func body(content: Content) -> some View {
        content
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .background { Shop.floor; GridLines(step: 32, color: Shop.floorLine) }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(6)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(6)).strokeBorder(Shop.wall, lineWidth: 3))
    }
}

private extension String {
    /// An agent's sentence with its `code` drawn as such, and no links: it
    /// sits on things you press.
    var inlineMarkdown: AttributedString {
        var s = (try? AttributedString(markdown: self, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(self)
        s.link = nil
        return s
    }
}

/// A room from outside: how it's doing, its PRs from far away and what it
/// wants from you. All of it opens the room, never an agent.
struct RoomTile: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    @State private var hover = false

    var body: some View {
        let subs = store.workshopProjects.of(room.id)?.subtasks ?? []
        let pulse = store.pulse(room)
        let lines = pulse.lines
        Button { store.openRoom(room.id) } label: {
            VStack(alignment: .leading, spacing: 10) {
                Text(room.title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                    .lineLimit(2).multilineTextAlignment(.leading).frame(height: 40, alignment: .topLeading)
                HStack(spacing: 7) {
                    Circle().fill(color(pulse)).frame(width: 9, height: 9)
                    Text(lines[0]).font(.ui(size: 14, weight: .semibold)).foregroundStyle(color(pulse)).fixedSize()
                    Text(lines.dropFirst().joined(separator: ", ")).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).lineLimit(1)
                }
                Group {
                    if !subs.isEmpty {
                        PRPlanMap(subtasks: subs).padding(12)
                            .background { Shop.paper; GridLines(step: 16, color: Shop.paperLine) }
                            .clipShape(RoundedRectangle(cornerRadius: Theme.r(3)))
                    } else if room.project != nil {
                        note("No plan yet. Its agent is working out which PRs it takes.")
                    } else {
                        loose
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading).frame(height: 172, alignment: .top)
                VStack(alignment: .leading, spacing: 4) {
                    if !subs.isEmpty {
                        Text(PlanTally.words(subs.map { store.progress($0, in: subs) })).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                    if let why = pulse.reason { Text(why.inlineMarkdown).font(.ui(size: 12.5)).foregroundStyle(Palette.text).lineLimit(2).multilineTextAlignment(.leading) }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading).frame(height: 54, alignment: .top)
            }
            .padding(14)
            .background { Shop.floor; GridLines(step: 32, color: Shop.floorLine); if hover { Color.white.opacity(0.03) } }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(6)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(6)).strokeBorder(pulse.wantsYou ? NeedsKind.amber : hover ? Palette.muted : Shop.wall, lineWidth: 2))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .accessibilityLabel(([room.title] + lines + [pulse.reason].compactMap { $0 }).joined(separator: ". "))
        .accessibilityHint("Opens the room")
    }

    private var loose: some View {
        let works = room.works.filter { store.needs($0.id) != nil } + room.works.filter { store.needs($0.id) == nil }
        return VStack(alignment: .leading, spacing: 9) {
            if works.isEmpty { note("Nothing here. Tasks that aren't part of a project are built here.") }
            ForEach(works.prefix(5)) { w in
                HStack(spacing: 8) {
                    StatusDot(color: store.needs(w.id) != nil ? NeedsKind.amber : w.isWorking ? Palette.primary : Palette.faint)
                    Text(TaskName(w.summary).text).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(1)
                }
            }
            if works.count > 5 { note("\(works.count - 5) more") }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.ui(size: 12.5)).foregroundStyle(Palette.muted).multilineTextAlignment(.leading)
    }

    private func color(_ p: RoomPulse) -> Color {
        if p.wantsYou { return NeedsKind.amber }
        if p.stopped > 0 || p.stuck > 0 { return Palette.danger }
        if p.working > 0 { return Palette.primary }
        return p.toCheck > 0 || p.finished ? Palette.success : Palette.muted
    }
}

/// Inside a room. A project's has the work going on, the running app to
/// try, and the plan, with the chat with its lead agent a click away; a room
/// of loose tasks is just its benches.
struct RoomPage: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    @AppStorage("roomChat") private var chat = false
    @State private var width: CGFloat = 1200

    var body: some View {
        let project = store.workshopProjects.of(room.id)
        let side = chat && room.project != nil
        let wide = width >= 860
        VStack(spacing: 0) {
            header(project)
            HStack(spacing: 0) {
                if wide || !side, store.roomTab == .status, let project, project.subtasks?.isEmpty == false {
                    // The sheet takes the space that's left and scrolls itself.
                    VStack(alignment: .leading, spacing: 16) { RoomStatus(room: room, project: project) }
                        .padding(20).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                } else if wide || !side {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 16) {
                            if let p = room.project, let project {
                                switch store.roomTab {
                                case .status: RoomStatus(room: room, project: project)
                                case .verify: VerifyView(work: p, project: project) { chat = true }
                                case .plan: RoomPlan(work: p, project: project)
                                }
                            } else {
                                BenchCueView()
                                Benches(room: room)
                                BuildBar(to: room.id)
                            }
                        }
                        .modifier(PageWidth())
                    }
                }
                if side, let p = room.project {
                    if wide { Rectangle().fill(Palette.border).frame(width: 1) }
                    AgentChat(work: p, margin: 14)
                        .id(p.id)
                        .task(id: p.id) { await store.opened(p.id) }
                        .frame(maxWidth: wide ? min(460, max(340, width * 0.36)) : .infinity, maxHeight: .infinity)
                }
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }

    private func header(_ project: Project?) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(room.title).font(.ui(size: 19, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1).accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                if let p = room.project {
                    if case let usd = spent, usd >= 0.01 { Text(CostFormat.usd(usd)).font(.ui(size: 12.5)).monospacedDigit().foregroundStyle(Palette.muted) }
                    RunsOnMenu(project: p, subtasks: project?.subtasks ?? [], machine: project?.machine)
                    if p.isWorking { Label("Lead agent working", systemImage: "lamp.desk.fill").font(.ui(size: 12.5)).foregroundStyle(Shop.lamp) }
                    Button(chat ? "Hide chat" : "Chat with the lead") { chat.toggle() }.buttonStyle(LasagnaButton())
                        .help("The lead agent runs this project and can pass things on to the others")
                }
            }
            if let project { HStack(spacing: 4) { ForEach(RoomTab.allCases) { tab($0, project) } } }
        }
        .padding(.horizontal, 20).padding(.top, 14).padding(.bottom, project == nil ? 14 : 8)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    private func tab(_ t: RoomTab, _ project: Project) -> some View {
        let on = store.roomTab == t
        let left = (project.trial?.checks?.count ?? 0) - (project.trial?.worked ?? 0)
        let note = switch t {
        case .status: room.works.filter { store.needs($0.id) != nil && !($0.id == room.id && store.planWaits(room.id)) }.count
        case .verify: left
        case .plan: store.planWaits(room.id) ? 1 : 0
        }
        return Button { store.roomTab = t } label: {
            HStack(spacing: 6) {
                Text(t.rawValue.capitalized)
                if note > 0 { Text("\(note)").foregroundStyle(NeedsKind.amber).monospacedDigit() }
            }
            .font(.ui(size: 14, weight: on ? .semibold : .regular))
            .foregroundStyle(on ? Palette.text : Palette.muted)
            .padding(.horizontal, 12).padding(.vertical, 6)
            .background(on ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
        .accessibilityHint(note == 0 ? "" : t == .status ? "\(note) need you" : t == .verify ? "\(note) left to check" : "Waits for your answer")
    }

    private var spent: Double { room.works.reduce(0) { $0 + (store.cost(of: $1.id)?.usd ?? 0) } }
}

/// What's going on: the PRs on their sheet, each with its agent at work.
struct RoomStatus: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project
    @AppStorage("roomChat") private var chat = false

    var body: some View {
        let subs = project.subtasks ?? []
        MovingLine(subtasks: subs, machine: project.machine)
        if store.planWaits(room.id) {
            HStack(spacing: 12) {
                Text("Its plan waits for your answer").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Spacer(minLength: 8)
                Button("Look at the plan") { store.roomTab = .plan }.buttonStyle(LasagnaButton(kind: .primary))
            }
            .padding(14)
            .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
        }
        // The lead has no box on the sheet; its question is answered in its chat.
        if let lead = room.project, store.stopped(lead) != nil, !store.planWaits(room.id) {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 3) {
                    Text("The lead agent needs you").font(.ui(size: 14, weight: .semibold)).foregroundStyle(NeedsKind.amber)
                    if let why = store.stages.of(lead.id)?.reason {
                        Text(why.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 8)
                if !chat { Button("Answer") { chat = true }.buttonStyle(LasagnaButton(kind: .primary)) }
            }
            .padding(14)
            .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
        }
        if subs.isEmpty {
            Text("No plan yet. Its agent is working out which PRs it takes. They show here, and nothing is built until you agree.")
                .font(.ui(size: 13)).foregroundStyle(Palette.muted)
        } else {
            Sheet {
                PlanTally(subtasks: subs)
                // The box may be further down or across than you can see.
                ForEach(subs.filter { store.progress($0, in: subs).needsYou }) { t in
                    if let id = t.workId {
                        Button { store.boardDetail = id } label: {
                            HStack(spacing: 7) {
                                Circle().fill(Shop.lamp).frame(width: 7, height: 7)
                                Text("Needs you: \(store.planTitle(t))").lineLimit(1)
                                Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold))
                            }
                            .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Shop.lamp)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
                PRPlanView(subtasks: subs)
                    .padding(.horizontal, -16)
                    .frame(minHeight: 320)
                PlanLegend(subtasks: subs)
            }
        }
    }
}

/// A room of loose tasks: who is at work, the ones that need you first, then
/// what's finished or waits.
struct Benches: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom

    var body: some View {
        let ids = Set(room.works.map(\.id))
        let blocked = room.works.filter { store.needs($0.id) != nil }
        let at = blocked + (store.workshopWorking + store.workshopQuiet).filter { ids.contains($0.id) }
        let back = room.works.filter { w in store.intake(of: w.id).map { $0.phase != .accepted } ?? false }
        let finished = room.works.filter { store.needs($0.id) == nil && store.boardStage($0) == .testing }
        let waiting = room.works.filter { store.waitReason($0) != nil && $0.status == Status.queued }
        VStack(alignment: .leading, spacing: 16) {
            AreaSign(title: "At work", count: at.count)
            if at.isEmpty { Text("Nobody at work").font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 270), spacing: 18, alignment: .top)], alignment: .leading, spacing: 22) {
                ForEach(at) { Bench(work: $0) }
            }
            shelf("Ready to try", finished) { _ in "Finished" } open: { store.boardDetail = $0.id }
            shelf("At intake", back) { store.intake(of: $0.id)?.phase == .reviewing ? "Being read" : "Sent back: fill in what's missing" } open: { store.sheet = .intake($0.id) }
            shelf("Waiting", waiting) { w in store.waitReason(w).map { WaitText.of($0, w, store) } ?? "" } open: { store.boardDetail = $0.id }
        }
        .modifier(RoomWalls())
    }

    @ViewBuilder private func shelf(_ title: String, _ works: [Work], note: @escaping (Work) -> String, open: @escaping (Work) -> Void) -> some View {
        if !works.isEmpty {
            AreaSign(title: title, count: works.count)
            ForEach(works) { w in Crate(name: TaskName(w.summary), note: note(w)) { open(w) } }
        }
    }
}

/// The plan: its one stop for you, the PRs in order, the choices in it and
/// what it's for.
struct RoomPlan: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let project: Project

    var body: some View {
        let subs = project.subtasks ?? []
        let choices = store.stages.of(work.id)?.decisions ?? []
        let gate = store.planWaits(work.id)
        if gate { PlanGate(work: work, subtasks: subs) }
        if let plan = project.plan, !plan.isEmpty {
            Markdown(MarkdownCache.content(plan)).markdownTheme(.lasagna).textSelection(.enabled).frame(maxWidth: 780, alignment: .leading)
        } else if subs.isEmpty {
            Text("No plan yet. Its agent is working it out.").font(.ui(size: 13)).foregroundStyle(Palette.muted)
        }
        if !gate, !choices.isEmpty {
            AreaSign(title: "Choices it made", count: choices.count)
            VStack(alignment: .leading, spacing: 12) {
                ForEach(Array(choices.enumerated()), id: \.offset) { _, d in
                    VStack(alignment: .leading, spacing: 3) {
                        Text(d.decision).font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text)
                        if let why = d.why, !why.isEmpty { Text(why).font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: 780, alignment: .leading)
        }
        if !subs.isEmpty {
            AreaSign(title: "PRs", count: subs.count)
            PlanList(subtasks: subs)
        }
        if let off = project.retired, !off.isEmpty {
            AreaSign(title: "Taken off the plan", count: off.count)
            VStack(spacing: 0) {
                ForEach(Array(off.enumerated()), id: \.element.id) { i, t in
                    if i > 0 { Divider() }
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(store.planTitle(t)).font(.ui(size: 13.5)).foregroundStyle(Palette.text2).lineLimit(1)
                            let by = (t.retiredBy ?? "").isEmpty ? nil : "Replaced by \(t.retiredBy!)"
                            let why = [by, t.retiredWhy].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ": ")
                            if !why.isEmpty { Text(why).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1) }
                        }
                        Spacer(minLength: 8)
                        if let pr = store.planPR(t) { PRChip(pr: pr) }
                        if let id = t.workId, store.work(id) != nil { Button("Open its agent") { store.boardDetail = id }.buttonStyle(LasagnaButton(kind: .quiet)) }
                        Button("Put back") { store.retire(work.id, t.key, undo: true) }.buttonStyle(LasagnaButton(kind: .quiet))
                    }
                    .padding(.horizontal, 14).padding(.vertical, 9)
                }
            }
            .surface(Palette.card, radius: 10)
        }
    }
}

/// Which machine a project's PRs are built on, and moving them all to
/// another. The plan and its chat stay on this Mac.
struct RunsOnMenu: View {
    @Environment(AppStore.self) private var store
    let project: Work
    let subtasks: [Subtask]
    let machine: String?

    var body: some View {
        if !store.nodes.isEmpty || machine != nil {
            Menu {
                Section("Build this project's PRs on") {
                    item("This Mac", on: machine == nil) { store.runProject(project.id, on: "") }
                    ForEach(store.nodes.sorted { $0.name < $1.name }) { n in
                        if n.name == machine || (n.connected && n.has("workshop")) {
                            item(n.name, on: n.name == machine) { store.runProject(project.id, on: n.name) }
                        } else if !n.connected {
                            Button("\(n.name) (offline)") {}.disabled(true)
                        } else {
                            Button("\(n.name) (needs Lasagna 1.0)") {}.disabled(true)
                        }
                    }
                }
            } label: {
                Label("Runs on \(machine ?? "this Mac")", systemImage: "desktopcomputer").font(.ui(size: 13))
            }
            .menuStyle(.button).buttonStyle(LasagnaButton(kind: .quiet)).fixedSize()
            .help("New PRs start there. Ones being built move there when their agent stops. Finished ones, the plan and this chat stay put.")
        }
    }

    private func item(_ title: String, on: Bool, action: @escaping () -> Void) -> some View {
        Toggle(title, isOn: Binding(get: { on }, set: { _ in if !on { action() } }))
    }
}

/// While a project's PRs are on their way to another machine: how many are
/// left, and what holds each one up.
struct MovingLine: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]
    let machine: String?

    var body: some View {
        let left = subtasks.filter { $0.moveTo?.isEmpty == false }
        let stuck = subtasks.filter { ($0.moveTo ?? "").isEmpty && $0.note?.hasPrefix("Waits for \(machine ?? "-"):") == true }
        let offline = machine.flatMap { m in store.nodes.first { $0.name == m } }.map { !$0.connected } ?? false
        if offline || !left.isEmpty || !stuck.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                if offline, let machine {
                    Text("\(machine) is offline. Its PRs carry on when it's back.").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.warning)
                }
                ForEach(left + stuck) { t in
                    HStack(spacing: 8) {
                        Text(t.key).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text2)
                        Text(t.note ?? "").font(.ui(size: 12.5)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 10)
        }
    }
}

/// The plan's one stop: agree to all of it, just its first PR, or say what
/// to change. Under it, what it will look like and the choices in it.
struct PlanGate: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let subtasks: [Subtask]
    @State private var changing = false
    @State private var choice: Int?
    @State private var busy = false
    @State private var error: String?
    @State private var hasSketch = false

    var body: some View {
        let proposed = subtasks.filter { $0.isProposed && !$0.isLinked }
        let now = store.startsNow(subtasks)
        let choices = store.stages.of(work.id)?.decisions ?? []
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .center, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(proposed.count == 1 ? "1 PR proposed" : "\(proposed.count) PRs proposed")
                        .font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    Text(startLine(now, proposed)).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if !changing {
                    Button("Change something…") { changing = true }.buttonStyle(LasagnaButton(kind: .quiet))
                    if proposed.count > 1, let first = now.first {
                        Button("Only \(first.key), then show me") { agree([first.key]) }.buttonStyle(LasagnaButton()).disabled(busy)
                    }
                    Button(busy ? "Starting…" : "Agree and start") { agree([]) }.buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(busy || proposed.isEmpty)
                }
            }
            if changing { SendBackField(work: work, opening: "Change the plan: ", stage: .planning) { changing = false } }
            if let error { ErrorText(error) }
            if hasSketch || !choices.isEmpty {
                HStack(alignment: .top, spacing: 20) {
                    if hasSketch { Demo(work: work).frame(maxWidth: 520).frame(height: 300) }
                    if !choices.isEmpty {
                        VStack(alignment: .leading, spacing: 12) {
                            Text("Choices it made").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                            ForEach(Array(choices.enumerated()), id: \.offset) { i, d in
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(d.decision).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                                    if let why = d.why, !why.isEmpty { Text(why).font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
                                    if choice == i {
                                        SendBackField(work: work, opening: "Change this choice in the plan: \(d.decision). Instead: ", stage: .planning) { choice = nil }
                                    } else {
                                        Button("Change") { choice = i }.buttonStyle(.plain).font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.accent)
                                    }
                                }
                                .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
        .padding(16)
        .surface(NeedsKind.amber.opacity(0.08), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
        .task(id: work.id + work.status) {
            hasSketch = ((try? await store.client.artifactIndex(work.id))?.artifacts ?? []).isEmpty == false
        }
    }

    private func startLine(_ now: [Subtask], _ proposed: [Subtask]) -> String {
        if proposed.isEmpty { return "Its agent hasn't listed the PRs yet. Ask it to, or say what to change." }
        let rest = proposed.count - now.count
        let first = now.isEmpty ? "None can start yet" : now.map(\.key).joined(separator: ", ") + (now.count == 1 ? " starts" : " start") + " straight away"
        return first + (rest > 0 ? ". The other \(rest) start on their own as PRs open." : ".")
    }

    private func agree(_ keys: [String]) {
        (busy, error) = (true, nil)
        Task {
            do { try await store.agree(work.id, to: keys) } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}
