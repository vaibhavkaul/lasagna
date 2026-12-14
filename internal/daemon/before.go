package daemon

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Before rules: the guard sees the agent go to open a PR or commit. A rule
// waiting for that holds the call (denies it, saying why), gets each named
// teammate's take on the work's diff side by side, and tells the agent
// what they'd flag. The agent's next try goes through.
//
// One round per (rule, work, kind). A round is holding while the takes
// run, ready once the agent has been told, and passed after the try that
// went through. It re-arms when the PR opens (a PR rule) or when the
// work's diff has grown by `substantial` lines since it passed (both
// kinds), so a run of small commits gets one round, not one each.
//
// v1 runs Before rules only for works on the machine with the teammates
// (the main): a joined machine's guard skips them.

// beforeTimeout bounds a round's takes. Past it the call goes through and
// the card says so: a round never deadlocks the agent.
var beforeTimeoutNS atomic.Int64

func init() { beforeTimeoutNS.Store(int64(3 * time.Minute)) }

// beforeTimeout is the current bound; tests change it while an earlier
// test's rounds may still be finishing.
func beforeTimeout() time.Duration { return time.Duration(beforeTimeoutNS.Load()) }

// substantial is how many lines (added plus removed) a work's diff grows
// after a round before the same rule holds again.
const substantial = 150

// Round phases kept in memory; the card's phase is on the run.
const (
	roundHolding = "holding"
	roundReady   = "ready"
	roundPassed  = "passed"
)

type beforeKey struct{ rule, work, kind string }

type round struct {
	run   api.WorkflowRun
	phase string
	// names are the first names it holds for; flagged those whose
	// findings were sent.
	names, flagged []string
	// size is the diff's size when the round passed.
	size   int
	noted  bool
	closed bool
}

type beforeState struct {
	mu     sync.Mutex
	rounds map[beforeKey]*round
	// take and size are TakeNow and the diff's size; tests swap them.
	take func(workID, login string) (api.PreReview, error)
	size func(w api.Work) int
}

var beforeStates sync.Map // *Server -> *beforeState

func (s *Server) bf() *beforeState {
	v, _ := beforeStates.LoadOrStore(s, &beforeState{rounds: map[beforeKey]*round{}})
	b := v.(*beforeState)
	b.mu.Lock()
	if b.take == nil {
		b.take = func(id, login string) (api.PreReview, error) { return s.TakeNow(id, api.StartPreReview{Login: login}) }
	}
	if b.size == nil {
		b.size = s.diffSize
	}
	b.mu.Unlock()
	return b
}

// diffSize is the lines a work changed, added plus removed, in all repos.
func (s *Server) diffSize(w api.Work) int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d, err := s.workDiff(ctx, w)
	if err != nil {
		return 0
	}
	n := 0
	for _, r := range d.Repos {
		n += r.Added + r.Removed
	}
	return n
}

// heldError is a PR or commit a Before rule holds, and what the agent is
// told.
type heldError struct{ reason string }

func (e *heldError) Error() string { return e.reason }

// beforeRules are the rules on that wait for an attempt's kind and watch
// the work (the repo the PR or commit is for, when known).
func (s *Server) beforeRules(w api.Work, kind, repo string) []api.Workflow {
	if s.config().Remote.Main != "" || isRemote(w.ID) {
		return nil
	}
	trigger := workflows.TriggerOf(kind)
	here := s.hereName()
	var out []api.Workflow
	for _, r := range s.readRules(s.rulesPath()) {
		if !r.On || r.Trigger.Kind != trigger {
			continue
		}
		if r.Scope.Kind == api.ScopeRepo && repo != "" {
			if strings.EqualFold(r.Scope.Value, repo) {
				out = append(out, r)
			}
			continue
		}
		if workflows.InScope(r.Scope, w, here) {
			out = append(out, r)
		}
	}
	return out
}

