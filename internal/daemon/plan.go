package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Plan rules: the guard sees the agent call ExitPlanMode with its plan. A
// rule waiting for "A plan is ready" gets the named teammates' takes on
// that plan, side by side.
//
// Show (the default) lets the call through, so Claude Code shows its plan
// dialog at once; the takes fill in on the plan's card as they come back,
// and the card's buttons answer the dialog: approve and tell the agent the
// checked concerns, send them back as feedback, or approve as it is.
// Approving never waits on the takes.
//
// Revise holds the call (denies it, saying why) while the takes run, then
// tells the agent what they raised, to address before presenting the plan
// again. One round: the next presentation goes through, and its card says
// whose takes shaped it.
//
// A round is per (rule, work), kept in memory, and ends when the plan is
// approved (from the card, or the PostToolUse of ExitPlanMode when it was
// approved in the terminal). v1 runs plan rules only for works on the
// machine with the teammates, as Before rules do.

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

type planState struct {
	mu     sync.Mutex
	rounds map[planKey]*planRound
	// last is each work's plan as last presented, for a take got from
	// the card with no round.
	last map[string]string
	// take runs one teammate's take on a plan; respond answers the plan
	// dialog (approve, or keep planning with feedback). Tests swap them.
	take    func(ctx context.Context, login, plan string) ([]api.PreReviewFinding, error)
	respond func(w api.Work, seen string, approve bool, feedback string) error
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
	p.mu.Unlock()
	return p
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

// guardPlan is the guard's part for plan rules: a deny while a revise
// round holds the plan; otherwise the call goes through, and show rounds
// start their takes.
func (s *Server) guardPlan(w api.Work, g api.Guard) (api.GuardDecision, bool) {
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
	if len(parts) == 0 {
		return api.GuardDecision{}, false
	}
	// Held: no dialog shows, whatever the status hook said.
	_ = s.setStatus(w.ID, api.StatusWorking, "")
	return api.GuardDecision{Decision: "deny", Reason: strings.Join(parts, " ")}, true
}

// presented handles a rule seeing a plan presented. It returns the names
// it holds the plan for: a new revise round's (still false), or a revise
// round's whose takes still run (still true). None lets the plan through.
func (s *Server) presented(r api.Workflow, w api.Work, plan string) (names []string, still bool) {
	p := s.ps()
	mode := workflows.PlanMode(r)
	k := planKey{r.ID, w.ID}
	p.mu.Lock()
	rd := p.rounds[k]
	if rd != nil && !rd.closed {
		pr := rd.run.Planning
		switch {
		case mode == api.OutcomeRevise && pr.Phase == api.PlanTaking:
			names := takeNames(pr.Takes)
			p.mu.Unlock()
			return names, true
		case pr.Phase == api.PlanSent || mode == api.OutcomeRevise:
			// The revision: through, once. A revise round never holds
			// twice.
			if pr.Phase == api.PlanSent {
				pr.Phase = api.PlanRevised
			}
			pr.Revised = plan
			rd.run.Updated = time.Now().Unix()
			run := rd.run
			p.mu.Unlock()
			s.savePlanRun(run)
			return nil, false
		}
		// Shown again without the card's say (declined in the
		// terminal): a new plan, a new round.
		rd.closed, pr.Phase, rd.run.State = true, api.PlanEnded, api.RunDone
		ended := rd.run
		p.mu.Unlock()
		s.savePlanRun(ended)
	} else {
		p.mu.Unlock()
	}
	rd = s.startPlanRound(r, w, plan, mode)
	if rd == nil || mode != api.OutcomeRevise {
		return nil, false
	}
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
		run.Planning = &api.PlanRound{Mode: mode, Phase: api.PlanTaking, Plan: text, Takes: []api.PlanTake{}}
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
			if _, err := s.act(w, a, ev, r); err != nil {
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
			run := rd.run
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
		// only fill in.
		rd.run.Updated = time.Now().Unix()
		run := rd.run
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
	run := rd.run
	p.mu.Unlock()
	s.savePlanRun(run)
	if pr.Mode == api.OutcomeRevise {
		s.tell(w.ID, msg)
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

// planApproved closes a work's open rounds: its plan was approved.
func (s *Server) planApproved(workID string) {
	p := s.ps()
	p.mu.Lock()
	var changed []api.WorkflowRun
	for k, rd := range p.rounds {
		if k.work != workID || rd.closed {
			continue
		}
		rd.closed = true
		rd.run.Planning.Phase, rd.run.State, rd.run.Updated = api.PlanApproved, api.RunDone, time.Now().Unix()
		for i := range rd.run.Planning.Takes {
			if rd.run.Planning.Takes[i].State == api.PreReviewRunning {
				rd.run.Planning.Takes[i].State, rd.run.Planning.Takes[i].Error = api.PreReviewFailed, "the plan was approved first"
			}
		}
		changed = append(changed, rd.run)
	}
	p.mu.Unlock()
	for _, run := range changed {
		s.savePlanRun(run)
	}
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

// PlanAct does what the plan card's button says: approve the plan, with
// or without telling the agent the checked concerns, or send them back.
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
	respond := p.respond
	p.mu.Unlock()
	if a.Run != "" && rd == nil {
		return api.WorkflowRun{}, errNoPlanRound
	}
	switch a.Action {
	case api.PlanApprove:
		if err := respond(w, a.Seen, true, ""); err != nil {
			return api.WorkflowRun{}, err
		}
	case api.PlanAddress, api.PlanSendBack:
		if len(concerns) == 0 {
			return api.WorkflowRun{}, errNoConcerns
		}
		if a.Action == api.PlanSendBack {
			if err := respond(w, a.Seen, false, workflows.SendBackFeedback(concerns)); err != nil {
				return api.WorkflowRun{}, err
			}
			break
		}
		if err := respond(w, a.Seen, true, ""); err != nil {
			return api.WorkflowRun{}, err
		}
		// Typed now, not queued for its next stop: Claude Code takes it in
		// while it works on the plan.
		if err := s.typeInto(w, workflows.AddressMessage(concerns)); err != nil {
			return api.WorkflowRun{}, err
		}
	default:
		return api.WorkflowRun{}, &badAnswer{fmt.Sprintf("%q isn't something the plan card does", a.Action)}
	}
	if rd == nil {
		return api.WorkflowRun{}, nil
	}
	p.mu.Lock()
	for i, ids := range sent {
		rd.run.Planning.Takes[i].Sent = appendNew(rd.run.Planning.Takes[i].Sent, ids...)
	}
	names := []string{}
	for _, c := range concerns {
		names = appendNew(names, teammates.FirstName(c.Teammate))
	}
	switch a.Action {
	case api.PlanSendBack:
		rd.run.Planning.Phase = api.PlanSent
		rd.run.Did = append(rd.run.Did, fmt.Sprintf("Sent %d %s back to the agent", len(concerns), plural(len(concerns), "concern")))
	case api.PlanAddress:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, fmt.Sprintf("Approved; told the agent to address %d %s", len(concerns), plural(len(concerns), "concern")))
	default:
		rd.closed, rd.run.Planning.Phase = true, api.PlanApproved
		rd.run.Did = append(rd.run.Did, "Approved as it is")
	}
	rd.run.State, rd.run.Updated = api.RunDone, time.Now().Unix()
	run := rd.run
	p.mu.Unlock()
	s.savePlanRun(run)
	return run, nil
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
				return api.WorkflowRun{}, fmt.Errorf("%s's take on this plan is still running", teammates.FirstName(t))
			}
		}
		from := len(rd.run.Planning.Takes)
		rd.run.Planning.Takes = append(rd.run.Planning.Takes, s.newPlanTake(t.Login))
		rd.run.Updated = time.Now().Unix()
		run := rd.run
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
		return api.WorkflowRun{}, errors.New("there's no plan waiting for your approval")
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
// turns on a looser mode), or keep planning with feedback.
func (s *Server) respondPlan(w api.Work, seen string, approve bool, feedback string) error {
	d, _, err := s.readPrompt(w)
	if err != nil {
		return err
	}
	if d == nil || d.Prompt.Kind != api.PromptPlan {
		return errors.New("the plan isn't waiting for approval any more")
	}
	if seen == "" {
		seen = d.Prompt.Seen
	}
	if !approve {
		return s.Answer(w, api.Answer{Seen: seen, Text: feedback})
	}
	if err := s.Answer(w, api.Answer{Seen: seen, Choose: ApproveKey(d.Prompt)}); err != nil {
		return err
	}
	deadline := time.Now().Add(screenWait)
	for time.Now().Before(deadline) {
		if now, _, _ := s.readPrompt(w); now == nil || now.Prompt.Kind != api.PromptPlan {
			return nil
		}
		time.Sleep(screenPoll)
	}
	return errors.New("the plan dialog stayed up after approving")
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
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		run, err := s.PlanAct(r.PathValue("id"), a)
		planReply(w, run, err)
	}))
	mux.HandleFunc("POST /works/{id}/plan/takes", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.PlanTakeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		run, err := s.PlanTakeNow(r.PathValue("id"), req.Login)
		planReply(w, run, err)
	}))
}

func planReply(w http.ResponseWriter, run api.WorkflowRun, err error) {
	var bad *badAnswer
	switch {
	case errors.Is(err, errStale), errors.Is(err, errNoPlanRound):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.As(err, &bad), errors.Is(err, errNoConcerns), errors.Is(err, errRemotePlan), errors.Is(err, errNoProfile):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, teammates.ErrNoTeammate):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		writeJSON(w, http.StatusOK, run)
	}
}
