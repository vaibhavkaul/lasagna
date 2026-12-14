package api

// Workflows are the user's own rules: "when X happens to a work, do Y".
// They are kept in ~/.lasagna/workflows.yaml on the main machine, and each
// firing is kept in the store.

// Triggers: each is a change seen between two polls of a work's PRs and
// tickets.
const (
	TriggerPROpened         = "pr_opened"
	TriggerReadyForReview   = "pr_ready"
	TriggerReviewComments   = "review_comments"
	TriggerChangesRequested = "changes_requested"
	TriggerApproved         = "approved"
	TriggerMerged           = "merged"
	TriggerClosed           = "closed"
	TriggerChecksFailed     = "checks_failed"
	TriggerChecksPassed     = "checks_passed"
	TriggerTicketStatus     = "ticket_status"
	TriggerTicketLinked     = "ticket_linked"
	// Before triggers aren't seen in a poll: the guard sees the agent go
	// to open a PR (gh pr create, or Lasagna's pr_create tool) or commit,
	// and holds the call while the rule runs.
	TriggerBeforePR     = "before_pr"
	TriggerBeforeCommit = "before_commit"
	// TriggerPlanReady isn't seen in a poll either: the guard sees the
	// agent call ExitPlanMode with its plan.
	TriggerPlanReady = "plan_ready"
)

// IsPlan reports whether a trigger is "A plan is ready".
func IsPlan(trigger string) bool { return trigger == TriggerPlanReady }

// Guarded reports whether a trigger is one the guard sees (a Before
// trigger or a plan's), which runs only where the agent and the
// teammates are.
func Guarded(trigger string) bool { return IsBefore(trigger) || IsPlan(trigger) }

// IsBefore reports whether a trigger is one of the Before ones.
func IsBefore(trigger string) bool {
	return trigger == TriggerBeforePR || trigger == TriggerBeforeCommit
}

// Scopes: which works a rule watches.
const (
	ScopeAny          = "any"
	ScopeRepo         = "repo"
	ScopeTicketPrefix = "ticket_prefix"
	ScopeMachine      = "machine"
)

// Actions a rule runs, in order.
const (
	ActionTellAgent       = "tell_agent"
	ActionReviewHelper    = "review_helper"
	ActionRequestReviewer = "request_reviewer"
	ActionNotify          = "notify"
	ActionMoveTicket      = "move_ticket"
	ActionPin             = "pin"
	ActionUnpin           = "unpin"
	ActionComplete        = "complete"
	ActionBuildBox        = "build_box"
)

// ThisMac is the build box value that runs a work's commands on its own
// machine again.
const ThisMac = "This Mac"

// Workflow is one rule.
type Workflow struct {
	ID   string `json:"id" yaml:"id"`
	Name string `json:"name" yaml:"name"`
	On   bool   `json:"on" yaml:"on"`
	// Sentence is what the user typed, when the rule was made free-form.
	Sentence string           `json:"sentence,omitempty" yaml:"sentence,omitempty"`
	Trigger  WorkflowTrigger  `json:"trigger" yaml:"trigger"`
	Scope    WorkflowScope    `json:"scope" yaml:"scope"`
	Actions  []WorkflowAction `json:"actions" yaml:"actions"`
	// AskFirst puts a "wants to run" card on the work instead of running.
	AskFirst bool `json:"ask_first,omitempty" yaml:"ask_first,omitempty"`
	// OncePerPR fires the rule at most once per (rule, PR, trigger).
	OncePerPR bool  `json:"once_per_pr" yaml:"once_per_pr"`
	Created   int64 `json:"created,omitempty" yaml:"created,omitempty"`
	// LastRun is the rule's latest firing, set by GET /workflows.
	LastRun *WorkflowRun `json:"last_run,omitempty" yaml:"-"`
}

// WorkflowTrigger is what a rule waits for. Status, for ticket_status, is
// the status to wait for; empty means any change.
type WorkflowTrigger struct {
	Kind   string `json:"kind" yaml:"kind"`
	Status string `json:"status,omitempty" yaml:"status,omitempty"`
}

// WorkflowScope is which works a rule watches: any, those touching a repo,
// those with a ticket starting with a prefix ("BIL-"), or those on a
// machine (by name).
type WorkflowScope struct {
	Kind  string `json:"kind" yaml:"kind"`
	Value string `json:"value,omitempty" yaml:"value,omitempty"`
}

