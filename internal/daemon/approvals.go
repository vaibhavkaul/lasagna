package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// What an agent is told when the user says no, or hasn't answered by the
// time its call stops waiting.
var (
	ErrDeclined = errors.New("the user declined; don't try another way")
	ErrWaiting  = errors.New("This is waiting for the user's approval in Lasagna. Lasagna will do it itself once they approve, and tell you the result here. Don't retry it and don't work around it: carry on with anything else, or stop and wait.")
)

// defaultApprovalWait is how long an agent's call waits for the answer
// before it returns with ErrWaiting: well inside MCP and Claude tool
// timeouts.
const defaultApprovalWait = 3 * time.Minute

// approvalAction is what an approval does once approved after the agent's
// call stopped waiting: the PR to open (with the files fixed when the user
// was asked), or the ticket to make. It is kept in the store with the
// approval.
type approvalAction struct {
	PR     *api.NewPR     `json:"pr,omitempty"`
	Files  []string       `json:"files,omitempty"`
	Ticket *api.NewTicket `json:"ticket,omitempty"`
	Move   *api.AgentMove `json:"move,omitempty"`
	// Secrets is a repo's secrets the main offers to copy (no call waits
	// on it).
	Secrets *secretsAction `json:"secrets,omitempty"`
}

type pendingApproval struct {
	a   api.Approval
	act approvalAction
	// done takes the answer while the agent's call waits for it; nil once
	// the call stopped waiting, and Lasagna does it itself.
	done chan bool
}

// Ask holds an outward action until the user approves or declines it in
// Lasagna: the work shows as needing input, and the app and web UI show
// what will happen. It returns nil once approved. This is Lasagna's own check,
// so it holds whatever permission mode Claude runs in.
func (s *Server) Ask(workID, kind, summary, detail string) error {
	_, err := s.ask(api.Approval{Work: workID, Kind: kind, Summary: summary, Detail: detail}, approvalAction{})
	return err
}

// ask holds an approval for the user. Answered while the agent's call
// waits, it returns nil or ErrDeclined. Unanswered when the wait runs out,
// it returns ErrWaiting and stays pending (in the store, so a restart
// keeps it): Approve then does act, and the agent is told how it went.
// The approval is returned as it was asked, with its id.
func (s *Server) ask(a api.Approval, act approvalAction) (api.Approval, error) {
	a.Created, a.State = time.Now().Unix(), api.ApprovalPending
	req, _ := json.Marshal(act)
	a, err := s.Store.AddApproval(a, string(req))
	if err != nil {
		return a, err
	}
	p := &pendingApproval{a: a, act: act, done: make(chan bool, 1)}
	// amu is held across the status write and the approval going in, and
	// readers (Get, Works) hold it across reading both, so no reader sees an
	// approval on a work whose status doesn't say so. The detail is the
	// oldest waiting approval's.
	s.amu.Lock()
	shown := a.Detail
	if pending := s.pendingLocked(a.Work); len(pending) > 0 {
		shown = pending[0].Detail
	}
	_ = s.setStatus(a.Work, api.StatusNeedsInput, shown)
	if s.approvals == nil {
		s.approvals = map[string]*pendingApproval{}
	}
	s.approvals[a.ID] = p
	s.amu.Unlock()
	s.approvalsChanged(a.Work)

	wait := s.ApprovalWait
	if wait == 0 {
		wait = defaultApprovalWait
	}
	var approved, answered bool
	select {
	case approved = <-p.done:
		answered = true
	case <-time.After(wait):
	}
	s.amu.Lock()
	if !answered {
		// Decide sends under amu, so an answer either came in just now or
		// comes later to Lasagna.
		select {
		case approved = <-p.done:
			answered = true
		default:
			p.done = nil
			p.a.Later = true
		}
	}
	if answered {
		delete(s.approvals, a.ID)
		s.settleLocked(a.Work, true)
	}
	s.amu.Unlock()
	s.approvalsChanged(a.Work)
	if !answered {
		return a, ErrWaiting
	}
	state := api.ApprovalApproved
	if !approved {
		state = api.ApprovalDeclined
	}
	_ = s.Store.FinishApproval(a.ID, state, "", "", time.Now().Unix())
	if !approved {
		return a, ErrDeclined
	}
	return a, nil
}

