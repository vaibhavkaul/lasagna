import AppKit
import SwiftUI

/// Settings > Workspace: the way the app is used. A mode sets every
/// switch below it to its preset; each switch can then be changed. The
/// daemon keeps it, so the web UI and the phone match.
struct YourLasagnaSettings: View {
    @Environment(AppStore.self) private var store
    @State private var error: String?
    @State private var visibleFeaturesExpanded = true

    static let modes: [(id: String, symbol: String, about: String)] = [
        (UseInfo.everyday, "doc.text.magnifyingglass", "Research, docs, tickets and answers. Code tools stay out of the way."),
        (UseInfo.developer, "chevron.left.forwardslash.chevron.right", "Everything: repos, code changes, pull requests, branches and the terminal."),
        (UseInfo.workshop, "rectangle.split.3x1", "Developer, with a board: agents pick up tasks, decide and build, and stop only for what they can't get past."),
    ]

    private static let switches: [(key: WritableKeyPath<UseShow, Bool>, title: String, symbol: String, about: String)] = [
        (\.results, "Results and sources panel", "sidebar.right", "Docs, sources and linked items beside a work."),
        (\.repos, "Repos in New work", "folder", "When this is off, works start without repos and save what they make in your folder."),
        (\.changes, "Code changes", "plusminus", "The diff and changed files on a work."),
        (\.prs, "Pull requests", "arrow.triangle.pull", "The PR button and PR card on a work."),
        (\.branches, "Branches and worktrees", "arrow.triangle.branch", "The branch on a work and in the list of works."),
        (\.terminal, "Terminal", "terminal", "The Chat and Terminal switch on a work."),
    ]

    var body: some View {
        let use = store.use
        ScrollView {
            VStack(alignment: .leading, spacing: 22) {
                SettingsPaneHeader(.workspace)
                group("Workspace mode") {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 16) {
                            modeLabel.fixedSize(horizontal: true, vertical: false)
                            Spacer(minLength: 0)
                            modePicker(use)
                        }
                        VStack(alignment: .leading, spacing: 12) {
                            modeLabel
                            modePicker(use)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .padding(.vertical, 12)
                    .frame(minHeight: 68)
                }

                group("New work") {
                    if use.mode == UseInfo.developer || use.isWorkshop || use.show.repos {
                        folderRow("Code folder", path: use.codeFolder, action: chooseCodeFolder)
                        rule
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        folderRow("Standalone files", path: use.folder, action: chooseFolder)
                        Text("Each work gets a new folder here when it first saves files outside a repository. Existing folders stay in place.")
                            .font(Theme.meta).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                        if use.folderOverride == true {
                            Button("Use default folder") { save { try await store.setUse(folder: "") } }
                                .buttonStyle(.link)
                        }
                    }
                    .padding(.bottom, 10)
                    rule
                    let kinds = use.kinds ?? []
                    HStack(spacing: 12) {
                        Text("Suggestions").fixedSize()
                        Spacer(minLength: 0)
                        Text(kinds.isEmpty ? "None" : kinds.map(\.label).joined(separator: " · "))
                            .foregroundStyle(Palette.muted)
                            .multilineTextAlignment(.trailing)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(.vertical, 8)
                    .frame(minHeight: 45)
                    .accessibilityElement(children: .combine)
                }

                group("Work view") {
                    featureDisclosure(use)
                    if use.custom {
                        rule
                        Button("Reset to \(UseInfo.title(use.mode))") { save { try await store.setUse(mode: use.mode) } }
                            .buttonStyle(LasagnaButton())
                            .frame(maxWidth: .infinity, minHeight: 45, alignment: .leading)
                    }
                }

                if let error { ErrorText(error) }
            }
            .font(.ui(size: 13))
            .foregroundStyle(Palette.text)
            .frame(maxWidth: 820, alignment: .leading)
            .padding(.horizontal, 34)
            .padding(.vertical, 25)
            .frame(maxWidth: .infinity)
        }
        .task { await store.loadUse() }
    }

    private var modeLabel: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("Mode").accessibilityHidden(true)
            Text("Switching modes keeps your work running.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func modePicker(_ use: UseInfo) -> some View {
        Picker("Mode", selection: Binding(
            get: { use.mode },
            set: { mode in save { try await store.setUse(mode: mode) } }
        )) {
            ForEach(Self.modes, id: \.id) { mode in
                Text(UseInfo.title(mode.id)).tag(mode.id)
            }
        }
        .labelsHidden()
        .pickerStyle(.segmented)
        .tint(Palette.primary)
        .fixedSize()
    }

    private func featureDisclosure(_ use: UseInfo) -> some View {
        let enabled = Self.switches.filter { use.show[keyPath: $0.key] }.count
        let count = "\(enabled) of \(Self.switches.count)"
        return VStack(spacing: 0) {
            Button {
                visibleFeaturesExpanded.toggle()
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: visibleFeaturesExpanded ? "chevron.down" : "chevron.right")
                        .font(.ui(size: 11, weight: .semibold))
                        .frame(width: 12)
                        .foregroundStyle(Palette.muted)
                        .accessibilityHidden(true)
                    Text("Visible features").fontWeight(.medium)
                    Spacer()
                    Text(count).foregroundStyle(Palette.muted).fixedSize()
                }
                .frame(minHeight: 46)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Visible features")
            .accessibilityValue(visibleFeaturesExpanded ? "\(count) enabled, expanded" : "\(count) enabled, collapsed")
            if visibleFeaturesExpanded {
                ForEach(Self.switches, id: \.title) { feature in
                    rule
                    Toggle(isOn: Binding(get: { use.show[keyPath: feature.key] }, set: { on in
                        var show = store.use.show
                        show[keyPath: feature.key] = on
                        save { try await store.setUse(show: show) }
                    })) {
                        Label {
                            Text(feature.title).fixedSize(horizontal: false, vertical: true)
                        } icon: {
                            Image(systemName: feature.symbol)
                                .frame(width: 18)
                                .foregroundStyle(Palette.muted)
                                .accessibilityHidden(true)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .toggleStyle(.switch)
                    .controlSize(.small)
                    .tint(Palette.primary)
                    .frame(minHeight: 43)
                    .help(feature.about)
                    .accessibilityHint(feature.about)
                }
            }
        }
    }

    private func folderRow(_ title: String, path: String?, action: @escaping () -> Void) -> some View {
        HStack(spacing: 10) {
            Text(title).fixedSize()
            Spacer(minLength: 0)
            if let path, !path.isEmpty {
                Text((path as NSString).abbreviatingWithTildeInPath)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1).truncationMode(.middle).help(path).textSelection(.enabled)
            } else {
                Text("Not chosen yet").foregroundStyle(Palette.muted)
            }
            Button("Choose…", action: action)
                .buttonStyle(LasagnaButton())
                .fixedSize()
                .accessibilityLabel("Choose \(title.lowercased())")
        }
        .padding(.vertical, 7)
        .frame(minHeight: 49)
    }

    private func group<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.ui(size: 14, weight: .semibold)).accessibilityAddTraits(.isHeader)
            VStack(spacing: 0, content: content)
                .padding(.horizontal, 16)
                .surface()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var rule: some View {
        Palette.border.frame(height: 1).accessibilityHidden(true)
    }

