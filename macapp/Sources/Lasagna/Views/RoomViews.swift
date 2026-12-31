import MarkdownUI
import SwiftUI

/// The workshop with all its rooms in view.
struct RoomsPage: View {
    @Environment(AppStore.self) private var store
    @State private var width: CGFloat = 1200

    var body: some View {
        let rooms = store.workshopRooms
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                BenchCueView()
                // Two or three in a row, and never a gap where a room could be bigger.
                let across = max(1, min(rooms.count, width < 860 ? 1 : width < 1500 ? 2 : 3))
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 16, alignment: .top), count: across), alignment: .leading, spacing: 16) {
                    ForEach(rooms) { RoomTile(room: $0) }
                }
            }
            .modifier(PageWidth(most: 1900))
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }
}

/// A workshop page's margins, and as wide as it reads well.
private struct PageWidth: ViewModifier {
    var most: CGFloat = 1400

    func body(content: Content) -> some View {
        content.padding(20).frame(maxWidth: most).frame(maxWidth: .infinity)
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
                text: (store.everyTaskOnBox ? "\(tasks) task\(tasks == 1 ? " waits" : "s wait") for one to build on"
                        : "\(tasks) task\(tasks == 1 ? " builds" : "s build") on this Mac instead, which is slower")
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

extension String {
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
        let project = store.workshopProjects.of(room.id)
        let subs = project?.subtasks ?? []
        let pulse = store.pulse(room)
        let lines = pulse.lines
        let calls = pulse.wantsYou
        Button { store.openRoom(room.id) } label: {
            VStack(alignment: .leading, spacing: 10) {
                Text(room.title).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                HStack(spacing: 7) {
                    Circle().fill(color(pulse)).frame(width: 9, height: 9)
                    Text(lines[0]).font(.ui(size: 15, weight: .semibold)).foregroundStyle(color(pulse)).fixedSize()
                    Text(lines.dropFirst().joined(separator: ", ")).font(.ui(size: 13.5)).foregroundStyle(Palette.text2).lineLimit(1)
                }
                Group {
                    if !subs.isEmpty {
                        PRPlanMap(project: project!).padding(12)
                            .background { Shop.paper; GridLines(step: 16, color: Shop.paperLine) }
                            .clipShape(RoundedRectangle(cornerRadius: Theme.r(3)))
                    } else if room.project != nil {
                        note("No plan yet. Its lead is working it out with you.")
                    } else {
                        loose
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading).frame(height: 300, alignment: .top)
                VStack(alignment: .leading, spacing: 4) {
                    if !subs.isEmpty {
                        Text([project.flatMap(store.phaseNow), PlanTally.words(subs.map { store.progress($0, in: subs) })].compactMap { $0 }.joined(separator: ": ")).font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                    }
                    if let why = pulse.reason { Text(why.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(2).multilineTextAlignment(.leading) }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading).frame(height: 58, alignment: .top)
            }
            .padding(16)
            .background { Shop.floor; GridLines(step: 32, color: Shop.floorLine); if hover { Color.white.opacity(0.03) } }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(6)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(6)).strokeBorder(calls ? color(pulse).opacity(0.45) : hover ? Palette.muted : Shop.wall, lineWidth: 2))
            .overlay { if calls { BlinkRing(color: color(pulse), radius: Theme.r(6)) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { if let p = room.project, !p.isOffline { Button("Rename…") { store.sheet = .renameProject(p.id) } } }
        .accessibilityLabel(([room.title] + lines + [pulse.reason].compactMap { $0 }).joined(separator: ". "))
        .accessibilityHint("Opens the room")
    }

    private var loose: some View {
        let works = room.works.filter { store.needs($0.id) != nil } + room.works.filter { store.needs($0.id) == nil }
        return VStack(alignment: .leading, spacing: 9) {
            if works.isEmpty { note("Nothing here. Tasks that aren't part of a project are built here.") }
            ForEach(works.prefix(9)) { w in
                HStack(spacing: 8) {
                    StatusDot(color: store.needs(w.id) != nil ? NeedsKind.amber : w.isWorking ? Palette.accent : Palette.faint)
                    Text.agent(w.agentName, TaskName(w.summary).text).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(1)
                }
            }
            if works.count > 9 { note("\(works.count - 9) more") }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.ui(size: 12.5)).foregroundStyle(Palette.muted).multilineTextAlignment(.leading)
    }

    private func color(_ p: RoomPulse) -> Color {
        if p.wantsYou { return NeedsKind.amber }
        if p.stopped > 0 || p.stuck > 0 { return Palette.danger }
        if p.working > 0 { return Palette.accent }
        return p.toCheck > 0 || p.finished ? Palette.success : Palette.muted
    }
}

/// Inside a room. A project's has its plan with the work going on in it, and
/// the running app to try, with the chat with its lead agent a click away; a
/// room of loose tasks is just its benches.
struct RoomPage: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    @AppStorage("roomChat") private var leadChat = false
    /// Verifying is talking to the verifier, so its chat starts open.
    @AppStorage("verifierChat") private var verifierChat = true
    @AppStorage("planShow") private var planShow = PlanShow.both
    @State private var width: CGFloat = 1200

    var body: some View {
        let _ = RenderCount.hit("RoomPage")
        let project = store.workshopProjects.of(room.id)
        let agent = store.roomAgent(room)
        let chat = (agent?.id == room.project?.id ? leadChat : verifierChat) && !store.planOver && room.project != nil
        let files = !store.planOver && agent != nil && store.main.artifactWorkID == agent?.id
        let wide = width >= PlanShow.room
        let show = store.roomTab == .plan && project?.subtasks?.isEmpty == false && !files ? planShow.fits(width, chat: chat) : nil
        let pick = show == .diagram && !chat ? store.planPick : nil
        // A narrow room shows the file alone. The chat has its place on the
        // plan when that's beside its diagram.
        let side = (chat || pick != nil) && show != .both && (wide || !files)
        let terminal = pick == nil && agent.map { store.main.showsWorkshopTerminal(for: $0) } == true
        HStack(spacing: 0) {
            if files, let p = agent {
                ArtifactPanel(work: p)
            } else if let show, let project, let p = room.project {
                if wide || !side { PlanPage(room: room, work: p, project: project, show: show, width: width, chat: chat ? agent : nil) }
            } else if wide || !side {
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        if room.project != nil, let project {
                            switch store.roomTab {
                            case .plan:
                                Text("No plan yet. Talk it through with the project's lead. The plan is drawn here, and nothing is built until you approve it.")
                                    .font(.ui(size: 13.5)).foregroundStyle(Palette.muted)
                            case .verify: VerifyView(project: project) { verifierChat = true }
                            }
                        } else {
                            BenchCueView()
                            Benches(room: room)
                        }
                    }
                    .modifier(PageWidth())
                }
            }
            if side, let p = room.project {
                if wide { Rectangle().fill(Palette.border).frame(width: 1) }
                Group {
                    if let pick, let project {
                        PlanPanel(pick: pick, work: p, project: project)
                    } else if let agent {
                        WorkshopAgent(work: agent, margin: 14).id(agent.id).task(id: agent.id) { await store.opened(agent.id) }
                    }
                }
                .frame(maxWidth: !wide ? .infinity : terminal ? min(820, width * 0.5).rounded() : min(460, max(340, width * 0.36)).rounded(), maxHeight: .infinity)
            }
        }
        // The space the page is given, whatever is in it: the panel is sized
        // from this, so measuring the content would never settle.
        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
        .onGeometryChange(for: CGFloat.self) { $0.size.width.rounded() } action: { width = $0 }
        // What was open in the details mustn't come up over the diagram.
        .onChange(of: show) { old, new in if new == .diagram, old == .both || old == .details { store.closePlanPick() } }
    }
}

/// The plan's drawing, with how far it is and who needs you.
struct ProjectSheet: View {
    @Environment(AppStore.self) private var store
    let project: Project
    var reading = false

