import SwiftUI

/// The workshop's Setup tab: what agents can check on their own, per
/// repo, and the setups that would unblock the most tasks. Agents report
/// setups with repo_setup; a task that stops for a setup names the repo
/// and check it waits on.
struct SetupPage: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let grid = store.setupGrid()
        let next = store.nextSetups()
        HStack(alignment: .top, spacing: 22) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("What agents can check on their own")
                            .font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                        Text("The workshop is only as good as what agents can prove. A task they can't check stops in Needs you; it isn't failing. Each setup here is made once and used by every later task in that repo.")
                            .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    stats(grid)
                    if grid.repos.isEmpty {
                        Text("No repos yet. As agents work in a repo they report what they can check there: tests, CI, a local stack, test data, logins, a device and previews.")
                            .font(.ui(size: 12.5)).foregroundStyle(Palette.faint)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(14)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .surface(Palette.sidebar, radius: 14)
                    } else {
                        SetupGrid(grid: grid)
                    }
                }
                .padding(.bottom, 12)
            }
            .scrollIndicators(.automatic)
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text("Best next setups").font(.ui(size: 14, weight: .semibold))
                    Text("by tasks they'd unblock").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                ScrollView {
                    VStack(alignment: .leading, spacing: 10) {
                        if next.isEmpty {
                            Text("Nothing waits on a setup. When an agent builds something it can't check, the task stops here with what it needs.")
                                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        ForEach(Array(next.enumerated()), id: \.element.id) { i, s in
                            NextSetupCard(n: i + 1, setup: s)
                        }
                    }
                }
                .scrollIndicators(.never)
            }
            .frame(width: 360)
        }
        .padding(.horizontal, 24).padding(.vertical, 18)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }

    private func stats(_ grid: SetupGridModel) -> some View {
        let waiting = store.works.filter { store.needs($0.id)?.kind == .setup }.count
        let counted = grid.cells.values.filter { $0.state != .na }
        let ready = counted.filter { $0.state == .ready }.count
        let drafts = counted.filter { $0.state == .draft }.count
        return HStack(spacing: 12) {
            stat("\(waiting)", waiting == 1 ? "task waiting on a setup" : "tasks waiting on a setup",
                 color: waiting > 0 ? NeedsKind.amber : Palette.text)
            stat("\(ready) of \(counted.count)", "setups ready", color: ready > 0 ? Palette.success : Palette.text)
            stat("\(drafts)", drafts == 1 ? "draft waiting on you" : "drafts waiting on you",
                 color: drafts > 0 ? NeedsKind.amber : Palette.text)
        }
    }

    private func stat(_ value: String, _ label: String, color: Color) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(value).font(.ui(size: 22, weight: .bold)).foregroundStyle(color)
            Text(label).font(.ui(size: 12)).foregroundStyle(Palette.muted)
        }
        .padding(.horizontal, 14).padding(.vertical, 11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.sidebar, radius: 12)
    }
}

/// Every repo's checks, and the tasks waiting on each.
struct SetupGridModel {
    struct Cell {
        var state: SetupState
        var note: String
        var waiting: Int
    }
    var repos: [String]
    var cells: [String: Cell]

    static func key(_ repo: String, _ check: SetupCheck) -> String { repo + "\u{1}" + check.rawValue }
    func cell(_ repo: String, _ check: SetupCheck) -> Cell? { cells[Self.key(repo, check)] }
}

/// A setup worth doing next: what waits on it, and what's left.
struct NextSetup: Identifiable {
    var repo: String
    var check: SetupCheck?
    var state: SetupState?
    var note: String
    var waiting: [Work]
    var id: String { repo + "/" + (check?.rawValue ?? "") }
}

