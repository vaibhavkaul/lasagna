package update

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// CloseOldPanes closes the panes older versions put beside the agent,
// marked or known by their start command, and never the agent's pane.
func TestCloseOldPanesLeavesTheAgent(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-update-test-%d", os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() { _, _ = tm.Run("kill-server") })
	agent, err := tm.Run("new-session", "-d", "-s", "w-1", "-x", "120", "-y", "30", "-P", "-F", "#{pane_id}", "sleep 1000")
	if err != nil {
		t.Fatal(err)
	}
	agent = strings.TrimSpace(agent)
	// A pane whose program is gone keeps its start command for the match.
	_, _ = tm.Run("set-option", "-g", "remain-on-exit", "on")
	rail, _ := tm.Run("split-window", "-h", "-t", "=w-1:", "-P", "-F", "#{pane_id}", "sleep 1000")
	rail = strings.TrimSpace(rail)
	if _, err := tm.Run("set-option", "-p", "-t", rail, roleOption, "rail"); err != nil {
		t.Fatal(err)
	}
	_, _ = tm.Run("split-window", "-h", "-t", "=w-1:", "-P", "-F", "#{pane_id}", "'/x/lasagna' workpane")

	t.Setenv("LC_ALL", "C")
	n, err := CloseOldPanes(tm)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("closed %d panes, want the rail and the old work pane", n)
	}
	out, err := tm.Run("list-panes", "-a", "-F", "#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); got != agent {
		t.Fatalf("panes left = %q, want only the agent's %s", got, agent)
	}
}

func TestPending(t *testing.T) {
	works := []api.Work{{ID: "w-1", Approvals: []api.Approval{{Summary: "Create a ticket in B2B"}}}, {ID: "w-2"}}
	if got := Pending(works); len(got) != 1 || got[0] != "w-1: Create a ticket in B2B" {
		t.Fatalf("Pending = %q", got)
	}
}
