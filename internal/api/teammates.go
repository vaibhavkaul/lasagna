package api

// Teammates are the people the user works with, as profiles of how they
// review and write code, built from what the user's gh login can see on
// GitHub and kept in ~/.lasagna/teammates on the main machine.

// Teammate is one person's profile.
type Teammate struct {
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
	// AvatarURL is GitHub's; Avatar says a copy is kept here, served at
	// GET /teammates/{login}/avatar.
	AvatarURL string `json:"avatar_url,omitempty"`
	Avatar    bool   `json:"avatar,omitempty"`
	// Repos are owner/name, the repos the profile is learned from.
	Repos []string `json:"repos"`
	// Since is how far back it reads: 3m, 6m, 1y or 2y.
	Since string `json:"since"`
	// Comments and PRs say what to read: their review comments, their own
	// PRs. Both are on when the profile is made without saying.
	Comments bool `json:"comments"`
	PRs      bool `json:"prs"`
	// ReadComments and ReadPRs count what the profile was built from.
	ReadComments int `json:"read_comments"`
	ReadPRs      int `json:"read_prs"`
	// Capped says the volume was capped, e.g. "the 400 most recent review
	// comments".
	Capped  string `json:"capped,omitempty"`
	Created int64  `json:"created,omitempty"`
	// Updated is when the profile was last built (unix seconds); 0 means
	// never.
	Updated int64          `json:"updated,omitempty"`
	Asks    []ProfileLine  `json:"asks"`
	Style   []ProfileLine  `json:"style"`
	Blocks  []ProfileLine  `json:"blocks"`
	Areas   []ProfileArea  `json:"areas"`
	Build   *TeammateBuild `json:"build,omitempty"`
	// Error is why the last build failed, if it did.
	Error string `json:"error,omitempty"`
}

// Sections of a profile.
const (
	SectionAsks   = "asks"
	SectionStyle  = "style"
	SectionBlocks = "blocks"
)

// ProfileLine is one line of a profile: what they ask for, how they write,
// or what they've blocked for. Evidence are links to the comments or PRs it
// came from, only ever ones that were read. Mine marks the user's edit.
type ProfileLine struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	Count    int      `json:"count,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Mine     bool     `json:"mine,omitempty"`
}

// ProfileArea is a directory they review or touch, in a repo (owner/name),
// with how many of their comments and PR files fall in it.
type ProfileArea struct {
	Repo  string `json:"repo"`
	Path  string `json:"path"`
	Count int    `json:"count"`
}

// Stages of a build.
const (
	BuildLooking  = "looking"  // finding PRs
	BuildComments = "comments" // reading their review comments
	BuildPRs      = "prs"      // reading their own PRs
	BuildClaude   = "claude"   // summing it up with Claude
)

// TeammateBuild is a build in progress: its stage, and how far it got.
type TeammateBuild struct {
	Stage string `json:"stage"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	// Message is "read 61 of 140 review comments".
	Message string `json:"message"`
	Started int64  `json:"started"`
}

// TeammateList is GET /teammates.
type TeammateList struct {
	Teammates []Teammate `json:"teammates"`
}

// AddTeammate is POST /teammates: whom, and what to learn from. Repos are
// owner/name or the name of a repo in the config.
type AddTeammate struct {
	Login    string   `json:"login"`
	Repos    []string `json:"repos"`
	Since    string   `json:"since,omitempty"`
	Comments *bool    `json:"comments,omitempty"`
	PRs      *bool    `json:"prs,omitempty"`
}

// RefreshTeammate is the body of POST /teammates/{login}/refresh: what to
// learn from from now on. Anything left out stays as saved, so an empty
// body builds the profile again as it was. Repos, when given, replace the
// saved ones; Since is 3m, 6m, 1y (or 12m) or 2y (or 24m).
type RefreshTeammate struct {
	Repos    []string `json:"repos,omitempty"`
	Since    string   `json:"since,omitempty"`
	Comments *bool    `json:"comments,omitempty"`
	PRs      *bool    `json:"prs,omitempty"`
}

// TeammateLookup is GET /teammates/lookup?login=: who they are, and the
// repos Lasagna knows where they're active, with counts.
type TeammateLookup struct {
	Login     string            `json:"login"`
	Name      string            `json:"name,omitempty"`
	AvatarURL string            `json:"avatar_url,omitempty"`
	Since     string            `json:"since"`
	Repos     []TeammateRepoHit `json:"repos"`
	// Reviewed and Authored add up the repos' counts.
	Reviewed int `json:"reviewed"`
	Authored int `json:"authored"`
}

// TeammateRepoHit is one repo Lasagna knows: its name in the config, its
// owner/name, and the PRs the person reviewed and opened there lately.
type TeammateRepoHit struct {
	Name     string `json:"name"`
	Repo     string `json:"repo"`
	Reviewed int    `json:"reviewed"`
	Authored int    `json:"authored"`
	Error    string `json:"error,omitempty"`
}

