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

// answered is what the plan dialog was answered with.
type answered struct {
	approve  bool
	feedback string
}

// planSetup is a plan rule on billing-service with takes from Dana and
// Priya in mode, and a take that answers with finds' concerns, or waits
// on block. The dialog's answers are kept, not pressed.
func planSetup(t *testing.T, mode string, finds map[string]int, block chan struct{}) (*wfServer, api.Work, *[]answered) {
	t.Helper()
	ws := newWFServer(t)
	for _, p := range []api.Teammate{{Login: "dortiz", Name: "Dana Ortiz"}, {Login: "pshah", Name: "Priya Shah"}} {
		p.Asks = []api.ProfileLine{{ID: "a1", Text: "retries need a cap"}}
		if err := teammates.Save(teammates.Dir(ws.StateDir), teammates.File{Profile: p}); err != nil {
			t.Fatal(err)
		}
	}
	ws.rules(t, api.Workflow{Name: "Plan review", Trigger: api.WorkflowTrigger{Kind: api.TriggerPlanReady},
		Actions: []api.WorkflowAction{{Kind: api.ActionPreReview, Teammates: []string{"dortiz", "pshah"}, Outcome: mode}}})
	w := ws.work(t, api.StatusWorking)
	var mu sync.Mutex
	got := &[]answered{}
	p := ws.ps()
	p.take = func(ctx context.Context, login, plan string) ([]api.PreReviewFinding, error) {
		if block != nil {
			select {
			case <-block:
			case <-ctx.Done():
			}
			return nil, ctx.Err()
		}
		var out []api.PreReviewFinding
		for i := 0; i < finds[login]; i++ {
			out = append(out, api.PreReviewFinding{ID: "f" + string(rune('1'+i)), Say: "Stop after 5 tries, then flag the invoice", From: "a1", FromText: "retries need a cap"})
		}
		return out, nil
	}
	p.respond = func(_ api.Work, _ string, approve bool, feedback string) error {
		mu.Lock()
		*got = append(*got, answered{approve, feedback})
		mu.Unlock()
		return nil
	}
	return ws, w, got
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

// Show: the plan goes through to its dialog at once and the takes attach
// to its card. Approve and address answers the dialog and tells the agent
// the checked concerns; Send back keeps planning with them as feedback,
// and the next plan is the revision.
func TestPlanShowAttachesTakes(t *testing.T) {
	ws, w, got := planSetup(t, api.OutcomeShow, map[string]int{"dortiz": 2}, nil)
	if d := ws.guard(t, presentPlan("1. Store failed deliveries.\n2. Retry every 5 minutes.")); d.Decision != "" {
		t.Fatalf("show held the plan: %+v", d)
	}
	run := ws.planRound(t, api.PlanReady)
	pr := run.Planning
	if pr.Mode != api.OutcomeShow || len(pr.Takes) != 2 || len(pr.Takes[0].Concerns) != 2 || len(pr.Takes[1].Concerns) != 0 ||
		pr.Takes[0].Concerns[0].FromText != "retries need a cap" || !strings.Contains(pr.Plan, "Retry every 5 minutes") {
		t.Fatalf("round = %+v", pr)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanAddress, Run: run.ID, Concerns: []string{"dortiz/f1"}}); err != nil {
		t.Fatal(err)
	}
	told := ws.told()
	if len(*got) != 1 || !(*got)[0].approve || len(told) != 1 || !strings.Contains(told[0], "Your plan is approved") ||
		!strings.Contains(told[0], "1. Dana Ortiz: Stop after 5 tries") || strings.Contains(told[0], "2.") {
		t.Fatalf("answered %+v, told %q", *got, told)
	}
	if run = ws.planRound(t, api.PlanApproved); strings.Join(run.Planning.Takes[0].Sent, ",") != "f1" {
		t.Fatalf("sent = %v", run.Planning.Takes[0].Sent)
	}

	// The next plan gets a new round; this time it goes back.
	ws.guard(t, presentPlan("1. Retry with a cap."))
	waitFor(t, "a second round", func() bool {
		runs, _ := ws.Store.Runs(w.ID)
		return len(runs) == 2 && runs[1].Planning.Phase == api.PlanReady
	})
	runs, _ := ws.Store.Runs(w.ID)
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanSendBack, Run: runs[1].ID, Concerns: []string{"dortiz/f1", "dortiz/f2"}}); err != nil {
		t.Fatal(err)
	}
	if last := (*got)[len(*got)-1]; last.approve || !strings.HasPrefix(last.feedback, "Revise the plan") ||
		!strings.Contains(last.feedback, "Dana Ortiz: (1) Stop after 5 tries") || strings.Contains(last.feedback, "\n") {
		t.Fatalf("send back answered %+v", last)
	}
	ws.planRound(t, api.PlanSent)
	if d := ws.guard(t, presentPlan("1. Retry 5 times, then flag it.")); d.Decision != "" {
		t.Fatalf("the revision was held: %+v", d)
	}
	if r := ws.planRound(t, api.PlanRevised); r.Planning.Revised != "1. Retry 5 times, then flag it." || len(r.Planning.Takes[0].Sent) != 2 {
		t.Fatalf("revised = %+v", r.Planning)
	}
}

