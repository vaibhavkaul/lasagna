// Package api holds the types the daemon and its clients exchange.
package api

import (
	"encoding/json"
	"fmt"

	"github.com/vaibhavkaul/lasagna/internal/theme"
)

// Statuses a work's agent can be in. They come from Claude Code hooks, not
// from reading the terminal.
const (
	StatusStarting   = "starting"    // session started, no hook heard yet
	StatusIdle       = "idle"        // waiting for a prompt, or finished a turn
	StatusWorking    = "working"     // a prompt or tool call is in progress
	StatusNeedsInput = "needs_input" // Claude asked for permission or input
	StatusEnded      = "ended"       // the agent or its session is gone
	StatusRunning    = "running"     // not an agent Lasagna can hear from
	// StatusCompleted is a finished work's record: its agent stopped, its
	// worktrees and folder removed, its summary, tickets, PRs and docs kept.
	StatusCompleted = "completed"
	// StatusQueued is a work waiting to start its lead agent.
	StatusQueued = "queued"
)

// Work is one piece of work on a node: a summary, the tickets and repos it
// is linked to, and one lead agent running in its folder.
type Work struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Folder  string `json:"folder"`
	Session string `json:"session"` // tmux session name
	// Agent is the resolved lead agent's ID.
	Agent string `json:"agent"`
	// AgentName is what its agent is called, for a task of a workshop
	// project.
	AgentName string `json:"agent_name,omitempty"`
	// AgentSessionID is the lead agent's native conversation ID, when known.
	AgentSessionID string `json:"agent_session_id,omitempty"`
	// OfflineQueueKey binds held follow-ups to this particular agent launch.
	OfflineQueueKey string `json:"offline_queue_key,omitempty"`
	// NativeChat enables the rich composer for a terminal-led work on this daemon.
	NativeChat bool `json:"native_chat,omitempty"`
	// Workshop is the work's stage, only in what a joined machine tells its
	// main; clients read GET /stages.
	Workshop *TaskStage `json:"workshop,omitempty"`
	Activity string     `json:"activity,omitempty"` // active/quiet, independent of lifecycle
	Status   string     `json:"status"`
	// StatusDetail says what a work needing input is waiting on ("asks
	// permission: Bash", "has a question for you"). Empty otherwise.
	StatusDetail string `json:"status_detail,omitempty"`
	Created      int64  `json:"created"`
	// ParentID is the work this one was spun off from, or "".
	ParentID string `json:"parent_id,omitempty"`
	// Handoff is what the parent work's agent passed on when it spun this
	// work off.
	Handoff string `json:"handoff,omitempty"`
	// TicketSpace is the Jira space the user asked a new work's ticket to
	// be made in, when the daemon can't make it itself (Jira through Claude's
	// Atlassian connector): the agent makes it, and links it.
	TicketSpace string `json:"ticket_space,omitempty"`
	// Completed is when the work was completed (unix seconds), or 0.
	Completed int64      `json:"completed,omitempty"`
	Tickets   []Ticket   `json:"tickets"`
	Repos     []WorkRepo `json:"repos"`
	// Attachments are images added to the work, oldest first.
	Attachments []Attachment `json:"attachments"`
	// LinkedPRs are existing pull requests linked to the work by their
	// address (any repo), beside the ones found from its branches.
	LinkedPRs []PR `json:"linked_prs,omitempty"`
	// Links are the docs the work produced or uses: Claude artifacts, wiki
	// pages, Google docs and other links, oldest first.
	Links []Link `json:"links"`
	// Error is the last problem refreshing the work's tickets or PRs.
	Error string `json:"error,omitempty"`
	// Approvals are the outward actions the work's agent asked for that
	// wait for the user's yes or no.
	Approvals []Approval `json:"approvals,omitempty"`
	// Node is the name of the joined machine a work runs on, set on the
	// main for another machine's works (their ids are "<node>:<id>").
	// Empty means this machine.
	Node string `json:"node,omitempty"`
	// Offline is set on another machine's work while that machine isn't
	// connected: what's shown is what it last said.
	Offline bool `json:"offline,omitempty"`
	// Pinned keeps the work at the top of the app's sidebar.
	Pinned bool `json:"pinned,omitempty"`
	// BuildBox is the build box the work's heavy commands run on; nil runs
	// them on this Mac.
	BuildBox *BuildBox `json:"build_box,omitempty"`
	// BuildsHere is the user's pick of this Mac for its heavy commands,
	// where every task otherwise gets a box of its own.
	BuildsHere bool `json:"builds_here,omitempty"`
	// Workflows counts the rules that are on and watch this work, and
	// WorkflowAsks are ask-first firings waiting for Run now or Skip.
	Workflows    int           `json:"workflows,omitempty"`
	WorkflowAsks []WorkflowRun `json:"workflow_asks,omitempty"`
	// Pair is the teammate pairing on the work, when one is.
	Pair *WorkPair `json:"pair,omitempty"`
	// Plain is set on a work whose agent isn't handed the work dir's repos
	// (Your Lasagna's Repos off when it was made).
	Plain bool `json:"plain,omitempty"`
	// Output is a work's output folder, in the user's Your Lasagna
	// folder, made the first time it saves something to keep. Completing
	// the work never removes it.
	Output string `json:"output,omitempty"`
	// MovingTo is the machine the work moves to once its agent's turn
	// ends: a move its agent asked for and the user approved.
	MovingTo string `json:"moving_to,omitempty"`
}

// BuildBox is where a work's heavy commands run: a cloud machine at a
// provider. Fallback says what happens when it can't be woken: "" fails
// the command with the reason, "local" runs it on this Mac.
type BuildBox struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	// Docker says the box was set up with Docker (set by the daemon from
	// the box's needs), so docker commands run there too.
	Docker bool `json:"docker,omitempty"`
}

// FallbackLocal runs a command on this Mac when its box can't wake.
const FallbackLocal = "local"

// BuildOwn, as a build box's provider with no id, puts a work back to a box
// of its own, made when it first needs one.
const BuildOwn = "own"

// BoxPrepare is what `lasagna box exec` needs to run a command on a work's
// box, from POST /works/{id}/box/prepare: the box (woken and synced), its
// ssh alias in Lasagna's config, and the remote directory for each local
// worktree. Local says to run on this Mac instead (the box couldn't wake
// and the work falls back), with Reason.
type BoxPrepare struct {
	Box       BuildBox          `json:"box"`
	SSHConfig string            `json:"ssh_config,omitempty"`
	Alias     string            `json:"alias,omitempty"`
	Dirs      map[string]string `json:"dirs,omitempty"`
	Local     bool              `json:"local,omitempty"`
	Reason    string            `json:"reason,omitempty"`
	// Run identifies this command until POST /works/{id}/box/done.
	Run string `json:"run,omitempty"`
}

// BoxLog is GET /works/{id}/box/log: a task's latest build-box command,
// whether it still runs, how it ended, and the end of its output.
type BoxLog struct {
	Command string `json:"command,omitempty"`
	Started int64  `json:"started,omitempty"`
	Ended   int64  `json:"ended,omitempty"`
	Exit    *int   `json:"exit,omitempty"`
	Running bool   `json:"running,omitempty"`
	Text    string `json:"text"`
}

// BoxDone is the body of POST /works/{id}/box/done.
type BoxDone struct {
	Run string `json:"run"`
}

// Read-only looks at a work's build box, the ops of POST /works/{id}/box/look.
const (
	BoxRead = "read"
	BoxFind = "find"
	BoxGrep = "grep"
)

// BoxLook is the body of POST /works/{id}/box/look: read a file, list
// files or search them on the work's build box, where build output stays.
// Path (a file for read, a folder for find and grep) is relative to one of
// the work's worktrees or an absolute path inside one; empty means all of
// them.
type BoxLook struct {
	Op      string `json:"op"`
	Path    string `json:"path,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Name    string `json:"name,omitempty"`
	Minutes int    `json:"changed_within_minutes,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Glob    string `json:"glob,omitempty"`
	Max     int    `json:"max,omitempty"`
}

// BoxLooked is what a look found (Text), or why it couldn't look (Error).
type BoxLooked struct {
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

// BoxPort is a port a box listens on, forwarded to Local on this Mac.
type BoxPort struct {
	Remote int `json:"remote"`
	Local  int `json:"local"`
}

// BoxSync is a box's sync for the works building on it.
type BoxSync struct {
	Works []string  `json:"works,omitempty"`
	Ports []BoxPort `json:"ports,omitempty"`
	// Health is each sync session's state; Busy counts commands running.
	Health []SyncHealth `json:"health,omitempty"`
	Busy   int          `json:"busy,omitempty"`
}

// SyncHealth is one sync session's state.
type SyncHealth struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Conflicts int    `json:"conflicts,omitempty"`
	Error     string `json:"error,omitempty"`
	Paused    bool   `json:"paused,omitempty"`
}

// RemoteSep joins a node's name and its work's id into the id the main
// knows that work by.
const RemoteSep = ":"

// Kinds of approval. Lasagna asks the user only about a repo's secrets
// now; the other kinds are cards in a work's chat: a move its agent made,
// and, from older versions, PRs and tickets the user approved.
const (
	ApprovalTicket = "ticket_create"
	ApprovalPR     = "pr_create"
	// ApprovalMove is a work's agent moving the work to another machine
	// (Machine).
	ApprovalMove = "work_move"
	// ApprovalSecrets is the main offering to copy a repo's git-crypt key
	// and .env files (Repo) to the machine (Machine) it was just cloned
	// on for the work.
	ApprovalSecrets = "repo_secrets"
)

