import AppKit
import SwiftUI

// Cloud machines: machines Lasagna makes at a provider (Daytona for now)
// for builds. No agent runs on them. This file has the provider setup (a
// secure field for the API key), the New machine wizard and the cloud
// machine card.

enum CloudFormat {
    /// "$0.66/h"
    static func hourly(_ p: Double) -> String { String(format: "$%.2f/h", p) }

    /// "$1.23 so far", or "" under a cent.
    static func soFar(_ c: Double) -> String { c < 0.005 ? "" : String(format: "$%.2f so far", c) }

    /// "8 vCPU · 16 GiB · 20 GiB disk"
    static func size(_ b: CloudBox) -> String { "\(b.vcpu) vCPU · \(b.memoryGib) GiB · \(b.diskGib) GiB disk" }

    /// "~$1.18/mo" for a price an hour, over an average month.
    static func monthly(_ perHour: Double) -> String { String(format: "~$%.2f/mo", perHour * 730) }

    /// What a stopped machine with diskGib of disk costs an hour at p (its
    /// disk past the free part), or nil when p's disk price is unknown.
    static func stoppedPrice(_ p: Provider?, diskGib: Int) -> Double? {
        guard let per = p?.pricePerGibDisk, per > 0 else { return nil }
        return Double(max(diskGib - (p?.freeDiskGib ?? 0), 0)) * per
    }

    /// "and about $1.18/month while stopped (20 GiB disk)", or a note that
    /// storage is billed when the price is unknown.
    static func whileStopped(_ p: Provider?, diskGib: Int) -> String {
        guard let s = stoppedPrice(p, diskGib: diskGib) else { return "storage is billed while stopped" }
        return String(format: "about $%.2f/month while stopped (%d GiB disk)", s * 730, diskGib)
    }

    /// "$0.92/h running · ~$1.18/mo stopped" for a cloud machine.
    static func both(_ b: CloudBox) -> String {
        guard let s = b.stoppedPerHour else { return hourly(b.pricePerHour) + " running · storage billed while stopped" }
        return hourly(b.pricePerHour) + " running · " + monthly(s) + " stopped"
    }

    static func price(_ p: Provider?, vcpu: Int, memoryGib: Int) -> Double {
        guard let p else { return 0 }
        return Double(vcpu) * p.pricePerVcpu + Double(memoryGib) * p.pricePerGibMem
    }
}

/// A size shortcut that fills the CPU and memory fields.
// MARK: - Provider setup

