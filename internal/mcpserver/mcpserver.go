// Package mcpserver is `lasagna mcp`: the tools a work's lead agent uses to
// see and grow its work. It runs over stdio, one per agent, and talks to the
// node daemon for the work named in $LASAGNA_WORK.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Backend is the part of the daemon's API the tools use.
type Backend interface {
	Get(id string) (api.Work, error)
	ReposForWork(id string) ([]work.RepoRef, error)
	SetSummary(id, summary string) (api.Work, error)
	OutputFolder(id, name string) (api.Work, error)
	AddServer(id, name, url string) ([]api.WorkServer, error)
	AddRepo(id, repo string) (api.Work, error)
	RemoveServer(id, key string) ([]api.WorkServer, error)
	LinkTicket(id string, req api.LinkTicket) (api.Work, error)
	AddLink(id string, req api.AddLink) (api.Work, error)
	PresentArtifact(id string, req api.PresentArtifact) (api.ChatArtifact, error)
	LinkPR(id, url string) (api.Work, error)
	Create(req api.CreateWork) (api.Work, error)
	List() ([]api.Work, error)
	BoxLook(id string, req api.BoxLook) (api.BoxLooked, error)
	AskTeammate(id string, req api.AskPair) (api.PairItem, error)
	AgentMove(id string, req api.AgentMove) (api.AgentMoved, error)
	ControlStep(id string, req api.ControlAction) (api.ControlObservation, error)
	SetStage(id, stage string) (api.TaskStages, error)
	SetNeeds(id string, req api.SetNeeds) (api.TaskStages, error)
	SetHandoff(id string, req api.SetHandoff) (api.TaskStages, error)
	SetSetup(req api.SetRepoSetup) (api.Setups, error)
	MessageSubtask(id string, req api.MessageSubtask) (api.Project, error)
	SetPlan(id string, req api.SetPlan) (api.Project, error)
	SetTrial(id string, req api.SetTrial) (api.Project, error)
	SetPhaseChecks(id string, req api.SetPhaseChecks) (api.Project, error)
	PhaseTested(id string, req api.PhaseTested) (api.Project, error)
	RetireSubtasks(id string, req api.RetireSubtasks) (api.Project, error)
	AddSubtask(id string, req api.AddSubtask) (api.Project, error)
	ProposePRs(id string, req api.ProposePRs) (api.Project, error)
	ChangePlan(id string, req api.ChangePlan) (api.Project, error)
	ProjectOf(id string) (api.Project, error)
	FindTasks(tickets []string, query string) ([]api.FoundTask, error)
}

// View is what work_get returns: the work with paths made absolute, its
// worktrees and the shared checkouts available for read-only inspection.
type View struct {
	ID           string          `json:"id"`
	YourName     string          `json:"your_name,omitempty"`
	Summary      string          `json:"summary"`
	Folder       string          `json:"folder"`
	Tickets      []api.Ticket    `json:"tickets"`
	Repos        []api.WorkRepo  `json:"repos"`
	Attachments  []AttachmentRef `json:"attachments"`
	Links        []api.Link      `json:"links"`
	LinkedPRs    []api.PR        `json:"linked_prs"`
	Parent       *Related        `json:"parent,omitempty"`
	Children     []Related       `json:"children"`
	WorkdirRepos []work.RepoRef  `json:"workdir_repos"`
	Note         string          `json:"note"`
}

// Related is a work this one was spun off from, or spun off.
type Related struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
}

// AttachmentRef is one image, with the absolute path to read it from.
type AttachmentRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func view(w api.Work, repos []work.RepoRef) View {
	v := View{ID: w.ID, YourName: w.AgentName, Summary: w.Summary, Folder: w.Folder, Tickets: w.Tickets, Repos: w.Repos, Links: w.Links, LinkedPRs: w.LinkedPRs, WorkdirRepos: repos,
		Note: "Each repo in `repos` is this work's worktree, on its branch: edit and run git there. The `workdir_repos` are the main checkouts: read them freely; the first edit to one makes its worktree here."}
	if w.Agent != "" && w.Agent != "claude" {
		v.Note = "The `workdir_repos` are shared checkouts for read-only inspection. Call `repo_add` with the full GitHub repo or PR URL when available (even if unlisted), otherwise the local repo name, before editing or running Git commands that write, and use the returned worktree. If the tool fails, pause repository edits and report the problem."
	}
	for _, a := range w.Attachments {
		v.Attachments = append(v.Attachments, AttachmentRef{Name: a.Name, Path: filepath.Join(w.Folder, a.Path)})
	}
	if v.Tickets == nil {
		v.Tickets = []api.Ticket{}
	}
	if v.Repos == nil {
		v.Repos = []api.WorkRepo{}
	}
	if v.Attachments == nil {
		v.Attachments = []AttachmentRef{}
	}
	if v.Links == nil {
		v.Links = []api.Link{}
	}
	if v.LinkedPRs == nil {
		v.LinkedPRs = []api.PR{}
	}
	v.Children = []Related{}
	return v
}