extension AppStore {
    /// The Setup tab's grid: the repos with a reported setup or an open
    /// task in them, those with setups first.
    func setupGrid() -> SetupGridModel {
        var cells: [String: SetupGridModel.Cell] = [:]
        for s in setups.setups ?? [] {
            guard let c = SetupCheck(rawValue: s.check) else { continue }
            cells[SetupGridModel.key(s.repo, c)] = .init(state: SetupState(rawValue: s.state) ?? .missing, note: s.note ?? "", waiting: 0)
        }
        for w in works {
            guard let t = stages.of(w.id), t.needs == NeedsKind.setup.rawValue,
                  let repo = t.setupRepo, !repo.isEmpty, let c = t.setupCheck.flatMap(SetupCheck.init) else { continue }
            let k = SetupGridModel.key(repo, c)
            cells[k, default: .init(state: .missing, note: "", waiting: 0)].waiting += 1
        }
        let reported = Set((setups.setups ?? []).map(\.repo))
            .union(works.compactMap { stages.of($0.id)?.setupRepo }.filter { !$0.isEmpty })
        let worked = Set(works.flatMap { ($0.repos ?? []).map(\.name) }).subtracting(reported)
        return SetupGridModel(repos: reported.sorted() + worked.sorted(), cells: cells)
    }

    /// The setups that would unblock the most tasks, then drafts that
    /// wait on you with no task stopped yet.
    func nextSetups() -> [NextSetup] {
        var groups: [String: NextSetup] = [:]
        let known = Dictionary((setups.setups ?? []).map { ($0.repo + "/" + $0.check, $0) }, uniquingKeysWith: { a, _ in a })
        for w in works {
            guard let t = stages.of(w.id), t.needs == NeedsKind.setup.rawValue else { continue }
            let repo = t.setupRepo ?? ""
            let check = t.setupCheck.flatMap(SetupCheck.init)
            let k = repo + "/" + (check?.rawValue ?? "")
            let s = known[k]
            groups[k, default: NextSetup(repo: repo, check: check, state: s.flatMap { SetupState(rawValue: $0.state) },
                                         note: s?.note ?? "", waiting: [])].waiting.append(w)
        }
        let blocking = groups.values.sorted { ($0.waiting.count, $1.id) > ($1.waiting.count, $0.id) }
        let drafts = (setups.setups ?? [])
            .filter { $0.state == SetupState.draft.rawValue && groups[$0.repo + "/" + $0.check] == nil }
            .map { NextSetup(repo: $0.repo, check: SetupCheck(rawValue: $0.check), state: .draft, note: $0.note ?? "", waiting: []) }
        return blocking + drafts
    }

    /// Sets a repo's check by hand from the grid.
    func setSetup(_ repo: String, _ check: SetupCheck, _ state: SetupState, note: String) {
        run {
            self.setups = try await self.client.setSetup(SetRepoSetupRequest(repo: repo, check: check.rawValue, state: state.rawValue, note: note))
        }
    }
}

/// The repos-by-checks grid.
struct SetupGrid: View {
    @Environment(AppStore.self) private var store
    let grid: SetupGridModel

    var body: some View {
        Grid(alignment: .leading, horizontalSpacing: 6, verticalSpacing: 6) {
            GridRow {
                Color.clear.frame(width: 150, height: 1)
                ForEach(SetupCheck.allCases) { c in
                    Text(c.title).font(.ui(size: 11.5)).foregroundStyle(Palette.muted).lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            ForEach(grid.repos, id: \.self) { repo in
                GridRow {
                    Text(repo).font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.text2)
                        .lineLimit(1).truncationMode(.middle)
                        .frame(width: 150, alignment: .leading)
                        .help(repo)
                    ForEach(SetupCheck.allCases) { c in
                        SetupCellView(repo: repo, check: c, cell: grid.cell(repo, c))
                    }
                }
            }
        }
        .padding(14)
        .surface(Palette.sidebar, radius: 14)
    }
}

/// One repo's check: Ready, Needs you (a draft), Missing (with the tasks
/// waiting on it), n/a, or not reported yet. Right-click to set it.
struct SetupCellView: View {
    @Environment(AppStore.self) private var store
    let repo: String
    let check: SetupCheck
    let cell: SetupGridModel.Cell?

