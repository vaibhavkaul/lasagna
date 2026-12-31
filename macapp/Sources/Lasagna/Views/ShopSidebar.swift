import SwiftUI

/// The sidebar while you're in the workshop: its pages, its projects, the open one
/// with its tasks, then odd jobs and what's finished.
struct ShopSidebar: View {
    @Environment(AppStore.self) private var store
    @AppStorage("shopFinishedOpen") private var showFinished = false

    var body: some View {
        let (open, finished, loose) = store.shopProjects
        let outside = store.outsideNeedsYou
        VStack(spacing: 0) {
            Button { store.showTasks() } label: {
                HStack(spacing: 6) {
                    Image(systemName: "chevron.left").font(.ui(size: 11, weight: .semibold))
                    Text("All tasks").font(.ui(size: 13))
                    Spacer(minLength: 4)
                    if outside > 0 {
                        Text("\(outside)").font(.ui(size: 11, weight: .semibold)).monospacedDigit().foregroundStyle(Palette.warning)
                            .padding(.horizontal, 7).padding(.vertical, 2).background(Palette.warning.opacity(0.15), in: Capsule())
                            .help("\(outside) outside the workshop need\(outside == 1 ? "s" : "") you")
                    }
                }
                .foregroundStyle(Palette.text2)
                .padding(.horizontal, 10).frame(height: 30).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(outside > 0 ? "All tasks, \(outside) need you" : "All tasks")
            .padding(.horizontal, 8).padding(.bottom, 2)

            VStack(alignment: .leading, spacing: 1) {
                title("Workshop", nil)
                ForEach(WorkshopTab.allCases) { page($0) }
            }
            .padding(.horizontal, 8).padding(.bottom, 10)

            ScrollView {
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        title("Projects", nil)
                        Spacer()
                        IconButton(symbol: "plus", help: "New project (⇧⌘N)") { store.sheet = .newProject }
                    }
                    .padding(.trailing, 4)
                    if open.isEmpty {
                        Text("No projects going on").font(.ui(size: 12.5)).foregroundStyle(Palette.muted).padding(.horizontal, 10).padding(.bottom, 6)
                    }
                    ForEach(open) { ShopRoomRow(room: $0).padding(.bottom, 6) }
                    if !loose.isEmpty {
                        title("Not in a project", loose.reduce(0) { $0 + $1.works.count }).padding(.top, 12)
                        ForEach(loose) { ShopRoomRow(room: $0) }
                    }
                    if !finished.isEmpty {
                        Button { showFinished.toggle() } label: {
                            HStack {
                                title("Finished", finished.count)
                                Spacer()
                                Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.faint)
                                    .rotationEffect(.degrees(showFinished ? 90 : 0)).padding(.trailing, 10)
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain).padding(.top, 12)
                        if showFinished { ForEach(finished) { ShopRoomRow(room: $0) } }
                    }
                }
                .padding(.horizontal, 8).padding(.bottom, 8)
            }
            .scrollIndicators(.never)
        }
        .frame(maxHeight: .infinity, alignment: .top)
    }

    private func page(_ t: WorkshopTab) -> some View {
        let active = store.workshopTab == t && (t != .board || store.shownRoom == nil)
        let login = store.nodes.contains { $0.connected && !($0.logins ?? []).isEmpty }
        return FootRow(symbol: t.symbol, title: t.title, help: t == .capacity && login ? "A machine's login ran out" : "", active: active) {
            if t == .setup, store.setupWaiting > 0 {
                Text("\(store.setupWaiting)").foregroundStyle(NeedsKind.amber)
            } else if t == .capacity, login {
                Circle().fill(Palette.warning).frame(width: 6, height: 6)
            }
        } action: { if t == .board { store.openRoom(nil) } else { store.workshopTab = t } }
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private func title(_ text: String, _ count: Int?) -> some View {
        HStack(spacing: 7) {
            Text(text).font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.muted)
            if let count { Text("\(count)").font(.ui(size: 12)).foregroundStyle(Palette.faint) }
        }
        .padding(.horizontal, 10).frame(height: 26)
        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
    }
}