// hold asks the user about something no call waits on: approved, Decide
// does it.
func (s *Server) hold(a api.Approval, act approvalAction) (api.Approval, error) {
	a.Created, a.State, a.Later = time.Now().Unix(), api.ApprovalPending, true
	req, _ := json.Marshal(act)
	a, err := s.Store.AddApproval(a, string(req))
	if err != nil {
		return a, err
	}
	s.amu.Lock()
	shown := a.Detail
	if pending := s.pendingLocked(a.Work); len(pending) > 0 {
		shown = pending[0].Detail
	}
	_ = s.setStatus(a.Work, api.StatusNeedsInput, shown)
	if s.approvals == nil {
		s.approvals = map[string]*pendingApproval{}
	}
	s.approvals[a.ID] = &pendingApproval{a: a, act: act}
	s.amu.Unlock()
	s.approvalsChanged(a.Work)
	return a, nil
}

// settleLocked sets a work's status once one of its approvals is answered:
// the next one's detail while any wait, else working when the agent's call
// carries on, or what its last hook said when it doesn't. amu is held.
func (s *Server) settleLocked(workID string, inCall bool) {
	if pending := s.pendingLocked(workID); len(pending) > 0 {
		_ = s.setStatus(workID, api.StatusNeedsInput, pending[0].Detail)
		return
	}
	status := api.StatusWorking
	if !inCall && s.lastHook(workID) == "Stop" {
		status = api.StatusIdle
	}
	_ = s.setStatus(workID, status, "")
}

// lastHook is the event of the last hook heard from a work since the
// daemon started, or "".
func (s *Server) lastHook(workID string) string {
	st := s.dls()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.hooks[workID].event
}

// ResumeApprovals takes back the approvals still waiting when the daemon
// last stopped. No call waits on them: Approve does them.
func (s *Server) ResumeApprovals() {
	list, err := s.Store.PendingApprovals()
	if err != nil || len(list) == 0 {
		return
	}
	works := map[string]bool{}
	s.amu.Lock()
	if s.approvals == nil {
		s.approvals = map[string]*pendingApproval{}
	}
	for _, st := range list {
		if w, err := s.Store.Get(st.Work); err != nil || w.Status == api.StatusCompleted {
			_ = s.Store.FinishApproval(st.ID, api.ApprovalDeclined, "", "", time.Now().Unix())
			continue
		}
		p := &pendingApproval{a: st.Approval}
		p.a.Later = true
		_ = json.Unmarshal([]byte(st.Request), &p.act)
		if p.act.Move != nil {
			p.a.Machine = p.act.Move.Machine
		}
		if p.act.Secrets != nil {
			p.a.Machine = p.act.Secrets.Node
		}
		s.approvals[p.a.ID] = p
		works[p.a.Work] = true
	}
	for id := range works {
		_ = s.setStatus(id, api.StatusNeedsInput, s.pendingLocked(id)[0].Detail)
	}
	s.amu.Unlock()
	for id := range works {
		s.approvalsChanged(id)
	}
}

// DeclineAll answers every approval a call waits on with no, so those
// calls return now. Tests call it before shutting a server down.
func (s *Server) DeclineAll() {
	s.amu.Lock()
	defer s.amu.Unlock()
	for _, p := range s.approvals {
		if p.done == nil {
			continue
		}
		select {
		case p.done <- false:
		default: // answered already
		}
	}
}

// dropApprovals answers a work's approvals no without telling its agent:
// the work is being completed.
func (s *Server) dropApprovals(workID string) {
	s.amu.Lock()
	var dropped []string
	for id, p := range s.approvals {
		if p.a.Work != workID {
			continue
		}
		if p.done != nil {
			select {
			case p.done <- false:
			default:
			}
			continue
		}
		delete(s.approvals, id)
		dropped = append(dropped, id)
	}
	s.amu.Unlock()
	for _, id := range dropped {
		_ = s.Store.FinishApproval(id, api.ApprovalDeclined, "", "", time.Now().Unix())
	}
}

