package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Workflows: the user's rules ("when X happens to a work, do Y"), kept in
// workflows.yaml in the state dir of the main machine. After each poll of
// the works' PRs and tickets, the triggers each work's change set off are
// matched against the rules that are on, and the matching ones run (or,
// asking first, wait on the work for Run now or Skip). Joined machines get
// the main's rules over their connection and fire them for their own works.

// FeatureWorkflows says a node takes the main's rules ("workflows.set").
const FeatureWorkflows = "workflows"

// mainRulesFile is where a joined machine keeps the rules its main sent.
const mainRulesFile = "workflows-main.yaml"

type wfState struct {
	mu sync.Mutex
	// prev is each work's last poll; a work not in it is recorded, not fired.
	prev map[string]workflows.Snapshot
	// cache is the rules file as last read, and when it was changed.
	cacheAt   time.Time
	cachePath string
	cache     []api.Workflow
	// remoteLast is each rule's latest firing on a joined machine's work.
	remoteLast map[string]api.WorkflowRun
	// running are the firings being run now, so one is never run twice.
	running map[string]bool
}

var wfStates sync.Map // *Server -> *wfState

func (s *Server) wf() *wfState {
	if v, ok := wfStates.Load(s); ok {
		return v.(*wfState)
	}
	st := &wfState{prev: map[string]workflows.Snapshot{},
		remoteLast: map[string]api.WorkflowRun{}, running: map[string]bool{}}
	if cloudMachineDaemon() {
		// A cloud machine restarts on every wake: what its works' PRs and
		// tickets were before it slept is the baseline, so a change while
		// it slept still fires.
		if b, err := os.ReadFile(s.wfPrevPath()); err == nil {
			_ = json.Unmarshal(b, &st.prev)
		}
	}
	v, _ := wfStates.LoadOrStore(s, st)
	return v.(*wfState)
}

// cloudMachineDaemon says this daemon runs on a cloud Lasagna machine.
func cloudMachineDaemon() bool { return os.Getenv(cloud.CloudMachineEnv) == "1" }

func (s *Server) wfPrevPath() string { return filepath.Join(s.StateDir, "workflow-prev.json") }

func (s *Server) rulesPath() string { return workflows.File(s.StateDir) }

// readRules reads a rules file. This machine's own rules file is cached
// until its modification time changes; the main's rules are read each time.
func (s *Server) readRules(path string) []api.Workflow {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	st := s.wf()
	st.mu.Lock()
	if st.cachePath == path && st.cacheAt.Equal(info.ModTime()) {
		rules := st.cache
		st.mu.Unlock()
		return rules
	}
	st.mu.Unlock()
	rules, err := workflows.Load(path)
	if err != nil {
		log.Printf("workflows: %v", err)
		return nil
	}
	if path == s.rulesPath() {
		st.mu.Lock()
		st.cachePath, st.cacheAt, st.cache = path, info.ModTime(), rules
		st.mu.Unlock()
	}
	return rules
}

// activeRules are the rules that fire here: this machine's own, and those
// its main sent if it joined one.
func (s *Server) activeRules() []api.Workflow {
	rules := append([]api.Workflow{}, s.readRules(s.rulesPath())...)
	if s.config().Remote.Main != "" {
		rules = append(rules, s.readRules(filepath.Join(s.StateDir, mainRulesFile))...)
	}
	return rules
}

// hereName is this machine's name as rules' machine scope names it: its
// name on the main when it joined one.
func (s *Server) hereName() string {
	if r := s.config().Remote; r.Main != "" {
		if r.Name != "" {
			return r.Name
		}
		return NodeName()
	}
	return MachineName()
}

