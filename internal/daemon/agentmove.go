package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A work's agent moving its own work to another machine (the work_move
// tool), when the user asks it to. The main runs it all, for its own works
// and for its joined machines' (whose agents' calls reach it as the
// "work.move.ask" request): it runs the Move button's checks, asks the
// user on this machine, and once they approve waits for the agent's turn
// to end before it moves the work, as the Move button would. A joined
// machine only passes its agent's call on: it never moves a work itself,
// and nothing it says can approve one.

// agentMovePoll is how often a move waiting for its agent's turn to end
// looks again.
var agentMovePoll = time.Second

// agentMove is an approved move waiting for its agent's turn to end.
type agentMove struct {
	work    string // the main's id for it
	machine string
	a       api.Approval
	cancel  chan struct{}
	// started is set once the move itself is under way: it can't be
	// cancelled then.
	started bool
}

type agentMoves struct {
	mu sync.Mutex
	by map[string]*agentMove // by work id
}

var agentMovesBy sync.Map // *Server -> *agentMoves

func (s *Server) agentMoves() *agentMoves {
	v, _ := agentMovesBy.LoadOrStore(s, &agentMoves{by: map[string]*agentMove{}})
	return v.(*agentMoves)
}

// movingTo is the machine a work moves to once its agent's turn ends, or "".
func (s *Server) movingTo(id string) string {
	ms := s.agentMoves()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if m := ms.by[id]; m != nil {
		return m.machine
	}
	return ""
}

// AgentMove is the work_move tool, for the work id (the main's id for it):
// with no machine named, it lists the machines the work could move to;
// otherwise it checks the move as the Move button does, asks the user, and
// once they approve, the work moves when its agent's turn ends. A check
// that fails returns its reason without asking anyone.
func (s *Server) AgentMove(id string, req api.AgentMove) (api.AgentMoved, error) {
	ctx, cancel := context.WithTimeout(context.Background(), moveTimeout)
	defer cancel()
	w, from, err := s.moveWorkNow(ctx, id)
	if err != nil {
		return api.AgentMoved{}, err
	}
	machines := s.moveMachines(ctx, w, from)
	if strings.TrimSpace(req.Machine) == "" {
		return api.AgentMoved{Say: machinesText(machines, from)}, nil
	}
	to, err := pickMachine(req.Machine, machines)
	if err != nil {
		return api.AgentMoved{}, badRequestf("%v. %s Ask the user which one they mean.", err, machinesText(machines, from))
	}
	if to == from {
		return api.AgentMoved{}, badRequestf("this work is already on %s", to)
	}
	if err := s.agentMoveCheck(ctx, id, w, to); err != nil {
		return api.AgentMoved{}, err
	}
	reason := strings.TrimSpace(req.Reason)
	a := api.Approval{Work: id, Kind: api.ApprovalMove, Summary: "Move this work to " + to,
		Detail: "needs your OK: move to " + to, Machine: to, Title: reason}
	if reason != "" {
		a.Summary += ": " + reason
	}
	a, err = s.ask(a, approvalAction{Move: &api.AgentMove{Machine: to, Reason: reason}})
	if errors.Is(err, ErrWaiting) {
		return api.AgentMoved{Say: fmt.Sprintf("This is waiting for the user's approval in Lasagna. If they approve, Lasagna moves the work to %s once you finish your turn; until then it stays here. Don't retry it and don't work around it: carry on with anything else, or stop and wait.", to)}, nil
	}
	if err != nil {
		return api.AgentMoved{}, err
	}
	s.queueMove(a, to)
	return api.AgentMoved{Say: approvedText(to, s.toMainFromNode(id, to))}, nil
}

// toMainFromNode reports whether a move of the work goes from a joined
// machine to this one: its agent then waits here for the user to start it.
func (s *Server) toMainFromNode(id, to string) bool {
	return isRemote(id) && to == MachineName()
}

