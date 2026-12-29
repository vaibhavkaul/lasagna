import SwiftUI

/// Software workshop: every open task as a card in its stage's column,
/// and Needs you pulled out of the line on the right.
struct BoardPage: View {
    @Environment(AppStore.self) private var store
    /// The task and kind being stopped for you, while its reason is typed.
    @State private var asking: Asking?

    struct Asking: Identifiable {
        var id: String { work + kind.rawValue }
        var work: String
        var kind: NeedsKind
    }

    var body: some View {
        let columns = store.boardColumns()
        let waiting = store.needsYou()
        VStack(spacing: 0) {
            BoardTopBar(open: store.workshopWorks.count, waiting: store.needsYouCount)
            switch store.workshopTab {
            case .setup: SetupPage()
            case .cost: CostPage()
            case .projects: ProjectsPage()
            case .capacity: CapacityPage()
            default: board(columns: columns, waiting: waiting)
            }
        }
        .background(Palette.canvas)
        .task {
            // Costs grow as agents work; reading them again only reads
            // what the transcripts gained.
            while !Task.isCancelled {
                await store.loadCosts()
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .sheet(item: $asking) { a in
            NeedsReasonSheet(asking: a)
        }
    }

    private func board(columns: [BoardStage: [Work]], waiting: [(kind: NeedsKind, works: [Work])]) -> some View {
            HStack(alignment: .top, spacing: 10) {
                GeometryReader { geo in
                    // Columns share the width; below 170 each the board
                    // scrolls sideways instead of squeezing them.
                    let n = CGFloat(BoardStage.allCases.count)
                    let width = max(170, (geo.size.width - 10 * (n - 1)) / n)
                    ScrollView(.horizontal) {
                        HStack(alignment: .top, spacing: 10) {
                            ForEach(BoardStage.allCases) { stage in
                                BoardColumn(stage: stage, works: columns[stage] ?? [], ask: ask)
                                    .frame(width: width)
                            }
                        }
                        .frame(height: geo.size.height)
                    }
                    .scrollIndicators(.automatic)
                }
                Rectangle()
                    .fill(Palette.border)
                    .frame(width: 1)
                    .padding(.horizontal, 4)
                VStack(spacing: 10) {
                    let intake = store.atIntake()
                    if !intake.isEmpty { IntakeRail(items: intake) }
                    NeedsRail(groups: waiting)
                }
                .frame(width: 270)
            }
            .padding(14)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .overlay {
                if let id = store.boardDetail, let w = store.work(id) {
                    TaskDetailPanel(work: w, ask: ask)
                        .transition(.opacity)
                }
            }
            .animation(.easeOut(duration: 0.15), value: store.boardDetail)
    }

    private func ask(_ work: String, _ kind: NeedsKind) {
        asking = Asking(work: work, kind: kind)
    }
}

/// The board's top bar: the mode, what's open, Needs you, and Add work.
struct BoardTopBar: View {
    @Environment(AppStore.self) private var store
    let open: Int
    let waiting: Int

    var body: some View {
        HStack(spacing: 14) {
            Button { store.closePage() } label: {
                Label(store.previousPage == .work ? "Back to tasks" : "Back to \(store.previousPage.title)",
                      systemImage: "chevron.left")
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text)
                    .frame(height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .keyboardShortcut(store.boardDetail == nil && store.sheet == nil ? .cancelAction : nil)
            .help("Return to your tasks (Esc)")
            Palette.border.frame(width: 1, height: 18)
            Text("Software workshop")
                .font(.ui(size: 14, weight: .bold))
                .foregroundStyle(AreaColor.color("#f0883e"))
            HStack(spacing: 2) {
                ForEach(WorkshopTab.allCases) { t in tab(t) }
            }
            Spacer(minLength: 8)
            let working = store.workshopWorks.filter(\.isWorking).count
            Text("\(open) open · \(working) working")
                .lineLimit(1)
                .layoutPriority(-1)
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
            if waiting > 0 {
                HStack(spacing: 6) {
                    StatusDot(color: NeedsKind.amber, size: 7)
                    Text("Needs you \(waiting)").font(.ui(size: 12, weight: .semibold))
                }
                .foregroundStyle(NeedsKind.amber)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(NeedsKind.amber.opacity(0.14), in: RoundedRectangle(cornerRadius: 7))
            }
            Button("+ New task") { store.sheet = .newWork }
                .buttonStyle(LasagnaButton(kind: .primary))
        }
        .padding(.leading, 84)
        .padding(.trailing, 16)
        .frame(height: Theme.topBar)
        .background(Palette.sidebar)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.border).frame(height: 1) }
    }

    private func tab(_ t: WorkshopTab) -> some View {
        let active = store.workshopTab == t
        let ready = WorkshopTab.built.contains(t)
        return Button { store.workshopTab = t } label: {
            HStack(spacing: 5) {
                Text(t.title)
                if t == .setup, store.setupWaiting > 0 {
                    Text("\(store.setupWaiting)")
                        .font(.ui(size: 10.5, weight: .bold))
                        .foregroundStyle(Color.black.opacity(0.85))
                        .padding(.horizontal, 5)
                        .background(NeedsKind.amber, in: Capsule())
                }
            }
            .lineLimit(1).fixedSize()
            .font(.ui(size: 12.5, weight: active ? .semibold : .regular))
            .foregroundStyle(active ? Palette.text : (ready ? Palette.muted : Palette.faint))
            .padding(.horizontal, 10).padding(.vertical, 5)
            .background(active ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: 6))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!ready)
        .help(ready ? "" : "Coming in 1.0")
    }
}