// beforeHold is the guard's check of a call that opens a PR or commits: a
// reason to deny it while a Before rule holds it, or "" to let it go.
// consume says the call really does it; gh pr create never does (the guard
// sends it to pr_create), so it can start a round but never use one up.
func (s *Server) beforeHold(w api.Work, kind, repo string, consume bool) string {
	rules := s.beforeRules(w, kind, repo)
	if len(rules) == 0 {
		return ""
	}
	// Saved runs are read before taking the lock: the store is never
	// waited on while holding it.
	saved, _ := s.Store.Runs(w.ID)
	b := s.bf()
	b.mu.Lock()
	defer b.mu.Unlock()
	size := -1
	sizeNow := func() int {
		if size < 0 {
			size = b.size(w)
		}
		return size
	}
	var names, tells, waiting []string
	for _, r := range rules {
		k := beforeKey{r.ID, w.ID, kind}
		rd := b.rounds[k]
		if rd == nil {
			// Rounds live in memory: after a daemon restart, pick up where the
			// last saved one left off instead of holding the agent again.
			if rd = savedRound(saved, r, kind); rd != nil {
				b.rounds[k] = rd
			}
		}
		switch {
		case rd != nil && rd.phase == roundHolding:
			waiting = appendNew(waiting, rd.names...)
			continue
		case rd != nil && rd.phase == roundReady:
			if consume {
				rd.phase, rd.size = roundPassed, sizeNow()
			}
			continue
		case rd != nil && rd.phase == roundPassed && sizeNow()-rd.size < substantial:
			continue
		}
		rd, n, t := s.startRound(b, r, w, kind, repo)
		b.rounds[k] = rd
		names = appendNew(names, n...)
		tells = append(tells, t...)
	}
	var parts []string
	if len(names) > 0 || len(tells) > 0 {
		parts = append(parts, workflows.HoldReason(kind, names, tells))
	}
	if len(waiting) > 0 {
		parts = append(parts, workflows.StillHolding(kind, waiting))
	}
	return strings.Join(parts, " ")
}

func appendNew(list []string, vals ...string) []string {
	for _, v := range vals {
		if !has(list, v) {
			list = append(list, v)
		}
	}
	return list
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) teammateOr(login string) api.Teammate {
	t, err := s.teammate(login)
	if err != nil {
		return api.Teammate{Login: login}
	}
	return t
}

// startRound records a rule's round and starts its actions. It returns
// the round, the names it holds for and the rule's words for the agent,
// which go in the deny reason. A rule with nothing to wait for is ready
// at once: its next try goes through.
func (s *Server) startRound(b *beforeState, r api.Workflow, w api.Work, kind, repo string) (*round, []string, []string) {
	v := workflows.ValuesFor(w, workflows.Event{})
	if repo != "" {
		v.Repo = repo
	}
	var hold, report []string
	var tells []string
	var others []api.WorkflowAction
	for _, a := range r.Actions {
		switch a.Kind {
		case api.ActionPreReview:
			for _, l := range workflows.TeammatesOf(a) {
				if a.Outcome == api.OutcomeReport {
					report = append(report, l)
				} else {
					hold = appendNew(hold, l)
				}
			}
		case api.ActionTellAgent:
			tells = append(tells, workflows.Fill(a.Text, v))
		default:
			others = append(others, a)
		}
	}
	why := "the agent went to open a PR"
	if kind == api.BeforeCommit {
		why = "the agent went to commit"
	}
	if repo != "" {
		why += " in " + repo
	}
	run := api.WorkflowRun{Rule: r.ID, RuleName: r.Name, Work: w.ID, WorkSummary: w.Summary, Trigger: r.Trigger.Kind,
		Why: why, Ref: repo, State: api.RunRunning, Plan: plan(r, v), Created: time.Now().Unix(),
		Before: &api.BeforeRound{Kind: kind, Repo: repo, Phase: api.BeforeHolding, Takes: []api.BeforeTake{}}}
	var names []string
	for _, l := range hold {
		t := s.teammateOr(l)
		names = append(names, teammates.FirstName(t))
		run.Before.Takes = append(run.Before.Takes, api.BeforeTake{Login: t.Login, Name: t.Name, State: api.PreReviewRunning})
	}
	for _, t := range tells {
		run.Did = append(run.Did, fmt.Sprintf("Told the agent: %q", t))
	}
	rd := &round{phase: roundHolding, names: names}
	if len(hold) == 0 {
		run.State, run.Before.Phase, rd.phase = api.RunDone, api.BeforeClear, roundReady
		if len(tells) > 0 {
			run.Before.Phase = api.BeforeSent
		}
	}
	saved, err := s.Store.AddRun(run, "", "")
	if err == nil {
		run = saved
	}
	rd.run = run
	s.runChanged(run)
	go s.runRound(rd, r, w, kind, hold, report, others)
	return rd, names, tells
}