// have is what this machine has for rules to name.
func (s *Server) have(ctx context.Context) workflows.Have {
	cfg := s.config()
	var h workflows.Have
	for _, r := range cfg.Repos {
		h.Repos = append(h.Repos, r.Name)
	}
	if hs := s.HelpersStatus(); hs.Enabled {
		h.Helpers = helpers.Allowed(hs.Roster, hs.Allowed)
	}
	for _, t := range s.Teammates().Teammates {
		if len(t.Asks)+len(t.Style)+len(t.Blocks) > 0 {
			h.Teammates = append(h.Teammates, t.Login)
			if t.Name != "" {
				if h.TeammateNames == nil {
					h.TeammateNames = map[string]string{}
				}
				h.TeammateNames[t.Login] = t.Name
			}
		}
	}
	h.Here, h.Joined = MachineName(), cfg.Remote.Main != ""
	h.Machines = []string{MachineName()}
	if nodes, err := s.Nodes(); err == nil {
		for _, n := range nodes {
			h.Machines = append(h.Machines, n.Name)
		}
	}
	for _, m := range s.cloudMachines(ctx) {
		if m.Cloud != nil {
			h.Boxes = append(h.Boxes, m.Name)
		}
	}
	return h
}

// ---- the rules ----

// Workflows is the rules, each with its latest firing.
func (s *Server) Workflows() api.WorkflowList {
	rules := s.readRules(s.rulesPath())
	last, _ := s.Store.LastRuns()
	st := s.wf()
	st.mu.Lock()
	for id, r := range st.remoteLast {
		if l, ok := last[id]; !ok || r.Created > l.Created {
			last[id] = r
		}
	}
	st.mu.Unlock()
	out := api.WorkflowList{Workflows: []api.Workflow{}}
	for _, r := range rules {
		if l, ok := last[r.ID]; ok {
			l := l
			r.LastRun = &l
		}
		if r.On {
			out.On++
		}
		out.Workflows = append(out.Workflows, r)
	}
	return out
}

// errNoRule means no rule has that id or name.
var errNoRule = errors.New("no such workflow")

// ProblemsError is a rule that can't be saved, and why.
type ProblemsError struct{ Problems []string }

func (e *ProblemsError) Error() string { return strings.Join(e.Problems, "; ") }

// SaveWorkflow checks a rule against what this machine has and saves it:
// a new one when it has no id, else in place of the rule with its id.
func (s *Server) SaveWorkflow(ctx context.Context, w api.Workflow) (api.Workflow, error) {
	w = workflows.Clean(w)
	if p := workflows.Validate(w, s.have(ctx)); len(p) > 0 {
		return w, &ProblemsError{Problems: p}
	}
	rules, err := workflows.Load(s.rulesPath())
	if err != nil {
		return w, err
	}
	if w.ID == "" {
		w.ID, w.Created = workflows.NewID(), time.Now().Unix()
		rules = append(rules, w)
	} else {
		i, ok := workflows.Find(rules, w.ID)
		if !ok || rules[i].ID != w.ID {
			return w, errNoRule
		}
		if w.Created == 0 {
			w.Created = rules[i].Created
		}
		rules[i] = w
	}
	if err := s.writeRules(rules); err != nil {
		return w, err
	}
	return w, nil
}

// SetWorkflowOn turns a rule on or off, by id or name.
func (s *Server) SetWorkflowOn(idOrName string, on bool) (api.Workflow, error) {
	rules, err := workflows.Load(s.rulesPath())
	if err != nil {
		return api.Workflow{}, err
	}
	i, ok := workflows.Find(rules, idOrName)
	if !ok {
		return api.Workflow{}, errNoRule
	}
	rules[i].On = on
	return rules[i], s.writeRules(rules)
}

// DeleteWorkflow removes a rule, by id or name.
func (s *Server) DeleteWorkflow(idOrName string) error {
	rules, err := workflows.Load(s.rulesPath())
	if err != nil {
		return err
	}
	i, ok := workflows.Find(rules, idOrName)
	if !ok {
		return errNoRule
	}
	return s.writeRules(append(rules[:i], rules[i+1:]...))
}

// writeRules saves the rules and tells the clients and joined machines.
func (s *Server) writeRules(rules []api.Workflow) error {
	if err := workflows.Save(s.rulesPath(), rules); err != nil {
		return err
	}
	s.workflowsChanged()
	go s.pushRules()
	return nil
}

// workflowsChanged tells the clients the rules' new list, and every work
// again (their workflow counts).
func (s *Server) workflowsChanged() {
	list := s.Workflows()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "workflows", Workflows: &list})
	s.mu.Unlock()
	if works, err := s.Store.List(); err == nil {
		for _, w := range works {
			s.publish("updated", w)
		}
	}
}

