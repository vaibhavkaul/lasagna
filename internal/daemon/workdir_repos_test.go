package daemon_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/mcpserver"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

type repoTestTransport struct{ http.Handler }

func (tr repoTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res := httptest.NewRecorder()
	tr.ServeHTTP(res, req)
	return res.Result(), nil
}

func TestTerminalAgentDiscoversAndAddsWorkdirRepo(t *testing.T) {
	state := t.TempDir()
	db, err := store.Open(filepath.Join(state, "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	server := &daemon.Server{Store: db, StateDir: state}
	c := &client.Client{Base: "http://lasagna", HTTP: &http.Client{Transport: repoTestTransport{server.LocalHandler()}}}
	stubs(t, state)
	bin := filepath.Join(state, "bin")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := gitRepo(t, t.TempDir(), "source")
	repo := filepath.Join(code, "source")
	if err := os.Rename(source, repo); err != nil {
		t.Fatal(err)
	}
	outside := gitRepo(t, t.TempDir(), "outside")
	if err := os.Symlink(outside, filepath.Join(code, "escaped")); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{".hidden", "foreign-git", "nested"} {
		if err := os.Mkdir(filepath.Join(code, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, ".git"), filepath.Join(code, "foreign-git", ".git")); err != nil {
		t.Fatal(err)
	}
	hidden := gitRepo(t, t.TempDir(), "hidden")
	if err := os.Rename(filepath.Join(hidden, ".git"), filepath.Join(code, ".hidden", ".git")); err != nil {
		t.Fatal(err)
	}
	_ = gitRepo(t, filepath.Join(code, "nested"), "deep")
	if err := setup.Save(state, setup.Config{Workdir: code}); err != nil {
		t.Fatal(err)
	}

	plain := false
	w, err := c.Create(api.CreateWork{Summary: "Read the source", Agent: "codex", Queue: true, Plain: &plain})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	srv, cli := mcp.NewInMemoryTransports()
	ms := mcpserver.New(func(ctx context.Context) mcpserver.Backend { return c.WithContext(ctx) }, w.ID)
	if _, err := ms.Connect(ctx, srv, nil); err != nil {
		t.Fatal(err)
	}
	mc := mcp.NewClient(&mcp.Implementation{Name: "workdir-test", Version: "0"}, nil)
	cs, err := mc.Connect(ctx, cli, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	call := func(tool string, args map[string]string) string {
		t.Helper()
		out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if out.IsError || len(out.Content) != 1 {
			t.Fatalf("%s = %+v", tool, out)
		}
		return out.Content[0].(*mcp.TextContent).Text
	}
	var got mcpserver.View
	if err := json.Unmarshal([]byte(call("work_get", nil)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.WorkdirRepos) != 1 || got.WorkdirRepos[0].Name != "source" || got.WorkdirRepos[0].Path != repo || len(got.Repos) != 0 {
		t.Fatalf("work_get = %+v", got)
	}
	if !strings.Contains(got.Note, "repo_add") || !strings.Contains(got.Note, "read-only") || strings.Contains(got.Note, "first edit") {
		t.Fatalf("work_get instructions: %s", got.Note)
	}
	if config, err := setup.Load(state); err != nil || len(config.Repos) != 0 {
		t.Fatalf("read-only discovery registered a repo: %+v, %v", config.Repos, err)
	}

	for _, bad := range []string{"../outside", ".hidden", "escaped", "foreign-git", "nested/deep", outside} {
		if _, err := c.AddRepo(w.ID, bad); err == nil {
			t.Fatalf("unexpected worktree for %q", bad)
		}
	}
	var worktrees []api.WorkRepo
	if err := json.Unmarshal([]byte(call("repo_add", map[string]string{"repo": "source"})), &worktrees); err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 1 || worktrees[0].Path != repo || worktrees[0].Worktree != filepath.Join(w.Folder, "source") {
		t.Fatalf("repo_add = %+v", worktrees)
	}
	if err := os.WriteFile(filepath.Join(worktrees[0].Worktree, "README"), []byte("worktree edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "README")); err != nil || string(data) != "hi\n" {
		t.Fatalf("main checkout contents = %q, %v", data, err)
	}
	if out, err := exec.Command("git", "-C", repo, "status", "--porcelain").CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("main checkout state = %q, %v", out, err)
	}
	if config, err := setup.Load(state); err != nil || len(config.Repos) != 1 || config.Repos[0].Path != repo {
		t.Fatalf("repo_add did not register the selected repo: %+v, %v", config.Repos, err)
	}

	plain = true
	blank, err := c.Create(api.CreateWork{Summary: "Write a note", Agent: "codex", Queue: true, Plain: &plain})
	if err != nil {
		t.Fatal(err)
	}
	if repos, err := c.ReposForWork(blank.ID); err != nil || len(repos) != 0 {
		t.Fatalf("plain work received shared checkouts: %v, %v", repos, err)
	}
}
