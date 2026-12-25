import AppKit
import SwiftUI

/// ⌘,: the app's settings, and the daemon's web UI, machines and Jira.
struct SettingsView: View {
    @AppStorage(SettingsTab.key) private var tab = SettingsTab.yourLasagna

    var body: some View {
        TabView(selection: $tab) {
            YourLasagnaSettings().tabItem { Label("Your Lasagna", systemImage: "square.stack.3d.up") }.tag(SettingsTab.yourLasagna)
            GeneralSettings().tabItem { Label("General", systemImage: "gearshape") }.tag(SettingsTab.general)
            AppearanceSettings().tabItem { Label("Appearance", systemImage: "paintpalette") }.tag(SettingsTab.appearance)
            WebSettings().tabItem { Label("Web", systemImage: "globe") }.tag(SettingsTab.web)
            MachinesSettings().tabItem { Label("Machines", systemImage: "desktopcomputer") }.tag(SettingsTab.machines)
            AgentSettings().tabItem { Label("Agents", systemImage: "terminal") }.tag(SettingsTab.agents)
            ModelsSettings().tabItem { Label("Models", systemImage: "cpu") }.tag(SettingsTab.models)
            VoiceSettings().tabItem { Label("Voice", systemImage: "mic") }.tag(SettingsTab.voice)
            JiraSettings().tabItem { Label("Jira", systemImage: "ticket") }.tag(SettingsTab.jira)
        }
        .frame(width: 820, height: 600)
        .onAppear {
            // Approvals was a tab before.
            if tab == "approvals" { tab = SettingsTab.yourLasagna }
        }
    }
}

/// The Settings tabs, remembered so ⇧⌘M can open Machines.
enum SettingsTab {
    static let key = "settingsTab"
    static let yourLasagna = "yourLasagna"
    static let general = "general"
    static let appearance = "appearance"
    static let web = "web"
    static let machines = "machines"
    static let agents = "agents"
    static let models = "models"
    static let voice = "voice"
    static let jira = "jira"
}

struct GeneralSettings: View {
    @Environment(AppStore.self) private var store
    @State private var loginItem = LoginItem.isOn
    @State private var loginError: String?
    @State private var hotKeyTaken = false
    @State private var newWorkHotKeyTaken = false

    var body: some View {
        @Bindable var settings = store.settings
        Form {
            Section {
                Toggle("Open Lasagna at login", isOn: Binding(get: { loginItem }, set: { on in
                    do {
                        try LoginItem.set(on)
                        loginError = nil
                    } catch {
                        loginError = error.localizedDescription
                    }
                    loginItem = LoginItem.isOn
                }))
                if LoginItem.needsApproval {
                    Text("Allow it in System Settings → General → Login Items.").font(Theme.meta).foregroundStyle(.secondary)
                }
                if let loginError { ErrorText(loginError) }
                Toggle("Start Lasagna's daemon when the app opens", isOn: $settings.startDaemon)
                Toggle(isOn: $settings.reopenWorkWindows) {
                    Text("Reopen work windows at launch")
                    Text("Works you opened in their own window come back where they were.")
                }
            }
            Section {
                LabeledContent("Bring Lasagna forward") {
                    HotKeyRecorder(combo: $settings.hotKey)
                        .onChange(of: settings.hotKey) { hotKeyTaken = !store.registerHotKey() }
                }
                if hotKeyTaken {
                    Text("Another app holds that shortcut; pick another.").font(Theme.meta).foregroundStyle(Palette.danger)
                }
                LabeledContent("Quick new work") {
                    HotKeyRecorder(combo: $settings.newWorkHotKey)
                        .onChange(of: settings.newWorkHotKey) { newWorkHotKeyTaken = !store.registerNewWorkHotKey() }
                }
                if newWorkHotKeyTaken {
                    Text("Another app holds that shortcut; pick another.").font(Theme.meta).foregroundStyle(Palette.danger)
                }
            }
            Section("Notify me when") {
                ForEach(NoteKind.allCases) { k in
                    Toggle(k.title, isOn: Binding(get: { settings.notifies(k) }, set: { settings.notify[k] = $0 }))
                }
            }
            UpdateSettingsSection()
        }
        .formStyle(.grouped)
        .task { await store.updates.refresh() }
    }
}

/// Records a shortcut: click, then press the keys.
struct HotKeyRecorder: View {
    @Binding var combo: HotKey.Combo
    @State private var recording = false
    @State private var monitor: Any?

    var body: some View {
        HStack(spacing: Theme.small) {
            Button(recording ? "Press the keys…" : combo.display) { recording ? stop() : start() }
                .frame(minWidth: 120)
            Button("Reset") { combo = .default }
                .disabled(combo == .default)
        }
        .onDisappear(perform: stop)
    }

    private func start() {
        recording = true
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { e in
            if e.keyCode == 53 { // Escape
                stop()
            } else if let c = HotKey.Combo(event: e) {
                combo = c
                stop()
            }
            return nil
        }
    }

    private func stop() {
        recording = false
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
    }
}

