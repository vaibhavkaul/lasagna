import AppKit
import MarkdownUI
import SwiftUI

/// The app's icon: the bundle's, or, in a build run without one, the mark
/// on a tile.
struct AppIcon: View {
    var size: CGFloat = 64

    var body: some View {
        if Bundle.main.object(forInfoDictionaryKey: "CFBundleIconFile") != nil {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable()
                .frame(width: size, height: size)
        } else {
            RoundedRectangle(cornerRadius: size * 0.22, style: .continuous)
                .fill(LinearGradient(colors: [Color(hex: 0xfff7e8), Color(hex: 0xf6e3c0)], startPoint: .top, endPoint: .bottom))
                .overlay(LasagnaMark().scaleEffect(size / 26))
                .shadow(color: .black.opacity(0.18), radius: 3, y: 1)
                .frame(width: size, height: size)
        }
    }
}

/// The update window, Sparkle's layout built natively: a new version with
/// its notes and the three buttons, the progress of installing it, what
/// went wrong, or that this Mac is up to date.
struct UpdateWindow: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let u = store.updates
        Group {
            switch u.phase {
            case .idle, .available:
                if u.latest != nil {
                    UpdateAvailableView()
                } else {
                    UpToDateView()
                }
            case .checking:
                CheckingView()
            case .upToDate:
                UpToDateView()
            case .working(let p):
                UpdateProgressView(progress: p)
            case .failed(let why, let retry):
                UpdateFailedView(message: why, retry: retry)
            case .installed(let v):
                UpdatedMachinesView(version: v)
            }
        }
        .background(Palette.card)
    }
}

/// "A new version of Lasagna is available!", its notes, joined machines
/// that are behind, and Skip / Later / Install and Relaunch.
struct UpdateAvailableView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let u = store.updates
        let s = u.status
        let latest = u.latest ?? ""
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 10) {
                Text("A new version of Lasagna is available!")
                    .font(.ui(size: 15, weight: .bold))
                    .foregroundStyle(Palette.text)
                (Text(latest).bold() + Text(" is available; you have \(u.current).")
                    + Text(s?.prerelease == true ? " This is a beta." : ""))
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text2)
                Text("Release Notes:")
                    .font(.ui(size: 12, weight: .semibold))
                    .foregroundStyle(Palette.text2)
                    .padding(.top, 4)
                ReleaseNotes(markdown: s?.notes ?? "", url: s?.url)
                MachinesBehind(nodes: u.behind(store.nodes), target: latest)
                Toggle("Automatically download and install updates in the future", isOn: Binding(
                    get: { s?.settings.autoInstall ?? false },
                    set: { u.set(UpdateSettings(autoInstall: $0)) }))
                    .toggleStyle(.checkbox)
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
                HStack {
                    Button("Skip This Version") { u.skip() }
                        .buttonStyle(LasagnaButton())
                    Spacer()
                    Button("Remind Me Later") { u.later() }
                        .buttonStyle(LasagnaButton())
                        .keyboardShortcut(.cancelAction)
                    Button(u.staged == latest ? "Restart to Update" : "Install and Relaunch") { u.install() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                }
                .padding(.top, 2)
            }
        }
        .padding(20)
        .frame(width: 640, height: 500, alignment: .top)
    }
}

/// A release's notes, rendered from its Markdown, in a scrolling box.
struct ReleaseNotes: View {
    let markdown: String
    var url: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                if markdown.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text("This release has no notes.").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                } else {
                    Markdown(markdown).markdownTheme(.lasagna)
                }
                if let url, let link = URL(string: url) {
                    SwiftUI.Link("View on GitHub", destination: link).font(.ui(size: 12))
                }
            }
            .textSelection(.enabled)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxHeight: .infinity)
        .background(Palette.canvas, in: RoundedRectangle(cornerRadius: Theme.r(8)))
        .overlay(RoundedRectangle(cornerRadius: Theme.r(8)).stroke(Palette.border))
    }
}

/// Joined machines older than the version being installed: each with
/// Update it too, or where to update it when it can't be asked.
struct MachinesBehind: View {
    @Environment(AppStore.self) private var store
    let nodes: [Node]
    let target: String

    var body: some View {
        if !nodes.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text(nodes.count == 1 ? "A joined machine is behind:" : "Joined machines that are behind:")
                    .font(.ui(size: 12, weight: .semibold))
                    .foregroundStyle(Palette.text2)
                ForEach(nodes) { n in
                    HStack(spacing: 8) {
                        Image(systemName: "desktopcomputer").foregroundStyle(Palette.muted).frame(width: 16)
                        Text("\(n.name) is on \(n.version ?? "an older version")")
                            .font(.ui(size: 12))
                            .foregroundStyle(Palette.text)
                        Spacer()
                        NodeUpdateState(node: n, target: target)
                    }
                }
            }
            .padding(10)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
        }
    }
}

