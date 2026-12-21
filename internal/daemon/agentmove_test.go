package daemon_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// twoMachines is a main and a joined machine called mini, each with a
// clone of the tb repo.
func twoMachines(t *testing.T) (main, node *daemon.Server) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	mainDir, nodeDir := t.TempDir(), t.TempDir()
	stubs(t, mainDir)
	repo := gitRepo(t, t.TempDir(), "tb")
	nodeRepo := filepath.Join(t.TempDir(), "tb")
	gitIn(t, filepath.Dir(repo), "clone", "-q", repo+"-origin", nodeRepo)
	for dir, r := range map[string]string{mainDir: repo, nodeDir: nodeRepo} {
		if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(r), Repos: []setup.Repo{{Name: "tb", Path: r}}}); err != nil {
			t.Fatal(err)
		}
	}
	main = nodeDaemon(t, mainDir, "", nil)
	node = nodeDaemon(t, nodeDir, "", nil)
	join(t, main, node)
	return main, node
}

// An agent asks to move its work to the joined machine: the user is asked
// on the main, approves, and the agent is told to wrap up. The work stays
// until the agent's turn ends, then moves, and a fresh agent starts there.
func TestAgentMovesItsWorkAfterItsTurn(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	defer daemon.UseAgentMovePoll(20 * time.Millisecond)()
	main, node := twoMachines(t)
	withTmux(t, main, "main")
	withTmux(t, node, "node")
	c := clientOf(main)
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 Speed up login", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = c.AddRepo(w.ID, "tb"); err != nil {
		t.Fatal(err)
	}
	tree := w.Repos[0].Worktree
	os.WriteFile(filepath.Join(tree, "login.txt"), []byte("faster\n"), 0o644)
	gitIn(t, tree, "add", ".")
	gitIn(t, tree, "commit", "-q", "-m", "faster login")
	// Its agent is in the middle of a turn.
	if err := c.Hook(api.Hook{Work: w.ID, Event: "PreToolUse"}); err != nil {
		t.Fatal(err)
	}

	type answer struct {
		out api.AgentMoved
		err error
	}
	done := make(chan answer, 1)
	go func() {
		out, err := c.AgentMove(w.ID, api.AgentMove{Machine: "Mini", Reason: "keep it going while the Mac sleeps"})
		done <- answer{out, err}
	}()
	got := waitApproval(t, c, w.ID)
	a := got.Approvals[0]
	if a.Kind != api.ApprovalMove || a.Machine != "mini" || a.Summary != "Move this work to mini: keep it going while the Mac sleeps" ||
		got.Status != api.StatusNeedsInput {
		t.Fatalf("waiting: %+v", got)
	}
	if err := c.Decide(a.ID, true); err != nil {
		t.Fatal(err)
	}
	ans := <-done
	if ans.err != nil || !strings.HasPrefix(ans.out.Say, "Approved: the move to mini starts when you finish this turn") {
		t.Fatalf("the agent was told %q, %v", ans.out.Say, ans.err)
	}

	// Still here while its turn goes on.
	time.Sleep(100 * time.Millisecond)
	if here, err := c.Get(w.ID); err != nil || here.Status != api.StatusWorking || here.MovingTo != "mini" {
		t.Fatalf("before its turn ended: %+v %v", here, err)
	}
	if err := c.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the move", func() bool {
		left, _ := main.Store.Get(w.ID)
		return left.Status == api.StatusCompleted
	})
	left, _ := main.Store.Get(w.ID)
	local := strings.TrimPrefix(strings.TrimPrefix(left.StatusDetail, "moved to mini as "), "mini:")
	there, err := node.Store.Get(local)
	if err != nil || there.Summary != w.Summary || len(there.Repos) != 1 || there.Status == api.StatusQueued {
		t.Fatalf("on mini: %+v %v", there, err)
	}
	if b, err := os.ReadFile(filepath.Join(there.Repos[0].Worktree, "login.txt")); err != nil || string(b) != "faster\n" {
		t.Fatalf("the commit didn't move: %q %v", b, err)
	}
}

// A move whose check fails is refused with the reason, and nobody is
// asked: here from an agent on the joined machine, whose call the main
// answers.
func TestAgentMoveCheckFailsWithoutAsking(t *testing.T) {
	main, node := twoMachines(t)
	c := clientOf(main)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Node: "mini", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = c.AddRepo(w.ID, "tb"); err != nil {
		t.Fatal(err)
	}
	local := strings.TrimPrefix(w.ID, "mini:")
	there, _ := node.Store.Get(local)
	os.WriteFile(filepath.Join(there.Repos[0].Worktree, "notes.txt"), []byte("half done\n"), 0o644)

	nc := clientOf(node)
	if _, err := nc.AgentMove(local, api.AgentMove{Machine: "nowhere"}); err == nil ||
		!strings.Contains(err.Error(), `no machine called "nowhere"`) || !strings.Contains(err.Error(), "- "+daemon.MachineName()+" (the main machine") {
		t.Fatalf("an unknown machine: %v", err)
	}
	if _, err := nc.AgentMove(local, api.AgentMove{Machine: "main"}); err == nil || !strings.Contains(err.Error(), "uncommitted changes in tb") {
		t.Fatalf("a dirty work: %v", err)
	}
	if got, err := c.Get(w.ID); err != nil || len(got.Approvals) != 0 || got.MovingTo != "" {
		t.Fatalf("the user was asked: %+v %v", got, err)
	}
}
