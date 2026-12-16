package daemon

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// beforeSetup is a Before-PR and a Before-commit rule with takes from
// Dana and Priya, and a take that answers with what finds says, or waits
// on block.
func beforeSetup(t *testing.T, finds map[string]int, block chan struct{}) (*wfServer, api.Work) {
	t.Helper()
	ws := newWFServer(t)
	for _, p := range []api.Teammate{{Login: "dortiz", Name: "Dana Ortiz"}, {Login: "pshah", Name: "Priya Shah"}} {
		p.Asks = []api.ProfileLine{{ID: "a1", Text: "Asks for a retry cap"}}
		if err := teammates.Save(teammates.Dir(ws.StateDir), teammates.File{Profile: p}); err != nil {
			t.Fatal(err)
		}
	}
	take := []api.WorkflowAction{{Kind: api.ActionPreReview, Teammates: []string{"dortiz", "pshah"}, Outcome: api.OutcomeFix}}
	ws.rules(t,
		api.Workflow{Name: "Pre-review PRs", Trigger: api.WorkflowTrigger{Kind: api.TriggerBeforePR}, Actions: take},
		api.Workflow{Name: "Pre-review commits", Trigger: api.WorkflowTrigger{Kind: api.TriggerBeforeCommit},
			Scope: api.WorkflowScope{Kind: api.ScopeRepo, Value: "api"}, Actions: take})
	w := ws.work(t, api.StatusIdle)
	b := ws.bf()
	b.size = func(api.Work) int { return 10 }
	b.take = func(_, login string) (api.PreReview, error) {
		if block != nil {
			<-block
			return api.PreReview{}, errors.New("stopped")
		}
		p := api.PreReview{ID: "pre-" + login, Login: login, State: api.PreReviewDone}
		for i := 0; i < finds[login]; i++ {
			p.Findings = append(p.Findings, api.PreReviewFinding{ID: "f", File: "api/export.go", Line: 40 + i, Say: "Cap the retries", FromText: "Asks for a retry cap"})
		}
		return p, nil
	}
	return ws, w
}

func (ws *wfServer) guard(t *testing.T, g api.Guard) api.GuardDecision {
	t.Helper()
	g.Work = "w-1234"
	d, err := ws.Guard(g)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (ws *wfServer) round(t *testing.T, phase string) api.WorkflowRun {
	t.Helper()
	var got api.WorkflowRun
	waitFor(t, "a round "+phase, func() bool {
		runs, _ := ws.Store.Runs("w-1234")
		for _, r := range runs {
			if r.Before != nil && r.Before.Phase == phase {
				got = r
				return true
			}
		}
		return false
	})
	return got
}

var prCreate = api.Guard{Tool: "mcp__lasagna__pr_create", Input: map[string]any{"repo": "api", "title": "BIL-77 Rate limit the export"}}

// The agent goes to open a PR: Lasagna holds it, gets Dana's and Priya's
// takes, sends the agent what they'd flag, and lets the next try through.
// One round only: tries after that go through until the PR opens, and then
// the rule holds the next PR again. gh pr create, wrapped, is held too.
func TestBeforePRHoldsThenPasses(t *testing.T) {
	ws, w := beforeSetup(t, map[string]int{"dortiz": 2}, nil)
	gh := api.Guard{Tool: "Bash", Input: map[string]any{"command": `zsh -lc 'gh pr create --fill'`}}
	d := ws.guard(t, gh)
	if d.Decision != "deny" || !strings.Contains(d.Reason, "Lasagna is getting takes from Dana's and Priya's review profiles (simulated)") || !strings.Contains(d.Reason, "pr_create") {
		t.Fatalf("first try: %+v", d)
	}
	run := ws.round(t, api.BeforeSent)
	if run.Before.Takes[0].Findings != 2 || run.Before.Takes[1].Findings != 0 || run.State != api.RunDone {
		t.Fatalf("round = %+v", run.Before)
	}
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	told := ws.told()
	if len(told) != 1 || !strings.Contains(told[0], "api/export.go:40: Cap the retries") ||
		!strings.Contains(told[0], "From Priya Shah's review profile (simulated): no concerns") || !strings.Contains(told[0], "Fix these, then open the PR again") ||
		!strings.Contains(told[0], "Pre-reviewed against Dana's review profile (simulated)") {
		t.Fatalf("told %v", told)
	}
	if d := ws.guard(t, prCreate); d.Decision != "" {
		t.Fatalf("the try after the findings was held: %+v", d)
	}
	if d := ws.guard(t, prCreate); d.Decision != "" {
		t.Fatalf("a second round: %+v", d)
	}
	if body := ws.beforeNote(w.ID, "Rate limit the export."); !strings.HasSuffix(body, "\n\nPre-reviewed against Dana's review profile (simulated).") {
		t.Fatalf("body = %q", body)
	}
	ws.beforeOpened(w.ID, api.BeforePR)
	ws.round(t, api.BeforeFixed)
	if d := ws.guard(t, prCreate); d.Decision != "deny" {
		t.Fatalf("not re-armed after the PR opened: %+v", d)
	}
}

// Takes that don't come back never hold the agent: past the timeout the
// commit goes through and the card says so. A wrapped commit is seen.
func TestBeforeTimeoutLetsItThrough(t *testing.T) {
	old := beforeTimeout()
	beforeTimeoutNS.Store(int64(50 * time.Millisecond))
	block := make(chan struct{})
	t.Cleanup(func() { beforeTimeoutNS.Store(int64(old)); close(block) })
	ws, w := beforeSetup(t, nil, block)
	w.Repos[0].Worktree = t.TempDir()
	if err := ws.Store.AddRepo(w.ID, w.Repos[0]); err != nil {
		t.Fatal(err)
	}
	commit := api.Guard{Tool: "Bash", Cwd: w.Repos[0].Worktree, Input: map[string]any{"command": `bash -c "git add -A && git commit -m wip"`}}
	if d := ws.guard(t, commit); d.Decision != "deny" || !strings.Contains(d.Reason, "Before this commit") {
		t.Fatalf("first try: %+v", d)
	}
	run := ws.round(t, api.BeforeTimedOut)
	if !strings.Contains(run.Error, "let it through") {
		t.Fatalf("run = %+v", run)
	}
	// The agent is told just after the round is marked; wait for it.
	told := ws.told()
	for deadline := time.Now().Add(2 * time.Second); len(told) == 0 && time.Now().Before(deadline); told = ws.told() {
		time.Sleep(10 * time.Millisecond)
	}
	if len(told) != 1 || !strings.Contains(told[0], "didn't finish") {
		t.Fatalf("told %v", told)
	}
	if d := ws.guard(t, commit); d.Decision != "" {
		t.Fatalf("held after the timeout: %+v", d)
	}
}

// A daemon restart after the findings went out doesn't hold the agent's
// next try again: the round is rebuilt from the store.
func TestBeforeRoundSurvivesRestart(t *testing.T) {
	ws, w := beforeSetup(t, map[string]int{"dortiz": 2}, nil)
	if d := ws.guard(t, prCreate); d.Decision != "deny" {
		t.Fatalf("first try: %+v", d)
	}
	ws.round(t, api.BeforeSent)
	b := ws.bf()
	b.mu.Lock()
	b.rounds = map[beforeKey]*round{} // what a restart leaves
	b.mu.Unlock()
	if d := ws.guard(t, prCreate); d.Decision != "" {
		t.Fatalf("held again after a restart: %+v", d)
	}
	_ = w
}
