import SwiftUI

/// The workshop's Capacity tab: the machines agents run on, the build boxes
/// that do the heavy work, and what each one is running.
struct CapacityPage: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let agentMachines = store.machines.filter { !$0.isBuildBox }
            .sorted { ($0.isThis ? 0 : 1, $0.name) < ($1.isThis ? 0 : 1, $1.name) }
        let boxes = store.machines.filter(\.isBuildBox).sorted { $0.name < $1.name }
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(alignment: .top, spacing: 16) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("Where the work runs")
                            .font(.ui(size: 18, weight: .semibold)).foregroundStyle(Palette.text)
                        Text("Agent machines run the agents, about half a gigabyte each, and only you add them. Build boxes do the heavy builds and tests; they start when a task needs one and stop when it's idle.")
                            .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: 0)
                    Button("Manage machines") { store.showMachines() }.buttonStyle(LasagnaButton()).fixedSize()
                        .help("Add, set up and sign in to machines (⇧⌘M)")
                }
                kpis(agentMachines, boxes)
                HStack(alignment: .top, spacing: 14) {
                    column("Agent machines", agentMachines.isEmpty ? "Reading machines…" : nil) {
                        ForEach(agentMachines) { AgentMachineCard(machine: $0) }
                    }
                    column("Build boxes", boxes.isEmpty ? "No build boxes. Add one in Settings, Machines, and pick it for a task's heavy commands." : nil) {
                        ForEach(boxes) { BuildBoxCard(machine: $0) }
                    }
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 18)
            .frame(maxWidth: .infinity, alignment: .topLeading)
        }
        .task {
            while !Task.isCancelled {
                await store.refreshMachines()
                try? await Task.sleep(for: .seconds(15))
            }
        }
    }

    private func kpis(_ agents: [Machine], _ boxes: [Machine]) -> some View {
        let online = agents.filter(\.online).count
        let running = agents.compactMap { $0.stats?.agents }.reduce(0, +)
        let room = agents.filter(\.online).compactMap { $0.stats?.room }.reduce(0, +)
        let up = boxes.filter { $0.cloud?.state == "running" }
        let hourly = up.compactMap { $0.cloud?.pricePerHour }.reduce(0, +)
        let spent = boxes.compactMap { $0.cloud?.costSoFar }.reduce(0, +)
        return HStack(spacing: 12) {
            kpi("\(online) of \(agents.count)", "Agent machines online", running == 1 ? "1 agent running" : "\(running) agents running")
            kpi("\(room)", "Room for more agents", "across the machines online")
            kpi("\(up.count) of \(boxes.count)", "Build boxes running", hourly > 0 ? CostFormat.usd(hourly) + " an hour now" : "nothing billing by the hour")
            kpi(CostFormat.usd(spent), "Build boxes so far", "compute and disk")
        }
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

    private func column<C: View>(_ title: String, _ empty: String?, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.ui(size: 14, weight: .semibold))
            if let empty {
                Text(empty).font(.ui(size: 12.5)).foregroundStyle(Palette.faint)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(14)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .surface(Palette.sidebar, radius: 14)
            }
            content()
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }
}

/// A gauge row: label, bar, value.
struct CapacityGauge: View {
    let label: String
    let share: Double
    let value: String
    var color: Color = Palette.primary

    var body: some View {
        HStack(spacing: 10) {
            Text(label).font(.ui(size: 11.5)).foregroundStyle(Palette.muted).frame(width: 54, alignment: .leading)
            ProgressLine(share: min(max(share, 0), 1), color: share > 0.85 ? Palette.danger : (share > 0.65 ? NeedsKind.amber : color))
            Text(value).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.text2)
                .frame(width: 104, alignment: .trailing)
        }
    }
}

struct AgentMachineCard: View {
    @Environment(AppStore.self) private var store
    let machine: Machine

