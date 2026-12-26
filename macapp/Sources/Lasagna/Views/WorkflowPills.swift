import SwiftUI

/// Lays its views out left to right and wraps them onto more lines, each
/// line's views centred on one another: a rule read as a sentence.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6
    var lineSpacing: CGFloat = 6

    private func lines(_ subviews: Subviews, width: CGFloat) -> [[(Int, CGSize)]] {
        var out: [[(Int, CGSize)]] = [[]]
        var x: CGFloat = 0
        for (i, v) in subviews.enumerated() {
            let size = v.sizeThatFits(ProposedViewSize(width: width, height: nil))
            if x > 0 && x + size.width > width {
                out.append([])
                x = 0
            }
            out[out.count - 1].append((i, size))
            x += size.width + spacing
        }
        return out
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        let ls = lines(subviews, width: width)
        var h: CGFloat = 0
        var w: CGFloat = 0
        for (n, line) in ls.enumerated() {
            h += (line.map(\.1.height).max() ?? 0) + (n > 0 ? lineSpacing : 0)
            w = max(w, line.reduce(0) { $0 + $1.1.width } + spacing * CGFloat(max(line.count - 1, 0)))
        }
        return CGSize(width: proposal.width ?? w, height: h)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(subviews, width: bounds.width) {
            let lh = line.map(\.1.height).max() ?? 0
            var x = bounds.minX
            for (i, size) in line {
                subviews[i].place(at: CGPoint(x: x, y: y + (lh - size.height) / 2), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += lh + lineSpacing
        }
    }
}

/// One part of a rule as a pill that opens a small popover: the trigger
/// (accented), the scope, or an action. A part that still needs choosing
/// is a red dashed pill.
struct RulePill<Popup: View>: View {
    let text: String
    var accent = false
    var missing = false
    var disabled = false
    @ViewBuilder let popup: (_ close: @escaping () -> Void) -> Popup
    @State private var open = false
    @State private var hovering = false

    var body: some View {
        let r = Theme.r(8)
        Button { open = true } label: {
            HStack(spacing: 6) {
                Text(text).lineLimit(1)
                Image(systemName: "chevron.down")
                    .font(.ui(size: 9, weight: .semibold))
                    .foregroundStyle(missing ? Palette.danger : Palette.muted)
            }
            .font(.ui(size: 13, weight: accent || missing ? .semibold : .regular))
            .foregroundStyle(missing ? Palette.danger : Palette.text)
            .padding(.horizontal, 10)
            .frame(height: 28)
            .background(fill, in: RoundedRectangle(cornerRadius: r, style: .continuous))
            .overlay {
                if missing {
                    RoundedRectangle(cornerRadius: r, style: .continuous)
                        .strokeBorder(Palette.danger, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                } else {
                    RoundedRectangle(cornerRadius: r, style: .continuous)
                        .strokeBorder(accent ? Palette.primary : Palette.border)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .onHover { hovering = $0 }
        .help("Change this")
        .popover(isPresented: $open, arrowEdge: .bottom) {
            popup { open = false }
                .padding(6)
                .frame(width: 300)
                .background(Palette.card)
        }
    }

    private var fill: Color {
        if missing { return Palette.dangerSurface }
        if hovering || open { return Palette.hover }
        return accent ? Palette.primary.opacity(0.16) : Palette.raised
    }
}

/// A heading inside a pill's popover: "PULL REQUEST".
struct MenuHeading: View {
    let text: String
    var first = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !first { Rectangle().fill(Palette.border).frame(height: 1).padding(.bottom, 4) }
            Text(text.uppercased())
                .font(.ui(size: 11, weight: .bold))
                .kerning(0.3)
                .foregroundStyle(Palette.muted)
                .padding(.horizontal, 10)
                .padding(.top, first ? 4 : 6)
                .padding(.bottom, 2)
        }
    }
}

/// A row of a pill's popover, ticked when it is the current choice.
struct MenuRow: View {
    let text: String
    var checked = false
    var more = false
    var danger = false
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack {
                Text(text)
                Spacer()
                if checked { Image(systemName: "checkmark").font(.ui(size: 11, weight: .semibold)) }
                if more { Text("▸").foregroundStyle(Palette.muted) }
            }
            .font(.ui(size: 13))
            .foregroundStyle(checked ? Palette.onPrimary : danger ? Palette.danger : Palette.text)
            .padding(.horizontal, 10)
            .frame(height: 28)
            .background(checked ? Palette.primary : hovering ? Palette.hover : .clear,
                        in: RoundedRectangle(cornerRadius: Theme.r(7), style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
    }
}

/// A labelled text field inside a popover.
struct MenuField: View {
    let label: String
    let prompt: String
    @Binding var text: String
    var multiline = false
    var hint = ""
    var onSubmit: () -> Void = {}

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(Theme.sectionTitle).foregroundStyle(Palette.muted)
            Group {
                if multiline {
                    TextField("", text: $text, prompt: Text(prompt).foregroundStyle(Palette.faint), axis: .vertical)
                        .lineLimit(2...5)
                } else {
                    TextField("", text: $text, prompt: Text(prompt).foregroundStyle(Palette.faint))
                }
            }
            .textFieldStyle(.plain)
            .font(.ui(size: 13))
            .foregroundStyle(Palette.text)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .surface(Palette.input.opacity(0.25), radius: 7, stroke: Palette.input)
            .onSubmit(onSubmit)
            if !hint.isEmpty {
                Text(hint).font(.ui(size: 11)).foregroundStyle(Palette.faint).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
    }
}

/// A rule as one sentence of pills: When [trigger] in [scope] → [action]
/// → … [+]. Every pill edits the rule in place.
struct RuleSentence: View {
    @Binding var rule: Workflow
    let catalog: WorkflowCatalog
    var disabled = false

    var body: some View {
        FlowLayout {
            word("When")
            RulePill(text: RuleText.trigger(rule.trigger, catalog) ?? "Choose a trigger", accent: true,
                     missing: rule.trigger.kind.isEmpty, disabled: disabled) { close in
                TriggerMenu(trigger: Binding(get: { rule.trigger }, set: { t in
                    let wasPlan = rule.trigger.kind == WorkflowTriggerKind.planReady
                    rule.trigger = t
                    // A Before or plan rule can't ask first: it holds the agent (or shows
                    // with the plan) as its takes come back.
                    if WorkflowTriggerKind.isGuarded(t.kind) { rule.askFirst = nil }
                    // A take's outcomes differ on a plan: start from the default.
                    if wasPlan != (t.kind == WorkflowTriggerKind.planReady) {
                        for i in rule.actions.indices where rule.actions[i].kind == WorkflowActionKind.preReview {
                            rule.actions[i].outcome = nil
                        }
                    }
                }), catalog: catalog, close: close)
            }
            word("in")
            RulePill(text: RuleText.scope(rule.scope), missing: !RuleText.scopeComplete(rule.scope), disabled: disabled) { close in
                ScopeMenu(scope: $rule.scope, catalog: catalog, close: close)
            }
            ForEach(rule.actions.indices, id: \.self) { i in
                let a = rule.actions[i]
                let take = a.kind == WorkflowActionKind.preReview
                arrow
                // On a plan the take and what happens to it read as one pill; the
                // choice sits under the sentence (PlanTakesChoice).
                let plan = rule.trigger.kind == WorkflowTriggerKind.planReady
                RulePill(text: take && !plan ? RuleText.takeFrom(a, catalog) : RuleText.action(a, catalog, trigger: rule.trigger.kind),
                         missing: !RuleText.complete(a), disabled: disabled) { close in
                    ActionMenu(action: action(i), catalog: catalog, trigger: rule.trigger.kind, close: close, remove: {
                        if i < rule.actions.count { rule.actions.remove(at: i) }
                        close()
                    })
                }
                if take && !plan {
                    // A take's outcome is its own pill: what happens to its findings.
                    RulePill(text: RuleText.takeOutcome(a, trigger: rule.trigger.kind), disabled: disabled) { close in
                        TakeOutcomeMenu(action: action(i), trigger: rule.trigger.kind, close: close)
                    }
                }
            }
            if !disabled {
                if !rule.actions.isEmpty { arrow }
                AddActionPill(catalog: catalog, trigger: rule.trigger.kind) { rule.actions.append($0) }
            }
        }
    }

    private func action(_ i: Int) -> Binding<WorkflowAction> {
        Binding(get: { i < rule.actions.count ? rule.actions[i] : WorkflowAction(kind: "") },
                set: { if i < rule.actions.count { rule.actions[i] = $0 } })
    }

    private func word(_ s: String) -> some View {
        Text(s).font(.ui(size: 13)).foregroundStyle(Palette.muted)
    }

    private var arrow: some View {
        Text("→").font(.ui(size: 13)).foregroundStyle(Palette.faint)
    }
}

struct TriggerMenu: View {
    @Binding var trigger: WorkflowTrigger
    let catalog: WorkflowCatalog
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            let groups = WorkflowCatalog.grouped(catalog.triggers)
            ForEach(Array(groups.enumerated()), id: \.offset) { n, g in
                MenuHeading(text: g.group, first: n == 0)
                ForEach(g.items) { it in
                    MenuRow(text: it.label + (it.value != nil ? "…" : ""), checked: trigger.kind == it.id) {
                        trigger.kind = it.id
                        if it.value == nil {
                            trigger.status = nil
                            close()
                        }
                    }
                }
            }
            if trigger.kind == WorkflowTriggerKind.ticketStatus {
                MenuField(label: "TO STATUS", prompt: "Any change, or a status like Done",
                          text: Binding(get: { trigger.status ?? "" }, set: { trigger.status = $0.isEmpty ? nil : $0 }),
                          hint: "Leave it empty to run on any change.", onSubmit: close)
            }
        }
    }
}

struct ScopeMenu: View {
    @Binding var scope: WorkflowScope
    let catalog: WorkflowCatalog
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            MenuHeading(text: "Where", first: true)
            ForEach(catalog.scopes) { it in
                MenuRow(text: it.label + (it.value != nil ? "…" : ""), checked: scope.kind == it.id) {
                    if scope.kind != it.id { scope.value = nil }
                    scope.kind = it.id
                    if it.value == nil { close() }
                }
            }
            switch scope.kind {
            case WorkflowScopeKind.repo:
                choices("Repos", catalog.repos, empty: "No repos yet. Lasagna learns each repo the first time a work edits in it.")
            case WorkflowScopeKind.machine:
                choices("Machines", catalog.machines, empty: "No machines.")
            case WorkflowScopeKind.ticketPrefix:
                MenuField(label: "TICKET PREFIX", prompt: "BIL-",
                          text: Binding(get: { scope.value ?? "" }, set: { scope.value = $0.uppercased() }), onSubmit: close)
            default:
                EmptyView()
            }
        }
    }

    @ViewBuilder private func choices(_ title: String, _ list: [String], empty: String) -> some View {
        MenuHeading(text: title)
        if list.isEmpty {
            Text(empty).font(.ui(size: 12)).foregroundStyle(Palette.muted).padding(.horizontal, 10).padding(.vertical, 4)
        }
        ForEach(list, id: \.self) { v in
            MenuRow(text: v, checked: scope.value == v) {
                scope.value = v
                close()
            }
        }
    }
}