    var body: some View {
        let (title, sub, fg, bg, stroke, dashed) = look
        VStack(alignment: .leading, spacing: 2) {
            Text(title).font(.ui(size: 12, weight: .semibold)).foregroundStyle(fg).lineLimit(1)
            if !sub.isEmpty {
                Text(sub).font(.ui(size: 10.5)).foregroundStyle(fg.opacity(0.75)).lineLimit(2)
            }
        }
        .padding(.horizontal, 9).padding(.vertical, 7)
        .frame(maxWidth: .infinity, minHeight: 44, maxHeight: .infinity, alignment: .topLeading)
        .background(bg, in: RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8)
            .strokeBorder(stroke, style: StrokeStyle(lineWidth: 1, dash: dashed ? [3, 3] : [])))
        .help(cell?.note.isEmpty == false ? cell!.note : "\(check.title) in \(repo)")
        .contextMenu {
            Button("Ready") { store.setSetup(repo, check, .ready, note: cell?.note ?? "") }
            Button("Needs you (draft)") { store.setSetup(repo, check, .draft, note: cell?.note ?? "") }
            Button("Missing") { store.setSetup(repo, check, .missing, note: cell?.note ?? "") }
            Button("Not needed") { store.setSetup(repo, check, .na, note: cell?.note ?? "") }
        }
    }

    private var look: (String, String, Color, Color, Color, Bool) {
        let amber = NeedsKind.amber
        guard let cell else { return ("Not checked", "", Palette.faint, .clear, Palette.border, true) }
        let waits = cell.waiting > 0 ? "\(cell.waiting) waiting" : ""
        switch cell.state {
        case .ready: return ("Ready", firstLine(cell.note), Palette.success, Palette.success.opacity(0.1), Palette.success.opacity(0.25), false)
        case .draft: return ("Needs you", waits.isEmpty ? "agent drafted" : waits, amber, amber.opacity(0.08), amber.opacity(0.5), true)
        case .missing where cell.waiting > 0: return ("Missing", waits, amber, amber.opacity(0.14), amber.opacity(0.7), false)
        case .missing: return ("Missing", "nothing waits", Palette.muted, .clear, Palette.border, true)
        case .na: return ("n/a", "", Palette.faint.opacity(0.6), .clear, .clear, false)
        }
    }

    private func firstLine(_ s: String) -> String {
        String(s.split(separator: "\n").first ?? "")
    }
}

/// A setup worth doing next: the tasks it unblocks and what's left.
struct NextSetupCard: View {
    @Environment(AppStore.self) private var store
    let n: Int
    let setup: NextSetup

    var body: some View {
        let hot = !setup.waiting.isEmpty
        let amber = NeedsKind.amber
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 8) {
                Text("\(n)").font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted)
                Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    .lineLimit(2)
                Spacer(minLength: 4)
                Text(hot ? "\(setup.waiting.count) waiting" : "draft")
                    .font(.ui(size: 11, weight: .semibold))
                    .foregroundStyle(hot ? Color.black.opacity(0.85) : Palette.text2)
                    .padding(.horizontal, 8).padding(.vertical, 2)
                    .background(hot ? amber : Palette.raised, in: Capsule())
            }
            if !setup.note.isEmpty {
                Text(setup.note).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ForEach(setup.waiting.prefix(3)) { w in
                Button { store.boardDetail = w.id; store.workshopTab = .board } label: {
                    VStack(alignment: .leading, spacing: 1) {
                        Text.agent(w.agentName, w.summary).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                        if let r = store.needs(w.id)?.reason, !r.isEmpty {
                            Text(r).font(.ui(size: 11.5)).foregroundStyle(Palette.muted).lineLimit(2)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Open this task")
            }
            if setup.waiting.count > 3 {
                Text("and \(setup.waiting.count - 3) more").font(.ui(size: 11.5)).foregroundStyle(Palette.faint)
            }
        }
        .padding(12)
        .background(hot ? amber.opacity(0.08) : Palette.sidebar, in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(hot ? amber.opacity(0.5) : Palette.border))
    }

    private var title: String {
        let what = setup.check?.title ?? "A setup"
        return setup.repo.isEmpty ? what : "\(what) in \(setup.repo)"
    }
}
