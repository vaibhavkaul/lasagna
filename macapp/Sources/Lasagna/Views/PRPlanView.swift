import MarkdownUI
import SwiftUI

/// A sheet of blueprint paper.
struct Sheet<C: View>: View {
    @ViewBuilder var content: C

    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .background(Shop.paper)
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(3)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(3)).strokeBorder(Shop.inkMuted.opacity(0.35)))
    }
}

/// The plan's colours on blueprint paper.
extension PRProgress {
    /// Finished is solid green, on its way there a lighter one.
    static let doneInk = Color(hex: 0x4CC46F)
    static let openInk = Color(hex: 0x9BE3AF)
    static let quietInk = Color(hex: 0xAAB2BD)
    static let buildInk = Color(hex: 0x8DB8FF)
    static let stuckInk = Color(hex: 0xFF8A80)
    /// Orange, not the amber of "Needs you": it is in hand.
    static let fixInk = Color(hex: 0xFFA657)

    var color: Color {
        if needsYou { return NeedsKind.amber }
        if stuck || stopped { return Self.stuckInk }
        if fixing { return Self.fixInk }
        return switch step {
        case .planned, .waiting: Self.quietInk
        case .building: Self.buildInk
        case .open, .ready: Self.openInk
        case .merged: Self.doneInk
        }
    }

    var fill: Color {
        if needsYou { return NeedsKind.amber.opacity(0.24) }
        if stuck || stopped { return Self.stuckInk.opacity(0.2) }
        if fixing { return Self.fixInk.opacity(0.16) }
        return switch step {
        case .planned, .waiting: Shop.paper
        case .building: Self.buildInk.opacity(0.14)
        case .open, .ready: Self.openInk.opacity(0.13)
        case .merged: Self.doneInk.opacity(0.42)
        }
    }

    var symbol: String {
        switch step {
        case .planned: "circle.dashed"
        case .waiting: "circle"
        case .building: "hammer.fill"
        case .open, .ready: "arrow.triangle.pull"
        case .merged: "checkmark.circle.fill"
        }
    }

    /// Not approved yet.
    var dashed: Bool { step == .planned }
}

/// Each phase's own colour, apart from the ones that say how a step is
/// doing. Its number is always beside it.
enum PhaseInk {
    private static let all = [0xB197FC, 0x3BC9DB, 0xF783AC, 0xC0EB75, 0xE8B98A, 0xE599F7].map { Color(hex: $0) }
    /// Darker, for the light page.
    private static let onPage = zip([0x7048E8, 0x0C8599, 0xC2255C, 0x5C940D, 0x9C5B1D, 0x9C36B5], [0xB197FC, 0x3BC9DB, 0xF783AC, 0xC0EB75, 0xE8B98A, 0xE599F7])
        .map { Color(light: NSColor(hex: $0), dark: NSColor(hex: $1)) }

    static func of(_ n: Int?) -> Color? { n.flatMap { $0 < 0 ? nil : all[$0 % all.count] } }
    static func page(_ n: Int?) -> Color? { n.flatMap { $0 < 0 ? nil : onPage[$0 % onPage.count] } }
}

/// Picks the phase the drawing shows, each in its colour.
struct PhaseFilter: View {
    @Environment(AppStore.self) private var store
    let project: Project

    var body: some View {
        let subs = project.subtasks ?? []
        let at = PRPlan(subs, phases: project.phases ?? [], repo: store.planRepo).phaseOf
        ScrollView(.horizontal) {
            HStack(spacing: 8) {
                chip("All phases", nil, subs)
                if at.values.contains(-1) { chip("Before the phases", -1, subs.filter { at[$0.key] == -1 }) }
                ForEach(Array((project.phases ?? []).enumerated()), id: \.element.id) { i, ph in
                    chip(ph.title, i, subs.filter { at[$0.key] == i })
                }
            }
        }
        .scrollIndicators(.never)
    }