// Approval is something held until the user says yes or no (a repo's
// secrets to copy), or, once answered, a card in the work's chat.
type Approval struct {
	ID      string `json:"id"`
	Work    string `json:"work"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"` // what will happen, in a line
	// Detail is what the UIs say the work waits on while this is held.
	Detail  string `json:"detail,omitempty"`
	Created int64  `json:"created"`
	// Repo and Title are a PR's repo and title (Draft for a draft PR);
	// Space and Title a ticket's Jira space and summary. The approval bar
	// and notifications name them.
	Repo  string `json:"repo,omitempty"`
	Space string `json:"space,omitempty"`
	Title string `json:"title,omitempty"`
	Draft bool   `json:"draft,omitempty"`
	// Machine is where a move (ApprovalMove) takes the work; its Title is
	// the agent's reason, if it gave one.
	Machine string `json:"machine,omitempty"`
	// Later says no call waits on it: on Approve, Lasagna does it itself.
	Later bool `json:"later,omitempty"`
	// State is pending until it is answered (ApprovalApproved and the
	// rest); Outcome says what happened then, with the PR's or ticket's
	// URL. An answered approval shows in the work's chat as a card.
	State   string `json:"state,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	URL     string `json:"url,omitempty"`
	Decided int64  `json:"decided,omitempty"`
}

// States of an approval.
const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDeclined = "declined"
	ApprovalFailed   = "failed" // approved, but doing it failed
)

// Decision is the user's answer to an approval.
type Decision struct {
	Approve bool `json:"approve"`
}

// NewPR is the app's Commit & PR: open a pull request from the work's
// branch of a repo.
type NewPR struct {
	Repo  string `json:"repo"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Draft bool   `json:"draft,omitempty"`
	// Commit, when given, commits every change in the worktree with this
	// message before pushing.
	Commit string `json:"commit,omitempty"`
}

// OpenedPR is the pull request a NewPR opened.
type OpenedPR struct {
	Repo string `json:"repo"`
	URL  string `json:"url"`
}

// Ticket is an issue linked to a work.
type Ticket struct {
	Key    string `json:"key"`
	How    string `json:"how"` // created or linked
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	URL    string `json:"url,omitempty"`
	// Checked is when the agent last reported the title and status (unix
	// seconds). Zero means Lasagna reads them from Jira itself, through
	// acli, and keeps them current.
	Checked int64 `json:"checked,omitempty"`
}

// How a ticket came to be linked.
const (
	TicketCreated = "created"
	TicketLinked  = "linked"
)

// WorkRepo is a repo a work touches: a worktree of it inside the work's
// folder, on the work's branch.
type WorkRepo struct {
	Name     string `json:"name"`
	Path     string `json:"path"` // the repo's main checkout
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	PRs      []PR   `json:"prs,omitempty"`
}

// PR is a pull request from a work's branch.
type PR struct {
	// Repo is owner/name, set on a PR linked to the work by its address
	// rather than found from one of the work's branches.
	Repo   string `json:"repo,omitempty"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // OPEN, MERGED, CLOSED
	Draft  bool   `json:"draft,omitempty"`
	URL    string `json:"url"`
	CI     string `json:"ci,omitempty"`     // passing, failing, pending, or empty
	Review string `json:"review,omitempty"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED
	// Comments counts the PR's comments and reviews, so new ones can be
	// told apart.
	Comments int `json:"comments,omitempty"`
	// Failing names the checks that failed, while CI is failing.
	Failing []string `json:"failing,omitempty"`
	// Base is the branch the PR merges into and Head its own branch, so
	// the apps can show a PR stacked on another as a stack.
	Base string `json:"base,omitempty"`
	Head string `json:"head,omitempty"`
	// Commit is the last commit on Head.
	Commit string `json:"commit,omitempty"`
	// Conflict says it can't merge into Base as it is.
	Conflict bool `json:"conflict,omitempty"`
}

// Attachment is an image added to a work, kept in its folder.
type Attachment struct {
	N    int    `json:"n"`
	Name string `json:"name"` // what the user called it
	Path string `json:"path"` // relative to the work's folder, e.g. attachments/1-shot.png
	Size int64  `json:"size"`
}

