package gitdiff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A branch's diff holds its commits and what isn't committed yet, new
// files git doesn't track, renames, deletions and binary files, each
// counted; and how many files aren't committed and commits aren't pushed.
func TestRepo(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "billing/invoice.go", "package billing\n\nfunc Total() int { return 1 }\n")
	write(t, dir, "README.md", "# billing-service\n")
	write(t, dir, "old.txt", "a\nb\n")
	write(t, dir, "gone.txt", "x\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "start")
	run(t, dir, "checkout", "-q", "-b", "BIL-77-release")
	write(t, dir, "billing/invoice.go", "package billing\n\nfunc Total() int { return 2 }\n\nfunc Tax() int { return 0 }\n")
	run(t, dir, "mv", "old.txt", "renamed.txt")
	run(t, dir, "rm", "-q", "gone.txt")
	run(t, dir, "commit", "-q", "-am", "tax")
	write(t, dir, "README.md", "# billing-service\n\nInvoices and tax.\n")
	write(t, dir, "billing/tax.go", "package billing\n\n// Rate is the tax rate.\nconst Rate = 0\n")
	write(t, dir, "logo.png", "\x89PNG\x00\x01")

	d := Repo("billing-service", dir, "BIL-77-release")
	if d.Error != "" || d.Base != "main" {
		t.Fatalf("base %q, error %q", d.Base, d.Error)
	}
	byPath := map[string]int{}
	for i, f := range d.Files {
		byPath[f.Path] = i
	}
	check := func(path, status string, added, removed int) {
		t.Helper()
		i, ok := byPath[path]
		if !ok {
			t.Fatalf("no %s in %+v", path, d.Files)
		}
		f := d.Files[i]
		if f.Status != status || f.Added != added || f.Removed != removed {
			t.Errorf("%s: %s +%d -%d, want %s +%d -%d", path, f.Status, f.Added, f.Removed, status, added, removed)
		}
	}
	check("billing/invoice.go", "modified", 3, 1)
	check("README.md", "modified", 2, 0)
	check("renamed.txt", "renamed", 0, 0)
	check("gone.txt", "deleted", 0, 1)
	check("billing/tax.go", "added", 4, 0)
	if f := d.Files[byPath["logo.png"]]; !f.Binary || f.Status != "added" {
		t.Errorf("logo.png: %+v", f)
	}
	if f := d.Files[byPath["renamed.txt"]]; f.From != "old.txt" {
		t.Errorf("rename from %q", f.From)
	}
	inv := d.Files[byPath["billing/invoice.go"]]
	if len(inv.Hunks) != 1 || inv.Hunks[0].NewStart != 1 || !strings.HasPrefix(inv.Hunks[0].Lines[0], " ") {
		t.Errorf("invoice.go hunks: %+v", inv.Hunks)
	}
	if d.Added != 9 || d.Removed != 2 {
		t.Errorf("repo +%d -%d, want +9 -2", d.Added, d.Removed)
	}
	if d.Uncommitted != 3 || d.Unpushed != 1 {
		t.Errorf("uncommitted %d, unpushed %d, want 3 and 1", d.Uncommitted, d.Unpushed)
	}
}

// A long diff keeps its first lines and says it was cut, but still counts
// every line.
func TestParseLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/big.txt b/big.txt\n--- a/big.txt\n+++ b/big.txt\n@@ -1,0 +1,50 @@\n")
	for range 50 {
		b.WriteString("+line\n")
	}
	room := 10
	files, _ := Parse(strings.NewReader(b.String()), &room)
	if len(files) != 1 || files[0].Added != 50 || !files[0].Truncated || len(files[0].Hunks[0].Lines) != 10 {
		t.Fatalf("files = %+v", files)
	}
	if room != 0 {
		t.Errorf("room left %d", room)
	}
}

// A repo with no main or master says so instead of failing.
func TestNoBase(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "trunk")
	write(t, dir, "a.txt", "a\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "a")
	if d := Repo("web", dir, "trunk"); d.Error == "" {
		t.Errorf("no error for a repo without main: %+v", d)
	}
}
