import AppKit
import SwiftUI

/// A command Lasagna sent to a work's build box: `lasagna box exec --work
/// <id> -- '<command>'`, the way its guard rewrites heavy commands.
enum BoxCommand {
    static let prefix = "lasagna box exec "

    /// The command inside a routed one, or nil for a command that ran here.
    static func inner(_ command: String) -> String? {
        guard command.hasPrefix(prefix), let sep = command.range(of: " -- ") else { return nil }
        let rest = String(command[sep.upperBound...]).trimmingCharacters(in: .whitespaces)
        return unquote(rest)
    }

    /// Undoes the guard's single quoting: 'a'\''b' is a'b. Anything else is
    /// shown as it is.
    static func unquote(_ s: String) -> String {
        guard s.count >= 2, s.hasPrefix("'"), s.hasSuffix("'") else { return s }
        let body = String(s.dropFirst().dropLast())
        let parts = body.components(separatedBy: #"'\''"#)
        if parts.contains(where: { $0.contains("'") }) { return s }
        return parts.joined(separator: "'")
    }
}

private struct BuildBoxNameKey: EnvironmentKey {
    static let defaultValue: String? = nil
}

private struct BoxActivityKey: EnvironmentKey {
    static let defaultValue: BoxActivity? = nil
}

extension EnvironmentValues {
    /// The build box of the work whose chat is shown, for the "on <box>"
    /// badge on commands that ran there.
    var buildBoxName: String? {
        get { self[BuildBoxNameKey.self] }
        set { self[BuildBoxNameKey.self] = newValue }
    }

    /// What the shown work's build box is doing now (waking, running).
    var boxActivity: BoxActivity? {
        get { self[BoxActivityKey.self] }
        set { self[BoxActivityKey.self] = newValue }
    }
}

/// The box a command ran on: a server icon and its name in a teal pill,
/// so a command that ran on a build box can't be mistaken for one that
/// ran here.
struct OnBoxBadge: View {
    let name: String?
    /// How many calls ran there, shown ("3 on <box>") when more than one.
    var count = 1

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: "server.rack").font(.ui(size: 9, weight: .semibold))
            Text((count > 1 ? "\(count) on " : "") + (name.nonEmpty ?? "build box"))
        }
        .font(.ui(size: 11, weight: .semibold))
        .foregroundStyle(Palette.box)
        .padding(.horizontal, 7)
        .frame(height: 18)
        .background(Palette.box.opacity(0.16), in: Pill())
        .fixedSize()
        .help("Ran on build box \(name ?? "")")
    }
}

/// A heavy command that ran on this Mac although the work builds on a
/// box, with why as the tooltip.
struct OnThisMacBadge: View {
    let reason: String

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: "laptopcomputer").font(.ui(size: 9, weight: .semibold))
            Text("on this Mac")
        }
        .font(.ui(size: 11, weight: .medium))
        .foregroundStyle(Palette.muted)
        .padding(.horizontal, 7)
        .frame(height: 18)
        .background(Palette.raised, in: Pill())
        .fixedSize()
        .help("Ran on this Mac, not the build box: " + reason)
    }
}

/// A small dot that pulses while a work's build box runs its commands.
struct PulsingDot: View {
    var color: Color = Palette.box
    @State private var on = false

    var body: some View {
        Circle()
            .fill(color)
            .frame(width: 6, height: 6)
            .opacity(on ? 0.35 : 1)
            .animation(.easeInOut(duration: 0.8).repeatForever(autoreverses: true), value: on)
            .onAppear { on = true }
    }
}

/// The work header's "Builds" chip: where the work's heavy commands run,
/// switchable any time, with the ports forwarded from its box.
struct BuildsChip: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let boxes = store.buildBoxes
        let current = work.buildBox.flatMap { b in boxes.first { $0.cloud?.id == b.id } }
        let ports = current?.cloud?.sync?.ports ?? []
        let here = work.buildsOnMac(every: store.everyTaskOnBox)
        HStack(spacing: 6) {
        Menu {
            BuildChoices(work: work)
        } label: {
            HStack(spacing: 4) {
                Image(systemName: here ? "laptopcomputer" : "server.rack")
                    .font(.ui(size: 10, weight: .medium))
                Text(work.buildBox.map { "Builds: " + $0.title } ?? (here ? "Builds: This Mac" : "Builds: Its own box"))

                if !ports.isEmpty {
                    Text("· \(ports.count) port\(ports.count == 1 ? "" : "s")").foregroundStyle(Palette.muted)
                }
            }
            .font(.ui(size: 12, weight: .medium))
            .foregroundStyle(here ? Palette.muted : Palette.box)
            .padding(.horizontal, 7)
            .frame(height: 20)
            .background((here ? Palette.raised : Palette.box.opacity(0.12)), in: Pill())
        }
        .modifier(ThemedMenuStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Where this task's builds and tests run")
            if work.buildBox != nil, let a = store.box(work.id), a.isBusy {
                BoxActivityPill(activity: a)
            }
        }
    }
}

extension Work {
    /// Whether its builds go to a cloud box.
    var isBoxed: Bool { buildBox?.id.isEmpty == false }
    /// The machines it's on, by name: its cloud box, and the Mac its agent
    /// runs on when that's another one.
    var placeName: String {
        guard let b = buildBox, isBoxed else { return node.nonEmpty ?? "This Mac" }
        return ([b.title] + [node.nonEmpty].compactMap { $0 }).joined(separator: " · ")
    }
    /// Its heavy commands run on this Mac.
    func buildsOnMac(every: Bool) -> Bool { buildBox == nil && (!every || buildsHere == true) }
}

