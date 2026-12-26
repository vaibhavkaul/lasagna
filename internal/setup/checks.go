package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
	"github.com/vaibhavkaul/lasagna/internal/release"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// Check is one thing the machine needs. Fix is the command that fixes it;
// Run, when set, is that command as argv that setup may run for the person
// (it needs their terminal, e.g. a login).
type Check struct {
	Name   string
	OK     bool
	Detail string
	Fix    string
	Run    []string
	Dir    string // where Run runs
	// Value is what the check found, for setup to keep (the Jira check's
	// way to Jira).
	Value string
	// Optional is a check that doesn't hold the machine back (Mutagen and
	// Jira on a cloud machine).
	Optional bool `json:",omitempty"`
}

// CheckOptions changes what Checks looks for.
type CheckOptions struct {
	// Agent selects the CLI provisioned by remote setup, even if other CLIs exist.
	Agent string
	// Cloud is a cloud Lasagna machine: Mutagen (build boxes are the
	// Mac's business) and Jira are optional there.
	Cloud bool
	// GOOS picks the fixes' package manager; empty is runtime.GOOS.
	GOOS string
}

// install is the command that installs a package on goos: Homebrew on a
// Mac, apt elsewhere.
func install(goos, brew, apt string) string {
	if goos == "darwin" {
		return "brew install " + brew
	}
	return "sudo apt-get install -y " + apt
}

// Runner runs a command and returns its output; tests replace it.
type Runner func(dir string, name string, args ...string) (string, error)

// Exec is the real Runner. A check that takes longer than execTimeout
// fails, so one stuck command can't hold setup up. `claude mcp list`, which
// checks every MCP server Claude has, is the slowest at tens of seconds.
func Exec(dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

const execTimeout = 60 * time.Second

// How this machine reaches Jira, kept in the config as jira.via.
const (
	// JiraACLI: the daemon reads, creates and refreshes tickets with acli.
	JiraACLI = "acli"
	// JiraConnector: no acli, but Claude has the Atlassian connector, so the
	// agents read and create tickets with their own tools.
	JiraConnector = "connector"
	// JiraNone: neither.
	JiraNone = "none"
)

// ConnectorConnected reports whether `claude mcp list` output lists an
// Atlassian MCP server that is connected (not one that needs signing in).
func ConnectorConnected(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "atlassian") && strings.Contains(l, "connected") &&
			!strings.Contains(l, "not connected") && !strings.Contains(l, "failed") && !strings.Contains(l, "needs auth") {
			return true
		}
	}
	return false
}

// DetectJira finds how this machine reaches Jira: acli when it's logged
// in, else Claude's Atlassian connector. It also says whether acli is
// installed, so a fix can offer its login.
func DetectJira(run Runner) (via string, acliInstalled bool) {
	return detectJira(run, true)
}

func detectJira(run Runner, allowClaude bool) (via string, acliInstalled bool) {
	if _, err := LookPath("acli"); err == nil {
		acliInstalled = true
		if _, err := run("", "acli", "jira", "auth", "status"); err == nil {
			return JiraACLI, true
		}
	}
	if _, err := LookPath("claude"); allowClaude && err == nil {
		if out, err := run("", "claude", "mcp", "list"); err == nil && ConnectorConnected(out) {
			return JiraConnector, acliInstalled
		}
	}
	return JiraNone, acliInstalled
}

// LookPath is swapped in tests.
var LookPath = exec.LookPath

// ClaudeInstall checks the Claude Code agents launch: a second copy with
// another version, or macOS's quarantine flag on it. Swapped in tests.
var ClaudeInstall = func() api.ClaudeInstall { return claudebin.New().Check() }

var tmuxVersion = regexp.MustCompile(`\d+\.\d+`)

// MinTmux is the oldest tmux whose options Lasagna relies on.
const MinTmux = "3.4"

// tmuxAtLeast reports whether tmux -V's output ("tmux 3.3a") is min or
// newer. Output without a version, such as a build from master, isn't.
func tmuxAtLeast(out, min string) bool {
	c, ok := release.Compare(tmuxVersion.FindString(out), min)
	return ok && c >= 0
}

// Checks runs every check for the machine and the repos.
func Checks(run Runner, repos []Repo) []Check { return ChecksWith(run, repos, CheckOptions{}) }

