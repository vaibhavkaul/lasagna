import SwiftUI

/// The plan: its diagram, its details, or both beside each other.
struct PlanPage: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let work: Work
    let project: Project
    let show: PlanShow
    /// The space it's given, and whether that's enough for both.
    let width: CGFloat
    /// The lead's chat, over the details.
    var chat: Work?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            PlanBar(work: work, project: project, show: show, wide: width >= PlanShow.room)
            if store.hasProposed(room.id) { PlanGate(work: work, project: project) }
            MovingLine(subtasks: project.subtasks ?? [], machine: project.machine)
            switch show {
            case .diagram:
                PlanNotices(room: room, project: project)
                ProjectSheet(project: project, reading: store.hasProposed(room.id))
            case .both:
                HStack(spacing: 14) {
                    LaneSheet(project: project).frame(width: min(760, max(400, (width - 36) * 0.48)).rounded())
                    if let chat {
                        WorkshopAgent(work: chat, margin: 14).id(chat.id).task(id: chat.id) { await store.opened(chat.id) }
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .surface(Palette.canvas, radius: 8)
                    } else {
                        PlanDetails(room: room, project: project)
                    }
                }
            case .details:
                PlanDetails(room: room, project: project, column: 760)
            }
        }
        .padding(.horizontal, 18).padding(.top, 12).padding(.bottom, 14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}

