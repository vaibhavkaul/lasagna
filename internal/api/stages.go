package api

// A task's stage is where it is on the workshop board, kept by the daemon
// apart from what its agent is doing this second. Agents move their own
// task along; you move it too (Send back, Done).
const (
	TaskPlanning = "planning"
	TaskQueued   = "queued"
	TaskBuilding = "building"
	TaskVerified = "verified" // Verifying: the agent checks its own work
	TaskTesting  = "testing"  // Ready for testing: your step
	TaskDone     = "done"
)

// TaskStageOrder is every stage, in board order.
var TaskStageOrder = []string{TaskPlanning, TaskQueued, TaskBuilding, TaskVerified, TaskTesting, TaskDone}

// Needs you is not a stage. A task at any stage can stop for you; it keeps
// the stage it stopped at and goes back to it once you unblock it. Kinds,
// in the order the board groups them:
const (
	NeedsSetup   = "setup"   // built, but can't be checked until a setup exists (a phone, test data, a login, a secret)
	NeedsPlan    = "plan"    // you chose to review this task's plan
	NeedsBlocked = "blocked" // the work itself can't go on
	NeedsLive    = "live"    // built, but something has to exist or be agreed before it goes live
)

// NeedsKinds is every kind of Needs you, in board order.
var NeedsKinds = []string{NeedsSetup, NeedsPlan, NeedsBlocked, NeedsLive}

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
	// SetupRepo and SetupCheck name the setup a Needs you: setup waits on.
	SetupRepo  string `json:"setup_repo,omitempty"`
	SetupCheck string `json:"setup_check,omitempty"`
	// Then is what happens once a Needs you is answered, and Options are
	// answers the user can pick.
	Then    string   `json:"then,omitempty"`
	Options []string `json:"options,omitempty"`
	// Idle is why its agent is quiet while the task isn't finished, and
	// Stopped that it's something wrong which nobody is on. Each machine
	// works these out; they aren't kept.
	Idle    string `json:"idle,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
}

// TaskDecision is one choice an agent made and why, with the option it
// passed over, so you can pick the other one.
type TaskDecision struct {
	Decision string `json:"decision"`
	Why      string `json:"why,omitempty"`
	// Over is what was passed over.
	Over string `json:"over,omitempty"`
	// Phase is the key of the phase a project's lead decided it for.
	Phase string `json:"phase,omitempty"`
}

// MaxOptions caps the answers a Needs you offers.
const MaxOptions = 3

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
	// Repo and Check, for kind setup, name the setup it waits on.
	Repo  string `json:"repo,omitempty"`
	Check string `json:"check,omitempty"`
	// Then is what happens once it's answered, and Options are short
	// answers to pick from.
	Then    string   `json:"then,omitempty"`
	Options []string `json:"options,omitempty"`
	// ByUser marks the user unblocking it (the app, not the agent): its
	// agent is told to go on, with Note when the user wrote one.
	ByUser bool   `json:"by_user,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Setups are what agents can check on their own, per repo: each is made
// once and used by every later task in that repo. Checks, in the Setup
// tab's order:
const (
	CheckTests   = "tests"   // unit tests that run
	CheckCI      = "ci"      // CI on a PR
	CheckStack   = "stack"   // a local stack to run it against
	CheckData    = "data"    // test data, seeded
	CheckLogins  = "logins"  // test logins (never held by Lasagna)
	CheckDevice  = "device"  // a phone or simulator to drive
	CheckPreview = "preview" // a preview URL per PR
)

// SetupChecks is every check, in order.
var SetupChecks = []string{CheckTests, CheckCI, CheckStack, CheckData, CheckLogins, CheckDevice, CheckPreview}

// A setup's state.
const (
	SetupReady   = "ready"   // agents use it
	SetupDraft   = "draft"   // an agent made it; it waits on you
	SetupMissing = "missing" // nothing yet
	SetupNA      = "na"      // the repo doesn't need it
)

// SetupStates is every state.
var SetupStates = []string{SetupReady, SetupDraft, SetupMissing, SetupNA}

// RepoSetup is one check in one repo.
type RepoSetup struct {
	Repo  string `json:"repo"`
	Check string `json:"check"`
	State string `json:"state"`
	// Note says how agents run it, or for a draft or a missing one, the
	// one thing left for you.
	Note string `json:"note,omitempty"`
	// Updated is when it was last reported (unix seconds).
	Updated int64 `json:"updated"`
}

// Setups is GET /setups and a "setups" event.
type Setups struct {
	Setups []RepoSetup `json:"setups"`
}

// SetRepoSetup is PUT /setups: one repo's check.
type SetRepoSetup struct {
	Repo  string `json:"repo"`
	Check string `json:"check"`
	State string `json:"state"`
	Note  string `json:"note,omitempty"`
}
