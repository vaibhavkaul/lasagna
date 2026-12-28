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
        (UseInfo.everyday, "doc.text.magnifyingglass", "Works in areas with priorities, one chat at a time. Research, docs, tickets and answers; code tools stay out of the way."),
        (UseInfo.developer, "chevron.left.forwardslash.chevron.right", "Everything for a hands-on day: repos, code changes, pull requests, branches and the terminal. Agents work when you ask."),
        (UseInfo.workshop, "rectangle.split.3x1", "Agents pick up work, decide, build, check it and hand you something to try. A board shows every stage; they stop only for what they can't get past."),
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
                VStack(alignment: .leading, spacing: 10) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("Mode").font(.ui(size: 14, weight: .semibold)).accessibilityAddTraits(.isHeader)
                        Text("Your works, areas and machines are the same in every mode. The mode changes the main window and how much agents do on their own. Switching keeps your work running.")
                            .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    HStack(alignment: .top, spacing: 14) {
                        ForEach(Self.modes, id: \.id) { mode in
                            ModePreviewCard(mode: mode.id, about: mode.about, on: use.mode == mode.id) {
                                guard use.mode != mode.id else { return }
                                save { try await store.setUse(mode: mode.id) }
                            }
                        }
                    }
                    .fixedSize(horizontal: false, vertical: true)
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

/// Settings > Workspace: one mode as the design draws it, a small picture
/// of the main window above a radio, its name and what it is for.
struct ModePreviewCard: View {
    let mode: String
    let about: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 10) {
                preview
                    .padding(10)
                    .frame(maxWidth: .infinity, minHeight: 110, maxHeight: 110, alignment: .topLeading)
                    .background(Palette.canvas, in: RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: Theme.r(9), style: .continuous).strokeBorder(Palette.border))
                HStack(spacing: 8) {
                    Circle()
                        .strokeBorder(on ? Palette.primary : Palette.muted.opacity(0.6), lineWidth: on ? 5 : 1.5)
                        .frame(width: 16, height: 16)
                    Text(UseInfo.title(mode)).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                }
                Text(about).font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                    .lineSpacing(2)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(14)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(on ? Palette.primary.opacity(0.08) : Palette.card,
                        in: RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.r(14), style: .continuous)
                .strokeBorder(on ? Palette.primary : Palette.border, lineWidth: on ? 2 : 1))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(UseInfo.title(mode))
        .accessibilityHint(about)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    @ViewBuilder private var preview: some View {
        switch mode {
        case UseInfo.workshop:
            columns([("#b083f0", 2), ("#8b8b90", 3), ("#4c8dff", 4), ("#3fb950", 2), ("#39c5cf", 2)], fill: 0.27)
        case UseInfo.everyday:
            HStack(spacing: 6) {
                sidebar(["#3a3a3e", "#f0883e55", "#3a3a3e", "#4c8dff55", "#3a3a3e", "#3a3a3e"])
                RoundedRectangle(cornerRadius: 5).fill(Palette.text.opacity(0.06))
            }
        default:
            HStack(spacing: 6) {
                sidebar(["#3a3a3e", "#4c8dff55", "#3a3a3e", "#3a3a3e", "#f0883e55", "#3a3a3e"])
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(Array(["#3a3a3e", "#3fb95066", "#3fb95066", "#f8514966", "#3a3a3e", "#3fb95066"].enumerated()), id: \.offset) { i, c in
                        RoundedRectangle(cornerRadius: 2).fill(tint(c))
                            .frame(width: [70, 90, 60, 80, 50, 75][i], height: 6)
                    }
                    Spacer(minLength: 0)
                }
                .padding(7)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(Palette.text.opacity(0.06), in: RoundedRectangle(cornerRadius: 5))
            }
        }
    }

    /// "#rrggbb" or "#rrggbbaa", as the design writes its faded fills.
    private func tint(_ hex: String) -> Color {
        let h = String(hex.dropFirst())
        guard h.count == 8, let a = UInt8(h.suffix(2), radix: 16) else { return AreaColor.color(hex) }
        return AreaColor.color(String(h.prefix(6))).opacity(Double(a) / 255)
    }

    private func sidebar(_ colors: [String]) -> some View {
        VStack(spacing: 5) {
            ForEach(Array(colors.enumerated()), id: \.offset) { _, c in
                RoundedRectangle(cornerRadius: 3).fill(tint(c)).frame(height: 9).opacity(0.8)
            }
            Spacer(minLength: 0)
        }
        .frame(width: 58)
    }

    private func columns(_ cols: [(String, Int)], fill: Double) -> some View {
        HStack(alignment: .top, spacing: 6) {
            ForEach(Array(cols.enumerated()), id: \.offset) { _, col in
                let c = AreaColor.color(col.0)
                VStack(spacing: 4) {
                    RoundedRectangle(cornerRadius: 2).fill(c).frame(height: 4)
                    ForEach(0..<col.1, id: \.self) { _ in
                        RoundedRectangle(cornerRadius: 3).fill(c.opacity(fill)).frame(height: 14)
                    }
                    Spacer(minLength: 0)
                }
            }
        }
    }
}