/// How to show the plan, when you approved it, and changing it.
private struct PlanBar: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let project: Project
    let show: PlanShow
    let wide: Bool
    @AppStorage("planShow") private var picked = PlanShow.both

    var body: some View {
        HStack(spacing: 14) {
            HStack(spacing: 2) { ForEach(PlanShow.allCases) { part($0) } }
                .padding(3)
                .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
                .fixedSize()
                .accessibilityElement(children: .contain).accessibilityLabel("How to show the plan")
            if let at = project.approved, at > 1 {
                // Whole or not at all.
                ViewThatFits(in: .horizontal) {
                    Text("You approved it \(PlanDay.on(at))").font(.ui(size: 13.5)).foregroundStyle(Palette.muted).fixedSize()
                    Color.clear.frame(width: 0, height: 0)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                Spacer(minLength: 0)
            }
            PriorityMenu(project: project)
            // The approval has its own while it's there.
            if !store.hasProposed(project.id) {
                Button("Change something") { store.startChat(work.id, "Change the plan: ") }.buttonStyle(LasagnaButton()).fixedSize()
                    .help("Tell the lead what to change")
            }
        }
        .frame(height: 36)
    }

    private func part(_ s: PlanShow) -> some View {
        let on = show == s
        let tight = s == .both && !wide
        return Button { picked = s; store.planOver = store.planPick != nil } label: {
            Text(s.title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(on ? Palette.text : Palette.text2)
                .padding(.horizontal, 12).frame(height: 30)
                .background(on ? Palette.selected : .clear, in: RoundedRectangle(cornerRadius: Theme.r(6)))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain).disabled(tight).opacity(tight ? 0.45 : 1)
        .help(tight ? "Make the window wider to see both" : "")
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// Dates as the plan says them.
enum PlanDay {
    static func date(_ at: Int64) -> Date { Date(timeIntervalSince1970: TimeInterval(at)) }

    /// "Today", "Yesterday", "Tuesday", then the date.
    static func name(_ at: Int64, now: Date = Date()) -> String {
        let c = Calendar.current, d = date(at)
        let ago = c.dateComponents([.day], from: c.startOfDay(for: d), to: c.startOfDay(for: now)).day ?? 0
        return switch ago {
        case 0: "Today"
        case 1: "Yesterday"
        case 2...6: d.formatted(.dateTime.weekday(.wide))
        default: d.formatted(.dateTime.day().month(.wide))
        }
    }

    static func on(_ at: Int64) -> String {
        let n = name(at)
        return n == "Today" || n == "Yesterday" ? n.lowercased() : "on " + n
    }

    static func time(_ at: Int64) -> String { date(at).formatted(date: .omitted, time: .shortened) }
}

/// What the diagram has no box for: what the lead asks, and what's ready
/// for you.
private struct PlanNotices: View {
    @Environment(AppStore.self) private var store
    let room: ShopRoom
    let project: Project

    var body: some View {
        let needs = store.planNeeds(room, project).filter { $0.at == .lead && $0.id != "plan" || $0.later }
        if !needs.isEmpty {
            VStack(spacing: 0) { ForEach(needs) { NeedRow(need: $0, room: room, first: $0 == needs.first) } }
        }
    }
}

/// One thing that needs you; it opens where you answer it.
struct NeedRow: View {
    @Environment(AppStore.self) private var store
    let need: PlanNeed
    let room: ShopRoom
    var first = false

    var body: some View {
        Button { store.openNeed(need, in: room) } label: {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                if need.number >= 0 {
                    Text("\(need.number + 1)").font(.ui(size: 14, weight: .bold)).foregroundStyle(PhaseInk.page(need.number) ?? Palette.muted).frame(width: 14, alignment: .leading)
                }
                if !need.later { Circle().fill(NeedsKind.amber).frame(width: 7, height: 7).alignmentGuide(.firstTextBaseline) { $0.height + 1 } }
                Text(need.text.inlineMarkdown).font(.ui(size: 14)).foregroundStyle(Palette.text).lineSpacing(2)
                    .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 8)
                Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.muted)
            }
            .padding(.vertical, 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .overlay(alignment: .top) { if !first { Rectangle().fill(Palette.border).frame(height: 1) } }
    }
}

/// The diagram top to bottom, a lane per phase. What you click opens beside
/// it.
struct LaneSheet: View {
    @Environment(AppStore.self) private var store
    let project: Project
    @State private var over: String?

    static let line = Color(hex: 0x9DB8DA)

    var body: some View {
        let lanes = project.lanes
        // The chat can cover the details; what was open in them stays lit.
        let open = store.planShut || ![.phases, .decisions].contains(store.planSection) ? nil : store.planOpen(project)
        let step: String? = if case .step(let k)? = store.planPick { k } else { nil }
        GeometryReader { geo in
            let plan = LanePlan(lanes, width: max(geo.size.width - 30, 200))
            ScrollViewReader { scroll in
                ScrollView {
                    ZStack(alignment: .topLeading) {
                        bands(plan, open)
                        trunk(plan).stroke(Self.line, style: StrokeStyle(lineWidth: 1.6, lineJoin: .round)).allowsHitTesting(false)
                        lines(plan, step)
                        boxes(plan, lanes, step)
                    }
                    .frame(width: plan.lanes.first?.frame.width ?? 0, height: plan.height, alignment: .topLeading)
                    .padding(.horizontal, 15).padding(.vertical, 12)
                }
                .scrollBounceBehavior(.basedOnSize)
                .onAppear { if let open { scroll.scrollTo("lane " + open) } }
                .onChange(of: open) { if let open { withAnimation(.easeOut(duration: 0.2)) { scroll.scrollTo("lane " + open) } } }
            }
        }
        .background { Shop.paper; GridLines(step: 26, color: Color.white.opacity(0.045)) }
        .clipShape(RoundedRectangle(cornerRadius: Theme.r(8)))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(8)).strokeBorder(Color(hex: 0x45648C)))
    }

    private func bands(_ plan: LanePlan, _ open: String?) -> some View {
        // Stacked rather than moved into place, so it can be scrolled to.
        VStack(spacing: LanePlan.between) {
            ForEach(plan.lanes) { l in
                LaneBand(lane: l.lane, project: project, on: open == l.id)
                    .frame(width: l.frame.width, height: l.frame.height).id("lane " + l.id)
            }
        }
    }

    /// What each step comes after; the ones of the step you're on stand out.
    private func lines(_ plan: LanePlan, _ step: String?) -> some View {
        ForEach(plan.lines) { l in
            let ends: Set<String?> = [l.from, l.to]
            let hot = ends.contains(over) || ends.contains(step)
            if hot || !l.quiet { LaneLine(points: l.points, hot: hot) }
        }
        .allowsHitTesting(false)
    }

    private func boxes(_ plan: LanePlan, _ lanes: [PlanLane], _ step: String?) -> some View {
        ForEach(lanes) { l in
            ForEach(l.steps) { t in
                if let f = plan.place[t.key] {
                    LaneBox(subtask: t, project: project, number: l.number, on: step == t.key)
                        .frame(width: f.width, height: f.height)
                        .onHover { over = $0 ? t.key : (over == t.key ? nil : over) }
                        .offset(x: f.minX, y: f.minY)
                }
            }
        }
    }

    /// From one phase to the next, down the left.
    private func trunk(_ plan: LanePlan) -> Path {
        let ys = plan.lanes.filter { $0.lane.number >= 0 && !$0.lane.steps.isEmpty }.map { $0.frame.minY + LanePlan.head + plan.box / 2 }
        return Path { p in
            guard ys.count > 1 else { return }
            p.move(to: CGPoint(x: 20, y: ys[0])); p.addLine(to: CGPoint(x: 20, y: ys.last!))
            for y in ys { p.move(to: CGPoint(x: 20, y: y)); p.addLine(to: CGPoint(x: LanePlan.left, y: y)) }
        }
    }
}

private struct LaneLine: View {
    let points: [CGPoint]
    let hot: Bool

    var body: some View {
        Path { $0.addLines(points) }
            .stroke(hot ? Color.white : LaneSheet.line.opacity(0.6), style: StrokeStyle(lineWidth: hot ? 2 : 1.5, lineJoin: .round, dash: [4, 4]))
    }
}

private struct LaneBand: View {
    @Environment(AppStore.self) private var store
    let lane: PlanLane
    let project: Project
    let on: Bool
    @State private var hover = false