/// One stage's column. Dropping a card here moves the task.
struct BoardColumn: View {
    @Environment(AppStore.self) private var store
    let stage: BoardStage
    let works: [Work]
    let ask: (String, NeedsKind) -> Void
    @State private var targeted = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 7) {
                StatusDot(color: stage.color, size: 8)
                Text(stage.title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Text("\(works.count)").font(.ui(size: 12)).foregroundStyle(Palette.faint)
                Spacer(minLength: 0)
            }
            if let note = stage.note {
                Text(note).font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
            ScrollView {
                LazyVStack(spacing: 8) {
                    if stage == .queued {
                        // Queued splits in two: tasks only a free slot holds
                        // back, and subtasks waiting on other subtasks.
                        let blocked = works.filter { !store.workshopProjects.openDependencies(of: $0.id).isEmpty }
                        let room = works.filter { store.workshopProjects.openDependencies(of: $0.id).isEmpty }
                        if !room.isEmpty {
                            section("Ready to build", room.count, "Planned, with nothing it waits on: its agent starts building next")
                        }
                        ForEach(room) { w in BoardCard(work: w, stage: stage, ask: ask) }
                        if !blocked.isEmpty {
                            section("Waiting on tasks", blocked.count, "Starts when the tasks it needs are ready")
                                .padding(.top, room.isEmpty ? 0 : 8)
                        }
                        ForEach(blocked) { w in BoardCard(work: w, stage: stage, ask: ask) }
                    } else {
                        ForEach(works) { w in
                            BoardCard(work: w, stage: stage, ask: ask)
                        }
                    }
                    if stage == .done && store.completedCount > 0 {
                        Button("\(store.completedCount) completed") { store.openCompleted() }
                            .buttonStyle(.link)
                            .font(.ui(size: 12))
                            .padding(.top, 4)
                    }
                }
                .padding(.bottom, 8)
            }
            .scrollIndicators(.never)
        }
        .padding(10)
        .frame(maxHeight: .infinity, alignment: .top)
        .background(targeted ? Palette.hover : Palette.sidebar, in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(targeted ? stage.color : Palette.border, lineWidth: 1))
        .dropDestination(for: String.self) { ids, _ in
            for id in ids where store.work(id) != nil { store.moveTask(id, to: stage) }
            return !ids.isEmpty
        } isTargeted: { targeted = $0 }
    }
}

