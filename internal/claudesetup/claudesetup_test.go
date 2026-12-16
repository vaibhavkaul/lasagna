package claudesetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Safe parts are ticked; an MCP server with a secret or a Mac path, and
// hooks calling Mac paths, are flagged and left off.
func TestInventoryFlagsSecretsAndMacPaths(t *testing.T) {
	home := t.TempDir()
	c := filepath.Join(home, ".claude")
	write(t, filepath.Join(c, "CLAUDE.md"), "be brief")
	write(t, filepath.Join(c, "skills", "deploy", "SKILL.md"), "deploy things")
	write(t, filepath.Join(c, "settings.json"), `{
	  "permissions": {"allow": ["Bash(go test:*)"]},
	  "hooks": {
	    "Stop": [{"hooks": [{"type": "command", "command": "/Users/sample/bin/notify"}]}],
	    "PreToolUse": [{"hooks": [{"type": "command", "command": "echo ok"}]}]
	  }
	}`)
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {
	  "docs": {"type": "http", "url": "https://mcp.example.com/docs"},
	  "tracker": {"command": "npx", "args": ["tracker-mcp"], "env": {"TRACKER_KEY": "sample"}},
	  "local": {"command": "/opt/homebrew/bin/local-mcp"}
	}}`)

	got := map[string]api.ClaudeItem{}
	for _, it := range Inventory(Home(home)).Items {
		got[it.ID] = it
	}
	want := map[string]struct{ def, secret, mac bool }{
		"claude-md":       {true, false, false},
		"skill:deploy":    {true, false, false},
		"permissions":     {true, false, false},
		"hook:PreToolUse": {true, false, false},
		"hook:Stop":       {false, false, true},
		"mcp:docs":        {true, false, false},
		"mcp:tracker":     {false, true, false},
		"mcp:local":       {false, false, true},
	}
	for id, w := range want {
		it, ok := got[id]
		if !ok {
			t.Errorf("%s missing from the inventory", id)
			continue
		}
		if it.Default != w.def || it.HasSecret != w.secret || it.MacPath != w.mac {
			t.Errorf("%s: default %v secret %v mac %v, want %v %v %v", id, it.Default, it.HasSecret, it.MacPath, w.def, w.secret, w.mac)
		}
	}

	// Copying only what was chosen: the secret server stays behind.
	cp, err := Build(Home(home), []string{"claude-md", "skill:deploy", "mcp:docs", "permissions"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cp.Files) == 0 || cp.MCP["docs"] == nil || cp.MCP["tracker"] != nil || cp.Settings["hooks"] != nil {
		t.Fatalf("copy = files %d, mcp %v, settings %v", len(cp.Files), cp.MCP, cp.Settings)
	}
	merged, err := MergeSettings([]byte(`{"permissions": {"allow": ["Bash(ls)"]}, "theme": "dark"}`), cp.Settings)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Permissions struct{ Allow []string } `json:"permissions"`
		Theme       string                   `json:"theme"`
	}
	if err := json.Unmarshal(merged, &m); err != nil || len(m.Permissions.Allow) != 2 || m.Theme != "dark" {
		t.Fatalf("merged settings = %s", merged)
	}
}

// A machine's Claude Code skips its first run: onboarding done, this Mac's
// theme (dark when it has none), and what the machine already has kept.
func TestSkipOnboarding(t *testing.T) {
	got := map[string]any{}
	out, err := SkipOnboarding([]byte(`{"userID":"u1","theme":"light"}`), []byte(`{"theme":"dark-daltonized","lastOnboardingVersion":"2.1.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(out, &got)
	if got["hasCompletedOnboarding"] != true || got["theme"] != "light" || got["lastOnboardingVersion"] != "2.1.0" || got["userID"] != "u1" {
		t.Errorf("kept and copied: %v", got)
	}
	out, _ = SkipOnboarding(nil, []byte(`{}`))
	got = map[string]any{}
	_ = json.Unmarshal(out, &got)
	if got["theme"] != "dark" || got["hasCompletedOnboarding"] != true {
		t.Errorf("fresh machine: %v", got)
	}
}
