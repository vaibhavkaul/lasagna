package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Plans: the agent calls ExitPlanMode and Claude Code shows its own plan
// dialog. The user answers it in the terminal, or on the plan's card,
// which answers the dialog for them and can get teammates' takes on it.
//
// Plan rules: a rule waiting for "A plan is ready" gets the named
// teammates' takes on that plan, side by side. Show (the default) runs
// them on the held plan and they fill in on the card. Revise holds the
// plan back from the user (denies the call, saying why) while the takes
// run, then tells the agent what they raised, to address before
// presenting the plan again; that revision goes to the dialog, and its
// card says whose takes shaped it.
//
// A round is per (rule, work), or one of its own for a take got from the
// card. It lives in memory and in the store, so a card survives a
// restart, and ends when the plan is approved (the PostToolUse of
// ExitPlanMode). Takes that come back after that never hang: their
// concerns can go to the agent as a message.
//
// Plan rules run only for works on the machine with the teammates (this
// Mac), as Before rules do.

// planTimeout bounds a round's takes. Past it the plan shows as it is,
// with a note: takes never hold up approving a plan.
var planTimeout = 3 * time.Minute

type planKey struct{ rule, work string }

type planRound struct {
	run    api.WorkflowRun
	closed bool
	// started is when the round's first takes started.
	started time.Time
}

// planAnswer is how the plan dialog is answered: approve (in auto mode,
// or the way that keeps edits asked for), or keep planning with feedback.
type planAnswer struct {
	Seen     string
	Approve  bool
	Auto     bool
	Feedback string
}

type planState struct {
	mu     sync.Mutex
	loaded bool
	rounds map[planKey]*planRound
	// last is each work's plan as last presented, for a take got from
	// the card with no round.
	last map[string]string
	// take runs one teammate's take on a plan; respond answers the plan
	// dialog; dialogUp says whether it is on screen. Tests swap them.
	take     func(ctx context.Context, login, plan string) ([]api.PreReviewFinding, error)
	respond  func(w api.Work, a planAnswer) error
	dialogUp func(w api.Work) bool
}

var planStates sync.Map // *Server -> *planState

func (s *Server) ps() *planState {
	v, _ := planStates.LoadOrStore(s, &planState{rounds: map[planKey]*planRound{}, last: map[string]string{}})
	p := v.(*planState)
	p.mu.Lock()
	if p.take == nil {
		p.take = s.planTake
	}
	if p.respond == nil {
		p.respond = s.respondPlan
	}
	if p.dialogUp == nil {
		p.dialogUp = func(w api.Work) bool {
			d, _, err := s.readPrompt(w)
			return err == nil && d != nil && d.Prompt.Kind == api.PromptPlan
		}
	}
	var fixed []api.WorkflowRun
	if !p.loaded {
		p.loaded = true
		fixed = s.loadPlanRounds(p)
	}
	p.mu.Unlock()
	for _, run := range fixed {
		_ = s.Store.UpdateRun(run)
	}
	return p
}

// loadPlanRounds picks up the rounds still open when the daemon last
// stopped: takes that were running then didn't finish. p.mu is held; it
// returns the runs it changed, to save.
func (s *Server) loadPlanRounds(p *planState) []api.WorkflowRun {
	if s.Store == nil {
		return nil
	}
	runs, err := s.Store.OpenPlanRuns()
	if err != nil {
		return nil
	}
	var fixed []api.WorkflowRun
	for _, run := range runs {
		pr := run.Planning
		changed := false
		for i := range pr.Takes {
			if pr.Takes[i].State == api.PreReviewRunning {
				pr.Takes[i].State, pr.Takes[i].Error = api.PreReviewFailed, "Lasagna restarted while it ran"
				changed = true
			}
		}
		if pr.Phase == api.PlanTaking {
			pr.Phase, changed = api.PlanReady, true
		}
		if pr.Held || pr.Phase == "starting" {
			// Lasagna held plans for a Start button before: the plan is
			// with Claude Code's dialog now, if anywhere.
			pr.Held, pr.Phase, changed = false, api.PlanEnded, true
		}
		if run.State == api.RunRunning {
			run.State, changed = api.RunDone, true
		}
		if changed {
			fixed = append(fixed, run)
		}
		k := planKey{run.Rule, run.Work}
		if run.Rule == "" {
			k.rule = "take:" + run.ID
		}
		p.rounds[k] = &planRound{run: run, started: time.Unix(run.Created, 0)}
		p.last[run.Work] = latestPlan(pr)
	}
	return fixed
}