// Decide answers a waiting approval. While the agent's call waits, the
// answer goes to it, as before. After, Lasagna does it (or not) and tells
// the agent, in the background: the answer returns at once.
func (s *Server) Decide(id string, approve bool) error {
	s.amu.Lock()
	p, ok := s.approvals[id]
	if !ok {
		s.amu.Unlock()
		return fmt.Errorf("no approval %s is waiting", id)
	}
	if p.done != nil {
		select {
		case p.done <- approve:
		default: // answered already
		}
		s.amu.Unlock()
		return nil
	}
	// Out of the list first, so a second click can't do it twice.
	delete(s.approvals, id)
	s.settleLocked(p.a.Work, false)
	s.amu.Unlock()
	s.approvalsChanged(p.a.Work)
	s.later.Add(1)
	go func() {
		defer s.later.Done()
		if p.act.Move != nil {
			s.carryOutMove(p.a, *p.act.Move, approve)
			return
		}
		if p.act.Secrets != nil {
			s.carryOutSecrets(p.a, *p.act.Secrets, approve)
			return
		}
		s.carryOut(p.a, p.act, approve)
	}()
	return nil
}

// carryOut does an approval answered after the agent's call stopped
// waiting, and tells the agent how it went through the delivery ledger.
func (s *Server) carryOut(a api.Approval, act approvalAction, approve bool) {
	now := time.Now().Unix()
	if !approve {
		a.State, a.Outcome, a.Decided = api.ApprovalDeclined, "declined", now
		s.finished(a)
		s.tell(a.Work, fmt.Sprintf("The user declined your earlier request: %s. Don't do it another way.", a.Summary), api.DeliveryApproval, a.ID)
		return
	}
	outcome, url, msg, err := s.perform(a, act)
	a.State, a.Outcome, a.URL, a.Decided = api.ApprovalApproved, outcome, url, time.Now().Unix()
	if err != nil {
		a.State = api.ApprovalFailed
	}
	s.finished(a)
	s.tell(a.Work, msg, api.DeliveryApproval, a.ID)
}

// perform does what an approval asked for and says how it went: for the
// chat card (outcome, url) and for the agent (msg).
func (s *Server) perform(a api.Approval, act approvalAction) (outcome, url, msg string, err error) {
	switch {
	case act.PR != nil:
		w, err := s.Store.Get(a.Work)
		var pr api.OpenedPR
		if err == nil {
			var repo api.WorkRepo
			repo, err = workRepo(w, act.PR.Repo)
			if err == nil {
				pr, err = s.pushAndOpen(w, repo, *act.PR, act.Files)
			}
		}
		if err != nil {
			return "couldn't open the PR: " + err.Error(), "", fmt.Sprintf(
				"The user approved your pull request %q, but opening it failed: %v. Tell the user; fix what's wrong if you can, then call pr_create again.",
				act.PR.Title, err), err
		}
		return prOutcome(pr, act.PR.Title), pr.URL, "The user approved your pull request, and Lasagna opened it: " + pr.URL, nil
	case act.Ticket != nil:
		res, outcome, url, err := s.makeTicket(a.Work, *act.Ticket, time.Hour)
		if err != nil {
			return "couldn't create the ticket: " + err.Error(), "", fmt.Sprintf(
				"The user approved your ticket %q, but creating it failed: %v. Tell the user before trying again.", act.Ticket.Summary, err), err
		}
		if res.Do != "" {
			return outcome, url, res.Do, nil
		}
		return outcome, url, fmt.Sprintf("The user approved your ticket, and Lasagna %s (%s). It's linked to this work.", outcome, url), nil
	}
	return "approved", "", fmt.Sprintf("The user approved your earlier request: %s. Go ahead.", a.Summary), nil
}

// finished records an answered approval and shows its card in the chat.
func (s *Server) finished(a api.Approval) {
	_ = s.Store.FinishApproval(a.ID, a.State, a.Outcome, a.URL, a.Decided)
	s.approvalCard(a)
}

