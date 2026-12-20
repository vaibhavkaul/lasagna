package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// In Everyday mode a new work runs in a plain folder of its own under
// ~/Documents/Lasagna, and removing it leaves what the user made there.
// A blank one is "New work", in new-work, then new-work-2.
func TestEverydayWorkRunsInAPlainFolder(t *testing.T) {
	c, _, srv := startServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := srv.SetUse(api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "Research team offsites", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "Documents", "Lasagna", "research-team-offsites")
	if w.Folder != want || !w.Plain {
		t.Fatalf("folder = %s plain = %v, want %s, plain", w.Folder, w.Plain, want)
	}
	md, err := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	if err != nil || !strings.Contains(string(md), "plain folder") || strings.Contains(string(md), "worktree") {
		t.Fatalf("CLAUDE.md: %v\n%s", err, md)
	}
	os.WriteFile(filepath.Join(w.Folder, "notes.md"), []byte("venues\n"), 0o644)
	if err := c.Delete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.Folder, "notes.md")); err != nil {
		t.Fatalf("the user's file went with the work: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.Folder, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("Lasagna's CLAUDE.md stayed: %v", err)
	}
	for _, name := range []string{"new-work", "new-work-2"} {
		b, err := c.Create(api.CreateWork{Command: "sh"})
		if err != nil {
			t.Fatal(err)
		}
		if b.Summary != "New work" || filepath.Base(b.Folder) != name {
			t.Fatalf("blank work = %q in %s, want New work in %s", b.Summary, b.Folder, name)
		}
	}
}
