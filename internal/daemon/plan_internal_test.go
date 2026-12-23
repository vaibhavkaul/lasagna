package daemon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// planSetup is a work on billing-service whose plan rule (in mode, none
// when mode is "") gets takes from Dana and Priya, and a take that answers
// with finds' concerns, or waits on block. The dialog's answers are kept,
// not pressed, and no plan dialog is on screen.
func planSetup(t *testing.T, mode string, finds map[string]int, block chan struct{}) (*wfServer, api.Work, func() []planAnswer) {
	t.Helper()
	ws := newWFServer(t)
	for _, p := range []api.Teammate{{Login: "dortiz", Name: "Dana Ortiz"}, {Login: "pshah", Name: "Priya Shah"}} {
		p.Asks = []api.ProfileLine{{ID: "a1", Text: "retries need a cap"}}
		if err := teammates.Save(teammates.Dir(ws.StateDir), teammates.File{Profile: p}); err != nil {
			t.Fatal(err)
		}
	}
	if mode != "" {
		ws.rules(t, api.Workflow{Name: "Plan review", Trigger: api.WorkflowTrigger{Kind: api.TriggerPlanReady},
			Actions: []api.WorkflowAction{{Kind: api.ActionPreReview, Teammates: []string{"dortiz", "pshah"}, Outcome: mode}}})
	}
	w := ws.work(t, api.StatusWorking)
	got := fakePlanDialog(ws, finds, block)
	return ws, w, got
}