    var body: some View {
        let s = machine.stats
        let works = store.works.filter { $0.node == machine.name || (machine.isThis && ($0.node ?? "").isEmpty) }
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 8) {
                StatusDot(color: machine.online ? Palette.success : Palette.faint, size: 8)
                Text(machine.name).font(.ui(size: 13.5, weight: .semibold)).lineLimit(1)
                if machine.isThis { tag("this Mac") }
                if machine.isCloudMachine { tag(machine.cloud?.provider ?? "cloud") }
                Spacer(minLength: 6)
                if let s {
                    Text("\(s.agents ?? 0) agents · room for \(s.room)")
                        .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                } else if !machine.online {
                    Text("offline").font(.ui(size: 11.5)).foregroundStyle(Palette.faint)
                }
            }
            if let s, machine.online {
                CapacityGauge(label: "CPU", share: s.load1 / Double(max(s.cores, 1)),
                              value: String(format: "%.1f / %d", s.load1, s.cores))
                CapacityGauge(label: "Memory", share: s.memTotal > 0 ? Double(s.memUsed) / Double(s.memTotal) : 0,
                              value: String(format: "%.0f / %.0f GB", Double(s.memUsed) / 1_073_741_824, Double(s.memTotal) / 1_073_741_824))
                CapacityGauge(label: "Disk", share: s.diskTotal > 0 ? 1 - Double(s.diskFree) / Double(s.diskTotal) : 0,
                              value: gb(s.diskFree) + " free")
                if let r = s.roomReason, !r.isEmpty, s.room == 0 {
                    Text(r).font(.ui(size: 11.5)).foregroundStyle(NeedsKind.amber)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            RunningList(works: works, empty: "No tasks here.")
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.sidebar, radius: 14)
    }

    private func tag(_ t: String) -> some View {
        Text(t).font(.ui(size: 10.5, weight: .semibold))
            .padding(.horizontal, 7).padding(.vertical, 2)
            .background(Palette.raised, in: Capsule())
            .foregroundStyle(Palette.muted)
    }

    private func gb(_ bytes: UInt64) -> String {
        let g = Double(bytes) / 1_073_741_824
        return g >= 100 ? String(format: "%.0f GB", g) : String(format: "%.1f GB", g)
    }
}

struct BuildBoxCard: View {
    @Environment(AppStore.self) private var store
    let machine: Machine

    var body: some View {
        let c = machine.cloud
        let state = c?.pending ?? c?.state ?? (machine.online ? "running" : "stopped")
        let running = state == "running"
        let works = store.works.filter { w in c.map { w.buildBox?.id == $0.id } ?? false }
        let busy = works.reduce(0) { $0 + (store.slot($1.id).box?.running ?? 0) }
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 8) {
                StatusDot(color: running ? Palette.success : (c?.pending != nil ? NeedsKind.amber : Palette.faint), size: 8)
                Text(machine.name).font(.ui(size: 13.5, weight: .semibold)).lineLimit(1)
                Text(state.capitalized).font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                Spacer(minLength: 6)
                if let c {
                    Text("\(c.vcpu) vCPU · \(c.memoryGib) GB")
                        .font(.ui(size: 11.5)).foregroundStyle(Palette.muted)
                }
            }
            if let c {
                HStack(spacing: 14) {
                    fact(CostFormat.usd(c.pricePerHour) + "/hr", "running")
                    if let stopped = c.stoppedPerHour { fact(CostFormat.usd(stopped) + "/hr", "stopped") }
                    fact(CostFormat.usd(c.costSoFar), "so far")
                    if let m = c.autoStopMinutes, m > 0 { fact("\(m) min", "idle stop") }
                    Spacer(minLength: 0)
                }
                if busy > 0 {
                    Text(busy == 1 ? "1 command running" : "\(busy) commands running")
                        .font(.ui(size: 11.5)).foregroundStyle(Palette.primary)
                }
                if let e = c.actionError ?? c.error, !e.isEmpty {
                    Text(e).font(.ui(size: 11.5)).foregroundStyle(Palette.danger).lineLimit(2)
                }
            }
            RunningList(works: works, empty: "No task builds here.")
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.sidebar, radius: 14)
    }

    private func fact(_ value: String, _ label: String) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(value).font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.text2)
            Text(label).font(.ui(size: 10.5)).foregroundStyle(Palette.faint)
        }
    }
}

/// The tasks on a machine, each opening its details.
struct RunningList: View {
    @Environment(AppStore.self) private var store
    let works: [Work]
    let empty: String

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            if works.isEmpty {
                Text(empty).font(.ui(size: 11.5)).foregroundStyle(Palette.faint)
            }
            ForEach(works.prefix(8), id: \.id) { w in
                Button {
                    store.workshopTab = .board
                    store.boardDetail = w.id
                } label: {
                    HStack(spacing: 7) {
                        let s = store.boardStage(w)
                        StatusDot(color: s.color, size: 6)
                        Text.agent(w.agentName, w.summary).font(.ui(size: 12)).foregroundStyle(Palette.text2).lineLimit(1)
                        Spacer(minLength: 6)
                        Text(w.isWorking ? "working" : s.title).font(.ui(size: 11)).foregroundStyle(w.isWorking ? Palette.primary : Palette.faint)
                    }
                    .padding(.vertical, 3)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
            if works.count > 8 {
                Text("+\(works.count - 8) more").font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
        }
        .padding(.top, 2)
    }
}

/// A thin bar filled to a share.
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