// pushRules sends the rules to every connected node that takes them.
func (s *Server) pushRules() {
	nodes, err := s.Nodes()
	if err != nil {
		return
	}
	for _, n := range nodes {
		if n.Connected {
			s.pushRulesTo(n)
		}
	}
}

// pushRulesTo sends the rules to one node; an older node doesn't know the
// request and fires none.
func (s *Server) pushRulesTo(n api.Node) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rules := s.readRules(s.rulesPath())
	if rules == nil {
		rules = []api.Workflow{}
	}
	_, _ = s.Call(ctx, n.ID, "workflows.set", rules)
}

// setMainRules keeps the rules the main sent.
func (s *Server) setMainRules(body json.RawMessage) error {
	var rules []api.Workflow
	if err := json.Unmarshal(body, &rules); err != nil {
		return err
	}
	return workflows.Save(filepath.Join(s.StateDir, mainRulesFile), rules)
}

// ---- firing ----

// wfDecorate sets a work's workflow count and its waiting firings.
func (s *Server) wfDecorate(w *api.Work) {
	if isRemote(w.ID) || w.Status == api.StatusCompleted {
		return
	}
	w.Workflows = 0
	here := s.hereName()
	for _, r := range s.activeRules() {
		if r.On && workflows.InScope(r.Scope, *w, here) {
			w.Workflows++
		}
	}
	w.WorkflowAsks, _ = s.Store.PendingRuns(w.ID)
}

// evalWorkflows matches each work's change since the last poll against the
// rules. A work seen for the first time (new, or after a restart) is only
// recorded.
func (s *Server) evalWorkflows(works []api.Work) {
	st := s.wf()
	rules := s.activeRules()
	here := s.hereName()
	type firing struct {
		rule api.Workflow
		ev   workflows.Event
		w    api.Work
	}
	var fire []firing
	st.mu.Lock()
	seen := map[string]bool{}
	for _, w := range works {
		if w.Status == api.StatusCompleted {
			continue
		}
		seen[w.ID] = true
		cur := workflows.Take(w)
		prev, ok := st.prev[w.ID]
		st.prev[w.ID] = cur
		if !ok {
			continue
		}
		for _, ev := range workflows.Diff(prev, cur) {
			if ev.Trigger == api.TriggerPROpened {
				// A PR a Before rule held has opened: its round is done.
				go s.beforeOpened(w.ID, api.BeforePR)
			}
			for _, r := range rules {
				if workflows.Matches(r, ev, w, here) {
					fire = append(fire, firing{r, ev, w})
				}
			}
		}
	}
	for id := range st.prev {
		if !seen[id] {
			delete(st.prev, id)
		}
	}
	if cloudMachineDaemon() {
		_ = writeJSONFile(s.wfPrevPath(), st.prev)
	}
	st.mu.Unlock()
	for _, f := range fire {
		s.fireWorkflow(f.rule, f.ev, f.w)
	}
}

// fireWorkflow records one firing and runs it, or holds it for the user.
func (s *Server) fireWorkflow(r api.Workflow, ev workflows.Event, w api.Work) {
	once := ""
	if r.OncePerPR {
		once = workflows.OnceKey(r, ev)
		if done, err := s.Store.Fired(once); err != nil || done {
			return
		}
	}
	now := time.Now()
	if n, err := s.Store.RunsSince(r.ID, w.ID, now.Add(-time.Hour).Unix()); err != nil || n >= workflows.MaxPerHour {
		log.Printf("workflow %q: fired %d times on %s in the last hour; not again", r.Name, n, w.ID)
		return
	}
	run := api.WorkflowRun{Rule: r.ID, RuleName: r.Name, Work: w.ID, WorkSummary: w.Summary, Trigger: ev.Trigger,
		Why: ev.Why, State: api.RunRunning, Plan: plan(r, workflows.ValuesFor(w, ev)), Created: now.Unix()}
	if ev.PR != nil {
		run.PR, run.Ref = ev.PR.URL, ev.PR.Ref()
	} else if ev.Ticket != "" {
		run.Ref = ev.Ticket
	}
	if r.AskFirst {
		run.State = api.RunPending
	}
	evJSON, _ := json.Marshal(ev)
	run, err := s.Store.AddRun(run, once, string(evJSON))
	if err != nil {
		log.Printf("workflow %q: %v", r.Name, err)
		return
	}
	s.runChanged(run)
	if r.AskFirst {
		s.notice(api.Notice{Work: w.ID, Title: "Workflow waiting on you",
			Body: r.Name + " wants to run: " + run.Why})
		return
	}
	go s.execute(run, r, ev)
}