    private func save(_ change: @escaping () async throws -> Void) {
        Task {
            do {
                try await change()
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.prompt = "Choose"
        panel.directoryURL = URL(fileURLWithPath: store.use.folder)
        guard panel.runModal() == .OK, let url = panel.url else { return }
        save { try await store.setUse(folder: url.path) }
    }

    private func chooseCodeFolder() {
        guard let path = pickCodeFolder(store.use) else { return }
        save { try await store.setUse(codeFolder: path) }
    }
}

/// Asks for the folder where the code lives, starting at the current one
/// or the daemon's suggestion; nil when cancelled.
@MainActor
func pickCodeFolder(_ use: UseInfo) -> String? {
    let panel = NSOpenPanel()
    panel.canChooseDirectories = true
    panel.canChooseFiles = false
    panel.canCreateDirectories = true
    panel.prompt = "Choose"
    panel.message = "Where does your code live?"
    let start = [use.codeFolder, use.codeSuggest].compactMap { $0 }.first { !$0.isEmpty }
    panel.directoryURL = URL(fileURLWithPath: start ?? NSHomeDirectory())
    guard panel.runModal() == .OK, let url = panel.url else { return nil }
    return url.path
}

/// A mode to pick: its icon, name and what it is for.
struct ModeCard: View {
    let title: String
    let symbol: String
    let about: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 8) {
                    Image(systemName: symbol).foregroundStyle(on ? Palette.primary : Palette.muted)
                    Text(title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text)
                    Spacer(minLength: 0)
                    if on { Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.primary) }
                }
                Text(about).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            .frame(maxWidth: .infinity, minHeight: 84, alignment: .topLeading)
            .background(on ? Palette.primary.opacity(0.08) : Palette.canvas,
                        in: RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(10), style: .continuous)
                .strokeBorder(on ? Palette.primary : Palette.border, lineWidth: on ? 1.5 : 1))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}