func approvedText(to string, queued bool) string {
	say := fmt.Sprintf("Approved: the move to %s starts when you finish this turn. Wrap up now: make sure everything is committed (uncommitted changes stop the move), say in a line or two where you got to, and end your turn. Don't start anything new.", to)
	if queued {
		return say + fmt.Sprintf(" On %s the work arrives queued: a work coming to the main machine from another one never starts its agent by itself, so tell the user they need to start it there.", to)
	}
	return say + fmt.Sprintf(" On %s a fresh agent carries the work on from its branches, with a note about the move in its CLAUDE.md.", to)
}

// moveWorkNow is the work as it is now, and the machine it's on.
func (s *Server) moveWorkNow(ctx context.Context, id string) (api.Work, string, error) {
	if isRemote(id) {
		w, ok := s.remoteWorkRaw(ctx, id)
		if !ok {
			return api.Work{}, "", badRequest("no such work")
		}
		name, _ := splitRemote(id)
		return w, name, nil
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, "", err
	}
	return w, MachineName(), nil
}

// agentMoveCheck is the Move button's check of a move, before the user is
// asked: nothing already waiting, every change committed, the target
// online, with the repos, and no branch there that would stop it.
func (s *Server) agentMoveCheck(ctx context.Context, id string, w api.Work, to string) error {
	if m := s.movingTo(id); m != "" {
		return badRequestf("a move to %s is already approved: it starts when your turn ends", m)
	}
	if w.Status == api.StatusCompleted {
		return badRequest("this work is completed")
	}
	if len(w.Approvals) > 0 || len(s.pendingFor(id)) > 0 {
		return badRequest("this work has approvals waiting for the user; they need answering before it can move")
	}
	unsaved, err := s.moveUnsaved(ctx, id)
	if err != nil {
		return err
	}
	var dirty []api.Unsaved
	for _, u := range unsaved {
		if u.Reason == "uncommitted changes" {
			dirty = append(dirty, u)
		}
	}
	if len(dirty) > 0 {
		return badRequest("can't move it: " + (&MoveUnsavedError{Unsaved: dirty}).Error())
	}
	check, err := s.MoveCheckFor(id, to)
	if err != nil {
		return badRequestf("can't move it to %s: %v", to, err)
	}
	if len(check.Missing) > 0 && !s.clonesRepos(to) {
		return badRequestf("can't move it to %s: that machine has no %s repo and runs an older Lasagna that can't clone it; update it first",
			to, strings.Join(check.Missing, ", "))
	}
	if err := conflictsStop(check.Conflicts, false); err != nil {
		var c *MoveConflictError
		if errors.As(err, &c) {
			c.Machine = to
		}
		return badRequestf("can't move it to %s: %v. Only the user can replace that branch, with the Move button", to, err)
	}
	return nil
}

// clonesRepos reports whether the machine named clones the repos a work
// moved to it needs (this machine always does).
func (s *Server) clonesRepos(name string) bool {
	if name == MachineName() {
		return true
	}
	n, _, err := s.nodeNamed(name)
	return err == nil && s.withLive(n).HasFeature(api.FeatureCloneRepos)
}

// moveUnsaved is what a work holds that isn't pushed, per repo, read on
// the machine it's on.
func (s *Server) moveUnsaved(ctx context.Context, id string) ([]api.Unsaved, error) {
	if !isRemote(id) {
		return s.Unsaved(id)
	}
	name, local := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, badRequestf("%s is offline", name)
	}
	res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: http.MethodGet, Path: "/works/" + local + "/unsaved"})
	if err != nil {
		return nil, err
	}
	if res.Status >= 300 {
		return nil, fmt.Errorf("%s: %s", name, strings.TrimSpace(string(res.Body)))
	}
	var out []api.Unsaved
	return out, json.Unmarshal(res.Body, &out)
}

// moveMachine is a machine a work could move to, as the agent is told.
type moveMachine struct {
	name    string
	main    bool
	online  bool
	missing []string
	// known says whether it said which repos it has.
	known bool
}

