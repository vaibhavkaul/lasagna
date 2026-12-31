package api

import "encoding/json"

// A workshop task can be a project: its agent plans it, splits it into
// subtasks (each a workshop task of its own, with a fresh agent) and links
// work already under way to the subtask it covers. GET /projects, and the
// "projects" event, carry every project's plan and subtasks.

// Subtask is one piece of a project. A built one has WorkID, the workshop
// task Lasagna made for it; a linked one points at work that was already
// under way (a task of the user's, a PR, or both) and gets no agent.
type Subtask struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	// Short is its name on the drawing, at most MaxShort characters.
	Short  string `json:"short,omitempty"`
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
	// Brief is what its agent starts from.
	Brief string `json:"brief,omitempty"`
	// Phase is the key of the project's phase it goes live in. What, Check
	// and Risk are for the user: what happens in it, how it's known to
	// work, and what could go wrong and how that is undone.
	Phase string `json:"phase,omitempty"`
	What  string `json:"what,omitempty"`
	Check string `json:"check,omitempty"`
	Risk  string `json:"risk,omitempty"`
	// Finished says it's merged or done, and HeldBy the phase that has to
	// finish before it starts ("phase 1"), as served.
	Finished bool   `json:"finished,omitempty"`
	HeldBy   string `json:"held_by,omitempty"`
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
	// Summary is what it is, in a sentence or two, and OutOfScope what it
	// leaves out, in a line.
	Summary    string `json:"summary,omitempty"`
	OutOfScope string `json:"out_of_scope,omitempty"`
	// Machine is the joined machine its subtasks are built on, by name;
	// empty is this one.
	Machine string `json:"machine,omitempty"`
	// Phases are what goes live together, in order.
	Phases []Phase `json:"phases,omitempty"`
	// Priority is safety (a phase starts once the one before it is
	// finished) or speed (phases are built ahead). Empty is not decided,
	// and builds ahead.
	Priority string `json:"priority,omitempty"`
	// Approved is when the user first approved the plan (unix seconds).
	// Before that nothing in it starts.
	Approved int64 `json:"approved,omitempty"`
	// Rev goes up with every change to the plan.
	Rev int64 `json:"rev,omitempty"`
	// Changes is what its agent changed since it was approved, latest last.
	Changes []PlanChange `json:"changes,omitempty"`
	// Trial is what it has built so far, running for the user to use.
	Trial *Trial `json:"trial,omitempty"`
	// Verifier is the task whose agent tests each phase, once the plan is
	// approved. It is no step of the plan.
	Verifier string `json:"verifier,omitempty"`
	// PhaseStates is where each phase is on its way to live, by key ("" for
	// a project without phases), as served.
	PhaseStates map[string]string `json:"phase_states,omitempty"`
	Subtasks    []Subtask         `json:"subtasks"`
	// Team is its agents by name, as served.
	Team []TeamMember `json:"team,omitempty"`
	// Retired is the subtasks taken off the plan.
	Retired []Subtask `json:"retired,omitempty"`
}

// TeamMember is an agent of a project. Its Key is its step's, or MemberLead
// or MemberVerifier.
type TeamMember struct {
	Name    string `json:"name"`
	Role    string `json:"role"`
	Key     string `json:"key"`
	Title   string `json:"title,omitempty"`
	WorkID  string `json:"work_id,omitempty"`
	Retired bool   `json:"retired,omitempty"`
}

// The members that have no step, and what each member does.
const (
	MemberLead     = "@lead"
	MemberVerifier = "@verifier"
	RoleLead       = "lead developer"
	RoleVerifier   = "verifier"
	RoleStep       = "step"
)

// RenameAgent is PUT /works/{id}/agent-name.
type RenameAgent struct {
	Name string `json:"name"`
}

// What a project puts first.
const (
	PrioritySafety = "safety"
	PrioritySpeed  = "speed"
)

// Phase is a part of a project that goes live together.
type Phase struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	// Goal is what is live, and for whom, once it's finished; DoneWhen
	// what has to be true before the next one goes live.
	Goal     string `json:"goal,omitempty"`
	DoneWhen string `json:"done_when,omitempty"`
	// Done is DoneWhen as short lines, one thing each. Without a DoneWhen of
	// its own, that is these joined.
	Done []string `json:"done,omitempty"`
}

// MaxShort is the most characters a step's name on the drawing has.
const MaxShort = 24

// Where a phase is: built, then tested by the verifier, then gone through
// by the user, then its code reviewed and merged, then checked live.
const (
	PhaseBuilding = "building"
	// PhaseNext is built, while an earlier one isn't verified.
	PhaseNext = "next"
	// PhaseTesting is ready for the user to have the verifier test it.
	PhaseTesting = "testing"
	// PhaseFixing: something in it didn't work.
	PhaseFixing = "fixing"
	// PhaseYours: it all worked for the verifier; the user goes through it.
	PhaseYours = "yours"
	// PhaseReview: verified, so its code is ready to review and merge.
	PhaseReview = "review"
	PhaseLive   = "live"
	PhaseDone   = "done"
)

