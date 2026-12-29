import MarkdownUI
import SwiftUI

/// The workshop with all its rooms in view, and one table for you across
/// them.
struct RoomsPage: View {
    @Environment(AppStore.self) private var store
    @State private var width: CGFloat = 1200

    var body: some View {
        let rooms = store.workshopRooms
        let wide = width >= 980
        let layout = wide ? AnyLayout(HStackLayout(alignment: .top, spacing: 20)) : AnyLayout(VStackLayout(alignment: .leading, spacing: 20))
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                BenchCount()
                BenchCueView()
                BuildBar()
                layout {
                    VStack(alignment: .leading, spacing: 16) {
                        ForEach(rooms.filter { $0.project != nil }) { RoomCard(room: $0) }
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 330), spacing: 16, alignment: .top)], alignment: .leading, spacing: 16) {
                            ForEach(rooms.filter { $0.project == nil }) { RoomCard(room: $0) }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                    YourTable()
                        .frame(width: wide ? min(400, width * 0.3) : nil, alignment: .topLeading)
                }
            }
            .padding(20)
            .frame(maxWidth: 1700)
            .frame(maxWidth: .infinity)
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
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

/// A room from outside: a project's PRs in small and who is at work, or a
/// list of loose tasks.
struct RoomCard: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom

    var body: some View {
        let subs = store.workshopProjects.of(room.id)?.subtasks ?? []
        let ids = Set(room.works.map(\.id))
        let working = store.workshopWorking.filter { ids.contains($0.id) }
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Button { store.openRoom(room.id) } label: {
                    Text(room.title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
                }
                .buttonStyle(.plain)
                Spacer(minLength: 8)
                Button("Open room") { store.openRoom(room.id) }.buttonStyle(LasagnaButton(kind: .quiet))
            }
            if room.project != nil {
                if subs.isEmpty {
                    Text("No plan yet. Its agent is working out which PRs it takes, and nothing is built until you agree.")
                        .font(.ui(size: 12.5)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                } else {
                    Sheet {
                        PlanTally(subtasks: subs)
                        PRPlanView(subtasks: subs, compact: true)
                    }
                }
                ForEach(working) { BenchRow(work: $0) }
                if working.isEmpty { Text("Nobody at work").font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
            } else {
                if room.works.isEmpty { Text("Nothing here. Tasks that aren't part of a project are built here.").font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
                ForEach(room.works) { LooseRow(work: $0) }
            }
        }
        .modifier(RoomWalls())
    }
}

/// An agent at work, in one line.
struct BenchRow: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let name = TaskName(work.summary)
        let held = store.workshopProjects.heldUp(by: work.id)
        Button { store.boardDetail = work.id } label: {
            HStack(spacing: 8) {
                Image(systemName: "lamp.desk.fill").font(.ui(size: 12)).foregroundStyle(Shop.lamp)
                if !name.key.isEmpty { Text(name.key).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text2).fixedSize() }
                Text(name.text).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                Spacer(minLength: 8)
                if held > 0 { Text("\(held) wait\(held == 1 ? "s" : "") for this").font(.ui(size: 12)).foregroundStyle(Palette.warning).fixedSize() }
                Text(store.boardStage(work).title).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu { TaskMenu(work: work, ask: { _, _ in }) }
    }
}

