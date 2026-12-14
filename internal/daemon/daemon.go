// Package daemon is the node daemon: it owns the works on one machine (a
// folder with a worktree per repo, and a tmux session for the lead agent)
// and serves them over HTTP and WebSockets.
package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/creack/pty"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/update"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// Server is one node's daemon.
type Server struct {
	Tmux  tmux.Tmux
	Token string
	Store *store.Store
	// StateDir holds the works, the config and the generated Claude settings.
	StateDir string
	// Exe is the lasagna binary Claude's hooks run (`<Exe> hook <event>`).
	Exe string
	// HookSocket is the unix socket hooks post to. Empty means agents are
	// started without hooks.
	HookSocket string
	// RailCommand and WorkpaneCommand, when set, are the shell commands of
	// the narrow panes left and right of every work's agent. Empty means no
	// pane (tests, remote-only nodes).
	RailCommand     string
	WorkpaneCommand string
	// AttachCommand is the shell command that streams another machine's
	// work's agent pane into a pane here, given its id. Empty means this
	// daemon doesn't show other machines' works in tmux.
	AttachCommand string
	// Version is the daemon's own version, compared with the latest
	// release for the rail's update hint.
	Version string
	// WelcomeCommand is the shell command beside the rail in the home
	// session, the screen a UI shows when there is no work. Empty means a
	// plain shell.
	WelcomeCommand string
	// PaneEnv is extra NAME=value environment for every pane.
	PaneEnv []string
	// ClaudeConfig is Claude Code's ~/.claude.json, where work folders are
	// pre-trusted. Empty means the real one.
	ClaudeConfig string
	// ApprovalTimeout is how long an agent's request waits for the user's
	// yes or no. Zero means ten minutes.
	ApprovalTimeout time.Duration
	// Addr is the daemon's own listener (host:port), for the web UI's
	// local link and the default port of its network listener.
	Addr string
	// WebBind is the address the network listener binds; empty means
	// every interface. Tests bind the loopback address.
	WebBind string
	// NetworkIP finds the address other devices reach this machine at,
	// when the config names no web.host; nil means PrimaryIP. Tests
	// replace it.
	NetworkIP func() (string, error)
	// InviteTTL is how long a node invite code works; zero means ten
	// minutes.
	InviteTTL time.Duration
	// ReconnectMin and ReconnectMax bound the wait between a joined node's
	// tries to reach its main; zero means one and thirty seconds.
	ReconnectMin, ReconnectMax time.Duration
	// LoginCheck lists this machine's logins that have run out, for its
	// main; nil checks Claude Code and gh. LoginEvery is how often, while
	// joined; zero means ten minutes.
	LoginCheck func() []string
	LoginEvery time.Duration

	// web is the web UI's network listener, under wmu.
	wmu sync.Mutex
	web webHost

	// fits are the web viewers fitting each session's window, under fmu.
	fmu  sync.Mutex
	fits map[string]map[*paneView]struct{}

	// approvals are the requests waiting for the user, by id.
	amu       sync.Mutex
	approvals map[string]*pendingApproval
	aseq      int
	// grants are approved Jira creates a work's agent may still make with
	// its own tools, by work id, as expiry times.
	grants map[string][]time.Time

	mu       sync.Mutex
	subs     map[chan api.Event]struct{}
	setup    sync.Once
	kick     chan struct{}
	kickInit sync.Once
	// changing serializes changes to works, so two add-repos can't race.
	changing sync.Mutex
	// held is the agent command of each work made with Hold and not started
	// yet; queued is what to type into each agent once it is idle.
	held   map[string]string
	queued map[string][]string
	// TypeInto types text and Enter into a work's agent pane. Nil means
	// tmux send-keys; tests replace it.
	TypeInto func(w api.Work, text string) error
	// ClaudeCheck finds the Claude Code agents launch and checks its
	// install (claudebin). Nil (tests) launches plain claude.
	ClaudeCheck func() api.ClaudeInstall
	// StartStalled reports whether a starting agent's pane is stuck; nil
	// means blank and using no CPU. Tests replace it.
	StartStalled func(pane string) bool
}

// Handler returns the daemon's HTTP routes behind the bearer token.
func (s *Server) Handler() http.Handler { return s.routes(s.auth) }

// LocalHandler is the same routes without the token, for the unix socket in
// the state dir: only this user can reach it.
func (s *Server) LocalHandler() http.Handler {
	return s.routes(func(h http.HandlerFunc) http.HandlerFunc { return h })
}