// snap is a copy of the round's run to save or send once p.mu is let go:
// the takes go on changing under the lock.
func (rd *planRound) snap() api.WorkflowRun {
	run := rd.run
	run.Did = append([]string(nil), run.Did...)
	if run.Planning != nil {
		pr := *run.Planning
		pr.Takes = make([]api.PlanTake, len(run.Planning.Takes))
		for i, t := range run.Planning.Takes {
			t.Concerns = append([]api.PreReviewFinding(nil), t.Concerns...)
			t.Sent = append([]string(nil), t.Sent...)
			pr.Takes[i] = t
		}
		run.Planning = &pr
	}
	return run
}

// latestPlan is the round's plan as last presented.
func latestPlan(pr *api.PlanRound) string {
	if pr.Revised != "" {
		return pr.Revised
	}
	return pr.Plan
}

// planTake runs one teammate's take on a plan as a headless Claude call.
func (s *Server) planTake(ctx context.Context, login, plan string) ([]api.PreReviewFinding, error) {
	t, err := s.teammate(login)
	if err != nil {
		return nil, err
	}
	if len(t.Asks)+len(t.Style)+len(t.Blocks) == 0 {
		return nil, errNoProfile
	}
	f, _, err := teammates.Take(ctx, t, teammates.TakeInput{Stage: api.TakePlan, Plan: plan})
	return f, err
}

// planRules are the plan rules that are on and watch the work.
func (s *Server) planRules(w api.Work) []api.Workflow {
	if s.config().Remote.Main != "" || isRemote(w.ID) {
		return nil
	}
	here := s.hereName()
	var out []api.Workflow
	for _, r := range s.readRules(s.rulesPath()) {
		if r.On && r.Trigger.Kind == api.TriggerPlanReady && workflows.InScope(r.Scope, w, here) {
			out = append(out, r)
		}
	}
	return out
}

func readPlanFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

// guardPlan is the guard's part for plans: a deny while a revise round
// holds the plan for its takes; else the call goes through to Claude
// Code's plan dialog, and the work's open rounds take the plan.
func (s *Server) guardPlan(w api.Work, g api.Guard) (api.GuardDecision, bool) {
	if s.config().Remote.Main != "" || isRemote(w.ID) {
		return api.GuardDecision{}, false
	}
	plan := workflows.PlanOf(g.Input, readPlanFile)
	p := s.ps()
	p.mu.Lock()
	p.last[w.ID] = plan
	p.mu.Unlock()
	var holding, waiting []string
	for _, r := range s.planRules(w) {
		names, still := s.presented(r, w, plan)
		if still {
			waiting = appendNew(waiting, names...)
		} else {
			holding = appendNew(holding, names...)
		}
	}
	var parts []string
	if len(holding) > 0 {
		parts = append(parts, workflows.PlanHoldReason(holding))
	}
	if len(waiting) > 0 {
		parts = append(parts, workflows.PlanStillHolding(waiting))
	}
	if len(parts) > 0 {
		// Held for the takes: no dialog shows, whatever the status hook
		// said.
		_ = s.setStatus(w.ID, api.StatusWorking, "")
		return api.GuardDecision{Decision: "deny", Reason: strings.Join(parts, " ")}, true
	}
	s.presentPlan(w, plan)
	return api.GuardDecision{}, false
}

// workRounds are the work's open rounds. p.mu is held.
func (p *planState) workRounds(workID string) []*planRound {
	var out []*planRound
	for k, rd := range p.rounds {
		if k.work == workID && !rd.closed {
			out = append(out, rd)
		}
	}
	return out
}