    private func chip(_ title: String, _ n: Int?, _ steps: [Subtask]) -> some View {
        let on = store.planPhase == n
        let color = PhaseInk.of(n) ?? Shop.inkMuted
        let done = steps.filter { store.progress($0, in: project.subtasks ?? []).step == .merged }.count
        return Button { store.planPhase = on ? nil : n } label: {
            HStack(spacing: 7) {
                if let n, n >= 0 { PhaseTag(number: n) }
                Text(title).font(.ui(size: 12.5, weight: on ? .semibold : .medium)).foregroundStyle(Shop.ink)
                Text("\(done)/\(steps.count)").font(.ui(size: 12)).monospacedDigit().foregroundStyle(Shop.inkMuted)
            }
            .padding(.horizontal, 10).frame(height: 28)
            .background(color.opacity(on ? 0.3 : 0.08), in: RoundedRectangle(cornerRadius: Theme.r(6)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(6)).strokeBorder(color.opacity(on ? 1 : 0.4)))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(steps.isEmpty)
        .help(n == nil ? "Draw every phase" : "Draw only this phase")
        .accessibilityLabel("\(title), \(done) of \(steps.count) done")
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A phase's number on its colour.
struct PhaseTag: View {
    let number: Int

    var body: some View {
        Text("\(number + 1)").font(.ui(size: 11, weight: .bold)).monospacedDigit().foregroundStyle(Color.black.opacity(0.8))
            .frame(minWidth: 17, minHeight: 17)
            .background(PhaseInk.of(number) ?? Shop.inkMuted, in: RoundedRectangle(cornerRadius: 4))
            .accessibilityLabel("Phase \(number + 1)")
    }
}

/// How far the plan is: a bar with a piece per step, filling in as they're
/// built and finished.
struct PlanTally: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]

    var body: some View {
        let steps = subtasks.map { store.progress($0, in: subtasks) }.sorted { $0.step.rawValue > $1.step.rawValue }
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 3) {
                ForEach(Array(steps.enumerated()), id: \.offset) { _, p in
                    RoundedRectangle(cornerRadius: Theme.r(2)).fill(p.dashed ? Color.clear : p.color.opacity(p.quiet ? 0.45 : 1))
                        .overlay(RoundedRectangle(cornerRadius: Theme.r(2)).strokeBorder(p.color.opacity(p.dashed ? 0.6 : 0)))
                        .frame(maxWidth: 44).frame(height: 7)
                }
            }
            .accessibilityHidden(true)
            Text(Self.words(steps))
                .font(.ui(size: 12.5)).foregroundStyle(Shop.ink)
        }
    }
}

extension PlanTally {
    static func words(_ steps: [PRProgress]) -> String {
        let merged = steps.filter { $0.step == .merged }.count
        let open = steps.filter { $0.step == .open || $0.step == .ready }.count
        let building = steps.filter { $0.step == .building }.count
        let proposed = steps.filter { $0.step == .planned }.count
        return [(merged, "done"), (open, "with a PR open"), (building, "being built"), (steps.count - merged - open - building - proposed, "to come"), (proposed, "proposed")]
            .filter { $0.0 > 0 }.map { "\($0.0) \($0.1)" }.joined(separator: ", ")
    }
}

/// What the lines mean, when both kinds are drawn.
struct PlanLegend: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]

    var body: some View {
        let pairs = subtasks.flatMap { t in (t.dependsOn ?? []).compactMap { k in subtasks.first { $0.key == k }.map { store.planRepo($0) == store.planRepo(t) } } }
        if !pairs.isEmpty {
            HStack(spacing: 18) {
                if pairs.contains(true) { item([], "Stacks on: starts as soon as that PR is open") }
                if pairs.contains(false) { item([4, 3], "After: another repo, starts when that one is ready to try or merged") }
            }
            .font(.ui(size: 11.5)).foregroundStyle(Shop.inkMuted)
        }
    }

    private func item(_ dash: [CGFloat], _ text: String) -> some View {
        HStack(spacing: 7) {
            Path { $0.move(to: CGPoint(x: 0, y: 4)); $0.addLine(to: CGPoint(x: 26, y: 4)) }
                .stroke(Shop.ink, style: StrokeStyle(lineWidth: 1.5, dash: dash)).frame(width: 26, height: 8)
            Text(text)
        }
    }
}