// autoApproved records an action the user's Approvals setting approved,
// and leaves its card in the work's chat.
func (s *Server) autoApproved(a api.Approval, outcome, url string) {
	now := time.Now().Unix()
	a.Created, a.Decided, a.State, a.Outcome, a.URL = now, now, api.ApprovalAuto, outcome, url
	if stored, err := s.Store.AddApproval(a, ""); err == nil {
		a = stored
	}
	s.approvalCard(a)
}

// approvalCard sends an answered approval's chat card to the clients.
func (s *Server) approvalCard(a api.Approval) {
	s.emit(api.Event{Type: "chat", ID: a.Work, Items: []api.ChatItem{approvalItem(a)}})
}

func approvalItem(a api.Approval) api.ChatItem {
	at := a.Decided
	if at == 0 {
		at = a.Created
	}
	return api.ChatItem{ID: "ap-" + a.ID, Kind: api.ChatApproved, At: time.Unix(at, 0).UTC().Format(time.RFC3339), Approved: &a}
}

// withApprovals merges a work's answered approvals' cards into its chat,
// by time.
func (s *Server) withApprovals(id string, items []api.ChatItem) []api.ChatItem {
	list, err := s.Store.ApprovalCards(id)
	if err != nil || len(list) == 0 {
		return items
	}
	out := make([]api.ChatItem, 0, len(items)+len(list))
	k := 0
	for _, it := range items {
		for k < len(list) && it.At != "" && approvalItem(list[k].Approval).At < it.At {
			out = append(out, approvalItem(list[k].Approval))
			k++
		}
		out = append(out, it)
	}
	for ; k < len(list); k++ {
		out = append(out, approvalItem(list[k].Approval))
	}
	return out
}

// prOutcome is an opened PR for a chat card: "opened PR #12 in api: Title".
func prOutcome(pr api.OpenedPR, title string) string {
	what := "opened a PR"
	if i := strings.LastIndex(pr.URL, "/pull/"); i >= 0 {
		what = "opened PR #" + pr.URL[i+len("/pull/"):]
	}
	return fmt.Sprintf("%s in %s: %s", what, pr.Repo, title)
}

// pendingFor lists a work's waiting approvals, oldest first.
func (s *Server) pendingFor(workID string) []api.Approval {
	s.amu.Lock()
	defer s.amu.Unlock()
	return s.pendingLocked(workID)
}

// pendingLocked is pendingFor for a caller already holding amu.
func (s *Server) pendingLocked(workID string) []api.Approval {
	var out []api.Approval
	for _, p := range s.approvals {
		if p.a.Work == workID {
			out = append(out, p.a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return approvalSeq(out[i].ID) < approvalSeq(out[j].ID) })
	return out
}

// approvalSeq is the number of an approval's id ("a-12").
func approvalSeq(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "a-"))
	return n
}

// pendingByWorkLocked is every waiting approval, by work, each list in
// the order they were asked; the caller holds amu.
func (s *Server) pendingByWorkLocked() map[string][]api.Approval {
	out := map[string][]api.Approval{}
	for _, p := range s.approvals {
		out[p.a.Work] = append(out[p.a.Work], p.a)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return approvalSeq(list[i].ID) < approvalSeq(list[j].ID) })
	}
	return out
}

// decorate adds what lives only in the daemon's memory to a stored work.
func (s *Server) decorate(w api.Work) api.Work {
	ws := []api.Work{w}
	s.decorateAll(ws, map[string][]api.Approval{w.ID: s.pendingFor(w.ID)})
	return ws[0]
}

// decorateAll adds what lives only in the daemon's memory to stored works:
// their waiting approvals (from pending, by work id), workflow badges and
// pair. Every work, every client reply and every event goes through here.
func (s *Server) decorateAll(works []api.Work, pending map[string][]api.Approval) {
	rules, here := s.activeRules(), s.hereName()
	for i := range works {
		works[i].Approvals = pending[works[i].ID]
		works[i].MovingTo = s.movingTo(works[i].ID)
		s.wfDecorate(&works[i], rules, here)
		s.pairDecorate(&works[i])
	}
}