/// A plan rule's choice of what its takes do: show them with the plan, or
/// have the agent revise the plan with them first.
struct PlanTakesChoice: View {
    @Binding var rule: Workflow

    private var takes: [Int] { rule.actions.indices.filter { rule.actions[$0].kind == WorkflowActionKind.preReview } }
    private var outcome: String { takes.first.flatMap { rule.actions[$0].outcome } ?? PlanOutcome.show }

    var body: some View {
        if rule.trigger.kind == WorkflowTriggerKind.planReady && !takes.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("With the takes").font(.ui(size: 12, weight: .semibold)).foregroundStyle(Palette.muted)
                HStack(spacing: 8) {
                    choice("Show them with the plan", PlanOutcome.show)
                    choice("Revise the plan first", PlanOutcome.revise)
                }
                Text(outcome == PlanOutcome.revise
                     ? "The agent revises the plan with their concerns first, one round. Then you see it, with what they raised."
                     : "You see the plan with their concerns under it, and decide.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.top, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .top) { Rectangle().fill(Palette.border).frame(height: 1) }
        }
    }

    private func choice(_ label: String, _ id: String) -> some View {
        let on = outcome == id
        return Button {
            for i in takes { rule.actions[i].outcome = id }
        } label: {
            Text(label)
                .font(.ui(size: 13))
                .foregroundStyle(on ? Palette.text : Palette.muted)
                .padding(.horizontal, 12)
                .frame(height: 30)
                .background(on ? Palette.primary.opacity(0.16) : .clear, in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous).strokeBorder(on ? Palette.primary : Palette.border))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A take's outcome menu: fix the findings or report them, worded for the
/// rule's trigger ("fix, then open" in a Before-PR rule).
struct TakeOutcomeMenu: View {
    @Binding var action: WorkflowAction
    let trigger: String
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            MenuHeading(text: "Then", first: true)
            ForEach(RuleText.takeOutcomes(trigger: trigger)) { o in
                MenuRow(text: o.label, checked: (action.outcome ?? RuleText.defaultTakeOutcome(trigger: trigger)) == o.id) {
                    action.outcome = o.id
                    close()
                }
            }
        }
    }
}

