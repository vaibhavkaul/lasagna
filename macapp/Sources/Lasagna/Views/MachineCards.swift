import SwiftUI

struct MachineCard: View {
    let machine: Machine
    var mainVersion: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            header
            VStack(alignment: .leading, spacing: 10) {
                Text("Resources")
                    .font(.ui(size: 14, weight: .semibold))
                    .foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                VStack(alignment: .leading, spacing: 0) {
                    if let stats = machine.stats {
                        resources(stats)
                    } else {
                        Text(machine.online ? "Update Lasagna on this machine to see how busy it is."
                                            : "Resource usage is available when the machine reconnects.")
                            .font(.ui(size: 13))
                            .foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.vertical, 14)
                    }
                }
                .padding(.horizontal, 16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.card, radius: 12)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(machine.name)
                .font(.ui(size: 24, weight: .bold))
                .foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)
            FlowLayout(spacing: 12, lineSpacing: 5) {
                Label(machine.isThis ? "This Mac" : "Joined machine",
                      systemImage: machine.isThis ? "laptopcomputer" : "desktopcomputer")
                HStack(spacing: 5) {
                    StatusDot(color: machine.online ? Palette.success : Palette.faint, size: 6)
                        .accessibilityHidden(true)
                    Text(machine.online ? "Online" : "Offline")
                }
                if !machine.online {
                    Text(MachineFormat.seen(machine.lastSeen))
                }
                if let version = machine.version {
                    Text(version)
                        .font(Theme.mono)
                        .foregroundStyle(mismatch ? Palette.warning : Palette.muted)
                        .lineLimit(1).truncationMode(.middle)
                        .help(mismatch ? "Runs \(version), this Mac runs \(mainVersion ?? "")" : "")
                        .accessibilityHint(mismatch ? "This Mac runs \(mainVersion ?? "")" : "")
                }
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.muted)
        }
    }

    private func resources(_ stats: MachineStats) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 16) {
                Meter(label: "CPU", value: min(1, stats.load1 / Double(max(stats.cores, 1))),
                      detail: String(format: "%.1f load · %d cores", stats.load1, stats.cores))
                Meter(label: "Memory", value: stats.memTotal > 0 ? Double(stats.memUsed) / Double(stats.memTotal) : 0,
                      detail: "\(MachineFormat.gb(stats.memUsed)) of \(MachineFormat.gb(stats.memTotal))")
                Meter(label: "Disk", value: stats.diskTotal > 0 ? 1 - Double(stats.diskFree) / Double(stats.diskTotal) : 0,
                      detail: "\(MachineFormat.gb(stats.diskFree)) free")
            }
            .padding(.vertical, 14)

            rule
            FlowLayout(spacing: 14, lineSpacing: 6) {
                Label("\(stats.works ?? 0) works · \(stats.working ?? 0) working · \(stats.waiting ?? 0) waiting",
                      systemImage: "square.stack.3d.up")
                if let battery = stats.battery {
                    Label("\(battery.percent)%\(battery.onBattery ? " on battery" : "")",
                          systemImage: battery.onBattery ? "battery.50" : "powerplug")
                }
            }
            .font(.ui(size: 12))
            .foregroundStyle(Palette.muted)
            .padding(.vertical, 12)

            rule
            HStack(alignment: .top, spacing: 8) {
                StatusDot(color: RoomHint(stats).color, size: 8)
                    .padding(.top, 4)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 4) {
                    Text(MachineFormat.room(stats))
                        .font(.ui(size: 13, weight: .medium))
                        .foregroundStyle(Palette.text)
                    if let reason = stats.roomReason, !reason.isEmpty {
                        Text(reason).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.vertical, 12)
        }
    }

    private var rule: some View {
        Palette.border.frame(height: 1).accessibilityHidden(true)
    }

    private var mismatch: Bool {
        guard let v = machine.version, let main = mainVersion else { return false }
        return !machine.isThis && v != main
    }
}

/// A label, a thin bar and a detail line.
private struct Meter: View {
    let label: String
    let value: Double
    let detail: String

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text)
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Pill().fill(Palette.raised)
                    Pill().fill(color).frame(width: g.size.width * min(max(value, 0), 1))
                }
            }
            .frame(height: 6)
            .accessibilityHidden(true)
            Text(detail).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }

    private var color: Color {
        value >= 0.9 ? Palette.danger : value >= 0.75 ? Palette.warning : Palette.primary
    }
}
