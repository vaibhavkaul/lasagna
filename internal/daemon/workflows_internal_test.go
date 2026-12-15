package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// wfServer is a daemon with no tmux: what the agent is told is recorded,
// and gh and acli are fakes that log their arguments.
type wfServer struct {
	*Server
	mu    sync.Mutex
	typed []string
	dir   string
}

func newWFServer(t *testing.T) *wfServer {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	for _, tool := range []string{"gh", "acli"} {
		script := "#!/bin/sh\necho \"" + tool + " $*\" >> \"" + filepath.Join(dir, "calls") + "\"\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := setup.Save(dir, setup.Config{Jira: setup.Jira{Via: setup.JiraACLI}, Repos: []setup.Repo{{Name: "api", Path: dir}}}); err != nil {
		t.Fatal(err)
	}
	ws := &wfServer{dir: dir}
	ws.Server = &Server{Store: db, StateDir: dir}
	ws.TypeInto = func(w api.Work, text string) error {
		ws.mu.Lock()
		ws.typed = append(ws.typed, text)
		ws.mu.Unlock()
		// The agent takes it: its turn is read as the transcript would be.
		ws.sawTurns(w.ID, []api.ChatItem{{Kind: api.ChatUser, Text: text}})
		return nil
	}
	ws.Screen = func(api.Work) ([]string, error) { return idleScreen, nil }
	return ws
}

func (ws *wfServer) told() []string {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return append([]string{}, ws.typed...)
}

func (ws *wfServer) calls() string {
	b, _ := os.ReadFile(filepath.Join(ws.dir, "calls"))
	return string(b)
}

func (ws *wfServer) rules(t *testing.T, rules ...api.Workflow) {
	t.Helper()
	for i := range rules {
		rules[i].ID, rules[i].On = "wf-"+strings.ToLower(strings.ReplaceAll(rules[i].Name, " ", "-")), true
	}
	if err := workflows.Save(ws.rulesPath(), rules); err != nil {
		t.Fatal(err)
	}
}

func (ws *wfServer) work(t *testing.T, status string) api.Work {
	t.Helper()
	w, err := ws.Store.Insert(api.Work{ID: "w-1234", Summary: "BIL-77 rate limit the export", Status: status})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Store.AddTicket(w.ID, api.Ticket{Key: "BIL-77", How: api.TicketLinked, Status: "In Progress"}); err != nil {
		t.Fatal(err)
	}
	w.Tickets = []api.Ticket{{Key: "BIL-77", Status: "In Progress"}}
	w.Repos = []api.WorkRepo{{Name: "api", Branch: "bil-77"}}
	return w
}

