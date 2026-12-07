package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// What an agent is told when the user says no, or doesn't answer.
var (
	ErrDeclined = errors.New("the user declined; don't try another way")
	ErrNoAnswer = errors.New("the user didn't answer in time; ask them in the conversation before trying again")
)

type pendingApproval struct {
	a    api.Approval
	done chan bool
}

// Ask holds an outward action until the user approves or declines it in
// Lasagna: the work shows as needing input, and the work pane lists what
// will happen. It returns nil once approved. This is Lasagna's own check,
// so it holds whatever permission mode Claude runs in.
func (s *Server) Ask(workID, kind, summary, detail string) error {
	// amu is held across the status write and the approval going in, and
	// readers (Get, Works) hold it across reading both, so no reader sees an
	// approval on a work whose status doesn't say so. The detail is the
	// oldest waiting approval's.
	s.amu.Lock()
	shown := detail
	if pending := s.pendingLocked(workID); len(pending) > 0 {
		shown = pending[0].Detail
	}
	_ = s.setStatus(workID, api.StatusNeedsInput, shown)
	if s.approvals == nil {
		s.approvals = map[string]*pendingApproval{}
	}
	s.aseq++
	p := &pendingApproval{
		a:    api.Approval{ID: fmt.Sprintf("a-%d", s.aseq), Work: workID, Kind: kind, Summary: summary, Detail: detail, Created: time.Now().Unix()},
		done: make(chan bool, 1),
	}
	s.approvals[p.a.ID] = p
	s.amu.Unlock()
	s.approvalsChanged(workID)

	timeout := s.ApprovalTimeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	var approved, answered bool
	select {
	case approved = <-p.done:
		answered = true
	case <-time.After(timeout):
	}
	s.amu.Lock()
	delete(s.approvals, p.a.ID)
	if pending := s.pendingLocked(workID); len(pending) > 0 {
		_ = s.setStatus(workID, api.StatusNeedsInput, pending[0].Detail)
	} else {
		// The agent's tool call carries on (or fails) either way.
		_ = s.setStatus(workID, api.StatusWorking, "")
	}
	s.amu.Unlock()
	s.approvalsChanged(workID)
	switch {
	case !answered:
		return ErrNoAnswer
	case !approved:
		return ErrDeclined
	}
	return nil
}

// DeclineAll answers every waiting approval with no, so the tool calls
// waiting on them return now instead of when they time out. Tests call it
// before shutting a server down.
func (s *Server) DeclineAll() {
	s.amu.Lock()
	defer s.amu.Unlock()
	for _, p := range s.approvals {
		select {
		case p.done <- false:
		default: // answered already
		}
	}
}