/// An action's menu: what to do, grouped, and the value it needs.
struct ActionMenu: View {
    @Binding var action: WorkflowAction
    let catalog: WorkflowCatalog
    var trigger = ""
    let close: () -> Void
    var remove: (() -> Void)?
    var addLabel: String?
    var add: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            let groups = WorkflowCatalog.grouped(catalog.actions)
            ForEach(Array(groups.enumerated()), id: \.offset) { n, g in
                MenuHeading(text: g.group, first: n == 0)
                ForEach(g.items) { it in
                    MenuRow(text: it.label + (it.value != nil ? "…" : ""), checked: action.kind == it.id) {
                        if action.kind != it.id {
                            action = WorkflowAction(kind: it.id)
                            if it.id == WorkflowActionKind.reviewHelper { action.outcome = ReviewOutcome.fix }
                            if it.id == WorkflowActionKind.preReview { action.outcome = RuleText.defaultTakeOutcome(trigger: trigger) }
                        }
                        if it.value == nil { (add ?? close)() }
                    }
                }
            }
            ActionValue(action: $action, catalog: catalog, trigger: trigger, done: add ?? close)
            if let add, let addLabel, catalog.action(action.kind)?.value != nil {
                Button(addLabel) { add() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(!RuleText.complete(action))
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
            }
            if let remove {
                Rectangle().fill(Palette.border).frame(height: 1).padding(.vertical, 4)
                MenuRow(text: "Remove this step", danger: true, action: remove)
            }
        }
    }
}