/// A project's steps, planned and real: phase after phase, a lane per repo
/// under its main branch, left to right in the order they can start. One
/// you haven't approved is dashed; it turns blue while it's built and green
/// once it's done. One an
/// agent is on is bigger, and shows what it's doing. Fills the space it's
/// given, to pan and zoom in.
struct PRPlanView: View {
    @Environment(AppStore.self) private var store
    let project: Project
    /// Every step opens beside the plan, not its agent.
    var reading = false
    /// The one phase to draw, from 0.
    var only: Int?
    private var all: [Subtask] { project.subtasks ?? [] }
    @State private var over: String?
    @State private var control = ZoomControl()

    private var gap: CGFloat { 24 }
    private var bigHigh: CGFloat { 222 }
    private var rowGap: CGFloat { 12 }
    private var header: CGFloat { 28 }
    private var laneGap: CGFloat { 18 }
    private var phaseGap: CGFloat { 34 }
    private var bandHigh: CGFloat { 88 }

    var body: some View {
        let whole = PRPlan(all, phases: project.phases ?? [], repo: store.planRepo)
        let picked = only == nil ? all : all.filter { whole.phaseOf[$0.key] == only }
        // The plan may lose the phase while it's picked.
        let subtasks = picked.isEmpty ? all : picked
        let plan = picked.count == all.count ? whole : PRPlan(subtasks, phases: project.phases ?? [], repo: store.planRepo)
        let big = Set(subtasks.filter { store.onIt($0) != nil }.map(\.key))
        let tops = laneTops(plan, big)
        GeometryReader { geo in
            let margin: CGFloat = 24
            let widths = columnWidths(plan, big, geo.size.width - margin * 2)
            let xs = lefts(plan, widths)
            let full = (xs.last ?? 0) + (widths.last ?? 0) + gap
            let high = total(plan, big)
            let place = frames(plan, big, tops, widths, xs)
            let now = subtasks.first { store.progress($0, in: all).needsYou && place[$0.key] != nil }?.key
                ?? big.min { place[$0]?.minX ?? 0 < place[$1]?.minX ?? 0 }
            ZoomCanvas(size: CGSize(width: full + margin * 2, height: high + margin * 2),
                       focus: now.flatMap { place[$0] }?.offsetBy(dx: margin, dy: margin), control: control) {
                ZStack(alignment: .topLeading) {
                    ForEach(plan.spans) { s in
                        let x = xs[s.from] - gap, end = xs[s.to - 1] + widths[s.to - 1]
                        PhaseBand(span: s, project: project, width: end - x, height: high, band: bandHigh).offset(x: x)
                    }
                    ForEach(Array(plan.lanes.enumerated()), id: \.element.id) { i, lane in
                        trunk(lane, top: tops[i], width: full, place)
                    }
                    ForEach(subtasks) { t in
                        ForEach(t.dependsOn ?? [], id: \.self) { d in
                            if let a = place[d], let b = place[t.key], let from = subtasks.first(where: { $0.key == d }) {
                                let same = store.planRepo(from) == store.planRepo(t)
                                let hot = over == d || over == t.key
                                edge(a, b).stroke(hot ? Shop.ink : Shop.inkMuted.opacity(0.7),
                                                  style: StrokeStyle(lineWidth: hot ? 2.25 : 1.5, dash: same ? [] : [4, 3]))
                            }
                        }
                    }
                    ForEach(subtasks) { t in
                        if let f = place[t.key] {
                            PRNode(subtask: t, all: all, phase: plan.phaseOf[t.key], big: big.contains(t.key), narrow: f.width < 160, reading: reading)
                                .frame(width: f.width, height: f.height)
                                .onHover { over = $0 ? t.key : (over == t.key ? nil : over) }
                                .offset(x: f.minX, y: f.minY)
                        }
                    }
                }
                .frame(width: full, height: high, alignment: .topLeading)
                .padding(margin)
                .environment(store)
            }
        }
        .overlay(alignment: .bottomTrailing) { zoomButtons.padding(12) }
    }