/// A project, or a room of loose tasks: how far it is and the one thing to
/// know. The one you're in shows its tasks.
private struct ShopRoomRow: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    @State private var hover = false
    /// The counts that are unfolded.
    @State private var unfolded: Set<String> = []

    var body: some View {
        let project = store.workshopProjects.of(room.id)
        let subs = project?.subtasks ?? []
        let pulse = store.pulse(room)
        let inside = store.shownRoom == room.id
        let calls = pulse.wantsYou
        let color = calls ? NeedsKind.amber : pulse.stopped > 0 || pulse.stuck > 0 ? Palette.danger : pulse.working > 0 ? Palette.accent : Palette.muted
        VStack(alignment: .leading, spacing: 2) {
            Button { store.openRoom(room.id) } label: {
                VStack(alignment: .leading, spacing: 9) {
                    Text(room.title).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                        .lineLimit(3).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: 6) {
                        Circle().fill(color).frame(width: 8, height: 8)
                        Text(pulse.lines[0]).font(.ui(size: 13, weight: .semibold)).foregroundStyle(color).fixedSize()
                    }
                    if pulse.lines.count > 1 {
                        Text(pulse.lines.dropFirst().joined(separator: ", ")).font(.ui(size: 12.5)).foregroundStyle(Palette.text2)
                            .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    }
                    if let why = calls ? pulse.reason : pulse.wrong {
                        Text(why.inlineMarkdown).font(.ui(size: 13)).foregroundStyle(Palette.text).lineLimit(3).multilineTextAlignment(.leading)
                    }
                    if let project, !subs.isEmpty {
                        PhaseBars(project: project).padding(.top, 2)
                        Text(PlanTally.words(subs.map { store.progress($0, in: subs) })).font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                            .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                    } else if room.project != nil {
                        Text("No plan yet. Its lead is working it out with you.").font(.ui(size: 12.5)).foregroundStyle(Palette.muted).multilineTextAlignment(.leading)
                    }
                    // The open one lists its tasks below.
                    if !inside { working }
                }
                .padding(14).frame(maxWidth: .infinity, alignment: .leading)
                .background(inside && store.boardDetail == nil ? Palette.selected : hover ? Palette.hover : Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(10)))
                .overlay(RoundedRectangle(cornerRadius: Theme.r(10)).strokeBorder(Palette.border))
                .overlay { if calls { BlinkRing(color: NeedsKind.amber, radius: Theme.r(10), wash: 0.12) } }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .onHover { hover = $0 }
            .contextMenu {
                if let p = room.project {
                    if !p.isOffline { Button("Rename…") { store.sheet = .renameProject(p.id) } }
                    AreaMenuItems(work: p)
                }
            }
            .accessibilityLabel(([room.title] + pulse.lines).joined(separator: ". "))
            .accessibilityAddTraits(inside ? .isSelected : [])
            if inside { VStack(alignment: .leading, spacing: 1) { tasks }.padding(.bottom, 6) }
        }
    }

    /// The tasks agents are on right now.
    @ViewBuilder private var working: some View {
        let on = store.shopTasks(room).live.filter { !$0.progress.needsYou && !$0.progress.stuck && !$0.progress.stopped && $0.work?.isWorking == true }
        if !on.isEmpty {
            VStack(alignment: .leading, spacing: 5) {
                ForEach(on.prefix(3)) { t in
                    HStack(spacing: 7) {
                        Image(systemName: "hammer.fill").font(.ui(size: 10)).foregroundStyle(Palette.accent)
                        Text.agent(t.work?.agentName, t.title).font(.ui(size: 12.5)).foregroundStyle(Palette.text2).lineLimit(1)
                    }
                }
                if on.count > 3 { Text("\(on.count - 3) more being worked on").font(.ui(size: 12)).foregroundStyle(Palette.muted) }
            }
        }
    }

    @ViewBuilder private var tasks: some View {
        let t = store.shopTasks(room)
        ForEach(t.live) { ShopTaskRow(task: $0, room: room) }
        fold(store.workshopProjects.of(room.id)?.verifier.nonEmpty == nil ? "ready to verify" : "built", t.toVerify)
        fold("waiting", t.waiting)
        fold("done", t.done)
    }

    @ViewBuilder private func fold(_ name: String, _ tasks: [ShopTask]) -> some View {
        if !tasks.isEmpty {
            let on = unfolded.contains(name)
            Button { if on { unfolded.remove(name) } else { unfolded.insert(name) } } label: {
                HStack(spacing: 6) {
                    Image(systemName: "chevron.right").font(.ui(size: 9, weight: .semibold)).rotationEffect(.degrees(on ? 90 : 0)).frame(width: 8)
                    Text("\(tasks.count) \(name)").font(.ui(size: 12))
                    Spacer(minLength: 0)
                }
                .foregroundStyle(Palette.muted)
                .padding(.leading, 18).frame(height: 25).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(on ? "Hides them" : "Shows them")
            if on { ForEach(tasks) { ShopTaskRow(task: $0, room: room) } }
        }
    }
}

