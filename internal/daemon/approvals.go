package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// approvalAction is what an approval does once the user answers it. The
// only approval left is a repo's secrets the main offers to copy to
// another machine after a clone (repoclone.go). It is kept in the store
// with the approval.
type approvalAction struct {
	Secrets *secretsAction `json:"secrets,omitempty"`
}

type pendingApproval struct {
	a   api.Approval
	act approvalAction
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
// the next one's detail while any wait, else what its last hook said. amu
// is held.
func (s *Server) settleLocked(workID string) {
	if pending := s.pendingLocked(workID); len(pending) > 0 {
		_ = s.setStatus(workID, api.StatusNeedsInput, pending[0].Detail)
		return
	}
	status := api.StatusWorking
	if s.lastHook(workID) == "Stop" {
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
		if p.act.Secrets == nil {
			// A PR, ticket or move an older version asked about: Lasagna
			// no longer asks for those.
			_ = s.Store.FinishApproval(st.ID, api.ApprovalDeclined, "Lasagna no longer asks for this", "", time.Now().Unix())
			continue
		}
		p.a.Machine = p.act.Secrets.Node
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

// dropApprovals answers a work's approvals no without telling its agent:
// the work is being completed.
func (s *Server) dropApprovals(workID string) {
	s.amu.Lock()
	var dropped []string
	for id, p := range s.approvals {
		if p.a.Work != workID {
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

// Decide answers a waiting approval: Lasagna does it (or not) in the
// background, and the answer returns at once.
func (s *Server) Decide(id string, approve bool) error {
	s.amu.Lock()
	p, ok := s.approvals[id]
	if !ok {
		s.amu.Unlock()
		return fmt.Errorf("no approval %s is waiting", id)
	}
	// Out of the list first, so a second click can't do it twice.
	delete(s.approvals, id)
	s.settleLocked(p.a.Work)
	s.amu.Unlock()
	s.approvalsChanged(p.a.Work)
	s.later.Add(1)
	go func() {
		defer s.later.Done()
		if p.act.Secrets != nil {
			s.carryOutSecrets(p.a, *p.act.Secrets, approve)
		}
	}()
	return nil
}

// finished records an answered approval and shows its card in the chat.
func (s *Server) finished(a api.Approval) {
	_ = s.Store.FinishApproval(a.ID, a.State, a.Outcome, a.URL, a.Decided)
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
	var names map[string]string
	if s.Store != nil {
		names, _ = s.Store.WorkNames()
	}
	for i := range works {
		works[i].AgentName = names[works[i].ID]
		works[i].NativeChat = hasNativeChat(works[i].Agent)
		if works[i].Status == api.StatusRunning && terminalAgent(works[i].Agent) {
			if a, ok := s.activity.Load(works[i].ID); ok {
				works[i].Activity = a.(string)
			}
		}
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

// OpenPR is the app's Commit & PR: the user's own action, so it pushes
// the work's branch of a repo and opens the PR at once (committing what's
// uncommitted first, when asked). A Before-PR rule still holds it.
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
	req.Commit = strings.TrimSpace(req.Commit)
	var files []string
	if req.Commit != "" {
		files = uncommittedFiles(repo.Worktree)
	}
	if reason := s.beforeHold(w, api.BeforePR, repo.Name); reason != "" {
		return api.OpenedPR{}, &heldError{reason}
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
	return api.WorkRepo{}, badRequestf("this task has no worktree of %q: its first edit there makes one", name)
}

// pushAndOpen commits the uncommitted files (when the request commits),
// pushes the branch and runs gh pr create.
func (s *Server) pushAndOpen(w api.Work, repo api.WorkRepo, req api.NewPR, files []string) (api.OpenedPR, error) {
	if req.Commit != "" && len(files) > 0 {
		args := append([]string{"add", "-A", "--"}, files...)
		if out, err := run(repo.Worktree, "git", args...); err != nil {
			return api.OpenedPR{Repo: repo.Name}, fmt.Errorf("git add: %w: %s", err, out)
		}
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

// runTimeout bounds one git or gh command run for a PR or a move, so a push that hangs on the network fails instead of holding the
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