func (s *Server) routes(guard func(http.HandlerFunc) http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	s.webRoutes(mux, guard)
	s.workflowRoutes(mux, guard)
	s.teammateRoutes(mux, guard)
	s.pairRoutes(mux, guard)
	s.planRoutes(mux, guard)
	s.updateRoutes(mux, guard)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "socket": s.Tmux.Socket,
			"version": s.Version, "latest_version": s.LatestVersion(),
			"update_notice": s.UpdateNotice()})
	})
	mux.HandleFunc("GET /works", guard(s.listHandler))
	mux.HandleFunc("POST /works", guard(s.createHandler))
	mux.HandleFunc("GET /works/{id}", guard(s.getHandler))
	mux.HandleFunc("PATCH /works/{id}", guard(s.remoteOr(answerWork, s.patchHandler)))
	mux.HandleFunc("DELETE /works/{id}", guard(s.deleteHandler))
	mux.HandleFunc("POST /works/{id}/complete", guard(s.remoteOr(answerWork, s.completeHandler)))
	mux.HandleFunc("GET /works/{id}/unsaved", guard(s.remoteOr(answerRaw, s.unsavedHandler)))
	mux.HandleFunc("GET /works/{id}/commands", guard(s.remoteOr(answerRaw, s.commandsHandler)))
	mux.HandleFunc("POST /works/{id}/repos", guard(s.remoteOr(answerWork, s.addRepoHandler)))
	mux.HandleFunc("POST /works/{id}/tickets", guard(s.remoteOr(answerWork, s.linkTicketHandler)))
	mux.HandleFunc("POST /works/{id}/tickets/new", guard(s.newTicketHandler))
	mux.HandleFunc("POST /works/{id}/prs", guard(s.openPRHandler))
	mux.HandleFunc("POST /works/{id}/box/prepare", guard(s.boxPrepareHandler))
	mux.HandleFunc("POST /works/{id}/box/done", guard(s.boxDoneHandler))
	mux.HandleFunc("GET /works/{id}/box/progress", guard(s.boxProgressHandler))
	mux.HandleFunc("POST /works/{id}/box/look", guard(s.boxLookHandler))
	mux.HandleFunc("GET /works/{id}/approvals", guard(s.remoteOr(answerApprovals, s.approvalsHandler)))
	mux.HandleFunc("GET /works/{id}/chat", guard(s.remoteOr(answerChat, s.chatHandler)))
	mux.HandleFunc("GET /works/{id}/prompt", guard(s.remoteOr(answerRaw, s.promptHandler)))
	mux.HandleFunc("GET /works/{id}/mode", guard(s.remoteOr(answerRaw, s.modeHandler)))
	mux.HandleFunc("GET /works/{id}/diff", guard(s.remoteOr(answerRaw, s.diffHandler)))
	mux.HandleFunc("POST /works/{id}/prompt", guard(s.remoteOr(answerRaw, s.answerHandler)))
	mux.HandleFunc("POST /approvals/{id}", guard(s.remoteOr(answerRaw, s.decideHandler)))
	mux.HandleFunc("GET /repos", guard(s.reposHandler))
	mux.HandleFunc("POST /guard", guard(s.guardHandler))
	mux.HandleFunc("POST /works/{id}/start", guard(s.remoteOr(answerWork, s.startHandler)))
	mux.HandleFunc("POST /works/{id}/resume", guard(s.remoteOr(answerWork, s.resumeHandler)))
	mux.HandleFunc("POST /works/{id}/attachments", guard(s.remoteOr(answerRaw, s.attachmentHandler)))
	mux.HandleFunc("GET /works/{id}/attachments/{n}", guard(s.remoteOr(answerRaw, s.attachmentFileHandler)))
	mux.HandleFunc("POST /works/{id}/links", guard(s.remoteOr(answerWork, s.addLinkHandler)))
	mux.HandleFunc("POST /works/{id}/linked-prs", guard(s.remoteOr(answerWork, s.linkPRHandler)))
	mux.HandleFunc("DELETE /works/{id}/linked-prs", guard(s.remoteOr(answerWork, s.unlinkPRHandler)))
	mux.HandleFunc("DELETE /works/{id}/links/{n}", guard(s.remoteOr(answerWork, s.deleteLinkHandler)))
	mux.HandleFunc("POST /works/{id}/mirror", guard(s.mirrorHandler))
	mux.HandleFunc("POST /hooks", guard(s.hookHandler))
	mux.HandleFunc("GET /events", guard(s.eventsHandler))
	mux.HandleFunc("GET /works/{id}/attach", guard(s.attachHandler))
	mux.HandleFunc("GET /view/{id}", guard(s.viewHandler))
	// Other machines join and connect with their own proof (an invite
	// code, a node token), not the daemon's token.
	mux.HandleFunc("POST /nodes/join", s.joinHandler)
	mux.HandleFunc("GET /nodes/connect", s.connectHandler)
	mux.HandleFunc("GET /nodes", guard(s.nodesHandler))
	mux.HandleFunc("GET /machine", guard(s.machineHandler))
	mux.HandleFunc("GET /machines", guard(s.machinesHandler))
	mux.HandleFunc("GET /machines/scan", guard(s.scanHandler))
	mux.HandleFunc("GET /machines/name", guard(s.machineNameHandler))
	mux.HandleFunc("POST /machines/cloud/{provider}/{id}/setup", guard(s.rerunHandler))
	mux.HandleFunc("POST /machines/new", guard(s.newMachineHandler))
	mux.HandleFunc("POST /machines/cloud/{provider}/{id}/start", guard(s.cloudActionHandler("start")))
	mux.HandleFunc("POST /machines/cloud/{provider}/{id}/stop", guard(s.cloudActionHandler("stop")))
	mux.HandleFunc("DELETE /machines/cloud/{provider}/{id}", guard(s.cloudActionHandler("delete")))
	mux.HandleFunc("POST /machines/cloud/{provider}/{id}/resize", guard(s.resizeHandler))
	mux.HandleFunc("GET /build-box/commands", guard(s.boxCommandsHandler))
	mux.HandleFunc("POST /build-box/commands", guard(s.setBoxCommandsHandler))
	mux.HandleFunc("GET /providers", guard(s.providersHandler))
	mux.HandleFunc("POST /providers/{name}", guard(s.setProviderHandler))
	mux.HandleFunc("DELETE /providers/{name}", guard(s.removeProviderHandler))
	mux.HandleFunc("GET /appearance", guard(s.appearanceHandler))
	mux.HandleFunc("PUT /appearance", guard(s.setAppearanceHandler))
	mux.HandleFunc("GET /helpers", guard(s.helpersHandler))
	mux.HandleFunc("POST /helpers", guard(s.setHelpersHandler))
	s.brigadeRoutes(mux, guard)
	mux.HandleFunc("POST /nodes/invite", guard(s.inviteHandler))
	mux.HandleFunc("DELETE /nodes/{id}", guard(s.removeNodeHandler))
	mux.HandleFunc("POST /nodes/{id}/update", guard(s.updateNodeHandler))
	mux.HandleFunc("POST /nodes/update-all", guard(s.updateNodesHandler))
	mux.HandleFunc("POST /works/{id}/move", guard(s.moveHandler))
	mux.HandleFunc("POST /works/{id}/move/check", guard(s.moveCheckHandler))
	mux.HandleFunc("GET /remote", guard(s.remoteHandler))
	mux.HandleFunc("POST /remote", guard(s.joinMainHandler))
	mux.HandleFunc("DELETE /remote", guard(s.leaveMainHandler))
	mux.HandleFunc("POST /home", guard(func(w http.ResponseWriter, _ *http.Request) {
		if err := s.EnsureHome(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"session": HomeSession})
	}))
	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// A browser signed in to the web UI carries a session cookie.
		if s.webSignedIn(r) {
			next(w, r)
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got == "" {
			got = r.URL.Query().Get("token")
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// Watch marks works whose tmux session has gone as ended, and runs until
// ctx ends.
// Reap marks works whose session is gone as ended, once.
func (s *Server) Reap() { s.reap() }

func (s *Server) Watch(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		s.reap()
		s.watchStarts(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Works lists the node's works.
func (s *Server) Works() ([]api.Work, error) {
	// Under amu, each work's status and its approvals are read together.
	s.amu.Lock()
	defer s.amu.Unlock()
	works, err := s.Store.List()
	for i := range works {
		works[i].Approvals = s.pendingLocked(works[i].ID)
		s.wfDecorate(&works[i])
		s.pairDecorate(&works[i])
	}
	return works, err
}

func (s *Server) config() setup.Config {
	cfg, _ := setup.Load(s.StateDir)
	return cfg
}

// isClaude reports whether command starts Claude Code, which then gets the
// hooks that report its status and a pre-trusted folder.
func isClaude(command string) bool {
	f := strings.Fields(command)
	return len(f) > 0 && filepath.Base(f[0]) == "claude"
}

// Create starts a new piece of work: it links the tickets named in the
// summary (or creates one in req.JiraSpace when none is named), makes the
// folder and its CLAUDE.md, and starts the lead agent there. A work starts
// with no repos; the agent adds them as it needs them.
func (s *Server) Create(req api.CreateWork) (api.Work, error) {
	return s.create(req, nil)
}

// create is Create; tickets, when given, are the work's tickets as they
// are, without looking its summary's keys up (a work moved from another
// machine brings its own).
func (s *Server) create(req api.CreateWork, preset []api.Ticket) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		return api.Work{}, errors.New("a work needs a summary")
	}
	if req.ParentID != "" {
		if _, err := s.Store.Get(req.ParentID); err != nil {
			return api.Work{}, fmt.Errorf("parent work %s: %w", req.ParentID, err)
		}
	}
	cfg := s.config()
	var mate api.Teammate
	if req.Pair != "" {
		if cfg.Remote.Main != "" {
			return api.Work{}, errPairHere
		}
		var err error
		if mate, err = s.pairMate(req.Pair); err != nil {
			return api.Work{}, fmt.Errorf("pairing with %s: %w", req.Pair, err)
		}
	}

	var tickets []api.Ticket
	var refreshErr, ticketSpace string
	via := cfg.JiraVia()
	if preset != nil {
		tickets = preset
	} else if keys := work.Keys(summary); len(keys) > 0 {
		// Only acli can look keys up; without it the agent fills in their
		// details with ticket_link.
		found := map[string]api.Ticket{}
		if via == setup.JiraACLI {
			var err error
			found, err = links.Tickets(keys)
			switch {
			case errors.Is(err, links.ErrNotFound):
				return api.Work{}, err
			case err != nil:
				// Jira can't be asked right now: link the keys anyway and say
				// why their details are missing.
				refreshErr = err.Error()
			}
		}
		for _, k := range keys {
			t := found[k]
			t.Key, t.How = k, api.TicketLinked
			tickets = append(tickets, t)
		}
	} else if space := strings.ToUpper(strings.TrimSpace(req.JiraSpace)); space != "" && via == setup.JiraNone {
		return api.Work{}, errNoJira
	} else if space != "" && via == setup.JiraConnector {
		// The agent makes the ticket with Claude's Atlassian connector: its
		// first prompt asks it to, and the work holds a grant for it.
		ticketSpace = space
	} else if space != "" {
		issueType := cfg.Jira.IssueType
		if issueType == "" {
			issueType = "Task"
		}
		t, err := links.CreateTicket(space, issueType, summary, "")
		if err != nil {
			return api.Work{}, err
		}
		tickets = append(tickets, t)
	}

	id := work.NewID()
	for {
		if _, err := s.Store.Get(id); errors.Is(err, store.ErrNotFound) {
			break
		}
		id = work.NewID()
	}
	folder := filepath.Join(s.StateDir, "work", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return api.Work{}, err
	}
	command := req.Command
	if command == "" {
		command = "claude"
	}
	if req.PlanMode && isClaude(command) {
		command += " " + planModeFlag
	}
	status := api.StatusRunning
	if isClaude(command) && s.HookSocket != "" {
		status = api.StatusStarting
	}
	if req.Queue {
		status = api.StatusQueued
	}
	w, err := s.Store.Insert(api.Work{ID: id, Summary: summary, Folder: folder, Session: id, Status: status,
		ParentID: req.ParentID, Handoff: strings.TrimSpace(req.Handoff), TicketSpace: ticketSpace})
	if err != nil {
		return api.Work{}, err
	}
	for _, t := range tickets {
		if err := s.Store.AddTicket(id, t); err != nil {
			return api.Work{}, err
		}
	}
	if refreshErr != "" {
		_, _ = s.Store.SetError(id, refreshErr)
	}
	if w, err = s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	if err := work.WriteClaudeMD(w); err != nil {
		return api.Work{}, err
	}
	if mate.Login != "" {
		// Before the agent starts, so its CLAUDE.md says who pairs.
		if err := s.setPair(w, mate, ""); err != nil {
			return api.Work{}, err
		}
	}
	if isClaude(command) {
		if err := s.setUpHelpers(w, req.Helpers); err != nil {
			return api.Work{}, err
		}
	}
	if req.BuildBox != nil && req.BuildBox.ID != "" {
		if w, err = s.SetBuildBox(id, req.BuildBox); err != nil {
			return api.Work{}, err
		}
	}
	switch {
	case req.Queue:
		// Started later, from its card.
		if req.PlanMode && isClaude(command) {
			s.rememberPlanMode(id)
		}
	case req.Hold:
		s.mu.Lock()
		if s.held == nil {
			s.held = map[string]string{}
		}
		s.held[id] = command
		s.mu.Unlock()
	default:
		if err := s.start(w, command, s.firstPrompt(w)); err != nil {
			s.abandon(w)
			return api.Work{}, err
		}
	}
	s.publish("created", w)
	s.Refresh()
	return w, nil
}

// planModeFlag starts Claude Code in plan mode.
const planModeFlag = "--permission-mode plan"

// planModeFile marks a queued work that starts in plan mode.
func (s *Server) planModeFile(id string) string {
	return filepath.Join(s.StateDir, "plan-mode", id)
}

func (s *Server) rememberPlanMode(id string) {
	_ = os.MkdirAll(filepath.Dir(s.planModeFile(id)), 0o700)
	_ = os.WriteFile(s.planModeFile(id), nil, 0o600)
}

// takePlanMode says whether a queued work starts in plan mode, and
// forgets it.
func (s *Server) takePlanMode(id string) bool {
	return os.Remove(s.planModeFile(id)) == nil
}

// abandon undoes a work whose agent could not start.
func (s *Server) abandon(w api.Work) {
	_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
	_ = s.Store.Delete(w.ID)
	_ = os.RemoveAll(w.Folder)
	s.mu.Lock()
	s.broadcast(api.Event{Type: "removed", ID: w.ID})
	s.mu.Unlock()
}

// Start starts the agent of a work made with Hold, asking it first about
// the summary and the images uploaded since. Starting a started work does
// nothing.
func (s *Server) Start(id string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	command, ok := s.held[id]
	delete(s.held, id)
	s.mu.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	queued := w.Status == api.StatusQueued
	if !ok && !queued {
		return w, nil
	}
	if queued {
		// A queued work waits through daemon restarts, so its agent is
		// always Claude.
		command = "claude"
		if s.takePlanMode(id) {
			command += " " + planModeFlag
		}
		status := api.StatusRunning
		if s.HookSocket != "" {
			status = api.StatusStarting
		}
		if err := s.setStatus(id, status, ""); err != nil {
			return w, err
		}
	}
	if err := s.start(w, command, s.firstPrompt(w)); err != nil {
		if queued {
			// Keep it queued, so it can be started again.
			_ = s.setStatus(id, api.StatusQueued, "")
			return api.Work{}, err
		}
		s.abandon(w)
		return api.Work{}, err
	}
	w, err = s.Store.Get(id)
	if err == nil {
		s.publish("updated", w)
	}
	return w, err
}

// Resume restarts the agent of a work whose agent ended, in the work's
// folder with the same settings. It carries on the last conversation there
// when Claude kept one, and otherwise starts afresh with the first prompt.
func (s *Server) Resume(id string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	if w.Status != api.StatusEnded {
		return w, fmt.Errorf("work %s is %s, not ended", id, w.Status)
	}
	// An ended agent's session is normally gone; make sure.
	_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
	command, prompt := "claude", s.firstPrompt(w)
	if HasConversation(w.Folder) {
		command, prompt = "claude --continue", ""
	}
	status := api.StatusRunning
	if s.HookSocket != "" {
		status = api.StatusStarting
	}
	if err := s.setStatus(id, status, ""); err != nil {
		return w, err
	}
	if err := s.start(w, command, prompt); err != nil {
		_ = s.setStatus(id, api.StatusEnded, "")
		return api.Work{}, err
	}
	w, err = s.Store.Get(id)
	if err == nil {
		s.publish("updated", w)
	}
	return w, err
}

// HasConversation reports whether Claude kept a conversation for a folder:
// a transcript in ~/.claude/projects/<the folder's path, with every
// character but letters, digits and "-" turned into "-">.
func HasConversation(folder string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	folders := []string{folder}
	if real, err := filepath.EvalSymlinks(folder); err == nil && real != folder {
		folders = append(folders, real) // Claude names it by its real path
	}
	for _, f := range folders {
		name := nonWord.ReplaceAllString(f, "-")
		if found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", name, "*.jsonl")); len(found) > 0 {
			return true
		}
	}
	return false
}

var nonWord = regexp.MustCompile(`[^A-Za-z0-9-]`)

// firstPrompt is what a work's agent is first asked: its summary, and for
// a work spun off from another, that work and its handoff.
func (s *Server) firstPrompt(w api.Work) string {
	parent := ""
	if w.ParentID != "" {
		if p, err := s.Store.Get(w.ParentID); err == nil {
			parent = p.Summary
		}
	}
	return work.FirstPromptFrom(w, parent)
}

// CreateWork makes a work and, when it is spun off from another, copies
// the parent's images it names. A work that copies images and isn't queued
// is started only once they are in, so its first prompt names them.
func (s *Server) CreateWork(req api.CreateWork) (api.Work, error) {
	start := false
	if len(req.CopyAttachments) > 0 && !req.Queue && !req.Hold {
		req.Hold, start = true, true
	}
	w, err := s.Create(req)
	if err != nil || len(req.CopyAttachments) == 0 {
		return w, err
	}
	parent, err := s.Store.Get(req.ParentID)
	if err != nil {
		return w, err
	}
	for _, name := range req.CopyAttachments {
		found := false
		for _, a := range parent.Attachments {
			if a.Name != name && filepath.Base(a.Path) != name {
				continue
			}
			found = true
			data, err := os.ReadFile(filepath.Join(parent.Folder, a.Path))
			if err != nil {
				return w, err
			}
			if _, err := s.AddAttachment(w.ID, a.Name, data); err != nil {
				return w, err
			}
		}
		if !found {
			return w, fmt.Errorf("work %s has no attachment %q", parent.ID, name)
		}
	}
	if start {
		return s.Start(w.ID)
	}
	return s.Store.Get(w.ID)
}

// AddAttachment saves an image in the work's folder and lists it in its
// CLAUDE.md. A running agent is told about it once it is idle; a held one
// finds it in its first prompt.
func (s *Server) AddAttachment(id, name string, data []byte) (api.Attachment, error) {
	if err := attach.Check(data); err != nil {
		return api.Attachment{}, err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Attachment{}, err
	}
	n, err := s.Store.NextAttachment(id)
	if err != nil {
		return api.Attachment{}, err
	}
	rel := filepath.Join("attachments", attach.FileName(n, name, data))
	if err := os.MkdirAll(filepath.Join(w.Folder, "attachments"), 0o755); err != nil {
		return api.Attachment{}, err
	}
	if err := os.WriteFile(filepath.Join(w.Folder, rel), data, 0o644); err != nil {
		return api.Attachment{}, err
	}
	if name == "" {
		name = filepath.Base(rel)
	}
	a := api.Attachment{N: n, Name: name, Path: rel, Size: int64(len(data))}
	if err := s.Store.AddAttachment(id, a); err != nil {
		return api.Attachment{}, err
	}
	if _, err := s.changed(id); err != nil {
		return api.Attachment{}, err
	}
	s.mu.Lock()
	_, held := s.held[id]
	held = held || w.Status == api.StatusQueued
	s.mu.Unlock()
	if !held {
		s.tell(id, work.AttachedMessage(a))
	}
	return a, nil
}

// tell types msg into a work's agent now if it is waiting for a prompt, or
// queues it for the next time it is. An agent asking for permission is not
// idle: typing then would answer its question.
func (s *Server) tell(id, msg string) {
	w, err := s.Store.Get(id)
	if err != nil {
		return
	}
	if w.Status == api.StatusIdle || w.Status == api.StatusRunning {
		if s.typeInto(w, msg) == nil {
			return
		}
	}
	s.mu.Lock()
	if s.queued == nil {
		s.queued = map[string][]string{}
	}
	s.queued[id] = append(s.queued[id], msg)
	s.mu.Unlock()
}

// flush types what was queued for a work that has just become idle.
func (s *Server) flush(id string) {
	s.mu.Lock()
	msgs := s.queued[id]
	delete(s.queued, id)
	s.mu.Unlock()
	if len(msgs) == 0 {
		return
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return
	}
	_ = s.typeInto(w, strings.Join(msgs, "\n"))
}

func (s *Server) typeInto(w api.Work, text string) error {
	if s.TypeInto != nil {
		return s.TypeInto(w, text)
	}
	target, err := s.Tmux.Run("show-options", "-v", "-t", "="+w.Session+":", "@lasagna_agent")
	target = strings.TrimSpace(target)
	if err != nil || target == "" {
		target = "=" + w.Session + ":"
	}
	s.leaveMode(target)
	if _, err := s.Tmux.Run("send-keys", "-t", target, "-l", text); err != nil {
		return err
	}
	_, err = s.Tmux.Run("send-keys", "-t", target, "Enter")
	return err
}

func repoRefs(cfg setup.Config) []work.RepoRef {
	refs := make([]work.RepoRef, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		refs = append(refs, work.RepoRef{Name: r.Name, Path: r.Path})
	}
	return refs
}

// start opens the work's tmux session with the lead agent, then the rail
// and work panes beside it. Claude is given prompt as its first message.
func (s *Server) start(w api.Work, command, prompt string) error {
	var env []string
	if isClaude(command) && s.HookSocket != "" {
		s.watchStart(w.ID, command, prompt)
	}
	if isClaude(command) {
		workdir := s.config().Workdir
		flags, err := s.claudeFlags(w, workdir)
		if err != nil {
			return err
		}
		if flags != "" {
			command += " " + flags
		}
		if workdir != "" {
			// Load the work dir's own CLAUDE.md, which --add-dir alone skips.
			env = append(env, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1")
		}
		if strings.TrimSpace(prompt) != "" {
			// A positional prompt starts the interactive session with it as
			// the first message; the hooks still run. A leading space keeps
			// a summary that starts with "-" from reading as a flag.
			if strings.HasPrefix(prompt, "-") {
				prompt = " " + prompt
			}
			command += " " + tmux.Quote(prompt)
			if w.TicketSpace != "" && len(w.Tickets) == 0 {
				// The first prompt asks for the work's ticket, which counts
				// as approved.
				s.grantTicket(w.ID)
			}
		}
		path := s.ClaudeConfig
		if path == "" {
			path = work.ClaudeConfigPath()
		}
		if err := work.PreTrust(path, w.Folder); err != nil {
			return fmt.Errorf("pre-trusting %s for Claude: %w", w.Folder, err)
		}
		// By its absolute path: whichever claude the tmux server's PATH
		// finds first may be another, older or quarantined one.
		command = claudeCommand(command)
	}
	env = append(env, "LASAGNA_WORK="+w.ID)
	if s.HookSocket != "" {
		env = append(env, "LASAGNA_HOOK_SOCKET="+s.HookSocket)
	}
	env = append(env, s.PaneEnv...)
	args := []string{"new-session", "-d", "-s", w.Session, "-c", w.Folder, "-x", "220", "-y", "60", "-P", "-F", "#{pane_id}"}
	for _, kv := range env {
		args = append(args, "-e", kv)
	}
	agent, err := s.Tmux.Run(append(args, command)...)
	if err != nil {
		return err
	}
	// Remembered on the session, so messages reach the agent's pane whatever
	// the daemon has forgotten since.
	if _, err := s.Tmux.Run("set-option", "-t", "="+w.Session+":", "@lasagna_agent", strings.TrimSpace(agent)); err != nil {
		return err
	}
	s.setup.Do(s.serverOptions)
	split := func(pane string, extra ...string) (string, error) {
		a := []string{"split-window", "-h", "-t", "=" + w.Session + ":", "-c", w.Folder, "-P", "-F", "#{pane_id}"}
		a = append(a, extra...)
		for _, kv := range env {
			a = append(a, "-e", kv)
		}
		return s.Tmux.Run(append(a, pane)...)
	}
	// The rail and work pane keep their widths whatever the terminal's size:
	// a client attaching or resizing changes only the agent pane.
	var fixed []string
	if s.WorkpaneCommand != "" {
		pane, err := split(s.WorkpaneCommand, "-l", "46")
		if err != nil {
			return err
		}
		s.markPane(pane, update.RoleWorkpane)
		fixed = append(fixed, "resize-pane -t "+pane+" -x 46")
		// Back to the agent, so the rail splits off its left side.
		if _, err := s.Tmux.Run("select-pane", "-t", "="+w.Session+":.0"); err != nil {
			return err
		}
	}
	if s.RailCommand != "" {
		pane, err := split(s.RailCommand, "-b", "-l", "34")
		if err != nil {
			return err
		}
		s.markPane(pane, update.RoleRail)
		fixed = append(fixed, "resize-pane -t "+pane+" -x 34")
		if _, err := s.Tmux.Run("select-pane", "-t", pane); err != nil {
			return err
		}
	}
	if len(fixed) > 0 {
		if _, err := s.Tmux.Run("set-hook", "-w", "-t", "="+w.Session+":", "window-resized", strings.Join(fixed, " ; ")); err != nil {
			return err
		}
	}
	return nil
}

// Get returns one work.
func (s *Server) Get(id string) (api.Work, error) {
	// Under amu, the work's status and its approvals are read together.
	s.amu.Lock()
	defer s.amu.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	w.Approvals = s.pendingLocked(id)
	s.wfDecorate(&w)
	return w, nil
}

// SetSummary changes a work's summary and rewrites its CLAUDE.md. Branches
// already made keep their names.
func (s *Server) SetSummary(id, summary string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return api.Work{}, errors.New("a work needs a summary")
	}
	if err := s.Store.SetSummary(id, summary); err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// SetPinned pins a work to the top of the rail and the app's sidebar, or
// unpins it.
func (s *Server) SetPinned(id string, pinned bool) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	if err := s.Store.SetPinned(id, pinned); err != nil {
		return api.Work{}, err
	}
	w, err := s.Get(id)
	if err == nil {
		s.publish("updated", w)
	}
	return w, err
}

// AddRepo makes a worktree of one of the work dir's repos inside the work's
// folder, on the work's branch.
func (s *Server) AddRepo(id, name string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	for _, r := range w.Repos {
		if r.Name == name {
			return w, nil // already there
		}
	}
	cfg := s.config()
	ref, ok := cfg.Repo(name)
	if !ok {
		var names []string
		for _, r := range cfg.Repos {
			names = append(names, r.Name)
		}
		return api.Work{}, fmt.Errorf("%q is not a repo of the work dir (%s); run `lasagna setup` if it is new", name, strings.Join(names, ", "))
	}
	repo, err := worktree.Open(ref.Path)
	if err != nil {
		return api.Work{}, err
	}
	branch := work.Branch(w)
	path := filepath.Join(w.Folder, name)
	if _, err := repo.Create(branch, path); err != nil {
		return api.Work{}, err
	}
	if err := s.Store.AddRepo(id, api.WorkRepo{Name: name, Path: repo.Root, Worktree: path, Branch: branch}); err != nil {
		_ = repo.Remove(path)
		return api.Work{}, err
	}
	return s.changed(id)
}

// LinkTicket links another ticket to a work, after checking Jira knows it.
func (s *Server) LinkTicket(id string, req api.LinkTicket) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	key := strings.ToUpper(strings.TrimSpace(req.Key))
	if !work.IsKey(key) {
		return api.Work{}, fmt.Errorf("%q is not an issue key", key)
	}
	if _, err := s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	t := api.Ticket{Key: key, How: api.TicketLinked}
	if s.config().JiraVia() == setup.JiraACLI {
		// acli looks the ticket up, so what the agent says isn't needed.
		found, err := links.Tickets([]string{key})
		if errors.Is(err, links.ErrNotFound) {
			return api.Work{}, err
		}
		if f, ok := found[key]; ok {
			t.Title, t.Status, t.URL = f.Title, f.Status, f.URL
		}
		if err := s.Store.AddTicket(id, t); err != nil {
			return api.Work{}, err
		}
		return s.changed(id)
	}
	// Without acli the agent read the ticket with its own tools: keep what
	// it says, and when, so the work pane can show how old the status is.
	t.Title, t.Status, t.URL = strings.TrimSpace(req.Title), strings.TrimSpace(req.Status), strings.TrimSpace(req.URL)
	if t.Status != "" || t.Title != "" {
		t.Checked = time.Now().Unix()
	}
	if err := s.Store.ReportTicket(id, t); err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// changed rewrites a work's CLAUDE.md, tells the clients, and refreshes its
// links. The caller holds s.changing.
func (s *Server) changed(id string) (api.Work, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	if err := work.WriteClaudeMD(w); err != nil {
		return api.Work{}, err
	}
	s.publish("updated", w)
	s.Refresh()
	return w, nil
}

func (s *Server) publish(kind string, w api.Work) {
	w = s.decorate(w)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broadcast(api.Event{Type: kind, Work: &w})
}

// StatusFor maps a Claude Code hook event to a work status. Empty means the
// event says nothing about status.
func StatusFor(event string) string {
	switch event {
	case "SessionStart", "Stop":
		return api.StatusIdle
	case "UserPromptSubmit", "PreToolUse", "PostToolUse":
		return api.StatusWorking
	case "Notification":
		return api.StatusNeedsInput
	case "SessionEnd":
		return api.StatusEnded
	}
	return ""
}

// StatusOf is what a hook event says about its work: a status, and for a
// work that needs the user, what it waits on. An empty status means the
// event says nothing about status.
func StatusOf(h api.Hook) (status, detail string) {
	status = StatusFor(h.Event)
	switch h.Event {
	case "Notification":
		kind, _ := h.Payload["notification_type"].(string)
		msg, _ := h.Payload["message"].(string)
		switch {
		case kind == "idle_prompt" || strings.Contains(strings.ToLower(msg), "waiting for your input"):
			// Claude saying it's been sitting at its prompt is not a
			// question: the Stop before it already said whether it asked
			// one. It changes nothing.
			return "", ""
		case kind == "auth_success":
			return "", ""
		case kind == "elicitation_dialog":
			return api.StatusNeedsInput, "has a question for you"
		}
		if d := NotificationDetail(msg); d != "asks permission: ExitPlanMode" {
			return status, d
		}
		return status, api.PlanReadyDetail
	case "Stop":
		// Done, unless Claude's last words ask the user something.
		path, _ := h.Payload["transcript_path"].(string)
		if EndsWithQuestion(LastReply(path)) {
			return api.StatusNeedsInput, "asked you something"
		}
		return status, ""
	case "PreToolUse":
		// Claude asking the user something is a tool call like any other,
		// and the only sign of it before the user answers.
		switch tool, _ := h.Payload["tool_name"].(string); tool {
		case "AskUserQuestion":
			return api.StatusNeedsInput, "has a question for you"
		case "ExitPlanMode":
			// The plan's approval dialog is next.
			return api.StatusNeedsInput, api.PlanReadyDetail
		}
	}
	return status, ""
}

// NeedsAnswer is the detail of a work showing a dialog Claude Code didn't
// name: a permission or a question.
const NeedsAnswer = "needs your answer"

// NotificationDetail turns Claude Code's notification text into what the
// rail says the work waits on.
func NotificationDetail(msg string) string {
	msg = strings.TrimSpace(msg)
	const permission = "Claude needs your permission to use "
	switch {
	case strings.HasPrefix(msg, permission):
		return "asks permission: " + strings.TrimSpace(strings.TrimPrefix(msg, permission))
	case strings.TrimSuffix(msg, ".") == "Claude needs your permission":
		// Newer Claude Code says this, naming no tool, for every dialog:
		// a permission or an AskUserQuestion question.
		return NeedsAnswer
	}
	return msg
}

// transcriptTail is how much of the end of a transcript LastReply reads. A
// last reply longer than this is cut at its start, which leaves its end,
// the part that matters, intact.
const transcriptTail = 256 << 10

// LastReply is the text of Claude's last reply in a Claude Code transcript
// (JSON lines), leaving out subagents' messages. Empty when there is none,
// or the file can't be read.
func LastReply(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	start := max(info.Size()-transcriptTail, 0)
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	lines := strings.Split(string(buf), "\n")
	if start > 0 {
		lines = lines[1:] // the first line was cut by the tail
	}
	for i := len(lines) - 1; i >= 0; i-- {
		var entry struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(lines[i]), &entry) != nil || entry.Type != "assistant" || entry.IsSidechain {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(entry.Message.Content, &blocks) != nil {
			continue
		}
		var text []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				text = append(text, b.Text)
			}
		}
		if len(text) > 0 {
			return strings.Join(text, "\n")
		}
	}
	return ""
}