/// New work's "Builds run on": this Mac or one of the build boxes.
struct BuildsRunOnPicker: View {
    let boxes: [Machine]
    @Binding var chosen: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionLabel(text: "Builds run on")
            HStack(spacing: 6) {
                Chip(title: "This Mac", symbol: "laptopcomputer", on: chosen.isEmpty) { chosen = "" }
                ForEach(boxes) { m in
                    Chip(title: m.name, symbol: "server.rack", on: chosen == m.cloud?.id) { chosen = m.cloud?.id ?? "" }
                }
            }
            Text(chosen.isEmpty ? "Claude runs everything here."
                 : "Claude stays here; builds and tests run on the box, which wakes when needed.")
                .font(.ui(size: 11)).foregroundStyle(Palette.faint)
        }
    }
}

/// A build box's detail: the works building on it, each sync session's
/// health, and the ports forwarded from it.
struct BoxSyncSection: View {
    @Environment(AppStore.self) private var store
    let sync: BoxSync

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let works = sync.works, !works.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    heading("Tasks building here" + ((sync.busy ?? 0) > 0 ? " · \(sync.busy!) running" : ""))
                    ForEach(works, id: \.self) { id in
                        Button {
                            store.select(id)
                        } label: {
                            HStack(spacing: 6) {
                                if let r = store.work(id)?.repoNames.first { RepoBadge(name: r) }
                                Text(store.work(id)?.titleLine ?? id).lineLimit(1)
                                Spacer()
                            }
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    }
                }
            }
            if let health = sync.health, !health.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    heading("Sync")
                    ForEach(health, id: \.name) { h in
                        HStack(spacing: 6) {
                            StatusDot(color: Self.color(h), size: 6)
                            Text(Self.repo(h.name)).foregroundStyle(Palette.text2)
                            Text(Self.state(h)).foregroundStyle(Palette.muted).lineLimit(1)
                        }
                        .font(.ui(size: 12))
                    }
                }
            }
            if let ports = sync.ports, !ports.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    heading("Forwarded ports")
                    FlowLayout(spacing: 6, lineSpacing: 6) {
                        ForEach(ports, id: \.remote) { p in
                            Button(String("localhost:\(p.local)")) { store.open("http://localhost:\(p.local)") }
                                .buttonStyle(.plain)
                                .font(.ui(size: 12, design: .monospaced))
                                .foregroundStyle(Palette.primary)
                                .padding(.horizontal, 7).frame(height: 20)
                                .background(Palette.raised, in: Pill())
                                .help("Port \(String(p.remote)) on the box")
                        }
                    }
                }
            }
        }
    }

    private func heading(_ s: String) -> some View {
        Text(s).font(Theme.sectionTitle).foregroundStyle(Palette.muted)
    }

    /// "web" from "lasagna-w-cac8-web".
    static func repo(_ session: String) -> String {
        let parts = session.split(separator: "-")
        return parts.count >= 4 ? parts.dropFirst(3).joined(separator: "-") : session
    }

    static func state(_ h: SyncHealth) -> String {
        if let e = h.error, !e.isEmpty { return e }
        if h.paused == true { return "Paused" }
        let c = h.conflicts ?? 0
        return h.status + (c > 0 ? " · \(c) conflict\(c == 1 ? "" : "s") (this Mac's copy kept)" : "")
    }

    static func color(_ h: SyncHealth) -> Color {
        if !(h.error ?? "").isEmpty { return Palette.danger }
        if h.paused == true { return Palette.faint }
        if (h.conflicts ?? 0) > 0 { return Palette.warning }
        return Palette.success
    }
}

/// Beside the Builds chip while the work's box runs its commands: a
/// pulsing dot and "building" (or "waking" while it starts).
struct BoxActivityPill: View {
    let activity: BoxActivity

    var body: some View {
        HStack(spacing: 5) {
            PulsingDot()
            Text(activity.isWaking ? "waking" : activity.running > 1 ? "building · \(activity.running)" : "building")
        }
        .font(.ui(size: 11, weight: .semibold))
        .foregroundStyle(Palette.box)
        .padding(.horizontal, 7)
        .frame(height: 20)
        .background(Palette.box.opacity(0.14), in: Pill())
        .fixedSize()
        .help(activity.isWaking ? "Waking \(activity.box) for a command" : "Running on \(activity.box)")
    }
}

struct BuildChoices: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        let boxes = store.buildBoxes
        let current = work.buildBox.flatMap { b in boxes.first { $0.cloud?.id == b.id } }
        let ports = current?.cloud?.sync?.ports ?? []
        Section("Builds run on") {
            if store.everyTaskOnBox && work.buildBox == nil {
                Toggle(isOn: Binding(get: { work.buildsHere != true }, set: { if $0 { store.setBuildBox(work.id, to: .own) } })) {
                    Label("Its own box, made when needed", systemImage: "server.rack")
                }
            }
            Toggle(isOn: Binding(get: { work.buildsOnMac(every: store.everyTaskOnBox) }, set: { if $0 { store.setBuildBox(work.id, nil) } })) {
                Label("This Mac", systemImage: "laptopcomputer")
            }
            ForEach(boxes) { m in
                Toggle(isOn: Binding(get: { work.buildBox?.id == m.cloud?.id },
                                     set: { if $0 { store.setBuildBox(work.id, m) } })) {
                    Label(m.name, systemImage: "server.rack")
                }
            }
        }
        if !ports.isEmpty {
            Section("Forwarded from \(current?.name ?? "the box")") {
                ForEach(ports, id: \.remote) { p in
                    Button(String("localhost:\(p.local)") + (p.local == p.remote ? "" : String("  (box :\(p.remote))"))) {
                        store.open("http://localhost:\(p.local)")
                    }
                }
            }
        }
    }
}