/// A loose task in one line, with where it has got to.
struct LooseRow: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let name = TaskName(work.summary)
        let intake = store.intake(of: work.id).flatMap { $0.phase == .accepted ? nil : $0 }
        Button {
            if intake != nil { store.sheet = .intake(work.id) } else { store.boardDetail = work.id }
        } label: {
            HStack(spacing: 8) {
                StatusDot(color: store.needs(work.id) != nil ? NeedsKind.amber : work.isWorking ? Shop.lamp : Palette.faint)
                if !name.key.isEmpty { Text(name.key).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text2).fixedSize() }
                Text(name.text).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(1)
                Spacer(minLength: 8)
                Text(intake.map { $0.phase == .reviewing ? "Being read" : "Sent back" }
                     ?? (store.needs(work.id) != nil ? "Needs you" : store.boardStage(work) == .testing ? "Ready to try" : store.boardStage(work).title))
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// Inside a room: the project's PR plan, its benches and what it has for
/// you.
struct RoomPage: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    @State private var width: CGFloat = 1200

    var body: some View {
        let project = store.workshopProjects.of(room.id)
        let subs = project?.subtasks ?? []
        let ids = Set(room.works.map(\.id))
        // The planner isn't at a bench of its own while others build.
        let working = store.workshopWorking.filter { ids.contains($0.id) }
        let quiet = store.workshopQuiet.filter { ids.contains($0.id) }
        let waiting = room.project == nil ? room.works.filter { store.waitReason($0) != nil && $0.status == Status.queued } : []
        let wide = width >= 980
        let layout = wide ? AnyLayout(HStackLayout(alignment: .top, spacing: 20)) : AnyLayout(VStackLayout(alignment: .leading, spacing: 20))
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text(room.title).font(.ui(size: 19, weight: .semibold)).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 8)
                    if let p = room.project {
                        if case let usd = spent, usd >= 0.01 { Text(CostFormat.usd(usd)).font(.ui(size: 12.5)).monospacedDigit().foregroundStyle(Palette.muted) }
                        Button("Talk to its agent") { store.boardDetail = p.id }.buttonStyle(LasagnaButton())
                    }
                }
                BenchCueView()
                if let p = room.project {
                    if subs.isEmpty {
                        Text("No plan yet. Its agent is working out which PRs it takes. They show here, and nothing is built until you agree.")
                            .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    } else {
                        Sheet {
                            PlanTally(subtasks: subs)
                            PRPlanView(subtasks: subs)
                            PlanLegend(subtasks: subs)
                        }
                    }
                    if store.needs(p.id)?.kind == .plan || subs.contains(where: { $0.isProposed && !$0.isLinked }) { PlanGate(work: p, subtasks: subs) }
                }
                layout {
                    VStack(alignment: .leading, spacing: 16) {
                        AreaSign(title: "At work", count: working.count)
                        if working.isEmpty && quiet.isEmpty {
                            Text("Nobody at work").font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                        }
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 270), spacing: 18, alignment: .top)], alignment: .leading, spacing: 22) {
                            ForEach(working + quiet) { Bench(work: $0) }
                        }
                        if !waiting.isEmpty {
                            AreaSign(title: "Waiting", count: waiting.count)
                            ForEach(waiting) { w in
                                Crate(name: TaskName(w.summary), note: store.waitReason(w).map { WaitText.of($0, w, store) } ?? "") { store.boardDetail = w.id }
                            }
                        }
                    }
                    .modifier(RoomWalls())
                    YourTable(room: room)
                        .frame(width: wide ? min(400, width * 0.32) : nil, alignment: .topLeading)
                }
                BuildBar(to: room.id)
                if let plan = project?.plan, !plan.isEmpty {
                    DisclosureGroup("Notes on the plan") {
                        Markdown(MarkdownCache.content(plan)).markdownTheme(.lasagna).textSelection(.enabled).padding(.top, 8)
                    }
                    .font(.ui(size: 13))
                }
            }
            .padding(20)
            .frame(maxWidth: 1700)
            .frame(maxWidth: .infinity)
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }

    private var spent: Double { room.works.reduce(0) { $0 + (store.cost(of: $1.id)?.usd ?? 0) } }
}

/// The plan's one stop: agree to all of it, just its first PR, or say what
/// to change. Above it, what it will look like and the choices in it.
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

/// A plan waiting on your table: what it is, and into its room.
struct PlanReadyCard: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let subs = store.workshopProjects.of(work.id)?.subtasks ?? []
        let n = subs.filter { $0.isProposed && !$0.isLinked }.count
        VStack(alignment: .leading, spacing: 10) {
            Text(TaskName(work.summary).text).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(2)
            Text("Its plan is ready: \(n) PR\(n == 1 ? "" : "s"), \(store.startsNow(subs).count) can start straight away.")
                .font(.ui(size: 13)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
            Button("Look at the plan") { store.openRoom(work.id) }.buttonStyle(LasagnaButton(kind: .primary))
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(10)))
        .surface(NeedsKind.amber.opacity(0.1), radius: 10, stroke: NeedsKind.amber.opacity(0.5))
    }
}
