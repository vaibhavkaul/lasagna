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
    static let mergedInk = Color(hex: 0xC3A6FF)
    static let openInk = Color(hex: 0x6FD08C)
    static let buildInk = Color(hex: 0x8DB8FF)
    static let stuckInk = Color(hex: 0xFF8A80)

    var color: Color {
        if needsYou { return NeedsKind.amber }
        if stuck { return Self.stuckInk }
        return switch step {
        case .planned, .waiting: Shop.inkMuted
        case .building: Self.buildInk
        case .open, .ready: Self.openInk
        case .merged: Self.mergedInk
        }
    }

    var fill: Color {
        if stuck { return Self.stuckInk.opacity(0.12) }
        return switch step {
        case .planned, .waiting: Shop.paper
        case .building: Self.buildInk.opacity(0.14)
        case .open, .ready: Self.openInk.opacity(0.16)
        case .merged: Self.mergedInk.opacity(0.26)
        }
    }

    var symbol: String {
        switch step {
        case .planned, .waiting: "circle.dashed"
        case .building: "hammer.fill"
        case .open, .ready: "arrow.triangle.pull"
        case .merged: "checkmark.circle.fill"
        }
    }

    var dashed: Bool { step == .planned || step == .waiting }
}

/// How far the plan is: a bar with a piece per PR, filling in as they open
/// and merge.
struct PlanTally: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]

    var body: some View {
        let steps = subtasks.map { store.progress($0, in: subtasks) }.sorted { $0.step.rawValue > $1.step.rawValue }
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 3) {
                ForEach(Array(steps.enumerated()), id: \.offset) { _, p in
                    RoundedRectangle(cornerRadius: Theme.r(2)).fill(p.dashed ? Color.clear : p.color)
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
        return [(merged, "merged"), (open, "open"), (building, "being built"), (steps.count - merged - open - building, "to come")]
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

/// A project's PRs, planned and real: a lane per repo under its main
/// branch, left to right in the order they can start. A planned one is
/// dashed; it fills in when it's opened and again when it's merged. One an
/// agent is on is bigger, and shows what it's doing. Fills the space it's
/// given, to pan and zoom in.
struct PRPlanView: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]
    @State private var over: String?
    @State private var control = ZoomControl()

    private var gap: CGFloat { 24 }
    private var rowGap: CGFloat { 12 }
    private var header: CGFloat { 28 }
    private var laneGap: CGFloat { 18 }

    var body: some View {
        let plan = PRPlan(subtasks, repo: store.planRepo)
        let big = Set(subtasks.filter { store.onIt($0) != nil }.map(\.key))
        let tops = laneTops(plan, big)
        GeometryReader { geo in
            let margin: CGFloat = 24
            let widths = columnWidths(plan, big, geo.size.width - margin * 2)
            let full = widths.reduce(0) { $0 + $1 + gap }
            let high = total(plan, big)
            let place = frames(plan, big, tops, widths)
            let now = subtasks.first { store.progress($0, in: subtasks).needsYou && place[$0.key] != nil }?.key
                ?? big.min { place[$0]?.minX ?? 0 < place[$1]?.minX ?? 0 }
            ZoomCanvas(size: CGSize(width: full + margin * 2, height: high + margin * 2),
                       focus: now.flatMap { place[$0] }?.offsetBy(dx: margin, dy: margin), control: control) {
                ZStack(alignment: .topLeading) {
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
                            PRNode(subtask: t, all: subtasks, big: big.contains(t.key), narrow: f.width < 160)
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
        (0..<l.rows).map { r in l.nodes.contains { $0.row == r && big.contains($0.id) } ? 200 : 88 }
    }

    /// The columns share the width, the ones with an agent at work taking more.
    private func columnWidths(_ p: PRPlan, _ big: Set<String>, _ space: CGFloat) -> [CGFloat] {
        let busy = Set(p.lanes.flatMap(\.nodes).filter { big.contains($0.id) }.map(\.column))
        let parts = (0..<max(p.columns, 1)).map { busy.contains($0) ? 1.6 : 1.0 }
        let part = (space - gap * CGFloat(parts.count)) / parts.reduce(0, +)
        return parts.map { w in
            w > 1 ? min(380, max(250, part * w)) : min(250, max(112, part))
        }
    }

    private func laneHeight(_ l: PRPlan.Lane, _ big: Set<String>) -> CGFloat {
        header + rowHeights(l, big).reduce(0, +) + CGFloat(l.rows - 1) * rowGap
    }

    private func laneTops(_ p: PRPlan, _ big: Set<String>) -> [CGFloat] {
        var y: CGFloat = 0
        return p.lanes.map { l in
            defer { y += laneHeight(l, big) + laneGap }
            return y
        }
    }

    private func total(_ p: PRPlan, _ big: Set<String>) -> CGFloat {
        p.lanes.reduce(0) { $0 + laneHeight($1, big) } + laneGap * CGFloat(max(p.lanes.count - 1, 0))
    }

    private func frames(_ p: PRPlan, _ big: Set<String>, _ tops: [CGFloat], _ widths: [CGFloat]) -> [String: CGRect] {
        var out: [String: CGRect] = [:]
        for (i, l) in p.lanes.enumerated() {
            let rows = rowHeights(l, big)
            for n in l.nodes {
                let x = gap + widths[..<n.column].reduce(0) { $0 + $1 + gap }
                let y = tops[i] + header + rows[..<n.row].reduce(0) { $0 + $1 + rowGap }
                out[n.id] = CGRect(x: x, y: y, width: widths[n.column], height: big.contains(n.id) ? 200 : 88)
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

/// A plan from far away: a block per PR with no words, the ones that want
/// a look filled in. Fits whatever space it's given.
struct PRPlanMap: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]

    var body: some View {
        let plan = PRPlan(subtasks, repo: store.planRepo)
        let look = Dictionary(subtasks.map { t in (t.key, (store.progress(t, in: subtasks), store.onIt(t)?.isWorking == true)) }) { a, _ in a }
        Canvas { ctx, size in
            let rows = CGFloat(plan.lanes.reduce(0) { $0 + $1.rows }), lanes = CGFloat(plan.lanes.count)
            guard rows > 0 else { return }
            let gap: CGFloat = 12, laneGap: CGFloat = 5
            let room: CGFloat = size.height - laneGap * (lanes - 1)
            let step: CGFloat = min(26, room / rows)
            let high = max(step * 0.76, 3)
            let columns = CGFloat(max(plan.columns, 1))
            let wide: CGFloat = min(64, (size.width - gap * (columns - 1)) / columns)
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
            for t in subtasks {
                guard let r = place[t.key], let (p, working) = look[t.key] else { continue }
                let box = Path(roundedRect: r.insetBy(dx: 0.75, dy: 0.75), cornerRadius: 2)
                let color = working && !p.needsYou ? PRProgress.buildInk : p.color
                ctx.fill(box, with: .color(Shop.paper))
                let solid = p.needsYou || p.stuck || working
                if !p.dashed { ctx.fill(box, with: .color(color.opacity(solid ? 1 : 0.3))) }
                let dash: [CGFloat] = p.dashed ? [3, 2] : []
                ctx.stroke(box, with: .color(color.opacity(p.dashed ? 0.6 : 1)), style: StrokeStyle(lineWidth: 1.25, dash: dash))
            }
        }
        .accessibilityHidden(true)
    }
}

/// One PR of the plan.
struct PRNode: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let all: [Subtask]
    var big = false
    /// No room for its key beside its number.
    var narrow = false
    @State private var hover = false
    @State private var reading = false

    var body: some View {
        let name = store.planTitle(subtask)
        let p = store.progress(subtask, in: all)
        let pr = store.planPR(subtask)
        let on = big ? store.onIt(subtask) : nil
        let lit = on?.isWorking == true && !p.needsYou
        Button(action: open) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 5) {
                    Image(systemName: lit ? "lamp.desk.fill" : p.symbol).font(.ui(size: lit ? 13 : 11, weight: .semibold)).foregroundStyle(lit ? Shop.lamp : p.color)
                    if !narrow || pr == nil { Text(subtask.key).font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(Shop.inkMuted).lineLimit(1) }
                    Spacer(minLength: 0)
                    // Room for the link on top.
                    if let pr { Text(verbatim: "#\(pr.number) ↗").font(.ui(size: 11, weight: .medium, design: .monospaced)).hidden() }
                }
                Text(name).font(.ui(size: big ? 14 : 12.5, weight: big ? .semibold : .medium)).foregroundStyle(p.dashed ? Shop.inkMuted : Shop.ink)
                    .lineLimit(2).multilineTextAlignment(.leading)
                if let on { doing(on, p) } else {
                    Spacer(minLength: 0)
                    Text(p.text).font(.ui(size: 11.5)).foregroundStyle(p.text == "Starts straight away" ? PRProgress.openInk : p.color).lineLimit(1).minimumScaleFactor(0.8)
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 9)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background {
                Shop.paper
                p.fill
                if lit { RadialGradient(colors: [Shop.lamp.opacity(0.28), .clear], center: .topLeading, startRadius: 4, endRadius: 230) }
                if hover { Color.white.opacity(0.08) }
            }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(4)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(4))
                .strokeBorder((lit ? Shop.lamp : p.color).opacity(p.dashed ? 0.7 : 1), style: StrokeStyle(lineWidth: p.dashed ? 1 : 1.5, dash: p.dashed ? [4, 3] : [])))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(name + "\n" + p.text)
        .overlay(alignment: .topTrailing) {
            if let pr, let u = SafeURL.web(pr.url) { PRNumberLink(number: pr.number, url: u, color: p.color) }
        }
        .onHover { hover = $0 }
        .contextMenu {
            if let pr, let u = SafeURL.web(pr.url) { Button("Open PR #\(String(pr.number))") { NSWorkspace.shared.open(u) } }
        }
        .popover(isPresented: $reading, arrowEdge: .bottom) { ProposedPR(subtask: subtask, progress: p) }
    }

    /// What its agent is doing, or needs from you.
    @ViewBuilder private func doing(_ w: Work, _ p: PRProgress) -> some View {
        let held = store.workshopProjects.heldUp(by: subtask.workId ?? "")
        Text(p.text + since).font(.ui(size: 12, weight: .medium)).foregroundStyle(p.color).lineLimit(1)
        if let needs = store.needs(w.id) {
            Text(needs.reason).font(.ui(size: 13)).foregroundStyle(Shop.ink).lineLimit(4).multilineTextAlignment(.leading)
        } else {
            // The paper is dark in light mode too.
            LiveLines(work: w).environment(\.colorScheme, .dark)
        }
        Spacer(minLength: 0)
        HStack(spacing: 8) {
            let boxed = w.buildBox?.id.isEmpty == false
            Label(boxed ? "Cloud box" : w.node.nonEmpty ?? "This Mac", systemImage: boxed ? "cloud" : "desktopcomputer").lineLimit(1)
            Spacer(minLength: 4)
            if held > 0 { Text("\(held) wait\(held == 1 ? "s" : "") for this").foregroundStyle(Shop.lamp).fixedSize() }
            if let usd = store.cost(of: w.id)?.usd, usd >= 0.01 { Text(CostFormat.usd(usd)).monospacedDigit().fixedSize() }
        }
        .font(.ui(size: 11.5)).foregroundStyle(Shop.inkMuted)
        .task(id: w.id) { await store.loadChat(w.id) }
    }

    private var since: String {
        guard let s = subtask.workId.flatMap({ store.stages.of($0)?.since }) else { return "" }
        return ", " + BoxRunView.span(Int64(Date().timeIntervalSince1970) - s)
    }

    private func open() {
        if subtask.isProposed && !subtask.isLinked {
            reading = true
        } else if let id = subtask.workId, store.work(id) != nil {
            if subtask.isLinked { store.select(id) } else { store.boardDetail = id }
        } else if let url = subtask.pr, let u = SafeURL.web(url) {
            NSWorkspace.shared.open(u)
        }
    }
}

/// What a proposed PR is, before anyone builds it.
struct ProposedPR: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let progress: PRProgress

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                Text(subtask.title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Text(store.planRepo(subtask) + (subtask.heavy == true ? ", on a cloud box" : ""))
                    .font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.muted)
                VStack(alignment: .leading, spacing: 3) {
                    Text(progress.text).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    if let why = subtask.why, !why.isEmpty, subtask.dependsOn?.isEmpty == false {
                        Text("Because it needs: " + why).font(.ui(size: 12.5)).foregroundStyle(Palette.text2)
                    }
                }
                if let b = subtask.brief, !b.isEmpty {
                    Divider()
                    Markdown(MarkdownCache.content(b)).markdownTheme(.lasagna).textSelection(.enabled)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(width: 400).frame(minHeight: 160, maxHeight: 420)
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

/// The plan's PRs in the order they can start, in words.
struct PlanList: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]

    var body: some View {
        let order = PRPlan(subtasks, repo: store.planRepo).lanes.flatMap(\.nodes).sorted { ($0.column, $0.id) < ($1.column, $1.id) }.map(\.subtask)
        VStack(spacing: 0) {
            ForEach(Array(order.enumerated()), id: \.element.id) { i, t in
                if i > 0 { Divider() }
                PlanRow(subtask: t, all: subtasks)
            }
        }
        .surface(Palette.card, radius: 10)
    }
}