// plan is what a rule's actions will do, each a line.
func plan(r api.Workflow, v workflows.Values) []string {
	out := make([]string, 0, len(r.Actions))
	for _, a := range r.Actions {
		out = append(out, describe(a, v))
	}
	return out
}

func describe(a api.WorkflowAction, v workflows.Values) string {
	switch a.Kind {
	case api.ActionTellAgent:
		return fmt.Sprintf("Tell the agent: %q", workflows.Fill(a.Text, v))
	case api.ActionReviewHelper:
		return "Have " + a.Helper + " review the PR → " + workflows.OutcomeLabel(a.Outcome)
	case api.ActionPreReview:
		return "Get a take from " + workflows.Profiles(workflows.TeammatesOf(a)) + " → " + takeOutcome(a.Outcome)
	case api.ActionRequestReviewer:
		return "Request a review from " + a.Reviewer
	case api.ActionNotify:
		return fmt.Sprintf("Notify you: %q", workflows.Fill(a.Text, v))
	case api.ActionMoveTicket:
		return "Move " + orThe(v.Ticket, "the ticket") + " to " + a.Status
	case api.ActionPin:
		return "Pin the work"
	case api.ActionUnpin:
		return "Unpin the work"
	case api.ActionComplete:
		return "Mark the work complete"
	case api.ActionBuildBox:
		return "Switch the build box to " + a.Box
	}
	return a.Kind
}

func takeStage(p api.PreReview) string {
	switch p.Stage {
	case api.TakePlan:
		return "plan"
	case api.TakePR:
		return fmt.Sprintf("PR #%d", p.PR)
	}
	return "changes"
}

func takeOutcome(o string) string {
	if o == api.OutcomeFix {
		return "fix findings"
	}
	return "report"
}

func orThe(v, the string) string {
	if v == "" {
		return the
	}
	return v
}

// runChanged tells the clients about a firing: as a chat item of its work,
// as a "workflow" event (which a joined machine passes to its main), and
// in the work's waiting firings and the rules' last runs.
func (s *Server) runChanged(run api.WorkflowRun) {
	run.Delivery = s.deliveryOf(run.ID)
	item := runItem(run)
	list := s.Workflows()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "chat", ID: run.Work, Items: []api.ChatItem{item}})
	s.broadcast(api.Event{Type: "workflow", ID: run.Work, Run: &run})
	s.broadcast(api.Event{Type: "workflows", Workflows: &list})
	s.mu.Unlock()
	if w, err := s.Store.Get(run.Work); err == nil && w.Status != api.StatusCompleted {
		s.publish("updated", w)
	}
}

// notice tells every client to show the user something.
func (s *Server) notice(n api.Notice) {
	s.mu.Lock()
	s.broadcast(api.Event{Type: "notify", ID: n.Work, Notice: &n})
	s.mu.Unlock()
}

// runItem is a firing as a chat item.
func runItem(run api.WorkflowRun) api.ChatItem {
	r := run
	return api.ChatItem{ID: "wf-" + run.ID, Kind: api.ChatWorkflow, At: time.Unix(run.Created, 0).UTC().Format(time.RFC3339), Workflow: &r}
}