// moveMachines lists this machine and the joined ones, with whether each
// is online and has the work's repos.
func (s *Server) moveMachines(ctx context.Context, w api.Work, from string) []moveMachine {
	var repos []api.MoveRepo
	for _, r := range w.Repos {
		repos = append(repos, api.MoveRepo{Name: r.Name, Branch: r.Branch})
	}
	here := moveMachine{name: MachineName(), main: true, online: true, known: true}
	cfg := s.config()
	for _, r := range repos {
		if _, ok := cfg.Repo(r.Name); !ok {
			here.missing = append(here.missing, r.Name)
		}
	}
	out := []moveMachine{here}
	nodes, _ := s.Nodes()
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	for _, n := range nodes {
		m := moveMachine{name: n.Name, online: n.Connected}
		if n.Connected && n.Name != from && n.HasFeature(api.FeatureAgentMove) {
			var check api.MoveCheck
			if err := s.moveCall(moveSide{node: &n, name: n.Name}, "work.move.check", api.MoveCheckRequest{Repos: repos}, &check); err == nil {
				m.missing, m.known = check.Missing, true
			}
		}
		out = append(out, m)
	}
	return out
}

// machinesText says which machines a work can move to, for its agent.
func machinesText(machines []moveMachine, from string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "This work is on %s. The machines it can move to:", from)
	n := 0
	for _, m := range machines {
		if m.name == from {
			continue
		}
		n++
		line := "\n- " + m.name
		if m.main {
			line += " (the main machine, the user's Mac)"
		}
		switch {
		case !m.online:
			line += ": offline"
		case !m.known:
			line += ": online (runs an older Lasagna that doesn't say which repos it has)"
		case len(m.missing) > 0:
			line += ": online; it clones " + strings.Join(m.missing, ", ") + " when the work moves there"
		default:
			line += ": online, has this work's repos"
		}
		b.WriteString(line)
	}
	if n == 0 {
		return fmt.Sprintf("This work is on %s, and no other machine is joined to the main one, so there is nowhere to move it.", from)
	}
	return b.String()
}

// pickMachine finds the machine the agent named: by name, any case, or the
// main by "main" or "this Mac". A name that starts only one machine's
// name will do.
func pickMachine(name string, machines []moveMachine) (string, error) {
	want := strings.ToLower(strings.TrimSpace(name))
	want = strings.TrimPrefix(strings.TrimPrefix(want, "the "), "my ")
	switch want {
	case "main", "main machine", "this mac", "mac", "the mac", "my mac":
		return MachineName(), nil
	}
	var prefix []string
	for _, m := range machines {
		l := strings.ToLower(m.name)
		if l == want {
			return m.name, nil
		}
		if strings.HasPrefix(l, want) {
			prefix = append(prefix, m.name)
		}
	}
	switch len(prefix) {
	case 1:
		return prefix[0], nil
	case 0:
		return "", fmt.Errorf("no machine called %q", name)
	}
	return "", fmt.Errorf("%q could be %s", name, strings.Join(prefix, " or "))
}

// queueMove holds an approved move until the work's agent finishes its
// turn, and says so on the work and in its chat.
func (s *Server) queueMove(a api.Approval, to string) {
	m := &agentMove{work: a.Work, machine: to, a: a, cancel: make(chan struct{})}
	ms := s.agentMoves()
	ms.mu.Lock()
	if old := ms.by[a.Work]; old != nil && !old.started {
		close(old.cancel)
	}
	ms.by[a.Work] = m
	ms.mu.Unlock()
	a.State, a.Outcome, a.Decided = api.ApprovalApproved, fmt.Sprintf("moves to %s once its agent finishes its turn", to), time.Now().Unix()
	s.finished(a)
	s.approvalsChanged(a.Work)
	go s.moveAfterTurn(m)
}