// presentPlan sees a plan go on to Claude Code's dialog: every open round
// of the work takes it as its latest version.
func (s *Server) presentPlan(w api.Work, plan string) {
	p := s.ps()
	p.mu.Lock()
	var changed []api.WorkflowRun
	var open []*planRound
	for _, rd := range p.workRounds(w.ID) {
		if rd.run.Planning.Phase == api.PlanAfter {
			// Takes on an approved plan, never sent: a new plan replaces
			// them.
			rd.closed = true
			rd.run.Planning.Phase, rd.run.Planning.Note, rd.run.State = api.PlanEnded, "a newer plan came", api.RunDone
			changed = append(changed, rd.snap())
			continue
		}
		open = append(open, rd)
	}
	for _, rd := range open {
		pr := rd.run.Planning
		if pr.Version == 0 {
			pr.Version = 1
		}
		if latestPlan(pr) != plan {
			pr.Version++
			pr.Revised = plan
		}
		if pr.Phase == api.PlanSent {
			pr.Phase = api.PlanRevised
		}
		rd.run.Updated = time.Now().Unix()
		changed = append(changed, rd.snap())
	}
	p.mu.Unlock()
	for _, run := range changed {
		s.savePlanRun(run)
	}
}

// presented handles a rule seeing a plan presented. It returns the names
// it holds the plan for: a new revise round's (still false), or a revise
// round's whose takes still run (still true). None lets the plan on to
// the user: a rule's open round takes it as its next version.
func (s *Server) presented(r api.Workflow, w api.Work, plan string) (names []string, still bool) {
	p := s.ps()
	mode := workflows.PlanMode(r)
	k := planKey{r.ID, w.ID}
	p.mu.Lock()
	rd := p.rounds[k]
	if rd != nil && !rd.closed {
		pr := rd.run.Planning
		if mode == api.OutcomeRevise && pr.Phase == api.PlanTaking {
			names := takeNames(pr.Takes)
			p.mu.Unlock()
			return names, true
		}
		p.mu.Unlock()
		return nil, false
	}
	p.mu.Unlock()
	rd = s.startPlanRound(r, w, plan, mode)
	if rd == nil || mode != api.OutcomeRevise {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return takeNames(rd.run.Planning.Takes), false
}

func takeNames(takes []api.PlanTake) []string {
	var out []string
	for _, t := range takes {
		out = append(out, teammates.FirstName(api.Teammate{Login: t.Login, Name: t.Name}))
	}
	return out
}

// startPlanRound records a rule's round, runs its other actions and starts
// its takes. A rule with no takes only runs its actions: no round.
func (s *Server) startPlanRound(r api.Workflow, w api.Work, text, mode string) *planRound {
	var logins []string
	var others []api.WorkflowAction
	for _, a := range r.Actions {
		if a.Kind == api.ActionPreReview {
			logins = appendNew(logins, workflows.TeammatesOf(a)...)
		} else {
			others = append(others, a)
		}
	}
	v := workflows.ValuesFor(w, workflows.Event{})
	run := api.WorkflowRun{Rule: r.ID, RuleName: r.Name, Work: w.ID, WorkSummary: w.Summary, Trigger: r.Trigger.Kind,
		Why: "the agent presented a plan", State: api.RunRunning, Plan: plan(r, v), Created: time.Now().Unix()}
	if len(logins) > 0 {
		run.Planning = &api.PlanRound{Mode: mode, Phase: api.PlanTaking, Plan: text, Takes: []api.PlanTake{}, Version: 1}
		for _, l := range logins {
			run.Planning.Takes = append(run.Planning.Takes, s.newPlanTake(l))
		}
	} else {
		run.State = api.RunDone
	}
	saved, err := s.Store.AddRun(run, "", "")
	if err == nil {
		run = saved
	}
	ev := workflows.Event{Trigger: r.Trigger.Kind, Why: run.Why}
	go func() {
		for _, a := range others {
			if _, err := s.act(w, a, ev, r, run.ID); err != nil {
				s.notice(api.Notice{Work: w.ID, Title: r.Name + " couldn't finish", Body: err.Error()})
			}
		}
	}()
	if run.Planning == nil {
		s.runChanged(run)
		return nil
	}
	rd := &planRound{run: run, started: time.Now()}
	p := s.ps()
	p.mu.Lock()
	p.rounds[planKey{r.ID, w.ID}] = rd
	p.mu.Unlock()
	s.runChanged(run)
	go s.runPlanTakes(rd, w, 0)
	return rd
}

func (s *Server) newPlanTake(login string) api.PlanTake {
	t := s.teammateOr(login)
	_, err := os.Stat(teammates.AvatarPath(s.tmDir(), t.Login))
	return api.PlanTake{Login: t.Login, Name: t.Name, Avatar: err == nil, State: api.PreReviewRunning, Concerns: []api.PreReviewFinding{}}
}

// savePlanRun keeps a round's run and tells the clients.
func (s *Server) savePlanRun(run api.WorkflowRun) {
	_ = s.Store.UpdateRun(run)
	s.runChanged(run)
}

// runPlanTakes runs a round's takes from index from on, side by side, for
// at most planTimeout from when the round started. The first batch then
// settles the round: ready (show), or the agent told (revise).
func (s *Server) runPlanTakes(rd *planRound, w api.Work, from int) {
	p := s.ps()
	p.mu.Lock()
	takes := append([]api.PlanTake{}, rd.run.Planning.Takes[from:]...)
	plan := rd.run.Planning.Plan
	deadline := rd.started.Add(planTimeout)
	if from > 0 {
		deadline = time.Now().Add(planTimeout)
	}
	take := p.take
	p.mu.Unlock()

	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	done := make(chan struct{}, len(takes))
	for i, t := range takes {
		go func(i int, login string) {
			found, err := take(ctx, login, plan)
			p.mu.Lock()
			tk := &rd.run.Planning.Takes[from+i]
			late := tk.State != api.PreReviewRunning
			if !late {
				tk.State, tk.Concerns = api.PreReviewDone, found
				if tk.Concerns == nil {
					tk.Concerns = []api.PreReviewFinding{}
				}
				if err != nil {
					tk.State, tk.Error = api.PreReviewFailed, err.Error()
				}
				rd.run.Updated = time.Now().Unix()
			}
			run := rd.snap()
			p.mu.Unlock()
			if !late {
				s.savePlanRun(run)
			}
			done <- struct{}{}
		}(i, t.Login)
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
wait:
	for n := 0; n < len(takes); n++ {
		select {
		case <-done:
		case <-timer.C:
			break wait
		}
	}

	p.mu.Lock()
	pr := rd.run.Planning
	ranOut := false
	for i := from; i < from+len(takes); i++ {
		if pr.Takes[i].State == api.PreReviewRunning {
			ranOut = true
			pr.Takes[i].State, pr.Takes[i].Error = api.PreReviewFailed, fmt.Sprintf("it ran past %s", planTimeout.Round(time.Second))
		} else if pr.Takes[i].State == api.PreReviewFailed && strings.Contains(pr.Takes[i].Error, context.DeadlineExceeded.Error()) {
			// It hit the same deadline just before the wait gave up.
			ranOut = true
			pr.Takes[i].Error = fmt.Sprintf("it ran past %s", planTimeout.Round(time.Second))
		}
	}
	if from > 0 || pr.Phase != api.PlanTaking {
		// A take got from the card, or the user acted already: the takes
		// only fill in. Once none runs, the run is done; with no plan
		// held or on screen any more, their concerns can go to the agent.
		rd.run.Updated = time.Now().Unix()
		settle := !anyRunning(pr) && pr.Phase != api.PlanSent
		look := settle && pr.Phase != api.PlanApproved
		dialogUp := p.dialogUp
		p.mu.Unlock()
		if look {
			settle = !dialogUp(w)
		}
		p.mu.Lock()
		if !anyRunning(pr) {
			rd.run.State = api.RunDone
			if settle {
				p.settleAfter(rd)
			}
		}
		run := rd.snap()
		p.mu.Unlock()
		s.savePlanRun(run)
		return
	}
	var results []workflows.TakeResult
	var flagged, clear, failed []string
	for i, t := range pr.Takes {
		tm := s.teammateOr(t.Login)
		res := workflows.TakeResult{Teammate: tm, Findings: t.Concerns, Failed: t.Error}
		results = append(results, res)
		name := teammates.FirstName(tm)
		switch {
		case t.State == api.PreReviewFailed:
			failed = append(failed, name)
			rd.run.Did = append(rd.run.Did, fmt.Sprintf("%s's take didn't finish: %s", name, t.Error))
		case len(t.Concerns) > 0:
			flagged = append(flagged, name)
			rd.run.Did = append(rd.run.Did, fmt.Sprintf("%s: %d %s", name, len(t.Concerns), plural(len(t.Concerns), "concern")))
			if pr.Mode == api.OutcomeRevise {
				for _, c := range t.Concerns {
					pr.Takes[i].Sent = append(pr.Takes[i].Sent, c.ID)
				}
			}
		default:
			clear = append(clear, name)
			rd.run.Did = append(rd.run.Did, name+": no concerns")
		}
	}
	why := "the takes failed"
	if ranOut {
		why = "the takes ran past " + planTimeout.Round(time.Second).String()
	}
	var msg string
	switch {
	case len(flagged) == 0 && len(clear) == 0:
		pr.Phase = api.PlanTimedOut
		pr.Note = "The takes didn't finish (" + why + "), so the plan shows as it is."
		msg = workflows.PlanGaveUpMessage(why)
	case pr.Mode == api.OutcomeRevise && len(flagged) > 0:
		pr.Phase = api.PlanSent
		msg = workflows.PlanReviseMessage(results)
	case pr.Mode == api.OutcomeRevise:
		pr.Phase = api.PlanSent
		msg = workflows.PlanClearMessage(clear)
	default:
		pr.Phase = api.PlanReady
	}
	if len(failed) > 0 && pr.Phase != api.PlanTimedOut {
		pr.Note = fmt.Sprintf("%s's take didn't finish.", workflows.And(failed))
	}
	rd.run.State, rd.run.Updated = api.RunDone, time.Now().Unix()
	run := rd.snap()
	p.mu.Unlock()
	s.savePlanRun(run)
	if pr.Mode == api.OutcomeRevise {
		s.tell(w.ID, msg, api.DeliveryPlan, run.ID)
	}
}

// forgetPlans ends a work's plan rounds: open ones are saved as done, and
// takes still running find their round closed when they come back.
func (s *Server) forgetPlans(workID string) {
	p := s.ps()
	p.mu.Lock()
	var ended []api.WorkflowRun
	for k, rd := range p.rounds {
		if k.work != workID {
			continue
		}
		if !rd.closed {
			rd.closed, rd.run.State, rd.run.Updated = true, api.RunDone, time.Now().Unix()
			ended = append(ended, rd.snap())
		}
		delete(p.rounds, k)
	}
	delete(p.last, workID)
	p.mu.Unlock()
	for _, run := range ended {
		s.savePlanRun(run)
	}
}

// planHolding says whether a revise round holds the work's plan now.
func (s *Server) planHolding(workID string) bool {
	p := s.ps()
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, rd := range p.rounds {
		if k.work == workID && !rd.closed && rd.run.Planning.Mode == api.OutcomeRevise && rd.run.Planning.Phase == api.PlanTaking {
			return true
		}
	}
	return false
}

// planApproved closes a work's open rounds: its plan was approved. A
// round whose takes still run stays open for them: their concerns can go
// to the agent once they're back.
func (s *Server) planApproved(workID string) {
	p := s.ps()
	p.mu.Lock()
	var changed []api.WorkflowRun
	for _, rd := range p.workRounds(workID) {
		pr := rd.run.Planning
		if pr.Phase == api.PlanAfter {
			continue
		}
		pr.Phase, rd.run.Updated = api.PlanApproved, time.Now().Unix()
		if anyRunning(pr) {
			rd.run.State = api.RunRunning
		} else {
			rd.closed, rd.run.State = true, api.RunDone
		}
		changed = append(changed, rd.snap())
	}
	p.mu.Unlock()
	for _, run := range changed {
		s.savePlanRun(run)
	}
}

func anyRunning(pr *api.PlanRound) bool {
	for _, t := range pr.Takes {
		if t.State == api.PreReviewRunning {
			return true
		}
	}
	return false
}

// settleAfter ends a round whose takes are all back when no plan is on
// screen: with concerns not yet sent, it waits on the card for them
// to go to the agent as a message (phase after); else it's done. p.mu is
// held.
func (p *planState) settleAfter(rd *planRound) {
	pr := rd.run.Planning
	unsent := 0
	for _, t := range pr.Takes {
		for _, c := range t.Concerns {
			if !slices.Contains(t.Sent, c.ID) {
				unsent++
			}
		}
	}
	if unsent > 0 {
		rd.closed, pr.Phase = false, api.PlanAfter
		return
	}
	rd.closed, pr.Phase = true, api.PlanApproved
}

// capturePlan closes the work's rounds when ExitPlanMode went through:
// the plan was approved, here or in the terminal.
func (s *Server) capturePlan(h api.Hook) {
	if tool, _ := h.Payload["tool_name"].(string); tool == workflows.ExitPlanTool {
		s.planApproved(h.Work)
	}
}

// openRound is the work's round the card acts on: by run id, or else the
// latest open one. p.mu is held.
func (p *planState) openRound(workID, runID string) *planRound {
	var best *planRound
	for k, rd := range p.rounds {
		if k.work != workID || rd.closed {
			continue
		}
		if runID != "" && rd.run.ID == runID {
			return rd
		}
		if best == nil || rd.started.After(best.started) {
			best = rd
		}
	}
	if runID != "" {
		return nil
	}
	return best
}

var (
	errNoPlanRound = errors.New("those takes aren't with a plan waiting for you any more")
	errNoConcerns  = errors.New("check at least one concern")
	errNoFeedback  = errors.New("say what to change, or check a concern")
	errRemotePlan  = errors.New("teammates' takes on a plan run for works on this machine")
)

// picked is the round's checked concerns, "login/id", in the takes' order.
func picked(s *Server, pr *api.PlanRound, ids []string) ([]workflows.PlanConcern, map[int][]string) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []workflows.PlanConcern
	sent := map[int][]string{}
	for i, t := range pr.Takes {
		tm := s.teammateOr(t.Login)
		for _, c := range t.Concerns {
			if want[t.Login+"/"+c.ID] {
				out = append(out, workflows.PlanConcern{Teammate: tm, Finding: c})
				sent[i] = append(sent[i], c.ID)
			}
		}
	}
	return out, sent
}

// PlanAct does what the plan card's button says: for Claude Code's plan
// dialog, approve the plan, with or without telling the agent the checked
// concerns, or send them back; for takes back after approval, send their
// concerns to the agent or drop them.
func (s *Server) PlanAct(workID string, a api.PlanAction) (api.WorkflowRun, error) {
	if isRemote(workID) {
		return api.WorkflowRun{}, errRemotePlan
	}
	w, err := s.Store.Get(workID)
	if err != nil {
		return api.WorkflowRun{}, err
	}
	p := s.ps()
	p.mu.Lock()
	rd := p.openRound(workID, a.Run)
	var concerns []workflows.PlanConcern
	var sent map[int][]string
	if rd != nil {
		concerns, sent = picked(s, rd.run.Planning, a.Concerns)
	}
	after := rd != nil && rd.run.Planning.Phase == api.PlanAfter
	runID := ""
	if rd != nil {
		runID = rd.run.ID
	}
	respond := p.respond
	p.mu.Unlock()
	if a.Run != "" && rd == nil {
		return api.WorkflowRun{}, errNoPlanRound
	}
	switch a.Action {
	case api.PlanStart, api.PlanStartAuto:
		auto := a.Action == api.PlanStartAuto
		if err := respond(w, planAnswer{Seen: a.Seen, Approve: true, Auto: auto}); err != nil {
			return api.WorkflowRun{}, err
		}
	case api.PlanFeedback:
		text := strings.TrimSpace(a.Text)
		if text == "" && len(concerns) == 0 {
			return api.WorkflowRun{}, errNoFeedback
		}
		one := strings.Join(strings.Fields(text), " ")
		if len(concerns) > 0 {
			one = strings.TrimSpace(one + " " + workflows.SendBackFeedback(concerns))
		}
		if err := respond(w, planAnswer{Seen: a.Seen, Feedback: one}); err != nil {
			return api.WorkflowRun{}, err
		}
	case api.PlanSend, api.PlanDismiss:
		if !after {
			return api.WorkflowRun{}, errNoPlanRound
		}
		if a.Action == api.PlanSend {
			if len(concerns) == 0 {
				return api.WorkflowRun{}, errNoConcerns
			}
			s.tell(w.ID, workflows.AddressMessage(concerns), api.DeliveryPlan, runID)
		}
	case api.PlanApprove:
		if err := respond(w, planAnswer{Seen: a.Seen, Approve: true}); err != nil {
			return api.WorkflowRun{}, err
		}
	case api.PlanAddress, api.PlanSendBack:
		if len(concerns) == 0 {
			return api.WorkflowRun{}, errNoConcerns
		}
		if a.Action == api.PlanSendBack {
			if err := respond(w, planAnswer{Seen: a.Seen, Feedback: workflows.SendBackFeedback(concerns)}); err != nil {
				return api.WorkflowRun{}, err
			}
			break
		}
		if err := respond(w, planAnswer{Seen: a.Seen, Approve: true}); err != nil {
			return api.WorkflowRun{}, err
		}
		// It goes in once the agent is at its prompt again, as every
		// message Lasagna sends does.
		s.tell(w.ID, workflows.AddressMessage(concerns), api.DeliveryPlan, runID)
	default:
		return api.WorkflowRun{}, &badAnswer{fmt.Sprintf("%q isn't something the plan card does", a.Action)}
	}
	if rd == nil {
		return api.WorkflowRun{}, nil
	}
	p.mu.Lock()
	for i, ids := range sent {
		if a.Action != api.PlanDismiss {
			rd.run.Planning.Takes[i].Sent = appendNew(rd.run.Planning.Takes[i].Sent, ids...)
		}
	}
	n := len(concerns)
	switch a.Action {
	case api.PlanSendBack, api.PlanFeedback:
		rd.run.Planning.Phase = api.PlanSent
		rd.run.Did = append(rd.run.Did, "Sent feedback to the agent"+withConcerns(n))
	case api.PlanAddress:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, fmt.Sprintf("Approved; told the agent to address %d %s", n, plural(n, "concern")))
	case api.PlanSend:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, fmt.Sprintf("Sent %d %s to the agent after the plan was approved", n, plural(n, "concern")))
	case api.PlanDismiss:
		rd.closed, rd.run.Planning.Phase, rd.run.Planning.Note = true, api.PlanEnded, "dismissed"
	case api.PlanStartAuto:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, "Approved in auto mode")
	default:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, "Approved as it is")
	}
	if !anyRunning(rd.run.Planning) {
		rd.run.State = api.RunDone
	}
	rd.run.Updated = time.Now().Unix()
	run := rd.snap()
	p.mu.Unlock()
	s.savePlanRun(run)
	return run, nil
}