// invitations are the phrases a reply leaves the next step to the user with
// when it offers choices rather than asking with a question mark.
var invitations = []string{"want me to", "should i ", "would you like", "do you want", "let me know",
	"either of these", "which one", "which of these", "shall i "}

// EndsWithQuestion reports whether a reply ends by asking the user
// something: a question mark in its last three lines (past closing markdown
// and quotes), or its last paragraph offering choices ("I can do either of
// these next: 1. … 2. …").
func EndsWithQuestion(reply string) bool {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(reply), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return false
	}
	for _, l := range lines[max(len(lines)-3, 0):] {
		if strings.HasSuffix(strings.TrimRight(l, "*_`\"')] "), "?") {
			return true
		}
	}
	paragraphs := strings.Split(strings.TrimSpace(reply), "\n\n")
	last := strings.ToLower(paragraphs[len(paragraphs)-1])
	if len(paragraphs) > 1 && looksLikeList(last) {
		// A list's own lead-in is the paragraph before it.
		last = strings.ToLower(paragraphs[len(paragraphs)-2]) + "\n" + last
	}
	for _, p := range invitations {
		if strings.Contains(last, p) {
			return true
		}
	}
	return false
}

// looksLikeList reports whether a paragraph is a numbered or bulleted list.
func looksLikeList(p string) bool {
	first := strings.TrimSpace(strings.SplitN(p, "\n", 2)[0])
	return strings.HasPrefix(first, "1.") || strings.HasPrefix(first, "- ") || strings.HasPrefix(first, "* ")
}

