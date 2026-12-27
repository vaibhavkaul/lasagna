package daemon_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func TestDeveloperAreaAndSavedFilesAcrossCompletion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c, _, s := startServer(t)
	code := filepath.Join(home, "Code Root")
	if err := os.Mkdir(code, 0700); err != nil {
		t.Fatal(err)
	}
	repo := gitRepo(t, code, "source")
	base := gitIn(t, repo, "rev-parse", "HEAD")
	gitIn(t, repo, "remote", "set-head", "origin", "main")
	gitIn(t, repo, "checkout", "-qb", "local-only")
	gitIn(t, repo, "commit", "--allow-empty", "-qm", "local only")
	otherRepo := gitRepo(t, code, "other")
	if err := setup.Save(s.StateDir, setup.Config{
		Workdir: code,
		Repos:   []setup.Repo{{Name: "source", Path: repo}, {Name: "other", Path: otherRepo}},
	}); err != nil {
		t.Fatal(err)
	}
	areas, err := s.NewArea(api.NewArea{Name: "Release", Color: api.AreaColors[0]})
	if err != nil {
		t.Fatal(err)
	}
	area := areas.Areas[0].ID
	w, err := c.Create(api.CreateWork{Summary: "Keep results", Command: "sh", Queue: true, Area: area})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Areas().Places[w.ID].Area; got != area {
		t.Fatalf("new work area = %q, want %q", got, area)
	}
	w, err = c.AddRepo(w.ID, "source")
	if err != nil {
		t.Fatal(err)
	}
	canonicalRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Repos) != 1 || w.Repos[0].Path != canonicalRepo {
		t.Fatalf("selected repos = %+v", w.Repos)
	}
	worktree := w.Repos[0].Worktree
	if got := gitIn(t, worktree, "rev-parse", "HEAD"); got != base {
		t.Fatalf("worktree HEAD = %s, want origin/main %s", got, base)
	}
	w, err = c.OutputFolder(w.ID, "")
	if err != nil || w.Output != filepath.Join(code, "keep-results") {
		t.Fatalf("output folder = %q, err = %v", w.Output, err)
	}
	output := w.Output
	permanent := filepath.Join(output, "report.md")
	if err := os.WriteFile(permanent, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "draft.md"), []byte("discard"), 0600); err != nil {
		t.Fatal(err)
	}
	image := pngBytes(t)
	attachment, err := c.AttachImage(w.ID, "my screenshot.png", image)
	if err != nil {
		t.Fatal(err)
	}
	if got := attachment.Path; got != filepath.Join("attachments", "1-my-screenshot.png") {
		t.Fatalf("attachment path = %q", got)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		fmt.Sprintf("%s/works/%s/attachments/%d", c.Base, w.ID, attachment.N), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(data, image) {
		t.Fatalf("attachment preview status = %d, type = %q, read err = %v", res.StatusCode, res.Header.Get("Content-Type"), err)
	}
	override := filepath.Join(home, "Override Path")
	if _, err := s.SetUse(api.SetUse{Mode: api.UseEveryday, Folder: &override}); err != nil {
		t.Fatal(err)
	}
	if got, err := c.SetSummary(w.ID, "Renamed work"); err != nil || got.Output != output {
		t.Fatalf("renamed work output = %q, err = %v", got.Output, err)
	}
	var unsaved *client.UnsavedError
	if _, err := c.Complete(w.ID, false); !errors.As(err, &unsaved) {
		t.Fatalf("complete with dirty worktree: %v", err)
	}
	if err := os.Remove(filepath.Join(worktree, "draft.md")); err != nil {
		t.Fatal(err)
	}
	// A trash directory that cannot be created must leave the requested file in place.
	if err := os.WriteFile(filepath.Join(home, ".Trash"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CompleteTrashing(w.ID, []string{"report.md"}); err == nil {
		t.Fatal("expected the failed trash move to be reported")
	}
	archived, err := c.Get(w.ID)
	if err != nil || archived.Status != api.StatusCompleted || archived.Output != output {
		t.Fatalf("archived work = %+v, err = %v", archived, err)
	}
	for path, want := range map[string][]byte{
		permanent: []byte("saved"),
		filepath.Join(output, filepath.Base(attachment.Path)): image,
	} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("saved contents of %s differ, err = %v", path, err)
		}
	}
	if _, err := os.Stat(worktree); !os.IsNotExist(err) {
		t.Fatalf("completed worktree remains: %v", err)
	}
	if _, err := os.Stat(override); !os.IsNotExist(err) {
		t.Fatalf("unexpected override output: %v", err)
	}
}

