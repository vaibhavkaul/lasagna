package api

// A workshop task can be a project: its agent plans it, splits it into
// subtasks (each a workshop task of its own, with a fresh agent) and links
// work already under way to the subtask it covers. GET /projects, and the
// "projects" event, carry every project's plan and subtasks.

// Subtask is one piece of a project. A built one has WorkID, the workshop
// task Lasagna made for it; a linked one points at work that was already
// under way (a task of the user's, a PR, or both) and gets no agent.
type Subtask struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	WorkID string `json:"work_id,omitempty"`
	Linked bool   `json:"linked,omitempty"`
	PR     string `json:"pr,omitempty"`
	// PRNow is that PR as last looked up, when no task here has it.
	PRNow     *PR      `json:"pr_now,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	// Heavy subtasks build on a cloud build box Lasagna makes for them.
	Heavy bool     `json:"heavy,omitempty"`
	Repos []string `json:"repos,omitempty"`
	// BoxID is the build box Lasagna made for it, while it has one.
	BoxID string `json:"box_id,omitempty"`
	// Proposed is a PR in a plan the user hasn't agreed: no agent yet.
	Proposed bool `json:"proposed,omitempty"`
	// Why says why it comes after the ones in DependsOn.
	Why string `json:"why,omitempty"`
	// Brief is what its agent will start from, while it's proposed.
	Brief string `json:"brief,omitempty"`
	// Ready says the ones after it needn't wait any more, as served.
	Ready bool `json:"ready,omitempty"`
	// MoveTo is the machine its task moves to once its agent stops.
	MoveTo string `json:"move_to,omitempty"`
	// Note says why it waits, or why it builds on this Mac.
	Note    string `json:"note,omitempty"`
	Created int64  `json:"created"`
	// Stage and Status are its task's, as served (not stored).
	Stage  string `json:"stage,omitempty"`
	Status string `json:"status,omitempty"`
	// Retired is when it was taken off the plan (unix seconds), RetiredBy
	// the subtask that took its place and RetiredWhy the reason.
	Retired    int64  `json:"retired,omitempty"`
	RetiredBy  string `json:"retired_by,omitempty"`
	RetiredWhy string `json:"retired_why,omitempty"`
}

// RetireSubtasks takes subtasks off a project's plan, or with Undo puts
// them back. Their agents stop; tasks, files, branches and PRs stay.
type RetireSubtasks struct {
	Keys []string `json:"keys"`
	// By is the subtask that replaces them, if one does: the ones that
	// built on them build on it instead.
	By   string `json:"by,omitempty"`
	Why  string `json:"why,omitempty"`
	Undo bool   `json:"undo,omitempty"`
}

// Project is a workshop task's plan and its subtasks, in the order added.
type Project struct {
	ID      string `json:"id"`
	Plan    string `json:"plan,omitempty"`
	Updated int64  `json:"updated"`
	// Machine is the joined machine its subtasks are built on, by name;
	// empty is this one.
	Machine string `json:"machine,omitempty"`
	// Trial is what it has built so far, running for the user to use.
	Trial    *Trial    `json:"trial,omitempty"`
	Subtasks []Subtask `json:"subtasks"`
	// Retired is the subtasks taken off the plan.
	Retired []Subtask `json:"retired,omitempty"`
}

// Trial is a project running in one place, its ready PRs combined, and what
// to check in it.
type Trial struct {
	Apps []TrialApp `json:"apps,omitempty"`
	// Includes are the keys of the subtasks whose PRs are in it, and LeftOut
	// what isn't and why.
	Includes []string     `json:"includes,omitempty"`
	LeftOut  string       `json:"left_out,omitempty"`
	Checks   []TrialCheck `json:"checks,omitempty"`
	Updated  int64        `json:"updated,omitempty"`
	// Asked is when the user last asked for it, until it's there.
	Asked int64 `json:"asked,omitempty"`
}

// TrialApp is something to open.
type TrialApp struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// SignIn says how to get in, with a test account.
	SignIn string `json:"sign_in,omitempty"`
}

// How a check went, when the user has done it.
const (
	CheckWorks = "works"
	CheckWrong = "wrong"
)

// TrialCheck is one thing to do in the running app, and what to see.
type TrialCheck struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	How    string `json:"how,omitempty"`
	Expect string `json:"expect,omitempty"`
	Result string `json:"result,omitempty"`
	// Note is what the user said was wrong.
	Note string `json:"note,omitempty"`
}

// SetTrial is PUT /works/{id}/trial, from the project's agent.
type SetTrial struct {
	Apps     []TrialApp   `json:"apps"`
	Includes []string     `json:"includes,omitempty"`
	LeftOut  string       `json:"left_out,omitempty"`
	Checks   []TrialCheck `json:"checks,omitempty"`
}

// AskTrial is POST /works/{id}/trial/ask: the user wants it running, or
// brought up to date.
type AskTrial struct {
	Note string `json:"note,omitempty"`
}

// CheckTrial is PUT /works/{id}/trial/checks/{key}: how a check went.
type CheckTrial struct {
	Result string `json:"result"`
	Note   string `json:"note,omitempty"`
}

// Projects is GET /projects, keyed by the project task's id.
type Projects struct {
	Projects map[string]Project `json:"projects"`
}

// SetProjectMachine is PUT /works/{id}/machine: where a project's subtasks
// are built from now on, by name (this machine's own, or a joined one's).
type SetProjectMachine struct {
	Machine string `json:"machine"`
}

// SetPlan is PUT /works/{id}/plan: the project's plan, in markdown.
type SetPlan struct {
	Plan string `json:"plan"`
}

// AddSubtask is POST /works/{id}/subtasks. With Link set (an existing task
// id in WorkID, or a PR), the subtask records that work instead of
// starting an agent.
type AddSubtask struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Brief     string   `json:"brief,omitempty"`
	Repos     []string `json:"repos,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Heavy     bool     `json:"heavy,omitempty"`
	Link      bool     `json:"link,omitempty"`
	WorkID    string   `json:"work_id,omitempty"`
	PR        string   `json:"pr,omitempty"`
	Why       string   `json:"why,omitempty"`
}

// ProposePRs is PUT /works/{id}/proposed: the PRs a project's plan
// proposes, in dependency order. It replaces the ones proposed before; the
// ones already started stay. None starts until the user agrees.
type ProposePRs struct {
	PRs []AddSubtask `json:"prs"`
}

// StartProposed is POST /works/{id}/proposed/start: the user agrees to the
// proposed PRs with these keys, or to all of them when there are none.
type StartProposed struct {
	Keys []string `json:"keys,omitempty"`
}

// MessageSubtask is POST /works/{id}/subtasks/message: what the project's
// agent tells the agent of its subtask Key.
type MessageSubtask struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// BoxBudget is GET and PUT /box-budget: the most that subtasks' build
// boxes may cost a day, in USD, and what they cost so far today.
type BoxBudget struct {
	PerDay float64 `json:"per_day"`
	Spent  float64 `json:"spent"`
}

// FoundTask is one of GET /tasks/find: a task here that may already cover
// part of a project, with what it has done so far.
type FoundTask struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Status   string   `json:"status"`
	Tickets  []string `json:"tickets,omitempty"`
	Repos    []string `json:"repos,omitempty"`
	Branches []string `json:"branches,omitempty"`
	PRs      []string `json:"prs,omitempty"`
	Stage    string   `json:"stage,omitempty"`
}
