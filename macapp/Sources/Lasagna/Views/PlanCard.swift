import MarkdownUI
import SwiftUI

/// The plan the agent presented, pinned above the composer while it waits
/// for approval. With a plan rule (or a take got here), the teammates'
/// takes sit under the plan: each concern a box, checked, with the profile
/// line it comes from. Approve and address N approves the plan and tells
/// the agent the checked concerns; Send back keeps planning with them;
/// Approve as is approves it. The takes never hold approving up.
struct PlanCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let prompt: Prompt
    /// Set by the snapshot test, in place of the work's chat.
    var previewRound: WorkflowRun?
    @State private var unchecked: Set<String> = []
    @State private var feedback = ""

    private var run: WorkflowRun? { previewRound ?? (work.isRemote ? nil : store.planRound(work.id)) }
    private var round: PlanRound? { run?.planning }

    var body: some View {
        let _ = RenderCount.hit("PlanCard")
        VStack(alignment: .leading, spacing: 0) {
            header
            Divider().overlay(Palette.border)
            plan
            if let r = round {
                Divider().overlay(Palette.border)
                takes(r).background(Palette.raised.opacity(0.5))
            }
            Divider().overlay(Palette.border)
            buttons
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 14)
        .disabled(work.isOffline)
    }

    private var header: some View {
        HStack(spacing: 8) {
            Text("PLAN").font(.ui(size: 12, weight: .bold)).kerning(0.4).foregroundStyle(Palette.primary)
            Text(work.summary).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
            Spacer(minLength: 8)
            Text("Waiting for your approval").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            Button("Answer in terminal") { store.pane(for: work.id).showTerminal = true }
                .buttonStyle(.plain)
                .font(.ui(size: 12))
                .foregroundStyle(Palette.faint)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    /// The plan as the round has it (the revised one after the takes went
    /// back), else as the screen shows it.
    private var planText: String {
        if let r = round {
            if let v = r.revised, !v.isEmpty { return v }
            if !r.plan.isEmpty { return r.plan }
        }
        return prompt.input ?? ""
    }

    private var plan: some View {
        ScrollView {
            Markdown(MarkdownCache.content(planText))
                .markdownTheme(.lasagna)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
        }
        .frame(maxHeight: 240)
        .fixedSize(horizontal: false, vertical: true)
    }

    // MARK: takes

    @ViewBuilder private func takes(_ r: PlanRound) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text("Teammates' takes").font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                if let name = run?.ruleName, !name.isEmpty {
                    Text("from your rule “\(name)”").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
            }
            if r.phase == PlanPhase.revised || (r.isRevise && r.revised != nil) {
                shaped(r)
            } else if r.takes.allSatisfy(\.isRunning) {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Getting takes from \(r.takes.map(\.firstName).joined(separator: ", "))…")
                        .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                }
            } else {
                ForEach(r.takes) { t in take(t, r) }
            }
            if let n = r.note, !n.isEmpty {
                Text(n).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    @ViewBuilder private func take(_ t: PlanTake, _ r: PlanRound) -> some View {
        if t.isRunning {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                Text(t.fullName).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                ProgressView().controlSize(.mini)
                Text("getting their take…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if t.failed {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                Text("\(t.fullName): their take didn't finish (\(t.error ?? "no answer"))")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
        } else if t.concerns.isEmpty {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                Text("\(t.fullName): no concerns").font(.ui(size: 13)).foregroundStyle(Palette.muted)
            }
        } else {
            HStack(alignment: .top, spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                VStack(alignment: .leading, spacing: 6) {
                    (Text(t.fullName).font(.ui(size: 13, weight: .semibold)).foregroundColor(Palette.text)
                        + Text(" · \(t.concerns.count) \(t.concerns.count == 1 ? "concern" : "concerns")")
                        .font(.ui(size: 13)).foregroundColor(Palette.warning))
                    ForEach(t.concerns) { c in concern(c, of: t, open: r.phase != PlanPhase.sent) }
                }
            }
        }
    }

    private func concern(_ c: PreReviewFinding, of t: PlanTake, open: Bool) -> some View {
        let key = t.key(c)
        return HStack(alignment: .top, spacing: 8) {
            Toggle("", isOn: Binding(get: { !unchecked.contains(key) }, set: { v in
                if v { unchecked.remove(key) } else { unchecked.insert(key) }
            }))
            .toggleStyle(.checkbox)
            .labelsHidden()
            .disabled(!open)
            (Text(c.say).foregroundColor(Palette.text)
                + Text("  (\(c.fromText))").font(.ui(size: 12)).foregroundColor(Palette.muted))
                .font(.ui(size: 13))
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    /// After the takes went back: whose takes shaped the plan, and what
    /// they raised.
    private func shaped(_ r: PlanRound) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Label(r.shapedLine, systemImage: "checkmark.seal")
                .font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text2)
            let sent = r.takes.flatMap { t in t.concerns.filter { (t.sent ?? []).contains($0.id) }.map { (t, $0) } }
            if !sent.isEmpty {
                DisclosureGroup("What they raised") {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(sent, id: \.1.id) { t, c in
                            Text("\(t.firstName): \(c.say)").font(.ui(size: 12)).foregroundStyle(Palette.text2)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(.top, 4)
                }
                .font(.ui(size: 12))
                .foregroundStyle(Palette.muted)
            }
        }
    }

    // MARK: buttons

    /// The checked concerns, "login/id", of takes that are back.
    private var checked: [String] {
        guard let r = round, r.phase != PlanPhase.sent, r.phase != PlanPhase.revised else { return [] }
        return r.takes.flatMap { t in t.concerns.map(t.key) }.filter { !unchecked.contains($0) }
    }

    private var buttons: some View {
        let n = checked.count
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                if n > 0 {
                    Button("Approve and address \(n)") { store.planAct(work.id, PlanAction.address, run: run, concerns: checked) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                        .help("Approve the plan and tell the agent to work in the checked concerns")
                    Button("Send back with these") { store.planAct(work.id, PlanAction.sendBack, run: run, concerns: checked) }
                        .buttonStyle(LasagnaButton())
                        .help("Keep planning: the agent revises the plan for the checked concerns")
                    Button("Approve as is") { store.planAct(work.id, PlanAction.approve, run: run) }
                        .buttonStyle(LasagnaButton())
                } else {
                    Button(round == nil ? "Approve" : "Approve as is") { store.planAct(work.id, PlanAction.approve, run: run) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .keyboardShortcut(.defaultAction)
                }
                Spacer()
                if !work.isRemote && !store.teammates.isEmpty {
                    Menu {
                        ForEach(store.teammates.filter { $0.hasProfile }) { t in
                            Button(t.display) { store.planTake(work.id, login: t.login) }
                        }
                    } label: {
                        Text(round == nil ? "Get a take" : "Get another take").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    }
                    .modifier(ThemedMenuStyle())
                    .fixedSize()
                }
            }
            if n == 0 && prompt.other != nil {
                HStack(spacing: 8) {
                    TextField("", text: $feedback, prompt: Text("Tell Claude what to change…").foregroundStyle(Palette.faint))
                        .textFieldStyle(.plain)
                        .font(.ui(size: 13))
                        .padding(.horizontal, 10)
                        .frame(height: 32)
                        .surface(Palette.canvas, radius: 9, stroke: Palette.border)
                        .onSubmit(sendFeedback)
                    Button("Send back", action: sendFeedback)
                        .buttonStyle(LasagnaButton())
                        .disabled(feedback.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    private func sendFeedback() {
        let t = feedback.replacingOccurrences(of: "\n", with: " ").trimmingCharacters(in: .whitespaces)
        guard !t.isEmpty else { return }
        store.answer(work.id, text: t)
        feedback = ""
    }
}

/// The work header's pill while the agent is in plan mode.
struct PlanModePill: View {
    @Environment(AppStore.self) private var store
    let work: Work

    var body: some View {
        if store.agentState(work.id)?.mode == PermissionMode.plan || store.prompt(work.id)?.isPlan == true {
            Text("Plan mode")
                .font(.ui(size: 12, weight: .semibold))
                .foregroundStyle(Palette.primary)
                .padding(.horizontal, 10)
                .frame(height: 24)
                .background(Palette.primary.opacity(0.15), in: Pill())
                .help("The agent plans before it writes code: it shows you a plan to approve")
        }
    }
}