// ProfileEdit is POST /teammates/{login}/edits: change a line (ID set,
// Text set), delete one (ID set, Delete) or add one (no ID).
type ProfileEdit struct {
	Section string `json:"section"`
	ID      string `json:"id,omitempty"`
	Text    string `json:"text,omitempty"`
	Delete  bool   `json:"delete,omitempty"`
}

// ---- who will review a work ----

// Why a reviewer is on a work.
const (
	ReviewerSuggested = "suggested" // their areas match what the work changes
	ReviewerAdded     = "added"     // the user added them
	ReviewerPR        = "pr"        // asked for a review on the work's PR
)

// WorkReviewer is a teammate likely to review a work, and why.
type WorkReviewer struct {
	Login  string `json:"login"`
	Name   string `json:"name,omitempty"`
	Avatar bool   `json:"avatar,omitempty"`
	Source string `json:"source"`
	// Why is "owns billing/", "you added", "asked on the PR".
	Why string `json:"why"`
}

// WorkReviewers is GET /works/{id}/reviewers: who will review it, and the
// teammates the user took off.
type WorkReviewers struct {
	Reviewers []WorkReviewer `json:"reviewers"`
	Removed   []string       `json:"removed,omitempty"`
	// Note says why there are none to show for now: a joined machine's
	// work that is offline, or on a machine to update first.
	Note string `json:"note,omitempty"`
}

// ReviewersNote is PUT /works/{id}/reviewers-note, from a main to the
// joined machine a work is on: the work's "Who will review this" for its
// CLAUDE.md, worked out on the main where the teammates are. Empty
// removes it.
type ReviewersNote struct {
	Markdown string `json:"markdown"`
}

// SetReviewer is POST /works/{id}/reviewers: add a teammate, or take one
// off (Remove).
type SetReviewer struct {
	Login  string `json:"login"`
	Remove bool   `json:"remove,omitempty"`
}

// ---- pre-review ----

// States of a pre-review.
const (
	PreReviewRunning   = "running"
	PreReviewDone      = "done"
	PreReviewFailed    = "failed"
	PreReviewFixing    = "fixing" // the agent was told to fix the checked ones
	PreReviewDismissed = "dismissed"
)

// What a teammate's take reviewed, picked from the work's state.
const (
	TakePlan    = "plan"    // no code changes yet: the agent's plan, or the summary and tickets
	TakeChanges = "changes" // changes and no PR: the diff
	TakePR      = "pr"      // a PR is open: its diff, and what they already said on it
	TakeMessage = "message" // one chat message the user picked
)

// PreReview is a teammate's take on a work: its plan, its diff or its PR,
// reviewed against their profile; what they would likely say.
type PreReview struct {
	ID   string `json:"id"`
	Work string `json:"work"`
	// Stage is what was reviewed: plan, changes, pr or message. PR and
	// PRURL name the PR on pr.
	Stage string `json:"stage"`
	PR    int    `json:"pr,omitempty"`
	PRURL string `json:"pr_url,omitempty"`
	// Excerpt is the start of the plan or message reviewed.
	Excerpt string `json:"excerpt,omitempty"`
	Login   string `json:"login"`
	Name    string `json:"name,omitempty"`
	Avatar  bool   `json:"avatar,omitempty"`
	// Helper is the brigade agent that ran it; empty means a headless
	// Claude call.
	Helper   string             `json:"helper,omitempty"`
	State    string             `json:"state"`
	Findings []PreReviewFinding `json:"findings"`
	// Explains are their own comments on the PR, each with what they
	// likely mean, on pr.
	Explains []TakeExplain `json:"explains,omitempty"`
	// Fixed are the findings sent to the agent.
	Fixed   []string `json:"fixed,omitempty"`
	Error   string   `json:"error,omitempty"`
	Created int64    `json:"created"`
	Updated int64    `json:"updated,omitempty"`
	// Delivery is how the latest message with its findings went.
	Delivery *DeliveryStatus `json:"delivery,omitempty"`
}

// TakeExplain is one comment the teammate left on the PR and a short
// "what they mean", read with their profile.
type TakeExplain struct {
	URL     string `json:"url"`
	File    string `json:"file,omitempty"`
	Comment string `json:"comment"`
	Means   string `json:"means"`
}

// PreReviewFinding is one thing they'd likely say: where (no file for a
// concern about a plan), what, and the profile line it comes from (From is
// its id, FromText its words).
type PreReviewFinding struct {
	ID       string `json:"id"`
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Say      string `json:"say"`
	From     string `json:"from"`
	FromText string `json:"from_text"`
}

// StartPreReview is POST /works/{id}/prereview: whose take, on a helper
// or not, and, from a chat message's menu, exactly that message.
type StartPreReview struct {
	Login     string `json:"login"`
	Helper    string `json:"helper,omitempty"`
	Message   string `json:"message,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

// FixFindings is POST /works/{id}/prereviews/{pid}/fix: the checked
// findings, by id.
type FixFindings struct {
	IDs []string `json:"ids"`
}

// ChatPreReview is a chat item synthesized from a pre-review.
const ChatPreReview = "prereview"

// ActionPreReview is the workflow action "Get a teammate's take".
const ActionPreReview = "prereview"
