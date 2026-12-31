import MarkdownUI
import SwiftUI

extension AppStore {
    /// Opens a step's agent, staying in the workshop.
    func openAgent(of t: Subtask) {
        if let w = planAgent(t) { boardDetail = w.id }
    }
}

/// A phase on the drawing: its name and goal over its steps, gray until
/// it's going and green once it's done.
struct PhaseBand: View {
    @Environment(AppStore.self) private var store
    let span: PRPlan.Span
    let project: Project
    let width: CGFloat
    let height: CGFloat
    let band: CGFloat
    @State private var hover = false

    var body: some View {
        let p = span.phase.map { store.progress(of: $0, in: project) }
        let color = PhaseInk.of(span.number) ?? Shop.inkMuted
        let on = span.phase.map { store.planPick == .phase($0.key) } ?? false
        ZStack(alignment: .topLeading) {
            RoundedRectangle(cornerRadius: Theme.r(4)).fill(color.opacity(0.07))
            Button { if let ph = span.phase { if on { store.closePlanPick() } else { store.pickPlan(.phase(ph.key)) } } } label: {
                VStack(alignment: .leading, spacing: 3) {
                    if let ph = span.phase, let p {
                        HStack(spacing: 6) {
                            Text("Phase \(span.number + 1)").fontWeight(.semibold).foregroundStyle(color)
                            Spacer(minLength: 4)
                            Text(p.text).foregroundStyle(p.color)
                        }
                        .font(.ui(size: 11.5)).lineLimit(1)
                        Text(ph.title).font(.ui(size: 14, weight: .semibold)).foregroundStyle(Shop.ink).lineLimit(1)
                        Text(ph.goal ?? "").font(.ui(size: 11.5)).foregroundStyle(Shop.inkMuted).lineLimit(2).multilineTextAlignment(.leading)
                    } else {
                        Text("Before the phases").font(.ui(size: 14, weight: .semibold)).foregroundStyle(Shop.inkMuted).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 10).padding(.top, 10)
                .frame(width: width, height: band, alignment: .topLeading)
                .background(color.opacity(hover || on ? 0.2 : 0.1))
                .overlay(alignment: .top) { Rectangle().fill(color).frame(height: 3) }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain).disabled(span.phase == nil)
            .onHover { hover = $0 && span.phase != nil }
            .help(span.phase == nil ? "" : "What this phase puts live")
        }
        .frame(width: width, height: height, alignment: .topLeading)
        .clipShape(RoundedRectangle(cornerRadius: Theme.r(4)))
    }
}

/// The whole plan's one approval. Nothing is built before it.
struct PlanGate: View {
    @Environment(AppStore.self) private var store
    let work: Work
    let project: Project
    @State private var changing = false
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        let subs = project.subtasks ?? []
        let proposed = subs.filter { $0.isProposed && !$0.isLinked }
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .center, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(title(proposed)).font(.ui(size: 15, weight: .semibold)).foregroundStyle(Palette.text)
                    Text(line(store.startsNow(subs), proposed)).font(.ui(size: 13)).foregroundStyle(Palette.text2).fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if !changing {
                    Button("Change something…") { changing = true }.buttonStyle(LasagnaButton())
                    Button(busy ? "Starting…" : "Approve plan", action: approve).buttonStyle(LasagnaButton(kind: .primary)).disabled(busy)
                }
            }
            if changing { SendBackField(work: work, opening: "Change the plan: ", stage: .planning, verb: "Send") { changing = false } }
            if let error { ErrorText(error) }
        }
        .padding(14)
        .surface(Palette.card, radius: 8, stroke: NeedsKind.amber.opacity(0.5))
    }

    private func title(_ proposed: [Subtask]) -> String {
        let steps = "\(proposed.count) step\(proposed.count == 1 ? "" : "s")"
        let phases = project.phases?.count ?? 0
        if project.isApproved { return steps + " more to approve" }
        return phases > 1 ? "\(steps) in \(phases) phases" : steps
    }

    private func line(_ now: [Subtask], _ proposed: [Subtask]) -> String {
        if work.isWorking { return "The lead is still working on it. Click a step to see what will happen in it." }
        let rest = proposed.count - now.count
        let then = now.isEmpty ? "" : rest == 0 ? " They start once you approve." : " Once you approve, \(now.count) start\(now.count == 1 ? "s" : "") straight away and the rest follow in order."
        return "Click a step to see what will happen in it." + then
    }

    private func approve() {
        (busy, error) = (true, nil)
        Task {
            do {
                try await store.approve(project)
                store.closePlanPick()
            } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

/// Whether a phase waits for the one before it.
struct PriorityMenu: View {
    @Environment(AppStore.self) private var store
    let project: Project

    var body: some View {
        Menu {
            item("Safety first: one phase at a time", Project.safety)
            item("Speed first: build phases ahead", Project.speed)
        } label: {
            HStack(spacing: 5) {
                Text(project.priority == Project.safety ? "Safety first" : project.priority == Project.speed ? "Speed first" : "Safety or speed?")
                Image(systemName: "chevron.down").font(.ui(size: 9, weight: .semibold))
            }
            .font(.ui(size: 13))
        }
        .menuStyle(.button).menuIndicator(.hidden).buttonStyle(LasagnaButton(kind: .quiet)).fixedSize()
        .help("With safety first, a phase starts once everything in the one before is merged or done")
    }

    private func item(_ title: String, _ value: String) -> some View {
        Toggle(title, isOn: Binding(get: { project.priority == value }, set: { _ in if project.priority != value { store.setPriority(project.id, value) } }))
    }
}

extension PRProgress {
    /// Its colour on the page rather than on blueprint paper.
    var pageColor: Color {
        needsYou ? NeedsKind.amber : stuck || stopped ? Palette.danger : fixing ? Palette.warning : quiet ? Palette.muted : step == .building ? Palette.accent : Palette.success
    }
}

/// A step's or phase's state, in the page's colours.
private struct StepState: View {
    let progress: PRProgress

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: progress.symbol).font(.ui(size: 11.5))
            Text(progress.text).font(.ui(size: 12.5)).lineLimit(1)
        }
        .foregroundStyle(progress.pageColor).fixedSize()
    }
}

