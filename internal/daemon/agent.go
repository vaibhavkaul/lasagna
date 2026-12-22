package daemon

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// What a work's lead agent may call through Lasagna without Claude Code
// asking. Creating a ticket and opening a PR are seen by other people, and
// moving the work changes where it runs, so Lasagna itself holds them for the user's yes in its UI (Ask): that
// holds in every Claude permission mode, auto included, and Claude asking
// as well would only ask twice.
var allowedTools = []string{
	"mcp__lasagna__work_get",
	"mcp__lasagna__work_set_summary",
	"mcp__lasagna__output_folder",
	"mcp__lasagna__server_add",
	"mcp__lasagna__server_remove",
	"mcp__lasagna__repo_add",
	"mcp__lasagna__ticket_link",
	"mcp__lasagna__attachments_list",
	"mcp__lasagna__link_add",
	"mcp__lasagna__pr_link",
	"mcp__lasagna__work_create",
	"mcp__lasagna__ticket_create",
	"mcp__lasagna__pr_create",
	"mcp__lasagna__work_move",
	"mcp__lasagna__box_read",
	"mcp__lasagna__box_find",
	"mcp__lasagna__box_grep",
	"mcp__lasagna__ask_teammate",
	// brigade's helpers: reading its roster and runs, and waiting on a run.
	// Starting a run is left to Claude's own permission mode.
	"mcp__brigade__agents",
	"mcp__brigade__capacity",
	"mcp__brigade__runs",
	"mcp__brigade__wait",
	"mcp__brigade__next_event",
}

// Settings is what a lead agent is given with --settings: hooks that report
// its status, the guard that keeps its edits out of the main checkouts, and
// the allow/ask rules above. It is loaded on top of the user's own settings
// and changes nothing of theirs.
func Settings(exe string) map[string]any {
	command := func(args string) map[string]any {
		return map[string]any{"type": "command", "command": tmux.Quote(exe) + " hook " + args, "timeout": 5}
	}
	hooks := map[string]any{}
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "Notification", "Stop", "SessionEnd"} {
		hooks[ev] = []map[string]any{{"hooks": []map[string]any{command(ev)}}}
	}
	guard := command("guard")
	// Making a worktree fetches the repo first, which can take a while.
	guard["timeout"] = 60
	hooks["PreToolUse"] = []map[string]any{
		{"matcher": "*", "hooks": []map[string]any{command("PreToolUse")}},
		{"matcher": "Edit|Write|MultiEdit|NotebookEdit|Bash|ExitPlanMode|mcp__lasagna__pr_create|mcp__.*([Aa]tlassian|[Jj]ira).*", "hooks": []map[string]any{guard}},
	}
	// Every finished tool call goes to the daemon, which records the
	// artifacts, wiki pages and docs it published.
	hooks["PostToolUse"] = []map[string]any{{"matcher": "*", "hooks": []map[string]any{command("PostToolUse")}}}
	return map[string]any{
		"hooks": hooks,
		"permissions": map[string]any{
			"allow": allowedTools,
		},
	}
}

// MCPConfig is the --mcp-config of one work's lead agent: Lasagna's own
// tools, served by `lasagna mcp` for that work.
func MCPConfig(exe, workID, socket string) map[string]any {
	return map[string]any{"mcpServers": map[string]any{
		"lasagna": map[string]any{
			"type":    "stdio",
			"command": exe,
			"args":    []string{"mcp"},
			"env":     map[string]string{"LASAGNA_WORK": workID, "LASAGNA_HOOK_SOCKET": socket},
		},
	}}
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFile(path, b, 0o600)
}