    var body: some View {
        let subs = project.subtasks ?? []
        Sheet {
            PlanTally(subtasks: subs)
            // The box may be further down or across than you can see.
            ForEach(subs.filter { store.progress($0, in: subs).needsYou }) { t in
                if let id = t.workId {
                    Button { store.boardDetail = id } label: {
                        HStack(spacing: 7) {
                            Circle().fill(NeedsKind.amber).frame(width: 7, height: 7)
                            Text("Needs you: \(Work.line(store.planAgent(t)?.agentName, store.planTitle(t)))").lineLimit(1)
                            Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold))
                        }
                        .font(.ui(size: 13, weight: .semibold)).foregroundStyle(NeedsKind.amber)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
            if (project.phases?.count ?? 0) > 1 { PhaseFilter(project: project) }
            PRPlanView(project: project, reading: reading, only: store.planPhase)
                .id(store.planPhase)
                .padding(.horizontal, -16)
                .frame(minHeight: 160)
            PlanLegend(subtasks: subs)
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

/// Which machine a project's PRs are built on, and moving them all to
/// another. The plan and its chat stay on this Mac.
struct RunsOnMenu: View {
    @Environment(AppStore.self) private var store
    let project: Work
    let subtasks: [Subtask]
    let machine: String?
    /// Off where there's only room for its icon.
    var named = true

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
                HStack(spacing: 6) {
                    Image(systemName: "display")
                    if named { Text(machine ?? "This Mac") }
                    Image(systemName: "chevron.down").font(.ui(size: 9, weight: .semibold))
                }
                .font(.ui(size: 13))
            }
            .menuStyle(.button).buttonStyle(LasagnaButton(kind: .quiet)).menuIndicator(.hidden).fixedSize()
            .accessibilityLabel("Runs on \(machine ?? "this Mac")")
            .help("Runs on \(machine ?? "this Mac"). New PRs start there. Ones being built move there when their agent stops. Finished ones, the plan and this chat stay put.")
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
