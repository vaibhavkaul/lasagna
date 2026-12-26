import AppKit
import SwiftUI

enum SettingsPane: String, CaseIterable, Identifiable {
    case workspace, agents, general, appearance, voice, connections

    var id: Self { self }
    var title: String { rawValue.capitalized }

    /// Keep the last destination across the move from toolbar tabs to a sidebar.
    init(saved: String) {
        switch saved {
        case "models": self = .agents
        case "web", "jira": self = .connections
        default: self = Self(rawValue: saved) ?? .workspace
        }
    }

    var symbol: String {
        switch self {
        case .workspace: return "folder.fill"
        case .agents: return "terminal.fill"
        case .general: return "gearshape.fill"
        case .appearance: return "paintpalette.fill"
        case .voice: return "waveform"
        case .connections: return "network"
        }
    }

    static func matching(_ query: String) -> [Self] {
        func words(_ text: String) -> [Substring] {
            text.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: .current)
                .split { !$0.isLetter && !$0.isNumber }
        }

        let terms = words(query)
        return allCases.filter { pane in
            let keywords = words(pane.title + " " + pane.keywords)
            return terms.allSatisfy { term in keywords.contains { $0.hasPrefix(term) } }
        }
    }

    private var keywords: String {
        switch self {
        case .workspace:
            "workspace mode everyday developer new work code folder save suggestions repositories worktree branches terminal pull requests results sources"
        case .agents:
            "default agent availability install sign in login Claude Code Muse Codex Antigravity helper models Brigade"
        case .general:
            "startup launch login items daemon reopen work windows keyboard shortcuts hotkeys notifications alerts software updates"
        case .appearance:
            "theme color light dark system swatch"
        case .voice:
            "microphone dictation whisper voice model hold to talk transcription"
        case .connections:
            "web phone mobile browser other devices link network Jira Atlassian"
        }
    }
}

struct SettingsPaneHistory {
    private var back: [SettingsPane] = []
    private var forward: [SettingsPane] = []

    var canGoBack: Bool { !back.isEmpty }
    var canGoForward: Bool { !forward.isEmpty }

    mutating func visit(_ pane: SettingsPane, from current: SettingsPane) {
        guard pane != current else { return }
        back.append(current)
        forward.removeAll()
    }

    mutating func goBack(from current: SettingsPane) -> SettingsPane? {
        guard let pane = back.popLast() else { return nil }
        forward.append(current)
        return pane
    }

    mutating func goForward(from current: SettingsPane) -> SettingsPane? {
        guard let pane = forward.popLast() else { return nil }
        back.append(current)
        return pane
    }
}

struct SettingsView: View {
    @AppStorage("settingsTab") private var saved = SettingsPane.workspace.rawValue
    @State private var history = SettingsPaneHistory()
    @State private var query = ""

    @Environment(AppStore.self) private var store
    @FocusState private var searching: Bool
    @State private var hovered: SettingsPane?

    private var pane: SettingsPane { SettingsPane(saved: saved) }

    var body: some View {
        VStack(spacing: 0) {
            header
            Palette.border.frame(height: 1)
            GeometryReader { proxy in
                HStack(spacing: 0) {
                    categories.frame(width: proxy.size.width < 760 ? 178 : 196)
                    Palette.border.frame(width: 1)
                    detail
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .tint(Palette.accent)
                }
            }
        }
        .font(.ui(size: 13))
        .foregroundStyle(Palette.text)
        .background(Palette.canvas)
        .background {
            Group {
                if !store.showSwitcher {
                    Button("Dismiss settings search or return") {
                        if query.isEmpty { store.closeSettings() } else { query = "" }
                    }
                    .keyboardShortcut(.cancelAction)
                }
                Button("Previous settings page") {
                    if let previous = history.goBack(from: pane) { restore(previous) }
                }
                .keyboardShortcut("[")
                .disabled(!history.canGoBack)
                Button("Next settings page") {
                    if let next = history.goForward(from: pane) { restore(next) }
                }
                .keyboardShortcut("]")
                .disabled(!history.canGoForward)
            }
            .opacity(0)
            .accessibilityHidden(true)
        }
        .onReceive(NotificationCenter.default.publisher(for: .focusSettingsSearch)) { _ in searching = true }
    }