    private var zoomButtons: some View {
        HStack(spacing: 2) {
            zoomButton("minus", "Zoom out") { control.zoom(by: 1 / 1.3) }
            Text("\(Int((control.zoom * 100).rounded()))%").font(.ui(size: 12)).monospacedDigit().frame(width: 42)
            zoomButton("plus", "Zoom in") { control.zoom(by: 1.3) }
            zoomButton("arrow.up.left.and.arrow.down.right", "See the whole sheet") { control.fit() }
        }
        .foregroundStyle(Shop.ink)
        .padding(4)
        .background(Shop.paper, in: RoundedRectangle(cornerRadius: Theme.r(6)))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(6)).strokeBorder(Shop.inkMuted.opacity(0.5)))
    }

    private func zoomButton(_ symbol: String, _ name: String, _ act: @escaping () -> Void) -> some View {
        Button(action: act) { Image(systemName: symbol).font(.ui(size: 12, weight: .semibold)).frame(width: 28, height: 26).contentShape(Rectangle()) }
            .buttonStyle(.plain).help(name).accessibilityLabel(name)
    }

    private func rowHeights(_ l: PRPlan.Lane, _ big: Set<String>) -> [CGFloat] {
        (0..<l.rows).map { r in l.nodes.contains { $0.row == r && big.contains($0.id) } ? bigHigh : 88 }
    }

    /// The columns share the width, the ones with an agent at work taking more.
    private func columnWidths(_ p: PRPlan, _ big: Set<String>, _ space: CGFloat) -> [CGFloat] {
        let busy = Set(p.lanes.flatMap(\.nodes).filter { big.contains($0.id) }.map(\.column))
        let parts = (0..<max(p.columns, 1)).map { busy.contains($0) ? 1.6 : 1.0 }
        let gaps = gap * CGFloat(parts.count + 1) + phaseGap * CGFloat(max(p.spans.count - 1, 0))
        let part = (space - gaps) / parts.reduce(0, +)
        return parts.map { w in
            w > 1 ? min(380, max(250, part * w)) : min(250, max(p.spans.isEmpty ? 112 : 168, part))
        }
    }

    /// Where each column starts, with room between phases.
    private func lefts(_ p: PRPlan, _ widths: [CGFloat]) -> [CGFloat] {
        let starts = Set(p.spans.dropFirst().map(\.from))
        var x = gap
        return widths.indices.map { c in
            if c > 0 { x += widths[c - 1] + gap + (starts.contains(c) ? phaseGap : 0) }
            return x
        }
    }

    private func laneHeight(_ l: PRPlan.Lane, _ big: Set<String>) -> CGFloat {
        header + rowHeights(l, big).reduce(0, +) + CGFloat(l.rows - 1) * rowGap
    }

    private func laneTops(_ p: PRPlan, _ big: Set<String>) -> [CGFloat] {
        var y: CGFloat = p.spans.isEmpty ? 0 : bandHigh + 14
        return p.lanes.map { l in
            defer { y += laneHeight(l, big) + laneGap }
            return y
        }
    }

    private func total(_ p: PRPlan, _ big: Set<String>) -> CGFloat {
        (p.spans.isEmpty ? 0 : bandHigh + 14 + 10) + p.lanes.reduce(0) { $0 + laneHeight($1, big) } + laneGap * CGFloat(max(p.lanes.count - 1, 0))
    }

    private func frames(_ p: PRPlan, _ big: Set<String>, _ tops: [CGFloat], _ widths: [CGFloat], _ xs: [CGFloat]) -> [String: CGRect] {
        var out: [String: CGRect] = [:]
        for (i, l) in p.lanes.enumerated() {
            let rows = rowHeights(l, big)
            for n in l.nodes {
                let x = xs[n.column]
                let y = tops[i] + header + rows[..<n.row].reduce(0) { $0 + $1 + rowGap }
                out[n.id] = CGRect(x: x, y: y, width: widths[n.column], height: big.contains(n.id) ? bigHigh : 88)
            }
        }
        return out
    }

    /// The repo's main branch along the top of its lane, and a branch down
    /// to each PR that stacks on no other.
    private func trunk(_ lane: PRPlan.Lane, top: CGFloat, width: CGFloat, _ place: [String: CGRect]) -> some View {
        let y = top + 19
        let mine = Set(lane.nodes.map(\.id))
        let roots = lane.nodes.filter { mine.isDisjoint(with: $0.subtask.dependsOn ?? []) }.compactMap { place[$0.id] }
        let end = roots.map(\.minX).max() ?? gap
        return ZStack(alignment: .topLeading) {
            Path { p in
                p.move(to: CGPoint(x: 0, y: y))
                p.addLine(to: CGPoint(x: end - gap * 0.62, y: y))
                for r in roots {
                    let x = r.minX - gap * 0.62
                    p.move(to: CGPoint(x: x, y: y))
                    p.addLine(to: CGPoint(x: x, y: r.midY))
                    p.addLine(to: CGPoint(x: r.minX, y: r.midY))
                }
            }
            .stroke(Shop.inkMuted.opacity(0.55), lineWidth: 1.5)
            Rectangle().fill(Shop.ink).frame(width: 7, height: 7).offset(x: 0, y: y - 3.5)
            Text(lane.repo).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Shop.ink)
                .offset(x: 12, y: top)
        }
    }

    private func edge(_ a: CGRect, _ b: CGRect) -> Path {
        Path { p in
            let s = CGPoint(x: a.maxX, y: a.midY), e = CGPoint(x: b.minX, y: b.midY)
            p.move(to: s)
            let turn = e.x - gap * 0.4
            if s.y == e.y { p.addLine(to: e) } else {
                p.addLine(to: CGPoint(x: turn, y: s.y))
                p.addLine(to: CGPoint(x: turn, y: e.y))
                p.addLine(to: e)
            }
        }
    }
}