/// Setting up a provider: a link to get a key, a secure field to paste it,
/// Save (the daemon checks it before keeping it), and once connected,
/// Replace key and Remove.
struct ProviderSetupPanel: View {
    @Environment(AppStore.self) private var store
    let provider: Provider
    @State private var key = ""
    @State private var replacing = false
    @State private var action = ActionState()

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                StatusDot(color: dot, size: 8)
                Text(provider.title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                Text(status).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                Spacer()
            }
            if provider.configured && !replacing {
                if let account = provider.account, !account.isEmpty {
                    Text("Connected as \(account)").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                if let max = provider.maxVcpu, max > 0 {
                    Text("Largest machine allowed: \(max) vCPU, \(provider.maxMemoryGib ?? 0) GiB memory")
                        .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
                if !provider.ok, let e = provider.error {
                    ErrorText(e)
                }
                if provider.source == "env" {
                    Text("Using the key in \(provider.name.uppercased())_API_KEY. Unset it to use a saved key instead.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                } else {
                    HStack(spacing: 8) {
                        Button("Replace key") { replacing = true }.buttonStyle(LasagnaButton())
                        Button("Remove") { remove() }.buttonStyle(LasagnaButton(kind: .danger))
                    }
                }
            } else {
                Text("Paste an API key. Lasagna checks it with \(provider.title), then keeps it in ~/.lasagna, readable only by you.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 8) {
                    SecureField("", text: $key, prompt: Text("API key").foregroundStyle(Palette.faint))
                        .lasagnaField()
                        .onSubmit(save)
                    Button(action.busy ? "Checking…" : "Save", action: save)
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(action.busy || key.trimmingCharacters(in: .whitespaces).isEmpty)
                    if replacing {
                        Button("Cancel") { replacing = false; key = "" }.buttonStyle(LasagnaButton())
                    }
                }
                if let url = provider.keyUrl.flatMap(URL.init(string:)) {
                    SwiftUI.Link("Get a key from the \(provider.title) dashboard", destination: url)
                        .font(.ui(size: 12))
                }
            }
            if let error = action.error {
                ErrorText(error)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
    }

    private var status: String {
        if !provider.configured { return "Not set up" }
        return provider.ok ? "Connected" : "Key not accepted"
    }

    private var dot: Color {
        if !provider.configured { return Palette.faint }
        return provider.ok ? Palette.success : Palette.warning
    }

    private func save() {
        let k = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !k.isEmpty, !action.busy else { return }
        action.run {
            _ = try await store.client.setProviderKey(provider.name, key: k)
            key = ""
            replacing = false
            await store.refreshProviders()
        }
    }

    private func remove() {
        Task {
            do {
                _ = try await store.client.removeProviderKey(provider.name)
                await store.refreshProviders()
            } catch {
                action.error = error.localizedDescription
            }
        }
    }
}

// MARK: - New machine wizard

/// Size shortcuts, CPU and memory controls, and the estimated cost.
struct BoxSizePicker: View {
    @Binding var vcpu: Int
    @Binding var memoryGib: Int
    let provider: Provider?
    let diskGib: Int
    /// AWS: sizes are instance types, so each size names one and the
    /// price is that type's.
    var aws = false

    private func price(vcpu: Int, memoryGib: Int) -> Double? {
        aws ? AWSFormat.price(vcpu: vcpu, memoryGib: memoryGib) : CloudFormat.price(provider, vcpu: vcpu, memoryGib: memoryGib)
    }

    private func label(_ s: SizePreset) -> String {
        let base = "\(s.vcpu) vCPU · \(s.memoryGib) GiB"
        let type = aws ? AWSFormat.pick(vcpu: s.vcpu, memoryGib: s.memoryGib).map { $0.name + " · " } ?? "" : ""
        return type + base + (price(vcpu: s.vcpu, memoryGib: s.memoryGib).map { " · " + CloudFormat.hourly($0) } ?? "")
    }

    private var current: SizePreset? { SizePreset.all.first { $0.vcpu == vcpu && $0.memoryGib == memoryGib } }

    private var runningCost: String {
        guard let price = price(vcpu: vcpu, memoryGib: memoryGib) else { return "No matching AWS instance type" }
        let type = aws ? AWSFormat.instanceType(vcpu: vcpu, memoryGib: memoryGib) + " · about " : "About "
        return type + "\(CloudFormat.hourly(price)) while it runs"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Text("Size").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).frame(width: 70, alignment: .leading)
                Menu {
                    ForEach(SizePreset.all, id: \.self) { s in
                        Button(label(s)) {
                            vcpu = s.vcpu
                            memoryGib = s.memoryGib
                        }
                    }
                } label: {
                    Text(current.map(label) ?? "Custom · \(vcpu) vCPU · \(memoryGib) GiB")
                        .font(.ui(size: 13))
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
                .padding(.horizontal, 10).padding(.vertical, 6)
                .surface(Palette.canvas, radius: 8, stroke: Palette.input)
                Spacer()
            }
            VStack(spacing: 12) {
                SizeControl(label: "CPU", unit: "vCPU", value: $vcpu, sliderRange: 2...24)
                SizeControl(label: "Memory", unit: "GiB", value: $memoryGib, sliderRange: 4...64)
            }
            .padding(14)
            .surface(Palette.canvas, radius: 12)
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(runningCost)
                        .font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    if !aws {
                        Text("and " + CloudFormat.whileStopped(provider, diskGib: diskGib))
                            .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                }
                Spacer()
                if !aws { Text("Disk: \(diskGib) GiB").font(.ui(size: 12)).foregroundStyle(Palette.faint) }
            }
        }
    }
}

/// The sizes the Size menu offers.
struct SizePreset: Hashable {
    let vcpu: Int
    let memoryGib: Int

    static let all: [SizePreset] = [(2, 4), (2, 8), (4, 8), (4, 16), (8, 16), (8, 32), (16, 32), (16, 64),
                                    (32, 64), (32, 128), (48, 192), (64, 256)].map { SizePreset(vcpu: $0.0, memoryGib: $0.1) }
}