func withConcerns(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" with %d %s", n, plural(n, "concern"))
}

// PlanTakeNow is "Get another take": one more teammate's take on the plan
// the agent shows, added to its round (or a round of its own, when no
// rule made one).
func (s *Server) PlanTakeNow(workID, login string) (api.WorkflowRun, error) {
	if isRemote(workID) {
		return api.WorkflowRun{}, errRemotePlan
	}
	w, err := s.Store.Get(workID)
	if err != nil {
		return api.WorkflowRun{}, err
	}
	t, err := s.teammate(login)
	if err != nil {
		return api.WorkflowRun{}, err
	}
	if len(t.Asks)+len(t.Style)+len(t.Blocks) == 0 {
		return api.WorkflowRun{}, errNoProfile
	}
	p := s.ps()
	p.mu.Lock()
	rd := p.openRound(workID, "")
	plan := p.last[workID]
	if rd != nil {
		for _, tk := range rd.run.Planning.Takes {
			if strings.EqualFold(tk.Login, t.Login) && tk.State == api.PreReviewRunning {
				p.mu.Unlock()
				return api.WorkflowRun{}, &statusErr{http.StatusConflict, fmt.Errorf("%s's take on this plan is still running", teammates.FirstName(t))}
			}
		}
		from := len(rd.run.Planning.Takes)
		rd.run.Planning.Takes = append(rd.run.Planning.Takes, s.newPlanTake(t.Login))
		rd.run.Updated = time.Now().Unix()
		run := rd.snap()
		p.mu.Unlock()
		s.savePlanRun(run)
		go s.runPlanTakes(rd, w, from)
		return run, nil
	}
	p.mu.Unlock()
	if plan == "" {
		if d, _, err := s.readPrompt(w); err == nil && d != nil && d.Prompt.Kind == api.PromptPlan {
			plan = d.Prompt.Input
		}
	}
	if plan == "" {
		return api.WorkflowRun{}, conflict("there's no plan waiting for your approval")
	}
	run := api.WorkflowRun{RuleName: "", Work: w.ID, WorkSummary: w.Summary, Trigger: api.TriggerPlanReady,
		Why: "you asked for a take on the plan", State: api.RunRunning, Created: time.Now().Unix(),
		Planning: &api.PlanRound{Mode: api.OutcomeShow, Phase: api.PlanReady, Plan: plan, Takes: []api.PlanTake{s.newPlanTake(t.Login)}}}
	if saved, err := s.Store.AddRun(run, "", ""); err == nil {
		run = saved
	}
	rd = &planRound{run: run, started: time.Now()}
	p.mu.Lock()
	p.rounds[planKey{"take:" + run.ID, w.ID}] = rd
	p.mu.Unlock()
	s.runChanged(run)
	go s.runPlanTakes(rd, w, 0)
	return run, nil
}