// carryOutMove answers a move asked about before the agent's call stopped
// waiting: approved, it moves once the agent's turn ends (the agent isn't
// told: it may be idle already); declined, the agent is told.
func (s *Server) carryOutMove(a api.Approval, mv api.AgentMove, approve bool) {
	if approve {
		s.queueMove(a, mv.Machine)
		return
	}
	a.State, a.Outcome, a.Decided = api.ApprovalDeclined, "declined", time.Now().Unix()
	s.finished(a)
	_ = s.tellWork(a.Work, fmt.Sprintf("The user declined your earlier request to move this work to %s. It stays here; don't move it another way.", mv.Machine), api.DeliveryApproval, a.ID)
}

// moveAfterTurn waits until the work's agent is done with its turn (idle,
// or gone) with nothing waiting on the user, then moves it. However long
// that takes, it waits: the user can cancel it meanwhile.
func (s *Server) moveAfterTurn(m *agentMove) {
	t := time.NewTicker(agentMovePoll)
	defer t.Stop()
	for {
		select {
		case <-m.cancel:
			return
		case <-t.C:
		}
		ready, gone := s.turnOver(m.work)
		if gone {
			s.endMove(m, api.ApprovalFailed, fmt.Sprintf("didn't move to %s: the work was completed or removed first", m.machine))
			return
		}
		if ready {
			break
		}
	}
	ms := s.agentMoves()
	ms.mu.Lock()
	if ms.by[m.work] != m {
		ms.mu.Unlock()
		return // cancelled just now
	}
	m.started = true
	ms.mu.Unlock()

	moved, err := s.Move(m.work, m.machine, false)
	switch {
	case err != nil && moved.ID == "":
		msg := fmt.Sprintf("couldn't move it to %s: %v. It stays here", m.machine, err)
		s.endMove(m, api.ApprovalFailed, msg)
		s.notice(api.Notice{Work: m.work, Title: "Couldn't move the work to " + m.machine, Body: err.Error() + ". It stays where it was."})
	case err != nil:
		s.endMove(m, api.ApprovalApproved, fmt.Sprintf("moved it to %s as %s, but %v", m.machine, moved.ID, err))
	default:
		outcome := fmt.Sprintf("moved it to %s as %s", m.machine, moved.ID)
		body := "Its agent carries on there."
		if moved.Status == api.StatusQueued {
			outcome += "; it waits there for you to start it"
			body = "It's queued there: start it when you're ready."
		}
		s.endMove(m, api.ApprovalApproved, outcome)
		s.notice(api.Notice{Work: moved.ID, Title: "Moved to " + m.machine, Body: body})
	}
}

// turnOver reports whether the work's agent is done with its turn and
// nothing waits on the user, or the work is gone.
func (s *Server) turnOver(id string) (ready, gone bool) {
	var w api.Work
	if isRemote(id) {
		cached, ok := s.cachedRemote(id)
		if !ok {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			cached, ok = s.remoteWorkRaw(ctx, id)
			cancel()
			if !ok {
				name, _ := splitRemote(id)
				_, on, err := s.nodeNamed(name)
				return false, err != nil || on
			}
		}
		if cached.Offline {
			return false, false
		}
		w = cached
	} else {
		var err error
		if w, err = s.Store.Get(id); err != nil {
			return false, true
		}
		w.Approvals = s.pendingFor(id)
	}
	if isRemote(id) {
		w.Approvals = append(w.Approvals, s.pendingFor(id)...)
	}
	switch w.Status {
	case api.StatusCompleted:
		return false, true
	case api.StatusIdle, api.StatusEnded, api.StatusQueued:
		return len(w.Approvals) == 0, false
	}
	return false, false
}

// endMove is a waiting move's end: its card says how it went, and the work
// no longer shows it.
func (s *Server) endMove(m *agentMove, state, outcome string) {
	ms := s.agentMoves()
	ms.mu.Lock()
	if ms.by[m.work] == m {
		delete(ms.by, m.work)
	}
	ms.mu.Unlock()
	a := m.a
	a.State, a.Outcome, a.Decided = state, outcome, time.Now().Unix()
	s.finished(a)
	s.approvalsChanged(m.work)
}

