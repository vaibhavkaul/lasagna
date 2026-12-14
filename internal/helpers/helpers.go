// Package helpers finds the other models a work's agent can hand tasks to
// through brigade (github.com/sddamico/brigade): whether brigade and the
// CLIs its agents run in are installed and logged in, and brigade's roster.
// Claude stays each work's lead agent; brigade runs a task on another model
// in that model's own CLI and returns its reply.
package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// The CLIs helpers use: brigade itself, and the harnesses of its built-in
// roster's non-Claude accounts.
const (
	Brigade = "brigade"
	Codex   = "codex"
	Agy     = "agy"
)

// Finder finds the CLIs and asks brigade for its roster. Tests replace
// LookPath, Run, Exec, Executable and Home.
type Finder struct {
	LookPath func(string) (string, error)
	// Run runs a command and returns its standard output.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Exec runs a command in a folder and returns all it printed: an
	// update.
	Exec func(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	// Executable reports whether a file can be run; nil looks at the disk.
	Executable func(string) bool
	Home       string
}

// Default is the Finder for this machine.
func Default() Finder {
	home, _ := os.UserHomeDir()
	return Finder{
		LookPath: exec.LookPath,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
		Exec: execIn,
		Home: home,
	}
}

// Tools reports brigade, Codex CLI and Antigravity's CLI: installed or
// not, and logged in where that is cheap to tell without running them.
func (f Finder) Tools() []api.HelperTool {
	tool := func(name, title string) api.HelperTool {
		t := api.HelperTool{Name: name, Title: title}
		if p, err := f.LookPath(name); err == nil {
			t.Installed, t.Path = true, p
		}
		return t
	}
	brigade := api.HelperTool{Name: Brigade, Title: "brigade"}
	if p := f.BrigadePath(); p != "" {
		brigade.Installed, brigade.Path = true, p
	}
	if brigade.Installed {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		out, err := f.Run(ctx, brigade.Path, "--version")
		cancel()
		if err == nil {
			brigade.Version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "brigade"))
			brigade.Outdated = OlderThan(brigade.Version, MinBrigade)
		}
	}
	codex := tool(Codex, "Codex CLI")
	if codex.Installed {
		// Codex keeps its login in $CODEX_HOME/auth.json.
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = filepath.Join(f.Home, ".codex")
		}
		_, err := os.Stat(filepath.Join(dir, "auth.json"))
		in := err == nil
		codex.LoggedIn = &in
	}
	agy := tool(Agy, "Antigravity CLI")
	return []api.HelperTool{brigade, codex, agy}
}

// Roster asks brigade for its agents (`brigade agents --json`), within a
// few seconds.
func (f Finder) Roster(path string) ([]api.HelperAgent, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := f.Run(ctx, path, "agents", "--json")
	if err != nil {
		return nil, err
	}
	return ParseRoster(out)
}

