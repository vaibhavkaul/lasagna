package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/agents/agy"
	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Claude's configuration includes daemon-owned worktrees, helpers and trust.
type claudeDriver struct{ server *Server }

func (claudeDriver) Info() agents.Info {
	return agents.Info{ID: agents.Claude, Name: "Claude Code", InstructionsFile: "CLAUDE.md", Capabilities: agents.Capabilities{
		Chat: true, StructuredApprovals: true, ActivityHooks: true, AutomaticTyping: true, Workflows: true, BuildBox: true, Brigade: true, WorktreeGuard: true,
	}}
}

func (claudeDriver) Discover(ctx context.Context) agents.Discovery {
	return agents.DiscoverCLI(ctx, claudebin.Path())
}

func (d claudeDriver) Launch(_ context.Context, l agents.LaunchContext) (agents.Command, error) {
	s := d.server
	w, err := s.Store.Get(l.WorkID)
	if err != nil {
		return agents.Command{}, err
	}
	dir := expandHome(s.config().Workdir)
	if w.Plain {
		dir = ""
	}
	flags, err := s.claudeFlags(w, dir, l.TerminalMode)
	if err != nil {
		return agents.Command{}, err
	}
	cmd := agents.Command{Executable: claudebin.Path(), Args: flags, Env: l.Environment()}
	if dir != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1")
	}
	if strings.TrimSpace(l.Prompt) != "" {
		if strings.HasPrefix(l.Prompt, "-") {
			l.Prompt = " " + l.Prompt
		}
		cmd.Args = append(cmd.Args, l.Prompt)
	}
	path := s.ClaudeConfig
	if path == "" {
		path = work.ClaudeConfigPath()
	}
	if l.TrustedFolder != "" {
		if err := work.PreTrust(path, l.TrustedFolder); err != nil {
			return agents.Command{}, fmt.Errorf("pre-trusting %s for Claude: %w", w.Folder, err)
		}
	}
	return cmd, nil
}

func (d claudeDriver) Resume(ctx context.Context, l agents.LaunchContext, id string) (agents.Command, error) {
	if id == "" {
		return agents.Command{}, agents.ErrConversationIDRequired
	}
	l.Prompt = ""
	cmd, err := d.Launch(ctx, l)
	cmd.Args = append([]string{"--resume", id}, cmd.Args...)
	return cmd, err
}

func (s *Server) leadDrivers() *agents.Registry {
	r, err := agents.NewRegistry(claudeDriver{s}, codex.Driver{}, muse.Driver{}, agy.Driver{})
	if err != nil {
		panic(err)
	}
	return r
}

func terminalAgent(id string) bool {
	return id != "" && id != "claude" && agents.ID(id).Valid()
}

func agentPath(id string) (string, error) {
	name := id
	if name == "claude" {
		name = claudebin.Path()
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", badRequestf("%s is not installed on this machine", id)
	}
	return path, nil
}

// Resolve once, before any external side effects. A child defaults to its
// parent's lead. Raw commands are a local escape hatch with legacy semantics.
func (s *Server) chooseAgent(req api.CreateWork, def string) (string, error) {
	if req.Command != "" {
		if req.Agent != "" {
			return "", badRequest("choose either an agent or a custom command")
		}
		return "claude", nil
	}
	id := req.Agent
	if id == "" && req.ParentID != "" {
		p, err := s.Store.Get(req.ParentID)
		if err != nil {
			return "", err
		}
		id = p.Agent
	}
	if id == "" {
		id = def
	}
	if id == "" {
		id = "claude"
	}
	if _, ok := s.leadDrivers().Get(agents.ID(id)); !ok {
		return "", badRequestf("unknown lead agent %q", id)
	}
	if terminalAgent(id) {
		if req.PlanMode || req.Pair != "" || (req.BuildBox != nil && req.BuildBox.ID != "") {
			return "", badRequestf("%s uses native terminal controls and does not support Lasagna plan mode, pairing or build boxes", id)
		}
		if req.JiraSpace != "" && s.config().JiraVia() == setup.JiraConnector {
			return "", badRequest("Jira ticket creation through the Claude connector requires Claude")
		}
	}
	if req.Agent != "" || def != "" || terminalAgent(id) || s.ClaudeCheck != nil {
		if _, err := agentPath(id); err != nil {
			return "", err
		}
	}
	return id, nil
}