extension BoardColumn {
    /// A part of a column: its name, count and what it means.
    func section(_ title: String, _ count: Int, _ help: String) -> some View {
        HStack(spacing: 6) {
            Text(title).font(.ui(size: 11, weight: .semibold)).foregroundStyle(Palette.muted)
                .lineLimit(1).fixedSize()
            Text("\(count)").font(.ui(size: 11)).foregroundStyle(Palette.faint)
            Rectangle().fill(Palette.border).frame(height: 1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(help)
    }
}

/// A task's card: its area, summary and what its agent is doing.
struct BoardCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let stage: BoardStage
    let ask: (String, NeedsKind) -> Void
    @State private var hover = false

    /// The colour of the project this card is, or is part of.
    private var projectColor: Color? {
        store.workshopProjects.owner(of: work.id).map { AreaColor.color(Projects.color(of: $0.id)) }
    }

    /// A project's progress, or the project a subtask belongs to and what
    /// it waits for.
    @ViewBuilder private var projectLine: some View {
        if let p = store.workshopProjects.of(work.id), let subs = p.subtasks, !subs.isEmpty {
            let ready = subs.filter(Projects.isReady).count
            HStack(spacing: 6) {
                Image(systemName: "square.stack.3d.up").foregroundStyle(projectColor ?? Palette.muted)
                Text("Project").foregroundStyle(Palette.text2)
                Spacer(minLength: 0)
                Text("\(ready)/\(subs.count) ready").foregroundStyle(Palette.muted)
            }
            .font(.ui(size: 11)).lineLimit(1)
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Capsule().fill(Palette.border)
                    Capsule().fill(projectColor ?? Palette.muted)
                        .frame(width: g.size.width * Double(ready) / Double(subs.count))
                }
            }
            .frame(height: 4)
        } else if let (p, t) = store.workshopProjects.parent(of: work.id) {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 5) {
                    StatusDot(color: projectColor ?? Palette.muted, size: 6)
                    Text(Projects.name(store.work(p.id)?.summary ?? p.id))
                        .foregroundStyle(projectColor ?? Palette.muted)
                }
                .font(.ui(size: 11, weight: .medium)).lineLimit(1)
                if let waits = waitingOn {
                    Label(waits, systemImage: "hourglass").font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1)
                } else if let n = t.note, !n.isEmpty, !n.hasPrefix("Builds on box"), !n.hasPrefix("Waits for") {
                    Text(n).font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(2)
                }
            }
        }
    }

    /// "Waits for B2B-3589, B2B-3585", while it's queued on them.
    private var waitingOn: String? {
        guard stage == .queued else { return nil }
        let open = store.workshopProjects.openDependencies(of: work.id)
        return open.isEmpty ? nil : "Waits for " + open.joined(separator: ", ")
    }

    /// Where the task builds when that isn't this Mac: its build box.
    @ViewBuilder private var boxChip: some View {
        if let box = work.buildBox, !box.id.isEmpty {
            Label(box.provider.isEmpty ? "Build box" : box.provider.capitalized, systemImage: "cloud")
                .font(.ui(size: 10.5)).foregroundStyle(Palette.text2).lineLimit(1).fixedSize()
                .padding(.horizontal, 6).padding(.vertical, 2)
                .background(Palette.selected, in: Capsule())
                .help("Heavy commands run on the build box \(box.title)")
        }
    }

    var body: some View {
        let area = store.areas.list.first { $0.id == store.areas.area(of: work.id) }
        Button { store.boardDetail = work.id } label: {
            VStack(alignment: .leading, spacing: 7) {
                let priority = store.areas.priority(of: work.id)
                // The pill only says something the column doesn't.
                let pill = stage != .queued
                if area != nil || priority != nil {
                    HStack(spacing: 6) {
                        if let area {
                            StatusDot(color: AreaColor.color(area.color), size: 6)
                            Text(area.name).lineLimit(1).font(.ui(size: 11)).foregroundStyle(Palette.muted)
                        }
                        if let priority {
                            Text(priority.title).font(.ui(size: 10, weight: .semibold)).foregroundStyle(priority.color)
                        }
                        Spacer(minLength: 0)
                        if pill { StatusPill(work: work) }
                    }
                }
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(work.summary)
                        .font(.ui(size: 13, weight: .medium))
                        .foregroundStyle(Palette.text)
                        .lineLimit(3)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if pill && area == nil && priority == nil { StatusPill(work: work) }
                }
                if let detail = work.statusDetail, !detail.isEmpty {
                    Text(detail).font(.ui(size: 11.5)).foregroundStyle(Palette.muted).lineLimit(2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                projectLine
                if !(work.buildBox?.id ?? "").isEmpty, stage == .building || stage == .verified {
                    BoxRunView(work: work.id)
                }
                let node = work.node ?? ""
                let usd = store.cost(of: work.id)?.usd ?? 0
                let boxed = !(work.buildBox?.id ?? "").isEmpty
                if !node.isEmpty || usd >= 0.01 || boxed {
                    HStack(spacing: 6) {
                        boxChip
                        if !node.isEmpty {
                            Text(node).font(.ui(size: 10.5, design: .monospaced)).foregroundStyle(Palette.faint).lineLimit(1)
                        }
                        Spacer(minLength: 0)
                        if usd >= 0.01 {
                            Text(CostFormat.usd(usd)).font(.ui(size: 10.5, design: .monospaced)).foregroundStyle(Palette.faint)
                        }
                    }
                }
            }
            .padding(10)
            .padding(.leading, projectColor == nil ? 0 : 3)
            .background(hover ? Palette.hover : Palette.card, in: RoundedRectangle(cornerRadius: 10))
            .overlay(alignment: .leading) {
                if let projectColor { Rectangle().fill(projectColor).frame(width: 3) }
            }
            .clipShape(RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Palette.border, lineWidth: 1))
            .opacity(stage == .done ? 0.7 : 1)
            .contentShape(RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .draggable(work.id) {
            Text(work.summary).font(.ui(size: 12)).padding(8)
                .background(Palette.card, in: RoundedRectangle(cornerRadius: 8))
        }
        .contextMenu { TaskMenu(work: work, ask: ask) }
        .help(work.summary)
    }
}

/// A task's right-click menu on the board.
struct TaskMenu: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let ask: (String, NeedsKind) -> Void

    var body: some View {
        Button("Details") { store.boardDetail = work.id }
        Button("Open Chat") { store.select(work.id) }
        Button("Open in New Window") { store.popOut(work.id) }
        Divider()
        Menu("Move to") {
            ForEach(BoardStage.allCases) { s in
                Button(s.title) { store.moveTask(work.id, to: s) }
                    .disabled(store.needs(work.id) == nil && store.boardStage(work) == s)
            }
        }
        if store.needs(work.id) != nil {
            Button("Unblock") { store.unblock(work.id) }
        } else {
            Menu("Needs you") {
                ForEach(NeedsKind.allCases) { k in
                    Button(k.menuTitle) { ask(work.id, k) }
                }
            }
        }
    }
}

