package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "commit", "-q", "--allow-empty", "-m", "first")
	return dir
}

// A checkout git doesn't know as main's worktree (the repo was moved or
// cloned again) is removed through the repo it belongs to; one whose link
// to its repo is broken is reported unsaved and left for the folder's
// removal, never an error that blocks completing the work.
func TestRemoveWorktreeNotMains(t *testing.T) {
	owner, other := newRepo(t), newRepo(t)
	wt := filepath.Join(t.TempDir(), "billing-service")
	gitRun(t, owner, "worktree", "add", "-q", "-b", "w-1", wt)
	if err := removeWorktree(other, wt); err != nil {
		t.Fatalf("through the repo it belongs to: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}

	broken := filepath.Join(t.TempDir(), "billing-service")
	gitRun(t, owner, "worktree", "add", "-q", "-b", "w-2", broken)
	if err := os.RemoveAll(filepath.Join(owner, ".git", "worktrees")); err != nil {
		t.Fatal(err)
	}
	if why := worktree.Unsaved(owner, broken, "w-2"); why == "" {
		t.Fatal("a checkout git can't read counted as clean")
	}
	if err := removeWorktree(owner, broken); err != nil {
		t.Fatalf("broken link: %v", err)
	}
}

// Dropping a worktree frees its branch at once and deletes the files after.
// A repo's own checkout and a locked worktree are never moved.
func TestDropWorktree(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	repo := newRepo(t)
	add := func(branch string) string {
		wt := filepath.Join(t.TempDir(), "billing-service")
		gitRun(t, repo, "worktree", "add", "-q", "-b", branch, wt)
		return wt
	}
	s.clearing.Lock() // hold the deleting off
	wt := add("w-1")
	if err := s.dropWorktree(repo, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	gitRun(t, repo, "branch", "-D", "w-1")
	if left, _ := os.ReadDir(s.removingDir()); len(left) != 1 {
		t.Fatalf("%d folders set aside, want 1", len(left))
	}
	s.clearing.Unlock()
	s.ClearRemoved()
	if left, _ := os.ReadDir(s.removingDir()); len(left) != 0 {
		t.Fatalf("%d folders never deleted", len(left))
	}

	locked := add("w-2")
	gitRun(t, repo, "worktree", "lock", locked)
	for _, dir := range []string{repo, locked} {
		if err := s.dropWorktree(repo, dir); err == nil {
			t.Fatalf("%s was dropped", dir)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			t.Fatalf("%s is gone: %v", dir, err)
		}
	}
}