// Hook applies one hook event. An agent that has become idle is given what
// was queued for it.
func (s *Server) Hook(h api.Hook) error {
	s.started(h.Work)
	s.hookChat(h)
	s.pairHook(h)
	if h.Event == "PostToolUse" {
		s.captureLinks(h)
		s.captureTouches(h)
		s.captureCommit(h)
		s.capturePlan(h)
	}
	status, detail := StatusOf(h)
	if status == "" {
		return nil
	}
	// A plan a revise round holds shows no dialog; a dialog Claude Code
	// doesn't name while the plan waits is that plan.
	if detail == api.PlanReadyDetail && s.planHolding(h.Work) {
		status, detail = api.StatusWorking, ""
	}
	if detail == NeedsAnswer {
		if w, err := s.Store.Get(h.Work); err == nil && w.StatusDetail == api.PlanReadyDetail {
			detail = api.PlanReadyDetail
		}
	}
	// A plan held for Start waits on the user whenever the agent stops.
	if (status == api.StatusIdle || detail == "asked you something") && s.planHeld(h.Work) {
		status, detail = api.StatusNeedsInput, api.PlanReadyDetail
	}
	// While Lasagna holds an approval, the work waits on that, whatever the
	// agent's other hooks say.
	if pending := s.pendingFor(h.Work); len(pending) > 0 && status != api.StatusEnded {
		status, detail = api.StatusNeedsInput, pending[0].Detail
	}
	if err := s.setStatus(h.Work, status, detail); err != nil {
		return err
	}
	// A work already working when the daemon started is followed from its
	// next hook.
	s.followChat(h.Work, status)
	// Claude is at its prompt after a Stop, whether or not it asked
	// something, so what was queued for it can go in.
	if status == api.StatusIdle || h.Event == "Stop" {
		s.flush(h.Work)
	}
	return nil
}

