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

// A rerun keeps the repos Lasagna learned and every other setting, and
// --code-folder sets where the code lives on a machine without apps.
func TestRerunKeepsSettings(t *testing.T) {
	w, home := t.TempDir(), t.TempDir()
	off := false
	prev := Config{Repos: []Repo{{Name: "api", Path: filepath.Join(w, "api")}},
		Remote:     Remote{Main: "http://main:7433", Name: "mini"},
		Helpers:    Helpers{Enabled: &off},
		Appearance: Appearance{Theme: "terminal"},
		Updates:    Updates{AutoInstall: true}}
	if err := Save(home, prev); err != nil {
		t.Fatal(err)
	}
	run := func(string, string, ...string) (string, error) { return "", errors.New("not here") }
	cfg, err := Run(Options{CodeFolder: w, Home: home, In: strings.NewReader(""), Out: io.Discard, Run: run})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Repos) != 1 || cfg.Workdir != w || cfg.Use.Mode != "developer" || cfg.Remote.Main != prev.Remote.Main || cfg.HelpersOn() ||
		cfg.Appearance.Theme != "terminal" || !cfg.Updates.AutoInstall {
		t.Fatalf("config after rerun: %+v", cfg)
	}
}

func TestSetupWithoutClaude(t *testing.T) {
	old := LookPath
	defer func() { LookPath = old }()
	LookPath = func(name string) (string, error) {
		if name == "muse" {
			return "/opt/bin/muse", nil
		}
		return "", exec.ErrNotFound
	}
	checks := Checks(func(string, string, ...string) (string, error) { return "", exec.ErrNotFound }, nil)
	found := false
	for _, check := range checks {
		if strings.HasPrefix(check.Name, "claude") {
			t.Fatal("required Claude despite installed Muse")
		}
		if check.Name == "lead agent" && check.OK && strings.Contains(check.Detail, "muse") {
			found = true
		}
	}
	if !found {
		t.Fatal("Muse not detected")
	}
}

func TestManagedAgentIsCheckedAndSaved(t *testing.T) {
	old := LookPath
	t.Cleanup(func() { LookPath = old })
	for _, agent := range []string{"muse", "codex"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			installed := true
			LookPath = func(name string) (string, error) {
				if name == agent && !installed {
					return "", exec.ErrNotFound
				}
				return "/bin/true", nil
			}
			run := func(_, name string, args ...string) (string, error) {
				switch name {
				case "claude":
					t.Fatal("unrelated Claude installation should not be probed")
				case "muse", "codex":
					if name != agent || strings.Join(args, " ") != "--version" {
						t.Fatalf("unexpected command %s %v", name, args)
					}
					return "1.2.3", nil
				case "tmux":
					return "tmux 3.5a", nil
				case "acli":
					return "", errors.New("signed out")
				}
				return "", nil
			}
			if _, err := Run(Options{Home: home, Agent: agent, CodeFolder: filepath.Join(home, "work"), Out: io.Discard, In: strings.NewReader(""), Run: run}); err != nil {
				t.Fatal(err)
			}
			if cfg, err := Load(home); err != nil || cfg.DefaultAgent != agent {
				t.Fatalf("default agent = %q, %v", cfg.DefaultAgent, err)
			}
			for _, ok := range []bool{true, false} {
				installed = ok
				found := false
				for _, c := range ChecksWith(run, nil, CheckOptions{Cloud: true, Agent: agent}) {
					if c.Name == agent {
						found = true
						if c.OK != ok || c.Optional {
							t.Fatalf("installed=%v check=%+v", ok, c)
						}
					}
					if strings.Contains(c.Name, "claude") {
						t.Errorf("unexpected Claude check %v", c)
					}
				}
				if !found {
					t.Fatal("selected CLI was not checked")
				}
			}
		})
	}
}

func TestSetupPreservesInvalidSettings(t *testing.T) {
	home := t.TempDir()
	path := ConfigPath(home)
	const bad = "workdir: ["
	if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Home: home, CodeFolder: filepath.Join(home, "code"), In: strings.NewReader(""), Out: io.Discard}); err == nil {
		t.Fatal("setup overwrote unreadable settings")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != bad {
		t.Fatal("previous settings lost", err)
	}
}
