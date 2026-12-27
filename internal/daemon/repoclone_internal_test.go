package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func TestRepoForProtectsCloneDestination(t *testing.T) {
	state := t.TempDir()
	code := filepath.Join(t.TempDir(), "My Projects")
	if err := os.Mkdir(code, 0o755); err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(t.TempDir(), "origin")
	if out, err := exec.Command("git", "init", "--bare", origin).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := &Server{StateDir: state}
	if err := setup.Save(state, setup.Config{Workdir: code}); err != nil {
		t.Fatal(err)
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("existing"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(code, "file"))
	if err := os.Mkdir(filepath.Join(code, "directory"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(code, "directory", "existing"))
	for name, target := range map[string]string{"linked": origin, "dangling": filepath.Join(code, "nowhere")} {
		if err := os.Symlink(target, filepath.Join(code, name)); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "clone", "--quiet", origin, filepath.Join(code, "wrong-origin")).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v: %s", err, out)
	}
	if out, err := exec.Command("git", "-C", filepath.Join(code, "wrong-origin"), "remote", "set-url", "origin", origin+"-different").CombinedOutput(); err != nil {
		t.Fatalf("git remote set-url: %v: %s", err, out)
	}
	for _, name := range []string{"file", "directory", "linked", "dangling", "wrong-origin"} {
		if _, _, err := s.repoFor(name, origin); err == nil || !strings.Contains(err.Error(), "in the way") {
			t.Fatalf("repoFor(%q): %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(code, name)); err != nil {
			t.Fatalf("collision %s was removed: %v", name, err)
		}
	}
	repo, cloned, err := s.repoFor("fresh", origin)
	if err != nil || !cloned || repo.Path != filepath.Join(code, "fresh") {
		t.Fatalf("repoFor fresh = %+v, cloned=%t, err=%v", repo, cloned, err)
	}
	if cfg, err := setup.Load(state); err != nil || len(cfg.Repos) != 1 || cfg.Repos[0].Name != repo.Name || cfg.Repos[0].Path != repo.Path {
		t.Fatalf("config = %+v, err=%v", cfg.Repos, err)
	}
}