// Only trust an exact work directory under this daemon's state. A legacy
// output directory, a sibling, or a symlink replacing work/ or the work
// itself must never turn a user-selected project into a trusted workspace.
func (s *Server) trustedFolder(w api.Work) string {
	if s.StateDir == "" || w.ID == "" || w.ID == "." || w.ID == ".." || filepath.Base(w.ID) != w.ID ||
		w.Folder != filepath.Join(s.StateDir, "work", w.ID) || w.Folder == w.Output {
		return ""
	}
	state, err := filepath.EvalSymlinks(s.StateDir)
	if err != nil || !filepath.IsAbs(state) {
		return ""
	}
	canonical := filepath.Join(state, "work", w.ID)
	real, err := filepath.EvalSymlinks(w.Folder)
	if err != nil || canonical != real {
		return ""
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return ""
	}
	return canonical
}

func (s *Server) leadCommand(w api.Work, legacy, prompt, mode string) (string, []string, error) {
	if !terminalAgent(w.Agent) && !isClaude(legacy) {
		return legacy, []string{agents.WorkEnv + "=" + w.ID, agents.HookSocketEnv + "=" + s.HookSocket}, nil
	}
	d, ok := s.leadDrivers().Get(agents.ID(w.Agent))
	if !ok {
		return "", nil, badRequestf("unknown lead agent %q", w.Agent)
	}
	exe := s.Exe
	if exe == "" {
		exe, _ = os.Executable()
	}
	l := agents.LaunchContext{TerminalMode: mode, TrustedFolder: s.trustedFolder(w), WorkID: w.ID, Folder: w.Folder, Prompt: prompt, LasagnaExecutable: exe, HookSocket: s.HookSocket, LaunchID: rand.Text()}
	// Use the same physical path for agent configuration and trust even
	// when the state directory itself is reached through a symlink.
	if l.TrustedFolder != "" {
		l.Folder = l.TrustedFolder
	}
	var cmd agents.Command
	var err error
	if terminalAgent(w.Agent) {
		l.Executable, err = agentPath(w.Agent)
		if err != nil {
			return "", nil, err
		}
	}
	if w.AgentSessionID != "" {
		cmd, err = d.Resume(context.Background(), l, w.AgentSessionID)
	} else {
		cmd, err = d.Launch(context.Background(), l)
	}
	if err != nil {
		return "", nil, err
	}
	if cmd.Executable == "" {
		return "", nil, errors.New("missing lead executable")
	}
	command := shell.QuoteIfNeeded(cmd.Executable)
	if w.Agent == "claude" && legacy != "claude" {
		command = claudeCommand(legacy)
	}
	for _, arg := range cmd.Args {
		command += " " + shell.Quote(arg)
	}
	if w.Agent == string(agents.Codex) {
		// Recovery inspects writable rollout files owned by the tmux pane PID.
		command = "exec " + command
	}
	if w.Agent == string(agents.Muse) && runtime.GOOS == "darwin" {
		command = museZshCommand(w.Folder, command)
	}
	if err := s.Store.BeginAgentLaunch(w.ID, l.LaunchID); err != nil {
		return "", nil, err
	}
	return command, cmd.Env, nil
}

func museZshCommand(folder, command string) string {
	zsh := os.Getenv("SHELL")
	if zsh == "" {
		zsh = "/bin/zsh"
	}
	if !filepath.IsAbs(zsh) || filepath.Base(zsh) != "zsh" {
		return command
	}
	// A GUI-started tmux lacks the interactive shell's environment, which
	// Muse may need to expand variables in its user MCP configuration.
	// Run startup files from home, then enter the work without chpwd hooks.
	return "cd && exec " + shell.QuoteIfNeeded(zsh) +
		` -lic 'builtin cd -q -- "$1" && shift && exec -- "$@"' lasagna-muse ` +
		shell.Quote(folder) + " " + command
}

// Each native CLI uses different field names. Never treat a nested agent's
// event as the lead, and never feed native events to Claude's chat machinery.
func (s *Server) recordLead(h api.Hook, agent string) error {
	if !agents.ID(agent).Valid() || h.LaunchID == "" {
		return nil
	}
	value := func(k string) string { v, _ := h.Payload[k].(string); return v }
	id := value("session_id")
	if agent == "agy" {
		id = value("conversationId")
		if root := value("rootConversationId"); root != "" && root != id {
			return nil
		}
	}
	if value("agent_id") != "" || !nativeID.MatchString(id) {
		return nil
	}
	changed, err := s.Store.RecordLead(h.Work, agent, h.LaunchID, id, agent == "claude" && value("source") == "clear")
	if err == nil && changed && hasNativeChat(agent) {
		if w, err := s.Store.Get(h.Work); err == nil {
			s.publish("updated", w)
		}
	}
	return err
}

var nativeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