// WorkflowAction is one thing a rule does. Text is the message of
// tell_agent and notify; Helper, Reviewer, Status and Box are the values of
// review_helper, request_reviewer, move_ticket and build_box.
type WorkflowAction struct {
	Kind     string `json:"kind" yaml:"kind"`
	Text     string `json:"text,omitempty" yaml:"text,omitempty"`
	Helper   string `json:"helper,omitempty" yaml:"helper,omitempty"`
	Reviewer string `json:"reviewer,omitempty" yaml:"reviewer,omitempty"`
	Status   string `json:"status,omitempty" yaml:"status,omitempty"`
	Box      string `json:"box,omitempty" yaml:"box,omitempty"`
	// Teammates are the GitHub logins prereview reviews as, one take
	// each, run side by side. Teammate is the first of them, kept for
	// rules and clients from before a take could name several.
	Teammates []string `json:"teammates,omitempty" yaml:"teammates,omitempty"`
	Teammate  string   `json:"teammate,omitempty" yaml:"teammate,omitempty"`
	// Outcome is what review_helper (and prereview: fix or report) does with the findings: fix (the
	// default, also when empty), report or comment.
	Outcome string `json:"outcome,omitempty" yaml:"outcome,omitempty"`
}

// What a review by another agent ends with.
const (
	OutcomeFix     = "fix"     // apply the fixes and reply on the PR
	OutcomeReport  = "report"  // post the findings in the chat, change nothing
	OutcomeComment = "comment" // post the findings as a PR comment, change no code
	// A plan rule's take: show the takes with the plan (the default), or
	// send them to the agent to revise the plan first, one round.
	OutcomeShow   = "show"
	OutcomeRevise = "revise"
)

// States of a firing.
const (
	RunPending = "pending" // ask-first: waits for Run now or Skip
	RunRunning = "running"
	RunDone    = "done"
	RunFailed  = "failed"
	RunSkipped = "skipped"
)

// WorkflowRun is one firing of a rule on a work: why it fired, and what it
// did or (while it waits for the user) will do.
type WorkflowRun struct {
	ID       string `json:"id"`
	Rule     string `json:"rule"`
	RuleName string `json:"rule_name"`
	Work     string `json:"work"`
	// WorkSummary names the work, for "last ran … on …".
	WorkSummary string `json:"work_summary,omitempty"`
	Trigger     string `json:"trigger"`
	// Why is "a PR was opened (#815)".
	Why string `json:"why"`
	// PR is the pull request it fired for, if any, and Ref "api #815".
	PR    string `json:"pr,omitempty"`
	Ref   string `json:"ref,omitempty"`
	State string `json:"state"`
	// Plan is what it will do (each action, filled in); Did what it did.
	Plan    []string `json:"plan,omitempty"`
	Did     []string `json:"did,omitempty"`
	Error   string   `json:"error,omitempty"`
	Created int64    `json:"created"`
	Updated int64    `json:"updated,omitempty"`
	// Before is the round of a Before rule: the takes it held the PR or
	// commit for, and how that went.
	Before *BeforeRound `json:"before,omitempty"`
	// Planning is the round of a plan rule (or of takes got from the plan
	// card): the plan, each teammate's concerns, and what became of them.
	Planning *PlanRound `json:"planning,omitempty"`
	// Delivery is how the latest message it sent the agent went.
	Delivery *DeliveryStatus `json:"delivery,omitempty"`
}

// PlanRound is one round of teammates' takes on a plan the agent
// presented with ExitPlanMode. Mode show attaches the takes to the plan's
// approval card; revise sends them to the agent first, one round, and the
// revised plan comes to the card.
type PlanRound struct {
	Mode  string `json:"mode"`
	Phase string `json:"phase"`
	// Plan is the plan reviewed (Markdown): the ExitPlanMode input.
	Plan  string     `json:"plan"`
	Takes []PlanTake `json:"takes"`
	// Revised is the plan the agent presented after the takes went back.
	Revised string `json:"revised,omitempty"`
	// Note says why the takes aren't all there ("they ran past 3m0s").
	Note string `json:"note,omitempty"`
	// Held says Lasagna holds the plan until the user presses Start:
	// nothing has started. The agent waits in plan mode.
	Held bool `json:"held,omitempty"`
	// Version counts the plans presented in the round: 2 and up are
	// revisions (the latest is Revised).
	Version int `json:"version,omitempty"`
	// Start is how Start answers Claude Code's plan dialog: StartManual
	// (edits asked for) or StartAuto.
	Start string `json:"start,omitempty"`
}

