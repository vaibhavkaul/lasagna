import SwiftUI

extension AppStore {
    /// Reads what each work has cost. Quiet on failure: cost is a guide,
    /// and the next read tries again.
    func loadCosts() async {
        if let c = try? await client.costs() { costs = c }
    }

    /// What one work's agents have cost, once costs are read.
    func cost(of id: String) -> CostSummary? {
        costs?.works?.first { $0.work == id }
    }
}

/// The workshop's Cost tab: tokens by model, per task, priced at API rates.
struct CostPage: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let total = store.costs?.total ?? CostSummary()
        let works = (store.costs?.works ?? []).filter { $0.usd >= 0.005 }
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("What the work cost")
                        .font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                    Text("The tokens in each task's Claude transcripts, subagents included, at API list prices. A subscription bills differently, so read this as how much work a task took. Build boxes and Codex tasks aren't counted yet.")
                        .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if store.costs == nil {
                    note("Reading transcripts…")
                } else if works.isEmpty {
                    note("Nothing spent yet. Each task's cost shows here, on its card and in its details as its agents work.")
                } else {
                    kpis(total, works)
                    HStack(alignment: .top, spacing: 14) {
                        panel {
                            title("By day", "last 14 days")
                            DayBars(days: total.days ?? [])
                            title("By model", "all time").padding(.top, 8)
                            ForEach(total.models ?? []) { m in
                                ModelRow(model: m, share: total.usd > 0 ? m.usd / total.usd : 0)
                            }
                        }
                        panel {
                            title("By area", "per task")
                            ForEach(byArea(works), id: \.name) { a in
                                HStack(spacing: 8) {
                                    StatusDot(color: a.color, size: 7)
                                    Text(a.name).font(.ui(size: 12.5)).lineLimit(1)
                                    Spacer(minLength: 6)
                                    money(a.usd)
                                    Text(CostFormat.usd(a.usd / Double(a.tasks)) + "/task")
                                        .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                                        .frame(width: 84, alignment: .trailing)
                                }
                                .padding(.vertical, 6)
                                Divider().overlay(Palette.border)
                            }
                        }
                        panel {
                            title("Most expensive tasks", nil)
                            ForEach(works.prefix(10), id: \.work) { c in
                                if let id = c.work, let w = store.work(id) {
                                    ExpensiveRow(work: w, cost: c)
                                }
                            }
                        }
                    }
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 18)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
        .scrollIndicators(.automatic)
    }

    private func kpis(_ total: CostSummary, _ works: [CostSummary]) -> some View {
        let recent = Set(CostDays.last(7))
        let week = (total.days ?? []).filter { recent.contains($0.day) }.reduce(0) { $0 + $1.usd }
        let today = (total.days ?? []).first { $0.day == CostDays.last(1).first }?.usd ?? 0
        let done = works.filter { id in store.work(id.work ?? "").map { store.boardStage($0) == .done } ?? false }
        let sorted = done.map(\.usd).sorted()
        let median = sorted.isEmpty ? 0 : sorted[sorted.count / 2]
        let open = works.filter { c in !done.contains { $0.work == c.work } }
        return HStack(spacing: 12) {
            kpi(CostFormat.usd(week), "Last 7 days", "\(CostFormat.usd(today)) today")
            kpi(sorted.isEmpty ? "None" : CostFormat.usd(median), "Per finished task",
                sorted.isEmpty ? "no finished tasks yet" : "median of \(sorted.count) finished")
            kpi(CostFormat.usd(open.reduce(0) { $0 + $1.usd }), "In open tasks",
                open.count == 1 ? "1 task still going" : "\(open.count) tasks still going")
            kpi(CostFormat.usd(total.usd), "All time", CostFormat.tokens(total.tokens ?? 0) + " tokens")
        }
    }

    private func byArea(_ works: [CostSummary]) -> [(name: String, color: Color, usd: Double, tasks: Int)] {
        var groups: [String: (name: String, color: Color, usd: Double, tasks: Int)] = [:]
        for c in works {
            let id = store.areas.area(of: c.work ?? "")
            let area = store.areas.list.first { $0.id == id }
            let key = area?.id ?? ""
            var g = groups[key] ?? (area?.name ?? "No area", area.map { AreaColor.color($0.color) } ?? Palette.faint, 0, 0)
            g.usd += c.usd
            g.tasks += 1
            groups[key] = g
        }
        return groups.values.sorted { $0.usd > $1.usd }
    }

    private func kpi(_ value: String, _ label: String, _ sub: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(.ui(size: 12)).foregroundStyle(Palette.muted)
            Text(value).font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
            Text(sub).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(1)
        }
        .padding(.horizontal, 16).padding(.vertical, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.sidebar, radius: 14)
    }

    private func panel<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 4) { content() }
            .padding(.horizontal, 16).padding(.vertical, 14)
            .frame(maxWidth: .infinity, alignment: .topLeading)
            .surface(Palette.sidebar, radius: 14)
    }

    private func title(_ t: String, _ sub: String?) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(t).font(.ui(size: 13.5, weight: .semibold))
            if let sub { Text(sub).font(.ui(size: 11.5)).foregroundStyle(Palette.muted) }
        }
        .padding(.bottom, 4)
    }

    private func money(_ v: Double) -> some View {
        Text(CostFormat.usd(v)).font(.ui(size: 11.5, design: .monospaced)).foregroundStyle(Palette.text)
    }

    private func note(_ t: String) -> some View {
        Text(t).font(.ui(size: 12.5)).foregroundStyle(Palette.faint)
            .fixedSize(horizontal: false, vertical: true)
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.sidebar, radius: 14)
    }
}

