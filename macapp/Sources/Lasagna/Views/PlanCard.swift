import MarkdownUI
import SwiftUI

/// The plan the agent presented, pinned above the composer.
///
/// A plan Lasagna holds ("Plan ready · nothing started"): Start lets the
/// agent present it again and approves Claude Code's dialog the "manually
/// approve edits" way (Start in auto mode, the other way); Send feedback
/// types the words and the checked concerns into the agent, which revises
/// the plan and presents it again, the card's next version; Get takes asks
/// teammates for their take on it.
///
/// Claude Code's plan dialog on screen (a joined machine's work): the
/// teammates' takes sit under the plan, and Approve and address N, Send
/// back and Approve as is answer the dialog.
///
/// Takes back after the plan was approved: their concerns, checked, and
/// Send to agent, which types them as a message. Errors show on the card.
struct PlanCard: View {
    @Environment(AppStore.self) private var store
    let work: Work
    /// Claude Code's plan dialog, when it's on screen.
    let prompt: Prompt?
    /// Set by the snapshot test, in place of the work's chat.
    var previewRound: WorkflowRun?
    var previewError: String?
    /// In the big sheet: the plan takes all the height there is.
    var expanded = false
    /// The plan's height in the chat, set by dragging its bottom edge and
    /// kept for every plan.
    @AppStorage("planCardHeight") private var planHeight: Double = 240
    @State private var dragFrom: Double?
    @State private var unchecked: Set<String> = []
    @State private var feedback = ""

    private var run: WorkflowRun? {
        previewRound ?? (work.isRemote ? nil : prompt == nil ? store.planCardRound(work.id) : store.planRound(work.id))
    }
    private var round: PlanRound? { run?.planning }
    private var held: Bool { round?.isHeld == true }
    private var after: Bool { round?.isAfter == true }
    private var phase: String { round?.phase ?? "" }
    private var busy: Bool { store.planBusy.contains(work.id) }
    private var error: String? { previewError ?? store.planErrors[work.id] ?? run?.error }