/// Steps as a list; each opens beside it.
private struct StepRows: View {
    @Environment(AppStore.self) private var store
    let steps: [Subtask]
    let project: Project

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(steps.enumerated()), id: \.element.id) { i, t in
                if i > 0 { Divider() }
                let on = store.planPick == .step(t.key)
                Button { if on { store.closePlanPick() } else { store.pickPlan(.step(t.key)) } } label: {
                    HStack(spacing: 10) {
                        Text(store.planTitle(t)).font(.ui(size: 13.5, weight: .medium)).foregroundStyle(Palette.text).lineLimit(1)
                        Spacer(minLength: 8)
                        StepState(progress: store.progress(t, in: project.subtasks ?? []))
                    }
                    .padding(.horizontal, 12).padding(.vertical, 9)
                    .background(on ? Palette.selected : .clear)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .surface(Palette.card, radius: 10)
    }
}

/// What you clicked on the diagram, beside it: a step or a phase.
struct PlanPanel: View {
    @Environment(AppStore.self) private var store
    let pick: PlanPick
    let work: Work
    let project: Project
    @State private var changing = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                switch pick {
                case .step(let key):
                    if let t = project.subtasks?.first(where: { $0.key == key }) { step(t) } else { gone }
                case .phase(let key):
                    if let i = project.phases?.firstIndex(where: { $0.key == key }), let ph = project.phases?[i] { phase(ph, i + 1) } else { gone }
                }
            }
            .padding(18)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .overlay(alignment: .topTrailing) { IconButton(symbol: "xmark", help: "Close") { store.closePlanPick() }.keyboardShortcut(.cancelAction).padding(12) }
        .onChange(of: pick) { changing = false }
    }

    private var gone: some View { Text("This isn't on the plan any more.").font(.ui(size: 13.5)).foregroundStyle(Palette.muted) }

    @ViewBuilder private func step(_ t: Subtask) -> some View {
        heading(project.phases?.firstIndex { $0.key == t.phase }.map { "Step \(t.key), phase \($0 + 1)" } ?? "Step \(t.key)", store.planTitle(t), store.progress(t, in: project.subtasks ?? []),
                [store.planRepo(t), t.heavy == true ? "builds on a cloud box" : nil].compactMap { $0 }.joined(separator: ", "))
        StepBody(subtask: t, work: work, project: project).id(t.key)
    }

    @ViewBuilder private func phase(_ ph: Phase, _ n: Int) -> some View {
        heading("Phase \(n) of \(project.phases?.count ?? n)", ph.title, store.progress(of: ph, in: project), "")
        PlanPart(title: "What goes live", text: ph.goal)
        PlanPart(title: "Done when", text: ph.doneWhen ?? ph.done.map { $0.map { "- " + $0 }.joined(separator: "\n") })
        PlanSteps(title: "Steps", steps: project.steps(of: ph), project: project)
        if changing {
            SendBackField(work: work, opening: "Change phase \(n) of the plan (\(ph.title)): ", stage: store.hasProposed(work.id) ? .planning : .building, verb: "Send") { changing = false }
        } else {
            Button("Ask for a change…") { changing = true }.buttonStyle(LasagnaButton())
        }
    }

    private func heading(_ over: String, _ title: String, _ p: PRProgress, _ under: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(over).font(.ui(size: 12.5)).foregroundStyle(Palette.muted).padding(.trailing, 36)
            Text(title).font(.ui(size: 17, weight: .semibold)).foregroundStyle(Palette.text).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            StepState(progress: p)
            if !under.isEmpty { Text(under).font(.ui(size: 12.5)).foregroundStyle(Palette.muted) }
        }
    }
}

