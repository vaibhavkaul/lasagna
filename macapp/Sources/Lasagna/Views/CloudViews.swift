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
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Circle().fill(dot).frame(width: 8, height: 8)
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
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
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
                    Button(busy ? "Checking…" : "Save", action: save)
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(busy || key.trimmingCharacters(in: .whitespaces).isEmpty)
                    if replacing {
                        Button("Cancel") { replacing = false; key = "" }.buttonStyle(LasagnaButton())
                    }
                }
                if let url = provider.keyUrl.flatMap(URL.init(string:)) {
                    SwiftUI.Link("Get a key from the \(provider.title) dashboard", destination: url)
                        .font(.ui(size: 12))
                }
            }
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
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
        guard !k.isEmpty, !busy else { return }
        busy = true
        error = nil
        Task {
            do {
                _ = try await store.client.setProviderKey(provider.name, key: k)
                key = ""
                replacing = false
                await store.refreshProviders()
            } catch {
                self.error = error.localizedDescription
            }
            busy = false
        }
    }

    private func remove() {
        Task {
            do {
                _ = try await store.client.removeProviderKey(provider.name)
                await store.refreshProviders()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

// MARK: - New machine wizard

/// A build box's size: the size shortcuts, CPU and memory sliders within
/// the provider's limits, and what it costs, running and stopped. The New
/// build box wizard and Resize use it.
struct BoxSizePicker: View {
    @Binding var vcpu: Int
    @Binding var memoryGib: Int
    let provider: Provider?
    let diskGib: Int
    /// AWS: sizes are instance types, so each size names one and the
    /// price is that type's.
    var aws = false

    private var maxVCPU: Int { aws ? AWSFormat.maxVCPU : NewMachineDraft.maxVCPU(provider) }
    private var maxMemory: Int { aws ? AWSFormat.maxMemory : NewMachineDraft.maxMemory(provider) }

    private func fits(_ s: SizePreset) -> Bool { s.vcpu <= maxVCPU && s.memoryGib <= maxMemory }

    private func price(vcpu: Int, memoryGib: Int) -> Double {
        aws ? AWSFormat.price(vcpu: vcpu, memoryGib: memoryGib) : CloudFormat.price(provider, vcpu: vcpu, memoryGib: memoryGib)
    }

    private func label(_ s: SizePreset) -> String {
        let base = "\(s.vcpu) vCPU · \(s.memoryGib) GiB"
        let type = aws ? AWSFormat.pick(vcpu: s.vcpu, memoryGib: s.memoryGib).name + " · " : ""
        return type + base + " · " + CloudFormat.hourly(price(vcpu: s.vcpu, memoryGib: s.memoryGib))
    }

    private var current: SizePreset? { SizePreset.all.first { $0.vcpu == vcpu && $0.memoryGib == memoryGib } }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Text("Size").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).frame(width: 70, alignment: .leading)
                Menu {
                    ForEach(SizePreset.all, id: \.self) { s in
                        Button(fits(s) ? label(s) : label(s) + " (over your limit)") {
                            vcpu = s.vcpu
                            memoryGib = s.memoryGib
                        }
                        .disabled(!fits(s))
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
                SizeStepper(label: "CPU", unit: "vCPU", value: $vcpu, range: 1...maxVCPU)
                SizeStepper(label: "Memory", unit: "GiB", value: $memoryGib, range: 1...maxMemory)
            }
            .padding(14)
            .surface(Palette.canvas, radius: 12)
            if !aws, provider?.maxMemoryGib != nil || provider?.maxVcpu != nil {
                Text("\(provider?.title ?? "This provider") allows up to \(maxVCPU) vCPU and \(maxMemory) GiB per box on your plan.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text((aws ? AWSFormat.instanceType(vcpu: vcpu, memoryGib: memoryGib) + " · about " : "About ")
                         + "\(CloudFormat.hourly(price(vcpu: vcpu, memoryGib: memoryGib))) while it runs")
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

/// The sizes the Size menu offers; the sliders pick anything in between.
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
    @State private var asking = false
    @State private var error: String?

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
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Button("Cancel") { done() }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if asking { ProgressView().controlSize(.small) }
                Button("Resize") { resize() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking || unchanged)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 600)
        .background(Palette.card)
    }

    private func resize() {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                try await store.client.resize(box, vcpu: vcpu, memoryGib: memoryGib)
                await store.refreshMachines()
                done()
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}

/// A labelled − value + stepper with a slider, for CPU or memory.
struct SizeStepper: View {
    let label: String
    let unit: String
    @Binding var value: Int
    let range: ClosedRange<Int>

    var body: some View {
        HStack(spacing: 12) {
            Text(label).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).frame(width: 70, alignment: .leading)
            Slider(value: Binding(get: { Double(value) }, set: { value = Int($0.rounded()) }),
                   in: Double(range.lowerBound)...Double(max(range.upperBound, range.lowerBound + 1)))
            Stepper("", value: $value, in: range).labelsHidden()
            Text("\(value) \(unit)").font(.ui(size: 13, weight: .semibold).monospacedDigit())
                .foregroundStyle(Palette.text).frame(width: 70, alignment: .trailing)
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
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        let busy = BoxStatus.busy(box)
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Image(systemName: "server.rack").font(.ui(size: 13)).foregroundStyle(Palette.primary)
                Text(machine.name).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Build box · " + CloudMachineFormat.provider(box.provider))
                    .font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 7).frame(height: 18)
                    .background(Palette.raised, in: Pill())
                Spacer()
                HStack(spacing: 6) {
                    if busy != nil {
                        ProgressView().controlSize(.mini)
                    } else {
                        Circle().fill(BoxStatus.dot(box).color).frame(width: 7, height: 7)
                    }
                    Text(BoxStatus.short(box)).lineLimit(1)
                }
                .font(.ui(size: 12)).foregroundStyle(Palette.text2)
            }
            if let repos = box.repos, !repos.isEmpty {
                HStack(spacing: 6) {
                    Text("For").foregroundStyle(Palette.muted)
                    ForEach(repos, id: \.self) { r in
                        HStack(spacing: 5) { RepoBadge(name: r); Text(r) }
                    }
                }
                .font(.ui(size: 12)).foregroundStyle(Palette.text2)
            }
            VStack(alignment: .leading, spacing: 4) {
                Label(CloudFormat.size(box), systemImage: "cpu")
                Label(CloudFormat.both(box), systemImage: "dollarsign.circle")
                HStack(spacing: 10) {
                    if !CloudFormat.soFar(box.costSoFar).isEmpty { Text(CloudFormat.soFar(box.costSoFar)) }
                    if let m = box.autoStopMinutes {
                        Text("Stops itself after \(m < 60 ? "\(m) min" : "\(m / 60) h") idle")
                    }
                }
                .foregroundStyle(Palette.faint)
            }
            .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            if let sync = box.sync {
                BoxSyncSection(sync: sync)
            }
            if let busy {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text(busy).font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    if BoxStatus.slow(box) {
                        Text("still working…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    }
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
            }
            if let r = box.resize {
                HStack(spacing: 8) {
                    if box.isResizing { ProgressView().controlSize(.small) }
                    Text(r.label).font(.ui(size: 13))
                        .foregroundStyle(box.isResizing ? Palette.text2 : Palette.danger)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
            }
            if box.phase == "setup not confirmed" && busy == nil {
                Text("Lasagna can't confirm this box's tools were installed. Re-run setup to install and check them.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.warning)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if (box.phase == "failed" || box.state == "failed") && busy == nil {
                VStack(alignment: .leading, spacing: 6) {
                    Text(box.error ?? "It didn't come up.").font(.ui(size: 12)).foregroundStyle(Palette.danger)
                    if let log = box.logTail, !log.isEmpty { logBox(log) }
                }
            }
            if box.phase == "ready", let v = box.versions, !v.isEmpty, busy == nil {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Installed").font(.ui(size: 11, weight: .semibold)).foregroundStyle(Palette.muted)
                    logBox(v)
                }
            }
            if let e = box.actionError, !e.isEmpty, busy == nil {
                Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
            }
            if !box.isResizing {
                HStack(spacing: 8) {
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
                    if asking { ProgressView().controlSize(.small) }
                    Spacer()
                }
                .disabled(asking || !BoxStatus.canAct(box))
                if box.state == "running" || box.state == "stopped" {
                    HStack(spacing: 10) {
                        Button("Make it a Lasagna machine…") { making = true }.buttonStyle(LasagnaButton())
                            .disabled(asking || !BoxStatus.canAct(box))
                        Text(Self.makeNote(box.sync?.works?.count ?? 0))
                            .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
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
        asking = true
        error = nil
        Task {
            do {
                try await store.client.cloudMachine(box, action)
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}