    var body: some View {
        let _ = RenderCount.hit("PlanCard")
        VStack(alignment: .leading, spacing: 0) {
            header
            Divider().overlay(Palette.border)
            if !after {
                plan
            }
            if let r = round, !r.takes.isEmpty {
                if !after { Divider().overlay(Palette.border) }
                takes(r).background(Palette.raised.opacity(0.5))
            }
            if let e = error, !e.isEmpty {
                Divider().overlay(Palette.border)
                errorRow(e)
            }
            if held || after || prompt != nil {
                Divider().overlay(Palette.border)
                buttons
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 14)
        .disabled(work.isOffline)
    }

    private var header: some View {
        HStack(spacing: 8) {
            Text("PLAN").font(.ui(size: 12, weight: .bold)).kerning(0.4).foregroundStyle(Palette.primary)
            if let v = round?.version, v > 1, !after {
                Text("v\(v)")
                    .font(.ui(size: 11, weight: .semibold))
                    .foregroundStyle(Palette.primary)
                    .padding(.horizontal, 6)
                    .frame(height: 18)
                    .background(Palette.primary.opacity(0.15), in: Capsule())
                    .help("The agent revised the plan: this is version \(v)")
            }
            Text(work.summary).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Palette.text).lineLimit(1)
            Spacer(minLength: 8)
            status
            Button(prompt == nil ? "Terminal" : "Answer in terminal") { store.pane(for: work.id).showTerminal = true }
                .buttonStyle(.plain)
                .font(.ui(size: 12))
                .foregroundStyle(Palette.faint)
            if !expanded && !after {
                IconButton(symbol: "arrow.up.left.and.arrow.down.right", help: "Open the plan big") {
                    store.sheet = .plan(work.id)
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    @ViewBuilder private var status: some View {
        if held {
            Text("Plan ready · nothing started").font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.text2)
        } else if phase == PlanPhase.starting && prompt == nil {
            HStack(spacing: 6) {
                ProgressView().controlSize(.mini)
                Text(round?.start == "auto" ? "Starting in auto mode…" : "Starting…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if phase == PlanPhase.sent && prompt == nil {
            HStack(spacing: 6) {
                ProgressView().controlSize(.mini)
                Text("Revising with your feedback…").font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
        } else if after {
            Text("Takes came back after the plan was approved").font(.ui(size: 12)).foregroundStyle(Palette.muted)
        } else {
            Text("Waiting for your approval").font(.ui(size: 12)).foregroundStyle(Palette.muted)
        }
    }

    /// The plan as the round has it (its latest version), else as the
    /// screen shows it.
    private var planText: String {
        if let r = round, !r.latest.isEmpty { return r.latest }
        return prompt?.input ?? ""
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
        .frame(maxHeight: expanded ? .infinity : planHeight)
        .fixedSize(horizontal: false, vertical: !expanded)
        .opacity(phase == PlanPhase.sent && prompt == nil ? 0.6 : 1)
        .overlay(alignment: .bottom) {
            if !expanded { resizeHandle }
        }
    }

    /// The plan area's bottom edge: drag it to make every plan taller or
    /// shorter in the chat; double-click goes back to the default.
    private var resizeHandle: some View {
        Capsule()
            .fill(Palette.border)
            .frame(width: 36, height: 4)
            .frame(maxWidth: .infinity)
            .frame(height: 10)
            .contentShape(Rectangle())
            .onHover { inside in
                if inside { NSCursor.resizeUpDown.push() } else { NSCursor.pop() }
            }
            .gesture(DragGesture(minimumDistance: 1)
                .onChanged { g in
                    let from = dragFrom ?? planHeight
                    dragFrom = from
                    planHeight = min(max(from + g.translation.height, 120), 900)
                }
                .onEnded { _ in dragFrom = nil })
            .onTapGesture(count: 2) { planHeight = 240 }
            .help("Drag to resize the plan; double-click for the default height")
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
            if r.phase == PlanPhase.revised && r.unsent.isEmpty && !r.takes.contains(where: \.isRunning) {
                shaped(r)
            } else if r.takes.allSatisfy(\.isRunning) {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Getting takes from \(r.takes.map(\.firstName).joined(separator: ", "))…")
                        .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                }
            } else {
                if r.phase == PlanPhase.revised && !r.shapedBy.isEmpty {
                    shaped(r)
                }
                ForEach(r.takes) { t in take(t, r) }
            }
            if let n = r.note, !n.isEmpty {
                Text(n).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    /// A take's concerns the card offers: once some went to the agent (as
    /// feedback, or back from a revise round), only the rest.
    private func shown(_ t: PlanTake, _ r: PlanRound) -> [PreReviewFinding] {
        guard held || after || r.phase == PlanPhase.revised else { return t.concerns }
        return t.concerns.filter { !(t.sent ?? []).contains($0.id) }
    }

    @ViewBuilder private func take(_ t: PlanTake, _ r: PlanRound) -> some View {
        let cs = shown(t, r)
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
        } else if cs.isEmpty {
            HStack(spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                Text("\(t.fullName): no \(t.concerns.isEmpty ? "" : "new ")concerns").font(.ui(size: 13)).foregroundStyle(Palette.muted)
            }
        } else {
            HStack(alignment: .top, spacing: 10) {
                TeammateAvatar(login: t.login, name: t.name, has: t.avatar ?? false, size: 24)
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        (Text(t.fullName).font(.ui(size: 13, weight: .semibold)).foregroundColor(Palette.text)
                            + Text(" · \(cs.count) \(cs.count == 1 ? "concern" : "concerns")")
                            .font(.ui(size: 13)).foregroundColor(Palette.warning))
                        if store.isGuest(t.login) {
                            GuestBadge(small: true)
                            Text("simulated from public reviews").font(.ui(size: 11)).foregroundStyle(Palette.faint)
                        }
                    }
                    ForEach(cs) { c in concern(c, of: t, open: r.phase != PlanPhase.sent && r.phase != PlanPhase.starting) }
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

    private func errorRow(_ e: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").font(.ui(size: 12)).foregroundStyle(Palette.danger)
            Text(e).font(.ui(size: 12)).foregroundStyle(Palette.text).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
            if store.planErrors[work.id] != nil {
                Button("Dismiss") { store.planErrors[work.id] = nil }
                    .buttonStyle(.plain).font(.ui(size: 12)).foregroundStyle(Palette.faint)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(Palette.danger.opacity(0.08))
        .accessibilityElement(children: .combine)
    }

    // MARK: buttons

    /// The checked concerns, "login/id", of takes that are back and not
    /// sent yet.
    private var checked: [String] {
        guard let r = round, r.phase != PlanPhase.sent, r.phase != PlanPhase.starting else { return [] }
        if prompt != nil && !held {
            guard r.phase != PlanPhase.revised else { return [] }
            return r.takes.flatMap { t in t.concerns.map(t.key) }.filter { !unchecked.contains($0) }
        }
        return r.unsent.filter { !unchecked.contains($0) }
    }

    @ViewBuilder private var buttons: some View {
        if after {
            afterButtons
        } else if held {
            heldButtons
        } else {
            dialogButtons
        }
    }

    private var takeMenu: some View {
        Group {
            if !work.isRemote && !store.teammates.isEmpty {
                Menu {
                    ForEach(store.teammates.filter { $0.hasProfile }) { t in
                        Button(t.display) { store.planTake(work.id, login: t.login) }
                    }
                } label: {
                    Text((round?.takes ?? []).isEmpty ? "Get takes" : "Get another take").font(.ui(size: 13)).foregroundStyle(Palette.muted)
                }
                .modifier(ThemedMenuStyle())
                .fixedSize()
            }
        }
    }

    /// A held plan: Start, Start in auto mode, Get takes, and feedback.
    private var heldButtons: some View {
        let n = checked.count
        let typed = !feedback.trimmingCharacters(in: .whitespaces).isEmpty
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Button("Start") { store.planAct(work.id, PlanAction.start, run: run) }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .keyboardShortcut(.defaultAction)
                    .help("Approve the plan: the agent starts, asking before it edits")
                Button("Start in auto mode") { store.planAct(work.id, PlanAction.startAuto, run: run) }
                    .buttonStyle(LasagnaButton())
                    .help("Approve the plan and let the agent work in Claude Code's auto mode")
                Spacer()
                takeMenu
            }
            HStack(spacing: 8) {
                TextField("", text: $feedback, prompt: Text("Tell Claude what to change…").foregroundStyle(Palette.faint))
                    .textFieldStyle(.plain)
                    .font(.ui(size: 13))
                    .padding(.horizontal, 10)
                    .frame(height: 32)
                    .surface(Palette.canvas, radius: 9, stroke: Palette.border)
                    .onSubmit(sendFeedback)
                Button(!typed && n > 0 ? "Send \(n) as feedback" : n > 0 ? "Send feedback + \(n)" : "Send feedback", action: sendFeedback)
                    .buttonStyle(LasagnaButton())
                    .disabled(!typed && n == 0)
                    .help("The agent revises the plan and shows it again; nothing starts")
            }
        }
        .disabled(busy)
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    /// Takes back after approval: send the checked concerns as a message.
    private var afterButtons: some View {
        let n = checked.count
        return HStack(spacing: 8) {
            Button(n == 1 ? "Send 1 concern to agent" : "Send \(n) concerns to agent") {
                store.planAct(work.id, PlanAction.send, run: run, concerns: checked)
            }
            .buttonStyle(LasagnaButton(kind: .primary))
            .keyboardShortcut(.defaultAction)
            .disabled(n == 0)
            .help("Type the checked concerns into the agent as a message")
            Button("Dismiss") { store.planAct(work.id, PlanAction.dismiss, run: run) }
                .buttonStyle(LasagnaButton(kind: .quiet))
            Spacer()
        }
        .disabled(busy)
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    /// Claude Code's plan dialog on screen.
    private var dialogButtons: some View {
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
                takeMenu
            }
            if n == 0 && prompt?.other != nil {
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
        .disabled(busy)
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    private func sendFeedback() {
        let t = feedback.replacingOccurrences(of: "\n", with: " ").trimmingCharacters(in: .whitespaces)
        if held {
            let n = checked
            guard !t.isEmpty || !n.isEmpty else { return }
            store.planAct(work.id, PlanAction.feedback, run: run, concerns: n, text: t)
        } else {
            guard !t.isEmpty else { return }
            store.answer(work.id, text: t)
        }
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

/// A work's plan in a big, resizable sheet: the same card, with the plan
/// taking all the height. It closes itself once the plan is no longer
/// waiting (started, or the dialog answered).
struct PlanSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let workID: String

    var body: some View {
        let prompt = store.prompt(workID)
        let showing = (prompt?.isPlan == true) || store.planCardRound(workID) != nil
        VStack(spacing: 0) {
            HStack {
                Text("Plan").font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                Spacer()
                Button("Done") { dismiss() }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 16)
            .frame(height: 52)
            Rectangle().fill(Palette.border).frame(height: 1)
            if let work = store.work(workID), showing {
                PlanCard(work: work, prompt: prompt?.isPlan == true ? prompt : nil, expanded: true)
                    .padding(16)
                    .frame(maxHeight: .infinity, alignment: .top)
            } else {
                EmptyNote(symbol: "checkmark.circle", title: "No plan waiting", detail: "It was started or answered.")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .frame(minWidth: 760, idealWidth: 1000, minHeight: 560, idealHeight: 820)
        .background(Palette.canvas)
        .onChange(of: showing) { if !showing { dismiss() } }
    }
}
