package daemon_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/hook"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// While the agent works, its transcript is read about every second, so
// what it writes shows without waiting for a hook; PreToolUse reads it too.
func TestChatFollowsAWorkingAgent(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "chat", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	path, rest := transcript(t, 40)
	payload := func(event string) *strings.Reader {
		return strings.NewReader(`{"hook_event_name":"` + event + `","transcript_path":"` + path + `","tool_name":"Bash"}`)
	}
	if err := hook.Send(ctx, sock, w.ID, "PreToolUse", payload("PreToolUse")); err != nil {
		t.Fatal(err)
	}
	isChat := func(ev api.Event) bool { return ev.Type == "chat" && ev.ID == w.ID }
	nextEvent(t, ctx, events, "chat after PreToolUse", isChat)
	if got, _ := c.Get(w.ID); got.Status != api.StatusWorking {
		t.Fatalf("status %q after PreToolUse", got.Status)
	}

	// No hook from here: the poll finds the new lines.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(rest); err != nil {
		t.Fatal(err)
	}
	f.Close()
	polled, pcancel := context.WithTimeout(ctx, 4*time.Second)
	defer pcancel()
	nextEvent(t, polled, events, "chat from the poll, with no hook", isChat)
}

// GET /works/{id}/mode gives the model from the transcript, and no mode
// for a pane that isn't Claude Code's.
func TestModeRoute(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "mode", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../chat/testdata/edits/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body := strings.NewReader(`{"hook_event_name":"Stop","transcript_path":"` + path + `"}`)
	if err := hook.Send(ctx, sock, w.ID, "Stop", body); err != nil {
		t.Fatal(err)
	}
	st, err := c.Mode(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Model != "claude-sonnet-5-5" || st.Mode != "" {
		t.Fatalf("mode = %+v, want the transcript's model and no mode", st)
	}
}

// A subagent's own transcript shows on the call that started it.
func TestChatHasSubagents(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "agents", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	copyTree(t, "../chat/testdata/edits", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body := strings.NewReader(`{"hook_event_name":"Stop","transcript_path":"` + filepath.Join(dir, "session.jsonl") + `"}`)
	if err := hook.Send(ctx, sock, w.ID, "Stop", body); err != nil {
		t.Fatal(err)
	}
	page, err := c.Chat(w.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var agent *api.ChatAgent
	for _, it := range page.Items {
		for _, call := range it.Calls {
			if call.Tool == "Agent" {
				agent = call.Agent
			}
		}
	}
	if agent == nil || len(agent.Calls) != 2 || agent.Description != "Check the search tests" {
		t.Fatalf("agent = %+v", agent)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if info.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// workWithRepo makes a work with a worktree of a fresh repo, and returns
// it with the worktree's path.
func workWithRepo(t *testing.T, c *client.Client, summary string) (api.Work, string) {
	t.Helper()
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "billing-service")
	if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(repo), Repos: []setup.Repo{{Name: "billing-service", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: summary, Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = c.AddRepo(w.ID, "billing-service"); err != nil {
		t.Fatal(err)
	}
	return w, w.Repos[0].Worktree
}

// GET /works/{id}/diff gives each worktree's changes against main.
func TestDiffRoute(t *testing.T) {
	c, _ := start(t)
	w, tree := workWithRepo(t, c, "Invoice footer")
	if err := os.WriteFile(filepath.Join(tree, "README"), []byte("hi\nfooter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := c.Diff(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Repos) != 1 {
		t.Fatalf("diff = %+v", d)
	}
	r := d.Repos[0]
	if r.Repo != "billing-service" || r.Base != "origin/main" || r.Added != 1 || r.Uncommitted != 1 || len(r.Files) != 1 || r.Files[0].Path != "README" {
		t.Fatalf("repo diff = %+v", r)
	}
}

// The PR button's request commits the worktree's changes, pushes and
// opens the PR: the user asked for it, so nothing waits.
func TestPRButtonCommitsAndOpens(t *testing.T) {
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	c, _ := start(t)
	w, tree := workWithRepo(t, c, "Invoice footer")
	if err := os.WriteFile(filepath.Join(tree, "footer.txt"), []byte("Thanks for your business\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.OpenPR(w.ID, api.NewPR{Repo: "billing-service", Title: "Invoice footer", Commit: "Add the invoice footer"}); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command("git", "-C", tree, "log", "-1", "--format=%s").Output(); strings.TrimSpace(string(out)) != "Add the invoice footer" {
		t.Fatalf("last commit %q", out)
	}
	if !strings.Contains(calls(t, c), "gh pr create --head") {
		t.Fatalf("calls:\n%s", calls(t, c))
	}
}

// A pin is kept, sent to the clients, and leaves the summary alone.
func TestPin(t *testing.T) {
	c, _ := start(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	got, err := c.SetPinned(w.ID, true)
	if err != nil || !got.Pinned || got.Summary != "Tidy the logs" {
		t.Fatalf("pinned: %+v %v", got, err)
	}
	nextEvent(t, ctx, events, "updated with the pin", func(ev api.Event) bool {
		return ev.Type == "updated" && ev.Work != nil && ev.Work.ID == w.ID && ev.Work.Pinned
	})
	if list, _ := c.List(); len(list) != 1 || !list[0].Pinned {
		t.Fatalf("list = %+v", list)
	}
	if got, err = c.SetPinned(w.ID, false); err != nil || got.Pinned {
		t.Fatalf("unpinned: %+v %v", got, err)
	}
	if got, err = c.SetSummary(w.ID, "Tidy the logs, again"); err != nil || got.Summary != "Tidy the logs, again" {
		t.Fatalf("summary: %+v %v", got, err)
	}
}
