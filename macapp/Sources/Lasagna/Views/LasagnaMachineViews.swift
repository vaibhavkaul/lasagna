import AppKit
import SwiftUI

// A cloud Lasagna machine's page in Settings > Machines: what it is, the
// stages that bring it up (with the sign-in cards, the repos and the Claude
// setup when they wait on the person), sleeping and waking, and Destroy.

/// "Daytona", "AWS" or "SSH", in the joined-machine colour.
struct ProviderChip: View {
    let provider: String
    var small = false

    var body: some View {
        Text(CloudMachineFormat.provider(provider))
            .font(.ui(size: small ? 10.5 : 11.5, weight: .semibold))
            .foregroundStyle(Palette.node)
            .padding(.horizontal, small ? 6 : 8)
            .frame(height: small ? 16 : 20)
            .background(Palette.node.opacity(0.13), in: Pill())
            .fixedSize()
    }
}

/// A short label in a capsule: "secret", "reachable", "SSO".
struct TagChip: View {
    let text: String
    var color: Color = Palette.muted

    var body: some View {
        Text(text)
            .font(.ui(size: 11, weight: .medium))
            .foregroundStyle(color)
            .padding(.horizontal, 7)
            .frame(height: 18)
            .background(color.opacity(0.13), in: Pill())
            .fixedSize()
    }
}

/// A work's machine sleeping or waking, at the foot of its chat.
struct MachineWakeLine: View {
    @Environment(AppStore.self) private var store
    let name: String
    let box: CloudBox
    let waking: Bool

    var body: some View {
        HStack(spacing: 10) {
            if waking {
                ProgressView().controlSize(.small)
                Text("Waking \(name)… (\(CloudMachineFormat.wakeTime(box.provider)))")
                    .foregroundStyle(Palette.text2)
            } else {
                Image(systemName: "moon.zzz").foregroundStyle(Palette.muted)
                Text("\(name) is asleep. A message wakes it, and its agent resumes.")
                    .foregroundStyle(Palette.text2)
                Spacer()
                Button("Wake now") { store.wake(box, name: name) }
                    .buttonStyle(LasagnaButton())
                    .controlSize(.small)
            }
        }
        .font(.ui(size: 13))
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.raised, radius: 10)
    }
}

// MARK: - Stage checklist

/// The stages as a checklist: done ones ticked with what they found and
/// how long they took, the current one highlighted with what it's doing,
/// one waiting on the person marked, the rest greyed with what they'll do.
struct MachineStageList: View {
    let setup: MachineSetup

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(stages) { st in
                StageRow(stage: st, transport: setup.transport, now: st.id == setup.current?.id)
            }
        }
    }

    /// Every stage, in order, with any the daemon didn't list pending.
    private var stages: [MachineStage] {
        StageName.all.map { n in setup.stage(n) ?? MachineStage(name: n, state: StageState.pending) }
    }
}

struct StageRow: View {
    let stage: MachineStage
    var transport: String?
    var now = false

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            icon.frame(width: 18, height: 18).padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                Text(CloudMachineFormat.stageTitle(stage.name))
                    .font(.ui(size: 13, weight: now ? .semibold : .regular))
                    .foregroundStyle(stage.state == StageState.pending ? Palette.muted : Palette.text)
                Text(line)
                    .font(.ui(size: 12))
                    .foregroundStyle(stage.state == StageState.failed ? Palette.danger : Palette.muted)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            if let took = took {
                Text(took).font(.ui(size: 12).monospacedDigit()).foregroundStyle(Palette.faint)
            }
        }
        .padding(.vertical, 7)
        .padding(.horizontal, 8)
        .background(now ? Palette.primary.opacity(0.08) : .clear, in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
    }

    private var line: String {
        switch stage.state {
        case StageState.done: return stage.detail ?? "Done"
        case StageState.running, StageState.waiting:
            return stage.step.map { $0.prefix(1).uppercased() + $0.dropFirst() } ?? CloudMachineFormat.stageHint(stage.name, transport: transport)
        case StageState.failed: return stage.error ?? "It failed"
        default: return CloudMachineFormat.stageHint(stage.name, transport: transport)
        }
    }

    private var took: String? {
        guard stage.state == StageState.done, let s = stage.started, let e = stage.ended, e >= s else { return nil }
        let d = Int(e - s)
        return d < 60 ? "\(d)s" : "\(d / 60)m \(d % 60)s"
    }

    @ViewBuilder private var icon: some View {
        switch stage.state {
        case StageState.done:
            Image(systemName: "checkmark.circle.fill").font(.ui(size: 15)).foregroundStyle(Palette.success)
        case StageState.running:
            ProgressView().controlSize(.small)
        case StageState.waiting:
            Image(systemName: "exclamationmark.circle.fill").font(.ui(size: 15)).foregroundStyle(Palette.warning)
        case StageState.failed:
            Image(systemName: "xmark.circle.fill").font(.ui(size: 15)).foregroundStyle(Palette.danger)
        default:
            Circle().strokeBorder(Palette.input, lineWidth: 1.5).frame(width: 15, height: 15)
        }
    }
}

