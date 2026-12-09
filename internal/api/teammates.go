package api

// Teammates are the people the user works with, as profiles of how they
// review and write code, built from what the user's gh login can see on
// GitHub and kept in ~/.lasagna/teammates on the main machine.

// Where a teammate's profile comes from.
const (
	// SourceOrg is someone in the user's org, read from the repos the
	// user works in. Profiles from before guests have no source: org.
	SourceOrg = "org"
	// SourceGuest is anyone on GitHub, read from their public reviews:
	// a maintainer, a well-known reviewer, a friend's open source work.
	// Lasagna never posts, mentions or contacts a guest.
	SourceGuest = "guest"
)

// How much written review a guest's profile rests on (see
// teammates.Strength for the thresholds).
const (
	StrengthStrong = "strong"
	StrengthMedium = "medium"
	StrengthThin   = "thin"
)

// Teammate is one person's profile.
type Teammate struct {
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
	// Source is org (or empty, from before guests) or guest.
	Source string `json:"source,omitempty"`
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
	Updated int64         `json:"updated,omitempty"`
	Asks    []ProfileLine `json:"asks"`
	Style   []ProfileLine `json:"style"`
	Blocks  []ProfileLine `json:"blocks"`
	Areas   []ProfileArea `json:"areas"`
	// Reviews is what they review, for guests: the topics and areas of
	// the PRs they approve, silent approvals included, kept apart from
	// Asks (what their comments ask for).
	Reviews []ProfileLine `json:"reviews,omitempty"`
	// Expertise is a guest's languages and topics, in place of Areas.
	Expertise []Expertise `json:"expertise,omitempty"`
	// Fits is where a guest fits the user's code, repo by repo.
	Fits []GuestFit `json:"fits,omitempty"`
	// Strength is how much written review a guest's profile rests on:
	// strong, medium or thin.
	Strength string `json:"strength,omitempty"`
	// Filtered counts the comments left out as noise: their own replies
	// on their own PRs ("Rebased again on main").
	Filtered int `json:"filtered,omitempty"`
	// Suggested is why Lasagna suggested the guest, when they were added
	// from a suggestion: "Because web uses @tanstack/react-query".
	Suggested string         `json:"suggested,omitempty"`
	Build     *TeammateBuild `json:"build,omitempty"`
	// Error is why the last build failed, if it did.
	Error string `json:"error,omitempty"`
}

// Sections of a profile.
const (
	SectionAsks   = "asks"
	SectionStyle  = "style"
	SectionBlocks = "blocks"
	// SectionReviews is a guest's "What they review".
	SectionReviews = "reviews"
)

// Kinds of expertise.
const (
	ExpertiseLanguage = "language"
	ExpertiseTopic    = "topic"
)

// Expertise is one language or topic a guest knows, from where they
// review. Count is how many of the PRs they reviewed it comes from (0 for
// a topic).
type Expertise struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Count int    `json:"count,omitempty"`
}

// GuestFit is one of the user's repos and how a guest fits it: by
// language, by a dependency they review, or not at all. Why is "Go,
// uses okhttp" or "TypeScript, outside their expertise".
type GuestFit struct {
	Repo string `json:"repo"`
	Why  string `json:"why"`
	Fit  bool   `json:"fit"`
}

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
	// Guest builds the profile from their public reviews; Repos are then
	// any public owner/name. Suggested is the suggestion's reason, when
	// added from one.
	Guest     bool   `json:"guest,omitempty"`
	Suggested string `json:"suggested,omitempty"`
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
// repos Lasagna knows where they're active, with counts. With guest=1 it
// reads public GitHub instead: the repos anywhere they review, most
// active first, with a per-year count and the profile's strength;
// repo=owner/name (a suggestion's source) is ticked first.
type TeammateLookup struct {
	Login     string            `json:"login"`
	Name      string            `json:"name,omitempty"`
	AvatarURL string            `json:"avatar_url,omitempty"`
	Since     string            `json:"since"`
	Repos     []TeammateRepoHit `json:"repos"`
	// Reviewed and Authored add up the repos' counts.
	Reviewed int `json:"reviewed"`
	Authored int `json:"authored"`
	// Guest says this lookup read public GitHub.
	Guest bool `json:"guest,omitempty"`
	// Years are the PRs they reviewed (not theirs) each calendar year,
	// oldest first: which version of them a range picks.
	Years []YearCount `json:"years,omitempty"`
	// Written is about how many written review comments (on other
	// people's PRs) a build would read: those in the PRs lookup sampled,
	// scaled to all they reviewed in the range, at most 400. Strength
	// comes from it.
	Written  int    `json:"written,omitempty"`
	Strength string `json:"strength,omitempty"`
	// InOrg names the user's org they already review in: add them as a
	// teammate, not a guest.
	InOrg string `json:"in_org,omitempty"`
}

