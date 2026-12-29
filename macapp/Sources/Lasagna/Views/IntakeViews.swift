import MarkdownUI
import SwiftUI

/// A work's menu items for the workshop: send it to intake, or see where
/// it is.
struct IntakeMenuItems: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        switch store.intake(of: work.id)?.phase {
        case .reviewing?: Button("At Intake…") { store.sheet = .intake(work.id) }
        case .returned?: Button("Intake Sent It Back…") { store.sheet = .intake(work.id) }
        case .accepted?: Button("Open in Workshop") {
                if let id = store.intake(of: work.id)?.workshopId { store.openInWorkshop(id) }
            }
        default:
            // Sends at once: intake reads it in the background, and the
            // task waits in the board's At intake queue meanwhile.
            Button("Send to Workshop") { store.sendToIntakeNow(work.id) }
            Button("Send to Workshop with a Note…") { store.sheet = .intake(work.id) }
        }
    }
}

/// A task's flag in the sidebar while it's at intake: quiet while intake
/// reads it, red when intake sent it back. Clicking opens what intake said.
struct IntakeFlag: View {
    @Environment(AppStore.self) private var store
    let workID: String

    var body: some View {
        if let i = store.intake(of: workID), i.phase != .accepted {
            let red = i.phase != .reviewing
            Button { store.sheet = .intake(workID) } label: {
                Text(red ? (i.phase == .failed ? "Intake failed" : "Sent back") : "At intake")
                    .font(.ui(size: 10.5, weight: .semibold))
                    .foregroundStyle(red ? Palette.danger : Palette.muted)
                    .padding(.horizontal, 6).padding(.vertical, 2)
                    .background(red ? Palette.dangerSurface : Palette.sidebar, in: Capsule())
                    .overlay(Capsule().strokeBorder(red ? Palette.danger.opacity(0.5) : Palette.border, lineWidth: 1))
            }
            .buttonStyle(.plain)
            .help(red ? "Intake sent this task back: see what's missing" : "The workshop's intake agent is reading this task")
        }
    }
}