/// The machine's look: light, dark or the system's, and a theme. It is
/// kept by the daemon, so the web UI on this machine changes too.
struct AppearanceSettings: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @State private var error: String?
    /// Themes to show without a daemon (snapshot tests).
    var preview: [ThemeSpec]?

    private let modes: [(String, String)] = [("system", "System"), ("light", "Light"), ("dark", "Dark")]

    var body: some View {
        let themes = ThemeStore.shared
        Form {
            Section {
                Picker("Appearance", selection: Binding(get: { themes.mode }, set: { set(mode: $0) })) {
                    ForEach(modes, id: \.0) { Text($0.1).tag($0.0) }
                }
                .pickerStyle(.segmented)
            }
            Section("Theme") {
                let list = preview ?? themes.themes
                if list.isEmpty {
                    Text("This version of the daemon has no themes; update Lasagna to pick one.")
                        .font(Theme.meta).foregroundStyle(.secondary)
                } else {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 170), spacing: 10)], spacing: 10) {
                        ForEach(list) { t in
                            ThemeSwatch(theme: t, dark: scheme == .dark, chosen: t.id == themes.themeID) { set(theme: t.id) }
                        }
                    }
                    .padding(.vertical, 4)
                }
            }
            Text("Every Lasagna window on this machine uses it: this app and the web UI.")
                .font(Theme.meta).foregroundStyle(.secondary)
            if let error { ErrorText(error) }
        }
        .formStyle(.grouped)
        .task { if preview == nil { await store.loadAppearance() } }
    }

    private func set(mode: String? = nil, theme: String? = nil) {
        Task {
            do {
                try await store.setAppearance(mode: mode, theme: theme)
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}

/// One theme in the picker: a strip of its colours, and its name.
struct ThemeSwatch: View {
    let theme: ThemeSpec
    let dark: Bool
    let chosen: Bool
    let action: () -> Void

    var body: some View {
        let c = (dark ? theme.dark : theme.light).colors
        let keys = ["canvas", "card", "text", "primary", "success", "warning", "danger", "box"]
        Button(action: action) {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 0) {
                    ForEach(keys, id: \.self) { k in
                        Rectangle().fill(Color(nsColor: c[k].flatMap(NSColor.init(hexString:)) ?? .clear))
                    }
                }
                .frame(height: 26)
                .clipShape(RoundedRectangle(cornerRadius: Theme.r(6), style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Theme.r(6), style: .continuous).strokeBorder(Color.primary.opacity(0.15)))
                HStack(spacing: 4) {
                    Text(theme.name).font(.ui(size: 12, weight: .semibold))
                    Spacer(minLength: 0)
                    if chosen { Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.accentColor) }
                }
                if let about = theme.about {
                    Text(about).font(.ui(size: 11)).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            .padding(8)
            .background(RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous).fill(Color.primary.opacity(chosen ? 0.08 : 0.03)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous)
                .strokeBorder(chosen ? Color.accentColor : Color.primary.opacity(0.1), lineWidth: chosen ? 2 : 1))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(theme.name)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }
}

struct WebSettings: View {
    @Environment(AppStore.self) private var store
    @State private var web: WebStatus?
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        Form {
            if let web {
                Toggle("Serve the web UI to other devices", isOn: Binding(get: { web.enabled }, set: set))
                    .disabled(busy)
                LabeledContent("Link") {
                    HStack {
                        Text(web.url).font(Theme.mono).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                        Button("Copy") {
                            Pasteboard.copy(web.url)
                        }
                        Button("Open") { store.open(web.url) }
                    }
                }
                if let u = web.urlNetwork, !u.isEmpty {
                    Text("Open from your other devices: \(u). Make sure they can reach this machine.")
                        .font(Theme.meta).foregroundStyle(.secondary).textSelection(.enabled)
                }
                Text("The link holds the daemon's token: keep it to your own devices.")
                    .font(Theme.meta).foregroundStyle(.secondary)
                if let e = web.error, !e.isEmpty { ErrorText(e) }
            } else if error == nil {
                ProgressView()
            }
            if let error { ErrorText(error) }
        }
        .formStyle(.grouped)
        .task { await load() }
    }

    private func load() async {
        do {
            web = try await store.client.web()
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func set(_ on: Bool) {
        busy = true
        Task {
            do { web = try await store.client.setWeb(on) } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

struct JiraSettings: View {
    @Environment(AppStore.self) private var store
    /// config.yaml's jira.via, read off the main thread on appear.
    @State private var via: String?
    @State private var loaded = false

    var body: some View {
        Form {
            LabeledContent("Jira through", value: loaded ? JiraConfig.describe(via) : "")
            Text("`lasagna setup` finds this and keeps it in config.yaml. Run it again after connecting Claude's Atlassian connector or logging in to acli.")
                .font(Theme.meta).foregroundStyle(.secondary)
        }
        .formStyle(.grouped)
        .task {
            let home = store.client.config.home
            via = await Task.detached { JiraConfig.via(home: home) }.value
            loaded = true
        }
    }
}

/// jira.via from the daemon's config.yaml, read without a YAML library: the
/// file is Lasagna's own, with `via:` indented under `jira:`.
enum JiraConfig {
    /// "acli", "connector", "none", or nil when there is no config yet. A
    /// config from before setup looked means acli, as in the daemon.
    static func via(home: URL) -> String? {
        guard let text = try? String(contentsOf: home.appendingPathComponent("config.yaml"), encoding: .utf8) else { return nil }
        return via(yaml: text)
    }

    static func via(yaml: String) -> String {
        var inJira = false
        for line in yaml.split(separator: "\n", omittingEmptySubsequences: false) {
            let indented = line.first == " " || line.first == "\t"
            let t = line.trimmingCharacters(in: .whitespaces)
            if !indented { inJira = t == "jira:" }
            if inJira, indented, t.hasPrefix("via:") {
                let v = t.dropFirst(4).trimmingCharacters(in: CharacterSet(charactersIn: " \"'"))
                return v.isEmpty ? "acli" : v
            }
        }
        return "acli"
    }

    static func describe(_ via: String?) -> String {
        switch via {
        case "acli": return "acli (Lasagna reads and makes tickets)"
        case "connector": return "Claude's Atlassian connector (the agents do)"
        case "none": return "Not set up"
        case nil: return "Not set up: run lasagna setup"
        case let v?: return v
        }
    }
}