// withRuns merges a work's firings into its chat, by time.
func (s *Server) withRuns(id string, items []api.ChatItem) []api.ChatItem {
	runs, err := s.Store.Runs(id)
	if err != nil || len(runs) == 0 {
		return items
	}
	out := make([]api.ChatItem, 0, len(items)+len(runs))
	k := 0
	for i := range runs {
		runs[i].Delivery = s.deliveryOf(runs[i].ID)
	}
	for _, it := range items {
		for k < len(runs) && it.At != "" && runItem(runs[k]).At < it.At {
			out = append(out, runItem(runs[k]))
			k++
		}
		out = append(out, it)
	}
	for ; k < len(runs); k++ {
		out = append(out, runItem(runs[k]))
	}
	return out
}

// errNotPending means the firing doesn't wait for the user any more.
var errNotPending = errors.New("that workflow isn't waiting any more")

// RunNow runs an ask-first firing the user said yes to.
func (s *Server) RunNow(workID, runID string) (api.WorkflowRun, error) {
	run, err := s.Store.Run(runID)
	if err != nil || run.Work != workID {
		return run, store.ErrNoRun
	}
	if run.State != api.RunPending {
		return run, errNotPending
	}
	rules := s.activeRules()
	i, ok := workflows.Find(rules, run.Rule)
	if !ok {
		run.State, run.Error, run.Updated = api.RunFailed, "the workflow was deleted", time.Now().Unix()
		_ = s.Store.UpdateRun(run)
		s.runChanged(run)
		return run, nil
	}
	var ev workflows.Event
	if raw, err := s.Store.RunEvent(runID); err == nil {
		_ = json.Unmarshal([]byte(raw), &ev)
	}
	run.State, run.Updated = api.RunRunning, time.Now().Unix()
	_ = s.Store.UpdateRun(run)
	s.runChanged(run)
	s.execute(run, rules[i], ev)
	return s.Store.Run(runID)
}

// Skip drops an ask-first firing.
func (s *Server) Skip(workID, runID string) (api.WorkflowRun, error) {
	run, err := s.Store.Run(runID)
	if err != nil || run.Work != workID {
		return run, store.ErrNoRun
	}
	if run.State != api.RunPending {
		return run, errNotPending
	}
	run.State, run.Updated = api.RunSkipped, time.Now().Unix()
	if err := s.Store.UpdateRun(run); err != nil {
		return run, err
	}
	s.runChanged(run)
	return run, nil
}

// execute runs a firing's actions in order; the first that fails stops it.
func (s *Server) execute(run api.WorkflowRun, r api.Workflow, ev workflows.Event) {
	st := s.wf()
	st.mu.Lock()
	if st.running[run.ID] {
		st.mu.Unlock()
		return
	}
	st.running[run.ID] = true
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		delete(st.running, run.ID)
		st.mu.Unlock()
	}()

	run.State, run.Did = api.RunDone, nil
	for _, a := range r.Actions {
		w, err := s.Store.Get(run.Work)
		if err != nil {
			run.State, run.Error = api.RunFailed, "the work is gone"
			break
		}
		did, err := s.act(w, a, ev, r, run.ID)
		if did != "" {
			run.Did = append(run.Did, did)
		}
		if err != nil {
			run.State, run.Error = api.RunFailed, describe(a, workflows.ValuesFor(w, ev))+": "+err.Error()
			s.notice(api.Notice{Work: w.ID, Title: r.Name + " couldn't finish", Body: run.Error})
			break
		}
	}
	run.Updated = time.Now().Unix()
	_ = s.Store.UpdateRun(run)
	s.runChanged(run)
}