// Link is a doc a work produced or uses, shown beside its PRs.
type Link struct {
	N       int    `json:"n"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`   // artifact, wiki, doc or link
	Source  string `json:"source"` // auto, agent or user
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

// Kinds of link.
const (
	LinkArtifact = "artifact" // a Claude artifact
	LinkWiki     = "wiki"     // a Confluence page
	LinkDoc      = "doc"      // a Google doc, sheet or slides
	LinkOther    = "link"     // anything else
)

// Where a link came from: seen in a tool call of the agent, added by the
// agent with link_add, or added by the user.
const (
	SourceAuto  = "auto"
	SourceAgent = "agent"
	SourceUser  = "user"
)

// WorkServer is something a work's agent runs that serves a web address:
// named by the agent (server_add), or found listening in the work's
// processes. GET /works/{id}/servers lists them.
type WorkServer struct {
	// Optional display details from a work-owned listener, never the raw argv.
	Command string `json:"command,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	// Up is whether something answers at its address now.
	Up bool `json:"up"`
	// Detected marks one found listening, not named by the agent; it goes
	// when its process stops.
	Detected bool `json:"detected,omitempty"`
}

// AddServer is the body of POST /works/{id}/servers.
type AddServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// RenameLink is the body of PATCH /works/{id}/links/{n}: the user's name
// for a doc; empty goes back to its own.
type RenameLink struct {
	Title string `json:"title"`
}

// AddLink is the body of POST /works/{id}/links.
type AddLink struct {
	URL    string `json:"url"`
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind,omitempty"`   // empty: worked out from the URL
	Source string `json:"source,omitempty"` // empty: user
}

// CreateWork is the body of POST /works. Keys in the summary are linked; with
// none, JiraSpace (a Jira project key) gets a new ticket.
type CreateWork struct {
	TerminalMode string `json:"-"` // Launch hint forwarded by the main daemon.

	Summary   string `json:"summary"`
	JiraSpace string `json:"jira_space,omitempty"`
	// Agent selects the lead agent. Empty uses the machine's default.
	Agent string `json:"agent,omitempty"`
	// Command runs in the work's folder; empty means claude.
	Command string `json:"command,omitempty"`
	// Hold makes the work without starting its agent, so images can be
	// uploaded first and named in its first prompt. POST /works/{id}/start
	// starts it.
	Hold bool `json:"hold,omitempty"`
	// ParentID and Handoff spin the work off from another one.
	ParentID string `json:"parent_id,omitempty"`
	Handoff  string `json:"handoff,omitempty"`
	// Queue makes the work without starting it: it waits in the list of
	// works as queued until the user starts it.
	Queue bool `json:"queue,omitempty"`
	// CopyAttachments names images of the parent work to copy into this
	// one.
	CopyAttachments []string `json:"copy_attachments,omitempty"`
	// Node is the joined machine to run the work on, by name; empty means
	// this one. Only the main machine takes it.
	Node string `json:"node,omitempty"`
	// Area is the sidebar area the work starts in, by id; empty is
	// Unsorted.
	Area string `json:"area,omitempty"`
	// Priority is what the work starts at: now, next or later; empty is
	// the Backlog.
	Priority string `json:"priority,omitempty"`
	// Helpers turns brigade's other models on or off for this work; unset
	// takes the machine's default (GET /helpers).
	Helpers *bool `json:"helpers,omitempty"`
	// BuildBox sends the work's heavy commands to a build box from the
	// start.
	BuildBox *BuildBox `json:"build_box,omitempty"`
	// PlanMode starts the agent in plan mode: it shows a plan before
	// writing any code.
	PlanMode bool `json:"plan_mode,omitempty"`
	// Pair starts the work paired with this teammate (a login). Only this
	// machine's works can have a pair.
	Pair string `json:"pair,omitempty"`
	// Plain keeps the work dir's repos from the work's agent; unset
	// follows Your Lasagna's Repos switch.
	Plain *bool `json:"plain,omitempty"`
	// Workshop puts the work on the workshop board at Planning. Intake
	// sets it on the work it makes for an accepted task.
	Workshop bool `json:"workshop,omitempty"`
	// ReviewPlan, for a workshop work, has the agent stop in Needs you
	// with its plan before building.
	ReviewPlan bool `json:"review_plan,omitempty"`
	// Project, for a workshop work, gives it a room of its own from the
	// start: it plans PRs and proposes them before any is built.
	Project bool `json:"project,omitempty"`
	// Verifies is the project a workshop work is the verifier of. Only the
	// daemon makes those.
	Verifies string `json:"-"`
	// Team is what its agent is told of its name and its project's team.
	Team string `json:"-"`
}

// OutputFolder is POST /works/{id}/output: a plain work's output folder,
// made if it isn't yet. Name names it, and the work when it has no name
// yet; it is needed then.
type OutputFolder struct {
	Name string `json:"name,omitempty"`
}

// Patch is the body of PATCH /works/{id}.
type Patch struct {
	Summary string `json:"summary"`
	// Pinned, when given, pins or unpins the work. A body with only it
	// leaves the summary as it is.
	Pinned *bool `json:"pinned,omitempty"`
	// BuildBox, when given, moves the work's heavy commands to that box
	// (or, with an empty id, back to this Mac). A body with only it leaves
	// the summary as it is.
	BuildBox *BuildBox `json:"build_box,omitempty"`
}

// AddRepo is the body of POST /works/{id}/repos.
type AddRepo struct {
	Repo string `json:"repo"`
}

// LinkTicket is the body of POST /works/{id}/tickets.
type LinkTicket struct {
	Key string `json:"key"`
	// Title, Status and URL are what the agent read with its own Jira
	// tools. Without acli, Lasagna keeps them as given.
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	URL    string `json:"url,omitempty"`
}

// NativeReset marks an authoritative replacement page. A rewritten log
// can reuse the same session and byte offsets for entirely different rows.
type NativeReset struct {
	Session string `json:"session"`
	Cursor  string `json:"cursor"`
}

// Event is one message on GET /events. The first message is a snapshot.
// Clients skip types they don't know.
type Event struct {
	Type   string `json:"type"` // snapshot, created, updated, removed, status, chat, prompt
	Works  []Work `json:"works,omitempty"`
	Work   *Work  `json:"work,omitempty"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Items are a work's new or changed chat items, on a "chat" event.
	Items []ChatItem `json:"items,omitempty"`
	// NativeTurn reports the current native turn status on a "chat" event.
	NativeTurn  *NativeTurn  `json:"native_turn,omitempty"`
	NativeReset *NativeReset `json:"native_reset,omitempty"`
	// Prompt is the dialog a work's agent shows, on a "prompt" event; none
	// means the dialog is gone.
	Prompt *Prompt `json:"prompt,omitempty"`
	// BoxActivity is what a work's build box is doing for it, on a "box"
	// event.
	BoxActivity *BoxActivity `json:"box_activity,omitempty"`
	// Appearance is the machine's new look, on an "appearance" event. It
	// carries no themes; a client has them from GET /appearance.
	Appearance *Appearance `json:"appearance,omitempty"`
	// Use is the machine's new Your Lasagna setting, on a "use" event.
	Use *Use `json:"use,omitempty"`
	// Notice is what a workflow tells the user, on a "notify" event.
	Notice *Notice `json:"notice,omitempty"`
	// Workflows is the rules' new list, on a "workflows" event.
	Workflows *WorkflowList `json:"workflows,omitempty"`
	// Run is a workflow's firing, new or changed, on a "workflow" event.
	Run *WorkflowRun `json:"run,omitempty"`
	// Teammates is the teammates' new list, on a "teammates" event.
	Teammates *TeammateList `json:"teammates,omitempty"`
	// Pair is a work's pairing, new or changed, on a "pair" event.
	Pair *Pairing `json:"pair,omitempty"`
	// Delivery is a message Lasagna sends the agent, new or changed, on a
	// "delivery" event.
	Delivery *Delivery `json:"delivery,omitempty"`
	// Areas is the sidebar's areas and where each work is, on an "areas"
	// event and the snapshot.
	Areas *Areas `json:"areas,omitempty"`
	// Stages is every task's place on the workshop board, on a "stages"
	// event and the snapshot.
	Stages *TaskStages `json:"stages,omitempty"`
	Setups *Setups     `json:"setups,omitempty"`
	// Intakes is every task sent to intake, on an "intakes" event and in
	// the snapshot.
	Intakes  *Intakes  `json:"intakes,omitempty"`
	Projects *Projects `json:"projects,omitempty"`
	// Voice is the machine's speech-to-text setup, on a "voice" event.
	Voice *Voice `json:"voice,omitempty"`
}

// Kinds of chat item.
const (
	ChatUser      = "user"
	ChatAssistant = "assistant"
	ChatTools     = "tools"
	ChatQuestion  = "question"
	ChatNote      = "note"
	// ChatApproved is one of Lasagna's approvals once answered after the
	// agent's call stopped waiting, or approved by the user's setting.
	ChatApproved = "approved"
	// ChatWithdrawn was a queued message taken back from Claude's queue:
	// edited, or sent as a turn of its own, which comes as a message of
	// its own. Clients show nothing for it.
	ChatWithdrawn = "withdrawn"
)

// ChatItem is one entry of a work's chat, read from its agent's transcript.
// Its id is the uuid of the transcript line it starts at; an item that
// grows (a group of tool calls) keeps its id, so clients replace it.
type ChatItem struct {
	Inquiries []NativeInquiry `json:"-"`
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	At        string          `json:"at"`
	// Text is a user message or a note; Images counts the user's images.
	Text   string `json:"text,omitempty"`
	Images int    `json:"images,omitempty"`
	// Markdown is an assistant message.
	Markdown  string         `json:"markdown,omitempty"`
	Artifacts []ChatArtifact `json:"artifacts,omitempty"`
	// TookMS and Calls are a group of tool calls, from the first call to
	// the last result.
	TookMS int64      `json:"took_ms,omitempty"`
	Calls  []ChatCall `json:"calls,omitempty"`
	// Prompt, Options, Multi and Answered are a question Claude asked.
	Prompt   string   `json:"prompt,omitempty"`
	Options  []string `json:"options,omitempty"`
	Multi    bool     `json:"multi,omitempty"`
	Answered bool     `json:"answered,omitempty"`
	// Truncated says the item was cut to fit MaxChatItem.
	Truncated bool `json:"truncated,omitempty"`
	// Workflow is a workflow's firing, on a workflow item.
	Workflow *WorkflowRun `json:"workflow,omitempty"`
	// PreReview is a pre-review as a teammate, on a prereview item.
	PreReview *PreReview `json:"prereview,omitempty"`
	// Pair is a question to a teammate and their answer, on a pair item.
	Pair *PairItem `json:"pair,omitempty"`
	// Approved is an answered approval, on an approved item.
	Approved *Approval `json:"approved,omitempty"`
	// Queue is ChatQueued on a user message Claude hasn't taken yet, and
	// empty once it took it.
	Queue string `json:"queue,omitempty"`
}

// ChatQueued is a user message's Queue while Claude holds it.
const ChatQueued = "queued"

// MaxChatItem is the most one chat item takes, in bytes of JSON.
const MaxChatItem = 64 << 10

// PresentArtifact registers one finished file or web address in this work.
type PresentArtifact struct {
	Path  string `json:"path,omitempty"`
	URL   string `json:"url,omitempty"`
	Title string `json:"title,omitempty"`
}

// ChatArtifact identifies an offered file or a link. Links have no file bytes.
type ChatArtifact struct {
	Title         string `json:"title,omitempty"`
	URL           string `json:"url,omitempty"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContentType   string `json:"content_type"`
	Size          int64  `json:"size"`
	Revision      int    `json:"revision,omitempty"`
	SavedAt       string `json:"saved_at,omitempty"`
	SavedOnly     bool   `json:"saved_only,omitempty"`
	SourceSession string `json:"source_session,omitempty"`
	SaveError     string `json:"save_error,omitempty"`
}

// MarshalJSON writes a question's multi and answered even when false.
func (c ChatItem) MarshalJSON() ([]byte, error) {
	type plain ChatItem
	if c.Kind != ChatQuestion {
		return json.Marshal(plain(c))
	}
	return json.Marshal(struct {
		plain
		Multi    bool `json:"multi"`
		Answered bool `json:"answered"`
	}{plain(c), c.Multi, c.Answered})
}

// ChatCall is one tool call in a group: the tool, its main input cut to a
// line, and whether it succeeded. Running is set while its result hasn't
// come.
type ChatCall struct {
	Presentation     *PresentArtifact `json:"-"`
	PresentedVersion *ChatArtifact    `json:"-"`
	// ArtifactPath is the saved path from a structured generation result.
	// The daemon resolves it against the work before offering a download.
	ArtifactPath string         `json:"-"`
	Artifacts    []ChatArtifact `json:"artifacts,omitempty"`
	// ActivityAlias joins a runtime task event to its tool call during replay.
	ActivityAlias string `json:"-"`
	// ActivityInputID joins separately recorded tool arguments to a call.
	ActivityInputID string   `json:"-"`
	Background      bool     `json:"background,omitempty"`
	ExitCode        *int     `json:"exit_code,omitempty"`
	Detail          string   `json:"detail,omitempty"`
	Links           []string `json:"links,omitempty"`
	Tool            string   `json:"tool"`
	Summary         string   `json:"summary"`
	OK              bool     `json:"ok"`
	Running         bool     `json:"running,omitempty"`
	// At is when the call was made, so a running call can show how long
	// it has run.
	At string `json:"at,omitempty"`
	// Path, Added and Removed are a file edit's file and its lines added
	// and removed.
	Path    string `json:"path,omitempty"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	// Agent is the subagent a Task or Agent call started, read from its
	// own transcript.
	Agent *ChatAgent `json:"agent,omitempty"`
	// Helper is a run a brigade helper (another model in its own CLI) did
	// for the agent.
	Helper *ChatHelper `json:"helper,omitempty"`
	// ID is the call's id in the transcript.
	ID string `json:"id,omitempty"`
	// Box is the build box a routed command ran on. The transcript keeps
	// the command as Claude wrote it, not as Lasagna rewrote it, so this
	// comes from the daemon's own record of what it routed.
	Box string `json:"box,omitempty"`
	// Local is why a heavy command ran on this Mac instead of the work's
	// box (it also ran git, say), when that was the case.
	Local string `json:"local,omitempty"`
}

// BoxActivity is what a work's build box is doing for it now, sent as a
// "box" event: how many of its commands run there, and whether the box is
// being woken for one.
type BoxActivity struct {
	Box     string `json:"box"`
	Running int    `json:"running"`
	Waking  bool   `json:"waking,omitempty"`
}

// ChatHelper is one brigade run: the helper it ran on (e.g. sol), the
// harness and model that ran it, its task and, once it ended, how and
// with what reply. Running is set until it ended.
type ChatHelper struct {
	Name    string `json:"name"`
	Run     string `json:"run,omitempty"`
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	Task    string `json:"task,omitempty"`
	// Status is how it ended: done, failed, limited or cancelled.
	Status  string `json:"status,omitempty"`
	Reply   string `json:"reply,omitempty"`
	TookMS  int64  `json:"took_ms,omitempty"`
	Running bool   `json:"running,omitempty"`
}

// Helpers is GET /helpers: the other models a work's agent can hand tasks
// to through brigade on this machine. Tools says which CLIs are here and
// logged in, Roster is brigade's agents, and Enabled and Allowed are the
// machine's setting (POST /helpers changes them).
type Helpers struct {
	Tools   []HelperTool  `json:"tools"`
	Roster  []HelperAgent `json:"roster"`
	Enabled bool          `json:"enabled"`
	// Allowed are the helpers works may use; empty means all of them.
	Allowed []string `json:"allowed"`
	// Ready says helpers are on and brigade is here: a new work gets them.
	Ready bool   `json:"ready"`
	Error string `json:"error,omitempty"`
}

// HelperTool is one CLI helpers need: whether it is installed, and
// whether it is logged in when that can be told cheaply (LoggedIn is nil
// when it can't).
type HelperTool struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Installed bool   `json:"installed"`
	LoggedIn  *bool  `json:"logged_in,omitempty"`
	Path      string `json:"path,omitempty"`
	// Version is what the CLI says it is, where Lasagna asks (brigade), and
	// Outdated says it is older than Lasagna needs.
	Version  string `json:"version,omitempty"`
	Outdated bool   `json:"outdated,omitempty"`
	// Latest is brigade's newest release, when the daemon has looked it
	// up and the installed version can be read.
	Latest *HelperLatest `json:"latest,omitempty"`
}

// HelperLatest is a CLI's newest release and how to update to it.
type HelperLatest struct {
	// Version is the newest release, like "0.20.0".
	Version string `json:"version"`
	// Newer says it is newer than the installed version.
	Newer bool `json:"newer"`
	// Notes are the release notes of every release after the installed
	// version up to Version, newest first.
	Notes []HelperReleaseNote `json:"notes,omitempty"`
	URL   string              `json:"url,omitempty"`
	// Method is how the CLI was installed: mise, cargo or manual.
	Method string `json:"method"`
	// Command updates it; Auto says POST /helpers/brigade/update runs it.
	// Without Auto the command is only shown, to copy.
	Command string `json:"command"`
	Auto    bool   `json:"auto"`
	// Checked is when the daemon last looked, in Unix seconds.
	Checked int64 `json:"checked,omitempty"`
}

// HelperReleaseNote is one release's notes.
type HelperReleaseNote struct {
	Version string `json:"version"`
	Body    string `json:"body"`
}

// HelperUpdate is POST /helpers/brigade/update: what ran and how it went.
// Ran is false when Lasagna doesn't know how brigade was installed; then
// Command is the one to run by hand.
type HelperUpdate struct {
	Ran     bool   `json:"ran"`
	From    string `json:"from,omitempty"`
	Version string `json:"version,omitempty"`
	Command string `json:"command,omitempty"`
	// Error says why it failed, with Output the end of the command's
	// output.
	Error   string  `json:"error,omitempty"`
	Output  string  `json:"output,omitempty"`
	Helpers Helpers `json:"helpers"`
}

// HelperAgent is one agent of brigade's roster, as `brigade agents --json`
// gives it: its name, what it is and is best for, the CLI and model of its
// first route, and whether a run would start now (Free) or what holds it.
type HelperAgent struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	BestFor     string `json:"best_for,omitempty"`
	Harness     string `json:"harness,omitempty"`
	Product     string `json:"product,omitempty"`
	Model       string `json:"model,omitempty"`
	Free        bool   `json:"free"`
	State       string `json:"state,omitempty"`
	// Running is how many runs it has going now.
	Running int `json:"running,omitempty"`
	// CostPerTask is brigade's benchmark estimate in US dollars, 0 when
	// unknown.
	CostPerTask float64 `json:"cost_per_task,omitempty"`
	// Status sums up whether a run could start now: ready, busy, limited,
	// not_installed (its CLI isn't here) or not_signed_in (its CLI is
	// logged out). Detail says more for busy and limited.
	Status string `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Helper statuses.
const (
	HelperReady        = "ready"
	HelperBusy         = "busy"
	HelperLimited      = "limited"
	HelperNotInstalled = "not_installed"
	HelperNotSignedIn  = "not_signed_in"
)

// Appearance is GET /appearance: the machine's appearance mode (system,
// light or dark) and theme id, and every built-in theme, resolved.
type Appearance struct {
	Mode   string        `json:"mode"`
	Theme  string        `json:"theme"`
	Themes []theme.Theme `json:"themes,omitempty"`
}

// The ways of using Lasagna that Settings > Your Lasagna offers.
const (
	UseEveryday  = "everyday"
	UseDeveloper = "developer"
	// UseWorkshop is Developer with the workshop board: agents pick up
	// tasks, decide and build, and stop only for what they can't get past.
	UseWorkshop = "workshop"
)

// Use is GET /use, Settings > Your Lasagna: the mode, the switches for
// what the apps show (the mode's preset with the user's changes), and
// what new works start with. Every UI on the machine reads it and follows
// a "use" event.
type Use struct {
	Mode string  `json:"mode"`
	Show UseShow `json:"show"`
	// Custom is set when a switch differs from the mode's preset.
	Custom bool `json:"custom"`
	// Folder is the parent of each work's standalone output directory.
	Folder         string `json:"folder"`
	FolderOverride bool   `json:"folder_override,omitempty"`
	// Kinds are the kinds of work New work suggests.
	Kinds []WorkKind `json:"kinds"`
	// CodeFolder is where your code lives: where Lasagna looks for repos
	// and clones new ones. Works' agents can read it.
	CodeFolder string `json:"code_folder"`
	// Ask is what the apps ask when they open: UseAskMode (first run:
	// Everyday work or Developer), UseAskCode (Developer without a code
	// folder), or nothing.
	Ask string `json:"ask,omitempty"`
	// CodeSuggest is a likely code folder to offer while none is set: the
	// first of ~/code, ~/src, ~/Developer and ~/Projects that exists.
	CodeSuggest string `json:"code_suggest,omitempty"`
}

// What the apps ask when they open (Use.Ask).
const (
	UseAskMode = "mode"
	UseAskCode = "code"
)

// UseShow is what the apps show. A part that is off still shows on a work
// that has it (a PR card on a work with a PR). Repos off also starts new
// works in a plain folder, without the work dir's repos.
type UseShow struct {
	Results  bool `json:"results"`
	Repos    bool `json:"repos"`
	Changes  bool `json:"changes"`
	PRs      bool `json:"prs"`
	Branches bool `json:"branches"`
	Terminal bool `json:"terminal"`
}

// WorkKind is a kind of work New work suggests: its label, and how the
// summary starts when it is picked.
type WorkKind struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

// SetUse is PUT /use. Mode picks a mode and resets the switches to its
// preset; Show sets the switches; Folder sets where works without repos
// start ("" for the default). An absent field is left as it is.
type SetUse struct {
	Mode   string   `json:"mode,omitempty"`
	Show   *UseShow `json:"show,omitempty"`
	Folder *string  `json:"folder,omitempty"`
	// CodeFolder must be a folder that exists; "" clears it.
	CodeFolder *string `json:"code_folder,omitempty"`
}

// SetAppearance is PUT /appearance; an empty field is left as it is.
type SetAppearance struct {
	Mode  string `json:"mode,omitempty"`
	Theme string `json:"theme,omitempty"`
}

// SetHelpers is POST /helpers.
type SetHelpers struct {
	Enabled bool     `json:"enabled"`
	Allowed []string `json:"allowed"`
}

// ChatAgent is a subagent's run: its type and task, its tool calls (the
// latest MaxAgentCalls, with More saying how many came before), and how
// long it ran. Running is set until it finished.
type ChatAgent struct {
	Type        string     `json:"type,omitempty"`
	Description string     `json:"description,omitempty"`
	Calls       []ChatCall `json:"calls"`
	More        int        `json:"more,omitempty"`
	TookMS      int64      `json:"took_ms,omitempty"`
	Running     bool       `json:"running,omitempty"`
}

// MaxAgentCalls is the most of a subagent's calls a chat item carries.
const MaxAgentCalls = 50

// AgentState is GET /works/{id}/mode: the model the agent last answered
// with (from its transcript) and Claude Code's permission mode as its
// screen shows it: "default", "accept-edits", "plan", "auto" or
// "bypass". Either is empty when it can't be read.
type AgentState struct {
	Model string `json:"model,omitempty"`
	Mode  string `json:"mode,omitempty"`
}

// Permission modes, as GET /works/{id}/mode gives them.
const (
	ModeDefault     = "default"
	ModeAcceptEdits = "accept-edits"
	ModePlan        = "plan"
	ModeAuto        = "auto"
	ModeBypass      = "bypass"
)

// Diff is GET /works/{id}/diff: each of the work's repos with a worktree,
// against the branch it started from.
type Diff struct {
	Repos []RepoDiff `json:"repos"`
}

// RepoDiff is one repo's changes: everything on the work's branch since it
// left Base, committed or not, and new files git doesn't track yet.
// Uncommitted counts the files not committed, and Unpushed the commits
// not pushed. Truncated says files or lines were left out to keep the
// answer small.
type RepoDiff struct {
	Repo        string     `json:"repo"`
	Branch      string     `json:"branch,omitempty"`
	Base        string     `json:"base,omitempty"`
	Files       []FileDiff `json:"files"`
	Added       int        `json:"added"`
	Removed     int        `json:"removed"`
	Uncommitted int        `json:"uncommitted"`
	Unpushed    int        `json:"unpushed"`
	Truncated   bool       `json:"truncated,omitempty"`
	Error       string     `json:"error,omitempty"`
}

// FileDiff is one file's changes. Status is added, modified, deleted or
// renamed (From is then its old path).
type FileDiff struct {
	Path      string     `json:"path"`
	From      string     `json:"from,omitempty"`
	Status    string     `json:"status"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Binary    bool       `json:"binary,omitempty"`
	Hunks     []DiffHunk `json:"hunks"`
	Truncated bool       `json:"truncated,omitempty"`
}

// DiffHunk is one @@ section of a file's diff. Each line starts with "+",
// "-" or " ".
type DiffHunk struct {
	Header   string   `json:"header"`
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	Lines    []string `json:"lines"`
}

// QueuedMessage is an unsent native follow-up and its cancellation receipt.
type QueuedMessage struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Text    string `json:"text"`
}

// ChatPage is GET /works/{id}/chat: items oldest first, and the cursor that
// pages further back (empty when there is nothing older).
type ChatPage struct {
	Outbox     []QueuedMessage `json:"outbox,omitempty"`
	Items      []ChatItem      `json:"items"`
	Cursor     string          `json:"cursor"`
	NativeTurn *NativeTurn     `json:"native_turn,omitempty"`
}

// NativeTurn is the turn status for one native chat session.
type NativeTurn struct {
	Session string `json:"session"`
	Working bool   `json:"working"`
}

// Kinds of prompt.
const (
	PromptPermission = "permission"
	PromptQuestion   = "question"
	// PromptPlan is Claude Code's plan approval: Input is the plan as the
	// screen shows it, Options the ways to approve, and Other the row
	// that takes feedback to keep planning.
	PromptPlan = "plan"
)

// PlanReadyDetail is the status detail of a work whose agent presented a
// plan and waits for its approval.
const PlanReadyDetail = "plan ready"

// StuckDetail is the status detail of a work whose agent sits at a pop-up
// Lasagna can't read while a message waits for it.
const StuckDetail = "stuck on a pop-up in its terminal"

// SignedOutDetail is the status detail of a work whose agent's login ran
// out on its machine.
const SignedOutDetail = "signed out: run /login in its terminal"

// AskedDetail starts the status detail of a work whose agent ended its turn
// with a question, which follows it.
const AskedDetail = "asked: "

// The status details of an idle work whose agent isn't just finished: it
// goes on once what it runs in the background is done, or its last turn
// answered the user.
const (
	BackgroundDetail = "working in the background"
	RepliedDetail    = "replied to you"
)

// Prompt is a dialog Claude Code shows in a work's agent pane and waits on:
// a permission dialog or a question. Seen identifies the dialog as shown;
// answering it gives Seen back, so a dialog that changed meanwhile isn't
// answered blind. An empty Prompt means there is none.
type Prompt struct {
	Kind    string         `json:"kind,omitempty"`
	Tool    string         `json:"tool,omitempty"`
	Input   string         `json:"input,omitempty"`
	Prompt  string         `json:"prompt,omitempty"`
	Options []PromptOption `json:"options,omitempty"`
	Multi   bool           `json:"multi,omitempty"`
	// Other is the key of a question's row that takes a typed answer.
	Other string `json:"other,omitempty"`
	// Subagent is the subagent that asked, when it wasn't the lead agent.
	Subagent string `json:"subagent,omitempty"`
	Seen     string `json:"seen,omitempty"`
}

// MarshalJSON writes a question's multi even when false.
func (p Prompt) MarshalJSON() ([]byte, error) {
	type plain Prompt
	if p.Kind != PromptQuestion {
		return json.Marshal(plain(p))
	}
	return json.Marshal(struct {
		plain
		Multi bool `json:"multi"`
	}{plain(p), p.Multi})
}

// PromptOption is one choice of a dialog: the key that picks it and its
// label. Checked is a ticked option of a multi-select question.
type PromptOption struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Checked     bool   `json:"checked,omitempty"`
}

// Answer is the body of POST /works/{id}/prompt: the Seen of the dialog
// answered, and either the option to choose (for a multi-select question,
// every option to tick, comma-separated) or text to type in reply.
type Answer struct {
	Seen   string `json:"seen"`
	Choose string `json:"choose,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Resize is the text message a client sends on an attach stream.
type Resize struct {
	Type string `json:"type"` // "resize"
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// Hook is what `lasagna hook` posts for one Claude Code hook event.
type Hook struct {
	LaunchID string         `json:"launch_id,omitempty"`
	Work     string         `json:"work"`
	Event    string         `json:"event"`
	Payload  map[string]any `json:"payload,omitempty"`
}

// Guard is what the PreToolUse guard hook asks the daemon about one tool
// call of a work's agent.
type Guard struct {
	Work  string         `json:"work"`
	Tool  string         `json:"tool"`
	Input map[string]any `json:"input,omitempty"`
	// Cwd is the agent's working directory when it made the call.
	Cwd string `json:"cwd,omitempty"`
	// ToolUseID is the call's id in the transcript, so where it ran can be
	// shown on it in the chat.
	ToolUseID string `json:"tool_use_id,omitempty"`
}

// GuardDecision is the daemon's answer. Deny with a reason, or nothing to
// say (empty Decision), which leaves the call to Claude's own permissions.
type GuardDecision struct {
	Decision string `json:"decision,omitempty"` // "deny" or ""
	Reason   string `json:"reason,omitempty"`
	// UpdatedInput, when set, replaces the tool call's input before it runs
	// (a heavy command rewritten to run on the work's build box). Claude's
	// own permissions still decide the changed call.
	UpdatedInput map[string]any `json:"updated_input,omitempty"`
	// Context is added to Claude's context with the tool result: where the
	// command ran and why.
	Context string `json:"context,omitempty"`
}

// Unsaved is work in a repo's worktree that completing would lose:
// uncommitted changes, or commits no remote and no other branch has.
type Unsaved struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Reason string `json:"reason"`
}

// Complete is the body of POST /works/{id}/complete. Discard says to throw
// away unsaved work rather than refuse.
type Complete struct {
	Discard bool `json:"discard,omitempty"`
	// Trash names files in the work's output folder to move to the Trash
	// once it is completed. Everything else there is kept.
	Trash []string `json:"trash,omitempty"`
}

// OutputFile is one entry of a work's output folder, from GET
// /works/{id}/output/files.
type OutputFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Dir      bool   `json:"dir,omitempty"`
}

// CompleteRefused is the 409 answer when a work holds unsaved work.
type CompleteRefused struct {
	Unsaved []Unsaved `json:"unsaved"`
}

// WebStatus is GET /web: whether the web UI is served to other devices,
// and the links that sign a browser in. The links hold the token.
type WebStatus struct {
	Enabled bool `json:"enabled"`
	// Listening is the address it is served on, when it is.
	Listening string `json:"listening,omitempty"`
	// URLLocal works from this machine; URLNetwork from your other
	// devices that can reach it.
	URLLocal   string `json:"url_local"`
	URLNetwork string `json:"url_network,omitempty"`
	// Addresses are this machine's addresses another device may reach it
	// on, each with its link: web.host first when set, then the network
	// interfaces. Only while it is served.
	Addresses []WebAddress `json:"addresses,omitempty"`
	// Error is why it isn't served although it is on.
	Error string `json:"error,omitempty"`
}

// WebAddress is one address the web UI is served on for other devices.
type WebAddress struct {
	// Interface is the network interface (en0), or "web.host" for the
	// configured host.
	Interface string `json:"interface"`
	Host      string `json:"host"`
	// URL is the sign-in link on this address, with the token.
	URL string `json:"url"`
}

// URL is the link to give a browser: the network one when it is served.
func (s WebStatus) URL() string {
	if s.URLNetwork != "" {
		return s.URLNetwork
	}
	return s.URLLocal
}

// SetWeb is POST /web.
type SetWeb struct {
	Enabled bool `json:"enabled"`
}

// Node is a second machine joined to this one: it runs its own works and
// keeps a connection open to this daemon. GET /nodes lists them.
type Node struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Version   string `json:"version,omitempty"`
	// LastSeen is when it was last connected (Unix seconds), and Created
	// when it joined.
	LastSeen int64 `json:"last_seen,omitempty"`
	Created  int64 `json:"created"`
	// Warning is set when its version differs from this daemon's.
	Warning string `json:"warning,omitempty"`
	// Logins are its logins that have run out, as it last said, such as
	// "claude logged out": its agents use its own.
	Logins []string `json:"logins,omitempty"`
	// Features are what it said it can do when it connected (NodeInfo).
	Features []string `json:"features,omitempty"`
	// Behind says it runs an older release than this machine, or than
	// the latest release this machine knows of.
	Behind bool `json:"behind,omitempty"`
	// Update is an update started from here, under way or just ended.
	Update *NodeUpdate `json:"update,omitempty"`
	// Legacy says it joined before node connections were encrypted: it
	// still connects over plain HTTP with its token until it joins again.
	Legacy bool `json:"legacy,omitempty"`
}

// HasFeature reports whether a connected node said it can do f.
func (n Node) HasFeature(f string) bool {
	for _, x := range n.Features {
		if x == f {
			return true
		}
	}
	return false
}

// MoveWork is POST /works/{id}/move: the machine to move the work to, by
// name (this machine's own name, or a joined one's).
type MoveWork struct {
	Machine string `json:"machine"`
	// Replace lets the move replace a branch of the same name that the
	// target has with commits never pushed: its tip is kept on a local
	// backup branch first.
	Replace bool `json:"replace,omitempty"`
}

// BranchConflict is a branch the target of a move already has, with
// commits that origin doesn't: the move stops for it unless it may
// replace the branch.
type BranchConflict struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	// Unpushed is how many commits it has that origin doesn't, and Log
	// the one-line log of the newest of them (up to 5).
	Unpushed int      `json:"unpushed"`
	Log      []string `json:"log,omitempty"`
	// Worktree is where it's checked out there, if anywhere.
	Worktree string `json:"worktree,omitempty"`
	// Blocker says why it can't be replaced either (the worktree has
	// uncommitted changes, or a work there still uses it).
	Blocker string `json:"blocker,omitempty"`
}