// Decide answers a waiting approval.
func (s *Server) Decide(id string, approve bool) error {
	s.amu.Lock()
	p, ok := s.approvals[id]
	s.amu.Unlock()
	if !ok {
		return fmt.Errorf("no approval %s is waiting", id)
	}
	select {
	case p.done <- approve:
	default: // answered already
	}
	return nil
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
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// decorate adds what lives only in the daemon's memory to a stored work.
func (s *Server) decorate(w api.Work) api.Work {
	w.Approvals = s.pendingFor(w.ID)
	s.wfDecorate(&w)
	s.pairDecorate(&w)
	return w
}

// approvalsChanged sends the work out so panes redraw its approvals. The
// status that goes with them was set where they changed, under amu.
func (s *Server) approvalsChanged(workID string) {
	if w, err := s.Store.Get(workID); err == nil {
		s.publish("updated", w)
	}
}

// AskedCreateTicket is ticket creation for a work's agent: the user says
// yes first. With acli the daemon then makes the ticket. Through Claude's
// Atlassian connector the agent makes it: the answer's Do says so, and the
// work holds a grant that lets one Jira create call past the guard.
func (s *Server) AskedCreateTicket(id string, req api.NewTicket) (api.NewTicketResult, error) {
	space := strings.ToUpper(strings.TrimSpace(req.Space))
	via := s.config().JiraVia()
	if via == setup.JiraNone {
		return api.NewTicketResult{}, errNoJira
	}
	kind := strings.TrimSpace(req.Type)
	if kind == "" {
		kind = "ticket"
	}
	summary := fmt.Sprintf("Create a %s in %s: %q", kind, space, strings.TrimSpace(req.Summary))
	if err := s.Ask(id, api.ApprovalTicket, summary, "needs your OK: create ticket in "+space); err != nil {
		return api.NewTicketResult{}, err
	}
	if via == setup.JiraConnector {
		s.grantTicket(id)
		w, err := s.Get(id)
		return api.NewTicketResult{Work: w, Do: fmt.Sprintf(
			"Approved: create it now with your Atlassian tools (space %s, summary %q, and the description), then call ticket_link with the new key, its title and status.",
			space, strings.TrimSpace(req.Summary))}, err
	}
	w, err := s.CreateTicket(id, req)
	return api.NewTicketResult{Work: w}, err
}

// errNoJira is a ticket asked for on a machine that can't reach Jira.
var errNoJira = errors.New("this machine can't reach Jira: connect the Atlassian connector in Claude (claude.ai → Settings → Connectors) or log acli in, then run lasagna setup")

// grantTTL is how long an approval to create a ticket lasts for the agent
// to make it with its own tools.
const grantTTL = 10 * time.Minute

// grantTicket lets a work's agent make one Jira ticket with its own tools.
func (s *Server) grantTicket(workID string) {
	s.amu.Lock()
	defer s.amu.Unlock()
	if s.grants == nil {
		s.grants = map[string][]time.Time{}
	}
	s.grants[workID] = append(s.grants[workID], time.Now().Add(grantTTL))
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
// it, once the user says yes.
func (s *Server) OpenPR(id string, req api.NewPR) (api.OpenedPR, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.OpenedPR{}, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return api.OpenedPR{}, errors.New("a PR needs a title")
	}
	var repo api.WorkRepo
	for _, r := range w.Repos {
		if r.Name == req.Repo {
			repo = r
		}
	}
	if repo.Worktree == "" {
		return api.OpenedPR{}, fmt.Errorf("this work has no worktree of %q: its first edit there makes one", req.Repo)
	}
	draft := ""
	if req.Draft {
		draft = " draft"
	}
	commit := strings.TrimSpace(req.Commit)
	// The files to commit are fixed when the user is asked, and named on
	// the card: what the agent adds after that isn't committed.
	var files []string
	if commit != "" {
		files = uncommittedFiles(repo.Worktree)
		if len(files) == 0 {
			commit = ""
		}
	}
	// A Before-PR rule holds the PR here too, for an agent whose guard
	// doesn't see pr_create (one started before Lasagna watched it).
	if reason := s.beforeHold(w, api.BeforePR, repo.Name, true); reason != "" {
		return api.OpenedPR{}, &heldError{reason}
	}
	summary := fmt.Sprintf("Open a%s PR in %s from %s: %q", draft, repo.Name, repo.Branch, title)
	if commit != "" {
		summary = fmt.Sprintf("Commit %s in %s (%q), push %s and open a%s PR: %q",
			fileList(files), repo.Name, commit, repo.Branch, draft, title)
	}
	if err := s.Ask(id, api.ApprovalPR, summary, "needs your OK: open PR in "+repo.Name); err != nil {
		return api.OpenedPR{}, err
	}
	if commit != "" {
		// Only the files the user saw on the card.
		args := append([]string{"add", "-A", "--"}, files...)
		if out, err := run(repo.Worktree, "git", args...); err != nil {
			return api.OpenedPR{}, fmt.Errorf("git add: %w: %s", err, out)
		}
		if out, err := run(repo.Worktree, "git", "commit", "-q", "-m", commit); err != nil {
			return api.OpenedPR{}, fmt.Errorf("git commit: %w: %s", err, out)
		}
	}
	if out, err := run(repo.Worktree, "git", "push", "-u", "origin", repo.Branch); err != nil {
		return api.OpenedPR{}, fmt.Errorf("git push: %w: %s", err, out)
	}
	body := s.beforeNote(w.ID, req.Body)
	args := []string{"pr", "create", "--head", repo.Branch, "--title", title, "--body", body}
	if req.Draft {
		args = append(args, "--draft")
	}
	out, err := run(repo.Worktree, "gh", args...)
	if err != nil {
		return api.OpenedPR{}, fmt.Errorf("gh pr create: %w: %s", err, out)
	}
	s.beforeOpened(w.ID, api.BeforePR)
	s.Refresh() // the poller finds the PR by its branch
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return api.OpenedPR{Repo: repo.Name, URL: strings.TrimSpace(lines[len(lines)-1])}, nil
}

func run(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// askReply sends a declined or unanswered request back as 403, so the
// agent sees the reason rather than a server error.
func askReply(w http.ResponseWriter, v any, err error) {
	var held *heldError
	if errors.Is(err, ErrDeclined) || errors.Is(err, ErrNoAnswer) || errors.As(err, &held) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	reply(w, http.StatusOK, v, err)
}

func (s *Server) openPRHandler(w http.ResponseWriter, r *http.Request) {
	var req api.NewPR
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pr, err := s.OpenPR(r.PathValue("id"), req)
	askReply(w, pr, err)
}

func (s *Server) approvalsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pendingFor(r.PathValue("id")))
}

func (s *Server) decideHandler(w http.ResponseWriter, r *http.Request) {
	var d api.Decision
	if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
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