// approvalsChanged sends the work out so panes redraw its approvals. The
// status that goes with them was set where they changed, under amu.
func (s *Server) approvalsChanged(workID string) {
	if isRemote(workID) {
		// A move the main asks about for a joined machine's work.
		s.republishRemote(workID)
		return
	}
	if w, err := s.Store.Get(workID); err == nil {
		s.publish("updated", w)
	}
}

// AskedCreateTicket is ticket creation for a work's agent: the user says
// yes first, unless their Approvals setting does. With acli the daemon then
// makes the ticket. Through Claude's Atlassian connector the agent makes
// it: the answer's Do says so, and the work holds a grant that lets one
// Jira create call past the guard.
func (s *Server) AskedCreateTicket(id string, req api.NewTicket) (api.NewTicketResult, error) {
	space := strings.ToUpper(strings.TrimSpace(req.Space))
	if s.config().JiraVia() == setup.JiraNone {
		return api.NewTicketResult{}, errNoJira
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return api.NewTicketResult{}, err
	}
	kind := strings.TrimSpace(req.Type)
	if kind == "" {
		kind = "ticket"
	}
	title := strings.TrimSpace(req.Summary)
	a := api.Approval{Work: id, Kind: api.ApprovalTicket, Summary: fmt.Sprintf("Create a %s in %s: %q", kind, space, title),
		Detail: "needs your OK: create ticket in " + space, Space: space, Title: title}
	if s.autoApproves(w, api.ApprovalTicket, space, false) {
		res, outcome, url, err := s.makeTicket(id, req, grantTTL)
		if err != nil {
			outcome = "couldn't create the ticket: " + err.Error()
		}
		s.autoApproved(a, outcome, url)
		return res, err
	}
	if _, err := s.ask(a, approvalAction{Ticket: &req}); err != nil {
		if errors.Is(err, ErrWaiting) {
			return api.NewTicketResult{Work: s.decorate(w), Waiting: err.Error()}, nil
		}
		return api.NewTicketResult{}, err
	}
	res, _, _, err := s.makeTicket(id, req, grantTTL)
	return res, err
}

// makeTicket makes an approved ticket: with acli the daemon creates and
// links it; through the connector the work gets a grant (lasting ttl) and
// Do tells the agent to make it. outcome and url are for a chat card.
func (s *Server) makeTicket(id string, req api.NewTicket, ttl time.Duration) (res api.NewTicketResult, outcome, url string, err error) {
	space := strings.ToUpper(strings.TrimSpace(req.Space))
	if s.config().JiraVia() == setup.JiraConnector {
		s.grantTicketFor(id, ttl)
		w, err := s.Get(id)
		return api.NewTicketResult{Work: w, Do: fmt.Sprintf(
				"Approved: create it now with your Atlassian tools (space %s, summary %q, and the description), then call ticket_link with the new key, its title and status.",
				space, strings.TrimSpace(req.Summary))},
			"let the agent create the ticket in " + space + " with its Atlassian tools", "", err
	}
	before, _ := s.Store.Get(id)
	known := map[string]bool{}
	for _, t := range before.Tickets {
		known[t.Key] = true
	}
	w, err := s.CreateTicket(id, req)
	if err != nil {
		return api.NewTicketResult{}, "", "", err
	}
	outcome = "created a ticket in " + space
	for _, t := range w.Tickets {
		if !known[t.Key] {
			outcome, url = fmt.Sprintf("created %s: %s", t.Key, strings.TrimSpace(req.Summary)), t.URL
		}
	}
	return api.NewTicketResult{Work: w}, outcome, url, nil
}

// errNoJira is a ticket asked for on a machine that can't reach Jira.
var errNoJira = badRequest("this machine can't reach Jira: connect the Atlassian connector in Claude (claude.ai → Settings → Connectors) or log acli in, then run lasagna setup")

// grantTTL is how long an approval to create a ticket lasts for the agent
// to make it with its own tools.
const grantTTL = 10 * time.Minute