// MoveCheck is POST /works/{id}/move/check, and a node's answer to
// "work.move.check": what would stop a move to Machine before anything
// is pushed or made.
type MoveCheck struct {
	Machine   string           `json:"machine"`
	Conflicts []BranchConflict `json:"conflicts,omitempty"`
	// Missing are the work's repos the machine doesn't have (sent by a
	// machine with FeatureAgentMove; an older one doesn't say).
	Missing []string `json:"missing,omitempty"`
}

// AgentMove is POST /works/{id}/move/agent: a work's agent asks to move
// its own work to the machine named, for a reason. Empty Machine lists the
// machines it could go to. On a joined machine it goes to the main as the
// "work.move.ask" request, with ID set to the work's id there.
type AgentMove struct {
	ID      string `json:"id,omitempty"`
	Machine string `json:"machine,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// AgentMoved is the answer to AgentMove: what to tell the agent.
type AgentMoved struct {
	Say string `json:"say"`
}

// MoveCheckRequest is the "work.move.check" request: the moving work's
// repos and branches.
type MoveCheckRequest struct {
	Repos []MoveRepo `json:"repos"`
}

// BranchBackup is a branch a move replaced, and the local branch its old
// tip was kept on.
type BranchBackup struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Backup string `json:"backup"`
}

// Moved is the answer to a move: the work where it went (its fields at
// the top level, as a Work), and the backups made of branches it replaced.
type Moved struct {
	Work
	Backups []BranchBackup `json:"backups,omitempty"`
	// Cloned are the repos the target cloned for the work.
	Cloned []string `json:"cloned,omitempty"`
}

// MoveBundle is what moves with a work from one machine to another: what
// it is, the branches its repos are on (pushed before it leaves), its
// build box, and its CLAUDE.md, which the moved work's note is built from.
type MoveBundle struct {
	TerminalMode string `json:"terminal_mode,omitempty"`

	ID        string     `json:"id"`
	From      string     `json:"from"`
	Summary   string     `json:"summary"`
	Agent     string     `json:"agent,omitempty"`
	Tickets   []Ticket   `json:"tickets,omitempty"`
	Links     []Link     `json:"links,omitempty"`
	LinkedPRs []PR       `json:"linked_prs,omitempty"`
	Pinned    bool       `json:"pinned,omitempty"`
	BuildBox  *BuildBox  `json:"build_box,omitempty"`
	Repos     []MoveRepo `json:"repos,omitempty"`
	ClaudeMD  string     `json:"claude_md,omitempty"`
	Folder    string     `json:"folder,omitempty"`
	// Queued says it was never started: it waits there too.
	Queued bool `json:"queued,omitempty"`
	// Handoff and Stage are a workshop task's brief and place on the board.
	Handoff string     `json:"handoff,omitempty"`
	Stage   *TaskStage `json:"stage,omitempty"`
	// Team is what its agent is told of its name and its project's team.
	Team string `json:"team,omitempty"`
	// Verifies is the project it is the verifier of, whose plan stays on
	// the main.
	Verifies string `json:"verifies,omitempty"`
	// Replace: branches the target has with unpushed commits are
	// replaced, their tips kept on backup branches (MoveWork.Replace).
	Replace bool `json:"replace,omitempty"`
}

// MoveRepo is one of a moving work's repos: its branch, and where its
// worktree was.
type MoveRepo struct {
	Name     string `json:"name"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree,omitempty"`
	// Origin is where a machine without the repo clones it from.
	Origin string `json:"origin,omitempty"`
}

