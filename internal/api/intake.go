package api

// Intake is how a task gets from your side into the workshop. You work on
// a task in its pane; when you want the workshop to take it, you send it
// to intake. The intake agent, a separate agent from the one in the pane,
// reads what the task has (its summary, tickets, repos, PRs and chat) and
// either accepts it, writing a brief a workshop agent can build from, or
// sends it back with what's missing. An accepted task goes to the board as
// a new work with a fresh agent; the pane's work stays yours.
const (
	IntakeReviewing = "reviewing" // the intake agent is reading it
	IntakeReturned  = "returned"  // not ready: Missing says what to add
	IntakeAccepted  = "accepted"  // on the board as WorkshopID
	IntakeFailed    = "failed"    // the intake agent couldn't run: Error
)

// IntakeGap is one thing a task needs before the workshop takes it, and
// what the intake agent suggests.
type IntakeGap struct {
	What       string `json:"what"`
	Suggestion string `json:"suggestion,omitempty"`
}

// Intake is one task's trip through intake, keyed by the work you sent.
type Intake struct {
	State string `json:"state"`
	// Note is what you added when you sent it.
	Note string `json:"note,omitempty"`
	// Title and Brief are what the intake agent wrote for the workshop:
	// the goal, how to know it's done, how to check it, and where to work.
	Title string `json:"title,omitempty"`
	Brief string `json:"brief,omitempty"`
	// Missing is what it needs first, when returned.
	Missing []IntakeGap `json:"missing,omitempty"`
	Error   string      `json:"error,omitempty"`
	// WorkshopID is the work the workshop builds it in, once accepted.
	WorkshopID string `json:"workshop_id,omitempty"`
	ReviewPlan bool   `json:"review_plan,omitempty"`
	Submitted  int64  `json:"submitted"`
	Updated    int64  `json:"updated"`
}

// Intakes is GET /intakes and an "intakes" event, keyed by work id.
type Intakes struct {
	Intakes map[string]Intake `json:"intakes"`
}

// SendToIntake is POST /works/{id}/intake.
type SendToIntake struct {
	// Note is anything you want the intake agent to know.
	Note string `json:"note,omitempty"`
	// ReviewPlan has the workshop agent stop with its plan for you.
	ReviewPlan bool `json:"review_plan,omitempty"`
}