func withPR(w api.Work, change func(*api.PR)) api.Work {
	p := api.PR{Number: 815, URL: "https://github.com/acme/api/pull/815", State: "OPEN", CI: "pending"}
	if change != nil {
		change(&p)
	}
	w.Repos = []api.WorkRepo{{Name: "api", Branch: "bil-77", PRs: []api.PR{p}}}
	return w
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The first poll of a work only records it; a PR opened after that fires
// once, and the same PR opening again (closed and reopened) doesn't fire a
// once-per-PR rule twice. Telling an agent that's mid-turn waits until it's
// idle.
func TestWorkflowFiresOncePerPRAndWaitsForIdle(t *testing.T) {
	ws := newWFServer(t)
	ws.rules(t, api.Workflow{Name: "Fix on open", OncePerPR: true, Trigger: api.WorkflowTrigger{Kind: api.TriggerPROpened},
		Actions: []api.WorkflowAction{{Kind: api.ActionTellAgent, Text: "Look at {pr} in {repo}"}}})
	w := ws.work(t, api.StatusWorking)

	ws.evalWorkflows([]api.Work{withPR(w, nil)}) // first sight: recorded only
	ws.evalWorkflows([]api.Work{w})              // the PR goes away...
	ws.evalWorkflows([]api.Work{withPR(w, nil)}) // ...and opens: fires
	waitFor(t, "the firing", func() bool { runs, _ := ws.Store.Runs(w.ID); return len(runs) == 1 && runs[0].State == api.RunDone })
	if got := ws.told(); len(got) != 0 {
		t.Fatalf("typed into a working agent: %v", got)
	}
	if err := ws.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	if got := ws.told(); len(got) != 1 || got[0] != "Look at #815 in api" {
		t.Fatalf("told %v", got)
	}

	ws.evalWorkflows([]api.Work{w})
	ws.evalWorkflows([]api.Work{withPR(w, nil)})
	time.Sleep(100 * time.Millisecond)
	if runs, _ := ws.Store.Runs(w.ID); len(runs) != 1 {
		t.Fatalf("once per PR fired %d times", len(runs))
	}
}

// An ask-first rule waits on the work; Run now runs it, Skip drops it.
func TestAskFirstRunsOrSkips(t *testing.T) {
	ws := newWFServer(t)
	ws.rules(t, api.Workflow{Name: "Address comments", AskFirst: true, Trigger: api.WorkflowTrigger{Kind: api.TriggerReviewComments},
		Actions: []api.WorkflowAction{{Kind: api.ActionTellAgent, Text: "Address each review comment"}}})
	w := ws.work(t, api.StatusIdle)
	ws.evalWorkflows([]api.Work{withPR(w, nil)})
	ws.evalWorkflows([]api.Work{withPR(w, func(p *api.PR) { p.Comments = 3 })})
	pending, _ := ws.Store.PendingRuns(w.ID)
	if len(pending) != 1 || pending[0].Why != "3 new review comments (#815)" || len(ws.told()) != 0 {
		t.Fatalf("pending = %+v, told %v", pending, ws.told())
	}
	if got, _ := ws.Get(w.ID); len(got.WorkflowAsks) != 1 || got.Workflows != 1 {
		t.Fatalf("work shows %d asks, %d workflows", len(got.WorkflowAsks), got.Workflows)
	}
	if _, err := ws.Skip(w.ID, pending[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.RunNow(w.ID, pending[0].ID); err != errNotPending {
		t.Fatalf("ran a skipped firing: %v", err)
	}

	ws.evalWorkflows([]api.Work{withPR(w, func(p *api.PR) { p.Comments = 3; p.URL += "0"; p.Number = 8150 })})
	ws.evalWorkflows([]api.Work{withPR(w, func(p *api.PR) { p.Comments = 5; p.URL += "0"; p.Number = 8150 })})
	pending, _ = ws.Store.PendingRuns(w.ID)
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	run, err := ws.RunNow(w.ID, pending[0].ID)
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	if err != nil || run.State != api.RunDone || len(ws.told()) != 1 {
		t.Fatalf("run = %+v, %v, told %v", run, err, ws.told())
	}
}

// The actions reach gh, acli and the work itself.
func TestWorkflowActions(t *testing.T) {
	ws := newWFServer(t)
	ws.rules(t, api.Workflow{Name: "On approval", Trigger: api.WorkflowTrigger{Kind: api.TriggerApproved},
		Actions: []api.WorkflowAction{
			{Kind: api.ActionRequestReviewer, Reviewer: "acme/platform"},
			{Kind: api.ActionMoveTicket, Status: "In Review"},
			{Kind: api.ActionReviewHelper, Helper: "codex"},
			{Kind: api.ActionPin},
			{Kind: api.ActionNotify, Text: "{pr} approved"},
		}})
	events, _, stop := ws.subscribe(false)
	defer stop()
	w := ws.work(t, api.StatusIdle)
	ws.evalWorkflows([]api.Work{withPR(w, nil)})
	ws.evalWorkflows([]api.Work{withPR(w, func(p *api.PR) { p.Review = "APPROVED" })})
	waitFor(t, "the firing", func() bool { runs, _ := ws.Store.Runs(w.ID); return len(runs) == 1 && runs[0].State != api.RunRunning })
	runs, _ := ws.Store.Runs(w.ID)
	if runs[0].State != api.RunDone || len(runs[0].Did) != 5 {
		t.Fatalf("run = %+v", runs[0])
	}
	calls := ws.calls()
	for _, want := range []string{"gh pr edit https://github.com/acme/api/pull/815 --add-reviewer acme/platform",
		"acli jira workitem transition --key BIL-77 --status In Review --yes"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in calls:\n%s", want, calls)
		}
	}
	// The agent is told by its sender, a moment after the run is done.
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	if told := ws.told(); len(told) != 1 || !strings.Contains(told[0], "codex") || !strings.Contains(told[0], "pull/815") {
		t.Errorf("told %v", told)
	}
	if got, _ := ws.Store.Get(w.ID); !got.Pinned {
		t.Error("not pinned")
	}
	noticed := false
	for len(events) > 0 {
		if ev := <-events; ev.Type == "notify" && ev.Notice.Body == "#815 approved" {
			noticed = true
		}
	}
	if !noticed {
		t.Error("no notify event")
	}
}