// MoveDone is the "work.move.done" request: the work that moved, and the
// machine and id it has now.
type MoveDone struct {
	ID string `json:"id"`
	To string `json:"to"`
}

// NodeInvite is POST /nodes/invite: a one-time code another machine joins
// with, and the command to run there.
type NodeInvite struct {
	// Code is CODE.PIN: the one-time code and the pin (SHA-256) of this
	// machine's node certificate authority, which the joining machine
	// checks this machine's certificate against.
	Code    string `json:"code"`
	Main    string `json:"main"`
	Command string `json:"command"`
	Expires int64  `json:"expires"`
	// Warning says when the address only works from this machine.
	Warning string `json:"warning,omitempty"`
}

// MakeInvite is the optional body of POST /nodes/invite. Name ties the
// invite to the machine that will join with it: only such an invite lets
// a machine join under the name of one that has already joined (the same
// machine joining again). Without it, the name must be new.
type MakeInvite struct {
	Name string `json:"name,omitempty"`
}

// NodeJoin is POST /nodes/join, sent by a joining machine's daemon.
type NodeJoin struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// CSR is the node's certificate request (PEM): the main answers with
	// a client certificate for its key.
	CSR string `json:"csr,omitempty"`
}

// NodeJoined is the answer to NodeJoin: the node's id, its token and its
// client certificate (PEM) for /nodes/connect.
type NodeJoined struct {
	NodeID string `json:"node_id"`
	Token  string `json:"token"`
	Cert   string `json:"cert,omitempty"`
}