func (s *Server) setStatus(id, status, detail string) error {
	changed, err := s.Store.SetStatus(id, status, detail)
	if err != nil || !changed {
		return err
	}
	s.mu.Lock()
	s.broadcast(api.Event{Type: "status", ID: id, Status: status, Detail: detail})
	s.mu.Unlock()
	s.promptStatus(id, status, detail)
	s.followChat(id, status)
	return nil
}

// serverOptions sets what every UI on this socket relies on: no delay on
// Escape, no status line (the rail shows the works), and the mouse.
func (s *Server) serverOptions() {
	_, _ = s.Tmux.Run("set-option", "-s", "escape-time", "0")
	_, _ = s.Tmux.Run("set-option", "-g", "status", "off")
	// Ending the work a client is looking at moves the client to another
	// session (another work, or home) instead of detaching it.
	_, _ = s.Tmux.Run("set-option", "-g", "detach-on-destroy", "off")
	// Clicks focus a pane or pick a work in the rail, and the wheel
	// scrolls, unless the config turns it off (`mouse: false`).
	mouse := "on"
	if !s.config().MouseOn() {
		mouse = "off"
	}
	_, _ = s.Tmux.Run("set-option", "-g", "mouse", mouse)
	s.tmuxTheme(s.appearance().Theme)
}