// claudeFlags is what a lead agent is started with on top of `claude`: the
// work dir to read from, Lasagna's tools, and the settings. --add-dir and
// --mcp-config each take several values, so each is followed by another
// option and never by the prompt.
func (s *Server) claudeFlags(w api.Work, workdir string) (string, error) {
	var flags []string
	if workdir != "" {
		flags = append(flags, "--add-dir", tmux.Quote(workdir))
	}
	if s.HookSocket == "" {
		return strings.Join(flags, " "), nil
	}
	mcp := filepath.Join(s.StateDir, "mcp", w.ID+".json")
	cfg := MCPConfig(s.Exe, w.ID, s.HookSocket)
	if path, ok := s.helpersFor(w); ok {
		cfg["mcpServers"].(map[string]any)["brigade"] = helpers.MCPServer(path)
	}
	if err := writeJSONFile(mcp, cfg); err != nil {
		return "", err
	}
	settings := filepath.Join(s.StateDir, "claude-settings.json")
	if err := writeJSONFile(settings, Settings(s.Exe)); err != nil {
		return "", err
	}
	flags = append(flags, "--mcp-config", tmux.Quote(mcp), "--settings", tmux.Quote(settings))
	return strings.Join(flags, " "), nil
}

// Repos lists the work dir's repos.
func (s *Server) Repos() []work.RepoRef { return repoRefs(s.config()) }

// CreateTicket creates a ticket in a Jira space and links it to the work.
func (s *Server) CreateTicket(id string, req api.NewTicket) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	space := strings.ToUpper(strings.TrimSpace(req.Space))
	summary := strings.TrimSpace(req.Summary)
	if space == "" || summary == "" {
		return api.Work{}, badRequest("a new ticket needs a space and a summary")
	}
	if _, err := s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	issueType := strings.TrimSpace(req.Type)
	if issueType == "" {
		issueType = s.config().Jira.IssueType
	}
	if issueType == "" {
		issueType = "Task"
	}
	t, err := links.CreateTicket(space, issueType, summary, req.Description)
	if err != nil {
		return api.Work{}, err
	}
	if err := s.Store.AddTicket(id, t); err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// gitWrite finds git commands that change a checkout. Reading (status, log,
// diff) is left alone.
var (
	// ghPRCreate is a PR opened past Lasagna, which the user wouldn't see
	// first.
	ghPRCreate = regexp.MustCompile(`\bgh\s+pr\s+create\b`)
	gitWrite   = regexp.MustCompile(`\bgit\b[^;&|\n]*?\s(commit|push|merge|rebase|reset|cherry-pick|stash|tag|am|apply|checkout\s+-[bB]|switch\s+-[cC]|branch\s+-[dDmM])\b`)
	gitDashC   = regexp.MustCompile(`\bgit\s+-C\s+("[^"]+"|'[^']+'|\S+)`)
	leadCd     = regexp.MustCompile(`^\s*cd\s+("[^"]+"|'[^']+'|\S+)\s*(&&|;)`)
)

