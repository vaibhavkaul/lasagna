package daemon_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// A lead agent is started with the work dir to read, Lasagna's tools and the
// settings, in an order where neither multi-value flag can swallow the
// prompt; the settings allow the safe tools and ask about the visible ones.
func TestClaudeStartsWithToolsSettingsAndWorkdir(t *testing.T) {
	c, sock := start(t)
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "tb")
	workdir := filepath.Dir(repo)
	if err := setup.Save(dir, setup.Config{Appearance: setup.Appearance{Mode: "light"}, Workdir: workdir, Repos: []setup.Repo{{Name: "tb", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 speed up login", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	for i := 0; i < 100; i++ {
		// The stub may still be writing the file: wait for its last line.
		if b, err := os.ReadFile(filepath.Join(dir, "claude-args")); err == nil &&
			strings.HasSuffix(strings.TrimRight(string(b), "\n"), "B2B-1 speed up login") {
			args = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mcpPath := filepath.Join(dir, "mcp", w.ID+".json")
	settingsPath := filepath.Join(dir, "claude-settings-light.json")
	want := []string{"--add-dir", workdir, "--mcp-config", mcpPath, "--settings", settingsPath}
	if len(args) < len(want)+1 || strings.Join(args[:len(want)], " ") != strings.Join(want, " ") {
		t.Fatalf("claude args = %q", args)
	}
	// The prompt is the one argument left, over several lines.
	if prompt := strings.Join(args[len(want):], "\n"); prompt != "B2B-1 speed up login" {
		t.Fatalf("prompt = %q", prompt)
	}

	var mcpConf struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	readJSON(t, mcpPath, &mcpConf)
	l := mcpConf.MCPServers["lasagna"]
	if strings.Join(l.Args, " ") != "mcp" || l.Env["LASAGNA_WORK"] != w.ID || l.Env["LASAGNA_HOOK_SOCKET"] != sock {
		t.Fatalf("mcp config = %+v", mcpConf)
	}

	var settings struct {
		Theme       string
		Permissions struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
		} `json:"permissions"`
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	readJSON(t, settingsPath, &settings)
	if settings.Theme != "light" {
		t.Fatalf("theme %q", settings.Theme)
	}
	allow, ask := strings.Join(settings.Permissions.Allow, ","), strings.Join(settings.Permissions.Ask, ",")
	// Lasagna's own record-keeping tools are allowed; moving the work is
	// left to Claude's permission mode.
	for _, tool := range []string{"mcp__lasagna__work_get", "mcp__lasagna__work_set_summary", "mcp__lasagna__ticket_link", "mcp__lasagna__attachments_list", "mcp__lasagna__link_add"} {
		if !strings.Contains(allow, tool) {
			t.Fatalf("%s is not allowed: %s", tool, allow)
		}
	}
	if strings.Contains(allow, "work_move") {
		t.Fatalf("work_move is allowed: %s", allow)
	}
	if ask != "" {
		t.Fatalf("ask = %s, want none", ask)
	}
	var guarded bool
	for _, e := range settings.Hooks["PreToolUse"] {
		if e.Matcher == "Edit|Write|MultiEdit|NotebookEdit|Bash|ExitPlanMode" && strings.HasSuffix(e.Hooks[0].Command, " hook guard") {
			guarded = true
		}
	}
	if !guarded {
		t.Fatalf("no guard hook: %+v", settings.Hooks["PreToolUse"])
	}
	if post := settings.Hooks["PostToolUse"]; len(post) != 1 || post[0].Matcher != "*" || !strings.HasSuffix(post[0].Hooks[0].Command, " hook PostToolUse") {
		t.Fatalf("PostToolUse hooks = %+v, want every tool call reported", post)
	}
	md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	if !strings.Contains(string(md), "work_get") || strings.Contains(string(md), "lasagna work ") {
		t.Fatalf("CLAUDE.md:\n%s", md)
	}
}

// An edit to a file in a repo's main checkout makes the work's worktree of
// that repo and is refused with the path to edit instead; a checkout
// Lasagna hadn't seen is registered then. Other edits, and git commands
// that only read, are left alone.
func TestGuardRedirectsEditsAndGitWrites(t *testing.T) {
	c, sock := start(t)
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "tb")
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 speed up login", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	local := client.Socket(sock)

	d, err := local.Guard(api.Guard{Work: w.ID, Tool: "Write", Input: map[string]any{"file_path": filepath.Join(repo, "src", "a.txt")}, Cwd: w.Folder})
	if err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(w.Folder, "tb")
	if d.Decision != "deny" || !strings.Contains(d.Reason, filepath.Join(worktree, "src", "a.txt")) {
		t.Fatalf("edit in the main checkout: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(worktree, ".git")); err != nil {
		t.Fatalf("no worktree made: %v", err)
	}
	if got, _ := c.Get(w.ID); len(got.Repos) != 1 || got.Repos[0].Name != "tb" {
		t.Fatalf("repos = %+v", got.Repos)
	}
	if _, err := os.Stat(filepath.Join(repo, "src", "a.txt")); err == nil {
		t.Fatal("the main checkout was written to")
	}
	if cfg, _ := setup.Load(dir); len(cfg.Repos) != 1 || cfg.Repos[0].Path != repo {
		t.Fatalf("repos learned = %+v", cfg.Repos)
	}

	for name, g := range map[string]api.Guard{
		"edit in the worktree":  {Tool: "Edit", Input: map[string]any{"file_path": filepath.Join(worktree, "a.txt")}},
		"relative path in work": {Tool: "Write", Input: map[string]any{"file_path": "notes.md"}, Cwd: w.Folder},
		"git status in main":    {Tool: "Bash", Input: map[string]any{"command": "git -C " + repo + " status"}},
		"read tool":             {Tool: "Read", Input: map[string]any{"file_path": filepath.Join(repo, "README")}},
	} {
		g.Work = w.ID
		if d, err := local.Guard(g); err != nil || d.Decision != "" {
			t.Fatalf("%s: %+v %v", name, d, err)
		}
	}
	for name, g := range map[string]api.Guard{
		"git -C commit": {Tool: "Bash", Input: map[string]any{"command": "git -C " + repo + ` commit -m "x"`}},
		"cd && push":    {Tool: "Bash", Input: map[string]any{"command": "cd " + repo + " && git push origin HEAD"}},
		"cwd checkout":  {Tool: "Bash", Input: map[string]any{"command": "git checkout -b B2B-1-x"}, Cwd: repo},
	} {
		g.Work = w.ID
		d, err := local.Guard(g)
		if err != nil || d.Decision != "deny" || !strings.Contains(d.Reason, worktree) {
			t.Fatalf("%s: %+v %v", name, d, err)
		}
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// The settings never touch the user's own: they live in the state dir.
func TestSettingsAreSelfContained(t *testing.T) {
	s := daemon.Settings("/bin/lasagna")
	if _, ok := s["permissions"]; !ok {
		t.Fatal("no permissions")
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), ".claude/settings") {
		t.Fatal("settings point at the user's settings")
	}
}

// New work's Plan mode starts the agent in plan mode; a queued work keeps
// it until it starts.
func TestPlanModeStartsInPlanMode(t *testing.T) {
	c, _ := start(t)
	dir := stateDir[c.Base]
	args := func() string {
		for i := 0; i < 100; i++ {
			if b, err := os.ReadFile(filepath.Join(dir, "claude-args")); err == nil && strings.Contains(string(b), "Retry failed invoice webhooks") {
				_ = os.Remove(filepath.Join(dir, "claude-args"))
				return string(b)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("claude never started")
		return ""
	}
	if _, err := c.Create(api.CreateWork{Summary: "Retry failed invoice webhooks", Command: "claude", PlanMode: true}); err != nil {
		t.Fatal(err)
	}
	if got := args(); !strings.HasPrefix(got, "--permission-mode\nplan\n") {
		t.Fatalf("claude args = %q", got)
	}
	q, err := c.Create(api.CreateWork{Summary: "Retry failed invoice webhooks", PlanMode: true, Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(q.ID); err != nil {
		t.Fatal(err)
	}
	if got := args(); !strings.HasPrefix(got, "--permission-mode\nplan\n") {
		t.Fatalf("queued claude args = %q", got)
	}
}