/// What happens in a step, its agent, its PR and asking for a change.
struct StepBody: View {
    @Environment(AppStore.self) private var store
    let subtask: Subtask
    let work: Work
    let project: Project
    /// All but the first of it waits behind a click.
    var folded = false
    @State private var changing = false

    var body: some View {
        let t = subtask, subs = project.subtasks ?? []
        let p = store.progress(t, in: subs)
        let after = subs.filter { $0.dependsOn?.contains(t.key) == true }
        VStack(alignment: .leading, spacing: folded ? 14 : 18) {
            if folded, let what = t.what.nonEmpty { PlanProse(what) }
            if !folded { rest(after) }
            // Wraps where there's no room for all of them.
            FlowLayout(spacing: 8) {
                if store.planAgent(t) != nil { Button("Talk to its agent") { store.openAgent(of: t) }.buttonStyle(LasagnaButton(kind: p.quiet ? .secondary : .primary)) }
                if let pr = store.planPR(t) { PRChip(pr: pr).frame(height: 32) }
                if !changing { Button("Ask for a change…") { changing = true }.buttonStyle(LasagnaButton()) }
                if p.quiet, !t.isLinked, after.isEmpty, !changing {
                    Button("Take off the plan") { store.retire(work.id, t.key); store.closePlanPick() }.buttonStyle(LasagnaButton(kind: .quiet))
                        .help("You can put it back from the plan's history")
                }
            }
            if changing { SendBackField(work: work, opening: "Change step \(t.key) of the plan: ", stage: store.hasProposed(work.id) ? .planning : .building, verb: "Send") { changing = false } }
            if folded {
                if t.check.nonEmpty != nil || t.risk.nonEmpty != nil || t.brief.nonEmpty != nil || !after.isEmpty || t.dependsOn?.isEmpty == false {
                    fold("More about it") { VStack(alignment: .leading, spacing: 16) { rest(after); brief } }
                }
            } else { brief }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder private func rest(_ after: [Subtask]) -> some View {
        if !folded { PlanPart(title: "What happens", text: subtask.what) }
        PlanPart(title: "How it's checked", text: subtask.check)
        PlanPart(title: "If it goes wrong", text: subtask.risk)
        let first = (project.subtasks ?? []).filter { subtask.dependsOn?.contains($0.key) == true }
        if !first.isEmpty { PlanSteps(title: "Needs first", steps: first, project: project, note: subtask.why) }
        if !after.isEmpty { PlanSteps(title: "Comes before", steps: after, project: project) }
    }

    @ViewBuilder private var brief: some View {
        if let b = subtask.brief.nonEmpty { fold("What its agent is told") { PlanProse(b) } }
    }

    private func fold<C: View>(_ title: String, @ViewBuilder _ content: @escaping () -> C) -> some View {
        DisclosureGroup { content().padding(.top, 8).frame(maxWidth: .infinity, alignment: .leading) } label: {
            Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
        }
    }
}

/// The plan's own words, which are markdown.
struct PlanProse: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View { Markdown(MarkdownCache.content(text)).markdownTheme(.lasagna).textSelection(.enabled) }
}

private struct PlanPart: View {
    let title: String
    let text: String?

    var body: some View {
        if let text = text.nonEmpty {
            VStack(alignment: .leading, spacing: 5) {
                Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
                PlanProse(text)
            }
        }
    }
}

private struct PlanSteps: View {
    let title: String
    let steps: [Subtask]
    let project: Project
    var note: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.ui(size: 13, weight: .semibold)).foregroundStyle(Palette.text2)
            if let note = note.nonEmpty { Text(note).font(.ui(size: 13)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true) }
            StepRows(steps: steps, project: project)
        }
    }
}