// Guard keeps a work's edits out of the work dir's main checkouts, which
// other works and the user share. An edit to a file in one makes this
// work's worktree of that repo (if it has none yet) and is refused with the
// path to use instead; Claude then edits there, through its own
// permissions. Anything else is left to Claude.
func (s *Server) Guard(g api.Guard) (api.GuardDecision, error) {
	w, err := s.Store.Get(g.Work)
	if err != nil {
		return api.GuardDecision{}, err
	}
	cfg := s.config()
	if isJiraCreate(g.Tool, g.Input) {
		// Tickets made with the agent's own Atlassian tools need the user's
		// yes too: the first prompt's ticket, or one approved through
		// ticket_create, each lets one call through.
		if s.takeTicketGrant(w.ID) {
			return api.GuardDecision{}, nil
		}
		return api.GuardDecision{Decision: "deny", Reason: "Ask first: call the lasagna ticket_create tool so the user can approve it."}, nil
	}
	switch g.Tool {
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		p, _ := g.Input["file_path"].(string)
		if p == "" {
			p, _ = g.Input["notebook_path"].(string)
		}
		if p == "" {
			return api.GuardDecision{}, nil
		}
		repo, rel, ok := s.checkoutOf(cfg, abs(p, g.Cwd))
		if !ok {
			return api.GuardDecision{}, nil
		}
		target, err := s.worktreeFor(w, repo)
		if err != nil {
			return api.GuardDecision{}, err
		}
		return api.GuardDecision{Decision: "deny", Reason: fmt.Sprintf(
			"%s is in the main checkout of %s, which is shared. This work's worktree of %s is ready: edit %s instead.",
			p, repo.Name, repo.Name, filepath.Join(target, rel))}, nil
	case workflows.ExitPlanTool:
		// A plan rule gets teammates' takes on the plan; a revise one
		// holds it meanwhile.
		if d, held := s.guardPlan(w, g); held {
			return d, nil
		}
	case workflows.PRCreateTool:
		// A Before-PR rule holds Lasagna's own pr_create too.
		if d, held := s.guardBefore(w, g); held {
			return d, nil
		}
	case "Bash":
		cmd, _ := g.Input["command"].(string)
		if ghPRCreate.MatchString(cmd) {
			if d, held := s.guardBefore(w, g); held {
				return d, nil
			}
			return api.GuardDecision{Decision: "deny", Reason: "Opening a PR goes through Lasagna so the user can approve it first: use the lasagna pr_create tool (repo, title, body) instead of gh pr create."}, nil
		}
		write := gitWrite.MatchString(cmd)
		if write {
			dir := g.Cwd
			if m := gitDashC.FindStringSubmatch(cmd); m != nil {
				dir = abs(unquote(m[1]), g.Cwd)
			} else if m := leadCd.FindStringSubmatch(cmd); m != nil {
				dir = abs(unquote(m[1]), g.Cwd)
			}
			if repo, rel, ok := s.checkoutOf(cfg, dir); ok {
				target, err := s.worktreeFor(w, repo)
				if err != nil {
					return api.GuardDecision{}, err
				}
				return api.GuardDecision{Decision: "deny", Reason: fmt.Sprintf(
					"That git command would change the main checkout of %s, which is shared. Run it in this work's worktree of %s instead: %s",
					repo.Name, repo.Name, filepath.Join(target, rel))}, nil
			}
			// A commit in the work's own worktree: a Before-commit rule
			// may hold it.
			if d, held := s.guardBefore(w, g); held {
				return d, nil
			}
			return api.GuardDecision{}, nil
		}
		return s.routeToBox(w, cfg, g, cmd), nil
	}
	return api.GuardDecision{}, nil
}

// worktreeFor makes sure the work has a worktree of repo and returns it.
func (s *Server) worktreeFor(w api.Work, repo setup.Repo) (string, error) {
	for _, r := range w.Repos {
		if r.Name == repo.Name {
			return r.Worktree, nil
		}
	}
	got, err := s.AddRepo(w.ID, repo.Name)
	if err != nil {
		return "", err
	}
	for _, r := range got.Repos {
		if r.Name == repo.Name {
			return r.Worktree, nil
		}
	}
	return "", fmt.Errorf("no worktree of %s after adding it", repo.Name)
}

// checkoutOf is inCheckout, and learns a main checkout Lasagna hasn't
// seen yet: the first edit in a repo registers it.
func (s *Server) checkoutOf(cfg setup.Config, path string) (setup.Repo, string, bool) {
	if r, rel, ok := inCheckout(cfg, path); ok {
		return r, rel, ok
	}
	root, ok := mainCheckout(path)
	if !ok {
		return setup.Repo{}, "", false
	}
	var repo setup.Repo
	if err := s.updateConfig(true, func(c *setup.Config) error {
		repo = learnRepo(c, root)
		return nil
	}); err != nil {
		return setup.Repo{}, "", false
	}
	return inCheckout(setup.Config{Repos: []setup.Repo{repo}}, path)
}

// mainCheckout finds the main checkout (a .git directory, not a worktree's
// .git file) that holds path. Like the old work dir scan, it skips hidden
// folders, node_modules and the home folder itself.
func mainCheckout(path string) (string, bool) {
	home, _ := os.UserHomeDir()
	for _, part := range strings.Split(filepath.Clean(path), string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") || part == "node_modules" {
			return "", false
		}
	}
	for d := filepath.Clean(path); ; d = filepath.Dir(d) {
		if st, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			if !st.IsDir() || d == home {
				return "", false
			}
			return d, true
		}
		if d == filepath.Dir(d) {
			return "", false
		}
	}
}

// learnRepo adds the checkout at root to the config's repos (once) and
// returns it. A name already used by another checkout gets a number.
func learnRepo(c *setup.Config, root string) setup.Repo {
	taken := map[string]bool{}
	for _, r := range c.Repos {
		if filepath.Clean(r.Path) == root {
			return r
		}
		taken[r.Name] = true
	}
	name := filepath.Base(root)
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s-%d", filepath.Base(root), i)
	}
	r := setup.Repo{Name: name, Path: root}
	c.Repos = append(c.Repos, r)
	return r
}