    private var header: some View {
        HStack(spacing: 12) {
            if store.sidebarCollapsed {
                Spacer().frame(width: 60)
                IconButton(symbol: "sidebar.left", help: "Show Sidebar (⌃⌘S)") { store.toggleSidebar() }
            }
            Button { store.closeSettings() } label: {
                Label("Back to work", systemImage: "chevron.left")
                    .frame(height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Return to the previous page (Esc)")
            Palette.border.frame(width: 1, height: 18)
            Text("Settings")
                .font(.ui(size: 16, weight: .semibold))
                .foregroundStyle(Palette.text)
            Spacer()
            HStack(spacing: 7) {
                Image(systemName: "magnifyingglass")
                TextField("Search settings", text: $query)
                    .textFieldStyle(.plain)
                    .focused($searching)
                    .foregroundStyle(Palette.text)
                    .onSubmit {
                        if let first = SettingsPane.matching(query).first { select(first) }
                    }
                if !query.isEmpty {
                    Button { query = ""; searching = true } label: {
                        Image(systemName: "xmark.circle.fill")
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Clear search")
                }
            }
            .padding(.horizontal, 10)
            .frame(width: 205, height: 30)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: Theme.r(8)))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(8)).stroke(searching ? Palette.accent : .clear))
        }
        .foregroundStyle(Palette.muted)
        .frame(height: 58)
        .padding(.horizontal, 24)
    }

    private var categories: some View {
        let matches = SettingsPane.matching(query)
        return ScrollView {
            VStack(spacing: 4) {
                ForEach(matches) { item in
                    let active = pane == item
                    Button { select(item) } label: {
                        HStack(spacing: 10) {
                            Image(systemName: item.symbol).frame(width: 19)
                            Text(item.title).fontWeight(active ? .semibold : .medium)
                                .lineLimit(1).minimumScaleFactor(0.85)
                            Spacer(minLength: 0)
                        }
                        .foregroundStyle(active ? Palette.accent : Palette.muted)
                        .padding(.horizontal, 12)
                        .frame(height: 37)
                        .background(active ? Palette.accent.opacity(0.14) : (hovered == item ? Palette.hover : .clear),
                                    in: RoundedRectangle(cornerRadius: Theme.r(8)))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(active ? .isSelected : [])
                    .onHover { over in hovered = over ? item : nil }
                }
                if matches.isEmpty {
                    Text("No matching settings").foregroundStyle(Palette.muted)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 22)
        }
    }

    private func restore(_ destination: SettingsPane) {
        query = ""
        searching = false
        saved = destination.rawValue
    }

    private func select(_ destination: SettingsPane) {
        history.visit(destination, from: pane)
        restore(destination)
    }

    @ViewBuilder private var detail: some View {
        switch pane {
        case .workspace: YourLasagnaSettings()
        case .agents: AgentSettings()
        case .general: GeneralSettings()
        case .appearance: AppearanceSettings()
        case .voice: VoiceSettings()
        case .connections: ConnectionsSettings()
        }
    }
}

struct GeneralSettings: View {
    @Environment(AppStore.self) private var store
    @State private var loginItem = LoginItem.isOn
    @State private var loginError: String?
    @State private var hotKeyTaken = false
    @State private var newWorkHotKeyTaken = false

    var body: some View {
        @Bindable var settings = store.settings
        SettingsForm(.general) {
            Section("Startup") {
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
            Section("Keyboard shortcuts") {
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
        SettingsForm(.appearance) {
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

struct ConnectionsSettings: View {
    @Environment(AppStore.self) private var store
    @State private var web: WebStatus?
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        SettingsForm(.connections) {
            Section {
                if let web {
                    Toggle("Allow access from other devices", isOn: Binding(get: { web.enabled }, set: set))
                        .disabled(busy)
                    if !web.url.isEmpty {
                        LabeledContent("Web address") {
                            Text(Self.address(web.url))
                                .lineLimit(1).truncationMode(.middle)
                                .foregroundStyle(.secondary)
                            Button("Copy Link") { Pasteboard.copy(web.url) }
                            Button("Open") { store.open(web.url) }
                        }
                    }
                    if let e = web.error, !e.isEmpty { ErrorText(e) }
                } else if error == nil {
                    ProgressView().controlSize(.small)
                }
                if let error {
                    ErrorText(error)
                    Button("Retry") { Task { await load() } }
                }
            } header: {
                Text("Web and phone")
            } footer: {
                Text("Use Open on Phone to connect a device. The copied link includes a sign-in token. Keep it private.")
            }
            JiraSettings()
        }
        .task { await load() }
    }

    /// Keep the bearer token out of the visible label and accessibility tree.
    static func address(_ url: String) -> String {
        guard var parts = URLComponents(string: url), parts.host != nil else { return "Lasagna" }
        parts.query = nil
        parts.fragment = nil
        parts.user = nil
        parts.password = nil
        return parts.string ?? "Lasagna"
    }

    private func load() async {
        do {
            web = try await store.client.web()
            error = nil
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    private func set(_ on: Bool) {
        busy = true
        error = nil
        Task {
            do { web = try await store.client.setWeb(on) } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

private struct JiraSettings: View {
    @Environment(AppStore.self) private var store
    @State private var via: String?
    @State private var loaded = false

    var body: some View {
        Section {
            LabeledContent("Ticket access", value: loaded ? JiraConfig.describe(via) : "Checking…")
        } header: {
            Text("Jira")
        } footer: {
            Text("Run **lasagna setup** in Terminal after connecting Claude’s Atlassian connector or signing in to acli.")
        }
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