// YearCount is how many PRs someone reviewed in a year.
type YearCount struct {
	Year     int `json:"year"`
	Reviewed int `json:"reviewed"`
}

// TeammateRepoHit is one repo Lasagna knows: its name in the config, its
// owner/name, and the PRs the person reviewed and opened there lately.
// For a guest it is a public repo they review in.
type TeammateRepoHit struct {
	Name     string `json:"name"`
	Repo     string `json:"repo"`
	Reviewed int    `json:"reviewed"`
	Authored int    `json:"authored"`
	Error    string `json:"error,omitempty"`
	// Written counts their written review comments here, in what was
	// sampled (guests).
	Written int `json:"written,omitempty"`
	// Picked says to tick it at first: the most active, or the repo a
	// suggestion came from. Why says which: "the library you use", "most
	// reviews this year".
	Picked bool   `json:"picked,omitempty"`
	Why    string `json:"why,omitempty"`
}

// ---- suggested guests ----

// Groups suggested guests show in.
const (
	GuestGroupSecurity = "security"
	GuestGroupFrontEnd = "frontend"
	GuestGroupBackEnd  = "backend"
)

// GuestSuggestion is someone worth adding as a guest: a top reviewer of
// an open source repo the user's code depends on, or a featured pick.
type GuestSuggestion struct {
	Login     string `json:"login"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Group     string `json:"group"`
	// Blurb is what they're known for: "TanStack Query".
	Blurb string `json:"blurb,omitempty"`
	// Reason is "Because web uses @tanstack/react-query" or "Featured
	// pick for security reviews".
	Reason string `json:"reason"`
	// Repo is the public repo they review that it came from
	// (owner/name); ForRepo the user's repo and Dep the dependency.
	Repo    string `json:"repo,omitempty"`
	ForRepo string `json:"for_repo,omitempty"`
	Dep     string `json:"dep,omitempty"`
	// Languages are the languages they review in, for matching a work's
	// diff.
	Languages []string `json:"languages,omitempty"`
	Featured  bool     `json:"featured,omitempty"`
	// Reviewed is the PRs they reviewed on GitHub, approvals included;
	// ThisYear in the last 12 months.
	Reviewed int    `json:"reviewed"`
	ThisYear int    `json:"this_year,omitempty"`
	Strength string `json:"strength"`
	// Thin says why they were left out as thin: "reviews in issues".
	Thin string `json:"thin,omitempty"`
}

// GuestSuggestions is GET /teammates/suggestions: worked out in the
// background once a week and kept in the state dir, never live.
type GuestSuggestions struct {
	Suggestions []GuestSuggestion `json:"suggestions"`
	// Thin are the candidates left out as thin, to say why.
	Thin []GuestSuggestion `json:"thin,omitempty"`
	// Updated is when the last run finished (unix seconds).
	Updated int64 `json:"updated,omitempty"`
	// Running says a run is going now; Note says why the last one
	// stopped short ("GitHub asked to slow down; it carries on next
	// time").
	Running bool   `json:"running,omitempty"`
	Note    string `json:"note,omitempty"`
	// Hidden is the user's "Hide suggestions".
	Hidden bool `json:"hidden,omitempty"`
	// New says suggestions are ready that the Teammates page hasn't shown
	// yet: the sidebar's pill and the page's first-visit banner.
	New bool `json:"new,omitempty"`
}

// HideSuggestions is POST /teammates/suggestions/hide.
type HideSuggestions struct {
	Hidden bool `json:"hidden"`
}

// DismissSuggestion is POST /teammates/suggestions/{login}/dismiss: for
// good, or (Repo, a work's repo as owner/name) only on that repo's works.
type DismissSuggestion struct {
	Repo string `json:"repo,omitempty"`
}

// GuestHint is a work's "Who will review this" suggestion line: a
// suggested guest whose dependency or language the work's diff touches.
type GuestHint struct {
	Login  string `json:"login"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar_url,omitempty"`
	// Why is "this changes useQuery calls" or "this changes Kotlin code".
	Why string `json:"why"`
	// Repo is the work's repo (owner/name), for dismissing it there.
	Repo string `json:"repo"`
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
	// Guest is a suggested guest whose area the work's diff touches: one
	// dashed line under the reviewers, with "Add as guest".
	Guest *GuestHint `json:"guest,omitempty"`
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
	// Source is the teammate's: guest for a guest's take.
	Source string `json:"source,omitempty"`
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