// act runs one action on a work for the firing ref and says what it did.
func (s *Server) act(w api.Work, a api.WorkflowAction, ev workflows.Event, r api.Workflow, ref string) (string, error) {
	v := workflows.ValuesFor(w, ev)
	switch a.Kind {
	case api.ActionTellAgent:
		text := workflows.Fill(a.Text, v)
		return s.tellFor(w, text, fmt.Sprintf("Told the agent: %q", text), ref), nil
	case api.ActionReviewHelper:
		target := "this work's pull request"
		if v.PRURL != "" {
			target = v.PRURL
		}
		msg := workflows.ReviewMessage(a.Helper, target, a.Outcome)
		return s.tellFor(w, msg, "Asked the agent to have "+a.Helper+" review "+orThe(v.PR, "the PR")+" → "+workflows.OutcomeLabel(a.Outcome), ref), nil
	case api.ActionPreReview:
		var dids []string
		for _, login := range workflows.TeammatesOf(a) {
			did, err := s.takeAction(w, login, a.Outcome)
			if did != "" {
				dids = append(dids, did)
			}
			if err != nil {
				return strings.Join(dids, "; "), err
			}
		}
		return strings.Join(dids, "; "), nil
	case api.ActionRequestReviewer:
		if v.PRURL == "" {
			return "", errors.New("the work has no open pull request")
		}
		if err := links.RequestReviewer(v.PRURL, a.Reviewer); err != nil {
			return "", err
		}
		return "Requested a review from " + a.Reviewer + " on " + v.PR, nil
	case api.ActionNotify:
		text := workflows.Fill(a.Text, v)
		s.notice(api.Notice{Work: w.ID, Title: r.Name, Body: text})
		return fmt.Sprintf("Notified you: %q", text), nil
	case api.ActionMoveTicket:
		if v.Ticket == "" {
			return "", errors.New("the work has no ticket")
		}
		if s.config().JiraVia() != setup.JiraACLI {
			// Only the agent reaches Jira here, through its connector.
			msg := fmt.Sprintf("Move %s to %s with your Jira tools.", v.Ticket, a.Status)
			return s.tellFor(w, msg, "Asked the agent to move "+v.Ticket+" to "+a.Status, ref), nil
		}
		if err := links.MoveTicket(v.Ticket, a.Status); err != nil {
			return "", err
		}
		s.Refresh()
		return "Moved " + v.Ticket + " to " + a.Status, nil
	case api.ActionPin, api.ActionUnpin:
		if _, err := s.SetPinned(w.ID, a.Kind == api.ActionPin); err != nil {
			return "", err
		}
		if a.Kind == api.ActionPin {
			return "Pinned the work", nil
		}
		return "Unpinned the work", nil
	case api.ActionComplete:
		_, unsaved, err := s.Complete(w.ID, false)
		if errors.Is(err, ErrUnsaved) {
			var repos []string
			for _, u := range unsaved {
				repos = append(repos, u.Repo)
			}
			return "", fmt.Errorf("it has unsaved changes in %s, so it was left as it is", strings.Join(repos, ", "))
		}
		if err != nil {
			return "", err
		}
		return "Marked the work complete", nil
	case api.ActionBuildBox:
		if strings.EqualFold(a.Box, api.ThisMac) {
			if _, err := s.SetBuildBox(w.ID, nil); err != nil {
				return "", err
			}
			return "Moved its builds back to this Mac", nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, m := range s.cloudMachines(ctx) {
			if m.Cloud != nil && strings.EqualFold(m.Name, a.Box) {
				if _, err := s.SetBuildBox(w.ID, &api.BuildBox{Provider: m.Cloud.Provider, ID: m.Cloud.ID, Name: m.Name}); err != nil {
					return "", err
				}
				return "Switched the build box to " + m.Name, nil
			}
		}
		return "", fmt.Errorf("there is no build box %q", a.Box)
	}
	return "", fmt.Errorf("%q isn't an action", a.Kind)
}

// takeAction runs one teammate's take for a rule after the fact (not a
// Before rule): its card shows in the chat, and with outcome fix its
// findings go to the agent.
func (s *Server) takeAction(w api.Work, login, outcome string) (string, error) {
	p, err := s.TakeNow(w.ID, api.StartPreReview{Login: login})
	if err != nil {
		return "", err
	}
	if p.State == api.PreReviewFailed {
		return "", errors.New(p.Error)
	}
	did := fmt.Sprintf("Got %s's take on the %s: %d findings", login, takeStage(p), len(p.Findings))
	if outcome == api.OutcomeFix && len(p.Findings) > 0 {
		var ids []string
		for _, f := range p.Findings {
			ids = append(ids, f.ID)
		}
		if _, err := s.FixPreReview(w.ID, p.ID, ids); err != nil {
			return did, err
		}
		return did + ", sent to the agent", nil
	}
	return did + ", in the chat", nil
}

// tellFor sends a work's agent something for the firing ref, and says
// whether it goes now or once the agent is free. The card shows whether it
// reached the agent.
func (s *Server) tellFor(w api.Work, text, did, ref string) string {
	free := w.Status == api.StatusIdle || w.Status == api.StatusRunning
	s.tell(w.ID, text, api.DeliveryWorkflow, ref)
	if !free {
		return did + " (once it's free)"
	}
	return did
}

// recordRemoteRun keeps a joined machine's firing as its rule's last run.
func (s *Server) recordRemoteRun(run api.WorkflowRun) {
	st := s.wf()
	st.mu.Lock()
	st.remoteLast[run.Rule] = run
	st.mu.Unlock()
	list := s.Workflows()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "workflows", Workflows: &list})
	s.mu.Unlock()
}

