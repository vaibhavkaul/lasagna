import SwiftUI

struct MachineCard: View {
    let machine: Machine
    var mainVersion: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Image(systemName: machine.isThis ? "laptopcomputer" : "desktopcomputer")
                    .font(.ui(size: 13))
                    .foregroundStyle(machine.isThis ? Palette.muted : Palette.node)
                Text(machine.name).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                if machine.isThis {
                    Text("this Mac")
                        .font(.ui(size: 11, weight: .medium))
                        .foregroundStyle(Palette.muted)
                        .padding(.horizontal, 7).frame(height: 18)
                        .background(Palette.raised, in: Pill())
                }
                Spacer()
                HStack(spacing: 5) {
                    StatusDot(color: machine.online ? Palette.success : Palette.faint, size: 6)
                    Text(machine.online ? "Online" : MachineFormat.seen(machine.lastSeen))
                }
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                if let v = machine.version {
                    Text(v).font(Theme.mono).foregroundStyle(mismatch ? Palette.warning : Palette.faint)
                        .help(mismatch ? "Runs \(v), this Mac runs \(mainVersion ?? "")" : "")
                }
            }
            if let st = machine.stats {
                HStack(spacing: 16) {
                    Meter(label: "CPU", value: min(1, st.load1 / Double(max(st.cores, 1))),
                          detail: String(format: "%.1f load · %d cores", st.load1, st.cores))
                    Meter(label: "Memory", value: st.memTotal > 0 ? Double(st.memUsed) / Double(st.memTotal) : 0,
                          detail: "\(MachineFormat.gb(st.memUsed)) of \(MachineFormat.gb(st.memTotal))")
                    Meter(label: "Disk", value: st.diskTotal > 0 ? 1 - Double(st.diskFree) / Double(st.diskTotal) : 0,
                          detail: "\(MachineFormat.gb(st.diskFree)) free")
                }
                HStack(spacing: 14) {
                    Label("\(st.works ?? 0) works · \(st.working ?? 0) working · \(st.waiting ?? 0) waiting",
                          systemImage: "square.stack.3d.up")
                    if let b = st.battery {
                        Label("\(b.percent)%\(b.onBattery ? " on battery" : "")",
                              systemImage: b.onBattery ? "battery.50" : "powerplug")
                    }
                    Spacer()
                }
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                HStack(spacing: 8) {
                    StatusDot(color: RoomHint(st).color, size: 8)
                    Text(MachineFormat.room(st)).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    if let r = st.roomReason, !r.isEmpty {
                        Text(r).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                }
            } else {
                Text(machine.online ? "This machine runs an older Lasagna that can't say how busy it is."
                                    : "Offline: its stats come back when it reconnects.")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.muted)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
        .opacity(machine.online ? 1 : 0.7)
    }

    private var mismatch: Bool {
        guard let v = machine.version, let main = mainVersion else { return false }
        return !machine.isThis && v != main
    }
}

/// A label, a thin bar and a detail line.
struct Meter: View {
    let label: String
    let value: Double
    let detail: String

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.muted)
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Pill().fill(Palette.raised)
                    Pill().fill(color).frame(width: max(4, g.size.width * min(max(value, 0), 1)))
                }
            }
            .frame(height: 6)
            Text(detail).font(.ui(size: 11)).foregroundStyle(Palette.faint).lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var color: Color {
        value >= 0.9 ? Palette.danger : value >= 0.75 ? Palette.warning : Palette.primary
    }
}
