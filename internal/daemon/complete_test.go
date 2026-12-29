package daemon_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Completing removes the worktree, the local branch and the folder, and
// keeps a record with the tickets, PRs and docs. Unsaved work (uncommitted
// changes, commits on no remote) is refused and nothing is removed, unless
// discarded. A pushed branch goes locally and stays on the remote.
func TestCompleteWork(t *testing.T) {
	c, _, srv := startServer(t)
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "tb")
	origin := repo + "-origin"
	if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(repo), Repos: []setup.Repo{{Name: "tb", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	newWork := func(summary string) api.Work {
		w, err := c.Create(api.CreateWork{Summary: summary, Command: "sh"})
		if err != nil {
			t.Fatal(err)
		}
		if w, err = c.AddRepo(w.ID, "tb"); err != nil {
			t.Fatal(err)
		}
		return w
	}
	branchExists := func(name string) bool { return gitIn(t, repo, "branch", "--list", name) != "" }

	// Clean: completed, with its record.
	w := newWork("B2B-1 Speed up login")
	if _, err := c.AddLink(w.ID, api.AddLink{URL: "https://claude.ai/artifact/abc", Title: "Plan", Source: api.SourceUser}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.SetPRs(w.ID, "tb", []api.PR{{Number: 7, State: "MERGED", URL: "https://github.com/o/tb/pull/7"}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetStage(w.ID, api.TaskVerified, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.SetNeeds(w.ID, api.SetNeeds{Kind: api.NeedsBlocked, Reason: "can't push"}, 1); err != nil {
		t.Fatal(err)
	}
	wt, branch := w.Repos[0].Worktree, w.Repos[0].Branch
	done, err := c.Complete(w.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != api.StatusCompleted || done.Completed == 0 || done.Folder != "" || done.Repos[0].Worktree != "" {
		t.Fatalf("record = %+v", done)
	}
	if st := srv.TaskStages().Stages[w.ID]; st.Stage != api.TaskDone || st.Needs != "" {
		t.Fatalf("a completed workshop task is at %+v", st)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
	if _, err := os.Stat(w.Folder); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
	if branchExists(branch) {
		t.Fatalf("branch %s kept", branch)
	}
	history, err := c.History()
	if err != nil || len(history) != 1 || len(history[0].Tickets) != 1 || history[0].Repos[0].PRs[0].Number != 7 || len(history[0].Links) != 1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if works, _ := c.List(); len(works) != 0 {
		t.Fatalf("completed work still listed: %+v", works)
	}

	// Uncommitted changes: refused, nothing removed.
	w = newWork("Tidy the logs")
	wt = w.Repos[0].Worktree
	os.WriteFile(filepath.Join(wt, "notes.txt"), []byte("wip\n"), 0o644)
	_, err = c.Complete(w.ID, false)
	var unsaved *client.UnsavedError
	if !errors.As(err, &unsaved) || unsaved.Unsaved[0].Repo != "tb" || unsaved.Unsaved[0].Reason != "uncommitted changes" {
		t.Fatalf("dirty complete: err = %v", err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("a refused complete removed the worktree: %v", err)
	}

	// A commit on no remote: refused, then discarded on purpose.
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "wip")
	if _, err := c.Complete(w.ID, false); !errors.As(err, &unsaved) || !strings.Contains(unsaved.Unsaved[0].Reason, "not pushed") {
		t.Fatalf("unpushed complete: err = %v", err)
	}
	branch = w.Repos[0].Branch
	if _, err := c.Complete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) || branchExists(branch) {
		t.Fatalf("discard kept the worktree or branch %s: %v", branch, err)
	}

	// Pushed: completes; the branch goes locally and stays on the remote.
	w = newWork("Rekey git-crypt")
	wt, branch = w.Repos[0].Worktree, w.Repos[0].Branch
	os.WriteFile(filepath.Join(wt, "keys.txt"), []byte("new\n"), 0o644)
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "rekey")
	gitIn(t, wt, "push", "-q", "origin", branch)
	if _, err := c.Complete(w.ID, false); err != nil {
		t.Fatalf("pushed complete: %v", err)
	}
	if branchExists(branch) {
		t.Fatalf("pushed branch %s kept locally", branch)
	}
	if gitIn(t, origin, "branch", "--list", branch) == "" {
		t.Fatalf("branch %s gone from the remote", branch)
	}
	if history, _ = c.History(); len(history) != 3 {
		t.Fatalf("history has %d works, want 3", len(history))
	}
}

// A work spun off from another waits queued, with no session, through the
// reaper; starting it gives its agent the parent and the handoff in its
// first prompt. One made with start runs at once.
func TestSpunOffWork(t *testing.T) {
	c, _, srv := startServer(t)
	dir := stateDir[c.Base]
	parent, err := c.Create(api.CreateWork{Summary: "Lock down Parameter Store", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := c.Create(api.CreateWork{Summary: "Audit the other roles", ParentID: parent.ID,
		Handoff: "Start with infra/iam.tf; PLAT-5882 has the list.", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if child.Status != api.StatusQueued || child.ParentID != parent.ID {
		t.Fatalf("child = %+v", child)
	}
	if _, err := srv.Tmux.Run("has-session", "-t", "="+child.Session); err == nil {
		t.Fatal("a queued work has a session")
	}
	srv.Reap()
	if got, _ := c.Get(child.ID); got.Status != api.StatusQueued {
		t.Fatalf("after the reaper: status %q", got.Status)
	}

	if _, err := c.Start(child.ID); err != nil {
		t.Fatal(err)
	}
	var prompt string
	for i := 0; i < 100 && !strings.Contains(prompt, "Spun off"); i++ {
		b, _ := os.ReadFile(filepath.Join(dir, "claude-args"))
		prompt = string(b)
		time.Sleep(20 * time.Millisecond)
	}
	want := `Spun off from work ` + parent.ID + ` ("Lock down Parameter Store"). Handoff:` + "\nStart with infra/iam.tf; PLAT-5882 has the list."
	if !strings.Contains(prompt, "Audit the other roles\n\n"+want) {
		t.Fatalf("first prompt:\n%s", prompt)
	}
	if got, _ := c.Get(child.ID); got.Status == api.StatusQueued {
		t.Fatal("still queued after start")
	}

	now, err := c.Create(api.CreateWork{Summary: "Fix the alarms", ParentID: parent.ID, Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Tmux.Run("has-session", "-t", "="+now.Session); err != nil {
		t.Fatalf("a work made with start has no session: %v", err)
	}
}