// Revise first: the plan is held while the takes run, the agent is told
// what they raised, and the revised plan goes through. One round: it
// never holds again.
func TestPlanReviseOneRound(t *testing.T) {
	ws, _, _ := planSetup(t, api.OutcomeRevise, map[string]int{"dortiz": 1}, nil)
	d := ws.guard(t, presentPlan("1. Retry every 5 minutes."))
	if d.Decision != "deny" || !strings.Contains(d.Reason, "getting teammates' takes on this plan (from Dana and Priya)") ||
		!strings.Contains(d.Reason, "then present it again") {
		t.Fatalf("first presentation: %+v", d)
	}
	ws.planRound(t, api.PlanSent)
	// The held agent ends its turn; what Lasagna has for it goes in then.
	if err := ws.Hook(api.Hook{Work: "w-1234", Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	told := ws.told()
	if len(told) != 1 || !strings.Contains(told[0], "Dana Ortiz (@dortiz):\n1. Stop after 5 tries") ||
		!strings.Contains(told[0], "Priya Shah (@pshah): no concerns") || !strings.Contains(told[0], "present your plan again with ExitPlanMode") {
		t.Fatalf("told %q", told)
	}
	for i := 0; i < 2; i++ {
		if d := ws.guard(t, presentPlan("1. Retry 5 times, then flag it.")); d.Decision != "" {
			t.Fatalf("presentation %d after the round was held: %+v", i+2, d)
		}
	}
	if r := ws.planRound(t, api.PlanRevised); r.Planning.Revised != "1. Retry 5 times, then flag it." || strings.Join(r.Planning.Takes[0].Sent, ",") != "f1" {
		t.Fatalf("revised = %+v", r.Planning)
	}
	if len(ws.told()) != 1 {
		t.Fatalf("a second round: %q", ws.told())
	}
}

// Takes that don't come back never hold a plan up: approving works while
// they run, a show round shows the plan with a note, and a revise round
// lets the next presentation through.
func TestPlanTimeoutNeverBlocks(t *testing.T) {
	old := planTimeout
	planTimeout = 50 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { planTimeout = old; close(block) })

	ws, w, got := planSetup(t, api.OutcomeShow, nil, block)
	ws.guard(t, presentPlan("1. Retry."))
	run := ws.planRound(t, api.PlanTimedOut)
	if !strings.Contains(run.Planning.Note, "ran past") || run.Planning.Takes[0].State != api.PreReviewFailed {
		t.Fatalf("round = %+v", run.Planning)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanApprove}); err != nil || len(*got) != 1 || !(*got)[0].approve {
		t.Fatalf("approve: %v %+v", err, *got)
	}

	ws, _, _ = planSetup(t, api.OutcomeRevise, nil, block)
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Decision != "deny" {
		t.Fatalf("revise didn't hold: %+v", d)
	}
	ws.planRound(t, api.PlanTimedOut)
	_ = ws.Hook(api.Hook{Work: "w-1234", Event: "Stop"})
	if told := ws.told(); len(told) != 1 || !strings.Contains(told[0], "didn't finish") {
		t.Fatalf("told %q", told)
	}
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Decision != "" {
		t.Fatalf("held after the timeout: %+v", d)
	}
}