/// Resize… on a build box: the new size, with the wizard's sliders and
/// prices. A provider can't resize a box, so the daemon makes a new one of
/// this size, moves the box's works to it once it's ready, and deletes the
/// old one; a failure leaves the old box and its works as they were.
struct ResizeBoxSheet: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    var live = true
    let done: () -> Void
    @State private var vcpu: Int
    @State private var memoryGib: Int
    @State private var action = ActionState()

    init(name: String, box: CloudBox, live: Bool = true, done: @escaping () -> Void) {
        self.name = name
        self.box = box
        self.live = live
        self.done = done
        _vcpu = State(initialValue: box.vcpu)
        _memoryGib = State(initialValue: box.memoryGib)
    }

    private var provider: Provider? { store.providers.first { $0.name == box.provider } }
    private var works: Int { box.sync?.works?.count ?? 0 }
    private var unchanged: Bool { vcpu == box.vcpu && memoryGib == box.memoryGib }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Resize \(name)").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text("\(box.provider.capitalized) can't change a box's size, so Lasagna makes a new box of this size with the same repos, tools, Docker and auto-stop, moves \(works == 1 ? "the work" : works == 0 ? "any works" : "the \(works) works") building here over once it's ready, then deletes this one. If anything fails, this box and its works stay as they are.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            Text("Now: \(CloudFormat.size(box)), \(CloudFormat.hourly(box.pricePerHour))")
                .font(.ui(size: 12)).foregroundStyle(Palette.text2)
            BoxSizePicker(vcpu: $vcpu, memoryGib: $memoryGib, provider: provider, diskGib: box.diskGib)
            if let error = action.error {
                ErrorText(error)
            }
            HStack(spacing: 8) {
                Button("Cancel") { done() }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if action.busy { ProgressView().controlSize(.small) }
                Button("Resize") { resize() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(action.busy || unchanged)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 600)
        .background(Palette.card)
    }

    private func resize() {
        guard live else { return }
        action.run {
            try await store.client.resize(box, vcpu: vcpu, memoryGib: memoryGib)
            await store.refreshMachines()
            done()
        }
    }
}

/// The slider covers common sizes, and the field accepts any positive integer.
private struct SizeControl: View {
    let label: String
    let unit: String
    @Binding var value: Int
    let sliderRange: ClosedRange<Int>
    @State private var text: String?
    @FocusState private var editing: Bool

    var body: some View {
        HStack(spacing: 12) {
            Text(label).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).frame(width: 70, alignment: .leading)
            Slider(value: Binding(get: { Double(min(max(value, sliderRange.lowerBound), sliderRange.upperBound)) },
                                  set: { value = Int($0) }),
                   in: Double(sliderRange.lowerBound)...Double(sliderRange.upperBound), step: 1)
                .accessibilityLabel(label)
            TextField(label, text: Binding(get: { text ?? String(value) }, set: { input in
                guard input.utf8.allSatisfy({ (48...57).contains($0) }) else { return }
                text = input
                if let number = Int(input), number > 0 { value = number }
            }))
            .labelsHidden()
            .focused($editing)
            .multilineTextAlignment(.trailing)
            .monospacedDigit()
            .lasagnaField()
            .frame(width: 72)
            .onChange(of: editing) { _, isEditing in if !isEditing { text = nil } }
            .onChange(of: value) { _, number in if text.flatMap({ Int($0) }) != number { text = nil } }
            Text(unit).font(.ui(size: 13)).foregroundStyle(Palette.muted).frame(width: 34, alignment: .leading)
        }
    }
}

// MARK: - Cloud machine card

/// What the Destroy confirmation says about the works building on a box:
/// they move back to this Mac.
func destroyWorks(_ n: Int) -> String {
    switch n {
    case 0: return ""
    case 1: return " 1 work builds here; it'll move back to this Mac."
    default: return " \(n) works build here; they'll move back to this Mac."
    }
}

/// A cloud machine in Machines: provider, state, how far it got coming up,
/// size, price and cost so far, and Start, Stop and Destroy.
/// What a build box is doing, in one place, so the sidebar row and the
/// detail agree: an action under way first, then setting up, then the
/// provider's own state.
enum BoxStatus {
    /// "Deleting…", "Installing tools: 3/6 installing java 21"; nil when
    /// nothing is under way.
    static func busy(_ b: CloudBox) -> String? {
        switch b.pending {
        case "deleting"?: return "Deleting…"
        case "stopping"?: return "Stopping…"
        case "starting"?: return "Starting…"
        default: break
        }
        if b.state == "starting" { return "Starting…" }
        if b.state == "stopping" { return "Stopping…" }
        if b.state == "deleting" { return "Deleting…" }
        if b.state == "running" {
            switch b.phase {
            case "creating"?: return "Creating…"
            case "installing tools"?:
                if let step = b.setupStep, !step.isEmpty { return "Installing tools: \(step)" }
                return "Installing tools…"
            default: break
            }
        }
        return nil
    }

