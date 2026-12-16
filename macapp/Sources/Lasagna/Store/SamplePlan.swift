import Foundation

/// A made-up plan with teammates' takes, for previews and the snapshot
/// tests.
extension SampleData {
    static let planText = """
    1. Store failed deliveries in a new `webhook_retries` table.
    2. A worker retries every 5 minutes until the delivery succeeds.
    3. Mark the invoice as delivered on success.
    4. Add a test for a successful retry.
    """

    static let planPrompt = Prompt(kind: PromptKind.plan, tool: "ExitPlanMode", input: planText, prompt: "Would you like to proceed?",
                                   options: [PromptOption(key: "1", label: "Yes, and use auto mode"),
                                             PromptOption(key: "2", label: "Yes, manually approve edits")],
                                   other: "3", seen: "plan-1")

    static func concern(_ id: String, _ say: String, _ from: String) -> PreReviewFinding {
        PreReviewFinding(id: id, file: nil, line: nil, say: say, from: id, fromText: from)
    }

    static let planRun = WorkflowRun(
        id: "wr-41", rule: "wf-plan", ruleName: "Plan review", work: "w-324c", trigger: WorkflowTriggerKind.planReady,
        why: "the agent presented a plan", state: RunState.done, created: Int64(now - 60),
        planning: PlanRound(mode: PlanOutcome.show, phase: PlanPhase.ready, plan: planText, takes: [
            PlanTake(login: "dortiz", name: "Dana Ortiz", avatar: true, state: "done", concerns: [
                concern("f1", "Retrying forever has no cap. Dana usually asks for a stop after 5 tries with backoff, then a flagged invoice.", "retries need a cap"),
                concern("f2", "Step 4 only tests success. Dana's reviews usually ask for a test of giving up.", "failure-path tests"),
            ]),
            PlanTake(login: "pshah", name: "Priya Shah", avatar: true, state: "done", concerns: [
                concern("f1", "Priya usually asks to reuse the existing job queue instead of a new worker.", "reuse existing infrastructure"),
            ]),
            PlanTake(login: "mlee", name: "Marcus Lee", state: "done", concerns: []),
        ]))

    /// The plan Lasagna holds for Start, its second version: Dana's first
    /// concern went back as feedback, and Priya's take on the revision is
    /// back.
    static let heldPlanRun: WorkflowRun = {
        var r = planRun
        r.id = "wr-42"
        r.planning?.held = true
        r.planning?.version = 2
        r.planning?.phase = PlanPhase.revised
        r.planning?.revised = """
        1. Queue failed deliveries on the existing job queue.
        2. Retry with backoff, up to 5 tries, then flag the invoice.
        3. Mark the invoice as delivered on success.
        4. Test a successful retry and giving up after 5 tries.
        """
        r.planning?.takes[0].sent = ["f1", "f2"]
        r.planning?.takes[1].concerns = [concern("f2", "Priya's reviews often flag silent failures: flagged invoices need an alert, or nobody sees them.", "alerts on silent failures")]
        return r
    }()

    /// Takes that came back after the plan was approved.
    static let afterPlanRun: WorkflowRun = {
        var r = planRun
        r.id = "wr-43"
        r.ruleName = ""
        r.planning?.phase = PlanPhase.after
        r.planning?.takes = [PlanTake(login: "dortiz", name: "Dana Ortiz", avatar: true, state: "done", concerns: [
            concern("f1", "Retrying forever has no cap. Dana usually asks for a stop after 5 tries with backoff, then a flagged invoice.", "retries need a cap"),
            concern("f2", "Step 4 only tests success. Dana's reviews usually ask for a test of giving up.", "failure-path tests"),
        ])]
        return r
    }()

    /// The work the plan is for.
    static var planWork: Work {
        var w = works[1]
        w.summary = "Retry failed invoice webhooks"
        return w
    }

    /// The sample store with billing-service's plan waiting for approval,
    /// and Dana's, Priya's and Marcus's takes on it.
    @MainActor static func planStore() -> AppStore {
        let s = withTeammates(store(selected: "w-324c", prompt: planPrompt))
        if let i = s.state.works.firstIndex(where: { $0.id == "w-324c" }) {
            s.state.works[i].summary = "Retry failed invoice webhooks"
            s.state.works[i].status = Status.needsInput
            s.state.works[i].statusDetail = Status.planReady
        }
        var item = ChatItem(id: "wf-wr-41", kind: ChatKind.workflow)
        item.at = ISO8601DateFormatter().string(from: planRun.date)
        item.workflow = planRun
        s.state.chats["w-324c"]?.merge([item])
        return s
    }

    /// The sample store with billing-service's plan held for Start: no
    /// dialog on screen.
    @MainActor static func heldPlanStore() -> AppStore {
        let s = withTeammates(store(selected: "w-324c"))
        if let i = s.state.works.firstIndex(where: { $0.id == "w-324c" }) {
            s.state.works[i].summary = "Retry failed invoice webhooks"
            s.state.works[i].status = Status.needsInput
            s.state.works[i].statusDetail = Status.planReady
        }
        var item = ChatItem(id: "wf-wr-42", kind: ChatKind.workflow)
        item.at = ISO8601DateFormatter().string(from: heldPlanRun.date)
        item.workflow = heldPlanRun
        s.state.chats["w-324c"]?.merge([item])
        return s
    }
}

extension SampleData {
    /// "when a plan is ready in billing-service get Dana and Priya's take
    /// and show it with the plan", as the free-form box makes it.
    static let draftPlan: NewRuleDraft = {
        var w = Workflow()
        w.name = "Plan review"
        w.trigger = WorkflowTrigger(kind: WorkflowTriggerKind.planReady)
        w.scope = WorkflowScope(kind: WorkflowScopeKind.repo, value: "billing-service")
        var take = WorkflowAction(kind: WorkflowActionKind.preReview, outcome: PlanOutcome.show)
        take.takers = ["dortiz", "pshah"]
        w.actions = [take]
        w.sentence = "when a plan is ready in billing-service get Dana and Priya's take and show it with the plan"
        return NewRuleDraft(workflow: w, parts: [
            WorkflowPart(text: "when a plan is ready", role: "trigger", mapped: true, as: "A plan is ready"),
            WorkflowPart(text: "in billing-service", role: "scope", mapped: true, as: "a repo billing-service"),
            WorkflowPart(text: "get Dana and Priya's take and show it with the plan", role: "action", mapped: true, as: "Get a review profile's take"),
        ], notes: ["Plan rules run for works on this Mac, when the agent presents a plan in plan mode (turn on Plan mode when you start a work)."])
    }()
}