// inCheckout finds the work dir repo whose main checkout holds path, and
// path relative to it.
func inCheckout(cfg setup.Config, path string) (setup.Repo, string, bool) {
	for _, r := range cfg.Repos {
		root := filepath.Clean(r.Path)
		if path == root {
			return r, ".", true
		}
		if strings.HasPrefix(path, root+string(filepath.Separator)) {
			rel, err := filepath.Rel(root, path)
			if err == nil {
				return r, rel, true
			}
		}
	}
	return setup.Repo{}, "", false
}

func abs(p, cwd string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

func (s *Server) newTicketHandler(w http.ResponseWriter, r *http.Request) {
	var req api.NewTicket
	if !decode(w, r, &req) {
		return
	}
	// This is the agent's way to create a ticket, so the user says yes first.
	wk, err := s.AskedCreateTicket(r.PathValue("id"), req)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) reposHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Repos())
}

func (s *Server) guardHandler(w http.ResponseWriter, r *http.Request) {
	var req api.Guard
	if !decode(w, r, &req) {
		return
	}
	d, err := s.Guard(req)
	reply(w, http.StatusOK, d, err)
}

// isJiraCreate reports whether an MCP tool call creates a Jira issue: a
// tool such as createJiraIssue or jira_create_issue on an Atlassian or
// Jira server, or the Atlassian connector's executeWrite running such an
// operation. Edits, transitions and comments aren't creates.
func isJiraCreate(tool string, input map[string]any) bool {
	t := strings.ToLower(tool)
	if !strings.HasPrefix(t, "mcp__") || !(strings.Contains(t, "atlassian") || strings.Contains(t, "jira")) {
		return false
	}
	op := t[strings.LastIndex(t, "__")+2:]
	if op == "executewrite" || op == "executedestructive" {
		name, _ := input["name"].(string)
		op = strings.ToLower(name)
	}
	return strings.Contains(op, "create") && strings.Contains(op, "issue")
}

// routeToBox sends a heavy command of a work that builds on a box there:
// it's rewritten to `lasagna box exec --work <id> -- '<command>'`, the rest
// of the call (description, background, timeout) kept as it was. A heavy
// line that also needs this Mac stays here, and Claude is told why, so it's
// never a silent surprise.
func (s *Server) routeToBox(w api.Work, cfg setup.Config, g api.Guard, cmd string) api.GuardDecision {
	if w.BuildBox == nil || cmd == "" {
		return api.GuardDecision{}
	}
	var worktrees, extra []string
	for _, r := range w.Repos {
		if r.Worktree != "" {
			worktrees = append(worktrees, r.Worktree)
		}
		for _, cr := range cfg.Repos {
			if cr.Name == r.Name {
				extra = append(extra, cr.BuildBox.Heavy...)
			}
		}
	}
	extra = append(extra, cfg.BuildBox.Heavy...)
	d := boxsync.RouteWith(cmd, g.Cwd, worktrees, boxsync.Rules{Extra: extra, Off: cfg.BuildBox.Off, Docker: w.BuildBox.Docker})
	name := cmp.Or(w.BuildBox.Name, w.BuildBox.ID)
	if !d.Remote {
		if d.Reason != "" {
			s.noteRoute(w.ID, g.ToolUseID, routeNote{Local: d.Reason})
			return api.GuardDecision{Context: fmt.Sprintf("Ran on this Mac, not on build box %s: %s. Split it so the heavy part is its own command to run it on the box.", name, d.Reason)}
		}
		return api.GuardDecision{}
	}
	in := map[string]any{}
	for k, v := range g.Input {
		in[k] = v
	}
	run := cmd
	if d.Command != "" {
		run = d.Command
	}
	in["command"] = "lasagna box exec --work " + w.ID + " -- " + shellQuote(run)
	s.noteRoute(w.ID, g.ToolUseID, routeNote{Box: name})
	return api.GuardDecision{UpdatedInput: in, Context: "This command ran on build box " + name + "; files it wrote are synced back."}
}

func shellQuote(s string) string { return shell.Quote(s) }