func result(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

// briefTrial leaves the earlier runs of a project's phases out of what an
// agent reads: the trial says how each check last went.
func briefTrial(p api.Project) api.Project {
	if p.Trial == nil {
		return p
	}
	t := *p.Trial
	t.Phases = slices.Clone(t.Phases)
	for i := range t.Phases {
		t.Phases[i].Runs, t.Phases[i].Retest = nil, nil
	}
	p.Trial = &t
	return p
}

// projectResult is a project as its agents read it, its team by name.
func projectResult(p api.Project) (*mcp.CallToolResult, any, error) {
	note := ""
	if len(p.Team) > 0 {
		note = "team is this project's agents: call them by name, also to the user. Names are only for inside Lasagna, never in a commit, branch, PR or ticket."
	}
	return result(struct {
		api.Project
		Note string `json:"team_note,omitempty"`
	}{briefTrial(p), note})
}

type empty struct{}

type stageIn struct {
	Stage string `json:"stage" jsonschema:"planning, queued, building, verified, testing or done"`
}

type needsIn struct {
	Kind    string   `json:"kind,omitempty" jsonschema:"setup, plan, blocked or live; leave it out once you're past it"`
	Reason  string   `json:"reason,omitempty" jsonschema:"what you need, in one sentence the user can act on"`
	Then    string   `json:"then,omitempty" jsonschema:"what you do once they've answered, in one short sentence"`
	Options []string `json:"options,omitempty" jsonschema:"for a question with short answers: up to three, each a few words the user picks with one click, your pick first"`
	Repo    string   `json:"repo,omitempty" jsonschema:"for kind setup: the repo the setup is for"`
	Check   string   `json:"check,omitempty" jsonschema:"for kind setup: tests, ci, stack, data, logins, device or preview"`
}

type setupIn struct {
	Repo  string `json:"repo" jsonschema:"the repo's name, as in the work's repos"`
	Check string `json:"check" jsonschema:"tests, ci, stack, data, logins, device or preview"`
	State string `json:"state" jsonschema:"ready (agents use it), draft (you made it and it waits on the user), missing, or na (the repo doesn't need it)"`
	Note  string `json:"note,omitempty" jsonschema:"how agents run it; for draft or missing, the one thing left for the user"`
}

type planIn struct {
	Plan       string `json:"plan" jsonschema:"a few lines of markdown: the goal, and what is out of scope. The steps and phases are not written here: they are drawn from prs_propose"`
	Summary    string `json:"summary,omitempty" jsonschema:"what the project is, in one or two plain sentences; leave out to keep the last one"`
	OutOfScope string `json:"out_of_scope,omitempty" jsonschema:"what it leaves out, in one line; leave out to keep the last one"`
}

type tryIn struct {
	Apps     []tryApp `json:"apps" jsonschema:"what to open, the main one first"`
	Includes []string `json:"includes,omitempty" jsonschema:"keys of the project's PRs that are in it"`
	LeftOut  string   `json:"left_out,omitempty" jsonschema:"what isn't in it, or doesn't work locally, and why, in a sentence or two"`
}

type phaseChecksIn struct {
	Phase  string     `json:"phase,omitempty" jsonschema:"the phase's key; leave out when the plan has no phases"`
	Checks []tryCheck `json:"checks" jsonschema:"what to check, in the order to do it"`
}

type phaseTestedIn struct {
	Phase   string     `json:"phase,omitempty" jsonschema:"the phase's key; leave out when the plan has no phases"`
	Results []testedIn `json:"results,omitempty" jsonschema:"how each check of the phase went; when testing again, a check that worked before and wasn't done again may be left out; not with live"`
	Note    string     `json:"note,omitempty" jsonschema:"anything the results don't say, in a sentence or two; with live, what you saw"`
	Live    bool       `json:"live,omitempty" jsonschema:"this is the look at a merged phase, live"`
	Works   bool       `json:"works,omitempty" jsonschema:"with live: it is live and does what the phase is for"`
}

type testedIn struct {
	Key       string   `json:"key" jsonschema:"the check"`
	Works     bool     `json:"works" jsonschema:"true only if you saw it work; false with not_tested"`
	Saw       string   `json:"saw" jsonschema:"what you saw, in a sentence; when it doesn't work, also what you did and what should have happened; with not_tested, why it couldn't be tried and what it waits for"`
	Proof     []string `json:"proof,omitempty" jsonschema:"paths of the pictures you took of it, in this task's folder"`
	Again     bool     `json:"again,omitempty" jsonschema:"the user has ticked this one, and a change since may have broken it: they do it again"`
	NotTested bool     `json:"not_tested,omitempty" jsonschema:"it couldn't be tried yet (a build, a login or a device is missing), which isn't something that doesn't work; the phase doesn't pass until it's tested"`
}

type tryApp struct {
	Name   string `json:"name" jsonschema:"what it is, in a few words"`
	URL    string `json:"url" jsonschema:"the address to open, such as http://127.0.0.1:5207/"`
	SignIn string `json:"sign_in,omitempty" jsonschema:"how to get in: the test account and its password or code"`
}

type tryCheck struct {
	Key    string `json:"key" jsonschema:"a short key; keep it when you call this again, so a check that worked stays ticked. Give it a new key when it has to be checked again"`
	Title  string `json:"title" jsonschema:"what is being checked, in under ten words"`
	How    string `json:"how,omitempty" jsonschema:"what to do, in one to three short steps"`
	Expect string `json:"expect,omitempty" jsonschema:"what they should see when it works"`
}

type retireIn struct {
	Keys []string `json:"keys" jsonschema:"the subtasks to take off the plan, by key or by their agent's name"`
	By   string   `json:"by,omitempty" jsonschema:"the subtask that replaces them, by key; the ones that built on them build on it instead"`
	Why  string   `json:"why,omitempty" jsonschema:"why, in a few words, for the user"`
	Undo bool     `json:"undo,omitempty" jsonschema:"put them back on the plan instead"`
}

func (in tryIn) request() api.SetTrial {
	req := api.SetTrial{Includes: in.Includes, LeftOut: in.LeftOut}
	for _, a := range in.Apps {
		req.Apps = append(req.Apps, api.TrialApp(a))
	}
	return req
}

func (in phaseChecksIn) request() api.SetPhaseChecks {
	req := api.SetPhaseChecks{Phase: in.Phase}
	for _, c := range in.Checks {
		req.Checks = append(req.Checks, api.TrialCheck{Key: c.Key, Title: c.Title, How: c.How, Expect: c.Expect})
	}
	return req
}

func (in phaseTestedIn) request() api.PhaseTested {
	req := api.PhaseTested{Phase: in.Phase, Note: in.Note, Live: in.Live, Works: in.Works}
	for _, r := range in.Results {
		req.Results = append(req.Results, api.CheckTested(r))
	}
	return req
}

type subtaskIn struct {
	Key       string   `json:"key" jsonschema:"a short key unique in this project, such as the ticket key (B2B-123) or s1"`
	Title     string   `json:"title" jsonschema:"one line, shown on its card"`
	Short     string   `json:"short,omitempty" jsonschema:"its name on the drawing, at most 24 characters: what the user gets, in two to five plain words, no codes or tool names"`
	Brief     string   `json:"brief,omitempty" jsonschema:"for a new subtask: what its fresh agent builds, done when, how to check it, where (repos, files), and the decisions already made; it starts from this alone"`
	Repos     []string `json:"repos,omitempty" jsonschema:"the repos it works in, by name"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of subtasks (added before this one) it needs first; it starts once each is ready for testing, or linked"`
	Heavy     bool     `json:"heavy,omitempty" jsonschema:"true when it runs heavy builds or test suites (Gradle, big test runs): Lasagna gives it a cloud build box while it builds"`
	Link      bool     `json:"link,omitempty" jsonschema:"true to record work already under way (a task of the user's, a PR) as this subtask instead of building it"`
	WorkID    string   `json:"work_id,omitempty" jsonschema:"with link: the id of the task already doing it, from tasks_find"`
	PR        string   `json:"pr,omitempty" jsonschema:"with link: the PR already doing it"`
	Why       string   `json:"why,omitempty" jsonschema:"with depends_on: in a few words, what it needs from those before it can start"`
	Phase     string   `json:"phase,omitempty" jsonschema:"key of the phase it goes live in; needed when the plan has phases"`
	What      string   `json:"what,omitempty" jsonschema:"for the user, who approves the plan by this: what happens in this step, in two to four plain sentences, no jargon"`
	Check     string   `json:"check,omitempty" jsonschema:"for the user: how you will know it works, in a sentence or two"`
	Risk      string   `json:"risk,omitempty" jsonschema:"for the user: what could go wrong and how it is undone, in a sentence or two; say so when it can't be undone"`
}

type phaseIn struct {
	Key      string   `json:"key" jsonschema:"a short key, such as p1"`
	Title    string   `json:"title" jsonschema:"what the user gets, in two to five plain words; no codes, tool names or 'phase 2'"`
	Goal     string   `json:"goal" jsonschema:"what is live, and for whom, once it is finished, in a sentence"`
	DoneWhen string   `json:"done_when,omitempty" jsonschema:"leave out: it is made from done"`
	Done     []string `json:"done" jsonschema:"what has to be true before the next phase goes live: two to four short lines, one thing each"`
}

func phases(in []phaseIn) []api.Phase {
	var out []api.Phase
	for _, p := range in {
		out = append(out, api.Phase(p))
	}
	return out
}

type stepIn struct {
	Key       string    `json:"key" jsonschema:"the step to change, by key; what you leave out stays as it is"`
	Title     *string   `json:"title,omitempty"`
	Short     *string   `json:"short,omitempty" jsonschema:"its name on the drawing, at most 24 characters: what the user gets, in two to five plain words"`
	Phase     *string   `json:"phase,omitempty" jsonschema:"key of the phase to move it to"`
	What      *string   `json:"what,omitempty" jsonschema:"for the user: what happens in it"`
	Check     *string   `json:"check,omitempty" jsonschema:"for the user: how you will know it works"`
	Risk      *string   `json:"risk,omitempty" jsonschema:"for the user: what could go wrong and how it is undone"`
	Brief     *string   `json:"brief,omitempty" jsonschema:"the whole new brief; if its agent has started, it is told"`
	Why       *string   `json:"why,omitempty" jsonschema:"what it needs from the ones it depends on"`
	DependsOn *[]string `json:"depends_on,omitempty" jsonschema:"the whole new list of keys; an empty list for none"`
	Repos     *[]string `json:"repos,omitempty"`
	Heavy     *bool     `json:"heavy,omitempty"`
}

type changePlanIn struct {
	Steps    []stepIn  `json:"steps,omitempty"`
	Phases   []phaseIn `json:"phases,omitempty" jsonschema:"the whole new list of phases in order, replacing the old one; keep the keys of the ones that stay"`
	Priority string    `json:"priority,omitempty" jsonschema:"safety or speed"`
	Title    string    `json:"title,omitempty" jsonschema:"the change in one short line, as the user would say it"`
	Reason   string    `json:"reason" jsonschema:"why, in one plain sentence, shown to the user beside the change"`
}

func (in changePlanIn) request() api.ChangePlan {
	req := api.ChangePlan{Phases: phases(in.Phases), Priority: in.Priority, Title: in.Title, Reason: in.Reason}
	for _, s := range in.Steps {
		req.Steps = append(req.Steps, api.StepChange(s))
	}
	return req
}

func (in subtaskIn) request() api.AddSubtask {
	return api.AddSubtask{Key: in.Key, Title: in.Title, Short: in.Short, Brief: in.Brief, Repos: in.Repos,
		DependsOn: in.DependsOn, Heavy: in.Heavy, Link: in.Link, WorkID: in.WorkID, PR: in.PR, Why: in.Why,
		Phase: in.Phase, What: in.What, Check: in.Check, Risk: in.Risk}
}

type proposeIn struct {
	PRs        []subtaskIn `json:"prs" jsonschema:"every step the project needs that isn't started yet, in dependency order: one PR each, titled as the PR will be; a step with no PR, such as a rollout, has no repos"`
	Phases     []phaseIn   `json:"phases,omitempty" jsonschema:"what goes live together, in order; one phase is fine for a small project. Leave out to keep the plan's"`
	Priority   string      `json:"priority,omitempty" jsonschema:"safety: a phase starts only once every step of the one before is merged or done. speed: phases are built ahead and only decide what goes live when. As the user told you"`
	Summary    string      `json:"summary,omitempty" jsonschema:"what the project is, in one or two plain sentences; leave out to keep the last one"`
	OutOfScope string      `json:"out_of_scope,omitempty" jsonschema:"what it leaves out, in one line; leave out to keep the last one"`
}

type messageIn struct {
	Key  string `json:"key" jsonschema:"the subtask's key, or its agent's name"`
	Text string `json:"text" jsonschema:"what its agent should know or do differently; it can't see your chat"`
}

type findIn struct {
	Tickets []string `json:"tickets,omitempty" jsonschema:"ticket keys to look for"`
	Query   string   `json:"query,omitempty" jsonschema:"words that must all be in the task's summary"`
}

type handoffIn struct {
	HowToTest string       `json:"how_to_test,omitempty" jsonschema:"where it runs, what to press and what the user should see"`
	Decisions []decisionIn `json:"decisions,omitempty" jsonschema:"the choices you made instead of asking, at most 12"`
}

type decisionIn struct {
	Decision string `json:"decision" jsonschema:"what you picked, in one line"`
	Why      string `json:"why,omitempty" jsonschema:"why, in one sentence"`
	Over     string `json:"over,omitempty" jsonschema:"what you passed over, in a few words"`
	Phase    string `json:"phase,omitempty" jsonschema:"for a project's lead: key of the phase it is about"`
}

// ownStage is the calling task's entry from a reply carrying every task's.
func ownStage(t api.TaskStages, id string) (*mcp.CallToolResult, any, error) {
	return result(t.Stages[id])
}

type summaryIn struct {
	Summary string `json:"summary" jsonschema:"the new one-line summary of the work"`
}

type outputIn struct {
	Name string `json:"name,omitempty" jsonschema:"a few words naming the work, for its folder; needed only while the work has no name yet"`
}

type serverIn struct {
	Name string `json:"name" jsonschema:"a short name describing the service and version when relevant, such as Orders API v2 or Checkout frontend"`
	URL  string `json:"url" jsonschema:"its web address, such as http://localhost:5173"`
}

type repoIn struct {
	Repo string `json:"repo" jsonschema:"full GitHub repo or PR URL when provided, otherwise a local repo name"`
}

type serverOutIn struct {
	Key string `json:"key" jsonschema:"the server's URL or name"`
}

type keyIn struct {
	Key    string `json:"key" jsonschema:"an existing ticket key, such as B2B-3720"`
	Title  string `json:"title,omitempty" jsonschema:"the ticket's title, as Jira has it now"`
	Status string `json:"status,omitempty" jsonschema:"the ticket's status, as Jira has it now, such as In Progress"`
	URL    string `json:"url,omitempty" jsonschema:"the ticket's web address"`
}

type createIn struct {
	Summary   string `json:"summary" jsonschema:"one line saying what the new work is"`
	Handoff   string `json:"handoff,omitempty" jsonschema:"everything its agent needs to start without this conversation: what's known, files, links, open questions"`
	JiraSpace string `json:"jira_space,omitempty" jsonschema:"a Jira space to create its ticket in; empty: none (a key in the summary is linked)"`
	Queue     bool   `json:"queue,omitempty" jsonschema:"leave it queued, not started, for the user to start later; only when they asked to queue it or start it later"`
	// Start is the old way to ask for a started work, from before works
	// started by default; it still wins over Queue.
	Start           bool     `json:"start,omitempty" jsonschema:"deprecated: works start by default"`
	CopyAttachments []string `json:"copy_attachments,omitempty" jsonschema:"names of this work's images to copy into it"`
	Node            string   `json:"node,omitempty" jsonschema:"the name of another machine joined to this one to run it on, when the user asks for that; empty: this machine. On another machine it isn't linked as this work's child and images aren't copied"`
}

type urlIn struct {
	URL string `json:"url" jsonschema:"the pull request's address, https://github.com/<owner>/<repo>/pull/<number>"`
}

type linkIn struct {
	URL   string `json:"url" jsonschema:"the doc's web address"`
	Title string `json:"title,omitempty" jsonschema:"what to call it; empty names it from the address"`
	Kind  string `json:"kind,omitempty" jsonschema:"artifact, wiki, doc or link; empty works it out from the address"`
}

type artifactIn struct {
	Path  string `json:"path,omitempty" jsonschema:"the finished file in this work's scratch or output folder"`
	URL   string `json:"url,omitempty" jsonschema:"an HTTP(S) address without a query string or fragment; for localhost use HTTP and an explicit port"`
	Title string `json:"title,omitempty" jsonschema:"a short display title for the artifact"`
}

type moveIn struct {
	Machine string `json:"machine,omitempty" jsonschema:"the machine to move this work to, by the name Lasagna knows it by, or main (the user's Mac) to bring it back from another machine; empty lists the machines"`
	Reason  string `json:"reason,omitempty" jsonschema:"why, in a line, for the move's card in the chat, such as: you asked to keep it going on mini while your Mac is off"`
}

type askIn struct {
	Question string `json:"question" jsonschema:"a short, self-contained question for the review profile pairing on this work, such as: Job queue or a new worker for the retries?"`
}

type boxReadIn struct {
	Path   string `json:"path" jsonschema:"the file: relative to the work's worktree (start with the repo's name when the work has several), or an absolute path in one, here or on the box"`
	Offset int    `json:"offset,omitempty" jsonschema:"the line to start at, from 1; default 1"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many lines to return; default 2000"`
}

type boxFindIn struct {
	Dir     string `json:"dir,omitempty" jsonschema:"the folder to list under, as for box_read's path; default: all of the work's worktrees"`
	Name    string `json:"name,omitempty" jsonschema:"a file name pattern, such as *.xml"`
	Minutes int    `json:"changed_within_minutes,omitempty" jsonschema:"only files changed within this many minutes"`
	Max     int    `json:"max,omitempty" jsonschema:"the most files to list; default 200"`
}

type boxGrepIn struct {
	Pattern string `json:"pattern" jsonschema:"an extended regular expression (grep -E)"`
	Dir     string `json:"dir,omitempty" jsonschema:"the folder (or file) to search, as for box_read's path; default: all of the work's worktrees"`
	Glob    string `json:"glob,omitempty" jsonschema:"only files whose name matches this pattern, such as *.log"`
	Max     int    `json:"max,omitempty" jsonschema:"the most matching lines to show; default 200"`
}

// boxResult is a look's answer, or its refusal as a tool error.
func boxResult(out api.BoxLooked, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	if out.Error != "" {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: out.Error}}}, nil, nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Text}}}, nil, nil
}