    /// Words for a box with nothing under way.
    static func settled(_ b: CloudBox) -> String {
        switch b.state {
        case "running":
            switch b.phase {
            case "failed"?: return "Setup failed"
            case "setup not confirmed"?: return "Setup not confirmed"
            default: return "Ready"
            }
        case "stopped": return "Stopped"
        case "failed": return "Failed"
        default: return b.state.capitalized
        }
    }

    static func text(_ b: CloudBox) -> String { busy(b) ?? settled(b) }

    /// The short form for a header or a sidebar hint: "Installing…".
    static func short(_ b: CloudBox) -> String {
        guard let busy = busy(b) else { return settled(b) }
        return busy.hasPrefix("Installing") ? "Installing…" : busy
    }

    static func dot(_ b: CloudBox) -> Providers.Dot {
        if busy(b) != nil { return .warn }
        switch b.state {
        case "running":
            switch b.phase {
            case "failed"?, "setup not confirmed"?: return .warn
            default: return .ok
            }
        case "failed": return .warn
        default: return .unknown
        }
    }

    /// "still working…" once an action or setup has run past two minutes.
    static func slow(_ b: CloudBox, now: Date = Date()) -> Bool {
        guard busy(b) != nil else { return false }
        let since = b.pendingSince ?? b.startedAt ?? b.createdAt ?? 0
        return since > 0 && now.timeIntervalSince1970 - Double(since) > 120
    }

    /// Whether Start, Stop, Re-run setup and Destroy can be pressed.
    static func canAct(_ b: CloudBox) -> Bool { busy(b) == nil }
}

/// A build box in Settings > Machines: provider, size, both prices, what it
/// was made for, what it's doing (with a spinner while anything is under
/// way), what it installed, and Start, Stop, Re-run setup and Destroy.
struct CloudMachineCard: View {
    @Environment(AppStore.self) private var store
    let machine: Machine
    let box: CloudBox
    @State private var confirmDestroy = false
    @State private var resizing = false
    @State private var making = false
    @State private var action = ActionState()