// ---- HTTP ----

func (s *Server) workflowRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /workflows", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Workflows())
	}))
	mux.HandleFunc("GET /workflows/catalog", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, workflows.Catalog(s.have(r.Context())))
	}))
	mux.HandleFunc("POST /workflows/parse", guard(s.parseWorkflowHandler))
	mux.HandleFunc("POST /workflows/check", guard(func(w http.ResponseWriter, r *http.Request) {
		var wf api.Workflow
		if err := decode(r, &wf); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wf = workflows.Clean(wf)
		p := workflows.Validate(wf, s.have(r.Context()))
		if p == nil {
			p = []string{}
		}
		writeJSON(w, http.StatusOK, api.WorkflowProblems{Problems: p, Notes: workflows.Notes(wf)})
	}))
	mux.HandleFunc("POST /workflows", guard(s.saveWorkflowHandler))
	mux.HandleFunc("PUT /workflows/{id}", guard(s.saveWorkflowHandler))
	mux.HandleFunc("PATCH /workflows/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetWorkflowOn
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wf, err := s.SetWorkflowOn(r.PathValue("id"), req.On)
		wfReply(w, http.StatusOK, wf, err)
	}))
	mux.HandleFunc("DELETE /workflows/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		wfReply(w, http.StatusNoContent, nil, s.DeleteWorkflow(r.PathValue("id")))
	}))
	mux.HandleFunc("GET /works/{id}/workflow-runs", guard(s.remoteOr(answerRaw, s.runsHandler)))
	mux.HandleFunc("POST /works/{id}/workflow-runs/{run}/{do}", guard(s.remoteOr(answerRaw, s.runActionHandler)))
}

func wfReply(w http.ResponseWriter, status int, v any, err error) {
	var pe *ProblemsError
	switch {
	case errors.As(err, &pe):
		writeJSON(w, http.StatusBadRequest, api.WorkflowProblems{Problems: pe.Problems})
	case errors.Is(err, errNoRule), errors.Is(err, store.ErrNoRun):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, errNotPending):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	case v == nil:
		w.WriteHeader(status)
	default:
		writeJSON(w, status, v)
	}
}

func (s *Server) saveWorkflowHandler(w http.ResponseWriter, r *http.Request) {
	var wf api.Workflow
	if err := decode(r, &wf); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	status := http.StatusCreated
	if id := r.PathValue("id"); id != "" {
		wf.ID, status = id, http.StatusOK
	} else {
		wf.ID = ""
	}
	saved, err := s.SaveWorkflow(r.Context(), wf)
	wfReply(w, status, saved, err)
}

func (s *Server) parseWorkflowHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ParseWorkflow
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, err := workflows.Parse(r.Context(), req.Sentence, s.have(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) runsHandler(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Store.Runs(r.PathValue("id"))
	if runs == nil {
		runs = []api.WorkflowRun{}
	}
	wfReply(w, http.StatusOK, runs, err)
}

func (s *Server) runActionHandler(w http.ResponseWriter, r *http.Request) {
	var (
		run api.WorkflowRun
		err error
	)
	switch r.PathValue("do") {
	case "run":
		run, err = s.RunNow(r.PathValue("id"), r.PathValue("run"))
	case "skip":
		run, err = s.Skip(r.PathValue("id"), r.PathValue("run"))
	default:
		http.Error(w, "run or skip", http.StatusNotFound)
		return
	}
	wfReply(w, http.StatusOK, run, err)
}