/// The value an action needs, inline in its menu.
struct ActionValue: View {
    @Binding var action: WorkflowAction
    let catalog: WorkflowCatalog
    var trigger = ""
    let done: () -> Void

    var body: some View {
        switch action.kind {
        case WorkflowActionKind.tellAgent:
            MenuField(label: "MESSAGE", prompt: "Read the failing checks and fix them", text: text(\.text), multiline: true,
                      hint: "Waits until the agent is free. Can use " + RuleText.placeholders)
        case WorkflowActionKind.notify:
            MenuField(label: "NOTIFICATION", prompt: "{pr} was merged", text: text(\.text), multiline: true,
                      hint: "Can use " + RuleText.placeholders)
        case WorkflowActionKind.requestReviewer:
            MenuField(label: "REVIEWER", prompt: "a GitHub user, or org/team", text: text(\.reviewer), onSubmit: done)
        case WorkflowActionKind.moveTicket:
            MenuField(label: "STATUS", prompt: "Done", text: text(\.status), onSubmit: done)
        case WorkflowActionKind.reviewHelper:
            MenuHeading(text: "Then")
            Picker("Then", selection: Binding(get: { action.outcome ?? ReviewOutcome.fix }, set: { action.outcome = $0 })) {
                ForEach(catalog.reviewOutcomes) { o in Text(o.label).tag(o.id) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .font(.ui(size: 12))
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            MenuHeading(text: "Helpers")
            if catalog.helpers.isEmpty {
                Text("No helpers are set up. Settings › Agents › Helper Models shows how.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 10).padding(.vertical, 4)
            }
            ForEach(catalog.helpers, id: \.self) { h in
                MenuRow(text: h, checked: action.helper == h) {
                    action.helper = h
                    done()
                }
            }
        case WorkflowActionKind.preReview:
            MenuHeading(text: "Then")
            Picker("Then", selection: Binding(get: { action.outcome ?? RuleText.defaultTakeOutcome(trigger: trigger) },
                                              set: { action.outcome = $0 })) {
                ForEach(RuleText.takeOutcomes(trigger: trigger)) { o in Text(o.label).tag(o.id) }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .font(.ui(size: 12))
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            MenuHeading(text: "Review profiles")
            if (catalog.teammates ?? []).isEmpty {
                Text("No review profiles yet. Add one on the Review profiles page.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .padding(.horizontal, 10).padding(.vertical, 4)
            } else {
                Text("One take from each, side by side.")
                    .font(.ui(size: 11)).foregroundStyle(Palette.faint)
                    .padding(.horizontal, 10).padding(.bottom, 2)
            }
            // Several can be picked, so a pick keeps the menu open.
            ForEach(catalog.teammates ?? [], id: \.self) { t in
                MenuRow(text: catalog.fullName(t), checked: action.takers.contains(t)) {
                    var picked = action.takers
                    if let n = picked.firstIndex(of: t) { picked.remove(at: n) } else { picked.append(t) }
                    action.takers = picked
                }
            }
        case WorkflowActionKind.buildBox:
            MenuHeading(text: "Build boxes")
            ForEach(catalog.boxes, id: \.self) { b in
                MenuRow(text: b, checked: action.box == b) {
                    action.box = b
                    done()
                }
            }
        default:
            EmptyView()
        }
    }

    private func text(_ key: WritableKeyPath<WorkflowAction, String?>) -> Binding<String> {
        Binding(get: { action[keyPath: key] ?? "" }, set: { action[keyPath: key] = $0 })
    }
}

/// "+ Add step" at the end of a rule: choose an action, give it what it
/// needs, and it joins the sentence.
struct AddActionPill: View {
    let catalog: WorkflowCatalog
    var trigger = ""
    let add: (WorkflowAction) -> Void
    @State private var open = false
    @State private var hovering = false
    @State private var draft = WorkflowAction(kind: "")

    var body: some View {
        Button {
            draft = WorkflowAction(kind: "")
            open = true
        } label: {
            Label("Add step", systemImage: "plus")
                .font(.ui(size: 13, weight: .medium))
                .foregroundStyle(Palette.text2)
                .padding(.horizontal, 10)
                .frame(height: 28)
                .background(hovering || open ? Palette.hover : .clear,
                            in: RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: Theme.r(8), style: .continuous)
                    .strokeBorder(Palette.border, style: StrokeStyle(lineWidth: 1, dash: [3, 3])))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help("Add a step")
        .popover(isPresented: $open, arrowEdge: .bottom) {
            ActionMenu(action: $draft, catalog: catalog, trigger: trigger, close: { open = false }, addLabel: "Add", add: {
                if !draft.kind.isEmpty && RuleText.complete(draft) { add(draft) }
                open = false
            })
            .padding(6)
            .frame(width: 300)
            .background(Palette.card)
        }
    }
}
