package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// An agent that sits blank with no hook is restarted once, with a notice;
// when it stalls again its work ends with an error naming the binary and
// the quarantine fix. (The test's claude never fires a hook.)
func TestStalledStartRestartsOnceThenFails(t *testing.T) {
	c, _, srv := startServer(t)
	srv.StartStalled = func(string) bool { return true }
	w, err := c.Create(api.CreateWork{Summary: "Rename the billing flags", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	claudeArgs(t, c)
	args := filepath.Join(stateDir[c.Base], "claude-args")
	_ = os.Remove(args)

	srv.WatchStartsAfter(time.Second) // not yet due
	if _, err := os.Stat(args); err == nil {
		t.Fatal("restarted before the stall timeout")
	}
	srv.WatchStartsAfter(time.Minute)
	claudeArgs(t, c) // started again
	got, _ := c.Get(w.ID)
	if got.Status != api.StatusStarting || !strings.Contains(got.StatusDetail, "trying once more") {
		t.Fatalf("after the first stall: %s %q, want starting with a notice", got.Status, got.StatusDetail)
	}

	srv.WatchStartsAfter(time.Minute)
	got, _ = c.Get(w.ID)
	if got.Status != api.StatusEnded || !strings.Contains(got.Error, "Claude didn't start") ||
		!strings.Contains(got.Error, "xattr -d com.apple.quarantine") {
		t.Fatalf("after the second stall: %s %q, want ended with the quarantine fix", got.Status, got.Error)
	}
}

// An agent that dies before any hook ends its work, though the session
// lives on with the rail in it.
func TestAgentDeathBeforeHookEndsWork(t *testing.T) {
	c, _, srv := startServer(t)
	srv.RailCommand = "sh"
	w, err := c.Create(api.CreateWork{Summary: "Rename the billing flags", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	claudeArgs(t, c)
	agent, err := srv.Tmux.Run("show-options", "-v", "-t", "="+w.Session+":", "@lasagna_agent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Tmux.Run("kill-pane", "-t", strings.TrimSpace(agent)); err != nil {
		t.Fatal(err)
	}
	srv.Reap()
	if got, _ := c.Get(w.ID); got.Status != api.StatusEnded {
		t.Fatalf("status = %q, want ended", got.Status)
	}
}
