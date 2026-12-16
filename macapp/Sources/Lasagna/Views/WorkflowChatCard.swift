import SwiftUI

/// A workflow's firing in a work's chat: a card saying which rule ran,
/// why and what it did, or, for a rule that asks first, an amber "wants to
/// run" card with Run now and Skip.
struct WorkflowChatCard: View {
    @Environment(AppStore.self) private var store
    let run: WorkflowRun
    let work: Work

    var body: some View {
        let _ = RenderCount.hit("WorkflowChatCard")
        if let p = run.planning {
            planning(p)
        } else if let b = run.before {
            before(b)
        } else if run.isPending {
            pending
        } else {
            ran
        }
    }

    /// A plan round in the chat: one line saying how it went. The plan and
    /// its takes are on the plan's card while it waits.
    private func planning(_ p: PlanRound) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: "list.bullet.clipboard").font(.ui(size: 12)).foregroundStyle(Palette.pasta)
                Text(run.ruleName.isEmpty ? "Review profiles' takes" : run.ruleName).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Text(Self.planLine(p)).font(.ui(size: 12)).foregroundStyle(Palette.muted).lineLimit(2)
                Spacer(minLength: 8)
                Text(RuleText.ago(run.date)).font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
            if run.delivery != nil || Self.planSent(p) {
                DeliveryLine(delivery: run.delivery, ref: run.id, work: work).padding(.leading, 20)
            }
        }
        .padding(.horizontal, Theme.medium)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.card, radius: 12, stroke: Palette.border)
    }

    /// Whether a plan round from before deliveries were kept typed its
    /// concerns into the agent: a revise round's, or ones to address.
    static func planSent(_ p: PlanRound) -> Bool {
        let sent = p.takes.reduce(0) { $0 + ($1.sent ?? []).count }
        return (p.isRevise && p.phase == PlanPhase.sent && !p.takes.isEmpty) || (!p.isRevise && p.phase == PlanPhase.approved && sent > 0)
    }

    /// "Takes from Dana's and Priya's profiles · 2 concerns · approved".
    static func planLine(_ p: PlanRound) -> String {
        let names = Teammate.profiles(p.takes.map(\.firstName))
        let n = p.takes.reduce(0) { $0 + $1.concerns.count }
        let concerns = n == 1 ? "1 concern" : "\(n) concerns"
        if p.isHeld {
            let v = (p.version ?? 1) > 1 ? "Version \(p.version!) of the plan" : "The plan"
            return v + " waits for you · nothing started" + (p.takes.isEmpty ? "" : " · takes from \(names), \(concerns)")
        }
        switch p.phase {
        case PlanPhase.starting:
            return p.start == "auto" ? "Started the plan in auto mode" : "Started the plan"
        case PlanPhase.after:
            return "Takes from \(names) came back after the plan was approved · \(concerns)"
        case PlanPhase.taking:
            return p.isRevise ? "Getting takes from \(names); the plan waits for them" : "Getting takes from \(names) on the plan…"
        case PlanPhase.sent where p.takes.isEmpty:
            return "Sent your feedback; the agent revises the plan"
        case PlanPhase.sent:
            return p.isRevise ? "\(concerns) from \(names) for the agent to revise the plan" : "Sent the plan back with \(concerns)"
        case PlanPhase.revised:
            return p.shapedLine + " · waiting for you"
        case PlanPhase.timedOut:
            return p.note ?? "The takes didn't finish; the plan shows as it is"
        case PlanPhase.approved where p.takes.isEmpty:
            return p.start == "auto" ? "Plan approved in auto mode" : "Plan approved"
        case PlanPhase.approved:
            let sent = p.takes.reduce(0) { $0 + ($1.sent ?? []).count }
            return "Takes from \(names) · \(concerns) · approved" + (sent > 0 && !p.isRevise ? ", \(sent) to address" : "")
        case PlanPhase.ended:
            return "Takes from \(names) · \(concerns) · " + (p.note ?? "a newer plan came")
        default:
            return "Takes from \(names) · \(concerns) · with the plan"
        }
    }

    private var failed: Bool { run.state == RunState.failed }
    private var skipped: Bool { run.state == RunState.skipped }

    private var ran: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: WorkflowSymbol.name).font(.ui(size: 12))
                .foregroundStyle(failed ? Palette.danger : skipped ? Palette.muted : Palette.pasta).padding(.top, 2)
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(run.ruleName).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    if failed {
                        Label("Failed", systemImage: "exclamationmark.circle.fill")
                            .font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.danger)
                    } else if skipped {
                        Text("Skipped").font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.muted)
                    }
                    Spacer(minLength: 8)
                    Text(RuleText.ago(run.date)).font(.ui(size: 11)).foregroundStyle(Palette.faint)
                }
                Text(headline).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                    Text(l).font(.ui(size: 12)).foregroundStyle(skipped ? Palette.muted : Palette.text2)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let e = run.error, !e.isEmpty {
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.danger).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if run.delivery != nil || (!skipped && (run.did ?? []).contains(where: Self.toldAgent)) {
                    DeliveryLine(delivery: run.delivery, ref: run.id, work: work)
                }
            }
        }
        .padding(.horizontal, Theme.medium)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(failed ? Palette.dangerSurface : Palette.card, radius: 12,
                 stroke: failed ? Palette.danger.opacity(0.5) : Palette.border)
    }

    private var headline: String {
        switch run.state {
        case RunState.running: return "Running because " + run.why
        case RunState.skipped: return "You skipped it. It would have run because " + run.why
        case RunState.failed: return "Ran because " + run.why + ", and stopped"
        default: return "Ran because " + run.why
        }
    }

    /// What it did, or for a run that didn't, what it would have done.
    private var lines: [String] {
        switch run.state {
        case RunState.running: return (run.plan ?? []).map { "Doing: " + $0 }
        case RunState.skipped: return (run.plan ?? []).map { "Would have: " + lowerFirst($0) }
        default: return (run.did ?? []).map { (Self.toldAgent($0) ? "→ " : "✓ ") + $0 }
        }
    }

    /// A line saying the agent was told something: whether it got it shows
    /// on the card's delivery line, not as a tick.
    static func toldAgent(_ line: String) -> Bool {
        line.hasPrefix("Told the agent") || line.hasPrefix("Asked the agent")
    }

    /// A Before round: who's looking at the held PR or commit, what each
    /// found, and where the PR or commit stands.
    private func before(_ b: BeforeRound) -> some View {
        let tint = beforeTint(b.phase)
        return HStack(alignment: .top, spacing: 10) {
            Image(systemName: WorkflowSymbol.name).font(.ui(size: 12)).foregroundStyle(tint).padding(.top, 2)
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(run.ruleName).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                    Spacer(minLength: 8)
                    Text(RuleText.ago(run.date)).font(.ui(size: 11)).foregroundStyle(Palette.faint)
                }
                Text(BeforeText.headline(b))
                    .font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.muted)
                ForEach(Array(b.takes.enumerated()), id: \.offset) { _, t in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        takeMark(t)
                        Text(BeforeText.entry(t, phase: b.phase, delivered: run.delivery?.isDelivered ?? true))
                            .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                HStack(spacing: 6) {
                    if b.phase == BeforePhase.holding { ProgressView().controlSize(.mini) }
                    Text(BeforeText.status(b)).font(.ui(size: 12, weight: .semibold)).foregroundStyle(tint)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .background(tint.opacity(0.12), in: RoundedRectangle(cornerRadius: Theme.r(6), style: .continuous))
                .padding(.top, 2)
                if run.delivery != nil || BeforeText.sends(b.phase) {
                    DeliveryLine(delivery: run.delivery, ref: run.id, work: work)
                }
                if let e = run.error, !e.isEmpty {
                    Text(e).font(.ui(size: 12)).foregroundStyle(Palette.muted).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .padding(.horizontal, Theme.medium)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(b.phase == BeforePhase.holding ? Palette.warning.opacity(0.06) : Palette.card, radius: 12,
                 stroke: b.phase == BeforePhase.holding ? Palette.warning.opacity(0.45) : Palette.border)
    }

    /// Holding and timed out are amber (timing out lets the PR through; it
    /// isn't a failure), sent and fixed pasta, the rest quiet.
    private func beforeTint(_ phase: String) -> Color {
        switch phase {
        case BeforePhase.holding, BeforePhase.timedOut: return Palette.warning
        case BeforePhase.sent, BeforePhase.fixed: return Palette.pasta
        default: return Palette.muted
        }
    }

    @ViewBuilder private func takeMark(_ t: BeforeTake) -> some View {
        Group {
            switch t.state {
            case RunState.running: Image(systemName: "ellipsis.circle").foregroundStyle(Palette.muted)
            case RunState.failed: Image(systemName: "exclamationmark.circle").foregroundStyle(Palette.warning)
            default:
                if t.findings > 0 {
                    Image(systemName: "flag.fill").foregroundStyle(Palette.pasta)
                } else {
                    Image(systemName: "checkmark.circle").foregroundStyle(Palette.success)
                }
            }
        }
        .font(.ui(size: 11))
    }

    private var pending: some View {
        let busy = store.decidingRuns.contains(run.id)
        return VStack(alignment: .leading, spacing: Theme.small) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Image(systemName: WorkflowSymbol.name).font(.ui(size: 12)).foregroundStyle(Palette.warning)
                Text(run.ruleName).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text)
                Spacer(minLength: 8)
                Text(RuleText.ago(run.date)).font(.ui(size: 11)).foregroundStyle(Palette.faint)
            }
            Text("Wants to run: " + run.why).font(.ui(size: 12, weight: .medium)).foregroundStyle(Palette.warning)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(Array((run.plan ?? []).enumerated()), id: \.offset) { _, line in
                Text("Will " + lowerFirst(line)).font(.ui(size: 12)).foregroundStyle(Palette.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: Theme.small) {
                Group {
                    Button("Run now") { store.decideRun(work.id, run, run: true) }
                        .buttonStyle(LasagnaButton(kind: .primary))
                    Button("Skip") { store.decideRun(work.id, run, run: false) }
                        .buttonStyle(LasagnaButton(kind: .secondary))
                }
                .disabled(busy || work.isOffline)
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Edit workflow") { store.openWorkflows(rule: run.rule) }
                    .buttonStyle(LasagnaButton(kind: .secondary))
                    .help("Open this workflow on the Workflows page")
            }
        }
        .padding(.horizontal, Theme.medium)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(Palette.warning.opacity(0.08), radius: 12, stroke: Palette.warning.opacity(0.55))
    }

    private func lowerFirst(_ s: String) -> String {
        guard let f = s.first else { return s }
        return f.lowercased() + s.dropFirst()
    }
}