// CancelMove stops a move waiting for the work's agent to finish its turn.
func (s *Server) CancelMove(id string) error {
	ms := s.agentMoves()
	ms.mu.Lock()
	m := ms.by[id]
	if m == nil {
		ms.mu.Unlock()
		return badRequest("no move is waiting for this work")
	}
	if m.started {
		ms.mu.Unlock()
		return conflict("it's moving now; it can't be stopped")
	}
	delete(ms.by, id)
	close(m.cancel)
	ms.mu.Unlock()
	a := m.a
	a.State, a.Outcome, a.Decided = api.ApprovalDeclined, fmt.Sprintf("cancelled the move to %s; the work stays here", m.machine), time.Now().Unix()
	s.finished(a)
	s.approvalsChanged(id)
	return nil
}

// cachedRemote is a joined machine's work as the main last heard of it.
func (s *Server) cachedRemote(id string) (api.Work, bool) {
	nodeWorksMu.Lock()
	defer nodeWorksMu.Unlock()
	for _, nw := range s.nodeWorksLocked() {
		for _, w := range nw.works {
			if w.ID == id {
				return w, true
			}
		}
	}
	return api.Work{}, false
}

// overlayRemote adds to a joined machine's work what the main holds for
// it: a move waiting for the user (the work then needs input) or for its
// agent's turn to end.
func (s *Server) overlayRemote(w api.Work) api.Work {
	if held := s.pendingFor(w.ID); len(held) > 0 {
		w.Approvals = append(slices.Clone(w.Approvals), held...)
		if w.Status != api.StatusCompleted {
			w.Status, w.StatusDetail = api.StatusNeedsInput, held[0].Detail
		}
	}
	w.MovingTo = s.movingTo(w.ID)
	return w
}

// republishRemote sends the clients a joined machine's work again, with
// what the main holds for it.
func (s *Server) republishRemote(id string) {
	if w, ok := s.cachedRemote(id); ok {
		w = s.overlayRemote(w)
		s.emit(api.Event{Type: "updated", Work: &w})
	}
}

// nodeAsksMove is a joined machine passing on its agent's work_move call:
// only ever about one of its own works, and asked of the user here.
func (s *Server) nodeAsksMove(n api.Node, body json.RawMessage) (api.AgentMoved, error) {
	var req api.AgentMove
	if err := json.Unmarshal(body, &req); err != nil {
		return api.AgentMoved{}, err
	}
	if req.ID == "" || isRemote(req.ID) {
		return api.AgentMoved{}, errors.New("which work?")
	}
	return s.AgentMove(RemoteID(n.Name, req.ID), req)
}

// agentMoveHandler is POST /works/{id}/move/agent: the work's agent asks
// to move it. On a joined machine the main asks the user, and moves it.
func (s *Server) agentMoveHandler(w http.ResponseWriter, r *http.Request) {
	var req api.AgentMove
	if !decode(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if isRemote(id) {
		http.Error(w, "only a work's own agent asks to move it, on the machine it runs on", http.StatusBadRequest)
		return
	}
	if s.config().Remote.Main == "" {
		out, err := s.AgentMove(id, req)
		reply(w, http.StatusOK, out, err)
		return
	}
	if _, err := s.Store.Get(id); err != nil {
		reply(w, http.StatusOK, nil, err)
		return
	}
	wait := max(s.ApprovalWait, defaultApprovalWait) + moveTimeout
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	raw, err := s.askMain(ctx, "work.move.ask", api.AgentMove{ID: id, Machine: req.Machine, Reason: req.Reason})
	if err != nil && strings.HasPrefix(err.Error(), "unknown method") {
		err = badRequest("the main machine runs an older Lasagna that can't move a work for its agent: update it, or ask the user to move the work with the Move button")
	}
	var out api.AgentMoved
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	reply(w, http.StatusOK, out, err)
}

// cancelMoveHandler is POST /works/{id}/move/cancel, on the main, for its
// works and its joined machines'.
func (s *Server) cancelMoveHandler(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, map[string]bool{"ok": true}, s.CancelMove(r.PathValue("id")))
}