// markPane records what one of Lasagna's own panes is, so `lasagna update`
// can restart it on a new binary and never the agent's pane.
func (s *Server) markPane(pane, role string) {
	_, _ = s.Tmux.Run("set-option", "-p", "-t", strings.TrimSpace(pane), update.RoleOption, role)
}

// HomeSession is the session a UI shows when there is no work to show: the
// rail beside a short welcome, with no agent and no work behind it.
const HomeSession = "home"

// EnsureHome makes the home session if it isn't there.
func (s *Server) EnsureHome() error {
	s.changing.Lock()
	defer s.changing.Unlock()
	if _, err := s.Tmux.Run("has-session", "-t", "="+HomeSession); err == nil {
		return nil
	}
	args := []string{"new-session", "-d", "-s", HomeSession, "-x", "220", "-y", "60", "-P", "-F", "#{pane_id}"}
	for _, kv := range s.PaneEnv {
		args = append(args, "-e", kv)
	}
	if s.WelcomeCommand != "" {
		args = append(args, s.WelcomeCommand)
	}
	welcome, err := s.Tmux.Run(args...)
	if err != nil {
		return err
	}
	if s.WelcomeCommand != "" {
		s.markPane(welcome, update.RoleWelcome)
	}
	s.setup.Do(s.serverOptions)
	if s.RailCommand == "" {
		return nil
	}
	a := []string{"split-window", "-h", "-b", "-l", "34", "-t", "=" + HomeSession + ":", "-P", "-F", "#{pane_id}"}
	for _, kv := range s.PaneEnv {
		a = append(a, "-e", kv)
	}
	rail, err := s.Tmux.Run(append(a, s.RailCommand)...)
	if err != nil {
		return err
	}
	rail = strings.TrimSpace(rail)
	s.markPane(rail, update.RoleRail)
	if _, err := s.Tmux.Run("select-pane", "-t", rail); err != nil {
		return err
	}
	_, err = s.Tmux.Run("set-hook", "-w", "-t", "="+HomeSession+":", "window-resized", "resize-pane -t "+rail+" -x 34")
	return err
}