// respondPlan answers the plan dialog on the work's screen: approve (the
// "manually approve edits" way when there is one, so approving never
// turns on a looser mode, unless auto mode is asked for), or keep
// planning with feedback.
func (s *Server) respondPlan(w api.Work, a planAnswer) error {
	d, _, err := s.readPrompt(w)
	if err != nil {
		return err
	}
	if d == nil || d.Prompt.Kind != api.PromptPlan {
		return conflict("the plan isn't waiting for approval any more")
	}
	seen := a.Seen
	if seen == "" {
		seen = d.Prompt.Seen
	}
	if !a.Approve {
		return s.Answer(w, api.Answer{Seen: seen, Text: a.Feedback})
	}
	key := ApproveKey(d.Prompt)
	if a.Auto {
		key = AutoKey(d.Prompt)
	}
	if err := s.Answer(w, api.Answer{Seen: seen, Choose: key}); err != nil {
		return err
	}
	until := time.Now().Add(screenWait)
	for time.Now().Before(until) {
		if now, _, _ := s.readPrompt(w); now == nil || now.Prompt.Kind != api.PromptPlan {
			return nil
		}
		time.Sleep(screenPoll)
	}
	return errors.New("the plan dialog stayed up after approving")
}

// AutoKey is the plan dialog's option that approves it in auto mode, else
// ApproveKey's.
func AutoKey(p api.Prompt) string {
	for _, o := range p.Options {
		if strings.Contains(strings.ToLower(o.Label), "auto mode") {
			return o.Key
		}
	}
	return ApproveKey(p)
}

