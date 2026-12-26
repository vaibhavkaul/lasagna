package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Hold delays a custom legacy command until Start is called, then runs the
// caller's command instead of replacing it with the default Claude launch.
func TestHeldLegacyCommandStartsOnRequest(t *testing.T) {
	c, _ := start(t)
	marker := filepath.Join(t.TempDir(), "legacy-command-started")
	command := "sh -c 'printf preserved > " + marker + "; sleep 300'"
	w, err := c.Create(api.CreateWork{
		Summary: "Run the old command override",
		Command: command,
		Hold:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("held command ran before Start: stat error %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir[c.Base], "claude-args")); !os.IsNotExist(err) {
		t.Fatalf("held custom command launched Claude: stat error %v", err)
	}

	if _, err := c.Start(w.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(marker); err == nil {
			if string(b) != "preserved" {
				t.Fatalf("custom command marker = %q", b)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, err := os.ReadFile(filepath.Join(stateDir[c.Base], "claude-args")); err == nil && strings.TrimSpace(string(b)) != "" {
		t.Fatalf("Claude started in place of custom command: %q", b)
	}
	t.Fatal("held custom command did not run after Start")
}