// NodeRenew is POST /nodes/renew: a node asks for a new certificate for a
// new key, over a connection its current certificate signs in. The answer
// is a NodeJoined with Cert.
type NodeRenew struct {
	CSR string `json:"csr"`
}

// NodeMsg is one message on a node's connection, either way: a request
// (with an id), its response (same id, Error when it failed) or an event.
type NodeMsg struct {
	ID     string          `json:"id,omitempty"`
	Type   string          `json:"type"` // req, res, event
	Method string          `json:"method,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// NodeInfo is a node's answer to "info", and the body of its "hello".
type NodeInfo struct {
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	Version  string `json:"version"`
	Works    int    `json:"works"`
	// Logins are its logins that have run out ("claude logged out", "gh
	// logged out"). Sent with its hello and again in a "logins" event
	// whenever it checks.
	Logins []string `json:"logins,omitempty"`
	// Features are the requests it knows beyond the first ones
	// (FeatureUpdate, FeatureMove). A node from before them sends none.
	Features []string `json:"features,omitempty"`
	// UpdateNote is what its last `lasagna update` said, sent with the hello
	// after a recent one (such as the Mac app's update notice).
	UpdateNote string `json:"update_note,omitempty"`
}

// Node features.
const (
	// FeatureUpdate: the "update" request runs the node's own `lasagna
	// update`.
	FeatureUpdate = "update"
	// FeatureMove: the "work.move.*" requests move a work to or from it.
	FeatureMove = "move"
	// FeatureTakes: the main may get teammates' takes on its works, and
	// write their "Who will review this" (PUT /works/{id}/reviewers-note).
	FeatureTakes = "takes"
	// FeatureMoveReplace: "work.move.check" says which branches would stop
	// a move to it, and "work.move.in" may replace them.
	FeatureMoveReplace = "move-replace"
	// FeatureAgentMove: "work.move.check" says which repos the machine
	// lacks (MoveCheck.Missing).
	FeatureAgentMove = "agent-move"
	// FeatureCloneRepos: "work.move.in" clones the repos the machine
	// lacks, and it takes a repo's secrets at /works/{id}/repo-secrets.
	FeatureCloneRepos = "clone-repos"
	// FeatureWorkshop: it keeps the workshop stages of its own works, says
	// them with its works (Work.Workshop), and the main changes them there.
	FeatureWorkshop = "workshop"
	// FeatureVerifier: a project's verifier can run on it.
	FeatureVerifier = "verifier"
	// FeatureAgentNames: a task moved to it brings what its agent is told
	// of its name (MoveBundle.Team).
	FeatureAgentNames = "agent-names"
)

// NodeUpdate is an update of a joined machine started from the main: its
// State, the version it ran when it began (From) and, once it's back, the
// version it came back on (To) with what the update said (Note).
type NodeUpdate struct {
	State   string `json:"state"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Note    string `json:"note,omitempty"`
	Error   string `json:"error,omitempty"`
	Started int64  `json:"started,omitempty"`
}

// NodeUpdate states. Unsupported is a node too old to be updated from the
// main: it's updated on that machine.
const (
	NodeUpdating    = "updating"
	NodeRestarting  = "restarting"
	NodeUpdated     = "updated"
	NodeUpdateFail  = "failed"
	NodeUnsupported = "unsupported"
)

// ClaudeLoggedOut is the login problem a node reports when its Claude Code
// isn't signed in, so its agents can't work.
const ClaudeLoggedOut = "claude logged out"

// RemoteStatus is GET /remote on a machine that joined another: which main
// it joined and whether it is connected.
type RemoteStatus struct {
	Main      string `json:"main,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

// JoinMain is POST /remote: join the main machine at Main with an invite
// code.
type JoinMain struct {
	Main string `json:"main"`
	// Code is the invite as the main prints it: the one-time code and the
	// pin of the main's certificate authority, CODE.PIN.
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
	// Socket is a unix socket that reaches the main, tried before Main: a
	// cloud machine's tunnel or relay in its own 0700 folder.
	Socket string `json:"socket,omitempty"`
}

// NodeCount is "connected/total" for the joined nodes, as the UIs show
// it, or empty when there are none.
func NodeCount(nodes []Node) string {
	if len(nodes) == 0 {
		return ""
	}
	on := 0
	for _, n := range nodes {
		if n.Connected {
			on++
		}
	}
	count := fmt.Sprintf("%d/%d", on, len(nodes))
	for _, n := range nodes {
		if n.Connected && len(n.Logins) > 0 {
			// A login ran out there: `lasagna node ls` says which.
			return count + " !"
		}
	}
	return count
}

// NodeHTTP is the body of the "http" request the main sends a node: one of
// the node's own API calls about its works, made for the main's UI. The
// node serves only an allow-list of them.
type NodeHTTP struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Query       string `json:"query,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Body        []byte `json:"body,omitempty"`
}

// NodeHTTPRes is the node's answer to a NodeHTTP.
type NodeHTTPRes struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type,omitempty"`
	FileName    string `json:"file_name,omitempty"`
	Body        []byte `json:"body,omitempty"`
}

