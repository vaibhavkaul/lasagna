package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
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

func (ws *wfServer) status(t *testing.T) string {
	t.Helper()
	w, err := ws.Store.Get("w-1234")
	if err != nil {
		t.Fatal(err)
	}
	return w.Status + "/" + w.StatusDetail
}

// A presented plan is held for the user while a show rule's takes fill in
// on its card. Send feedback types the words and the checked concerns into
// the agent; its next plan is held again as version 2. Start tells the
// agent to present it again, lets that through and approves the dialog
// the "manually approve edits" way.
func TestPlanHeldUntilStart(t *testing.T) {
	ws, w, got := planSetup(t, api.OutcomeShow, map[string]int{"dortiz": 1}, nil)
	d := ws.guard(t, presentPlan("1. Store failed deliveries.\n2. Retry every 5 minutes."))
	if d.Decision != "deny" || d.Reason != workflows.PlanHeldReason {
		t.Fatalf("the plan wasn't held: %+v", d)
	}
	run := ws.planRound(t, api.PlanReady)
	if pr := run.Planning; !pr.Held || pr.Version != 1 || len(pr.Takes) != 2 || len(pr.Takes[0].Concerns) != 1 || run.State != api.RunDone {
		t.Fatalf("round = %+v (%s)", pr, run.State)
	}
	// The agent stops: the plan still waits on the user.
	if err := ws.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if st := ws.status(t); st != api.StatusNeedsInput+"/"+api.PlanReadyDetail {
		t.Fatalf("status = %s", st)
	}

	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanFeedback, Run: run.ID, Text: "Use the job queue.", Concerns: []string{"dortiz/f1"}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent told", func() bool { return len(ws.told()) == 1 })
	if told := ws.told(); len(told) != 1 || !strings.Contains(told[0], "Use the job queue.") ||
		!strings.Contains(told[0], "1. From Dana Ortiz's review profile (simulated): Stop after 5 tries") || !strings.Contains(told[0], "don't start the work") {
		t.Fatalf("told %q", told)
	}
	ws.planRound(t, api.PlanSent)
	if d := ws.guard(t, presentPlan("1. Queue failed deliveries on the job queue.")); d.Decision != "deny" {
		t.Fatalf("the revision wasn't held: %+v", d)
	}
	run = ws.planRound(t, api.PlanRevised)
	if pr := run.Planning; !pr.Held || pr.Version != 2 || pr.Revised != "1. Queue failed deliveries on the job queue." || len(pr.Takes[0].Sent) != 1 {
		t.Fatalf("revised = %+v", pr)
	}

	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanStart}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent told to start", func() bool { return len(ws.told()) == 2 })
	if told := ws.told(); len(told) != 2 || told[1] != workflows.PlanStartMessage {
		t.Fatalf("told %q", told)
	}
	ws.planRound(t, api.PlanStarting)
	if d := ws.guard(t, presentPlan("1. Queue failed deliveries on the job queue.")); d.Decision != "" {
		t.Fatalf("the plan was held after Start: %+v", d)
	}
	waitFor(t, "the dialog answered", func() bool { return len(got()) == 1 })
	if a := got()[0]; !a.Approve || a.Auto || a.Wait == 0 {
		t.Fatalf("answered %+v", a)
	}
	_ = ws.Hook(api.Hook{Work: w.ID, Event: "PostToolUse", Payload: map[string]any{"tool_name": "ExitPlanMode"}})
	if run = ws.planRound(t, api.PlanApproved); run.Planning.Held || run.Planning.Start != api.StartManual {
		t.Fatalf("approved = %+v", run.Planning)
	}

	// Claude Code 2.1.339's dialog: option 1 is auto mode, 2 keeps edits
	// asked for.
	p := api.Prompt{Options: []api.PromptOption{{Key: "1", Label: "Yes, and use auto mode"}, {Key: "2", Label: "Yes, manually approve edits"}}}
	if ApproveKey(p) != "2" || AutoKey(p) != "1" {
		t.Fatalf("keys %s %s", ApproveKey(p), AutoKey(p))
	}
}

// The user answers a held plan in the terminal: the agent's next
// presentation goes through to Claude Code's own dialog, unanswered by
// Lasagna, and the card no longer waits for Start.
func TestPlanAnsweredInTerminal(t *testing.T) {
	ws, w, got := planSetup(t, "", nil, nil)
	if d := ws.guard(t, presentPlan("1. Retry every 5 minutes.")); d.Reason != workflows.PlanHeldReason {
		t.Fatalf("the plan wasn't held: %+v", d)
	}
	ws.planRound(t, api.PlanReady)
	if err := ws.Hook(api.Hook{Work: w.ID, Event: "UserPromptSubmit", Payload: map[string]any{"prompt": "go"}}); err != nil {
		t.Fatal(err)
	}
	if d := ws.guard(t, presentPlan("1. Retry every 5 minutes.")); d.Decision != "" {
		t.Fatalf("the plan was held after the user answered in the terminal: %+v", d)
	}
	if run := ws.planRound(t, api.PlanRevised); run.Planning.Held {
		t.Fatalf("round = %+v", run.Planning)
	}
	time.Sleep(50 * time.Millisecond)
	if a := got(); len(a) != 0 {
		t.Fatalf("Lasagna answered the dialog: %+v", a)
	}
}