// runRound runs a round's actions: the rule's other actions, takes that
// only report, and the takes it holds for, side by side, for at most
// beforeTimeout. Then it tells the agent and lets its next try through.
func (s *Server) runRound(rd *round, r api.Workflow, w api.Work, kind string, hold, report []string, others []api.WorkflowAction) {
	b := s.bf()
	b.mu.Lock()
	ev := workflows.Event{Trigger: r.Trigger.Kind, Why: rd.run.Why}
	runID := rd.run.ID
	b.mu.Unlock()
	for _, a := range others {
		if did, err := s.act(w, a, ev, r, runID); err != nil {
			s.notice(api.Notice{Work: w.ID, Title: r.Name + " couldn't finish", Body: err.Error()})
		} else if did != "" {
			b.mu.Lock()
			rd.run.Did = append(rd.run.Did, did)
			b.mu.Unlock()
		}
	}
	for _, l := range report {
		go func(l string) { _, _ = s.takeAction(w, l, api.OutcomeReport) }(l)
	}
	if len(hold) == 0 {
		b.mu.Lock()
		run := rd.run.Snapshot()
		b.mu.Unlock()
		_ = s.Store.UpdateRun(run)
		return
	}

	results := make([]workflows.TakeResult, len(hold))
	pres := make([]api.PreReview, len(hold))
	finished := make([]bool, len(hold))
	done := make(chan struct{}, len(hold))
	for i, login := range hold {
		go func(i int, login string) {
			t := s.teammateOr(login)
			p, err := b.take(w.ID, login)
			res := workflows.TakeResult{Teammate: t}
			take := api.BeforeTake{Login: t.Login, Name: t.Name, State: api.PreReviewDone, Findings: len(p.Findings), PreReview: p.ID}
			switch {
			case err != nil:
				res.Failed, take.State, take.Error = err.Error(), api.PreReviewFailed, err.Error()
			case p.State == api.PreReviewFailed:
				res.Failed, take.State, take.Error = p.Error, api.PreReviewFailed, p.Error
			default:
				res.Findings = p.Findings
			}
			b.mu.Lock()
			late := rd.run.State != api.RunRunning
			if !late {
				results[i], pres[i], finished[i] = res, p, true
				rd.run.Before.Takes[i] = take
			}
			run := rd.run.Snapshot()
			b.mu.Unlock()
			if !late {
				_ = s.Store.UpdateRun(run)
				s.runChanged(run)
			}
			done <- struct{}{}
		}(i, login)
	}
	timeout := beforeTimeout()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
wait:
	for n := 0; n < len(hold); n++ {
		select {
		case <-done:
		case <-timer.C:
			break wait
		}
	}

	b.mu.Lock()
	var flagged, clear, failed []string
	var sendPres []api.PreReview
	for i := range hold {
		name := teammates.FirstName(s.teammateOr(hold[i]))
		take := &rd.run.Before.Takes[i]
		// A take that hit the same deadline just before the wait gave up
		// ran past it too.
		if finished[i] && results[i].Failed != "" && strings.Contains(results[i].Failed, context.DeadlineExceeded.Error()) {
			finished[i] = false
		}
		if !finished[i] {
			why := fmt.Sprintf("it ran past %s", timeout.Round(time.Second))
			results[i] = workflows.TakeResult{Teammate: s.teammateOr(hold[i]), Failed: why}
			take.State, take.Error = api.PreReviewFailed, why
		}
		switch {
		case results[i].Failed != "":
			failed = append(failed, name)
			rd.run.Did = append(rd.run.Did, fmt.Sprintf("%s's take didn't finish: %s", name, results[i].Failed))
		case len(results[i].Findings) > 0:
			flagged = append(flagged, name)
			sendPres = append(sendPres, pres[i])
			rd.run.Did = append(rd.run.Did, fmt.Sprintf("%s: %d %s, sent to the agent", name, len(results[i].Findings), plural(len(results[i].Findings), "finding")))
		default:
			clear = append(clear, name)
			rd.run.Did = append(rd.run.Did, name+": no concerns")
		}
	}
	var msg string
	switch {
	case len(flagged) > 0:
		rd.run.Before.Phase = api.BeforeSent
		msg = workflows.FindingsMessage(kind, results)
	case len(clear) > 0:
		rd.run.Before.Phase = api.BeforeClear
		msg = workflows.ClearMessage(kind, clear)
		if len(failed) > 0 {
			msg += fmt.Sprintf(" (%s's take didn't finish; it won't hold this up.)", workflows.And(failed))
		}
	default:
		rd.run.Before.Phase = api.BeforeTimedOut
		why := "the takes failed"
		for _, f := range finished {
			if !f {
				why = "the takes ran past " + timeout.Round(time.Second).String()
			}
		}
		rd.run.Error = "The takes didn't finish (" + why + "), so Lasagna let it through."
		msg = workflows.GaveUpMessage(kind, why)
	}
	rd.run.State, rd.run.Updated = api.RunDone, time.Now().Unix()
	rd.flagged, rd.phase = flagged, roundReady
	run := rd.run.Snapshot()
	b.mu.Unlock()

	for _, p := range sendPres {
		p.State, p.Updated = api.PreReviewFixing, time.Now().Unix()
		p.Fixed = nil
		for _, f := range p.Findings {
			p.Fixed = append(p.Fixed, f.ID)
		}
		if s.Store.UpdatePreReview(p) == nil {
			s.preChanged(p)
		}
	}
	_ = s.Store.UpdateRun(run)
	s.runChanged(run)
	if run.Before.Phase == api.BeforeTimedOut {
		s.notice(api.Notice{Work: w.ID, Title: r.Name + ": takes didn't finish", Body: run.Error})
	}
	refs := []string{run.ID}
	for _, p := range sendPres {
		refs = append(refs, p.ID)
	}
	s.tell(w.ID, msg, api.DeliveryBefore, refs...)
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// beforeNote adds "Pre-reviewed against …" to the body of a PR Lasagna
// held, when its round sent findings. Only the PR of that round: once.
func (s *Server) beforeNote(workID, body string) string {
	b := s.bf()
	b.mu.Lock()
	defer b.mu.Unlock()
	var names []string
	for k, rd := range b.rounds {
		if k.work == workID && k.kind == api.BeforePR && rd.phase == roundPassed && !rd.noted && len(rd.flagged) > 0 {
			names = appendNew(names, rd.flagged...)
			rd.noted = true
		}
	}
	return workflows.WithPRNote(body, names)
}

// beforeOpened closes a work's rounds of a kind once the PR opened or the
// commit was made: the card says fixed (or done), and a PR rule re-arms.
func (s *Server) beforeOpened(workID, kind string) {
	b := s.bf()
	b.mu.Lock()
	var changed []api.WorkflowRun
	for k, rd := range b.rounds {
		if k.work != workID || k.kind != kind || rd.phase == roundHolding {
			continue
		}
		if !rd.closed && rd.run.Before != nil {
			rd.closed = true
			switch rd.run.Before.Phase {
			case api.BeforeSent:
				rd.run.Before.Phase = api.BeforeFixed
			case api.BeforeClear:
				rd.run.Before.Phase = api.BeforeDone
			}
			rd.run.Updated = time.Now().Unix()
			changed = append(changed, rd.run)
		}
		if kind == api.BeforePR {
			delete(b.rounds, k)
		}
	}
	b.mu.Unlock()
	for _, run := range changed {
		_ = s.Store.UpdateRun(run)
		s.runChanged(run)
	}
}

// repoAt is the work's repo whose worktree holds dir, if any.
func repoAt(w api.Work, dir string) string {
	dir = filepath.Clean(dir)
	for _, r := range w.Repos {
		if r.Worktree == "" {
			continue
		}
		root := filepath.Clean(r.Worktree)
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return r.Name
		}
	}
	return ""
}