// TermMsg is a request about a terminal stream on a node's connection:
// term.open (ID is the node's work id), term.input (Data), term.fit (Cols,
// Rows), term.unfit, term.scroll (Lines, negative for back), term.live
// (stop looking back) and term.close. The node sends the frames back as
// "term.frame" events with Stream and Frame, and "term.end" with Reason.
// A node from before term.scroll answers "unknown method", and its
// terminal doesn't scroll.
type TermMsg struct {
	Stream string          `json:"stream"`
	ID     string          `json:"id,omitempty"`
	Data   string          `json:"data,omitempty"`
	Cols   int             `json:"cols,omitempty"`
	Rows   int             `json:"rows,omitempty"`
	Lines  int             `json:"lines,omitempty"`
	Frame  json.RawMessage `json:"frame,omitempty"`
	Reason string          `json:"reason,omitempty"`
}

// Command is a slash command a work's agent knows: Claude Code's own, a
// custom command or skill (the user's or the project's), or a plugin's.
// Interactive ones open a screen of their own in Claude's terminal.
type Command struct {
	InsertText  string `json:"insert_text,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Interactive bool   `json:"interactive,omitempty"`
}

// Machine is one machine Lasagna can run works on, with how busy it is.
// GET /machines lists this machine first, then each joined one.
type Machine struct {
	Name string `json:"name"`
	// Kind is KindLasagna (a Mac or server running Lasagna, with Claude
	// and agents: this one and joined ones) or KindBuild (a build box:
	// compute only, running a work's commands).
	Kind    string `json:"kind"`
	Version string `json:"version,omitempty"`
	// This is the machine answering the request.
	This   bool `json:"this,omitempty"`
	Online bool `json:"online"`
	// LastSeen is when a joined machine was last connected (Unix seconds).
	LastSeen int64 `json:"last_seen,omitempty"`
	// Stats is nil for a machine that is offline or too old to say.
	Stats *MachineStats `json:"stats,omitempty"`
	// Cloud is set for a cloud machine: one Lasagna made at a provider.
	Cloud *CloudBox `json:"cloud,omitempty"`
}

// Kinds of machine.
const (
	KindLasagna = "lasagna"
	KindBuild   = "build"
)

// MachineStats is GET /machine: how much a machine has and uses, and how
// many more agents it has room for.
type MachineStats struct {
	Name    string  `json:"name"`
	Version string  `json:"version"`
	OS      string  `json:"os"`
	Cores   int     `json:"cores"`
	Load1   float64 `json:"load1"`
	Load5   float64 `json:"load5"`
	// Memory in bytes. Pressure is the OS's own reading where it has one:
	// normal, warn or critical.
	MemTotal    uint64 `json:"mem_total"`
	MemUsed     uint64 `json:"mem_used"`
	MemPressure string `json:"mem_pressure,omitempty"`
	// Disk is the volume holding Lasagna's home.
	DiskFree  uint64   `json:"disk_free"`
	DiskTotal uint64   `json:"disk_total"`
	Battery   *Battery `json:"battery,omitempty"`
	// Works on this machine.
	Works   int `json:"works"`
	Working int `json:"working"`
	Waiting int `json:"waiting"`
	// The agents' footprint: claude processes and their total memory.
	Agents   int    `json:"agents"`
	AgentMem uint64 `json:"agent_mem"`
	// Room is about how many more agents fit, and RoomReason what limits
	// it when it is low.
	Room       int    `json:"room"`
	RoomReason string `json:"room_reason,omitempty"`
	// Claude is the Claude Code its agents run, and what's wrong with how
	// it's installed. A daemon from before it leaves it out.
	Claude *ClaudeInstall `json:"claude,omitempty"`
}

// ClaudeInstall is the Claude Code a machine's daemon launches: its
// absolute path and version, and the problems found with it (a second
// install with another version, macOS's quarantine flag), each with how to
// fix it.
type ClaudeInstall struct {
	Path    string        `json:"path,omitempty"`
	Version string        `json:"version,omitempty"`
	Issues  []ClaudeIssue `json:"issues,omitempty"`
}

// ClaudeIssue is one problem with a machine's Claude Code, and its fix.
type ClaudeIssue struct {
	Problem string `json:"problem"`
	Fix     string `json:"fix"`
}

// Battery is a machine's battery, when it has one.
type Battery struct {
	OnBattery bool `json:"on_battery"`
	Percent   int  `json:"percent"`
}

// Provider is GET /providers: a cloud provider Lasagna can make machines
// at. The key itself is never sent back, only where it comes from.
type Provider struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Configured says a key is set; Source is "file" (saved in Settings)
	// or "env" (DAYTONA_API_KEY and the like, which wins), or "profile"
	// for AWS, which signs in through a profile in ~/.aws.
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"`
	// OK says the provider accepted the key when last checked; Error is
	// its answer when it didn't.
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Account names who the key acts as, as the provider says it.
	Account string `json:"account,omitempty"`
	// The largest machine the account may make, when the provider says.
	MaxVCPU      int `json:"max_vcpu,omitempty"`
	MaxMemoryGiB int `json:"max_memory_gib,omitempty"`
	// Prices, in US dollars an hour, for the estimate.
	PricePerVCPU   float64 `json:"price_per_vcpu"`
	PricePerGiBMem float64 `json:"price_per_gib_mem"`
	// Disk is billed while a machine is stopped too: per GiB-hour past the
	// free part. 0 when the provider's disk price is unknown.
	PricePerGiBDisk float64 `json:"price_per_gib_disk,omitempty"`
	FreeDiskGiB     int     `json:"free_disk_gib,omitempty"`
	// KeyURL is where to get a key.
	KeyURL string `json:"key_url,omitempty"`
	// Profile and Region are an AWS provider's chosen profile (Source is
	// "profile"); NeedsSignIn says the profile requires browser sign-in.
	Profile     string `json:"profile,omitempty"`
	Region      string `json:"region,omitempty"`
	NeedsSignIn bool   `json:"needs_sign_in,omitempty"`
}

// AWSSettings is PUT /providers/aws: the profile Lasagna signs in with
// and where and how it makes machines. No AWS secret is ever in it.
type AWSSettings struct {
	Profile string `json:"profile"`
	// Region is empty for the profile's own (or us-east-1).
	Region string `json:"region,omitempty"`
	// SubnetID is empty for a default subnet of the default VPC.
	SubnetID string `json:"subnet_id,omitempty"`
	// AMI is empty for the latest Debian 13.
	AMI string `json:"ami,omitempty"`
	// Arch is amd64 (default) or arm64.
	Arch string `json:"arch,omitempty"`
	// SSM reaches machines through Session Manager instead of port 22
	// (the permission check turns it on whenever it can work);
	// InstanceProfile is the role they run with for it (empty: Lasagna's
	// own lasagna-ssm, made when it's missing).
	SSM             bool   `json:"ssm,omitempty"`
	InstanceProfile string `json:"instance_profile,omitempty"`
	// SSHUser is the image's login; empty is Debian's admin.
	SSHUser string `json:"ssh_user,omitempty"`
	// Tags go on everything Lasagna makes (a company's required tags).
	Tags map[string]string `json:"tags,omitempty"`
}

// AWS profile kinds.
const (
	AWSKindSSO     = "sso"
	AWSKindLogin   = "login"
	AWSKindKeys    = "keys"
	AWSKindRole    = "role"
	AWSKindProcess = "process"
	AWSKindUnknown = "unknown"
)

// AWSProfile is GET /providers/aws/profiles: one profile from ~/.aws.
type AWSProfile struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Region string `json:"region,omitempty"`
	// SSO: the session and role.
	SSOSession string `json:"sso_session,omitempty"`
	SSORole    string `json:"sso_role,omitempty"`
	// Browser sign-in cache status. Expires is in Unix seconds.
	SignedIn bool  `json:"signed_in,omitempty"`
	Expires  int64 `json:"expires,omitempty"`
	// Role: its name and the profile it's assumed through.
	RoleName string `json:"role_name,omitempty"`
	Through  string `json:"through,omitempty"`
}

// AWSSignIn is POST /providers/aws/signin: run the AWS CLI's browser
// sign-in command for a profile.
type AWSSignIn struct {
	Profile string `json:"profile"`
}

// AWSSignInStarted is its answer: the CLI's first lines, which carry the
// URL and code to use when no browser opens.
type AWSSignInStarted struct {
	Started bool   `json:"started"`
	Output  string `json:"output,omitempty"`
}

// AWSSSOSetup is POST /providers/aws/sso: write an sso-session and a
// profile using it to ~/.aws/config.
type AWSSSOSetup struct {
	Profile   string `json:"profile"`
	Session   string `json:"session,omitempty"`
	StartURL  string `json:"start_url"`
	SSORegion string `json:"sso_region"`
	AccountID string `json:"account_id"`
	RoleName  string `json:"role_name"`
	Region    string `json:"region,omitempty"`
}

// AWSKeys is POST /providers/aws/keys: access keys, written as the
// lasagna profile to ~/.aws/credentials. They're never kept by Lasagna
// or sent back.
type AWSKeys struct {
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	SessionToken    string `json:"session_token,omitempty"`
	Region          string `json:"region,omitempty"`
}

// AWSIdentity is POST /providers/aws/check: who a profile acts as. The
// account ID is shortened (1234…7890).
type AWSIdentity struct {
	Account   string `json:"account"`
	Alias     string `json:"alias,omitempty"`
	Principal string `json:"principal,omitempty"`
	Region    string `json:"region"`
}

// AWS permission check outcomes.
const (
	PermOK      = "ok"
	PermBlocked = "blocked"
	PermWarn    = "warn"
)

// AWSPerm is one step of the permission check.
type AWSPerm struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// AWSPermReport is POST /providers/aws/perms: what the profile may do,
// the tags its organisation seems to require, whether to use Session
// Manager, and the IAM policy listing exactly the actions Lasagna uses.
type AWSPermReport struct {
	Perms        []AWSPerm `json:"perms"`
	RequiredTags []string  `json:"required_tags,omitempty"`
	UseSSM       bool      `json:"use_ssm,omitempty"`
	Policy       string    `json:"policy"`
}