// How Start approves a plan.
const (
	StartManual = "manual"
	StartAuto   = "auto"
)

// PlanTake is one teammate's take on a plan: their concerns, each with
// the profile line it comes from. Sent are the concerns' ids that went to
// the agent (sent back, or to address while it implements).
type PlanTake struct {
	Login    string             `json:"login"`
	Name     string             `json:"name,omitempty"`
	Avatar   bool               `json:"avatar,omitempty"`
	State    string             `json:"state"` // running, done or failed (PreReview states)
	Concerns []PreReviewFinding `json:"concerns"`
	Sent     []string           `json:"sent,omitempty"`
	Error    string             `json:"error,omitempty"`
}

// Phases of a plan round.
const (
	PlanTaking   = "taking"    // the takes run; a revise round holds the plan
	PlanReady    = "ready"     // the takes are with the plan, for the user
	PlanSent     = "sent"      // the concerns went to the agent to revise; the next plan is the revision
	PlanRevised  = "revised"   // the revised plan waits for the user
	PlanTimedOut = "timed_out" // the takes failed or ran too long: the plan shows as it is
	PlanApproved = "approved"  // the plan was approved
	PlanEnded    = "ended"     // a newer plan came, or Lasagna restarted, before it was answered here
	PlanStarting = "starting"  // Start was pressed: the agent presents the plan again and Lasagna approves it
	PlanAfter    = "after"     // the takes came back after the plan was approved: their concerns can go to the agent as a message
)

// PlanAction is POST /works/{id}/plan: what the plan card's buttons do.
//
// A plan Lasagna holds: start lets the agent present it again and
// approves Claude Code's dialog the "manually approve edits" way
// (start_auto: in auto mode); feedback types Text and the checked
// concerns into the agent, which revises the plan and presents it again.
//
// Claude Code's plan dialog on screen: address approves the plan and
// tells the agent the checked concerns; send_back keeps planning with them
// as feedback; approve approves it as it is.
//
// Takes back after the plan was approved (phase after): send types the
// checked concerns to the agent as a message; dismiss drops them.
//
// Concerns are "login/finding id". Seen is the plan dialog's, as GET
// /works/{id}/prompt gave it.
type PlanAction struct {
	Seen     string   `json:"seen"`
	Action   string   `json:"action"`
	Run      string   `json:"run,omitempty"`
	Concerns []string `json:"concerns,omitempty"`
	Text     string   `json:"text,omitempty"`
}

// The plan card's actions.
const (
	PlanApprove   = "approve"
	PlanAddress   = "address"
	PlanSendBack  = "send_back"
	PlanStart     = "start"
	PlanStartAuto = "start_auto"
	PlanFeedback  = "feedback"
	PlanSend      = "send"
	PlanDismiss   = "dismiss"
)

// PlanTakeRequest is POST /works/{id}/plan/takes: "Get another take" from
// one teammate on the plan the agent shows.
type PlanTakeRequest struct {
	Login string `json:"login"`
}

// BeforeRound is one round of a Before rule on a work: the agent went to
// open a PR (or commit), Lasagna held it, got each named teammate's take
// on the diff, and sent the agent what they'd flag. The agent's next try
// goes through.
type BeforeRound struct {
	// Kind is pr or commit; Repo the repo the PR was for, when known.
	Kind  string       `json:"kind"`
	Repo  string       `json:"repo,omitempty"`
	Phase string       `json:"phase"`
	Takes []BeforeTake `json:"takes"`
}

// Kinds of Before round.
const (
	BeforePR     = "pr"
	BeforeCommit = "commit"
)

