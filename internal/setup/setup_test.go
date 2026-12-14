package setup

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func mkrepo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDiscover(t *testing.T) {
	w := t.TempDir()
	mkrepo(t, filepath.Join(w, "api"))
	mkrepo(t, filepath.Join(w, "org", "web"))              // depth 2
	mkrepo(t, filepath.Join(w, "a", "b", "deep"))          // depth 3: too deep
	mkrepo(t, filepath.Join(w, "api", "vendor", "nested")) // inside a checkout
	mkrepo(t, filepath.Join(w, ".hidden", "x"))            // hidden
	mkrepo(t, filepath.Join(w, "node_modules", "pkg"))     // node_modules
	os.MkdirAll(filepath.Join(w, "api-wt"), 0o755)         // a worktree: .git is a file
	os.WriteFile(filepath.Join(w, "api-wt", ".git"), []byte("gitdir: x\n"), 0o644)
	os.Symlink(filepath.Join(w, "api"), filepath.Join(w, "link"))

	repos, err := Discover(w, 2)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range repos {
		names = append(names, r.Name)
	}
	if got := strings.Join(names, ","); got != "api,web" {
		t.Fatalf("repos = %s, want api,web", got)
	}
}

func TestChecks(t *testing.T) {
	w := t.TempDir()
	repo := filepath.Join(w, "svc")
	mkrepo(t, repo)
	os.WriteFile(filepath.Join(repo, "mise.toml"), []byte("[tools]\n"), 0o644)

	LookPath = func(string) (string, error) { return "/bin/true", nil }
	t.Cleanup(func() { LookPath = exec.LookPath })
	oldInstall := ClaudeInstall
	ClaudeInstall = func() api.ClaudeInstall { return api.ClaudeInstall{Path: "/bin/true"} }
	t.Cleanup(func() { ClaudeInstall = oldInstall })
	run := func(dir, name string, args ...string) (string, error) {
		switch name + " " + strings.Join(args, " ") {
		case "tmux -V":
			return "tmux 3.2a", nil
		case "claude auth status --json":
			return `{"loggedIn": false}`, nil
		case "gh auth status":
			return "", nil
		case "mise trust --show":
			return dir + ": untrusted", nil
		}
		return "", errors.New("unexpected")
	}
	failing := map[string]Check{}
	for _, c := range Checks(run, []Repo{{Name: "svc", Path: repo}}) {
		if !c.OK {
			failing[c.Name] = c
		}
	}
	// The fake run knows neither acli nor `claude mcp list`, so Jira can't
	// be reached.
	for _, want := range []string{"tmux", "claude login", "mise trust (svc)", "Jira"} {
		if _, ok := failing[want]; !ok {
			t.Errorf("%s did not fail; failing = %v", want, failing)
		}
	}
	if _, ok := failing["gh login"]; ok {
		t.Error("gh login failed though gh auth status succeeded")
	}
	if c := failing["Jira"]; c.Value != JiraNone || strings.Join(c.Run, " ") != "acli jira auth login --web" {
		t.Errorf("Jira = %+v, want none, offering the acli web login", c)
	}
	if c := failing["mise trust (svc)"]; c.Dir != repo || strings.Join(c.Run, " ") != "mise trust" {
		t.Errorf("mise fix = %+v, want `mise trust` run in the repo", c)
	}
}

// Jira is reached through acli when it's logged in, else through Claude's
// Atlassian connector when that is connected; a connector that needs
// signing in doesn't count.
func TestDetectJira(t *testing.T) {
	LookPath = func(string) (string, error) { return "/bin/true", nil }
	t.Cleanup(func() { LookPath = exec.LookPath })
	connected := "claude.ai Datadog: https://mcp.datadoghq.com/v1/mcp - ✔ Connected\nclaude.ai Atlassian MCP: https://mcp.atlassian.com/v2/mcp - ✔ Connected"
	needsAuth := "claude.ai Atlassian MCP: https://mcp.atlassian.com/v2/mcp - ! Needs authentication"
	for _, tc := range []struct {
		acliOK bool
		mcp    string
		want   string
	}{
		{true, connected, JiraACLI},
		{false, connected, JiraConnector},
		{false, needsAuth, JiraNone},
		{false, "claude.ai Datadog: x - ✔ Connected", JiraNone},
	} {
		run := func(_, name string, args ...string) (string, error) {
			switch name + " " + strings.Join(args, " ") {
			case "acli jira auth status":
				if tc.acliOK {
					return "✓ Authenticated", nil
				}
				return "", errors.New("unauthorized")
			case "claude mcp list":
				return tc.mcp, nil
			}
			return "", errors.New("unexpected")
		}
		if via, _ := DetectJira(run); via != tc.want {
			t.Errorf("acli ok %v, mcp %q: via = %s, want %s", tc.acliOK, tc.mcp, via, tc.want)
		}
	}
}

// Mutagen is checked; when missing, on a Mac with Homebrew setup offers to
// install it.
func TestMutagenCheck(t *testing.T) {
	old := LookPath
	defer func() { LookPath = old }()
	LookPath = func(name string) (string, error) {
		if name == "mutagen" {
			return "", errors.New("not found")
		}
		return "/opt/homebrew/bin/" + name, nil
	}
	c := MutagenCheck()
	if c.OK || !strings.Contains(c.Fix, "mutagen") {
		t.Fatalf("missing: %+v", c)
	}
	if runtime.GOOS == "darwin" && strings.Join(c.Run, " ") != "brew install mutagen-io/mutagen/mutagen" {
		t.Fatalf("install: %+v", c.Run)
	}
	LookPath = func(string) (string, error) { return "/opt/homebrew/bin/mutagen", nil }
	if c := MutagenCheck(); !c.OK {
		t.Fatalf("installed: %+v", c)
	}
}

// A rerun picks up a newly cloned repo and keeps every other setting.
func TestRerunKeepsSettings(t *testing.T) {
	w, home := t.TempDir(), t.TempDir()
	mkrepo(t, filepath.Join(w, "api"))
	off := false
	prev := Config{Workdir: w, Repos: []Repo{{Name: "api", Path: filepath.Join(w, "api")}},
		Remote:     Remote{Main: "http://main:7433", Name: "mini"},
		Helpers:    Helpers{Enabled: &off},
		Appearance: Appearance{Theme: "terminal"},
		Updates:    Updates{AutoInstall: true},
		Approvals:  Approvals{PRs: "drafts", Repos: []string{"api"}}}
	if err := Save(home, prev); err != nil {
		t.Fatal(err)
	}
	mkrepo(t, filepath.Join(w, "web"))
	run := func(string, string, ...string) (string, error) { return "", errors.New("not here") }
	cfg, err := Run(Options{Workdir: w, Home: home, In: strings.NewReader(""), Out: io.Discard, Run: run})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Repos) != 2 || cfg.Remote.Main != prev.Remote.Main || cfg.HelpersOn() ||
		cfg.Appearance.Theme != "terminal" || !cfg.Updates.AutoInstall ||
		cfg.Approvals.PRs != "drafts" || len(cfg.Approvals.Repos) != 1 {
		t.Fatalf("config after rerun: %+v", cfg)
	}
}
