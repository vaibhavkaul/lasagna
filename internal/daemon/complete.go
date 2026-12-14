package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// ErrUnsaved is Complete refusing a work that holds work no remote has.
var ErrUnsaved = errors.New("the work holds changes that aren't saved anywhere else")

// Unsaved lists what completing a work would lose, per repo.
func (s *Server) Unsaved(id string) ([]api.Unsaved, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	return unsavedIn(w), nil
}

func unsavedIn(w api.Work) []api.Unsaved {
	var out []api.Unsaved
	for _, r := range w.Repos {
		if why := worktree.Unsaved(r.Path, r.Worktree, r.Branch); why != "" {
			out = append(out, api.Unsaved{Repo: r.Name, Branch: r.Branch, Reason: why})
		}
	}
	return out
}

// Complete finishes a work: its agent stops, each repo's worktree is
// removed with its local branch (the remote branch and PR stay), the work
// folder goes, and a record is kept with the summary, tickets, PRs and
// docs. A work holding unsaved work is refused with what it holds, unless
// discard, which throws that work away.
func (s *Server) Complete(id string, discard bool) (api.Work, []api.Unsaved, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, nil, err
	}
	if w.Status == api.StatusCompleted {
		return w, nil, nil
	}
	unsaved := unsavedIn(w)
	if len(unsaved) > 0 && !discard {
		return w, unsaved, ErrUnsaved
	}
	// Anything the agent still waits on is answered no.
	for _, a := range s.pendingFor(id) {
		_ = s.Decide(a.ID, false)
	}
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil && !strings.Contains(err.Error(), "can't find") && !tmux.NoServer(err) {
		return w, nil, err
	}
	for _, r := range w.Repos {
		if r.Worktree != "" {
			if _, err := os.Stat(r.Worktree); err == nil {
				// Checked above: nothing here is lost, or the user chose to
				// discard it. --force also takes untracked files.
				if out, err := exec.Command("git", "-C", r.Path, "worktree", "remove", "--force", r.Worktree).CombinedOutput(); err != nil {
					return w, nil, fmt.Errorf("removing the %s worktree: %w: %s", r.Name, err, strings.TrimSpace(string(out)))
				}
			}
		}
		_ = exec.Command("git", "-C", r.Path, "worktree", "prune").Run()
		// The branch's commits are on a remote or another branch (or are
		// being discarded), so -D loses nothing that wasn't chosen.
		_ = exec.Command("git", "-C", r.Path, "branch", "-D", r.Branch).Run()
	}
	if w.Folder != "" {
		if err := os.RemoveAll(w.Folder); err != nil {
			return w, nil, err
		}
	}
	if err := s.Store.MarkCompleted(id, time.Now().Unix()); err != nil {
		return w, nil, err
	}
	s.mu.Lock()
	delete(s.held, id)
	s.broadcast(api.Event{Type: "removed", ID: id})
	s.mu.Unlock()
	s.forgetChat(id)
	w, err = s.Store.Get(id)
	return w, nil, err
}

func (s *Server) completeHandler(w http.ResponseWriter, r *http.Request) {
	var req api.Complete
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	wk, unsaved, err := s.Complete(r.PathValue("id"), req.Discard)
	if errors.Is(err, ErrUnsaved) {
		writeJSON(w, http.StatusConflict, api.CompleteRefused{Unsaved: unsaved})
		return
	}
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) unsavedHandler(w http.ResponseWriter, r *http.Request) {
	unsaved, err := s.Unsaved(r.PathValue("id"))
	if unsaved == nil {
		unsaved = []api.Unsaved{}
	}
	reply(w, http.StatusOK, unsaved, err)
}