    var body: some View {
        let p = store.progress(of: lane.phase, in: project)
        let ink = PhaseInk.of(lane.number) ?? Shop.inkMuted
        Button { store.pickPlan(.phase(lane.id)) } label: {
            // Its name before its state, which its steps and details say too.
            ViewThatFits(in: .horizontal) {
                head(ink, p).fixedSize(horizontal: true, vertical: false).frame(maxWidth: .infinity, alignment: .leading)
                    .overlay(alignment: .trailing) { state(p) }
                head(ink, nil)
            }
            .font(.ui(size: 13.5, weight: .semibold))
            .padding(.leading, LanePlan.left).padding(.trailing, 12).padding(.top, 9)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Color.white.opacity(on ? 0.13 : hover ? 0.09 : 0.05), in: RoundedRectangle(cornerRadius: Theme.r(7)))
            .overlay { if on { RoundedRectangle(cornerRadius: Theme.r(7)).strokeBorder(ink, lineWidth: 2) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain).onHover { hover = $0 }
        .help(lane.phase.title)
        .accessibilityLabel("\(lane.number >= 0 ? "Phase \(lane.number + 1), " : "")\(lane.phase.title), \(p.text)")
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    /// With a state, room is kept for it.
    private func head(_ ink: Color, _ p: PRProgress?) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            if lane.number >= 0 { Text("\(lane.number + 1)").foregroundStyle(ink) }
            Text(lane.phase.title).foregroundStyle(.white).lineLimit(1)
            if let p { state(p).padding(.leading, 8).hidden() }
        }
    }

    private func state(_ p: PRProgress) -> some View {
        Text(p.text).font(.ui(size: 12.5, weight: .semibold)).foregroundStyle(p.color).lineLimit(1).fixedSize()
    }
}

private struct LaneBox: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let project: Project
    let number: Int
    let on: Bool
    @State private var hover = false

    static let fill = Color(light: NSColor(hex: 0x1B3F73), dark: NSColor(hex: 0x1D3A5C))
    static let picked = Color(light: NSColor(hex: 0x3B74BD), dark: NSColor(hex: 0x2D5A8C))

    var body: some View {
        let p = store.progress(subtask, in: project.subtasks ?? [])
        let agent = store.planAgent(subtask), pr = store.planPR(subtask)
        let title = store.planTitle(subtask)
        let shape = RoundedRectangle(cornerRadius: Theme.r(6))
        Button { store.pickPlan(on ? .phase(project.lane(of: subtask)) : .step(subtask.key)) } label: {
            words(p, agent?.agentName, pr, title)
            .padding(.leading, 13).padding(.trailing, 9)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .background(on ? Self.picked : Self.fill)
            .background(Shop.paper)
            .overlay { if hover, !on { Color.white.opacity(0.07) } }
            .overlay(alignment: .leading) { Rectangle().fill(PhaseInk.of(number) ?? Shop.inkMuted).frame(width: 4) }
            .clipShape(shape)
            .overlay(shape.strokeBorder(Color.white.opacity(on ? 1 : p.dashed ? 0.4 : 0.24), style: StrokeStyle(lineWidth: on ? 2 : 1, dash: p.dashed && !on ? [4, 3] : [])))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain).onHover { hover = $0 }
        .help(Work.line(agent?.agentName, title) + "\n" + p.text)
        .accessibilityLabel(Work.line(agent?.agentName, title) + ", " + p.text)
        .accessibilityAddTraits(on ? .isSelected : [])
        .contextMenu { StepMenu(subtask: subtask) }
    }

    private func words(_ p: PRProgress, _ agent: String?, _ pr: PR?, _ title: String) -> some View {
        let short = subtask.short.nonEmpty
        return VStack(alignment: .leading, spacing: 1.5) {
            HStack(spacing: 6) {
                if let agent = agent.nonEmpty { Text(verbatim: agent).fontWeight(.semibold).foregroundStyle(.white).lineLimit(1) }
                else { Text(verbatim: subtask.key).font(.ui(size: 11.5, design: .monospaced)).foregroundStyle(Shop.inkMuted).lineLimit(1) }
                Spacer(minLength: 0)
                if let pr { Text(verbatim: "#\(pr.number)").font(.ui(size: 11.5, design: .monospaced)).foregroundStyle(Shop.inkMuted).fixedSize() }
            }
            .font(.ui(size: 12))
            Text(short ?? PlanWords.name(title)).font(.ui(size: 12.5)).foregroundStyle(.white)
                .lineLimit(short == nil ? 2 : 1).multilineTextAlignment(.leading)
            Text(p.text).font(.ui(size: 12, weight: .semibold)).foregroundStyle(p.color).lineLimit(1).minimumScaleFactor(0.8)
        }
    }
}

/// What a step on either drawing offers on a right click.
struct StepMenu: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask

    var body: some View {
        Button("What Happens in It") { store.pickPlan(.step(subtask.key)) }
        if let w = store.planAgent(subtask) {
            Button("Talk to Its Agent") { store.openAgent(of: subtask) }
            RenameAgentButton(work: w)
        }
        if let pr = store.planPR(subtask), let u = SafeURL.web(pr.url) { Button("Open PR #\(String(pr.number))") { NSWorkspace.shared.open(u) } }
    }
}