// staged says whether the checkout at dir has changes staged.
func staged(dir string) bool {
	err := exec.Command("git", "-C", dir, "diff", "--cached", "--quiet").Run()
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == 1
}

// guardBefore is the guard's part for Before rules: a deny when a call
// that opens a PR or commits is held.
func (s *Server) guardBefore(w api.Work, g api.Guard) (api.GuardDecision, bool) {
	at := workflows.Detect(g.Tool, g.Input)
	if at.Kind == "" {
		return api.GuardDecision{}, false
	}
	dir := g.Cwd
	if at.Dir != "" {
		dir = abs(at.Dir, g.Cwd)
	} else if cmd, _ := g.Input["command"].(string); cmd != "" {
		if m := leadCd.FindStringSubmatch(cmd); m != nil {
			dir = abs(unquote(m[1]), g.Cwd)
		}
	}
	repo := at.Repo
	if repo == "" {
		repo = repoAt(w, dir)
	}
	if at.Kind == api.BeforeCommit && !at.RecordsChanges(at.Amend && staged(dir)) {
		return api.GuardDecision{}, false
	}
	reason := s.beforeHold(w, at.Kind, repo, !at.GH)
	if reason == "" {
		return api.GuardDecision{}, false
	}
	if at.GH {
		reason += " When it's time, open it with the lasagna pr_create tool: gh pr create is blocked."
	}
	return api.GuardDecision{Decision: "deny", Reason: reason}, true
}