/// A behind machine's part of the list: its update under way or done, a
/// button, or why it can't be updated from here.
struct NodeUpdateState: View {
    @Environment(AppStore.self) private var store
    let node: Node
    let target: String

    var body: some View {
        let asked = store.updates.askedNodes.contains(node.id)
        Group {
            if node.isUpdating || (asked && node.update == nil) {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("Updating…")
                }
                .foregroundStyle(Palette.muted)
            } else if node.update?.state == "updated" {
                Label("Updated", systemImage: "checkmark.circle.fill").foregroundStyle(Palette.success)
            } else if let e = node.update?.error, node.update?.state == "failed" || node.update?.state == "unsupported" {
                Text(e).foregroundStyle(Palette.danger).lineLimit(1).help(e)
            } else if !node.connected {
                Text("Offline: update it on that machine").foregroundStyle(Palette.muted)
            } else if !node.has("update") {
                Text("Update it on that machine").foregroundStyle(Palette.muted)
                    .help("It runs an older Lasagna that can't be updated from here: run `lasagna update` there.")
            } else {
                Button("Update it too") { store.updates.updateNode(node) }
                    .buttonStyle(LasagnaButton(kind: .quiet))
            }
        }
        .font(.ui(size: 12))
    }
}

/// Downloading (MB of MB) -> Verifying -> Installing -> Relaunching, in
/// the same window.
struct UpdateProgressView: View {
    let progress: UpdateProgress

    var body: some View {
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 12) {
                Text(progress.reverting ? "Going back to Lasagna \(progress.version)" : "Updating Lasagna to \(progress.version)")
                    .font(.ui(size: 15, weight: .bold))
                    .foregroundStyle(Palette.text)
                HStack(spacing: 6) {
                    ForEach(UpdateStep.allCases, id: \.self) { step in
                        StepPill(step: step, current: progress.step)
                        if step != .relaunching {
                            Image(systemName: "chevron.right").font(.ui(size: 9, weight: .semibold)).foregroundStyle(Palette.faint)
                        }
                    }
                }
                VStack(alignment: .leading, spacing: 6) {
                    if progress.step == .downloading, let f = progress.fraction {
                        ProgressView(value: f)
                    } else if progress.step == .relaunching {
                        ProgressView(value: 1)
                    } else {
                        ProgressView().progressViewStyle(.linear)
                    }
                    Text(line)
                        .font(.ui(size: 12))
                        .foregroundStyle(Palette.muted)
                        .monospacedDigit()
                }
                Label("Your agents keep running; only the app and daemon restart.", systemImage: "info.circle")
                    .font(.ui(size: 12))
                    .foregroundStyle(Palette.text2)
                Spacer(minLength: 0)
            }
        }
        .padding(20)
        .frame(width: 520, height: 210, alignment: .top)
    }

    private var line: String {
        switch progress.step {
        case .downloading:
            let what = progress.detail == "Lasagna.app.zip" ? "Lasagna.app" : "the lasagna command"
            return progress.done > 0 ? "Downloading \(what): \(progress.bytes)" : "Downloading \(what)…"
        case .verifying: return "Checking the download against the release's checksums…"
        case .installing: return progress.detail.isEmpty ? "Installing…" : progress.detail + "…"
        case .relaunching: return "Relaunching Lasagna…"
        }
    }
}

/// One step of the progress: done, current, or to come.
struct StepPill: View {
    let step: UpdateStep
    let current: UpdateStep

    var body: some View {
        let done = step.rawValue < current.rawValue
        let now = step == current
        HStack(spacing: 4) {
            if done { Image(systemName: "checkmark").font(.ui(size: 10, weight: .bold)) }
            Text(step.title)
        }
        .font(.ui(size: 12, weight: now ? .semibold : .regular))
        .foregroundStyle(now ? Palette.text : done ? Palette.success : Palette.faint)
        .padding(.horizontal, 8)
        .padding(.vertical, 3)
        .background(now ? Palette.raised : .clear, in: Capsule())
    }
}

/// What stopped the update; the old version still works.
struct UpdateFailedView: View {
    @Environment(AppStore.self) private var store
    let message: String
    let retry: UpdateAction

    var body: some View {
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 10) {
                Text(retry == .check ? "Couldn't check for updates" : "The update didn't finish")
                    .font(.ui(size: 15, weight: .bold))
                    .foregroundStyle(Palette.text)
                if retry != .check {
                    Text("Nothing was replaced: Lasagna \(store.updates.current) is still installed and working.")
                        .font(.ui(size: 13))
                        .foregroundStyle(Palette.text2)
                }
                ScrollView {
                    Text(message)
                        .font(Theme.mono)
                        .foregroundStyle(Palette.danger)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                }
                .frame(maxHeight: 90)
                .background(Palette.dangerSurface, in: RoundedRectangle(cornerRadius: Theme.r(8)))
                HStack {
                    Spacer()
                    Button("Cancel") { store.updates.close() }
                        .buttonStyle(LasagnaButton())
                        .keyboardShortcut(.cancelAction)
                    Button("Try Again") { store.updates.retry(retry) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                }
            }
        }
        .padding(20)
        .frame(width: 520, height: 260, alignment: .top)
    }
}