/// Needs you, out of the line: everything waiting on you, grouped.
struct NeedsRail: View {
    @Environment(AppStore.self) private var store
    let groups: [(kind: NeedsKind, works: [Work])]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                StatusDot(color: NeedsKind.amber, size: 9)
                Text("Needs you").font(.ui(size: 14, weight: .bold)).foregroundStyle(NeedsKind.amber)
                Text("\(groups.reduce(0) { $0 + $1.works.count })").foregroundStyle(NeedsKind.amber.opacity(0.8))
                Spacer(minLength: 0)
            }
            Text("Out of the line. Each goes back to the stage it stopped at.")
                .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            ScrollView {
                VStack(alignment: .leading, spacing: 8) {
                    if groups.isEmpty {
                        Text("Nothing waits on you. Agents stop here only for what they can't get past: a setup to check their work, a plan you asked to review, or access and steps that can't be undone.")
                            .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, 6)
                    }
                    ForEach(groups, id: \.kind) { g in
                        Text(g.kind.title.uppercased())
                            .font(.ui(size: 10.5, weight: .semibold))
                            .foregroundStyle(NeedsKind.amber)
                            .padding(.top, 6)
                        ForEach(g.works) { w in NeedsCard(work: w) }
                    }
                }
            }
            .scrollIndicators(.never)
        }
        .padding(12)
        .frame(maxHeight: .infinity, alignment: .top)
        .background(NeedsKind.amber.opacity(0.06), in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(NeedsKind.amber.opacity(0.35), lineWidth: 1))
    }
}

/// A task waiting on you: what it needs, where it stopped, and Unblock.
struct NeedsCard: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let at = store.boardStage(work)
        VStack(alignment: .leading, spacing: 7) {
            Text(work.summary).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(2)
            if let reason = store.needs(work.id)?.reason, !reason.isEmpty {
                Text(reason).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 6) {
                Text("Stopped at").font(.ui(size: 11)).foregroundStyle(Palette.muted)
                Text(at.title).font(.ui(size: 11, weight: .semibold)).foregroundStyle(at.color)
                    .padding(.horizontal, 7).padding(.vertical, 2)
                    .background(at.color.opacity(0.15), in: Capsule())
                Spacer(minLength: 0)
            }
            HStack(spacing: 6) {
                Button("Unblock") { store.unblock(work.id) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .help("It goes back to \(at.title)")
                Button("Details") { store.boardDetail = work.id }
                    .buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .padding(10)
        .background(NeedsKind.amber.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(NeedsKind.amber.opacity(0.5), lineWidth: 1))
        .contextMenu { TaskMenu(work: work, ask: { _, _ in }) }
    }
}

/// Asks what a task needs before stopping it for you.
struct NeedsReasonSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let asking: BoardPage.Asking
    @State private var reason = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(asking.kind.title).font(.ui(size: 15, weight: .semibold))
            Text(asking.kind.prompt).font(.ui(size: 12)).foregroundStyle(Palette.muted)
            TextField("In one sentence", text: $reason, axis: .vertical)
                .lineLimit(2...4)
                .textFieldStyle(.roundedBorder)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Stop for me") {
                    store.stopForYou(asking.work, kind: asking.kind, reason: reason.trimmingCharacters(in: .whitespacesAndNewlines))
                    dismiss()
                }
                .keyboardShortcut(.defaultAction)
                .disabled(reason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(20)
        .frame(width: 420)
    }
}