// ParseRoster reads `brigade agents --json`: {"agents": [{name,
// description, best_for, free, routes: [{harness, product, model, state,
// ...}]}]}. A route's state is brigade's own word (free, full, a limit),
// kept as given.
func ParseRoster(b []byte) ([]api.HelperAgent, error) {
	var report struct {
		Agents []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			BestFor     string `json:"best_for"`
			Free        bool   `json:"free"`
			Benchmark   struct {
				CostPerTask float64 `json:"cost_per_task"`
			} `json:"benchmark"`
			Routes []struct {
				Harness string `json:"harness"`
				Product string `json:"product"`
				Model   string `json:"model"`
				State   string `json:"state"`
				Running int    `json:"running"`
			} `json:"routes"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, err
	}
	out := make([]api.HelperAgent, 0, len(report.Agents))
	for _, a := range report.Agents {
		h := api.HelperAgent{Name: a.Name, Description: a.Description, BestFor: a.BestFor, Free: a.Free,
			CostPerTask: a.Benchmark.CostPerTask}
		if len(a.Routes) > 0 {
			r := a.Routes[0]
			h.Harness, h.Product, h.Model, h.State, h.Running = r.Harness, r.Product, r.Model, r.State, r.Running
		}
		out = append(out, h)
	}
	return out, nil
}

// Allowed is the roster's agents a work may use: those in allowed, or all
// of them when allowed is empty, sorted by name.
func Allowed(roster []api.HelperAgent, allowed []string) []string {
	keep := map[string]bool{}
	for _, a := range allowed {
		keep[strings.TrimSpace(a)] = true
	}
	var names []string
	for _, a := range roster {
		if len(keep) == 0 || keep[a.Name] {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	return names
}

// MCPServer is brigade's MCP server, as an entry of a --mcp-config.
func MCPServer(path string) map[string]any {
	return map[string]any{"type": "stdio", "command": path, "args": []string{"mcp"}}
}

// Instructions is what a work's agent is told about its helpers: who they
// are, and when to hand them a task. names may be empty when the roster
// couldn't be read; the agent then asks brigade.
func Instructions(names []string) string {
	return InstructionsFor(names, nil)
}

// InstructionsFor is Instructions with each helper's description and what
// it is good for, from brigade's roster, so the agent can pick one itself.
func InstructionsFor(names []string, roster []api.HelperAgent) string {
	var b strings.Builder
	b.WriteString("## Other models\n\n")
	b.WriteString("You lead this work, and you can hand tasks to other models with the brigade tools. ")
	b.WriteString("When the user names one of them (\"ask sol\", \"have neon research this\", \"get opus's opinion\"), hand that task to it; they don't need to say how. ")
	b.WriteString("Also use one on your own when it helps: a second opinion, a review of your change, or research that can run while you work.\n\n")
	byName := map[string]api.HelperAgent{}
	for _, a := range roster {
		byName[a.Name] = a
	}
	if len(names) == 0 {
		b.WriteString("The models are the ones brigade's `agents` tool lists.\n\n")
	}
	for _, n := range names {
		a, ok := byName[n]
		line := "- **" + n + "**"
		if ok {
			if a.Description != "" {
				line += " (" + a.Description + ")"
			}
			if a.BestFor != "" {
				line += ": " + a.BestFor
			}
		}
		b.WriteString(line + "\n")
	}
	if len(names) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("To hand a task over, call `run` with the model's name and the whole task, then `wait` for its reply. ")
	b.WriteString("Runs are read-only unless you pass `write`; give a writing run its own `worktree`. ")
	b.WriteString("The rules for this work still hold for what they change, and you check their work before you rely on it.\n")
	return b.String()
}

// toolFor is the CLI a brigade harness runs in; claude needs nothing
// extra, since Lasagna already needs Claude Code.
func toolFor(harness string) string {
	switch harness {
	case "codex":
		return Codex
	case "agy", "antigravity":
		return Agy
	}
	return ""
}

// WithStatus sets each helper's Status from its CLI (installed, signed in)
// and brigade's own state: brigade says "free" for a CLI it can't run, so
// the CLI is checked first.
func WithStatus(roster []api.HelperAgent, tools []api.HelperTool) []api.HelperAgent {
	byName := map[string]api.HelperTool{}
	for _, t := range tools {
		byName[t.Name] = t
	}
	out := make([]api.HelperAgent, len(roster))
	for i, a := range roster {
		a.Status, a.Detail = api.HelperReady, ""
		if name := toolFor(a.Harness); name != "" {
			t := byName[name]
			switch {
			case !t.Installed:
				a.Status = api.HelperNotInstalled
			case t.LoggedIn != nil && !*t.LoggedIn:
				a.Status = api.HelperNotSignedIn
			}
		}
		if a.Status == api.HelperReady && !a.Free {
			if a.State == "full" || a.State == "busy" {
				a.Status = api.HelperBusy
			} else {
				a.Status, a.Detail = api.HelperLimited, a.State
			}
		}
		if a.Status == api.HelperReady && a.Running > 0 {
			a.Detail = fmt.Sprintf("%d running", a.Running)
		}
		out[i] = a
	}
	return out
}

// MinBrigade is the oldest brigade Lasagna works with: older ones don't
// offer Antigravity's models.
const MinBrigade = "0.18.0"

// OlderThan reports whether version a (like "0.15.0") is older than b. An
// unreadable version isn't called older.
func OlderThan(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			if _, err := fmt.Sscanf(pa[i], "%d", &x); err != nil {
				return false
			}
		}
		fmt.Sscanf(pb[i], "%d", &y)
		if x != y {
			return x < y
		}
	}
	return false
}