/// A plan from far away: a block per PR, named where there's room, the ones
/// that want a look filled in. Fits whatever space it's given.
struct PRPlanMap: View {
    @Environment(AppStore.self) private var store
    let project: Project
    private var subtasks: [Subtask] { project.subtasks ?? [] }

    var body: some View {
        let plan = PRPlan(subtasks, phases: project.phases ?? [], repo: store.planRepo)
        let look = Dictionary(subtasks.map { t in (t.key, (store.progress(t, in: subtasks), store.onIt(t)?.isWorking == true)) }) { a, _ in a }
        Canvas { ctx, size in
            let rows = CGFloat(plan.lanes.reduce(0) { $0 + $1.rows }), lanes = CGFloat(plan.lanes.count)
            guard rows > 0 else { return }
            let gap: CGFloat = 14, laneGap: CGFloat = 8
            let room: CGFloat = size.height - laneGap * (lanes - 1)
            let step: CGFloat = min(48, room / rows)
            let high = max(step * 0.76, 3)
            let columns = CGFloat(max(plan.columns, 1))
            let wide: CGFloat = min(170, (size.width - gap * (columns - 1)) / columns)
            var place: [String: CGRect] = [:]
            var y: CGFloat = 0
            for l in plan.lanes {
                for n in l.nodes {
                    let x: CGFloat = CGFloat(n.column) * (wide + gap)
                    place[n.id] = CGRect(x: x, y: y + CGFloat(n.row) * step, width: wide, height: high)
                }
                y += CGFloat(l.rows) * step + laneGap
            }
            var lines = Path()
            for t in subtasks {
                for d in t.dependsOn ?? [] {
                    guard let a = place[d], let b = place[t.key] else { continue }
                    let turn = b.minX - gap / 2
                    lines.move(to: CGPoint(x: a.maxX, y: a.midY))
                    lines.addLine(to: CGPoint(x: turn, y: a.midY))
                    lines.addLine(to: CGPoint(x: turn, y: b.midY))
                    lines.addLine(to: CGPoint(x: b.minX, y: b.midY))
                }
            }
            ctx.stroke(lines, with: .color(Shop.inkMuted.opacity(0.4)), lineWidth: 1)
            for s in plan.spans.dropFirst() {
                let x = CGFloat(s.from) * (wide + gap) - gap / 2
                ctx.stroke(Path { $0.move(to: CGPoint(x: x, y: 0)); $0.addLine(to: CGPoint(x: x, y: size.height)) },
                           with: .color(Shop.inkMuted.opacity(0.55)), style: StrokeStyle(lineWidth: 1, dash: [2, 3]))
            }
            for t in subtasks {
                guard let r = place[t.key], let (p, working) = look[t.key] else { continue }
                let box = Path(roundedRect: r.insetBy(dx: 0.75, dy: 0.75), cornerRadius: 2)
                let ink = PhaseInk.of(plan.phaseOf[t.key])
                let color = working && !p.needsYou ? PRProgress.buildInk : p.quiet ? ink ?? p.color : p.color
                ctx.fill(box, with: .color(Shop.paper))
                let solid = p.needsYou || p.stuck || p.stopped || working || p.step == .merged
                if !p.quiet { ctx.fill(box, with: .color(color.opacity(solid ? 1 : 0.3))) } else if ink != nil { ctx.fill(box, with: .color(color.opacity(0.22))) }
                let dash: [CGFloat] = p.dashed ? [3, 2] : []
                ctx.stroke(box, with: .color(color.opacity(p.quiet ? 0.6 : 1)), style: StrokeStyle(lineWidth: 1.25, dash: dash))
                if let ink { ctx.fill(Path(CGRect(x: r.minX, y: r.minY, width: 4, height: r.height)), with: .color(ink)) }
                if r.width >= 52, r.height >= 15 {
                    let tight = r.width < 80
                    let lines = r.height >= 31 ? 2 : 1
                    let name = Text(store.planTitle(t)).font(.ui(size: tight ? 9.5 : 10.5, weight: solid ? .semibold : .medium))
                        .foregroundStyle(solid ? Color.black.opacity(0.85) : p.quiet ? Shop.inkMuted : Shop.ink)
                    let words = ctx.resolve(name)
                    let space = r.insetBy(dx: tight ? 6 : 8, dy: 0)
                    let high = min(words.measure(in: CGSize(width: space.width, height: 13.5 * CGFloat(lines))).height, r.height)
                    ctx.draw(words, in: CGRect(x: space.minX, y: r.midY - high / 2, width: space.width, height: high))
                }
            }
        }
        .accessibilityHidden(true)
    }
}