private struct PlanRow: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let all: [Subtask]
    @State private var open = false

    var body: some View {
        let p = store.progress(subtask, in: all)
        let after = (subtask.dependsOn ?? []).joined(separator: ", ")
        VStack(alignment: .leading, spacing: 8) {
            Button { open.toggle() } label: {
                HStack(spacing: 10) {
                    Image(systemName: p.symbol).font(.ui(size: 12)).foregroundStyle(p.needsYou ? NeedsKind.amber : p.stuck ? Palette.danger : p.dashed ? Palette.faint : p.step == .building ? Palette.accent : Palette.success).frame(width: 16)
                    Text(store.planTitle(subtask)).font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                    Spacer(minLength: 8)
                    Text(p.text).font(.ui(size: 12.5)).foregroundStyle(p.needsYou ? NeedsKind.amber : Palette.muted).fixedSize()
                    Image(systemName: "chevron.right").font(.ui(size: 10, weight: .semibold)).foregroundStyle(Palette.faint).rotationEffect(.degrees(open ? 90 : 0))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if open {
                VStack(alignment: .leading, spacing: 8) {
                    Text(subtask.key + " in " + store.planRepo(subtask) + (after.isEmpty ? "" : ", after " + after)).foregroundStyle(Palette.muted)
                    if let why = subtask.why, !why.isEmpty { Text(why).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true) }
                    if let b = subtask.brief, !b.isEmpty { Markdown(MarkdownCache.content(b)).markdownTheme(.lasagna).textSelection(.enabled) }
                    HStack(spacing: 8) {
                        if let pr = store.planPR(subtask) { PRChip(pr: pr) }
                        if let id = subtask.workId, store.work(id) != nil {
                            Button("Open its agent") { if subtask.isLinked { store.select(id) } else { store.boardDetail = id } }.buttonStyle(LasagnaButton(kind: .quiet))
                        }
                    }
                }
                .font(.ui(size: 12.5)).padding(.leading, 26)
            }
        }
        .padding(.horizontal, 14).padding(.vertical, 11)
    }
}