func TestDeveloperCompletionKeepsCheckoutWhenOutputRootIsMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c, _, s := startServer(t)
	code := filepath.Join(home, "code")
	if err := os.Mkdir(code, 0700); err != nil {
		t.Fatal(err)
	}
	repo := gitRepo(t, home, "source")
	if err := setup.Save(s.StateDir, setup.Config{
		Workdir: code,
		Repos:   []setup.Repo{{Name: "source", Path: repo}},
	}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "Missing root", Command: "sh", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	w, err = c.AddRepo(w.ID, "source")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.Folder, "report.md")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(code); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(w.ID, false); err == nil {
		t.Fatal("expected completion to report the missing root")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	open, err := c.Get(w.ID)
	if err != nil || open.Status == api.StatusCompleted || len(open.Repos) != 1 {
		t.Fatalf("work after failed completion: %+v, %v", open, err)
	}
	if got := gitIn(t, open.Repos[0].Worktree, "branch", "--show-current"); got != w.Repos[0].Branch {
		t.Fatalf("worktree branch = %q, want %q", got, w.Repos[0].Branch)
	}
	if err := os.Mkdir(code, 0700); err != nil {
		t.Fatal(err)
	}
	done, err := c.Complete(w.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(done.Output, "report.md")); err != nil || string(data) != "keep" {
		t.Fatalf("saved report = %q, err = %v", data, err)
	}
}

func TestDeveloperCompletionKeepsProjectDotfilesAndProtectsPrivateFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	c, _, s := startServer(t)
	if err := os.WriteFile(filepath.Join(s.StateDir, "bin", "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "Local config", Agent: "codex", Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(w.Folder, ".codex")
	if err := os.Mkdir(agentDir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(w.Folder, ".editorconfig"): "root = true\n",
		filepath.Join(w.Folder, ".env"):          "TEST_SECRET=fixture\n",
		filepath.Join(agentDir, "hooks.json"):    "{}",
		filepath.Join(agentDir, "custom.json"):   "{}",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := s.OutputFiles(w.ID)
	if err != nil || len(files) != 1 || files[0].Name != ".editorconfig" {
		t.Fatalf("files listed for completion = %+v, err = %v", files, err)
	}
	for _, rel := range []string{filepath.Join(".codex", "custom.json"), ".env"} {
		if _, err := c.Complete(w.ID, true); err == nil || !strings.Contains(err.Error(), rel) {
			t.Fatalf("completion with %s in scratch: %v", rel, err)
		}
		if err := os.Rename(filepath.Join(w.Folder, rel), filepath.Join(home, filepath.Base(rel))); err != nil {
			t.Fatal(err)
		}
	}
	done, err := c.Complete(w.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(done.Output)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".editorconfig" {
		t.Fatalf("saved paths = %+v, err = %v", entries, err)
	}
	if data, err := os.ReadFile(filepath.Join(done.Output, ".editorconfig")); err != nil || string(data) != "root = true\n" {
		t.Fatalf("saved project dotfile = %q, err = %v", data, err)
	}
	if _, err := os.Stat(w.Folder); !os.IsNotExist(err) {
		t.Fatalf("scratch after completion: %v", err)
	}
}
