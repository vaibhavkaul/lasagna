import SwiftUI

extension Work {
    /// "Maya · Retry webhooks": its agent's name first, for one that has a
    /// name. Agents outside projects have none, nor any from an older daemon.
    var titleLine: String { Self.line(agentName, summary) }

    static func line(_ name: String?, _ what: String) -> String { name.nonEmpty.map { "\(short($0)) · \(what)" } ?? what }

    /// A name cut so what follows it still shows in a narrow row.
    static func short(_ name: String) -> String { name.count > 14 ? name.prefix(13).trimmingCharacters(in: .whitespaces) + "…" : name }
}

extension Text {
    /// A line with the agent's name first, and what it does after it.
    static func agent(_ name: String?, _ what: String, weight: Font.Weight = .semibold) -> Text {
        name.nonEmpty.map { Text(verbatim: Work.short($0)).fontWeight(weight) + Text(verbatim: " · " + what) } ?? Text(verbatim: what)
    }
}

extension AppStore {
    /// What an agent does in its project: "Lead", "Verifier" or its step.
    func agentRole(_ w: Work) -> String {
        if workshopProjects.of(w.id) != nil { return "Lead" }
        if workshopProjects.projects?.values.contains(where: { $0.verifier == w.id }) == true { return "Verifier" }
        return workshopProjects.parent(of: w.id).map { planTitle($0.subtask) } ?? TaskName(w.summary).text
    }

    /// Throws what the daemon said, such as that the name is taken.
    func renameAgent(_ id: String, _ name: String) async throws {
        let w = try await client.setAgentName(id, name)
        mutate { $0.applyAnswer(w) }
    }
}

/// Renames a project's agent; nothing for one without a name.
struct RenameAgentButton: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if work.agentName.nonEmpty != nil {
            Button("Rename Agent…") { store.sheet = .renameAgent(work.id) }.disabled(work.isOffline)
        }
    }
}

/// Whose chat this is: "Maya · Lead", with its name to change.
struct AgentNameLine: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if let name = work.agentName.nonEmpty {
            let role = store.agentRole(work)
            HStack(spacing: 4) {
                (Text(verbatim: name).font(.ui(size: 14.5, weight: .semibold)).foregroundStyle(Palette.text)
                    + Text(verbatim: " · " + role).font(.ui(size: 13)).foregroundStyle(Palette.muted))
                    .lineLimit(1).help(name + " · " + role).accessibilityAddTraits(.isHeader)
                    .onTapGesture(count: 2) { if !work.isOffline { store.sheet = .renameAgent(work.id) } }
                if !work.isOffline {
                    Button { store.sheet = .renameAgent(work.id) } label: { Image(systemName: "pencil").font(.ui(size: 11.5)).foregroundStyle(Palette.muted).frame(width: 24, height: 22).contentShape(Rectangle()) }
                        .buttonStyle(.plain).help("Rename this agent").accessibilityLabel("Rename \(name)")
                }
                Spacer(minLength: 0)
            }
            .contextMenu { RenameAgentButton(work: work) }
        }
    }
}

struct RenameAgentSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var name = ""
    @State private var action = ActionState()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Rename agent").font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
            TextField("", text: $name, prompt: Text("Name").foregroundStyle(Palette.faint)).lasagnaField()
                .onChange(of: name) { action.error = nil }
            if let e = action.error {
                Text(e).font(.ui(size: 13)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }.buttonStyle(LasagnaButton()).keyboardShortcut(.cancelAction)
                Button("Rename") {
                    let to = trimmed
                    guard to != store.work(workID)?.agentName else { return dismiss() }
                    action.run { try await store.renameAgent(workID, to); dismiss() }
                }
                .buttonStyle(LasagnaButton(kind: .primary)).keyboardShortcut(.defaultAction)
                .disabled(trimmed.isEmpty || action.busy)
            }
        }
        .padding(22)
        .frame(width: 440)
        .background(Palette.card)
        .onAppear { name = store.work(workID)?.agentName ?? "" }
    }

    private var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }
}
