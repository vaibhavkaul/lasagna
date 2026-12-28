package api

// A task's stage is where it is on the workshop board, kept by the daemon
// apart from what its agent is doing this second. Agents move their own
// task along; you move it too (Send back, Done).
const (
	TaskPlanning = "planning"
	TaskQueued   = "queued"
	TaskBuilding = "building"
	TaskVerified = "verified"
	TaskTesting  = "testing" // Ready for testing: your step
	TaskDone     = "done"
)

// TaskStageOrder is every stage, in board order.
var TaskStageOrder = []string{TaskPlanning, TaskQueued, TaskBuilding, TaskVerified, TaskTesting, TaskDone}

// Needs you is not a stage. A task at any stage can stop for you; it keeps
// the stage it stopped at and goes back to it once you unblock it. Kinds,
// in the order the board groups them:
const (
	NeedsSetup   = "setup"   // can't be checked until a setup exists (a phone, test data, a login)
	NeedsPlan    = "plan"    // you chose to review this task's plan
	NeedsBlocked = "blocked" // missing access, or a step that can't be undone
)

// NeedsKinds is every kind of Needs you, in board order.
var NeedsKinds = []string{NeedsSetup, NeedsPlan, NeedsBlocked}

// TaskStage is one task's place on the board.
type TaskStage struct {
	Stage string `json:"stage"`
	// Since is when the task entered its stage (unix seconds).
	Since int64 `json:"since"`
	// Needs is the kind of Needs you the task is waiting in, or "".
	Needs string `json:"needs,omitempty"`
	// Reason says what it needs, in a sentence, while Needs is set.
	Reason string `json:"reason,omitempty"`
	// NeedsSince is when it started waiting on you (unix seconds), or 0.
	NeedsSince int64 `json:"needs_since,omitempty"`
	// Decisions are the choices its agent made instead of asking, each
	// one something you can change from the task's detail.
	Decisions []TaskDecision `json:"decisions,omitempty"`
	// Test says how to try it: where it runs, what to press, what to see.
	Test string `json:"test,omitempty"`
}

// TaskDecision is one choice an agent made and why, with the option it
// passed over, so you can pick the other one.
type TaskDecision struct {
	Decision string `json:"decision"`
	Why      string `json:"why,omitempty"`
}

// SetHandoff is PUT /works/{id}/handoff: what the agent decided and how
// to test it. Each call replaces both.
type SetHandoff struct {
	Decisions []TaskDecision `json:"decisions,omitempty"`
	Test      string         `json:"test,omitempty"`
}

// MaxDecisions caps a hand-off's decisions; past it, the agent writes
// down only the ones worth changing.
const MaxDecisions = 12

// TaskStages is GET /stages, and a "stages" event: every task that has a
// stage, keyed by work id. A work with none hasn't joined the board.
type TaskStages struct {
	Stages map[string]TaskStage `json:"stages"`
}

// SetStage is PUT /works/{id}/stage. Moving a task clears its Needs you.
type SetStage struct {
	Stage string `json:"stage"`
}

// SetNeeds is PUT /works/{id}/needs: a kind and a reason, or an empty
// kind to unblock the task.
type SetNeeds struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitempty"`
}
