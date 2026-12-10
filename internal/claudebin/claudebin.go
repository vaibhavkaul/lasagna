// Package claudebin finds the Claude Code that Lasagna launches, by
// absolute path, and checks how it is installed.
//
// Agents used to start as a bare `claude` inside tmux, so whichever claude
// came first on the tmux server's PATH ran. On a Mac with both the native
// install (~/.local/bin/claude, kept current by `claude update`) and an old
// Homebrew cask (/opt/homebrew/bin/claude), that picked the old one; and a
// Homebrew binary still carrying macOS's quarantine flag waits at launch
// for a Gatekeeper dialog that a background process can't show, so every
// agent froze before Claude Code even started.
package claudebin

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Name is the command Lasagna falls back to when it found no claude.
const Name = "claude"

var (
	mu      sync.Mutex
	current string
)

// Path is the claude Lasagna launches: the absolute path the daemon
// resolved, or plain "claude" (found on PATH at launch) when it hasn't.
func Path() string {
	mu.Lock()
	defer mu.Unlock()
	if current == "" {
		return Name
	}
	return current
}

// Set makes p the claude every launch uses; "" goes back to plain claude.
func Set(p string) {
	mu.Lock()
	current = p
	mu.Unlock()
}

// Finder looks for claude. Each func can be replaced in tests.
type Finder struct {
	Home string
	// PathEnv is the daemon's PATH.
	PathEnv string
	// Executable reports whether path is a file that can be run.
	Executable func(path string) bool
	// LoginShell asks the person's login shell where claude is, for a
	// machine whose daemon PATH lacks the folder their shell adds.
	LoginShell func() string
	// RealPath follows symlinks.
	RealPath func(path string) string
	// RunVersion runs `path --version`, bounded in time.
	RunVersion func(path string) string
	// Quarantined reports whether path has macOS's com.apple.quarantine.
	Quarantined func(path string) bool
}

// New is a Finder for this machine.
func New() Finder {
	home, _ := os.UserHomeDir()
	return Finder{
		Home:        home,
		PathEnv:     os.Getenv("PATH"),
		Executable:  executable,
		LoginShell:  loginShell,
		RealPath:    realPath,
		RunVersion:  runVersion,
		Quarantined: quarantined,
	}
}

// Native is where Claude Code's own installer puts it.
func (f Finder) Native() string { return filepath.Join(f.Home, ".local", "bin", "claude") }

// Resolve finds the claude to launch: the native install when it's there,
// else the first claude on the daemon's PATH, else the one the login shell
// finds. It returns "" when there is none.
func (f Finder) Resolve() string {
	if p := f.Native(); f.Executable(p) {
		return p
	}
	for _, dir := range filepath.SplitList(f.PathEnv) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if p := filepath.Join(dir, "claude"); f.Executable(p) {
			return p
		}
	}
	if f.LoginShell != nil {
		if p := strings.TrimSpace(f.LoginShell()); filepath.IsAbs(p) && f.Executable(p) {
			return p
		}
	}
	return ""
}

