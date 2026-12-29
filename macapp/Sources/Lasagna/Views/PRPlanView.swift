import MarkdownUI
import SwiftUI

/// A sheet of blueprint paper.
struct Sheet<C: View>: View {
    @ViewBuilder var content: C

    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .background { Shop.paper; GridLines(step: 16, color: Shop.paperLine) }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(3)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(3)).strokeBorder(Shop.inkMuted.opacity(0.35)))
    }
}

/// The plan's colours on blueprint paper.
private extension PRProgress {
    static let mergedInk = Color(hex: 0xC3A6FF)
    static let openInk = Color(hex: 0x6FD08C)
    static let buildInk = Color(hex: 0x8DB8FF)

    var color: Color {
        if needsYou { return NeedsKind.amber }
        return switch step {
        case .planned, .waiting: Shop.inkMuted
        case .building: Self.buildInk
        case .open, .ready: Self.openInk
        case .merged: Self.mergedInk
        }
    }

    var fill: Color {
        switch step {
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
        let merged = steps.filter { $0.step == .merged }.count
        let open = steps.filter { $0.step == .open || $0.step == .ready }.count
        let building = steps.filter { $0.step == .building }.count
        let left = steps.count - merged - open - building
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 3) {
                ForEach(Array(steps.enumerated()), id: \.offset) { _, p in
                    RoundedRectangle(cornerRadius: Theme.r(2)).fill(p.dashed ? Color.clear : p.color)
                        .overlay(RoundedRectangle(cornerRadius: Theme.r(2)).strokeBorder(p.color.opacity(p.dashed ? 0.6 : 0)))
                        .frame(maxWidth: 44).frame(height: 7)
                }
            }
            .accessibilityHidden(true)
            Text([(merged, "merged"), (open, "open"), (building, "being built"), (left, "to come")]
                .filter { $0.0 > 0 }.map { "\($0.0) \($0.1)" }.joined(separator: ", "))
                .font(.ui(size: 12.5)).foregroundStyle(Shop.ink)
        }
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
/// dashed; it fills in when it's opened and again when it's merged.
struct PRPlanView: View {
    @Environment(AppStore.self) private var store
    let subtasks: [Subtask]
    var compact = false
    @State private var over: String?

    private var gap: CGFloat { compact ? 16 : 30 }
    private var rowGap: CGFloat { compact ? 6 : 12 }
    private var height: CGFloat { compact ? 40 : 94 }
    private var header: CGFloat { compact ? 20 : 28 }
    private var laneGap: CGFloat { compact ? 10 : 18 }

    var body: some View {
        let plan = PRPlan(subtasks, repo: store.planRepo)
        let n = CGFloat(max(plan.columns, 1))
        let tops = laneTops(plan)
        GeometryReader { geo in
            let width = min(compact ? 170 : 250, max(compact ? 84 : 132, (geo.size.width - gap * n) / n))
            let place = frames(plan, tops, width)
            ScrollView(.horizontal) {
                ZStack(alignment: .topLeading) {
                    ForEach(Array(plan.lanes.enumerated()), id: \.element.id) { i, lane in
                        trunk(lane, top: tops[i], width: n * (width + gap), place)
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
                            PRNode(subtask: t, all: subtasks, compact: compact)
                                .frame(width: f.width, height: f.height)
                                .onHover { over = $0 ? t.key : (over == t.key ? nil : over) }
                                .offset(x: f.minX, y: f.minY)
                        }
                    }
                }
                .frame(width: n * (width + gap), height: total(plan), alignment: .topLeading)
            }
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
        }
        .frame(height: total(plan) + 4)
    }

    private func laneHeight(_ l: PRPlan.Lane) -> CGFloat { header + CGFloat(l.rows) * height + CGFloat(l.rows - 1) * rowGap }

    private func laneTops(_ p: PRPlan) -> [CGFloat] {
        var y: CGFloat = 0
        return p.lanes.map { l in
            defer { y += laneHeight(l) + laneGap }
            return y
        }
    }

    private func total(_ p: PRPlan) -> CGFloat {
        p.lanes.reduce(0) { $0 + laneHeight($1) } + laneGap * CGFloat(max(p.lanes.count - 1, 0))
    }

    private func frames(_ p: PRPlan, _ tops: [CGFloat], _ w: CGFloat) -> [String: CGRect] {
        var out: [String: CGRect] = [:]
        for (i, l) in p.lanes.enumerated() {
            for n in l.nodes {
                out[n.id] = CGRect(x: gap + CGFloat(n.column) * (w + gap), y: tops[i] + header + CGFloat(n.row) * (height + rowGap), width: w, height: height)
            }
        }
        return out
    }

    /// The repo's main branch along the top of its lane, and a branch down
    /// to each PR that stacks on no other.
    private func trunk(_ lane: PRPlan.Lane, top: CGFloat, width: CGFloat, _ place: [String: CGRect]) -> some View {
        let y = top + (compact ? 14 : 19)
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
            Text(lane.repo).font(.ui(size: compact ? 10.5 : 12, weight: .medium, design: .monospaced)).foregroundStyle(Shop.ink)
                .offset(x: 12, y: top - (compact ? 2 : 0))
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

/// One PR of the plan.
struct PRNode: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let all: [Subtask]
    let compact: Bool
    @State private var hover = false
    @State private var reading = false

    var body: some View {
        let name = store.planTitle(subtask)
        let p = store.progress(subtask, in: all)
        let pr = store.planPR(subtask)
        Button(action: open) {
            VStack(alignment: .leading, spacing: compact ? 1 : 4) {
                HStack(spacing: 5) {
                    Image(systemName: p.symbol).font(.ui(size: compact ? 9 : 11, weight: .semibold)).foregroundStyle(p.color)
                    Text(subtask.key).font(.ui(size: compact ? 10 : 11, weight: .medium, design: .monospaced)).foregroundStyle(Shop.inkMuted).lineLimit(1)
                    Spacer(minLength: 0)
                    if !compact, let pr { Text(verbatim: "#\(pr.number)").font(.ui(size: 11, weight: .medium, design: .monospaced)).foregroundStyle(p.color) }
                }
                Text(name).font(.ui(size: compact ? 10.5 : 12.5, weight: .medium)).foregroundStyle(p.dashed ? Shop.inkMuted : Shop.ink)
                    .lineLimit(compact ? 1 : 2).multilineTextAlignment(.leading)
                if !compact {
                    Spacer(minLength: 0)
                    Text(p.text).font(.ui(size: 11.5)).foregroundStyle(p.text == "Starts straight away" ? PRProgress.openInk : p.color).lineLimit(1).minimumScaleFactor(0.8)
                }
            }
            .padding(.horizontal, compact ? 7 : 10).padding(.vertical, compact ? 5 : 9)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background { Shop.paper; p.fill; if hover { Color.white.opacity(0.08) } }
            .clipShape(RoundedRectangle(cornerRadius: Theme.r(4)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(4))
                .strokeBorder(p.color.opacity(p.dashed ? 0.7 : 1), style: StrokeStyle(lineWidth: p.dashed ? 1 : 1.5, dash: p.dashed ? [4, 3] : [])))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .help(name + "\n" + p.text)
        .contextMenu {
            if let pr, let u = SafeURL.web(pr.url) { Button("Open PR #\(String(pr.number))") { NSWorkspace.shared.open(u) } }
        }
        .popover(isPresented: $reading, arrowEdge: .bottom) { ProposedPR(subtask: subtask, progress: p) }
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