// ChecksWith is Checks with options.
func ChecksWith(run Runner, repos []Repo, o CheckOptions) []Check {
	goos := o.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	var checks []Check
	tool := func(name, install string) bool {
		if _, err := LookPath(name); err != nil {
			checks = append(checks, Check{Name: name, Detail: "not installed", Fix: install})
			return false
		}
		return true
	}

	if tool("tmux", install(goos, "tmux", "tmux")) {
		out, _ := run("", "tmux", "-V")
		ok := tmuxAtLeast(out, MinTmux)
		fix := "brew upgrade tmux"
		if goos != "darwin" {
			fix = "sudo apt-get install -y -t \"$(. /etc/os-release && echo $VERSION_CODENAME)-backports\" tmux"
		}
		checks = append(checks, Check{Name: "tmux", OK: ok, Detail: out + " (needs " + MinTmux + " or newer)", Fix: fix})
	}
	if tool("git", install(goos, "git", "git")) {
		checks = append(checks, Check{Name: "git", OK: true})
	}
	// A managed machine must have the exact selected CLI. Locally, an
	// already installed native CLI can be the only lead on the machine.
	native := o.Agent == "codex" || o.Agent == "muse"
	alternative := ""
	if !o.Cloud && o.Agent == "" {
		for _, name := range []string{"codex", "muse", "agy"} {
			if _, err := LookPath(name); err == nil {
				alternative = name
				break
			}
		}
	}
	if native {
		// Device sign-in is checked separately in the Sign in stage. Keep
		// command output out of the response, even for a broken installation.
		if tool(o.Agent, "") {
			_, err := run("", o.Agent, "--version")
			check := Check{Name: o.Agent, OK: err == nil}
			if err != nil {
				check.Detail = "could not run " + o.Agent + " --version"
			}
			checks = append(checks, check)
		}
	} else if _, err := LookPath("claude"); err != nil && alternative != "" {
		checks = append(checks, Check{Name: "lead agent", OK: true, Detail: alternative + " installed. Sign in from your terminal and select it in Settings > Agents."})
	} else if tool("claude", "curl -fsSL https://claude.ai/install.sh | bash") {
		out, err := run("", "claude", "auth", "status", "--json")
		var st struct {
			LoggedIn bool `json:"loggedIn"`
		}
		ok := err == nil && json.Unmarshal([]byte(out), &st) == nil && st.LoggedIn
		checks = append(checks, Check{Name: "claude login", OK: ok, Detail: "Claude Code is not logged in", Fix: "claude auth login", Run: []string{"claude", "auth", "login"}})
		in := ClaudeInstall()
		for _, is := range in.Issues {
			checks = append(checks, Check{Name: "claude install", Detail: is.Problem, Fix: is.Fix})
		}
		if len(in.Issues) == 0 && in.Path != "" {
			checks = append(checks, Check{Name: "claude install", OK: true, Detail: in.Path + " " + in.Version})
		}
	}
	if tool("gh", install(goos, "gh", "gh")) {
		_, err := run("", "gh", "auth", "status")
		checks = append(checks, Check{Name: "gh login", OK: err == nil, Detail: "GitHub CLI is not logged in", Fix: "gh auth login", Run: []string{"gh", "auth", "login"}})
	}
	// Build boxes sync a work's worktrees with Mutagen: the Mac's business,
	// not a cloud machine's.
	mc := MutagenCheck()
	mc.Optional = o.Cloud
	checks = append(checks, mc)
	// Tickets go through acli when it's logged in, else through Claude's
	// Atlassian connector; either will do.
	via, acliInstalled := detectJira(run, !native)
	jira := Check{Name: "Jira", OK: via != JiraNone, Value: via, Optional: o.Cloud}
	switch via {
	case JiraACLI:
		jira.Detail = "through acli"
	case JiraConnector:
		jira.Detail = "through Claude's Atlassian connector"
	default:
		jira.Detail = "no way to reach Jira, so tickets can't be created and their status isn't shown"
		jira.Fix = "connect the Atlassian connector in Claude (claude.ai → Settings → Connectors, or /mcp in Claude Code), or install acli: brew tap atlassian/homebrew-acli && brew install acli && acli jira auth login --web"
		if goos != "darwin" {
			jira.Fix = "connect the Atlassian connector in Claude (claude.ai → Settings → Connectors, or /mcp in Claude Code), or install acli (https://developer.atlassian.com/cloud/acli/guides/install-linux/) and run: acli jira auth login --web"
		}
		if acliInstalled {
			jira.Fix = "acli jira auth login --web, or connect the Atlassian connector in Claude (claude.ai → Settings → Connectors, or /mcp in Claude Code)"
			jira.Run = []string{"acli", "jira", "auth", "login", "--web"}
		}
	}
	if native && !jira.OK {
		jira.Fix = "install acli and run acli jira auth login --web"
		if acliInstalled {
			jira.Fix = "acli jira auth login --web"
		}
	}
	checks = append(checks, jira)

	_, miseErr := LookPath("mise")
	for _, r := range repos {
		if miseErr == nil && hasMiseConfig(r.Path) {
			out, _ := run(r.Path, "mise", "trust", "--show")
			trusted := !strings.Contains(out, "untrusted")
			checks = append(checks, Check{
				Name: "mise trust (" + r.Name + ")", OK: trusted,
				Detail: "its mise config is not trusted, so its tools won't run",
				Fix:    "cd " + r.Path + " && mise trust", Run: []string{"mise", "trust"}, Dir: r.Path,
			})
		}
		if repo, err := worktree.Open(r.Path); err == nil && repo.UsesGitCrypt() {
			if _, err := LookPath("git-crypt"); err != nil {
				checks = append(checks, Check{Name: "git-crypt", Detail: "not installed", Fix: install(goos, "git-crypt", "git-crypt")})
			}
			checks = append(checks, Check{
				Name: "git-crypt (" + r.Name + ")", OK: repo.Unlocked(),
				Detail: "its secrets are locked, so worktrees would get encrypted files",
				Fix:    fmt.Sprintf("cd %s && git-crypt unlock <key file>", r.Path),
			})
		}
	}
	return checks
}

func hasMiseConfig(dir string) bool {
	for _, f := range []string{".mise.toml", "mise.toml", ".tool-versions", ".config/mise.toml", "mise/config.toml"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return true
		}
	}
	return false
}

// MutagenCheck is whether Mutagen, which keeps a work's worktrees in sync
// with its build box, is installed. Lasagna runs its own Mutagen daemon
// (in ~/.lasagna/mutagen), apart from any the person uses themselves.
func MutagenCheck() Check {
	c := Check{Name: "mutagen", Detail: "Mutagen isn't installed, so works can't run their builds on a build box"}
	if _, err := LookPath("mutagen"); err == nil {
		c.OK, c.Detail = true, ""
		return c
	}
	if runtime.GOOS == "darwin" {
		c.Fix = "brew install mutagen-io/mutagen/mutagen"
		if _, err := LookPath("brew"); err == nil {
			c.Run = []string{"brew", "install", "mutagen-io/mutagen/mutagen"}
		}
		return c
	}
	c.Fix = "install Mutagen: https://mutagen.io/documentation/introduction/installation"
	return c
}
