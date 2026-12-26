import AppKit
import SwiftUI

/// Machine, build-box, and provider management with a list and details.
struct MachinesSettings: View {
    @Environment(AppStore.self) private var store
    /// Off in previews and snapshots, which show the store as it is.
    var live = true
    /// The row to show in previews; the app remembers the person's own.
    var previewSelection: String?
    @AppStorage(MachinesSelection.key) private var stored = MachinesSelection.thisMac
    @State private var wizard = false
    @State private var pending: MachinesSelection.Pending?
    @State private var adopting = false
    @State private var invite: NodeInvite?
    @State private var removing: Node?
    @State private var error: String?

    @State private var query = ""

    var body: some View {
        let rows = MachinesSelection.rows(store.machines, pending: pending)
        let chosen = MachinesSelection.resolve(previewSelection ?? store.machineDestination ?? stored, rows: rows, providers: store.providers)
        let matches = MachinesSelection.matching(query, rows: rows, providers: store.providers)
        PageNavigation(title: "Machines", prompt: "Search machines", query: $query, back: store.closeMachines) {
            if let first = matches.first { choose(first.id) }
        } sidebar: {
            navigation(matches, chosen: chosen)
        } detail: {
            VStack(spacing: 0) {
                ScrollView {
                    detail(chosen)
                        .frame(maxWidth: 820, alignment: .leading)
                        .padding(.horizontal, 34)
                        .padding(.vertical, 25)
                        .frame(maxWidth: .infinity)
                }
                .id(chosen)
                if let error = store.error {
                    ErrorBar(message: error) { store.error = nil }
                }
            }
        }
        .task {
            guard live else { return }
            await store.refreshProviders()
            while !Task.isCancelled {
                await store.refreshMachines()
                await store.refreshNodes()
                try? await Task.sleep(for: .seconds(4))
            }
        }
        .onChange(of: store.machines) { _, machines in
            if let pending, MachinesSelection.machine(pending.selectionID, in: machines) != nil {
                self.pending = nil
            }
        }
        .sheet(isPresented: $wizard) {
            NewMachineWizard(live: live) { created in
                wizard = false
                if let created {
                    pending = MachinesSelection.machine(created.selectionID, in: store.machines) == nil ? created : nil
                    choose(created.selectionID)
                }
            }
            .environment(store)
            .padding(22)
            .frame(width: 640, height: 620)
            .background(Palette.card)
        }
        .sheet(isPresented: $adopting) {
            AdoptSandboxSheet(live: live) { id in
                adopting = false
                if let id { choose(MachinesSelection.cloud(id)) }
            }
            .environment(store)
        }
        .confirmationDialog("Remove \(removing?.name ?? "")?",
                            isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } })) {
            Button("Remove", role: .destructive) { remove() }
        } message: {
            Text("Its works leave this Mac's list, and it can no longer connect until it joins again.")
        }
    }

    private func navigation(_ matches: [MachinesSelection.Row], chosen: String) -> some View {
        let filtering = !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return VStack(alignment: .leading, spacing: 4) {
            if !filtering {
                SidebarActionRow(symbol: "plus", title: "New machine…",
                                 help: "Create a Lasagna machine or build box") { wizard = true }
                SidebarActionRow(symbol: "square.and.arrow.down", title: "Add sandbox…",
                                 help: "Add an existing sandbox from your provider") { adopting = true }
                let updatable = store.nodes.filter { $0.canUpdate && !$0.isUpdating }
                if !updatable.isEmpty {
                    SidebarActionRow(symbol: "arrow.down.circle", title: "Update all (\(updatable.count))",
                                     help: "Update joined machines running an older version") { updateAll() }
                        .disabled(!live)
                }
            }
            ForEach(MachinesSelection.Group.allCases, id: \.self) { group in
                let items = matches.filter { $0.group == group }
                if !items.isEmpty {
                    Text(group.rawValue)
                        .font(.ui(size: 12, weight: .semibold))
                        .foregroundStyle(Palette.muted)
                        .padding(.leading, 12).padding(.top, 14).padding(.bottom, 3)
                        .accessibilityAddTraits(.isHeader)
                    ForEach(items) { row in
                        MachineSidebarRow(row: row, selected: row.id == chosen) { choose(row.id) }
                    }
                }
            }
            if matches.isEmpty {
                Text("No matching machines or providers").foregroundStyle(Palette.muted)
            }
        }
    }

    private func choose(_ id: String) {
        query = ""
        stored = id
        store.machineDestination = nil
    }

    @ViewBuilder private func detail(_ chosen: String) -> some View {
        if chosen == MachinesSelection.commands {
            BoxCommandsPanel(live: live)
        } else if let name = MachinesSelection.providerName(chosen), name == "aws", let p = store.providers.first(where: { $0.name == name }) {
            AWSProviderPanel(provider: p, live: live)
        } else if let name = MachinesSelection.providerName(chosen), let p = store.providers.first(where: { $0.name == name }) {
            VStack(alignment: .leading, spacing: 12) {
                Text(p.title).font(.ui(size: 24, weight: .bold)).accessibilityAddTraits(.isHeader)
                Text("Build boxes run build and test commands. Lasagna creates them in your \(p.title) account.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                ProviderSetupPanel(provider: p)
            }
        } else if let m = MachinesSelection.machine(chosen, in: store.machines) {
            VStack(alignment: .leading, spacing: 22) {
                if let box = m.cloud, box.isLasagnaMachine {
                    LasagnaMachineCard(machine: m, box: box, live: live)
                        .id(box.id)
                } else if let box = m.cloud {
                    CloudMachineCard(machine: m, box: box)
                        .id(box.id)
                } else {
                    MachineCard(machine: m, mainVersion: store.machines.first(where: \.isThis)?.version)
                    if let claude = m.stats?.claude {
                        ClaudeInstallSection(install: claude)
                    }
                    if m.isThis {
                        inviteSection
                    } else {
                        joinedSection(m)
                    }
                }
                if m.stats != nil {
                    Text("Room is an estimate from free memory, CPU load and disk.")
                        .font(.ui(size: 11)).foregroundStyle(Palette.faint)
                }
                if let error {
                    ErrorText(error)
                }
            }
        } else if let pending, pending.selectionID == chosen {
            VStack(alignment: .leading, spacing: 12) {
                Text(pending.name).font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Waiting for setup progress…").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        } else {
            EmptyNote(symbol: "desktopcomputer", title: "Reading the machines…",
                      detail: "An older daemon can't say; update it with lasagna update.")
                .frame(maxWidth: .infinity)
        }
    }

    /// For this Mac: how to join another machine to it.
    private var inviteSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Invite a machine").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Install Lasagna on another Mac and run setup there, then run the command this gives you on it. It works once, for 10 minutes.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            if let invite {
                HStack(spacing: 8) {
                    Text(invite.command).font(Theme.mono).textSelection(.enabled).lineLimit(2)
                    Spacer()
                    Button("Copy") {
                        Pasteboard.copy(invite.command)
                    }
                    .buttonStyle(LasagnaButton())
                }
                if let w = invite.warning, !w.isEmpty {
                    Text(w).font(.ui(size: 12)).foregroundStyle(Palette.warning)
                }
            } else {
                Button("Invite a machine") { makeInvite() }
                    .buttonStyle(LasagnaButton())
                    .disabled(!live)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    /// For a joined machine: its login warnings, and Remove.
    @ViewBuilder private func joinedSection(_ m: Machine) -> some View {
        let node = store.nodes.first { $0.name == m.name }
        VStack(alignment: .leading, spacing: 8) {
            if let logins = node?.logins, !logins.isEmpty {
                Label(logins.joined(separator: ", "), systemImage: "exclamationmark.triangle.fill")
                    .font(.ui(size: 12)).foregroundStyle(Palette.warning)
                Text("Its agents use its own logins. Type /login in one of its works, or sign in on that Mac.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            if let w = node?.warning, !w.isEmpty {
                Text(w).font(.ui(size: 12)).foregroundStyle(Palette.warning)
            }
            if let node {
                NodeUpdateRow(node: node, live: live) { self.error = $0 }
                Button("Remove…") { removing = node }
                    .buttonStyle(LasagnaButton(kind: .danger))
            }
        }
    }

    private func updateAll() {
        error = nil
        Task {
            do {
                _ = try await store.client.updateNodes()
                await store.refreshSide()
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func makeInvite() {
        Task {
            do { invite = try await store.client.invite() } catch { self.error = error.localizedDescription }
        }
    }

    private func remove() {
        guard let n = removing else { return }
        Task {
            do {
                try await store.client.removeNode(n.id)
                choose(MachinesSelection.thisMac)
                await store.refreshSide()
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// An action in the machine list's sidebar, such as Update all.
struct SidebarActionRow: View {
    let symbol: String
    let title: String
    var help = ""
    let action: () -> Void
    var body: some View {
        PageNavigationRow(active: false, action: action) {
            Image(systemName: symbol).frame(width: 19)
            Text(title).lineLimit(1).minimumScaleFactor(0.85)
        }
        .help(help)
    }
}

/// A joined machine's update from here: Update when it's behind and can
/// be updated from here, how an update under way is going, or, for one
/// too old to know how, to update it on that machine.
struct NodeUpdateRow: View {
    @Environment(AppStore.self) private var store
    let node: Node
    var live = true
    let failed: (String) -> Void
    @State private var asking = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let u = node.update {
                HStack(spacing: 8) {
                    if u.isRunning { ProgressView().controlSize(.small) }
                    Text(u.label).font(.ui(size: 12))
                        .foregroundStyle(["failed", "unsupported"].contains(u.state) ? Palette.danger : Palette.text2)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if u.state == "updated", let note = u.note, !note.isEmpty {
                    Text(note).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.muted)
                        .textSelection(.enabled).lineLimit(6)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if node.isBehind && node.connected && !node.has("update") {
                Text("It runs an older Lasagna: run lasagna update on that machine to update it.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            } else if node.canUpdate {
                HStack(spacing: 8) {
                    Button(node.isUpdating ? "Updating…" : "Update") { update() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(!live || asking || node.isUpdating)
                        .help("Runs lasagna update on \(node.name), then it reconnects on the new version")
                    if asking { ProgressView().controlSize(.small) }
                }
            }
        }
    }

    private func update() {
        asking = true
        Task {
            do {
                _ = try await store.client.updateNode(node.id)
                await store.refreshSide()
                await store.refreshMachines()
            } catch {
                failed(error.localizedDescription)
            }
            asking = false
        }
    }
}

/// The Machines page's rows and what is selected: "this" for this Mac,
/// "node:<name>" for a joined machine, "cloud:<id>" for a cloud machine and
/// "provider:<name>" for a provider.
enum MachinesSelection {
    static let key = "machinesSelection"
    static let thisMac = "this"
    /// Settings for which commands run on a build box.
    static let commands = "commands"

    static func node(_ name: String) -> String { "node:" + name }
    static func cloud(_ id: String) -> String { "cloud:" + id }
    static func provider(_ name: String) -> String { "provider:" + name }

    static func providerName(_ id: String) -> String? {
        id.hasPrefix("provider:") ? String(id.dropFirst("provider:".count)) : nil
    }

    struct Row: Identifiable, Hashable {
        var id: String
        var title: String
        var dot: Providers.Dot
        var hint: String?
        /// A build box (compute only) rather than a Lasagna machine.
        var build = false
        /// Something is under way: the row shows a spinner.
        var busy = false
        var symbol = "desktopcomputer"
        /// A cloud Lasagna machine's provider: Daytona, AWS or SSH.
        var chip: String?

        var group: Group {
            if MachinesSelection.providerName(id) != nil { return .providers }
            return build ? .boxes : .machines
        }
    }

    enum Group: String, CaseIterable {
        case machines = "Lasagna machines", boxes = "Build boxes", providers = "Providers"
    }

    /// Search the visible labels and metadata. Filtering never changes the
    /// saved destination until a result is explicitly chosen.
    static func matching(_ query: String, rows: [Row], providers: [Provider]) -> [Row] {
        let terms = query.split(whereSeparator: \.isWhitespace)
        let commandsRow = Row(id: commands, title: "Box commands", dot: .unknown, build: true, symbol: "terminal")
        let destinations = rows.filter { !$0.build } + rows.filter(\.build) + [commandsRow] + providers.map {
            Row(id: provider($0.name), title: $0.title, dot: dot($0), hint: providerState($0), symbol: "cloud")
        }
        return destinations.filter { row in
            let text = [row.title, row.hint, row.chip, row.group.rawValue].compactMap { $0 }.joined(separator: " ")
            return terms.allSatisfy { text.localizedStandardContains(String($0)) }
        }
    }

    /// A creation acknowledged by the daemon whose provider listing can still lag.
    struct Pending {
        let id: String
        let name: String
        let provider: String
        var build = false

        var selectionID: String { cloud(id) }

        var row: Row {
            Row(id: selectionID, title: name, dot: .warn, hint: "setting up", build: build, busy: true,
                symbol: build ? "server.rack" : "cloud", chip: build ? nil : provider)
        }
    }

    static func id(_ m: Machine) -> String {
        if m.isThis { return thisMac }
        if let box = m.cloud { return cloud(box.id) }
        return node(m.name)
    }

    /// This Mac first, then joined machines, then cloud machines, each in
    /// the order the daemon lists them.
    static func rows(_ machines: [Machine], pending: Pending? = nil) -> [Row] {
        let order: (Machine) -> Int = { $0.isThis ? 0 : $0.isBuildBox ? 3 : $0.isCloudMachine ? 2 : 1 }
        var rows = machines.enumerated()
            .sorted { (order($0.element), $0.offset) < (order($1.element), $1.offset) }
            .map { _, m in
                Row(id: id(m), title: m.name, dot: dot(m), hint: m.isThis ? "this Mac" : hint(m),
                    build: m.isBuildBox, busy: m.cloud.map { BoxStatus.busy($0) != nil || $0.isResizing } ?? false,
                    symbol: m.isBuildBox ? "server.rack" : m.isCloudMachine ? "cloud" : m.isThis ? "laptopcomputer" : "desktopcomputer",
                    chip: m.isCloudMachine ? m.cloud?.provider : nil)
            }
        if let pending, !rows.contains(where: { $0.id == pending.selectionID }) {
            rows.append(pending.row)
        }
        return rows
    }

    static func machine(_ id: String, in machines: [Machine]) -> Machine? {
        machines.first { Self.id($0) == id }
    }

    /// The selection to show: the remembered one while it still exists,
    /// else this Mac.
    static func resolve(_ stored: String, rows: [Row], providers: [Provider]) -> String {
        if rows.contains(where: { $0.id == stored }) || stored == commands { return stored }
        if let p = providerName(stored), providers.contains(where: { $0.name == p }) { return stored }
        return rows.first?.id ?? thisMac
    }

    static func dot(_ m: Machine) -> Providers.Dot {
        if let box = m.cloud, box.isLasagnaMachine { return CloudMachineFormat.dot(box) }
        if let box = m.cloud { return BoxStatus.dot(box) }
        if !m.online { return .unknown }
        if let st = m.stats, st.room <= 0 { return .warn }
        return .ok
    }

    /// "set up", "key refused", "sign in" (an AWS profile whose sign-in ran
    /// out), "not set up".
    static func providerState(_ p: Provider) -> String {
        if p.needsSignIn == true { return "sign in" }
        if p.name == "aws", let profile = p.profile, p.configured { return p.ok ? profile : "refused" }
        return p.configured ? (p.ok ? "set up" : "key refused") : "not set up"
    }

    static func dot(_ p: Provider) -> Providers.Dot {
        if p.needsSignIn == true { return .warn }
        return p.configured ? (p.ok ? .ok : .warn) : .unknown
    }

    /// The small hint beside a row: room for a Mac, price or state for a
    /// cloud machine.
    static func hint(_ m: Machine) -> String? {
        if let box = m.cloud, box.isLasagnaMachine {
            if box.isDestroying { return "destroying…" }
            if box.isAsleep { return "asleep" }
            if let s = box.machine, !s.ready { return s.failed != nil ? "stopped" : "setting up" }
            if box.provider == "ssh" { return m.online ? m.stats.map { "room for \($0.room)" } : "offline" }
            return CloudFormat.hourly(box.pricePerHour)
        }
        if let box = m.cloud {
            if box.isResizing { return "resizing…" }
            if BoxStatus.busy(box) != nil { return BoxStatus.short(box).lowercased() }
            return box.state == "running" && box.phase == "ready" ? CloudFormat.hourly(box.pricePerHour) : BoxStatus.settled(box).lowercased()
        }
        if !m.online { return "offline" }
        if let st = m.stats { return "room for \(st.room)" }
        return nil
    }
}

/// A machine in the sidebar: its kind's icon, name, and a hint, with a
/// spinner instead of the status dot while something is under way.
struct MachineSidebarRow: View {
    let row: MachinesSelection.Row
    var selected = false
    var choose: () -> Void

    var body: some View {
        PageNavigationRow(active: selected, action: choose) {
            Image(systemName: row.symbol).frame(width: 19)
            VStack(alignment: .leading, spacing: 3) {
                Text(row.title).lineLimit(2).truncationMode(.middle)
                if row.busy || row.hint != nil || row.chip != nil {
                    HStack(spacing: 5) {
                        if row.busy {
                            ProgressView().controlSize(.mini)
                        } else {
                            StatusDot(color: row.dot.color)
                        }
                        ViewThatFits(in: .horizontal) {
                            Text([row.chip.map(CloudMachineFormat.provider), row.hint].compactMap { $0 }.joined(separator: " · "))
                                .fixedSize()
                            Text(row.hint ?? row.chip ?? "").lineLimit(1).truncationMode(.middle)
                        }
                        .font(.ui(size: 11)).foregroundStyle(Palette.muted)
                    }
                }
            }
            .padding(.vertical, 6)
        }
        .help([row.title, row.chip, row.hint].compactMap { $0 }.joined(separator: " · "))
    }
}

/// The Claude Code a machine's agents launch, and how
/// to fix what's wrong with its install. A frozen agent at start is often a
/// quarantined or duplicate claude.
struct ClaudeInstallSection: View {
    let install: ClaudeInstall

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Claude Code").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
            if let path = install.path {
                Text([path, install.version].compactMap { $0 }.joined(separator: " · "))
                    .font(Theme.mono).foregroundStyle(Palette.muted).textSelection(.enabled)
            }
            ForEach(install.issues ?? [], id: \.self) { issue in
                VStack(alignment: .leading, spacing: 4) {
                    Label(issue.problem, systemImage: "exclamationmark.triangle.fill")
                        .font(.ui(size: 12)).foregroundStyle(Palette.warning)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: 8) {
                        Text(issue.fix).font(Theme.mono).textSelection(.enabled).lineLimit(3)
                        Spacer()
                        Button("Copy") {
                            Pasteboard.copy(issue.fix)
                        }
                        .buttonStyle(LasagnaButton())
                    }
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }
}
