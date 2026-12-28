import SwiftUI

/// One project as the Projects tab shows it: an area and its tasks, or the
/// tasks in no area.
struct ProjectModel: Identifiable {
    var id: String // area id, "" for no area
    var name: String
    var color: Color
    var works: [Work]
}

extension AppStore {
    /// Every area with its tasks, then the tasks in no area if there are any.
    func projects() -> [ProjectModel] {
        var byArea: [String: [Work]] = [:]
        for w in works {
            byArea[areas.area(of: w.id) ?? "", default: []].append(w)
        }
        var out = areas.list.map { a in
            ProjectModel(id: a.id, name: a.name, color: AreaColor.color(a.color), works: byArea[a.id] ?? [])
        }
        if let none = byArea[""], !none.isEmpty {
            out.append(ProjectModel(id: "", name: "No area", color: Palette.faint, works: none))
        }
        return out
    }

    func doneCount(_ p: ProjectModel) -> Int {
        p.works.filter { boardStage($0) == .done }.count
    }

    /// Where a project is: the earliest stage any open task is in, or Done.
    func projectStage(_ p: ProjectModel) -> BoardStage? {
        if p.works.isEmpty { return nil }
        let open = p.works.map(boardStage).filter { $0 != .done }
        return open.min { BoardStage.allCases.firstIndex(of: $0)! < BoardStage.allCases.firstIndex(of: $1)! } ?? .done
    }

    func projectCost(_ p: ProjectModel) -> Double {
        p.works.reduce(0) { $0 + (cost(of: $1.id)?.usd ?? 0) }
    }
}

/// The workshop's Projects tab: each area's tasks, PRs and decisions in one
/// place.
struct ProjectsPage: View {
    @Environment(AppStore.self) private var store
    @State private var picked: String?

    var body: some View {
        let projects = store.projects()
        let current = projects.first { $0.id == picked } ?? projects.first
        HStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text("Projects").font(.ui(size: 15, weight: .semibold))
                        Text("\(projects.filter { !$0.id.isEmpty }.count) areas")
                            .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                    }
                    .padding(.horizontal, 6).padding(.bottom, 8)
                    ForEach(projects) { p in
                        ProjectListRow(project: p, selected: p.id == current?.id) { picked = p.id }
                    }
                    if projects.isEmpty {
                        Text("No areas yet. Pick an area when you add work, or make one in the sidebar.")
                            .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(6)
                    }
                }
                .padding(.horizontal, 12).padding(.vertical, 16)
            }
            .frame(width: 320)
            Rectangle().fill(Palette.border).frame(width: 1)
            if let current {
                ProjectDetail(project: current)
            } else {
                Spacer()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }
}

struct ProjectListRow: View {
    @Environment(AppStore.self) private var store
    let project: ProjectModel
    let selected: Bool
    let pick: () -> Void
    @State private var hover = false

    var body: some View {
        let done = store.doneCount(project)
        let total = project.works.count
        let waiting = project.works.filter { store.needs($0.id) != nil }.count
        let usd = store.projectCost(project)
        Button(action: pick) {
            VStack(alignment: .leading, spacing: 7) {
                HStack(spacing: 8) {
                    StatusDot(color: project.color, size: 8)
                    Text(project.name).font(.ui(size: 13, weight: .semibold)).lineLimit(1)
                    Spacer(minLength: 4)
                    if let s = store.projectStage(project) {
                        Text(s.title).font(.ui(size: 10.5, weight: .semibold))
                            .padding(.horizontal, 7).padding(.vertical, 2)
                            .background(s.color.opacity(0.15), in: Capsule())
                            .foregroundStyle(s.color)
                    }
                }
                ProgressLine(share: total > 0 ? Double(done) / Double(total) : 0, color: project.color)
                HStack(spacing: 10) {
                    Text("\(done) of \(total) tasks done").foregroundStyle(Palette.muted)
                    Spacer(minLength: 4)
                    if waiting > 0 {
                        Text("\(waiting) needs you").foregroundStyle(NeedsKind.amber)
                    }
                    if usd >= 0.01 {
                        Text(CostFormat.usd(usd)).font(.ui(size: 10.5, design: .monospaced)).foregroundStyle(Palette.faint)
                    }
                }
                .font(.ui(size: 11.5))
            }
            .padding(.horizontal, 12).padding(.vertical, 11)
            .background(selected ? Palette.raised : (hover ? Palette.hover : .clear), in: RoundedRectangle(cornerRadius: 10))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(selected ? Palette.border : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
    }
}

struct ProgressLine: View {
    let share: Double
    let color: Color

    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Palette.border)
                Capsule().fill(color).frame(width: share > 0 ? max(4, g.size.width * share) : 0)
            }
        }
        .frame(height: 4)
    }
}

