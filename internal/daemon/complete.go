package daemon

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// ErrUnsaved is Complete refusing a work that holds work no remote has.
var ErrUnsaved = errors.New("the task holds changes that aren't saved anywhere else")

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
	w, unsaved, _, err := s.complete(id, discard, nil)
	return w, unsaved, err
}

// complete is Complete that also moves the work's files named in
// trash to the Trash; trashErr says which of them couldn't go (they stay).
func (s *Server) complete(id string, discard bool, trash []string) (_ api.Work, _ []api.Unsaved, trashErr, _ error) {
	// Looking for unsaved work reads every file of a big repo, so it is
	// done before the lock, and again only if the repos changed meanwhile.
	seen, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, nil, nil, err
	}
	if seen.Status == api.StatusCompleted {
		return seen, nil, nil, nil
	}
	unsaved := unsavedIn(seen)
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, nil, nil, err
	}
	if w.Status == api.StatusCompleted {
		return w, nil, nil, nil
	}
	if !sameCheckouts(seen, w) {
		unsaved = unsavedIn(w)
	}
	if len(unsaved) > 0 && !discard {
		return w, unsaved, nil, ErrUnsaved
	}
	if err := s.checkScratchDotfiles(w); err != nil {
		return w, nil, nil, err
	}
	// Anything the agent still waits on is answered no.
	s.dropApprovals(id)
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil && !strings.Contains(err.Error(), "can't find") && !tmux.NoServer(err) {
		return w, nil, nil, err
	}
	if trashErr, err = s.keepFiles(&w, trash); err != nil {
		return w, nil, nil, err
	}
	for _, r := range w.Repos {
		if r.Worktree != "" {
			if _, err := os.Stat(r.Worktree); err == nil {
				// Checked above: nothing here is lost, or the user chose to
				// discard it. --force also takes untracked files.
				if err := s.dropWorktree(r.Path, r.Worktree); err != nil {
					return w, nil, nil, fmt.Errorf("removing the %s worktree: %w", r.Name, err)
				}
			}
		}
		_ = exec.Command("git", "-C", r.Path, "worktree", "prune").Run()
		// The branch's commits are on a remote or another branch (or are
		// being discarded), so -D loses nothing that wasn't chosen.
		_ = exec.Command("git", "-C", r.Path, "branch", "-D", r.Branch).Run()
	}
	if err := s.removeFolder(w); err != nil {
		return w, nil, trashErr, err
	}
	if err := s.Store.MarkCompleted(id, time.Now().Unix()); err != nil {
		return w, nil, trashErr, err
	}
	// A workshop task that is completed is done, and no longer waits on you.
	if _, ok := s.TaskStages().Stages[id]; ok && s.Store.SetStage(id, api.TaskDone, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	s.forgetWork(id)
	w, err = s.Store.Get(id)
	return w, nil, trashErr, err
}

// sameCheckouts reports whether a and b hold the same repos and branches.
func sameCheckouts(a, b api.Work) bool {
	return slices.EqualFunc(a.Repos, b.Repos, func(x, y api.WorkRepo) bool {
		return x.Path == y.Path && x.Worktree == y.Worktree && x.Branch == y.Branch
	})
}

// dropWorktree removes a work's checkout of a repo without waiting for its
// files to be deleted: a linked worktree is set aside and git forgets it.
// Anything else (a repo's own checkout, a locked worktree, one git can't
// read) goes to removeWorktree, which refuses what git refuses.
func (s *Server) dropWorktree(main, path string) error {
	out, err := exec.Command("git", "-C", path, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir", "--show-toplevel").Output()
	dirs := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(dirs) != 3 || dirs[0] == dirs[1] || !sameFile(dirs[2], path) {
		return removeWorktree(main, path)
	}
	if _, err := os.Stat(filepath.Join(dirs[0], "locked")); err == nil {
		return removeWorktree(main, path)
	}
	if err := s.setAside(path); err != nil {
		return removeWorktree(main, path)
	}
	_ = exec.Command("git", "--git-dir", dirs[1], "worktree", "prune").Run()
	return nil
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// removingDir holds folders already removed as far as anyone can tell,
// until their files are deleted.
func (s *Server) removingDir() string { return filepath.Join(s.StateDir, "removing") }

// setAside moves a folder out of the way at once and deletes it in the
// background: a checkout with its packages can hold 300,000 files.
func (s *Server) setAside(path string) error {
	if err := os.MkdirAll(s.removingDir(), 0o700); err != nil {
		return err
	}
	slot, err := os.MkdirTemp(s.removingDir(), "")
	if err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(slot, filepath.Base(path))); err != nil {
		_ = os.Remove(slot)
		return err
	}
	go s.ClearRemoved()
	return nil
}

// ClearRemoved deletes what was set aside, also by a daemon that stopped
// before it was done.
func (s *Server) ClearRemoved() {
	s.clearing.Lock()
	defer s.clearing.Unlock()
	entries, _ := os.ReadDir(s.removingDir())
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(s.removingDir(), e.Name())); err != nil {
			log.Printf("deleting a completed task's files: %v", err)
		}
	}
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
	if !decodeOptional(w, r, &req) {
		return
	}
	wk, unsaved, terr, err := s.complete(r.PathValue("id"), req.Discard, req.Trash)
	if errors.Is(err, ErrUnsaved) {
		writeJSON(w, http.StatusConflict, api.CompleteRefused{Unsaved: unsaved})
		return
	}
	if err == nil && terr != nil {
		err = fmt.Errorf("completed, but not every file went to the Trash: %w", terr)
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