// New builds the server for one work. backend is the daemon's API for one
// tool call, bounded by that call's context.
func New(backend func(context.Context) Backend, workID string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "lasagna", Version: "0.1"}, nil)
	// Read-only tools never touch the agent's code or anything outside
	// Lasagna: the work's own records (summary, tickets, links, PRs) count.
	// Claude Code runs them without asking, even in plan mode, where it
	// otherwise asks before every other tool however it's allowed.
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	addPreviewControl(s, backend, workID)

	mcp.AddTool(s, &mcp.Tool{Name: "work_get", Annotations: readOnly,
		Description: "This piece of work: its summary, linked tickets (with Jira status), the repos it touches (worktree path, branch, PRs with CI and review state), its docs (artifacts, wiki pages and other links), the screenshots attached to it, and the work dir's repos."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Get(workID)
			if err != nil {
				return nil, nil, err
			}
			repos, err := b.ReposForWork(workID)
			if err != nil {
				return nil, nil, err
			}
			v := view(w, repos)
			// The works it was spun off from, and spun off.
			if all, err := b.List(); err == nil {
				for _, o := range all {
					switch {
					case o.ID == w.ParentID:
						v.Parent = &Related{ID: o.ID, Summary: o.Summary, Status: o.Status}
					case o.ParentID == w.ID:
						v.Children = append(v.Children, Related{ID: o.ID, Summary: o.Summary, Status: o.Status})
					}
				}
			}
			return result(v)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "attachments_list", Annotations: readOnly,
		Description: "The screenshots attached to this work, with absolute paths to read them from."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Get(workID)
			if err != nil {
				return nil, nil, err
			}
			return result(view(w, nil).Attachments)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_set_summary", Annotations: readOnly,
		Description: "Rename this task, or the project it runs: replace its one-line summary, which is the name the user sees on its room and in the sidebar. For when the user asks, or the work has become clearer. Existing branches keep their names."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in summaryIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.SetSummary(workID, in.Summary)
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"summary": w.Summary})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "task_stage", Annotations: readOnly,
		Description: "Move this task to its stage on the workshop board as you go: planning while you read and plan, queued when the plan is written, building, verified while you run your own checks (shown as Verifying), testing once they pass and it's ready for the user to try, done after it merges. Moving on clears a Needs you."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in stageIn) (*mcp.CallToolResult, any, error) {
			t, err := backend(ctx).SetStage(workID, in.Stage)
			if err != nil {
				return nil, nil, err
			}
			return ownStage(t, workID)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "task_needs_you", Annotations: readOnly,
		Description: "Stop this task for the user, keeping its stage, only when they have to step in, not when something is ready for them. A missing secret, account or device never stops the code: use a fake and finish the PR. kind setup: built, but you can't check it for real until a setup exists (a phone, test data, a login, a secret); say what. kind live: built, but something has to exist or be agreed before it goes live. The user sees those two when they get to that phase. kind blocked: you can't write the code without their answer, or the next step can't be undone or reaches other people. kind plan: only when the user asked to review this task's plan. Questions of taste never stop a task: decide, and write the decision down. Pushing to your own branch or PR, force-pushing it included, never needs asking unless the repo's own instructions say so. Any question that stops you goes here, not at the end of a message. Call it with no kind once you're past it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in needsIn) (*mcp.CallToolResult, any, error) {
			t, err := backend(ctx).SetNeeds(workID, api.SetNeeds{Kind: in.Kind, Reason: in.Reason, Then: in.Then, Options: in.Options, Repo: in.Repo, Check: in.Check})
			if err != nil {
				return nil, nil, err
			}
			return ownStage(t, workID)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "task_handoff", Annotations: readOnly,
		Description: "Hand this task over before you move it to testing. First show the result with artifact_present (the running page, a screenshot or recording, or a small HTML page of it at work): the user looks rather than reads. how_to_test is at most three short steps; decisions lists only the choices the user might want to change, each in one plain line, with why in a sentence and what you passed over in a few words. The user can change any decision from the board. Each call replaces the last."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in handoffIn) (*mcp.CallToolResult, any, error) {
			req := api.SetHandoff{Test: in.HowToTest}
			for _, d := range in.Decisions {
				req.Decisions = append(req.Decisions, api.TaskDecision(d))
			}
			t, err := backend(ctx).SetHandoff(workID, req)
			if err != nil {
				return nil, nil, err
			}
			return ownStage(t, workID)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "project_plan", Annotations: readOnly,
		Description: "For a workshop task that is a project (several tickets, an RFC, phases): save its plan, shown to the user on the task. Call it once you've read the docs and tickets and checked with tasks_find what is already under way, then again whenever the plan changes. Each call replaces the last."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in planIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).SetPlan(workID, api.SetPlan(in))
			if err != nil {
				return nil, nil, err
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "project_try", Annotations: readOnly,
		Description: "Say what this project has running for the user to use: its ready PRs combined in one app you started and keep up, not one per PR. For the project's verifier. The user opens it from the project's Verify page. Use it yourself before you call this. Call it again whenever the app moves, gains PRs or gets a fix; each call replaces the last."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in tryIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).SetTrial(workID, in.request())
			if err != nil {
				return nil, nil, err
			}
			return result(briefTrial(p).Trial)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "prs_propose", Annotations: readOnly,
		Description: "Propose this project's plan: its steps (a PR each) in phases. The user sees it drawn, phase by phase, opens any step to read what happens in it, and approves the whole plan at once. Nothing starts until they do; then Lasagna makes a task for each step and starts it when its turn comes. Each call replaces what was proposed before and leaves the steps already started alone. Stop with task_needs_you, kind plan, after it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in proposeIn) (*mcp.CallToolResult, any, error) {
			req := api.ProposePRs{Phases: phases(in.Phases), Priority: in.Priority, Summary: in.Summary, OutOfScope: in.OutOfScope}
			for _, p := range in.PRs {
				req.PRs = append(req.PRs, p.request())
			}
			p, err := backend(ctx).ProposePRs(workID, req)
			if err != nil {
				return nil, nil, err
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "plan_change", Annotations: readOnly,
		Description: "Change this project's plan where it stands, at any time and at any step, started or not: what a step does, its brief, what it depends on, the phase it is in; the phases themselves; or whether safety or speed comes first. Use it when the user asks, or when something in the plan turned out wrong, even days later. It takes effect at once and the user sees what changed and why. Add steps with subtask_add and take them off with subtasks_retire. When the direction changes, propose the plan again with prs_propose instead, so the user approves it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in changePlanIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).ChangePlan(workID, in.request())
			if err != nil {
				return nil, nil, err
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "subtask_add", Annotations: readOnly,
		Description: "Add a step (a subtask) to this project's plan. Until the user has approved the plan it is only proposed, and starts with the rest. After that a new one becomes a workshop task of its own with a fresh agent that starts from your brief: at once, or once the subtasks in depends_on are ready for testing or have an open PR in the same repo to stack on. Keep each to one PR, and add subtasks in order so depends_on names ones already added. For work already under way (found with tasks_find), pass link with its work_id or pr instead of a brief: it is recorded, never redone or taken over, and counts as ready for the subtasks that depend on it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in subtaskIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).AddSubtask(workID, in.request())
			if err != nil {
				return nil, nil, err
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "phase_checks", Annotations: readOnly,
		Description: "For a project's verifier: write how one phase is tested, when the user asks for it. You go through these checks when you test it, and then they do. Each call replaces that phase's checks; one that keeps its key keeps its results."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in phaseChecksIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).SetPhaseChecks(workID, in.request())
			if err != nil {
				return nil, nil, err
			}
			return result(briefTrial(p).Trial)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "phase_tested", Annotations: readOnly,
		Description: "For a project's verifier: say how testing a phase went, each check with what you saw and your pictures of it. Each call is kept as a run of its own, also while a PR is red or unfinished. What doesn't work goes to the lead developer by itself, and Lasagna asks you to test the phase again once it's fixed; when everything works the user is told to go through it. What couldn't be tried is not_tested, not a problem. With live, say how a merged phase does live."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in phaseTestedIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).PhaseTested(workID, in.request())
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]any{"phase_states": p.PhaseStates})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "subtasks_list", Annotations: readOnly,
		Description: "This project's plan, its team (each agent's name and what it does) and subtasks, each with its task, stage, PR, build box and what it waits for, how each phase is tested (trial) and where each phase is (phase_states). Use it to follow the project."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).ProjectOf(workID)
			if err != nil {
				return nil, nil, err
			}
			if p.ID == "" {
				return result(map[string]string{"note": "this task has no plan or subtasks yet"})
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "subtask_message", Annotations: readOnly,
		Description: "Tell the agent of one of this project's subtasks something: a change the user asked you for, a decision, or what another subtask found. One that hasn't started yet gets it with its brief. Say in the message what to do about it. The lead developer leaves the project's verifier a note with key verifier, which it reads when it next works. The verifier reaches the lead with key lead."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in messageIn) (*mcp.CallToolResult, any, error) {
			if _, err := backend(ctx).MessageSubtask(workID, api.MessageSubtask{Key: in.Key, Text: in.Text}); err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"queued_for": in.Key,
				"note": "Its agent gets this at its prompt, after the turn it's in. You're told if it can't get through; until its agent answers, don't tell the user it has started."})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "subtasks_retire", Annotations: readOnly,
		Description: "Take subtasks off this project's plan once the user has agreed to a plan that replaces them, or asked you to drop them; don't leave the old ones for the user to clear. Their agents stop and ones that haven't started never do. Tasks, files, branches and PRs stay, and undo puts them back. It doesn't close PRs: ask the user before you do that."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in retireIn) (*mcp.CallToolResult, any, error) {
			p, err := backend(ctx).RetireSubtasks(workID, api.RetireSubtasks(in))
			if err != nil {
				return nil, nil, err
			}
			return projectResult(p)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "tasks_find", Annotations: readOnly,
		Description: "Find the user's tasks that may already cover part of this project, by ticket keys or words in the summary: each with its status, stage, repos, branches and PRs. Check before adding subtasks, and link what's already under way instead of building it again."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, any, error) {
			if len(in.Tickets) == 0 && strings.TrimSpace(in.Query) == "" {
				return nil, nil, errors.New("pass tickets or a query")
			}
			out, err := backend(ctx).FindTasks(in.Tickets, in.Query)
			if err != nil {
				return nil, nil, err
			}
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "repo_setup", Annotations: readOnly,
		Description: "Report what agents can check on their own in a repo, one check at a time, for the user's Setup tab: tests, ci, stack (a local stack), data (seeded test data), logins (test logins; never put credentials here), device (a phone or simulator), preview (a URL per PR). State ready when agents use it, draft when you made it and it waits on the user, missing, or na when the repo doesn't need it. Say how it runs, or what's left for the user, in the note."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in setupIn) (*mcp.CallToolResult, any, error) {
			out, err := backend(ctx).SetSetup(api.SetRepoSetup{Repo: in.Repo, Check: in.Check, State: in.State, Note: in.Note})
			if err != nil {
				return nil, nil, err
			}
			for _, r := range out.Setups {
				if r.Repo == in.Repo && r.Check == in.Check {
					return result(r)
				}
			}
			return result(map[string]string{"repo": in.Repo})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "output_folder", Annotations: readOnly,
		Description: "The folder to save what the user should keep (docs, notes, drafts) outside a repo. The first call makes it in the user's configured save location, named for the work; later calls return the same path. Call it before saving any such file."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in outputIn) (*mcp.CallToolResult, any, error) {
			w, err := backend(ctx).OutputFolder(workID, in.Name)
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"folder": w.Output})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "server_add", Annotations: readOnly,
		Description: "Show the user something this work runs at a web address (a dev server, an API, a local site): a short name and its URL. Call it whenever you start one; the same URL again renames it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, any, error) {
			list, err := backend(ctx).AddServer(workID, in.Name, in.URL)
			if err != nil {
				return nil, nil, err
			}
			return result(list)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "server_remove", Annotations: readOnly,
		Description: "Take a server off this work's list, by its URL or name, when you stop it for good."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in serverOutIn) (*mcp.CallToolResult, any, error) {
			list, err := backend(ctx).RemoveServer(workID, in.Key)
			if err != nil {
				return nil, nil, err
			}
			return result(list)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "repo_add",
		Description: "Provide an isolated worktree. Pass the full GitHub repository or PR URL even if unlisted. Missing repos are cloned into the configured code folder. A new work branch starts at the PR head for PR URLs. Existing work branches are preserved. Local names also work."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in repoIn) (*mcp.CallToolResult, any, error) {
			w, err := backend(ctx).AddRepo(workID, in.Repo)
			if err != nil {
				return nil, nil, err
			}
			return result(w.Repos)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ticket_link", Annotations: readOnly,
		Description: "Link a Jira ticket to this work. Do it without being asked whenever you read a ticket to do this work, comment on it, transition or edit it, and pass its current title and status each time, so the user's view of it stays current. Calling it again for a ticket that's already linked updates those and adds nothing."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in keyIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.LinkTicket(workID, api.LinkTicket{Key: in.Key, Title: in.Title, Status: in.Status, URL: in.URL})
			if err != nil {
				return nil, nil, err
			}
			return result(w.Tickets)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "link_add", Annotations: readOnly,
		Description: "Record a doc for this work so it shows with the work. Do it without being asked whenever you read or write a Confluence page, Google doc or Claude artifact for this work, or rely on any other page. Docs you publish are usually recorded automatically, and adding one that's already there does nothing. Skip pages you only glanced at or that belong to other work."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in linkIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.AddLink(workID, api.AddLink{URL: in.URL, Title: in.Title, Kind: in.Kind, Source: api.SourceAgent})
			if err != nil {
				return nil, nil, err
			}
			return result(w.Links)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "artifact_present",
		Description: "Show a finished file or web address in this work's Artifacts pane. Give exactly one of path or url. For a static site, pass the HTML entry point with relative CSS and raster images. Static file previews disable scripts. Use clean HTTP(S) URLs without query strings or fragments. Localhost requires a listener owned by this work and an explicit HTTP port. For a remote app such as Vite, bind only to 127.0.0.1 in this work, present its http://127.0.0.1:PORT/ URL and keep the process running. Do not expose a public port. The private Mac preview supports same-origin GET assets and Vite reloads. Keep secrets out and keep the preview private to the work. Include a Markdown link to the same file or URL in your answer. Use link_add for reference docs."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in artifactIn) (*mcp.CallToolResult, any, error) {
			if (in.Path != "" && in.URL != "") || (strings.TrimSpace(in.Path) == "" && strings.TrimSpace(in.URL) == "") {
				return nil, nil, errors.New("give exactly one non-empty path or url")
			}
			artifact, err := backend(ctx).PresentArtifact(workID, api.PresentArtifact{Path: in.Path, URL: in.URL, Title: in.Title})
			if err != nil {
				return nil, nil, err
			}
			return result(artifact)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_create",
		Description: "Spin off a separate piece of work from this one: it shows in the user's list of works as its own work, with this work as its parent. Use it when the user asks to split off, queue or hand off something. Give a clear summary and a self-contained handoff (what's known, files, links, open questions), since its agent starts without this conversation. Its agent starts at once; pass queue: true only when the user asked to queue it or start it later. copy_attachments names this work's images to copy into it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.Create(api.CreateWork{Summary: in.Summary, Handoff: in.Handoff, JiraSpace: in.JiraSpace,
				ParentID: workID, Queue: in.Queue && !in.Start, CopyAttachments: in.CopyAttachments, Node: in.Node})
			if err != nil {
				return nil, nil, err
			}
			return result(map[string]string{"id": w.ID, "summary": w.Summary, "status": w.Status})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "pr_link", Annotations: readOnly,
		Description: "Link a GitHub pull request (any repo) to this work by its address, so it shows under the work's PRs with its state, checks and review. Do it without being asked whenever, for this work, you push to or sync a PR with main, resolve its conflicts, answer its review comments, change its title or description, or merge it. Linking one that's already linked does nothing; PRs from this work's own branches are found without it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in urlIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			w, err := b.LinkPR(workID, in.URL)
			if err != nil {
				return nil, nil, err
			}
			return result(w.LinkedPRs)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "ask_teammate", Annotations: readOnly,
		Description: "Ask the review profile pairing on this work a question, when you're unsure about a choice it would have a view on (design, naming, tests, how to split the PR). The answer is a simulation Lasagna runs from someone's past GitHub reviews, not the person: weigh it, never attribute it to them or @mention them, and never post anything as them. If it goes into a PR description, commit message, ticket or comment, label it \"From <name>'s review profile (simulated)\". Takes a few seconds. When no profile is pairing on the work, it says so."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in askIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			it, err := b.AskTeammate(workID, api.AskPair{Question: in.Question, Via: api.AskAgent})
			if err != nil {
				msg := err.Error()
				var se *client.StatusError
				if errors.As(err, &se) {
					msg = se.Msg
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil, nil
			}
			if it.State == api.PairFailed {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "No answer: " + it.Error}}}, nil, nil
			}
			text := teammates.Label(api.Teammate{Login: it.Login, Name: it.Name}) + ": " + it.Say
			if len(it.Evidence) > 0 {
				text += "\nWhere this comes from: " + strings.Join(it.Evidence, ", ")
			}
			text += "\n" + teammates.AgentRule
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "work_move",
		Description: "Move this work to another of the user's machines, only when the user asks for that (\"keep this going on my other machine\"). Called with no machine, it lists the machines and whether each is online and has this work's repos. Otherwise Lasagna checks the move first (everything committed, the machine online with the repos, no clashing branch there) and says why when it can't; then the move starts when you end your turn: wrap up and stop as the answer says. Its branches are pushed and the work is made again there on the same branches; this conversation stays here."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in moveIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			out, err := b.AgentMove(workID, api.AgentMove{Machine: in.Machine, Reason: in.Reason})
			if err != nil {
				msg := err.Error()
				var se *client.StatusError
				if errors.As(err, &se) {
					msg = se.Msg
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Say}}}, nil, nil
		})

	// Build output stays on the work's build box (the sync leaves it
	// there); these read it in place.
	const onBox = " on this work's build box, where build output (test reports, logs, compiled files) stays: it isn't synced back to this Mac. Read-only. Wakes the box when it's asleep."
	mcp.AddTool(s, &mcp.Tool{Name: "box_read", Annotations: readOnly,
		Description: "Read a text file" + onBox + " Returns numbered lines (up to 2000 from offset, at most 256 KB; a note says when it's cut and where to read on). A binary file returns a short note."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxReadIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxRead, Path: in.Path, Offset: in.Offset, Limit: in.Limit}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "box_find", Annotations: readOnly,
		Description: "List files" + onBox + " Newest first, with modified time, size and path (the path to pass to box_read), up to 200 unless max says otherwise; a note says when more match. .git folders are skipped."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxFindIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxFind, Path: in.Dir, Name: in.Name, Minutes: in.Minutes, Max: in.Max}))
		})
	mcp.AddTool(s, &mcp.Tool{Name: "box_grep", Annotations: readOnly,
		Description: "Search files" + onBox + " Like grep -rn: path:line:text for each matching line of text files, up to 200 unless max says otherwise; a note says when there are more. .git folders are skipped."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in boxGrepIn) (*mcp.CallToolResult, any, error) {
			b := backend(ctx)
			return boxResult(b.BoxLook(workID, api.BoxLook{Op: api.BoxGrep, Path: in.Dir, Pattern: in.Pattern, Glob: in.Glob, Max: in.Max}))
		})
	return s
}

// Run is `lasagna mcp`: serve the tools on stdin/stdout.
func Run(ctx context.Context) error {
	workID, socket := os.Getenv("LASAGNA_WORK"), os.Getenv("LASAGNA_HOOK_SOCKET")
	if workID == "" || socket == "" {
		return errors.New("lasagna mcp runs inside a work: LASAGNA_WORK and LASAGNA_HOOK_SOCKET are not set")
	}
	launch := os.Getenv("LASAGNA_LAUNCH_ID")
	c := client.Socket(socket).WithAgentLaunch(launch)
	if id := os.Getenv("MUSE_SESSION_ID"); id != "" && launch != "" {
		report, cancel := context.WithTimeout(ctx, time.Second)
		_ = c.WithContext(report).Hook(api.Hook{Work: workID, LaunchID: launch, Event: "agent-muse", Payload: map[string]any{"session_id": id}})
		cancel()
	}
	return New(func(ctx context.Context) Backend { return c.WithContext(ctx) }, workID).Run(ctx, &mcp.StdioTransport{})
}