struct ProjectDetail: View {
    @Environment(AppStore.self) private var store
    let project: ProjectModel

    var body: some View {
        let done = store.doneCount(project)
        let prs = pulls()
        let openPRs = prs.filter { ($0.pr.state ?? "").uppercased() == "OPEN" }.count
        let usd = store.projectCost(project)
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 10) {
                    StatusDot(color: project.color, size: 10)
                    Text(project.name).font(.ui(size: 21, weight: .semibold)).lineLimit(1)
                    if let s = store.projectStage(project) {
                        Text(s.title).font(.ui(size: 11, weight: .semibold))
                            .padding(.horizontal, 9).padding(.vertical, 3)
                            .background(s.color.opacity(0.15), in: Capsule())
                            .foregroundStyle(s.color)
                    }
                    Spacer(minLength: 8)
                    Text("\(done) of \(project.works.count) tasks done · \(openPRs) PR\(openPRs == 1 ? "" : "s") open")
                        .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                    if usd >= 0.01 {
                        Text(CostFormat.usd(usd)).font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.text2)
                    }
                }
                Text(summary())
                    .font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    .lineSpacing(3)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 980, alignment: .leading)
                HStack(alignment: .top, spacing: 14) {
                    VStack(alignment: .leading, spacing: 14) {
                        card("TASKS") { ProjectMiniBoard(works: project.works) }
                        card(prs.isEmpty ? "PULL REQUESTS" : "\(prs.count) PULL REQUEST\(prs.count == 1 ? "" : "S")") {
                            if prs.isEmpty {
                                quiet("No PRs yet. They show here as each task's agent opens them.")
                            }
                            ForEach(Array(prs.enumerated()), id: \.offset) { _, p in
                                TaskPRRow(repo: p.repo, pr: p.pr)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity)
                    VStack(alignment: .leading, spacing: 14) {
                        waitingCard
                        decisionsCard
                    }
                    .frame(maxWidth: .infinity)
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 18)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
    }

    /// A plain line on where the project is, made from its board.
    private func summary() -> String {
        if project.works.isEmpty { return "No tasks yet. Add work in this area and it shows here." }
        var parts: [String] = []
        for s in BoardStage.allCases where s != .done {
            let n = project.works.filter { store.boardStage($0) == s }.count
            guard n > 0 else { continue }
            let what: String = switch s {
            case .planning: "planning"
            case .queued: "queued"
            case .building: "building"
            case .verified: "verified by its agent"
            case .testing: "ready for you to test"
            case .done: ""
            }
            parts.append("\(n) \(what)")
        }
        let waiting = project.works.filter { store.needs($0.id) != nil }.count
        var line = parts.isEmpty ? "Every task is done." : "Tasks: " + parts.joined(separator: ", ") + "."
        if waiting > 0 { line += " \(waiting) wait\(waiting == 1 ? "s" : "") on you." }
        return line
    }

    private func pulls() -> [(repo: String, pr: PR)] {
        var seen = Set<String>()
        var out: [(repo: String, pr: PR)] = []
        for w in project.works {
            for r in w.repos ?? [] {
                for pr in r.prs ?? [] where seen.insert(pr.url).inserted { out.append((r.name, pr)) }
            }
            for pr in w.linkedPrs ?? [] where seen.insert(pr.url).inserted {
                out.append((pr.repo.flatMap { $0.split(separator: "/").last.map(String.init) } ?? "", pr))
            }
        }
        return out
    }

    @ViewBuilder private var waitingCard: some View {
        let waiting = project.works.compactMap { w in store.needs(w.id).map { (work: w, needs: $0) } }
        if !waiting.isEmpty {
            card("NEEDS YOU") {
                ForEach(waiting, id: \.work.id) { item in
                    Button { open(item.work.id) } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.work.summary).font(.ui(size: 12.5)).foregroundStyle(Palette.text).lineLimit(1)
                            Text(item.needs.reason.isEmpty ? item.needs.kind.title : item.needs.reason)
                                .font(.ui(size: 11.5)).foregroundStyle(NeedsKind.amber).lineLimit(2)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.vertical, 5)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private var decisionsCard: some View {
        let decisions = project.works.flatMap { w in
            (store.stages.stages?[w.id]?.decisions ?? []).map { (work: w, d: $0) }
        }
        return card("DECISIONS MADE") {
            if decisions.isEmpty {
                quiet("Agents list the choices they made when they hand a task over. They collect here.")
            }
            ForEach(Array(decisions.enumerated()), id: \.offset) { _, item in
                Button { open(item.work.id) } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.d.decision).font(.ui(size: 12.5)).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                        Text("from \"\(item.work.summary)\"").font(.ui(size: 11.5)).foregroundStyle(Palette.faint).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 6)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                Divider().overlay(Palette.border)
            }
        }
    }

    private func open(_ id: String) {
        store.workshopTab = .board
        store.boardDetail = id
    }

    private func card<C: View>(_ label: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(label).font(.ui(size: 11)).tracking(0.6).foregroundStyle(Palette.faint)
            content()
        }
        .padding(.horizontal, 16).padding(.vertical, 14)
        .frame(maxWidth: .infinity, alignment: .topLeading)
        .surface(Palette.sidebar, radius: 14)
    }

    private func quiet(_ t: String) -> some View {
        Text(t).font(.ui(size: 12)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
    }
}