// grantTicket lets a work's agent make one Jira ticket with its own tools.
func (s *Server) grantTicket(workID string) { s.grantTicketFor(workID, grantTTL) }

// grantTicketFor is grantTicket lasting ttl: longer for an approval the
// agent hears of only once it is back at its prompt.
func (s *Server) grantTicketFor(workID string, ttl time.Duration) {
	s.amu.Lock()
	defer s.amu.Unlock()
	if s.grants == nil {
		s.grants = map[string][]time.Time{}
	}
	s.grants[workID] = append(s.grants[workID], time.Now().Add(ttl))
}

// takeTicketGrant uses up one of a work's grants, and reports whether it
// had one that hasn't expired.
func (s *Server) takeTicketGrant(workID string) bool {
	s.amu.Lock()
	defer s.amu.Unlock()
	now := time.Now()
	for i, until := range s.grants[workID] {
		if now.Before(until) {
			s.grants[workID] = append(s.grants[workID][:i:i], s.grants[workID][i+1:]...)
			return true
		}
	}
	delete(s.grants, workID)
	return false
}

// OpenPR pushes the work's branch of a repo and opens a pull request from
// it, once the user says yes (or their Approvals setting does).
func (s *Server) OpenPR(id string, req api.NewPR) (api.OpenedPR, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.OpenedPR{}, err
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		return api.OpenedPR{}, badRequest("a PR needs a title")
	}
	repo, err := workRepo(w, req.Repo)
	if err != nil {
		return api.OpenedPR{}, err
	}
	draft := ""
	if req.Draft {
		draft = " draft"
	}
	req.Commit = strings.TrimSpace(req.Commit)
	// The files to commit are fixed when the user is asked, and named on
	// the card: what the agent adds after that isn't committed.
	var files []string
	if req.Commit != "" {
		files = uncommittedFiles(repo.Worktree)
		if len(files) == 0 {
			req.Commit = ""
		}
	}
	// A Before-PR rule holds the PR here too, for an agent whose guard
	// doesn't see pr_create (one started before Lasagna watched it). It
	// runs before auto-approve, which only skips the yes or no.
	if reason := s.beforeHold(w, api.BeforePR, repo.Name, true); reason != "" {
		return api.OpenedPR{}, &heldError{reason}
	}
	summary := fmt.Sprintf("Open a%s PR in %s from %s: %q", draft, repo.Name, repo.Branch, req.Title)
	if req.Commit != "" {
		summary = fmt.Sprintf("Commit %s in %s (%q), push %s and open a%s PR: %q",
			fileList(files), repo.Name, req.Commit, repo.Branch, draft, req.Title)
	}
	a := api.Approval{Work: id, Kind: api.ApprovalPR, Summary: summary, Detail: "needs your OK: open PR in " + repo.Name,
		Repo: repo.Name, Title: req.Title, Draft: req.Draft}
	if s.autoApproves(w, api.ApprovalPR, repo.Name, req.Draft) {
		pr, err := s.pushAndOpen(w, repo, req, files)
		outcome := prOutcome(pr, req.Title)
		if err != nil {
			outcome = "couldn't open the PR in " + repo.Name + ": " + err.Error()
		}
		s.autoApproved(a, outcome, pr.URL)
		return pr, err
	}
	if _, err := s.ask(a, approvalAction{PR: &req, Files: files}); err != nil {
		if errors.Is(err, ErrWaiting) {
			return api.OpenedPR{Repo: repo.Name, Waiting: err.Error()}, nil
		}
		return api.OpenedPR{}, err
	}
	return s.pushAndOpen(w, repo, req, files)
}

// workRepo is a work's repo by name, with a worktree.
func workRepo(w api.Work, name string) (api.WorkRepo, error) {
	for _, r := range w.Repos {
		if r.Name == name && r.Worktree != "" {
			return r, nil
		}
	}
	return api.WorkRepo{}, badRequestf("this work has no worktree of %q: its first edit there makes one", name)
}