/// Send to Workshop: what intake is, and then what it said.
struct IntakeSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String
    @State private var note = ""
    @State private var reviewPlan = false
    @State private var again = false
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        let intake = store.intake(of: workID)
        let phase = again ? nil : intake?.phase
        VStack(alignment: .leading, spacing: 14) {
            Text(title(phase)).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            if let w = store.work(workID) {
                Text(w.summary).font(.ui(size: 13)).foregroundStyle(Palette.muted).lineLimit(2)
            }
            switch phase {
            case .reviewing?: reviewing
            case .returned?: returned(intake?.missing ?? [])
            case .accepted?: accepted(intake!)
            case .failed?: failed(intake?.error ?? "Intake couldn't read the task.")
            case nil: form
            }
            if let error { ErrorText(error) }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
        .onAppear {
            note = intake?.note ?? ""
            reviewPlan = intake?.reviewPlan ?? false
        }
    }

    private func title(_ phase: IntakePhase?) -> String {
        switch phase {
        case .reviewing?: "Intake is reading it"
        case .returned?: "Not ready for the workshop yet"
        case .accepted?: "In the workshop"
        case .failed?: "Intake didn't finish"
        case nil: "Send to the workshop"
        }
    }

    private var form: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("The intake agent reads this task: its summary, tickets, repos, PRs and chat. If a workshop agent could finish it without asking you, the workshop takes it as a new task with a fresh agent, and this task stays yours. If not, intake tells you what's missing.")
                .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            TextField("Note", text: $note,
                      prompt: Text("Anything intake should know (optional)").foregroundStyle(Palette.faint),
                      axis: .vertical)
                .lineLimit(2...5)
                .lasagnaField()
            HStack(alignment: .top, spacing: 10) {
                Toggle("Let me review the plan", isOn: $reviewPlan)
                    .toggleStyle(.switch).labelsHidden().controlSize(.small)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Let me review the plan").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    Text("The workshop agent stops with its plan in Needs you until you say go.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
            buttons {
                Button(busy ? "Sending…" : "Send to Intake") { send() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy)
            }
        }
    }

    private var reviewing: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 10) {
                ProgressView().controlSize(.small)
                Text("It reads what the task has and decides whether a workshop agent could build it. This takes a minute; you can close this and keep working.")
                    .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            buttons {
                Button("Take Back") { act { try await store.takeBack(workID) } }
                    .buttonStyle(LasagnaButton())
            }
        }
    }

    private func returned(_ missing: [IntakeGap]) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Intake needs these before a workshop agent can take it. Fill them in on your side, then send it again.")
                .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(Array(missing.enumerated()), id: \.offset) { _, g in GapRow(gap: g) }
                }
            }
            .frame(maxHeight: 320)
            .fixedSize(horizontal: false, vertical: true)
            buttons {
                Button("Ask My Agent to Fill These In") {
                    store.askToFillIn(workID, missing)
                    dismiss()
                }
                .buttonStyle(LasagnaButton())
                .disabled(store.work(workID)?.hasClaudeControls == false)
                Button("Send Again…") { again = true }
                    .buttonStyle(LasagnaButton(kind: .primary))
            }
        }
    }

    private func accepted(_ intake: Intake) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("A workshop agent builds it as \(intake.title ?? "a new task"). This task stays yours.")
                .font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            if let brief = intake.brief, !brief.isEmpty {
                SectionLabel(text: "Brief")
                ScrollView {
                    Markdown(MarkdownCache.content(brief))
                        .markdownTheme(.lasagna)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 280)
                .fixedSize(horizontal: false, vertical: true)
                .padding(10)
                .background(Palette.canvas, in: RoundedRectangle(cornerRadius: 8))
            }
            buttons {
                Button("Take Back") { act { try await store.takeBack(workID) } }
                    .buttonStyle(LasagnaButton())
                    .help("Takes it off the board. The workshop's task stays, for you to finish or complete.")
                if let id = intake.workshopId {
                    Button("Open on the Board") {
                        dismiss()
                        store.openInWorkshop(id)
                    }
                    .buttonStyle(LasagnaButton(kind: .primary))
                }
            }
        }
    }

    private func failed(_ message: String) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(message).font(.ui(size: 12.5)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            buttons {
                Button("Try Again…") { again = true }
                    .buttonStyle(LasagnaButton(kind: .primary))
            }
        }
    }

    private func buttons(@ViewBuilder _ more: () -> some View) -> some View {
        HStack(spacing: 8) {
            Spacer()
            Button(store.intake(of: workID) == nil || again ? "Cancel" : "Close") { dismiss() }
                .buttonStyle(LasagnaButton())
                .keyboardShortcut(.cancelAction)
            more()
        }
    }

    private func send() {
        busy = true
        act {
            try await store.sendToIntake(workID, note: note.trimmingCharacters(in: .whitespacesAndNewlines), reviewPlan: reviewPlan)
            again = false
            // Nothing waits on intake: the task shows in At intake meanwhile.
            store.notice = "Sent to the workshop's intake. It waits in At intake on the board while intake reads it."
            dismiss()
        }
    }

    private func act(_ f: @escaping () async throws -> Void) {
        error = nil
        Task {
            do { try await f() } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

/// One thing intake wants, and its suggestion.
struct GapRow: View {
    let gap: IntakeGap

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            StatusDot(color: NeedsKind.amber, size: 7)
            VStack(alignment: .leading, spacing: 3) {
                // Inline markdown only: intake writes `code` in its gaps.
                Text(LocalizedStringKey(gap.what)).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                if let s = gap.suggestion, !s.isEmpty {
                    Markdown(MarkdownCache.content(s)).markdownTheme(.lasagna)
                        .textSelection(.enabled)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
    }
}

/// The board's At intake list: tasks being read, or sent back to you.
struct IntakeRail: View {
    @Environment(AppStore.self) private var store
    let items: [(work: Work, intake: Intake)]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                StatusDot(color: BoardStage.planning.color, size: 9)
                Text("At intake").font(.ui(size: 14, weight: .bold)).foregroundStyle(Palette.text)
                Text("\(items.count)").foregroundStyle(Palette.faint)
                Spacer(minLength: 0)
            }
            ForEach(items, id: \.work.id) { item in
                Button { store.sheet = .intake(item.work.id) } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(item.work.summary).font(.ui(size: 12.5, weight: .medium)).foregroundStyle(Palette.text)
                            .lineLimit(2).multilineTextAlignment(.leading)
                        Text(label(item.intake)).font(.ui(size: 11.5, weight: red(item.intake) ? .semibold : .regular))
                            .foregroundStyle(red(item.intake) ? Palette.danger : Palette.muted)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(9)
                    .background(red(item.intake) ? Palette.dangerSurface : Palette.card, in: RoundedRectangle(cornerRadius: 9))
                    .overlay(RoundedRectangle(cornerRadius: 9)
                        .strokeBorder(red(item.intake) ? Palette.danger.opacity(0.6) : Palette.border, lineWidth: 1))
                    .contentShape(RoundedRectangle(cornerRadius: 9))
                }
                .buttonStyle(.plain)
            }
        }
        .padding(12)
        .background(Palette.sidebar, in: RoundedRectangle(cornerRadius: 12))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Palette.border, lineWidth: 1))
    }

    private func red(_ i: Intake) -> Bool { i.phase == .returned || i.phase == .failed }

    private func label(_ i: Intake) -> String {
        switch i.phase {
        case .reviewing: return "Intake is reading it"
        case .returned:
            let n = i.missing?.count ?? 0
            return n == 1 ? "Sent back: 1 thing missing" : "Sent back: \(n) things missing"
        case .failed: return "Intake didn't finish"
        case .accepted: return "In the workshop"
        }
    }
}