/// A bar per phase in its colour, half lit for steps with a PR open and
/// full for done ones, and the
/// phase it's in now.
private struct PhaseBars: View {
    @Environment(AppStore.self) private var store
    let project: Project

    var body: some View {
        let subs = project.subtasks ?? []
        let phases = project.phases ?? []
        let at = PRPlan(subs, phases: phases, repo: store.planRepo).phaseOf
        let groups = phases.count > 1 ? phases.indices.map { n in (n as Int?, subs.filter { at[$0.key] == n }) } : [(nil, subs)]
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 3) {
                ForEach(Array(groups.enumerated()), id: \.offset) { _, g in
                    let steps = g.1.map { store.progress($0, in: subs).step }
                    let done = steps.filter { $0 == .merged }.count, up = steps.filter { $0 == .open || $0 == .ready }.count
                    let each = 1 / CGFloat(max(steps.count, 1))
                    let ink = PhaseInk.page(g.0) ?? Palette.success
                    ink.opacity(0.25)
                        .overlay(alignment: .leading) {
                            GeometryReader { geo in
                                HStack(spacing: 0) {
                                    ink.frame(width: geo.size.width * each * CGFloat(done))
                                    ink.opacity(0.45).frame(width: geo.size.width * each * CGFloat(up))
                                }
                            }
                        }
                        .clipShape(RoundedRectangle(cornerRadius: 3))
                        .frame(height: 7)
                }
            }
            .accessibilityHidden(true)
            if let now = store.phaseNow(project), let n = store.phaseIndex(project) {
                Text("\(Text(now + ":").foregroundStyle(PhaseInk.page(n) ?? Palette.muted)) \(phases[n].title)")
                    .font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).lineLimit(2).multilineTextAlignment(.leading)
            }
        }
    }
}

/// One task in the open project: a bar in its phase's colour, a dot for how
/// it's doing, and its name.
private struct ShopTaskRow: View {
    @Environment(AppStore.self) private var store
    let task: ShopTask
    let room: ShopRoom
    @State private var hover = false

    var body: some View {
        let p = task.progress
        let on = task.work != nil && store.boardDetail == task.work?.id || task.step != nil && store.planPick == .step(task.step!)
        let color = p.needsYou ? NeedsKind.amber : p.stuck || p.stopped ? Palette.danger : p.fixing ? Palette.warning : p.quiet ? Palette.faint : p.step == .building || p.step == .open ? Palette.accent : Palette.success
        Button { store.openShopTask(task, in: room) } label: {
            HStack(spacing: 7) {
                RoundedRectangle(cornerRadius: 1).fill(PhaseInk.page(task.phase) ?? .clear).frame(width: 3, height: 14)
                Circle().fill(color).frame(width: 6, height: 6)
                Text.agent(task.work?.agentName, task.title).font(.ui(size: 12.5)).foregroundStyle(p.quiet ? Palette.muted : Palette.text2).lineLimit(1)
                Spacer(minLength: 4)
                if p.needsYou { Text("Needs you").font(.ui(size: 11, weight: .semibold)).foregroundStyle(NeedsKind.amber).fixedSize() }
            }
            .padding(.leading, 12).padding(.trailing, 8).frame(height: 27)
            .background(on ? Palette.selected : hover ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: Theme.r(7)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help([Work.line(task.work?.agentName, task.title), task.phase.map { "Phase \($0 + 1)" }, p.text].compactMap { $0 }.joined(separator: "\n"))
        .contextMenu { if let w = task.work { WorkMenu(work: w) } }
        .accessibilityLabel([Work.line(task.work?.agentName, task.title), task.phase.map { "phase \($0 + 1)" }, p.text].compactMap { $0 }.joined(separator: ", "))
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}