// Phases of a Before round.
const (
	BeforeHolding  = "holding"   // the takes are running; the PR or commit waits
	BeforeSent     = "sent"      // findings went to the agent; its next try goes through
	BeforeClear    = "clear"     // no concerns; its next try goes through
	BeforeTimedOut = "timed_out" // the takes failed or ran too long; let through
	BeforeFixed    = "fixed"     // the PR opened (or the commit was made) after the findings
	BeforeDone     = "done"      // the PR opened (or the commit was made) with nothing to fix
)

// BeforeTake is one teammate's take in a round. PreReview is the take's
// own id, whose card holds the findings.
type BeforeTake struct {
	Login     string `json:"login"`
	Name      string `json:"name,omitempty"`
	State     string `json:"state"` // running, done or failed (PreReview states)
	Findings  int    `json:"findings"`
	PreReview string `json:"prereview,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ChatWorkflow is a chat item synthesized from a firing.
const ChatWorkflow = "workflow"

// WorkflowList is GET /workflows.
type WorkflowList struct {
	Workflows []Workflow `json:"workflows"`
	On        int        `json:"on"`
}

// WorkflowCatalog is GET /workflows/catalog: every trigger, scope and
// action there is, and the values this machine has for them.
type WorkflowCatalog struct {
	Triggers []CatalogItem `json:"triggers"`
	Scopes   []CatalogItem `json:"scopes"`
	Actions  []CatalogItem `json:"actions"`
	Helpers  []string      `json:"helpers"`
	Repos    []string      `json:"repos"`
	Machines []string      `json:"machines"`
	Boxes    []string      `json:"boxes"`
	// Outcomes are what a review by another agent can end with, and
	// PlanOutcomes what a plan rule does with its takes.
	Outcomes     []CatalogItem `json:"outcomes"`
	PlanOutcomes []CatalogItem `json:"plan_outcomes,omitempty"`
	// Teammates are the logins prereview can review as, and
	// TeammateNames their names by login ("dortiz": "Dana Ortiz").
	Teammates     []string          `json:"teammates"`
	TeammateNames map[string]string `json:"teammate_names,omitempty"`
}

// CatalogItem is one trigger, scope or action: its id, how the UI names it,
// its menu group, and the kind of value it takes (text, status, helper,
// reviewer, box, repo, prefix, machine), if any.
type CatalogItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
	Value string `json:"value,omitempty"`
}

// ParseWorkflow is POST /workflows/parse.
type ParseWorkflow struct {
	Sentence string `json:"sentence"`
}

// WorkflowDraft is a rule made from a sentence: the rule, how each part of
// the sentence mapped, and what keeps it from being saved (Problems). OK
// is set when it can be saved as it is.
type WorkflowDraft struct {
	Workflow Workflow       `json:"workflow"`
	Parts    []WorkflowPart `json:"parts"`
	Problems []string       `json:"problems,omitempty"`
	// Notes are what to know about a rule that can be saved, like where
	// a Before rule runs.
	Notes []string `json:"notes,omitempty"`
	OK    bool     `json:"ok"`
}

// WorkflowPart is one part of the sentence: whether Lasagna can do it, as
// what, and when it can't, why and the closest things it can.
type WorkflowPart struct {
	Text    string   `json:"text"`
	Role    string   `json:"role"` // trigger, scope, action
	Mapped  bool     `json:"mapped"`
	As      string   `json:"as,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	Closest []string `json:"closest,omitempty"`
}

// WorkflowProblems is the 400 answer to a rule that can't be saved.
type WorkflowProblems struct {
	Problems []string `json:"problems"`
	Notes    []string `json:"notes,omitempty"`
}

// SetWorkflowOn is PATCH /workflows/{id}.
type SetWorkflowOn struct {
	On bool `json:"on"`
}

// Notice is a "notify" event: something a rule wants the user to see.
type Notice struct {
	Work  string `json:"work,omitempty"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

// Snapshot is a copy of the run that shares nothing a later change to the
// run writes: its lists and its Before round. Take one under the lock that
// guards the run before handing it to another goroutine.
func (r WorkflowRun) Snapshot() WorkflowRun {
	r.Plan = append([]string(nil), r.Plan...)
	r.Did = append([]string(nil), r.Did...)
	if r.Before != nil {
		b := *r.Before
		b.Takes = append([]BeforeTake(nil), b.Takes...)
		r.Before = &b
	}
	return r
}
