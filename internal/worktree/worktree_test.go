package worktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v: %s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// A repo with an origin: the worktree starts from origin's default branch,
// which is ahead of the main checkout, and the main checkout is untouched.
func TestCreateFromOrigin(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin")
	run(t, tmp, "git", "init", "-q", "-b", "main", origin)
	os.WriteFile(filepath.Join(origin, "a.txt"), []byte("one\n"), 0o644)
	run(t, origin, "git", "add", ".")
	run(t, origin, "git", "commit", "-q", "-m", "one")
	checkout := filepath.Join(tmp, "repo")
	run(t, tmp, "git", "clone", "-q", origin, checkout)
	os.WriteFile(filepath.Join(origin, "a.txt"), []byte("two\n"), 0o644)
	run(t, origin, "git", "commit", "-q", "-am", "two")

	r, err := Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(tmp, "wt", "K-1")
	branch, err := r.Create("K-1", wt)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "K-1" {
		t.Fatalf("branch = %q", branch)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(b) != "two\n" {
		t.Fatalf("worktree a.txt = %q, want origin's latest", b)
	}
	if b, _ := os.ReadFile(filepath.Join(checkout, "a.txt")); string(b) != "one\n" {
		t.Fatalf("main checkout changed: a.txt = %q", b)
	}
	if _, err := Open(wt); err == nil {
		t.Fatal("Open accepted a worktree as a main checkout")
	}
}

// An unlocked git-crypt repo gives worktrees decrypted files; a locked clone
// is refused before anything is made.
func TestGitCrypt(t *testing.T) {
	if _, err := exec.LookPath("git-crypt"); err != nil {
		t.Skip("git-crypt not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	run(t, tmp, "git", "init", "-q", "-b", "main", repo)
	run(t, repo, "git-crypt", "init")
	os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("secret filter=git-crypt diff=git-crypt\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "secret"), []byte("plain secret\n"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "secret")

	r, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(tmp, "wt", "S-1")
	if _, err := r.Create("S-1", wt); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "secret")); string(b) != "plain secret\n" {
		t.Fatalf("worktree secret = %q, want it decrypted", b)
	}

	locked := filepath.Join(tmp, "locked")
	run(t, tmp, "git", "clone", "-q", repo, locked)
	lr, err := Open(locked)
	if err != nil {
		t.Fatal(err)
	}
	_, err = lr.Create("S-2", filepath.Join(tmp, "wt", "S-2"))
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("locked repo: err = %v, want ErrLocked", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "wt", "S-2")); err == nil {
		t.Fatal("a worktree was made for a locked repo")
	}
}

func TestPrepareGitHubEmptyRepo(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	dir := t.TempDir()
	run(t, dir, "git", "init", "-q", "-b", "main", "quiz")
	repo, err := Open(filepath.Join(dir, "quiz"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PrepareGitHub("1"); err == nil {
		t.Fatal("missing PR must not fall back to main")
	}
	create, err := repo.PrepareGitHub("")
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "work")
	if _, err := create("work", wt); err != nil {
		t.Fatal(err)
	}
	if got := run(t, wt, "git", "symbolic-ref", "--short", "HEAD"); got != "work" {
		t.Fatalf("work branch %s", got)
	}
	if got := run(t, repo.Root, "git", "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Fatalf("base branch %s", got)
	}
}