// PlanChange is one change to an approved plan.
type PlanChange struct {
	At   int64  `json:"at"`
	What string `json:"what"`
	Why  string `json:"why,omitempty"`
	// Title is the change in a short line, when its agent gave one.
	Title string `json:"title,omitempty"`
	// Phases are the keys of the phases it changed, in the plan's order.
	Phases []string `json:"phases,omitempty"`
}

// StepChange changes the step Key; what is nil stays as it is.
type StepChange struct {
	Key       string    `json:"key"`
	Title     *string   `json:"title,omitempty"`
	Short     *string   `json:"short,omitempty"`
	Phase     *string   `json:"phase,omitempty"`
	What      *string   `json:"what,omitempty"`
	Check     *string   `json:"check,omitempty"`
	Risk      *string   `json:"risk,omitempty"`
	Brief     *string   `json:"brief,omitempty"`
	Why       *string   `json:"why,omitempty"`
	DependsOn *[]string `json:"depends_on,omitempty"`
	Repos     *[]string `json:"repos,omitempty"`
	Heavy     *bool     `json:"heavy,omitempty"`
}

// ChangePlan is PATCH /works/{id}/plan: changes steps where they stand,
// started or not. Phases, when given, replaces the whole list. ByUser is
// the user changing it in the app, which its agent is told about.
type ChangePlan struct {
	Steps    []StepChange `json:"steps,omitempty"`
	Phases   []Phase      `json:"phases,omitempty"`
	Priority string       `json:"priority,omitempty"`
	Title    string       `json:"title,omitempty"`
	Reason   string       `json:"reason,omitempty"`
	ByUser   bool         `json:"by_user,omitempty"`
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
	// Phases is how testing each phase has gone.
	Phases []PhaseTest `json:"phases,omitempty"`
	// Notes are what the lead left for the verifier, which reads them when
	// the user next talks to it.
	Notes []string `json:"notes,omitempty"`
}

// PhaseTest is how testing a phase has gone.
type PhaseTest struct {
	Key string `json:"key"`
	// Tested is when the verifier last tested it, with its PRs at the
	// commits in Heads, by address.
	Tested int64             `json:"tested,omitempty"`
	Heads  map[string]string `json:"heads,omitempty"`
	// Passed is when everything in it worked for the verifier, and Verified
	// when it had for the user too.
	Passed   int64  `json:"passed,omitempty"`
	Verified int64  `json:"verified,omitempty"`
	Note     string `json:"note,omitempty"`
	// Live is how the verifier's look at it live went (CheckWorks or
	// CheckWrong) and LiveNote what it saw.
	Live     string `json:"live,omitempty"`
	LiveNote string `json:"live_note,omitempty"`
	// Runs is every time it was tested, oldest first. A finished one never
	// changes, except that the latest gets what the user says of it.
	Runs []PhaseRun `json:"runs,omitempty"`
	// Retest is where Lasagna is with having it tested again.
	Retest *Retest `json:"retest,omitempty"`
}

// PhaseRun is one time a phase was tested.
type PhaseRun struct {
	// N counts a phase's runs from 1.
	N  int   `json:"n"`
	At int64 `json:"at"`
	// Commits is what was tested: each PR's commit, by address.
	Commits map[string]string `json:"commits,omitempty"`
	Note    string            `json:"note,omitempty"`
	Checks  []RunCheck        `json:"checks"`
}

// RunCheck is how one check went in a run.
type RunCheck struct {
	Key string `json:"key"`
	// Title is as the check was worded then.
	Title string `json:"title"`
	// Result is CheckWorks, CheckWrong, CheckNotTested (Saw says why) or
	// CheckUnknown.
	Result string   `json:"result"`
	Saw    string   `json:"saw,omitempty"`
	Proof  []string `json:"proof,omitempty"`
	// From is set when the check wasn't tested in this run: the run that
	// Result, Saw and Proof come from.
	From int `json:"from,omitempty"`
	// User is what the user said of it during this run (CheckWorks or
	// CheckWrong), and UserNote what was wrong.
	User     string `json:"user,omitempty"`
	UserNote string `json:"user_note,omitempty"`
}

// Retest is where Lasagna is with having a phase tested again by itself.
type Retest struct {
	// Heads is the build the verifier was last asked to test, and At when.
	Heads map[string]string `json:"heads,omitempty"`
	At    int64             `json:"at,omitempty"`
	// Unheard is a build the verifier couldn't be asked about, once the user
	// was told, and Why.
	Unheard map[string]string `json:"unheard,omitempty"`
	Why     string            `json:"why,omitempty"`
	// From is the run after which failed ones are counted.
	From int `json:"from,omitempty"`
	// Held is what the user was asked, while that waits for them.
	Held string `json:"held,omitempty"`
	// Told is when the lead last passed something on to a step, by key.
	Told map[string]int64 `json:"told,omitempty"`
	// Reminded is the run whose problems the lead was reminded to pass on,
	// and Nobody the one the user was told nobody is fixing.
	Reminded int `json:"reminded,omitempty"`
	Nobody   int `json:"nobody,omitempty"`
}

