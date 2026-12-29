package daemon_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// A project picks a joined machine: a subtask being built moves there once
// its agent stops, keeping its brief, stage and place in the project; a new
// one starts there. What their agents report there shows here, where it
// starts the next subtask, and unblocking one here reaches it there. The
// project's own task can't move, and picking this machine brings them back.
func TestProjectOnAnotherMachine(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	mainDir, nodeDir := t.TempDir(), t.TempDir()
	stubs(t, mainDir)
	repo := gitRepo(t, t.TempDir(), "tb")
	if err := setup.Save(mainDir, setup.Config{Workdir: filepath.Dir(repo), Repos: []setup.Repo{{Name: "tb", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	if err := setup.Save(nodeDir, setup.Config{Workdir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	main, node := nodeDaemon(t, mainDir, "", nil), nodeDaemon(t, nodeDir, "", nil)
	withTmux(t, main, "main")
	withTmux(t, node, "node")
	join(t, main, node)
	c, there := clientOf(main), clientOf(node)

	project, err := c.Create(api.CreateWork{Summary: "Device lab", Queue: true, Workshop: true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(req api.AddSubtask) {
		t.Helper()
		if _, err := c.AddSubtask(project.ID, req); err != nil {
			t.Fatal(err)
		}
	}
	add(api.AddSubtask{Key: "s1", Title: "Members table", Brief: "Add the table."})
	add(api.AddSubtask{Key: "s2", Title: "Sign-in endpoint", Brief: "Add the endpoint.", DependsOn: []string{"s1"}})
	first := subtask(main, project.ID, "s1").WorkID
	w, err := c.AddRepo(first, "tb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetStage(first, api.TaskBuilding); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetProjectMachine(project.ID, "mini"); err != nil {
		t.Fatal(err)
	}
	if st := subtask(main, project.ID, "s1"); st.WorkID != first || st.MoveTo != "mini" {
		t.Fatalf("s1 moved while its agent worked: %+v", st)
	}
	os.WriteFile(filepath.Join(w.Repos[0].Worktree, "a.txt"), []byte("a\n"), 0o644)
	gitIn(t, w.Repos[0].Worktree, "add", ".")
	gitIn(t, w.Repos[0].Worktree, "commit", "-q", "-m", "a")
	if _, err := main.Store.SetStatus(first, api.StatusIdle, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetProjectMachine(project.ID, "mini"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "s1 to move", func() bool { return strings.HasPrefix(subtask(main, project.ID, "s1").WorkID, "mini:") })
	s1 := subtask(main, project.ID, "s1").WorkID
	local := strings.TrimPrefix(s1, "mini:")
	if got, err := node.Store.Get(local); err != nil || !strings.Contains(got.Handoff, "Add the table.") || node.TaskStages().Stages[local].Stage != api.TaskBuilding {
		t.Fatalf("s1 there: %+v %v", got, err)
	}
	if _, err := c.MoveWork(project.ID, "mini", false); err == nil || !strings.Contains(err.Error(), "its room") {
		t.Fatalf("the project's own task moved: %v", err)
	}

	// Its agent stops for the user there; unblocking it here reaches it.
	if _, err := there.SetNeeds(local, api.SetNeeds{Kind: api.NeedsBlocked, Reason: "a login"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Needs you to show here", func() bool { return main.TaskStages().Stages[s1].Reason == "a login" })
	if _, err := c.SetNeeds(s1, api.SetNeeds{}); err != nil {
		t.Fatal(err)
	}
	if st := node.TaskStages().Stages[local]; st.Needs != "" {
		t.Fatalf("still blocked there: %+v", st)
	}

	// Ready to try there: s2 starts, on that machine.
	if _, err := there.SetStage(local, api.TaskTesting); err != nil {
		t.Fatal(err)
	}
	eventually(t, "s2 to start there", func() bool {
		st := subtask(main, project.ID, "s2")
		if !strings.HasPrefix(st.WorkID, "mini:") {
			return false
		}
		w, err := node.Store.Get(strings.TrimPrefix(st.WorkID, "mini:"))
		return err == nil && w.Status != api.StatusQueued && strings.Contains(w.Handoff, "Add the endpoint.")
	})

	// Back here: s2, still being built, comes back; s1, ready, stays.
	s2 := strings.TrimPrefix(subtask(main, project.ID, "s2").WorkID, "mini:")
	eventually(t, "s2 to settle", func() bool { return subtask(main, project.ID, "s2").Stage == api.TaskPlanning })
	if _, err := c.SetProjectMachine(project.ID, daemon.MachineName()); err != nil {
		t.Fatal(err)
	}
	if _, err := there.SetStage(s2, api.TaskBuilding); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.SetStatus(s2, api.StatusIdle, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := there.SetPinned(s2, true); err != nil { // makes it list its works
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			w, _ := node.Store.Get(s2)
			t.Logf("s2 = %+v; there %s %q", subtask(main, project.ID, "s2"), w.Status, w.StatusDetail)
			for _, d := range []*daemon.Server{main, node} {
				open, _ := d.Store.List()
				gone, _ := d.Store.Completed()
				for _, w := range append(open, gone...) {
					t.Logf("  %s %s %s %q", w.ID, w.Summary, w.Status, w.StatusDetail)
				}
			}
		}
	}()
	eventually(t, "s2 to come back and start", func() bool {
		st := subtask(main, project.ID, "s2")
		if strings.HasPrefix(st.WorkID, "mini:") {
			return false
		}
		w, err := main.Store.Get(st.WorkID)
		return err == nil && w.Status != api.StatusQueued && st.Stage == api.TaskBuilding
	})
	if st := subtask(main, project.ID, "s1"); st.WorkID != s1 || st.Stage != api.TaskTesting {
		t.Fatalf("s1 = %+v", st)
	}
}