/// Check for Updates… while it looks.
struct CheckingView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 12) {
                Text("Checking for updates…").font(.ui(size: 15, weight: .bold)).foregroundStyle(Palette.text)
                ProgressView().progressViewStyle(.linear)
                HStack {
                    Spacer()
                    Button("Cancel") { store.updates.close() }.buttonStyle(LasagnaButton())
                }
            }
        }
        .padding(20)
        .frame(width: 440, height: 140, alignment: .top)
    }
}

/// "You're up to date", after Check for Updates… found nothing newer.
struct UpToDateView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let u = store.updates
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 8) {
                Text("You're up to date: Lasagna \(u.current)")
                    .font(.ui(size: 15, weight: .bold))
                    .foregroundStyle(Palette.text)
                Text("It's the newest version on the \(u.status?.settings.channel == UpdateSettings.beta ? "Beta" : "Stable") channel.")
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text2)
                HStack {
                    Spacer()
                    Button("OK") { u.close() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                }
                .padding(.top, 6)
            }
        }
        .padding(20)
        .frame(width: 440, height: 140, alignment: .top)
    }
}

/// After this Mac updated: every joined machine with where it stands,
/// live. While some are behind it offers to update them; once all match,
/// it says so and only offers Done.
struct UpdatedMachinesView: View {
    @Environment(AppStore.self) private var store
    let version: String

    var body: some View {
        let behind = store.updates.behind(store.nodes)
        let updatable = behind.filter(\.canUpdate)
        let allDone = behind.isEmpty
        HStack(alignment: .top, spacing: 18) {
            AppIcon(size: 64)
            VStack(alignment: .leading, spacing: 10) {
                Text(allDone ? "Lasagna \(version) is installed everywhere" : "Lasagna \(version) is installed on this Mac")
                    .font(.ui(size: 15, weight: .bold))
                    .foregroundStyle(Palette.text)
                Text(allDone ? "All your machines are up to date." : "Update your other machines to match; their agents keep running too.")
                    .font(.ui(size: 13))
                    .foregroundStyle(Palette.text2)
                MachinesStatus(nodes: store.nodes, behind: behind, target: version)
                HStack {
                    Spacer()
                    if allDone {
                        Button("Done") { store.updates.close() }
                            .buttonStyle(LasagnaButton(kind: .primary))
                            .keyboardShortcut(.defaultAction)
                    } else {
                        Button("Later") { store.updates.close() }
                            .buttonStyle(LasagnaButton())
                            .keyboardShortcut(.cancelAction)
                        if !updatable.isEmpty {
                            Button(updatable.count == 1 ? "Update \(updatable[0].name)" : "Update \(updatable.count) machines") {
                                store.updates.updateNodes(updatable)
                            }
                            .buttonStyle(LasagnaButton(kind: .primary))
                            .keyboardShortcut(.defaultAction)
                        }
                    }
                }
            }
        }
        .padding(20)
        .frame(width: 520, alignment: .top)
        .fixedSize(horizontal: false, vertical: true)
    }
}

/// Every joined machine: a tick and its version when it matches, else
/// where its update stands (or a button).
struct MachinesStatus: View {
    let nodes: [Node]
    let behind: [Node]
    let target: String

    var body: some View {
        if !nodes.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(nodes) { n in
                    HStack(spacing: 8) {
                        Image(systemName: "desktopcomputer").foregroundStyle(Palette.muted).frame(width: 16)
                        Text(n.name).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.text)
                        if behind.contains(where: { $0.id == n.id }) {
                            Text("on \(n.version ?? "an older version")").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                            Spacer()
                            NodeUpdateState(node: n, target: target)
                        } else {
                            Spacer()
                            Label(n.version ?? target, systemImage: "checkmark.circle.fill")
                                .font(.ui(size: 12))
                                .foregroundStyle(Palette.success)
                        }
                    }
                }
            }
            .padding(10)
            .background(Palette.raised, in: RoundedRectangle(cornerRadius: Theme.r(8)))
        }
    }
}

/// Lasagna > About Lasagna: the icon, name, version and build, Check for
/// Updates, and the releases on GitHub.
struct AboutView: View {
    @Environment(AppStore.self) private var store
    static let releases = URL(string: "https://github.com/vaibhavkaul/lasagna/releases")!