// TrialApp is something to open.
type TrialApp struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// SignIn says how to get in, with a test account.
	SignIn string `json:"sign_in,omitempty"`
}

// How a check went. The user's own word is one of the first two.
const (
	CheckWorks = "works"
	CheckWrong = "wrong"
	// CheckNotTested couldn't be tried yet, which is nothing to fix.
	CheckNotTested = "not_tested"
	// CheckUnknown is in a run put back later, where nothing says how it went.
	CheckUnknown = "unknown"
)

// TrialCheck is one thing to do in the running app, and what to see.
type TrialCheck struct {
	Key    string `json:"key"`
	Phase  string `json:"phase,omitempty"`
	Title  string `json:"title"`
	How    string `json:"how,omitempty"`
	Expect string `json:"expect,omitempty"`
	// Tested is how it went for the verifier (CheckWorks, CheckWrong or
	// CheckNotTested), Saw what it saw and Proof the pictures it took.
	Tested string   `json:"tested,omitempty"`
	Saw    string   `json:"saw,omitempty"`
	Proof  []string `json:"proof,omitempty"`
	// Result is how it went for the user.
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

// SetPhaseChecks is PUT /works/{id}/trial/checks, from the verifier: how
// one phase is tested. It replaces that phase's checks.
type SetPhaseChecks struct {
	Phase  string       `json:"phase"`
	Checks []TrialCheck `json:"checks"`
}

// PhaseTested is PUT /works/{id}/trial/tested, from the verifier: how
// testing a phase went, or with Live, checking it once it was live.
type PhaseTested struct {
	Phase   string        `json:"phase"`
	Results []CheckTested `json:"results,omitempty"`
	Note    string        `json:"note,omitempty"`
	Live    bool          `json:"live,omitempty"`
	Works   bool          `json:"works,omitempty"`
}

// VerifyAsk is the "project.verify" request of a joined machine: a call of
// one of its works, the verifier of a project, about that project. What is
// "project", "trial", "checks", "tested" or "message", and Body that call's.
type VerifyAsk struct {
	ID   string          `json:"id"`
	What string          `json:"what"`
	Body json.RawMessage `json:"body,omitempty"`
	// Pictures is what PhaseTested's proofs hold, by their path there.
	Pictures map[string][]byte `json:"pictures,omitempty"`
}

// CheckTested is how one check went for the verifier.
type CheckTested struct {
	Key   string   `json:"key"`
	Works bool     `json:"works"`
	Saw   string   `json:"saw"`
	Proof []string `json:"proof,omitempty"`
	// Again takes back the user's tick: a change may have broken it.
	Again bool `json:"again,omitempty"`
	// NotTested says it couldn't be tried, with why in Saw. Works is false.
	NotTested bool `json:"not_tested,omitempty"`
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

// SetPlan is PUT /works/{id}/plan: the project's plan, in markdown. A
// Summary or OutOfScope left out stays as it is.
type SetPlan struct {
	Plan       string `json:"plan"`
	Summary    string `json:"summary,omitempty"`
	OutOfScope string `json:"out_of_scope,omitempty"`
}

// AddSubtask is POST /works/{id}/subtasks. With Link set (an existing task
// id in WorkID, or a PR), the subtask records that work instead of
// starting an agent. Until the plan is approved it is only proposed.
type AddSubtask struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Short     string   `json:"short,omitempty"`
	Brief     string   `json:"brief,omitempty"`
	Repos     []string `json:"repos,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Heavy     bool     `json:"heavy,omitempty"`
	Link      bool     `json:"link,omitempty"`
	WorkID    string   `json:"work_id,omitempty"`
	PR        string   `json:"pr,omitempty"`
	Why       string   `json:"why,omitempty"`
	Phase     string   `json:"phase,omitempty"`
	What      string   `json:"what,omitempty"`
	Check     string   `json:"check,omitempty"`
	Risk      string   `json:"risk,omitempty"`
}

// ProposePRs is PUT /works/{id}/proposed: the PRs a project's plan
// proposes, in dependency order. It replaces the ones proposed before; the
// ones already started stay. None starts until the user agrees.
// Phases, Priority, Summary and OutOfScope, when given, replace the
// project's.
type ProposePRs struct {
	PRs        []AddSubtask `json:"prs"`
	Phases     []Phase      `json:"phases,omitempty"`
	Priority   string       `json:"priority,omitempty"`
	Summary    string       `json:"summary,omitempty"`
	OutOfScope string       `json:"out_of_scope,omitempty"`
}

// StartProposed is POST /works/{id}/proposed/start: the user agrees to the
// proposed PRs with these keys, or to all of them when there are none.
type StartProposed struct {
	Keys []string `json:"keys,omitempty"`
	// Rev is the plan's as the user saw it. When it has changed since,
	// nothing starts. Zero isn't checked.
	Rev int64 `json:"rev,omitempty"`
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
	// EveryTask says every task gets a box of its own (read only here).
	EveryTask bool `json:"every_task,omitempty"`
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