/// A project's tasks in small stage columns.
struct ProjectMiniBoard: View {
    @Environment(AppStore.self) private var store
    let works: [Work]

    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            ForEach(BoardStage.allCases) { s in
                let here = works.filter { store.boardStage($0) == s }
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: 4) {
                        StatusDot(color: s.color, size: 6)
                        Text(s == .testing ? "Testing" : s.title).lineLimit(1)
                        Text("\(here.count)").foregroundStyle(Palette.faint)
                    }
                    .font(.ui(size: 10.5)).foregroundStyle(Palette.muted)
                    ForEach(here.prefix(6), id: \.id) { w in
                        Button {
                            store.workshopTab = .board
                            store.boardDetail = w.id
                        } label: {
                            Text(w.summary).font(.ui(size: 11)).foregroundStyle(Palette.text2)
                                .lineLimit(2).multilineTextAlignment(.leading)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 6).padding(.vertical, 5)
                                .background(s.color.opacity(store.needs(w.id) != nil ? 0 : 0.12), in: RoundedRectangle(cornerRadius: 5))
                                .overlay(RoundedRectangle(cornerRadius: 5)
                                    .strokeBorder(store.needs(w.id) != nil ? NeedsKind.amber : .clear))
                        }
                        .buttonStyle(.plain)
                        .help(w.summary)
                    }
                    if here.count > 6 {
                        Text("+\(here.count - 6) more").font(.ui(size: 10.5)).foregroundStyle(Palette.faint)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading)
            }
        }
    }
}