/// One step of the plan.
struct PRNode: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let all: [Subtask]
    /// Its phase, from 0, which colours it.
    var phase: Int?
    var big = false
    /// No room for its key beside its number.
    var narrow = false
    /// Opens beside the plan rather than on its agent.
    var reading = false
    @State private var hover = false

    var body: some View {
        let name = store.planTitle(subtask)
        let p = store.progress(subtask, in: all)
        let pr = store.planPR(subtask)
        let on = big ? store.onIt(subtask) : nil
        let lit = on?.isWorking == true && !p.needsYou
        let calls = p.needsYou
        let ink = PhaseInk.of(phase)
        // Nobody on it yet: its phase is all there is to show.
        let edge = lit ? PRProgress.buildInk : p.quiet ? ink ?? p.color : p.color
        Button(action: open) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 5) {
                    // As text, icons stay sharp when the sheet is zoomed.
                    Text(Image(systemName: lit ? "lamp.desk.fill" : p.symbol)).font(.ui(size: lit ? 13 : 11, weight: .semibold)).foregroundStyle(lit ? PRProgress.buildInk : p.color)
                    if let agent = store.planAgent(subtask)?.agentName.nonEmpty {
                        let who = Text(verbatim: agent).font(.ui(size: 12, weight: .semibold)).foregroundStyle(Shop.ink).lineLimit(1)
                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 6) { who; Text(subtask.key).font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(Shop.inkMuted).lineLimit(1) }.fixedSize()
                            who
                        }
                    } else if !narrow || pr == nil { Text(subtask.key).font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(Shop.inkMuted).lineLimit(1) }
                    Spacer(minLength: 0)
                    // Room for the link on top.
                    if let pr { Text(verbatim: "#\(pr.number) ↗").font(.ui(size: 11, weight: .medium, design: .monospaced)).fixedSize().hidden() }
                }
                // The name mustn't cost the title its second line in a small box.
                .frame(height: big ? nil : 13)
                Text(name).font(.ui(size: big ? 14 : 12.5, weight: big ? .semibold : .medium)).foregroundStyle(p.quiet ? Shop.inkMuted : Shop.ink)
                    .lineLimit(2).multilineTextAlignment(.leading).layoutPriority(1)
                if let on { doing(on, p) } else {
                    Spacer(minLength: 0)
                    Text(p.text).font(.ui(size: 11.5)).foregroundStyle(p.text == "Starts straight away" ? PRProgress.openInk : p.color).lineLimit(1).minimumScaleFactor(0.8)
                }
            }
            .padding(.leading, ink == nil ? 0 : 5)
            .padding(.horizontal, 10).padding(.vertical, 9)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background {
                Shop.paper
                p.fill
                if let ink, p.quiet { ink.opacity(0.2) }
                if lit { RadialGradient(colors: [PRProgress.buildInk.opacity(0.34), .clear], center: .topLeading, startRadius: 4, endRadius: 230) }
                if hover { Color.white.opacity(0.08) }
            }
            .overlay(alignment: .leading) { if let ink { Rectangle().fill(ink).frame(width: 6) } }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(4)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(4))
                .strokeBorder(edge.opacity(calls ? 0.35 : p.quiet ? 0.7 : 1), style: StrokeStyle(lineWidth: p.dashed ? 1 : 1.5, dash: p.dashed ? [4, 3] : [])))
            .overlay { if store.planPick == .step(subtask.key) { RoundedRectangle(cornerRadius: Theme.r(4)).strokeBorder(Color.white, lineWidth: 2) } }
            .overlay { if calls { BlinkRing(color: p.color, radius: Theme.r(4), wash: 0.3) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(Work.line(store.planAgent(subtask)?.agentName, name) + "\n" + p.text)
        .overlay(alignment: .topTrailing) {
            if let pr, let u = SafeURL.web(pr.url) { PRNumberLink(number: pr.number, url: u, color: p.color) }
        }
        .onHover { hover = $0 }
        .contextMenu { StepMenu(subtask: subtask) }
    }

    /// What its agent is doing, or needs from you.
    @ViewBuilder private func doing(_ w: Work, _ p: PRProgress) -> some View {
        let held = store.workshopProjects.heldUp(by: subtask.workId ?? "")
        Text(p.text + since).font(.ui(size: 12, weight: .medium)).foregroundStyle(p.color).lineLimit(1)
        if let needs = store.needs(w.id) {
            Text(needs.reason).font(.ui(size: 13)).foregroundStyle(Shop.ink).lineLimit(4).multilineTextAlignment(.leading)
        } else if store.stopped(w) != nil, let why = w.statusDetail.nonEmpty {
            Text((w.agentName.nonEmpty ?? "Its agent") + " " + why).font(.ui(size: 13)).foregroundStyle(Shop.ink).lineLimit(4).multilineTextAlignment(.leading)
        } else {
            // The paper is dark in light mode too.
            LiveLines(work: w).environment(\.colorScheme, .dark)
        }
        Spacer(minLength: 0)
        // The machine's name gets a line to itself, so it's never cut short.
        VStack(alignment: .leading, spacing: 2) {
            Text("\(Image(systemName: w.isBoxed ? "cloud" : "desktopcomputer"))  \(w.placeName)").lineLimit(1).truncationMode(.middle)
            HStack(spacing: 8) {
                if held > 0 { Text("\(held) wait\(held == 1 ? "s" : "") for this").foregroundStyle(Shop.ink) }
                Spacer(minLength: 4)
                if let usd = store.cost(of: w.id)?.usd, usd >= 0.01 { Text(CostFormat.usd(usd)).monospacedDigit() }
            }
            .lineLimit(1)
        }
        .font(.ui(size: 11.5)).foregroundStyle(Shop.inkMuted)
        .task(id: w.id) { await store.loadChat(w.id) }
    }

    private var since: String {
        guard let s = subtask.workId.flatMap({ store.stages.of($0)?.since }) else { return "" }
        return ", " + BoxRunView.span(Int64(Date().timeIntervalSince1970) - s)
    }

    private func open() {
        if reading || !subtask.isLinked && store.progress(subtask, in: all).quiet {
            if store.planPick == .step(subtask.key) { store.closePlanPick() } else { store.pickPlan(.step(subtask.key)) }
        } else if store.planAgent(subtask) != nil {
            store.openAgent(of: subtask)
        } else {
            store.pickPlan(.step(subtask.key))
        }
    }
}

/// A card's PR number, which opens it on GitHub; the card opens its task.
private struct PRNumberLink: View {
    let number: Int
    let url: URL
    let color: Color
    @State private var hover = false

    var body: some View {
        Button { NSWorkspace.shared.open(url) } label: {
            Text(verbatim: "#\(number) ↗").font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(color).underline(hover)
                .padding(.horizontal, 10).padding(.top, 9).padding(.bottom, 6)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help("Open on GitHub")
        .accessibilityLabel("Open PR \(number) on GitHub")
    }
}