// Check resolves claude and looks at how it's installed: its version, a
// second claude with another version, and the quarantine flag on the one
// Lasagna uses.
func (f Finder) Check() api.ClaudeInstall {
	if shell := f.LoginShell; shell != nil {
		// Asked once per check: a login shell takes a moment.
		var once sync.Once
		var p string
		f.LoginShell = func() string { once.Do(func() { p = shell() }); return p }
	}
	use := f.Resolve()
	if use == "" {
		return api.ClaudeInstall{Issues: []api.ClaudeIssue{{
			Problem: "Claude Code isn't installed, so works can't start their agents",
			Fix:     "curl -fsSL https://claude.ai/install.sh | bash",
		}}}
	}
	in := api.ClaudeInstall{Path: use, Version: f.version(use)}
	if f.Quarantined(f.RealPath(use)) {
		in.Issues = append(in.Issues, api.ClaudeIssue{
			Problem: fmt.Sprintf("%s has macOS's quarantine flag, so it can freeze at launch waiting for a dialog a background agent can't show", use),
			Fix:     "xattr -d com.apple.quarantine " + shellQuote(f.RealPath(use)),
		})
	}
	type found struct{ path, version string }
	var others []found
	for _, p := range f.candidates() {
		if p == use || f.RealPath(p) == f.RealPath(use) {
			continue
		}
		v := f.version(p)
		if v != "" && v == in.Version {
			continue
		}
		others = append(others, found{p, v})
	}
	if len(others) > 0 {
		names := []string{describe(use, in.Version)}
		for _, o := range others {
			names = append(names, describe(o.path, o.version))
		}
		fix := []string{}
		for _, o := range others {
			fix = append(fix, removal(f.RealPath(o.path), o.path))
		}
		in.Issues = append(in.Issues, api.ClaudeIssue{
			Problem: fmt.Sprintf("%d copies of Claude Code are installed: %s. Lasagna uses %s; a shell may find another", len(names), strings.Join(names, ", "), use),
			Fix:     "remove the one you don't use: " + strings.Join(fix, "; "),
		})
	}
	return in
}

// candidates are every claude on this machine Lasagna knows to look for:
// the native one, the daemon's PATH, Homebrew's folders and the login
// shell's. mise shims run whichever claude mise picks, so they're skipped.
func (f Finder) candidates() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[p] || !filepath.IsAbs(p) || strings.Contains(p, "/shims/") || !f.Executable(p) {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(f.Native())
	for _, dir := range filepath.SplitList(f.PathEnv) {
		add(filepath.Join(dir, "claude"))
	}
	add("/opt/homebrew/bin/claude")
	add("/usr/local/bin/claude")
	if f.LoginShell != nil {
		add(strings.TrimSpace(f.LoginShell()))
	}
	// One per real file: a symlink and its target are one install.
	byReal := map[string]bool{}
	var uniq []string
	for _, p := range out {
		r := f.RealPath(p)
		if byReal[r] {
			continue
		}
		byReal[r] = true
		uniq = append(uniq, p)
	}
	return uniq
}

// versionIn reads a version from an install's real path: the native
// installer's .../claude/versions/<v> and Homebrew's
// .../Caskroom/claude-code/<v>/claude.
var versionIn = regexp.MustCompile(`(?:/versions/|/Caskroom/claude-code/)(\d+\.\d+\.\d+[^/]*)`)

var semver = regexp.MustCompile(`\d+\.\d+\.\d+`)

// version is an install's version: from its path when that says, else
// from `claude --version`. A quarantined binary isn't run, since it may
// never return.
func (f Finder) version(p string) string {
	real := f.RealPath(p)
	if m := versionIn.FindStringSubmatch(real); m != nil {
		return m[1]
	}
	if f.Quarantined(real) || f.RunVersion == nil {
		return ""
	}
	return semver.FindString(f.RunVersion(p))
}

func describe(p, v string) string {
	if v == "" {
		v = "version unknown"
	}
	return p + " (" + v + ")"
}

// removal is how to remove one install.
func removal(real, p string) string {
	if strings.Contains(real, "/Caskroom/claude-code/") {
		return "brew uninstall --cask claude-code"
	}
	if strings.Contains(real, "/Cellar/") || strings.Contains(real, "/Caskroom/") {
		return "brew uninstall claude-code"
	}
	if strings.Contains(real, "/node_modules/") {
		return "npm uninstall -g @anthropic-ai/claude-code"
	}
	return "rm " + shellQuote(p)
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " '\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Command is p as the first word of a shell command line.
func Command(p string) string { return shellQuote(p) }

func executable(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

const runTimeout = 5 * time.Second

func runVersion(p string) string {
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "--version").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func quarantined(p string) bool {
	if _, err := exec.LookPath("xattr"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "xattr", "-p", "com.apple.quarantine", p).Run() == nil
}

// loginShell asks the person's login shell for claude, as a terminal would
// find it: -l reads the login files, -i the interactive ones (.zshrc is
// where the native installer adds ~/.local/bin).
func loginShell() string {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-lic", "command -v claude")
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