func fakePlanDialog(ws *wfServer, finds map[string]int, block chan struct{}) func() []planAnswer {
	var mu sync.Mutex
	var got []planAnswer
	p := ws.ps()
	p.take = func(ctx context.Context, login, plan string) ([]api.PreReviewFinding, error) {
		if block != nil {
			select {
			case <-block:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		var out []api.PreReviewFinding
		for i := 0; i < finds[login]; i++ {
			out = append(out, api.PreReviewFinding{ID: "f" + string(rune('1'+i)), Say: "Stop after 5 tries, then flag the invoice", From: "a1", FromText: "retries need a cap"})
		}
		return out, nil
	}
	p.respond = func(_ api.Work, a planAnswer) error {
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
		return nil
	}
	p.dialogUp = func(api.Work) bool { return false }
	return func() []planAnswer {
		mu.Lock()
		defer mu.Unlock()
		return append([]planAnswer(nil), got...)
	}
}

func presentPlan(text string) api.Guard {
	return api.Guard{Tool: "ExitPlanMode", Input: map[string]any{"plan": text}}
}

func (ws *wfServer) planRound(t *testing.T, phase string) api.WorkflowRun {
	t.Helper()
	var got api.WorkflowRun
	waitFor(t, "a plan round "+phase, func() bool {
		runs, _ := ws.Store.Runs("w-1234")
		for _, r := range runs {
			if r.Planning != nil && r.Planning.Phase == phase {
				got = r
				return true
			}
		}
		return false
	})
	return got
}

// With no rule holding it, a presented plan goes straight to Claude
// Code's dialog: Lasagna holds nothing. A show rule's takes fill in on
// the card, and Approve and address answers the dialog the "manually
// approve edits" way and tells the agent the checked concerns.
func TestPlanGoesToTheDialog(t *testing.T) {
	ws, w, _ := planSetup(t, "", nil, nil)
	if d := ws.guard(t, presentPlan("1. Retry every 5 minutes.")); d.Decision != "" {
		t.Fatalf("a plan with no rule was held: %+v", d)
	}
	if runs, _ := ws.Store.Runs(w.ID); len(runs) != 0 {
		t.Fatalf("a round with no rule: %+v", runs)
	}

	ws, w, got := planSetup(t, api.OutcomeShow, map[string]int{"dortiz": 1}, nil)
	if d := ws.guard(t, presentPlan("1. Store failed deliveries.\n2. Retry every 5 minutes.")); d.Decision != "" {
		t.Fatalf("a show rule held the plan: %+v", d)
	}
	run := ws.planRound(t, api.PlanReady)
	if pr := run.Planning; pr.Version != 1 || len(pr.Takes) != 2 || len(pr.Takes[0].Concerns) != 1 {
		t.Fatalf("round = %+v", pr)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanAddress, Run: run.ID, Concerns: []string{"dortiz/f1"}}); err != nil {
		t.Fatal(err)
	}
	if a := got(); len(a) != 1 || !a[0].Approve || a[0].Auto {
		t.Fatalf("answered %+v", a)
	}
	_ = ws.Hook(api.Hook{Work: w.ID, Event: "Stop"})
	waitFor(t, "the agent told", func() bool { return len(ws.told()) == 1 })
	if told := ws.told(); !strings.Contains(told[0], "1. From Dana Ortiz's review profile (simulated): Stop after 5 tries") {
		t.Fatalf("told %q", told)
	}

	// Claude Code 2.1.339's dialog: option 1 is auto mode, 2 keeps edits
	// asked for.
	p := api.Prompt{Options: []api.PromptOption{{Key: "1", Label: "Yes, and use auto mode"}, {Key: "2", Label: "Yes, manually approve edits"}}}
	if ApproveKey(p) != "2" || AutoKey(p) != "1" {
		t.Fatalf("keys %s %s", ApproveKey(p), AutoKey(p))
	}
}

// Revise first: the plan is held back while the takes run and the agent
// is told what they raised. One round: the revision goes to the user's
// dialog, and is never sent back to the takes again.
func TestPlanReviseOneRound(t *testing.T) {
	ws, _, _ := planSetup(t, api.OutcomeRevise, map[string]int{"dortiz": 1}, nil)
	d := ws.guard(t, presentPlan("1. Retry every 5 minutes."))
	if d.Decision != "deny" || !strings.Contains(d.Reason, "getting takes on this plan from Dana's and Priya's review profiles (simulated)") {
		t.Fatalf("first presentation: %+v", d)
	}
	ws.planRound(t, api.PlanSent)
	// The held agent ends its turn; what Lasagna has for it goes in then.
	if err := ws.Hook(api.Hook{Work: "w-1234", Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	told := ws.told()
	if len(told) != 1 || !strings.Contains(told[0], "From Dana Ortiz's review profile (simulated):\n1. Stop after 5 tries") ||
		!strings.Contains(told[0], "From Priya Shah's review profile (simulated): no concerns") || !strings.Contains(told[0], "present your plan again with ExitPlanMode") {
		t.Fatalf("told %q", told)
	}
	for i := 0; i < 2; i++ {
		if d := ws.guard(t, presentPlan("1. Retry 5 times, then flag it.")); d.Decision != "" {
			t.Fatalf("presentation %d after the round: %+v", i+2, d)
		}
	}
	if r := ws.planRound(t, api.PlanRevised); r.Planning.Revised != "1. Retry 5 times, then flag it." || r.Planning.Version != 2 {
		t.Fatalf("revised = %+v", r.Planning)
	}
	if len(ws.told()) != 1 {
		t.Fatalf("a second round: %q", ws.told())
	}
}

// Takes that don't come back never hold a plan up: a show round gets a
// note, and a revise round lets the next presentation on to the user.
func TestPlanTimeoutNeverBlocks(t *testing.T) {
	old := planTimeout
	planTimeout = 50 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { planTimeout = old; close(block) })

	ws, _, _ := planSetup(t, api.OutcomeShow, nil, block)
	ws.guard(t, presentPlan("1. Retry."))
	run := ws.planRound(t, api.PlanTimedOut)
	if !strings.Contains(run.Planning.Note, "ran past") || run.Planning.Takes[0].State != api.PreReviewFailed {
		t.Fatalf("round = %+v", run.Planning)
	}

	ws, _, _ = planSetup(t, api.OutcomeRevise, nil, block)
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Decision != "deny" {
		t.Fatalf("revise didn't hold for its takes: %+v", d)
	}
	ws.planRound(t, api.PlanTimedOut)
	_ = ws.Hook(api.Hook{Work: "w-1234", Event: "Stop"})
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	if told := ws.told(); len(told) != 1 || !strings.Contains(told[0], "didn't finish") {
		t.Fatalf("told %q", told)
	}
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Decision != "" {
		t.Fatalf("the revision didn't go to the user: %+v", d)
	}
}

// A take still running when the plan starts never hangs: once it's back,
// the card has its concerns, and Send to agent types them as a message and
// ends the run.
func TestPlanTakesAfterApprovalSendAsMessage(t *testing.T) {
	block := make(chan struct{})
	ws, w, _ := planSetup(t, "", map[string]int{"dortiz": 2}, block)
	ws.guard(t, presentPlan("1. Retry."))
	if _, err := ws.PlanTakeNow(w.ID, "dortiz"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanStart}); err != nil {
		t.Fatal(err)
	}
	_ = ws.Hook(api.Hook{Work: w.ID, Event: "PostToolUse", Payload: map[string]any{"tool_name": "ExitPlanMode"}})
	if r := ws.planRound(t, api.PlanApproved); r.State != api.RunRunning {
		t.Fatalf("approved with a take running: %s", r.State)
	}
	close(block)
	run := ws.planRound(t, api.PlanAfter)
	if run.State != api.RunDone || len(run.Planning.Takes[0].Concerns) != 2 {
		t.Fatalf("after = %+v", run)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanSend, Run: run.ID, Concerns: []string{"dortiz/f2"}}); err != nil {
		t.Fatal(err)
	}
	// It goes in once the agent ends its turn.
	_ = ws.Hook(api.Hook{Work: w.ID, Event: "Stop"})
	waitFor(t, "the agent told", func() bool { return len(ws.told()) == 1 })
	told := ws.told()
	if last := told[len(told)-1]; !strings.Contains(last, "1. From Dana Ortiz's review profile (simulated): Stop after 5 tries") || strings.Contains(last, "2.") {
		t.Fatalf("told %q", told)
	}
	if r := ws.planRound(t, api.PlanApproved); strings.Join(r.Planning.Takes[0].Sent, ",") != "f2" || r.State != api.RunDone {
		t.Fatalf("sent = %+v", r)
	}
}