// AWSVPC is GET /providers/aws/networks: a VPC and its subnets.
type AWSVPC struct {
	ID      string      `json:"id"`
	Name    string      `json:"name,omitempty"`
	CIDR    string      `json:"cidr"`
	Default bool        `json:"default,omitempty"`
	Subnets []AWSSubnet `json:"subnets"`
}

// AWSSubnet is a subnet; Public says it gives instances a public IP.
type AWSSubnet struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Zone    string `json:"zone"`
	CIDR    string `json:"cidr"`
	Public  bool   `json:"public,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// SetProviderKey is POST /providers/{name}.
type SetProviderKey struct {
	Key string `json:"key"`
}

// Need is one thing a cloud machine needs to build the chosen repos: a
// tool (node, java, go, python, pnpm, gradle...) or a service (postgres,
// redis, mysql), the version pinned if any, and the files that said so.
type Need struct {
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Version string   `json:"version,omitempty"`
	From    []string `json:"from,omitempty"`
}

// WantsDocker says the needs include Docker on the box.
func WantsDocker(needs []Need) bool {
	for _, n := range needs {
		if n.Kind == "docker" {
			return true
		}
	}
	return false
}

// ScanResult is GET /machines/scan: what the repos need, and the machine
// size the scan suggests and why.
type ScanResult struct {
	Needs     []Need `json:"needs"`
	VCPU      int    `json:"vcpu"`
	MemoryGiB int    `json:"memory_gib"`
	Why       string `json:"why"`
}

// BoxCommands is GET /build-box/commands: which commands run on a work's
// build box. Defaults are Lasagna's own, each on unless turned off; Extra
// is what the person added; MacOnly always stays on the Mac (docker goes to
// a box that runs Docker).
type BoxCommands struct {
	Defaults []BoxCommand `json:"defaults"`
	Extra    []string     `json:"extra"`
	MacOnly  []string     `json:"mac_only"`
	// EveryTask gives every task a build box of its own when it first runs
	// one of these, and never runs them on this Mac instead.
	EveryTask bool `json:"every_task"`
}

// BoxCommand is one of Lasagna's own heavy commands: its program, the
// subcommands that count (none: every use), and whether it's on.
type BoxCommand struct {
	Name        string   `json:"name"`
	Subcommands []string `json:"subcommands,omitempty"`
	On          bool     `json:"on"`
}

// SetBoxCommands is POST /build-box/commands: the defaults turned off and
// the commands added. Both empty is the defaults.
type SetBoxCommands struct {
	Off   []string `json:"off"`
	Extra []string `json:"extra"`
	// EveryTask turns a box for every task on or off; nil leaves it.
	EveryTask *bool `json:"every_task,omitempty"`
}

// ResizeBox is POST /machines/cloud/{provider}/{id}/resize: the size the
// box's replacement gets.
type ResizeBox struct {
	VCPU      int `json:"vcpu"`
	MemoryGiB int `json:"memory_gib"`
}

// BoxResize is a resize under way, or the last one that failed. A provider
// can't resize a box, so a new one of the new size is made with the same
// repos, needs, Docker and auto-stop; once it's ready the works building on
// the old one move to it, and the old one is deleted. A failure leaves the
// old box and its works as they were.
type BoxResize struct {
	State     string `json:"state"`
	VCPU      int    `json:"vcpu"`
	MemoryGiB int    `json:"memory_gib"`
	// NewID and NewName are the replacement, once it's made; Step is its
	// install's current step.
	NewID   string `json:"new_id,omitempty"`
	NewName string `json:"new_name,omitempty"`
	Step    string `json:"step,omitempty"`
	Error   string `json:"error,omitempty"`
	Started int64  `json:"started,omitempty"`
}

// Resize states.
const (
	ResizeCreating   = "creating"
	ResizeInstalling = "installing"
	ResizeMoving     = "moving"
	ResizeDeleting   = "deleting"
	ResizeFailed     = "failed"
)

// NewMachine is POST /machines/new: a cloud machine to make.
type NewMachine struct {
	Provider        string   `json:"provider"`
	Name            string   `json:"name"`
	Repos           []string `json:"repos"`
	Needs           []Need   `json:"needs"`
	VCPU            int      `json:"vcpu"`
	MemoryGiB       int      `json:"memory_gib"`
	AutoStopMinutes int      `json:"auto_stop_minutes"`
}

// Cloud machine states, as Lasagna reports them.
const (
	CloudStarting = "starting"
	CloudRunning  = "running"
	CloudStopping = "stopping"
	CloudStopped  = "stopped"
	CloudFailed   = "failed"
	CloudDeleting = "deleting"
)

// Phases of a new cloud machine coming up.
const (
	PhaseCreating   = "creating"
	PhaseInstalling = "installing tools"
	PhaseReady      = "ready"
	PhaseFailed     = "failed"
	// PhaseUnconfirmed is a running box whose install Lasagna can't vouch
	// for (made by an older daemon, or not by this one): Re-run setup.
	PhaseUnconfirmed = "setup not confirmed"
)

// Actions under way on a cloud machine.
const (
	PendingStarting = "starting"
	PendingStopping = "stopping"
	PendingDeleting = "deleting"
)

// CloudBox is a cloud machine: where it is, how big, what it costs, and how
// far it is with coming up.
type CloudBox struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	State    string `json:"state"`
	Phase    string `json:"phase,omitempty"`
	// SetupStep is the install's current step while installing ("3/6
	// installing java 21"), and Versions what it found once ready.
	SetupStep string `json:"setup_step,omitempty"`
	Versions  string `json:"versions,omitempty"`
	// Pending is an action under way (starting, stopping, deleting) since
	// PendingSince; ActionError the last action's failure.
	Pending      string   `json:"pending,omitempty"`
	PendingSince int64    `json:"pending_since,omitempty"`
	ActionError  string   `json:"action_error,omitempty"`
	VCPU         int      `json:"vcpu"`
	MemoryGiB    int      `json:"memory_gib"`
	DiskGiB      int      `json:"disk_gib"`
	Repos        []string `json:"repos,omitempty"`
	// PricePerHour is the estimate while it runs and StoppedPerHour while
	// it's stopped (its disk). CostSoFar is its disk since it was made plus
	// the current run's CPU and memory.
	PricePerHour    float64 `json:"price_per_hour"`
	StoppedPerHour  float64 `json:"stopped_per_hour"`
	CostSoFar       float64 `json:"cost_so_far"`
	AutoStopMinutes int     `json:"auto_stop_minutes,omitempty"`
	CreatedAt       int64   `json:"created_at,omitempty"`
	StartedAt       int64   `json:"started_at,omitempty"`
	Error           string  `json:"error,omitempty"`
	// LogTail is the end of the first-boot install's output, when it
	// failed.
	LogTail string `json:"log_tail,omitempty"`
	// Sync is the works building on it, their sync's health and the ports
	// forwarded from it.
	Sync *BoxSync `json:"sync,omitempty"`
	// Resize is a resize under way, or the last one that failed.
	Resize *BoxResize `json:"resize,omitempty"`
	// Role is RoleMachine for a Lasagna machine (agents run there: it's
	// listed with the Lasagna machines) and RoleBuild otherwise. A machine
	// made from a build box still builds for its works.
	Role string `json:"role,omitempty"`
	// Asleep is a machine Lasagna let sleep (stopped) until it has work.
	Asleep bool `json:"asleep,omitempty"`
	// Machine is a Lasagna machine's stages, connection and sign-ins.
	Machine *MachineSetup `json:"machine,omitempty"`
}

// UpdateStatus is GET /updates: this machine's version, the newest one on
// its channel, and what the UIs should do about it.
type UpdateStatus struct {
	Current string `json:"current"`
	// Latest is the newest release on the channel when it is newer than
	// Current, else "". Notes, URL, Name, Prerelease and Published
	// describe it.
	Latest     string `json:"latest,omitempty"`
	Name       string `json:"name,omitempty"`
	Notes      string `json:"notes,omitempty"`
	URL        string `json:"url,omitempty"`
	Prerelease bool   `json:"prerelease,omitempty"`
	Published  string `json:"published,omitempty"`
	// Checked is when the releases were last looked up (Unix seconds),
	// and CheckError why that lookup failed.
	Checked    int64  `json:"checked,omitempty"`
	CheckError string `json:"check_error,omitempty"`
	// Prompt says the update window should open by itself for Latest:
	// once per version, not while skipped or snoozed.
	Prompt bool `json:"prompt,omitempty"`
	// Notice says the one-line "vX is out" notices show Latest.
	Notice       bool   `json:"notice,omitempty"`
	Skipped      string `json:"skipped,omitempty"`
	SnoozedUntil int64  `json:"snoozed_until,omitempty"`
	// Staged is Latest when it is downloaded and checked, ready to
	// install with a restart; Downloading while that is under way.
	Staged      string `json:"staged,omitempty"`
	Downloading bool   `json:"downloading,omitempty"`
	// Previous is the version an update replaced, kept to go back to.
	Previous string         `json:"previous,omitempty"`
	Settings UpdateSettings `json:"settings"`
}

// UpdateSettings is Settings > General > Updates, and PUT /updates (unset
// fields are left as they are).
type UpdateSettings struct {
	AutoCheck   *bool  `json:"auto_check,omitempty"`
	AutoInstall *bool  `json:"auto_install,omitempty"`
	Channel     string `json:"channel,omitempty"`
}

// UpdateAnswer is POST /updates/answer: skip, later or shown, for a
// version.
type UpdateAnswer struct {
	Action  string `json:"action"`
	Version string `json:"version"`
}