    var body: some View {
        let busy = BoxStatus.busy(box)
        VStack(alignment: .leading, spacing: 20) {
            header(busy: busy != nil)
            section("Configuration") {
                Label(CloudFormat.size(box), systemImage: "cpu")
                if let minutes = box.autoStopMinutes {
                    Label("Stops after \(Formatting.minutes(minutes)) idle", systemImage: "clock")
                }
                if let repos = box.repos, !repos.isEmpty {
                    ChipFlow(spacing: 8) {
                        Text("Repositories").foregroundStyle(Palette.muted)
                        ForEach(repos, id: \.self) { repo in
                            HStack(spacing: 5) {
                                RepoBadge(name: repo)
                                Text(repo).lineLimit(1).truncationMode(.middle).help(repo)
                            }
                        }
                    }
                }
            }
            if let sync = box.sync, [sync.works?.isEmpty, sync.health?.isEmpty, sync.ports?.isEmpty].contains(false) {
                section("Activity") {
                    BoxSyncSection(sync: sync)
                }
            }
            if let busy {
                section("Progress") {
                    HStack(alignment: .top, spacing: 8) {
                        ProgressView().controlSize(.small)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(busy).fixedSize(horizontal: false, vertical: true)
                            if BoxStatus.slow(box) {
                                Text("Still working…").foregroundStyle(Palette.muted)
                            }
                        }
                    }
                }
            }
            if let r = box.resize {
                section("Resize") {
                    HStack(alignment: .top, spacing: 8) {
                        if box.isResizing { ProgressView().controlSize(.small) }
                        Text(r.label)
                            .foregroundStyle(box.isResizing ? Palette.text2 : Palette.danger)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            if box.phase == "setup not confirmed" && busy == nil {
                section("Setup") {
                    Text("Lasagna can't confirm this box's tools were installed. Re-run setup to install and check them.")
                        .foregroundStyle(Palette.warning)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if (box.phase == "failed" || box.state == "failed") && busy == nil {
                section("Setup") {
                    ErrorText(box.error ?? "It didn't come up.")
                    if let log = box.logTail, !log.isEmpty { logBox(log) }
                }
            }
            if box.phase == "ready", let v = box.versions, !v.isEmpty, busy == nil {
                section("Installed") {
                    logBox(v)
                }
            }
            if let e = box.actionError, !e.isEmpty, busy == nil {
                ErrorText(e)
            }
            if !box.isResizing {
                section("Actions") {
                    ChipFlow(spacing: 8) {
                        if box.state == "stopped" {
                            Button("Start") { act("start") }.buttonStyle(LasagnaButton())
                        } else if box.state == "running" {
                            Button("Stop") { act("stop") }.buttonStyle(LasagnaButton())
                                .disabled((box.sync?.busy ?? 0) > 0)
                                .help((box.sync?.busy ?? 0) > 0 ? "A command is running on it; stop it once that finishes" : "")
                            if ["ready", "failed", "setup not confirmed"].contains(box.phase ?? "") {
                                Button("Re-run setup") { act("setup") }.buttonStyle(LasagnaButton())
                            }
                        }
                        if box.state == "running" || box.state == "stopped" {
                            Button("Resize…") { resizing = true }.buttonStyle(LasagnaButton())
                                .disabled((box.sync?.busy ?? 0) > 0)
                                .help((box.sync?.busy ?? 0) > 0 ? "A command is running on it; resize it once that finishes" : "Replace it with a box of another size")
                        }
                        Button("Destroy…") { confirmDestroy = true }.buttonStyle(LasagnaButton(kind: .danger))
                        if action.busy { ProgressView().controlSize(.small) }
                    }
                    .disabled(action.busy || !BoxStatus.canAct(box))
                    if box.state == "running" || box.state == "stopped" {
                        VStack(alignment: .leading, spacing: 6) {
                            Button("Make it a Lasagna machine…") { making = true }.buttonStyle(LasagnaButton())
                                .disabled(action.busy || !BoxStatus.canAct(box))
                            Text(Self.makeNote(box.sync?.works?.count ?? 0))
                                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
            }
            if let error = action.error {
                ErrorText(error)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .sheet(isPresented: $resizing) {
            ResizeBoxSheet(name: machine.name, box: box) { resizing = false }
                .environment(store)
        }
        .sheet(isPresented: $making) {
            MakeMachineSheet(name: machine.name, provider: box.provider, id: box.id, works: box.sync?.works?.count ?? 0) { _ in making = false }
                .environment(store)
        }
        .confirmationDialog("Destroy \(machine.name)?", isPresented: $confirmDestroy) {
            Button("Destroy", role: .destructive) { act("delete") }
        } message: {
            Text("The box and everything on its disk are deleted at \(box.provider.capitalized). Your repos on this Mac aren't touched." + destroyWorks(box.sync?.works?.count ?? 0))
        }
    }

    private func header(busy: Bool) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(machine.name)
                .font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                .lineLimit(2).truncationMode(.middle).help(machine.name)
                .accessibilityAddTraits(.isHeader)
            ChipFlow(spacing: 8) {
                Text("Build box")
                ProviderChip(provider: box.provider)
                HStack(spacing: 6) {
                    if busy {
                        ProgressView().controlSize(.mini)
                    } else {
                        StatusDot(color: BoxStatus.dot(box).color)
                    }
                    Text(BoxStatus.short(box))
                }
                .foregroundStyle(Palette.text2)
                .fixedSize()
                Text(CloudFormat.both(box))
                let cost = CloudFormat.soFar(box.costSoFar)
                if !cost.isEmpty { Text(cost) }
            }
            .font(.ui(size: 13)).foregroundStyle(Palette.muted)
        }
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            content()
                .font(.ui(size: 13)).foregroundStyle(Palette.text2)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface()
    }

    /// Under Make it a Lasagna machine…: what happens to the works it
    /// builds for.
    static func makeNote(_ works: Int) -> String {
        switch works {
        case 0: return "Agents run there, with sign-ins of its own."
        case 1: return "It keeps building for its work, and agents can run on it too."
        default: return "It keeps building for its \(works) works, and agents can run on it too."
        }
    }

    private func logBox(_ text: String) -> some View {
        ScrollView {
            Text(text).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.text2)
                .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxHeight: 110)
        .padding(8)
        .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
    }

    /// Asks the daemon, which answers at once and keeps the action pending
    /// until the provider settles; the refresh shows it.
    private func act(_ action: String) {
        self.action.run {
            try await store.client.cloudMachine(box, action)
            await store.refreshMachines()
        }
    }
}