// Revise first: the plan is held back while the takes run and the agent
// is told what they raised. One round: the revision goes to the user,
// held, and is never sent back to the takes again.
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
		if d := ws.guard(t, presentPlan("1. Retry 5 times, then flag it.")); d.Reason != workflows.PlanHeldReason {
			t.Fatalf("presentation %d after the round: %+v", i+2, d)
		}
	}
	if r := ws.planRound(t, api.PlanRevised); r.Planning.Revised != "1. Retry 5 times, then flag it." || !r.Planning.Held || r.Planning.Version != 2 {
		t.Fatalf("revised = %+v", r.Planning)
	}
	if len(ws.told()) != 1 {
		t.Fatalf("a second round: %q", ws.told())
	}
}

// Takes that don't come back never hold a plan up: a held plan shows with
// a note and starts, and a revise round lets the next presentation on to
// the user.
func TestPlanTimeoutNeverBlocks(t *testing.T) {
	old := planTimeout
	planTimeout = 50 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { planTimeout = old; close(block) })

	ws, w, _ := planSetup(t, api.OutcomeShow, nil, block)
	ws.guard(t, presentPlan("1. Retry."))
	run := ws.planRound(t, api.PlanTimedOut)
	if !strings.Contains(run.Planning.Note, "ran past") || run.Planning.Takes[0].State != api.PreReviewFailed || !run.Planning.Held {
		t.Fatalf("round = %+v", run.Planning)
	}
	if _, err := ws.PlanAct(w.ID, api.PlanAction{Action: api.PlanStart}); err != nil {
		t.Fatal(err)
	}

	ws, _, _ = planSetup(t, api.OutcomeRevise, nil, block)
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Decision != "deny" || d.Reason == workflows.PlanHeldReason {
		t.Fatalf("revise didn't hold for its takes: %+v", d)
	}
	ws.planRound(t, api.PlanTimedOut)
	_ = ws.Hook(api.Hook{Work: "w-1234", Event: "Stop"})
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	if told := ws.told(); len(told) != 1 || !strings.Contains(told[0], "didn't finish") {
		t.Fatalf("told %q", told)
	}
	if d := ws.guard(t, presentPlan("1. Retry.")); d.Reason != workflows.PlanHeldReason {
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
	ws.guard(t, presentPlan("1. Retry."))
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
	// It goes in once the agent ends its turn, after Start's message.
	_ = ws.Hook(api.Hook{Work: w.ID, Event: "Stop"})
	waitFor(t, "the agent told", func() bool { return len(ws.told()) == 2 })
	told := ws.told()
	if last := told[len(told)-1]; !strings.Contains(last, "1. From Dana Ortiz's review profile (simulated): Stop after 5 tries") || strings.Contains(last, "2.") {
		t.Fatalf("told %q", told)
	}
	if r := ws.planRound(t, api.PlanApproved); strings.Join(r.Planning.Takes[0].Sent, ",") != "f2" || r.State != api.RunDone {
		t.Fatalf("sent = %+v", r)
	}
}

// A held plan's card survives a restart: the round comes back from the
// store, the work still waits on it, and Start works.
func TestPlanHeldSurvivesRestart(t *testing.T) {
	ws, w, _ := planSetup(t, "", nil, nil)
	ws.guard(t, presentPlan("1. Retry."))
	ws.planRound(t, api.PlanReady)

	path := filepath.Join(ws.dir, "test.db")
	ws.Store.Close()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	again := &wfServer{dir: ws.dir}
	again.Server = &Server{Store: db, StateDir: ws.dir}
	again.TypeInto = ws.TypeInto
	got := fakePlanDialog(again, nil, nil)

	if !again.planHeld(w.ID) {
		t.Fatal("the held plan was lost in the restart")
	}
	if run := again.planRound(t, api.PlanReady); !run.Planning.Held {
		t.Fatalf("round = %+v", run.Planning)
	}
	if _, err := again.PlanAct(w.ID, api.PlanAction{Action: api.PlanStartAuto}); err != nil {
		t.Fatal(err)
	}
	if d := again.guard(t, presentPlan("1. Retry.")); d.Decision != "" {
		t.Fatalf("held after Start: %+v", d)
	}
	waitFor(t, "the dialog answered", func() bool { return len(got()) == 1 })
	if !got()[0].Auto {
		t.Fatalf("answered %+v", got()[0])
	}
}