// captureCommit closes a work's commit rounds when a commit it held goes
// through (PostToolUse of the Bash call).
func (s *Server) captureCommit(h api.Hook) {
	tool, _ := h.Payload["tool_name"].(string)
	in, _ := h.Payload["tool_input"].(map[string]any)
	if tool != "Bash" || workflows.Detect(tool, in).Kind != api.BeforeCommit {
		return
	}
	if commitFailed(h.Payload["tool_response"]) {
		return
	}
	s.beforeOpened(h.Work, api.BeforeCommit)
}

func commitFailed(resp any) bool {
	var out string
	switch r := resp.(type) {
	case string:
		out = r
	case map[string]any:
		if i, _ := r["interrupted"].(bool); i {
			return true
		}
		if e, _ := r["is_error"].(bool); e {
			return true
		}
		so, _ := r["stdout"].(string)
		se, _ := r["stderr"].(string)
		out = so + "\n" + se
	}
	for _, bad := range []string{"nothing to commit", "nothing added to commit", "fatal:", "error:"} {
		if strings.Contains(out, bad) {
			return true
		}
	}
	return false
}

// savedRoundAge is how far back a saved round still counts after a restart.
const savedRoundAge = 24 * 60 * 60

// savedRound rebuilds a rule's last round on a work from the store, when
// the daemon restarted since: one whose findings went out (or that let the
// call through) is ready, so the agent's next try goes through. Any other
// round, or none, starts afresh, as it would have without the restart.
func savedRound(runs []api.WorkflowRun, r api.Workflow, kind string) *round {
	var last *api.WorkflowRun
	for i := range runs {
		run := runs[i]
		if run.Rule != r.ID || run.Before == nil || run.Before.Kind != kind {
			continue
		}
		if last == nil || run.Created > last.Created {
			last = &runs[i]
		}
	}
	if last == nil || time.Now().Unix()-last.Created > savedRoundAge {
		return nil
	}
	rd := &round{run: *last}
	switch last.Before.Phase {
	case api.BeforeSent, api.BeforeClear, api.BeforeTimedOut:
		rd.phase = roundReady
	default:
		// Still taking takes when the daemon stopped (it starts again), or
		// done: a PR that opened ends its round, and the next one is new.
		return nil
	}
	return rd
}
