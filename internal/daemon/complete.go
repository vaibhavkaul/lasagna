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
	s.dropApprovals(id)
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil && !strings.Contains(err.Error(), "can't find") && !tmux.NoServer(err) {
		return w, nil, err
	}
	for _, r := range w.Repos {
		if r.Worktree != "" {
			if _, err := os.Stat(r.Worktree); err == nil {
				// Checked above: nothing here is lost, or the user chose to
				// discard it. --force also takes untracked files.
				if err := removeWorktree(r.Path, r.Worktree); err != nil {
					return w, nil, fmt.Errorf("removing the %s worktree: %w", r.Name, err)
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
	s.broadcastLocked(api.Event{Type: "removed", ID: id})
	s.mu.Unlock()
	s.forgetChat(id)
	w, err = s.Store.Get(id)
	return w, nil, err
}

// removeWorktree removes a work's checkout of a repo. One git no longer
// knows as main's worktree is removed through the repo it does belong to
// (the repo was moved or cloned again); one git can't read at all was
// already reported as unsaved, so it is left for the work folder's removal.
func removeWorktree(main, path string) error {
	out, err := exec.Command("git", "-C", main, "worktree", "remove", "--force", path).CombinedOutput()
	if err == nil {
		return nil
	}
	if !strings.Contains(string(out), "is not a working tree") {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	common, cerr := exec.Command("git", "-C", path, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if cerr != nil {
		return nil // not a checkout git can read: the folder goes with the work
	}
	repo := strings.TrimSuffix(strings.TrimSpace(string(common)), "/.git")
	if out, err := exec.Command("git", "-C", repo, "worktree", "remove", "--force", path).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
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