// MARK: - The machine page

/// A cloud Lasagna machine in Settings > Machines.
struct LasagnaMachineCard: View {
    @Environment(AppStore.self) private var store
    let machine: Machine
    let box: CloudBox
    var live = true
    /// Set by snapshots: what the Repos and Claude setup steps list.
    var previewRepos: [RepoOption]?
    var previewClaude: [ClaudeItem]?
    @State private var asking = false
    @State private var confirmDestroy = false
    @State private var confirmSleep = false
    @State private var error: String?

    private var setup: MachineSetup? { box.machine }
    private var isSSH: Bool { box.provider == "ssh" }
    private var waking: Bool { store.wakingMachines.contains(machine.name) }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            header
            if box.isDestroying {
                destroying
            } else if let setup {
                if !setup.ready || setup.failed != nil {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(setup.failed != nil ? "Becoming a Lasagna machine stopped" : "Becoming a Lasagna machine")
                            .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                        MachineStageList(setup: setup)
                    }
                    .padding(12)
                    .surface(Palette.canvas, radius: 12)
                }
                if let failed = setup.failed { failure(failed) }
                if needsSignIn(setup) {
                    MachineSignInSection(name: machine.name, box: box, signIns: setup.signin,
                                         expired: setup.stage(StageName.signIn)?.state == StageState.done, live: live)
                }
                if setup.stage(StageName.repos)?.state == StageState.waiting {
                    MachineReposStep(name: machine.name, box: box, live: live, options: previewRepos,
                                     plan: store.machinePlans[box.id]?.repos)
                }
                if setup.stage(StageName.claude)?.state == StageState.waiting {
                    ClaudeSetupStep(name: machine.name, box: box, live: live, items: previewClaude,
                                    plan: store.machinePlans[box.id]?.claude)
                }
                checks(setup)
                if setup.ready { readyFacts(setup) }
                sleepSection(setup)
            }
            actions
            if let error = error ?? box.actionError, !error.isEmpty {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 12)
        .confirmationDialog(isSSH ? "Forget \(machine.name)?" : "Destroy \(machine.name)?", isPresented: $confirmDestroy) {
            Button(isSSH ? "Sign out and forget" : "Sign out and destroy", role: .destructive) { act { try await store.client.cloudMachine(box, "delete") } }
        } message: {
            Text(Self.destroyMessage(box: box, works: worksHere))
        }
        .confirmationDialog("Sleep \(machine.name) now?", isPresented: $confirmSleep) {
            Button("Stop its agents and sleep", role: .destructive) { sleepNow(force: true) }
        } message: {
            Text("A work on it is busy. Its agent stops now and resumes when the machine wakes.")
        }
    }

    /// What Destroy says: it signs the box out first.
    static func destroyMessage(box: CloudBox, works: Int) -> String {
        let signOut = "Lasagna signs it out of GitHub and Claude first."
        let worksLine = works == 0 ? "" : works == 1 ? " Its 1 work leaves this Mac's list." : " Its \(works) works leave this Mac's list."
        if box.provider == "ssh" {
            return signOut + " Then it forgets the host; the server itself isn't touched." + worksLine
        }
        return signOut + " Then the box and everything on its disk are deleted at \(CloudMachineFormat.provider(box.provider)). Your repos on this Mac aren't touched." + worksLine
    }

    private var worksHere: Int { store.state.works.filter { $0.node == machine.name }.count }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Image(systemName: "cloud").font(.ui(size: 13)).foregroundStyle(Palette.node)
                Text(machine.name).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                ProviderChip(provider: box.provider)
                Text("Lasagna machine").font(.ui(size: 11, weight: .medium)).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 7).frame(height: 18).background(Palette.raised, in: Pill())
                Spacer()
                HStack(spacing: 6) {
                    if waking || box.isDestroying || (setup.map { $0.current?.state == StageState.running } ?? false) {
                        ProgressView().controlSize(.mini)
                    } else {
                        Circle().fill(CloudMachineFormat.dot(box).color).frame(width: 7, height: 7)
                    }
                    Text(CloudMachineFormat.status(box, waking: waking)).lineLimit(1)
                }
                .font(.ui(size: 12)).foregroundStyle(Palette.text2)
            }
            HStack(spacing: 14) {
                if !isSSH {
                    Label("\(box.vcpu) vCPU · \(box.memoryGib) GiB · \(box.diskGib) GiB disk", systemImage: "cpu")
                    Label(CloudMachineFormat.perHourAwake(box.pricePerHour), systemImage: "dollarsign.circle")
                    if !CloudFormat.soFar(box.costSoFar).isEmpty { Text(CloudFormat.soFar(box.costSoFar)).foregroundStyle(Palette.faint) }
                } else {
                    Label("A host from ~/.ssh/config", systemImage: "terminal")
                }
            }
            .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            if let sync = box.sync, let works = sync.works, !works.isEmpty {
                Text("It keeps building for \(works.count == 1 ? "its work" : "its \(works.count) works"), and agents run on it too.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        }
    }

    /// While Destroy runs: what's happening, and that it carries on if you
    /// leave this page.
    private var destroying: some View {
        HStack(alignment: .top, spacing: 10) {
            ProgressView().controlSize(.small)
            VStack(alignment: .leading, spacing: 4) {
                Text("Destroying \(machine.name)")
                    .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Text("Signing it out of GitHub and Claude, then deleting the box at \(CloudMachineFormat.provider(box.provider)). This carries on if you leave this page; the machine disappears from the list when it's gone.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.dangerSurface.opacity(0.5), radius: 10)
    }

    /// The first stage that failed: why, the end of its output, and Retry.
    private func failure(_ st: MachineStage) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Label("\(CloudMachineFormat.stageTitle(st.name)) failed", systemImage: "exclamationmark.triangle.fill")
                .font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.danger)
            if let e = st.error, !e.isEmpty {
                Text(e).font(.ui(size: 12)).foregroundStyle(Palette.text2).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let log = st.logTail, !log.isEmpty {
                ScrollView {
                    Text(log).font(.ui(size: 11, design: .monospaced)).foregroundStyle(Palette.text2)
                        .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 120)
                .padding(8)
                .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
            }
            HStack(spacing: 8) {
                Button("Retry") { act { _ = try await store.client.resumeMachine(box.provider, box.id) } }
                    .buttonStyle(LasagnaButton(kind: .primary))
                Text("It picks up at this stage; the ones before it stay done.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.dangerSurface.opacity(0.5), radius: 10)
    }

    /// The sign-in cards show while the stage waits, and again whenever a
    /// sign-in on a machine that's up runs out.
    private func needsSignIn(_ s: MachineSetup) -> Bool {
        guard let st = s.stage(StageName.signIn) else { return false }
        if st.state == StageState.waiting || st.state == StageState.running { return true }
        return st.state == StageState.done && s.connected && (!s.signin.github.isSignedIn || !s.signin.claude.isSignedIn)
    }

    @ViewBuilder private func checks(_ s: MachineSetup) -> some View {
        let failing = (s.checks ?? []).filter { !$0.ok }
        if !failing.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text("Setup checks").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                ForEach(failing) { c in
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: c.optional == true ? "minus.circle" : "exclamationmark.circle.fill")
                            .foregroundStyle(c.optional == true ? Palette.faint : Palette.warning)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(c.name + (c.optional == true ? " (optional)" : "")).font(.ui(size: 13)).foregroundStyle(Palette.text)
                            if let d = c.detail { Text(d).font(.ui(size: 12)).foregroundStyle(Palette.muted) }
                        }
                        Spacer()
                        if c.fix != nil {
                            Button("Fix") { act { _ = try await store.client.fixMachineCheck(box.provider, box.id, name: c.name) } }
                                .buttonStyle(LasagnaButton())
                                .help(c.fix ?? "")
                        }
                    }
                }
            }
            .padding(12)
            .surface(Palette.canvas, radius: 10)
        }
    }

    /// A machine that's up: how it reaches this Mac, who it's signed in
    /// as, what's on it.
    private func readyFacts(_ s: MachineSetup) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            fact("Reaches this Mac", s.transport == "relay" ? "Through a relay over the provider's SSH link"
                 : "Through an ssh tunnel this Mac opens" + (s.transportUp || box.isAsleep ? "" : " (down: \(s.transportError ?? "reconnecting"))"))
            fact("Signed in", "GitHub " + (s.signin.github.account ?? (s.signin.github.isSignedIn ? "yes" : "no"))
                 + " · Claude " + (s.signin.claude.account ?? (s.signin.claude.isSignedIn ? "yes" : "no")))
            if let r = s.repos, !r.isEmpty { fact("Repos", r.joined(separator: ", ")) }
            if let c = s.claude, !c.isEmpty { fact("Claude setup", "\(c.count) item\(c.count == 1 ? "" : "s") copied") }
        }
        .font(.ui(size: 12))
    }

    private func fact(_ k: String, _ v: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(k).foregroundStyle(Palette.muted).frame(width: 120, alignment: .leading)
            Text(v).foregroundStyle(Palette.text2).textSelection(.enabled)
            Spacer(minLength: 0)
        }
    }

    @ViewBuilder private func sleepSection(_ s: MachineSetup) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Sleep").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
            if s.canSleep && !isSSH {
                HStack(spacing: 8) {
                    Text("Sleeps").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    Picker("", selection: Binding(get: { s.sleepMinutes }, set: { m in
                        act { _ = try await store.client.setMachineSleep(box.provider, box.id, minutes: m) }
                    })) {
                        ForEach(Self.sleepChoices(s.sleepMinutes), id: \.self) { m in
                            Text(CloudMachineFormat.minutes(m)).tag(m)
                        }
                    }
                    .labelsHidden().fixedSize()
                    Text("after its last work goes idle").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                    Spacer()
                }
                Text("It stays awake while any of its works is running or waiting on you. Opening one of its works, or sending it a message, wakes it in \(CloudMachineFormat.wakeTime(box.provider)).")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Text("Lasagna can't start or stop this host, so it never sleeps it.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.canvas, radius: 10)
    }

    /// The sleep-after choices, with the machine's own if it's another.
    static func sleepChoices(_ current: Int) -> [Int] {
        Array(Set([10, 15, 30, 60, 120, 240, max(current, 1)])).sorted()
    }

    private var actions: some View {
        HStack(spacing: 8) {
            if !isSSH, setup?.canSleep ?? true {
                if box.isAsleep {
                    Button(waking ? "Waking…" : "Wake") { if live { store.wake(box, name: machine.name) } }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(waking)
                } else if setup?.ready == true {
                    Button("Sleep now") { sleepNow(force: false) }
                        .buttonStyle(LasagnaButton())
                }
            }
            Button(isSSH ? "Forget…" : "Destroy…") { confirmDestroy = true }
                .buttonStyle(LasagnaButton(kind: .danger))
                .help(isSSH ? "Signs it out of GitHub and Claude, then forgets the host" : "Signs it out of GitHub and Claude, then deletes the box")
            if asking { ProgressView().controlSize(.small) }
            Spacer()
        }
        .disabled(asking || box.isDestroying)
    }

    private func sleepNow(force: Bool) {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                _ = try await store.client.sleepMachineNow(box.provider, box.id, force: force)
                await store.refreshMachines()
            } catch let e as DaemonError where e.status == 409 && !force {
                confirmSleep = true
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }

    private func act(_ f: @escaping () async throws -> Void) {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                try await f()
                await store.refreshMachines()
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}

// MARK: - Make a build box a machine, adopt a sandbox

/// "Make it a Lasagna machine…" on a build box: what changes, and the
/// sleep rule, then Make it.
struct MakeMachineSheet: View {
    @Environment(AppStore.self) private var store
    let name: String
    let provider: String
    let id: String
    /// Works it builds for, which it keeps doing.
    var works = 0
    var adopting = false
    var live = true
    let done: (Bool) -> Void
    @State private var sleepMinutes = 30
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(adopting ? "Add \(name) as a Lasagna machine" : "Make \(name) a Lasagna machine")
                .font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Agents will run there, with its own GitHub and Claude sign-ins. You can send it work like any other machine.")
                .font(.ui(size: 13)).foregroundStyle(Palette.text2)
                .fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: 6) {
                bullet("Lasagna installs itself, tmux, gh and Claude Code there, at this Mac's versions.")
                bullet("It connects back to this Mac through the SSH link Lasagna already uses. Nothing is opened to the internet.")
                bullet("You approve two sign-ins in this Mac's browser, then pick the repos and the parts of your Claude setup to copy.")
                if works > 0 {
                    bullet("It keeps building for its \(works == 1 ? "work" : "\(works) works").")
                }
                if adopting {
                    bullet("Lasagna adds its labels to the sandbox and keeps its disk when it stops.")
                }
            }
            HStack(spacing: 8) {
                Text("Sleeps").font(.ui(size: 13)).foregroundStyle(Palette.text2)
                Picker("", selection: $sleepMinutes) {
                    ForEach([15, 30, 60, 120], id: \.self) { Text(CloudMachineFormat.minutes($0)).tag($0) }
                }
                .labelsHidden().fixedSize()
                Text("after its last work goes idle").font(.ui(size: 13)).foregroundStyle(Palette.text2)
            }
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Button("Cancel") { done(false) }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if asking { ProgressView().controlSize(.small) }
                Button(adopting ? "Add it" : "Make it a Lasagna machine") { make() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 540)
        .background(Palette.card)
    }

    private func bullet(_ s: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("•").foregroundStyle(Palette.muted)
            Text(s).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func make() {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do {
                _ = try await store.client.makeLasagnaMachine(MakeMachine(provider: provider, id: id, sleepMinutes: sleepMinutes))
                await store.refreshMachines()
                done(true)
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}

/// "Add a sandbox you made": the boxes in each provider's account that
/// Lasagna didn't make, to adopt as Lasagna machines.
struct AdoptSandboxSheet: View {
    @Environment(AppStore.self) private var store
    var live = true
    var preview: [AdoptableBox]?
    let done: (String?) -> Void
    @State private var boxes: [AdoptableBox] = []
    @State private var loading = true
    @State private var chosen: AdoptableBox?
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Add a sandbox you made").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Sandboxes in your accounts that Lasagna didn't make. Lasagna installs itself on the one you pick and walks you through the rest.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            let others = boxes.filter { $0.lasagna != true }
            if loading && preview == nil {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text("Looking in your accounts…").foregroundStyle(Palette.muted) }
                    .font(.ui(size: 13))
            } else if others.isEmpty {
                EmptyNote(symbol: "shippingbox", title: "No other sandboxes",
                          detail: "Make one in your provider's dashboard, then look again.")
                    .frame(maxWidth: .infinity)
            } else {
                VStack(spacing: 0) {
                    ForEach(others) { b in row(b) }
                }
                .surface(Palette.canvas, radius: 10)
            }
            if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
            }
            HStack {
                Spacer()
                Button("Cancel") { done(nil) }.buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .padding(22)
        .frame(width: 560)
        .background(Palette.card)
        .task {
            if let preview { boxes = preview; loading = false; return }
            guard live else { return }
            do { boxes = try await store.client.adoptableBoxes() } catch { self.error = error.localizedDescription }
            loading = false
        }
        .sheet(item: $chosen) { b in
            MakeMachineSheet(name: b.name, provider: b.provider, id: b.id, adopting: true, live: live) { ok in
                chosen = nil
                if ok { done(b.id) }
            }
            .environment(store)
        }
    }

    private func row(_ b: AdoptableBox) -> some View {
        HStack(spacing: 10) {
            Image(systemName: "shippingbox").foregroundStyle(Palette.muted)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(b.name).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    ProviderChip(provider: b.provider, small: true)
                }
                Text("\(b.vcpu) vCPU · \(b.memoryGib) GiB · \(b.state)" + (b.pricePerHour > 0 ? " · " + CloudFormat.hourly(b.pricePerHour) : ""))
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                if b.ephemeral == true {
                    Text("Ephemeral: it loses its disk when it stops, so it can't be a machine.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.warning)
                }
            }
            Spacer()
            Button("Add…") { chosen = b }
                .buttonStyle(LasagnaButton())
                .disabled(b.ephemeral == true)
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }
}