    var body: some View {
        VStack(spacing: 10) {
            AppIcon(size: 96)
            Text("Lasagna").font(.ui(size: 20, weight: .bold)).foregroundStyle(Palette.text)
            Text("Version \(UpdateCheck.appVersion) (\(UpdateCheck.appBuild))")
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
                .textSelection(.enabled)
            if let d = store.updates.status?.current, d != UpdateCheck.tagged(UpdateCheck.appVersion) {
                Text("Daemon \(d)").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            Button("Check for Updates") { store.updates.check() }
                .buttonStyle(LasagnaButton(kind: .primary))
                .padding(.top, 6)
            SwiftUI.Link("Releases on GitHub", destination: Self.releases).font(.ui(size: 12))
        }
        .padding(28)
        .frame(width: 320)
        .background(Palette.card)
    }
}

/// Settings > General > Updates. Stored in the daemon's config, so every UI
/// on this Mac agrees.
struct UpdateSettingsSection: View {
    @Environment(AppStore.self) private var store
    @State private var confirmRevert = false

    var body: some View {
        let u = store.updates
        let s = u.status
        Section("Updates") {
            Toggle("Check for updates automatically", isOn: Binding(
                get: { s?.settings.autoCheck ?? true }, set: { u.set(UpdateSettings(autoCheck: $0)) }))
            Toggle("Download and install updates automatically", isOn: Binding(
                get: { s?.settings.autoInstall ?? false }, set: { u.set(UpdateSettings(autoInstall: $0)) }))
            Text("New versions download in the background; nothing restarts until you choose Restart to Update.")
                .font(Theme.meta).foregroundStyle(.secondary)
            Picker("Channel", selection: Binding(
                get: { s?.settings.channel ?? UpdateSettings.stable }, set: { u.set(UpdateSettings(channel: $0)) })) {
                Text("Stable").tag(UpdateSettings.stable)
                Text("Beta (includes pre-releases)").tag(UpdateSettings.beta)
            }
            LabeledContent("Version") { Text(u.current).textSelection(.enabled) }
            LabeledContent {
                Button("Check Now") { u.check() }.disabled(u.working)
            } label: {
                Text("Last checked")
                Text(Self.lastChecked(s)).font(Theme.meta)
            }
            if let v = u.staged {
                LabeledContent("Lasagna \(v) is downloaded") {
                    Button("Restart to Update") { u.install() }.disabled(u.working)
                }
            }
            if let prev = s?.previous, !prev.isEmpty, prev != u.current {
                LabeledContent {
                    Button("Revert to \(prev)") { confirmRevert = true }.disabled(u.working)
                } label: {
                    Text("Previous version")
                    Text("Kept from the last update: \(prev)").font(Theme.meta)
                }
                .confirmationDialog("Go back to Lasagna \(prev)?", isPresented: $confirmRevert) {
                    Button("Revert to \(prev)") { u.revert() }
                } message: {
                    Text("It reinstalls \(prev) the same way as an update. Your agents keep running.")
                }
            }
        }
    }

    static func lastChecked(_ s: UpdateStatus?, now: Date = Date()) -> String {
        guard let d = s?.checkedAt, (s?.checked ?? 0) > 0 else { return "Never" }
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .full
        var text = f.localizedString(for: d, relativeTo: now)
        if let e = s?.checkError, !e.isEmpty { text += " (failed: \(e))" }
        return text
    }
}

/// "Restart to update" in the sidebar's foot, once a new version is
/// downloaded; "Update available" while one is known but not downloaded.
struct UpdateFootRow: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        let u = store.updates
        if let v = u.staged {
            FootRow(symbol: "arrow.clockwise.circle.fill", title: "Restart to update", help: "Install Lasagna \(v) and relaunch; agents keep running") {
                Text(v).foregroundStyle(Palette.primary)
            } action: { u.install() }
        } else if let v = u.latest, u.status?.notice == true {
            FootRow(symbol: "arrow.down.circle", title: "Update available", help: "Lasagna \(v) is out") {
                if u.status?.downloading == true {
                    ProgressView().controlSize(.mini)
                } else {
                    Text(v).foregroundStyle(Palette.faint)
                }
            } action: {
                u.phase = .available
                u.openWindow?()
            }
        }
    }
}

/// The app menu's items: About, Check for Updates…, and Restart to Update
/// once a new version is downloaded.
struct AppMenuItems: View {
    let store: AppStore
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Button("About Lasagna") { openWindow(id: "about") }
        Button("Check for Updates…") {
            store.updates.openWindow = { openWindow(id: "update") }
            store.updates.check()
        }
        .disabled(store.updates.working)
        if store.updates.staged != nil {
            Button("Restart to Update") {
                store.updates.openWindow = { openWindow(id: "update") }
                store.updates.install()
            }
            .disabled(store.updates.working)
        }
    }
}