enum CostDays {
    /// The last n local days as "2006-01-02", oldest first.
    static func last(_ n: Int, from now: Date = .now) -> [String] {
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.dateFormat = "yyyy-MM-dd"
        let cal = Calendar.current
        return (0..<n).reversed().compactMap { cal.date(byAdding: .day, value: -$0, to: now).map(f.string) }
    }
}

/// Spend per day as bars, with the day's letter under each.
struct DayBars: View {
    let days: [DayCost]

    var body: some View {
        let keys = CostDays.last(14)
        let byDay = Dictionary(days.map { ($0.day, $0.usd) }, uniquingKeysWith: +)
        let top = max(keys.compactMap { byDay[$0] }.max() ?? 0, 0.01)
        HStack(alignment: .bottom, spacing: 5) {
            ForEach(keys, id: \.self) { k in
                let v = byDay[k] ?? 0
                VStack(spacing: 5) {
                    RoundedRectangle(cornerRadius: 3)
                        .fill(v > 0 ? Palette.merged : Palette.border)
                        .frame(height: max(2, 110 * v / top))
                        .frame(height: 110, alignment: .bottom)
                        .help("\(k): \(CostFormat.usd(v))")
                    Text(Self.letter(k)).font(.ui(size: 10)).foregroundStyle(Palette.faint)
                }
                .frame(maxWidth: .infinity)
            }
        }
    }

    static func letter(_ day: String) -> String {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd"
        guard let d = f.date(from: day) else { return "" }
        f.dateFormat = "EEEEE"
        return f.string(from: d)
    }
}

struct ModelRow: View {
    let model: ModelCost
    let share: Double

    var body: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 1) {
                Text(CostFormat.model(model.model)).font(.ui(size: 12.5, weight: .medium)).lineLimit(1)
                Text(detail).font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1)
            }
            .frame(width: 150, alignment: .leading)
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Capsule().fill(Palette.border)
                    Capsule().fill(Palette.merged).frame(width: max(3, g.size.width * share))
                }
            }
            .frame(height: 6)
            Text(model.priced == false ? "no price" : CostFormat.usd(model.usd))
                .font(.ui(size: 11.5, design: .monospaced))
                .foregroundStyle(model.priced == false ? Palette.faint : Palette.text)
                .frame(width: 64, alignment: .trailing)
        }
        .padding(.vertical, 5)
    }

    private var detail: String {
        let u = model.usage ?? CostUsage()
        let all = (u.input ?? 0) + (u.output ?? 0) + (u.cacheRead ?? 0) + u.cacheWrite
        return CostFormat.tokens(all) + " tokens, " + CostFormat.tokens(u.output ?? 0) + " out"
    }
}

struct ExpensiveRow: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let cost: CostSummary
    @State private var hover = false

    var body: some View {
        Button {
            store.workshopTab = .board
            store.boardDetail = work.id
        } label: {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(work.summary).font(.ui(size: 12.5)).foregroundStyle(Palette.text).lineLimit(1)
                    Text(sub).font(.ui(size: 11.5)).foregroundStyle(Palette.muted).lineLimit(1)
                }
                Spacer(minLength: 6)
                Text(CostFormat.usd(cost.usd)).font(.ui(size: 11.5, design: .monospaced)).foregroundStyle(Palette.text)
            }
            .padding(.vertical, 7).padding(.horizontal, 6)
            .background(hover ? Palette.hover : .clear, in: RoundedRectangle(cornerRadius: 7))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
    }

    private var sub: String {
        let stage = store.boardStage(work).title
        let models = (cost.models ?? []).prefix(2).map { CostFormat.model($0.model) }.joined(separator: ", ")
        return [stage, models, CostFormat.tokens(cost.tokens ?? 0) + " tokens"].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// The cost section of a task's details: what each model cost.
struct TaskCostSection: View {
    @Environment(AppStore.self) private var store
    let work: String

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("WHAT IT COST").font(.ui(size: 11)).tracking(0.6).foregroundStyle(Palette.faint)
            if let c = store.cost(of: work), c.usd >= 0.005 {
                ForEach(c.models ?? []) { m in
                    HStack(spacing: 8) {
                        Text(CostFormat.model(m.model)).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                        Text("\(m.calls ?? 0) calls, " + CostFormat.tokens((m.usage?.output ?? 0)) + " out")
                            .font(.ui(size: 11.5)).foregroundStyle(Palette.faint)
                        Spacer(minLength: 6)
                        Text(m.priced == false ? "no price" : CostFormat.usd(m.usd))
                            .font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted)
                    }
                    .padding(.vertical, 2)
                }
                HStack {
                    Text("Total at API prices").font(.ui(size: 12, weight: .medium))
                    Spacer()
                    Text(CostFormat.usd(c.usd)).font(.ui(size: 11.5, weight: .semibold, design: .monospaced))
                }
                .padding(.top, 2)
            } else {
                Text(store.costs == nil ? "Reading transcripts…" : "Nothing spent yet.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
        }
    }
}