// ApproveKey is the plan dialog's option that approves it keeping edits
// asked for, else its first way to approve.
func ApproveKey(p api.Prompt) string {
	for _, o := range p.Options {
		if strings.Contains(strings.ToLower(o.Label), "manually") {
			return o.Key
		}
	}
	for _, o := range p.Options {
		if strings.HasPrefix(o.Label, "Yes") {
			return o.Key
		}
	}
	if len(p.Options) > 0 {
		return p.Options[0].Key
	}
	return "1"
}

// answerPlan types feedback into the plan dialog's feedback row, or picks
// an option: Answer's part for a plan.
func (s *Server) answerPlan(d *chat.Dialog, a api.Answer, keys func(...string) error, wait func(func(*chat.Dialog) bool) *chat.Dialog) error {
	p := d.Prompt
	if a.Choose != "" {
		ok := false
		for _, o := range p.Options {
			ok = ok || o.Key == a.Choose
		}
		if !ok {
			return &badAnswer{fmt.Sprintf("the plan dialog has no option %s", a.Choose)}
		}
		if d.TextOpen {
			// The open feedback row takes digits as text.
			if err := keys("Up"); err != nil {
				return err
			}
		}
		return keys(a.Choose)
	}
	if p.Other == "" {
		return &badAnswer{"this plan dialog takes no feedback"}
	}
	if d.Typed != "" {
		return &badAnswer{"the plan's feedback row already holds text: answer in the terminal"}
	}
	text := strings.Join(strings.Fields(a.Text), " ")
	if !d.TextOpen {
		if err := keys(p.Other); err != nil {
			return err
		}
		if now := wait(func(d *chat.Dialog) bool { return d != nil && d.TextOpen }); now == nil || !now.TextOpen {
			return errors.New("the plan's feedback row didn't open")
		}
	}
	if err := keys("-l", text); err != nil {
		return err
	}
	return keys("Enter")
}

// ---- HTTP ----

func (s *Server) planRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /works/{id}/plan", guard(func(w http.ResponseWriter, r *http.Request) {
		var a api.PlanAction
		if !decode(w, r, &a) {
			return
		}
		run, err := s.PlanAct(r.PathValue("id"), a)
		reply(w, http.StatusOK, run, err)
	}))
	mux.HandleFunc("POST /works/{id}/plan/takes", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.PlanTakeRequest
		if !decode(w, r, &req) {
			return
		}
		run, err := s.PlanTakeNow(r.PathValue("id"), req.Login)
		reply(w, http.StatusOK, run, err)
	}))
}