// Delete ends a work's session and forgets it. Its folder and worktrees
// stay unless remove, which also deletes each branch git calls merged.
func (s *Server) Delete(id string, remove bool) error {
	if remove {
		// Removing a work's worktrees and folder is completing it.
		_, _, err := s.Complete(id, false)
		return err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil && !strings.Contains(err.Error(), "can't find") && !tmux.NoServer(err) {
		return err
	}
	if err := s.Store.Delete(id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.held, id)
	delete(s.queued, id)
	s.broadcast(api.Event{Type: "removed", ID: id})
	s.mu.Unlock()
	s.forgetChat(id)
	return nil
}

// reap marks works whose session is gone as ended.
func (s *Server) reap() {
	works, err := s.Store.List()
	if err != nil {
		return
	}
	out, err := s.Tmux.Run("list-sessions", "-F", "#{session_name}")
	if err != nil && !tmux.NoServer(err) {
		return
	}
	alive := map[string]bool{}
	for _, n := range strings.Split(out, "\n") {
		alive[n] = true
	}
	// A session outlives its agent's pane (the rail and work pane stay),
	// so an agent that died, even before any hook, or whose pane was
	// killed, is found by its pane.
	panes := map[string]bool{}
	agents := map[string]string{}
	if out, err := s.Tmux.Run("list-panes", "-a", "-F", "#{session_name}\t#{pane_id}\t#{@lasagna_agent}"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			f := strings.Split(l, "\t")
			if len(f) != 3 {
				continue
			}
			panes[f[1]] = true
			if f[2] != "" {
				agents[f[0]] = f[2]
			}
		}
	}
	for _, w := range works {
		if w.Status == api.StatusEnded || w.Status == api.StatusQueued {
			continue
		}
		agent, known := agents[w.Session]
		if !alive[w.Session] || (known && !panes[agent]) {
			_ = s.setStatus(w.ID, api.StatusEnded, "")
		}
	}
}

