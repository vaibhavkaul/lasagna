import SwiftUI

/// Settings > Machines > Build boxes > Commands that run on the box: which
/// commands a work that builds on a box sends there. Lasagna's own list can
/// be turned off command by command, more can be added, and Reset goes
/// back to the defaults. Each change is saved at once and applies to the
/// next command. The Mac-only list is shown for context; it can't change.
struct BoxCommandsPanel: View {
    @Environment(AppStore.self) private var store
    var live = true
    @State var commands: BoxCommands?
    @State private var adding = ""
    @State private var saving = false
    @State private var error: String?

    init(live: Bool = true, commands: BoxCommands? = nil) {
        self.live = live
        _commands = State(initialValue: commands)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Box commands")
                    .font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Text("When a task builds on a box, these commands run there and everything else stays on this Mac. \(commands?.everyTask == true ? "One that also needs this Mac (git, gh, a file outside the task) is sent back to be split." : "A line that also needs this Mac (git, gh, a file outside the task) stays here whole.")")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let c = commands {
                if let every = c.everyTask { everyTask(every, c) }
                defaults(c)
                custom(c)
                macOnly(c)
                HStack {
                    Button("Reset to defaults") { save(off: [], extra: []) }
                        .buttonStyle(LasagnaButton())
                        .disabled(!live || saving || (c.extra.isEmpty && c.defaults.allSatisfy(\.on)))
                    if saving { ProgressView().controlSize(.small) }
                    Spacer()
                }
            } else if error == nil {
                ProgressView().controlSize(.small)
            }
            if let error {
                ErrorText(error)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .task {
            guard live else { return }
            do { commands = try await store.client.boxCommands() } catch { self.error = error.localizedDescription }
        }
    }

    private func everyTask(_ on: Bool, _ c: BoxCommands) -> some View {
        Toggle(isOn: Binding(get: { on }, set: { save(off: Self.off(c), extra: c.extra, everyTask: $0) })) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Every task builds on its own box").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                Text("The box is made the first time a task needs one, within the daily box budget. These commands then never run on this Mac: with no box, the task stops and asks you. iOS and Mac app builds still run here.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
        }
        .toggleStyle(.switch)
        .disabled(!live || saving)
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    private func defaults(_ c: BoxCommands) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionLabel(text: "Lasagna's list")
            LazyVGrid(columns: [GridItem(.flexible(), alignment: .topLeading), GridItem(.flexible(), alignment: .topLeading)], spacing: 8) {
                ForEach(c.defaults) { cmd in
                    Toggle(isOn: Binding(get: { cmd.on }, set: { toggle(cmd.name, on: $0) })) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(cmd.name).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text)
                            Text(Self.uses(cmd)).font(.ui(size: 11)).foregroundStyle(Palette.muted).lineLimit(1)
                                .help(Self.uses(cmd))
                        }
                    }
                    .toggleStyle(.checkbox)
                    .disabled(!live || saving)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        }
    }

    private func custom(_ c: BoxCommands) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionLabel(text: "Added by you")
            VStack(alignment: .leading, spacing: 6) {
                if c.extra.isEmpty {
                    Text("None yet. An added command runs on the box whatever its arguments.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
                ForEach(c.extra, id: \.self) { name in
                    HStack(spacing: 8) {
                        Text(name).font(.ui(size: 12, weight: .medium, design: .monospaced)).foregroundStyle(Palette.text)
                        Spacer()
                        Button("Remove") { save(off: Self.off(c), extra: c.extra.filter { $0 != name }) }
                            .buttonStyle(LasagnaButton(kind: .quiet))
                            .disabled(!live || saving)
                    }
                }
                HStack(spacing: 8) {
                    TextField("", text: $adding, prompt: Text("just").foregroundStyle(Palette.faint))
                        .lasagnaField()
                        .onSubmit { add(c) }
                    Button("Add command") { add(c) }
                        .buttonStyle(LasagnaButton())
                        .disabled(!live || saving || adding.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        }
    }

    private func macOnly(_ c: BoxCommands) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionLabel(text: "Always on this Mac")
            Text(c.macOnly.joined(separator: ", "))
                .font(.ui(size: 12, design: .monospaced)).foregroundStyle(Palette.text2)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            Text("They need this Mac's logins, apps or files. docker runs on a box that was made with Docker.")
                .font(.ui(size: 11)).foregroundStyle(Palette.faint)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12)
    }

    /// "install, test, run…" or "every use".
    static func uses(_ cmd: HeavyCommand) -> String {
        guard let subs = cmd.subcommands, !subs.isEmpty else { return "every use" }
        return subs.joined(separator: ", ")
    }

    static func off(_ c: BoxCommands) -> [String] { c.defaults.filter { !$0.on }.map(\.name) }

    private func toggle(_ name: String, on: Bool) {
        guard let c = commands else { return }
        var off = Set(Self.off(c))
        if on { off.remove(name) } else { off.insert(name) }
        save(off: off.sorted(), extra: c.extra)
    }

    private func add(_ c: BoxCommands) {
        let name = adding.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { return }
        if name.contains(" ") || name.contains("/") {
            error = "Give one program's name, such as just or bazelisk."
            return
        }
        if c.macOnly.contains(name) {
            error = "\(name) always runs on this Mac."
            return
        }
        // A default that was turned off is turned back on instead.
        if c.defaults.contains(where: { $0.name == name }) {
            adding = ""
            toggle(name, on: true)
            return
        }
        adding = ""
        save(off: Self.off(c), extra: c.extra + [name])
    }

    private func save(off: [String], extra: [String], everyTask: Bool? = nil) {
        guard live else { return }
        saving = true
        error = nil
        Task {
            do { commands = try await store.client.setBoxCommands(off: off, extra: extra, everyTask: everyTask) } catch { self.error = error.localizedDescription }
            await store.loadBoxBudget()
            saving = false
        }
    }
}