// pushAndOpen does an approved PR: commits the files the user saw (when
// the request commits), pushes the branch and runs gh pr create.
func (s *Server) pushAndOpen(w api.Work, repo api.WorkRepo, req api.NewPR, files []string) (api.OpenedPR, error) {
	if req.Commit != "" && len(files) > 0 {
		// Only the files the user saw on the card.
		args := append([]string{"add", "-A", "--"}, files...)
		if out, err := run(repo.Worktree, "git", args...); err != nil {
			return api.OpenedPR{Repo: repo.Name}, fmt.Errorf("git add: %w: %s", err, out)
		}
		// Approved later, the agent may have committed them itself.
		if _, err := run(repo.Worktree, "git", "diff", "--cached", "--quiet"); err != nil {
			if out, err := run(repo.Worktree, "git", "commit", "-q", "-m", req.Commit); err != nil {
				return api.OpenedPR{Repo: repo.Name}, fmt.Errorf("git commit: %w: %s", err, out)
			}
		}
	}
	if out, err := run(repo.Worktree, "git", "push", "-u", "origin", repo.Branch); err != nil {
		return api.OpenedPR{Repo: repo.Name}, fmt.Errorf("git push: %w: %s", err, out)
	}
	body := s.beforeNote(w.ID, req.Body)
	args := []string{"pr", "create", "--head", repo.Branch, "--title", req.Title, "--body", body}
	if req.Draft {
		args = append(args, "--draft")
	}
	out, err := run(repo.Worktree, "gh", args...)
	if err != nil {
		return api.OpenedPR{Repo: repo.Name}, fmt.Errorf("gh pr create: %w: %s", err, out)
	}
	s.beforeOpened(w.ID, api.BeforePR)
	s.Refresh() // the poller finds the PR by its branch
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return api.OpenedPR{Repo: repo.Name, URL: strings.TrimSpace(lines[len(lines)-1])}, nil
}

// runTimeout bounds one git or gh command run for an approved PR or a
// move, so a push that hangs on the network fails instead of holding the
// request forever.
const runTimeout = 5 * time.Minute

// run runs a command in dir and returns what it printed. Git never asks
// for credentials on a terminal (there is none), and the command is
// stopped after runTimeout.
func run(dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = fmt.Errorf("%s %s didn't finish within %s", name, args[0], runTimeout)
	}
	return string(out), err
}

func (s *Server) openPRHandler(w http.ResponseWriter, r *http.Request) {
	var req api.NewPR
	if !decode(w, r, &req) {
		return
	}
	pr, err := s.OpenPR(r.PathValue("id"), req)
	reply(w, http.StatusOK, pr, err)
}

func (s *Server) approvalsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pendingFor(r.PathValue("id")))
}

func (s *Server) decideHandler(w http.ResponseWriter, r *http.Request) {
	var d api.Decision
	if !decode(w, r, &d) {
		return
	}
	if err := s.Decide(r.PathValue("id"), d.Approve); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// uncommittedFiles lists a worktree's changed, deleted and untracked files
// (each file, not just its folder), as git status names them. Ignored files
// aren't listed.
func uncommittedFiles(worktree string) []string {
	out, err := exec.Command("git", "-C", worktree, "status", "--porcelain", "-z", "--untracked-files=all").Output()
	if err != nil {
		return nil
	}
	var files []string
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		files = append(files, e[3:])
		// A rename or copy is followed by the path it came from.
		if e[0] == 'R' || e[0] == 'C' {
			if i+1 < len(entries) && entries[i+1] != "" {
				files = append(files, entries[i+1])
			}
			i++
		}
	}
	return files
}

// fileList names files for an approval card: all of them up to eight, then
// a count of the rest.
func fileList(files []string) string {
	const show = 8
	noun := "files"
	if len(files) == 1 {
		noun = "file"
	}
	names := files
	more := ""
	if len(files) > show {
		names = files[:show]
		more = fmt.Sprintf(" and %d more", len(files)-show)
	}
	return fmt.Sprintf("%d %s (%s%s)", len(files), noun, strings.Join(names, ", "), more)
}