func (s *Server) listHandler(w http.ResponseWriter, r *http.Request) {
	works, err := s.AllWorks()
	if r.URL.Query().Get("status") == api.StatusCompleted {
		works, err = s.Store.Completed()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, works)
}

func (s *Server) getHandler(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); isRemote(id) {
		wk, ok := s.remoteWork(r.Context(), id)
		if !ok {
			http.Error(w, "no such work", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, wk)
		return
	}
	wk, err := s.Get(r.PathValue("id"))
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) createHandler(w http.ResponseWriter, r *http.Request) {
	var req api.CreateWork
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Node != "" && req.Pair != "" {
		http.Error(w, errPairHere.Error(), http.StatusBadRequest)
		return
	}
	if req.Node != "" {
		s.createRemote(w, r, req)
		return
	}
	wk, err := s.CreateWork(req)
	reply(w, http.StatusCreated, wk, err)
}

func (s *Server) patchHandler(w http.ResponseWriter, r *http.Request) {
	var req api.Patch
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.BuildBox != nil {
		wk, err := s.SetBuildBox(r.PathValue("id"), req.BuildBox)
		if err != nil || (req.Pinned == nil && strings.TrimSpace(req.Summary) == "") {
			reply(w, http.StatusOK, wk, err)
			return
		}
	}
	if req.Pinned != nil {
		wk, err := s.SetPinned(r.PathValue("id"), *req.Pinned)
		if err != nil || strings.TrimSpace(req.Summary) == "" {
			reply(w, http.StatusOK, wk, err)
			return
		}
	}
	wk, err := s.SetSummary(r.PathValue("id"), req.Summary)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) addRepoHandler(w http.ResponseWriter, r *http.Request) {
	var req api.AddRepo
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	wk, err := s.AddRepo(r.PathValue("id"), req.Repo)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) linkTicketHandler(w http.ResponseWriter, r *http.Request) {
	var req api.LinkTicket
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	wk, err := s.LinkTicket(r.PathValue("id"), req)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) resumeHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Resume(r.PathValue("id"))
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) startHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Start(r.PathValue("id"))
	reply(w, http.StatusOK, wk, err)
}

// attachmentHandler takes an image as the raw request body, its name in
// ?name=. Everything goes over the API, so a UI on another machine can
// attach what is on its own clipboard.
func (s *Server) attachmentHandler(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, attach.MaxSize+1))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a, err := s.AddAttachment(r.PathValue("id"), r.URL.Query().Get("name"), data)
	reply(w, http.StatusCreated, a, err)
}

// attachmentFileHandler serves an attachment, for UIs on other machines.
func (s *Server) attachmentFileHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	for _, a := range wk.Attachments {
		if fmt.Sprint(a.N) == r.PathValue("n") {
			http.ServeFile(w, r, filepath.Join(wk.Folder, a.Path))
			return
		}
	}
	http.Error(w, "no such attachment", http.StatusNotFound)
}

func (s *Server) deleteHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("remove") == "1" {
		// The old way to complete a work, kept for scripts.
		_, unsaved, err := s.Complete(r.PathValue("id"), false)
		if errors.Is(err, ErrUnsaved) {
			writeJSON(w, http.StatusConflict, api.CompleteRefused{Unsaved: unsaved})
			return
		}
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	err := s.Delete(r.PathValue("id"), false)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// reply writes v, or err with 404 for an unknown work and 400 otherwise.
func reply(w http.ResponseWriter, status int, v any, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		writeJSON(w, status, v)
	}
}

func (s *Server) hookHandler(w http.ResponseWriter, r *http.Request) {
	var h api.Hook
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&h); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Hook(h); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// broadcast sends ev to every subscriber; the caller holds s.mu. A
// subscriber that has fallen behind loses the event rather than blocking.
// Chat and prompt events go only to the subscribers that asked for them.
func (s *Server) broadcast(ev api.Event) {
	if (ev.Type == "created" || ev.Type == "updated") && ev.Work != nil && ev.Work.Status == api.StatusCompleted {
		// A completed work is gone from every list: clients drop it rather
		// than show (or add back) its record.
		debugf("event %s for completed work %s sent as removed", ev.Type, ev.Work.ID)
		ev = api.Event{Type: "removed", ID: ev.Work.ID}
	}
	subs := s.subs
	if chatEvent(ev.Type) {
		subs = s.chatSubsLocked()
	}
	for ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) eventsHandler(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context())

	// ?chat=1 asks for works' chat and prompt events too (the Mac app).
	ch, chats, cancel := s.subscribe(r.URL.Query().Get("chat") == "1")
	defer cancel()

	works, err := s.AllWorks()
	if err != nil {
		return
	}
	if err := wsjson.Write(ctx, c, api.Event{Type: "snapshot", Works: works}); err != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			if err := wsjson.Write(ctx, c, ev); err != nil {
				return
			}
		case ev := <-chats:
			if err := wsjson.Write(ctx, c, ev); err != nil {
				return
			}
		}
	}
}

// attachHandler streams a work's terminal: a tmux client runs in a PTY here,
// its output goes to the WebSocket as binary messages, binary messages
// coming back are typed into it, and a text message {"type":"resize"} sizes it.
func (s *Server) attachHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, "no such work", http.StatusNotFound)
		return
	}
	if _, err := s.Tmux.Run("has-session", "-t", "="+wk.Session); err != nil {
		http.Error(w, "work has no session", http.StatusNotFound)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)

	cmd := s.Tmux.Command("attach-session", "-t", "="+wk.Session)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		_ = c.Close(websocket.StatusInternalError, err.Error())
		return
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = f.Close()
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if werr := c.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			var rs api.Resize
			if json.Unmarshal(data, &rs) == nil && rs.Type == "resize" && rs.Cols > 0 && rs.Rows > 0 {
				_ = pty.Setsize(f, &pty.Winsize{Cols: uint16(rs.Cols), Rows: uint16(rs.Rows)})
			}
			continue
		}
		if _, err := f.Write(data); err != nil {
			if !errors.Is(err, io.EOF) {
				return
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}
