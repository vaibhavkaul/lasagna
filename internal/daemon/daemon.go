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
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/cost"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// Server is one node's daemon.
type Server struct {
	costs cost.Reader // what each transcript's model calls cost
	// intakeClaude runs the intake agent; nil runs Claude Code.
	intakeClaude func(ctx context.Context, args []string, stdin []byte) ([]byte, error)
	// projectMu runs one pass over the projects at a time; boxing holds
	// the subtasks whose build box is being made.
	projectMu sync.Mutex
	// trialMu is held while a project's trial is read, changed and saved, and
	// never while something starts, moves or ends: the user's ticks take it.
	// It may be taken with projectMu held, not the other way round.
	trialMu sync.Mutex
	boxing  sync.Map
	// boxHeld is why each work that waits for a box has none (taskbox.go).
	boxHeld sync.Map
	// boxAsked holds the works whose agent was refused a heavy command and
	// waits to hear.
	boxAsked sync.Map
	// moves holds the subtasks on their way to another machine, and when
	// one that couldn't go is tried again (projectmove.go).
	moves moveHolds
	// planPRs is the PRs projects link to that no task here has, by
	// address, as last looked up (api.PR).
	planPRs sync.Map
	// For testing phases again (retest.go): what looked how since when, the
	// phases whose verifier elsewhere is being asked, and what the user last
	// answered of a task's Needs you.
	settling, asking, answered sync.Map
	// rests is why each quiet task's agent is quiet, finishedAt the commits a
	// task was finished at, and spoke the works whose turn answers the user.
	rests, finishedAt, spoke sync.Map
	// hasMain is set once this machine reported its works to a main.
	hasMain atomic.Bool
	// nameMu keeps two agents from getting one name.
	nameMu sync.Mutex
	// phasesSent is where the phases were when clients last heard.
	phasesSent atomic.Value
	// projectBox makes a subtask's build box; nil makes a real one.
	projectBox    func(ctx context.Context, req api.NewMachine) (api.CloudBox, error)
	tunnels       sync.Map // local app lease key -> *portTunnel
	tunnelStreams sync.Map // one-time nonce -> *tunnelStream
	control       controlBroker
	guardSeen     sync.Map // work ID -> launch key of the last observed native repository guard
	activity      sync.Map // work ID -> display-only terminal activity
	Tmux          tmux.Tmux
	Token         string
	Store         *store.Store
	// StateDir holds the works, the config and the generated Claude settings.
	StateDir string
	// Exe is the lasagna binary Claude's hooks run (`<Exe> hook <event>`).
	Exe string
	// HookSocket is the unix socket hooks post to. Empty means agents are
	// started without hooks.
	HookSocket string
	// NodeSocket is the node listener's unix socket, where cloud machines'
	// tunnels and relays end. Empty means <StateDir>/nodes.sock.
	NodeSocket string
	// Version is the daemon's own version, compared with the latest
	// release for the UIs' update hint.
	Version string
	// PaneEnv is extra NAME=value environment for every pane.
	PaneEnv []string
	// ClaudeConfig is Claude Code's ~/.claude.json, where work folders are
	// pre-trusted. Empty means the real one.
	ClaudeConfig string
	// FindPorts finds the TCP ports a work's processes listen on, for its
	// Running list. Nil asks lsof.
	FindPorts PortFinder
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
	// Interfaces lists the addresses another device may reach this
	// machine at, for the phone link; nil is NetworkAddresses. Tests set it.
	Interfaces func() ([]api.WebAddress, error)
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
	// later counts approvals being carried out after the agent's call
	// stopped waiting.
	later sync.WaitGroup

	// configMu serializes changes to the config file; see updateConfig.
	configMu sync.Mutex

	mu   sync.Mutex
	subs map[chan api.Event]struct{}
	// chatSubs are the subscribers that also get chat and prompt events,
	// under mu.
	chatSubs map[chan api.Event]struct{}
	setup    sync.Once
	kick     chan struct{}
	kickInit sync.Once
	// changing serializes changes to works, so two add-repos can't race.
	changing sync.Mutex
	// clearing is held while set-aside folders are deleted.
	clearing sync.Mutex
	// resumeMu keeps the watcher from reaping a session while Resume opens it.
	resumeMu sync.Mutex
	// held is the agent command of each work made with Hold and not started
	// yet.
	held map[string]string
	// TypeInto types a delivery's text into a work's agent and submits it.
	// Nil means a paste into its tmux pane; tests replace it.
	TypeInto func(w api.Work, text string) error
	// Screen captures a work's agent pane, for whether it shows its empty
	// prompt. Nil means tmux; tests replace it.
	Screen func(w api.Work) ([]string, error)
	// Dismiss closes an optional offer in a work's agent pane when Screen
	// stands in for tmux, in tests.
	Dismiss func(w api.Work)
	// stuckTold has the joined machines' subtasks whose project's agent
	// knows they're stuck on a pop-up.
	stuckTold sync.Map
	// ClaudeCheck finds the Claude Code agents launch and checks its
	// install (claudebin). Nil (tests) launches plain claude.
	ClaudeCheck func() api.ClaudeInstall
	// StartStalled reports whether a starting agent's pane is stuck; nil
	// means blank and using no CPU. Tests replace it.
	StartStalled func(pane string) bool

	// areas is the sidebar's areas and works' places, read from the
	// store when first asked for (areas.go).
	areas areaCache
}

// Handler returns the daemon's HTTP routes behind the bearer token.
func (s *Server) Handler() http.Handler { return s.checkHost(s.routes(s.auth, false)) }

// checkHost answers only requests addressed to this machine by a name it
// knows: loopback (127.0.0.1, localhost, ::1), the address the request
// came in on when it is named by number, or the configured web.host. A
// web page on another site that rebinds its own name to this machine's
// address still sends its own name, and is turned away.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.knownHost(r) {
			http.Error(w, "this daemon doesn't answer to "+r.Host, http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) knownHost(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	case "":
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			if local, _, err := net.SplitHostPort(a.String()); err == nil {
				return ip.Equal(net.ParseIP(local))
			}
		}
		return false
	}
	web := strings.ToLower(strings.TrimSpace(s.config().Web.Host))
	return web != "" && host == web
}

// LocalHandler is the same routes without the token, for the unix socket in
// the state dir: only this user can reach it.
func (s *Server) LocalHandler() http.Handler {
	return s.routes(func(h http.HandlerFunc) http.HandlerFunc { return h }, true)
}

func (s *Server) routes(guard func(http.HandlerFunc) http.HandlerFunc, socket bool) http.Handler {
	mux := http.NewServeMux()
	// A work's MCP can request a step over the local user socket. Only
	// the Mac app on this host may service it. Neither surface is relayed.
	if socket {
		mux.HandleFunc("POST /works/{id}/control/step", s.controlStepHandler)
	} else {
		mux.HandleFunc("POST /works/{id}/control/open", s.macControl(s.controlOpenHandler))
		mux.HandleFunc("POST /works/{id}/artifacts/{artifact}/capture", s.macControl(s.previewCaptureHandler))
		mux.HandleFunc("POST /works/{id}/control/poll", s.macControl(s.controlPollHandler))
		mux.HandleFunc("POST /works/{id}/control/result", s.macControl(s.controlResultHandler))
		mux.HandleFunc("POST /works/{id}/control/close", s.macControl(s.controlCloseHandler))
	}
	s.webRoutes(mux, guard)
	s.workflowRoutes(mux, guard)
	s.teammateRoutes(mux, guard)
	s.pairRoutes(mux, guard)
	s.planRoutes(mux, guard)
	s.areaRoutes(mux, guard)
	s.stageRoutes(mux, guard)
	s.costRoutes(mux, guard)
	s.intakeRoutes(mux, guard)
	s.projectRoutes(mux, guard)
	s.deliveryRoutes(mux, guard)
	s.updateRoutes(mux, guard)
	s.machineRoutes(mux, guard)
	s.voiceRoutes(mux, guard)
	mux.HandleFunc("GET /agents", guard(s.agentsHandler))
	mux.HandleFunc("PUT /agents", guard(s.setAgentHandler))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "socket": s.Tmux.Socket,
			"version": s.Version, "latest_version": s.LatestVersion(),
			"update_notice": s.UpdateNotice()})
	})
	mux.HandleFunc("GET /works", guard(s.listHandler))
	mux.HandleFunc("POST /works", guard(s.createHandler))
	mux.HandleFunc("GET /works/{id}", guard(s.getHandler))
	mux.HandleFunc("PATCH /works/{id}", guard(s.remoteOr(answerWork, s.patchHandler)))
	mux.HandleFunc("PUT /works/{id}/agent-name", guard(s.renameAgentHandler))
	mux.HandleFunc("DELETE /works/{id}", guard(s.deleteHandler))
	mux.HandleFunc("POST /works/{id}/complete", guard(s.remoteOr(answerWork, s.completeHandler)))
	mux.HandleFunc("GET /works/{id}/unsaved", guard(s.remoteOr(answerRaw, s.unsavedHandler)))
	mux.HandleFunc("GET /works/{id}/output/files", guard(s.remoteOr(answerRaw, s.outputFilesHandler)))
	mux.HandleFunc("GET /works/{id}/commands", guard(s.remoteOr(answerRaw, s.commandsHandler)))
	mux.HandleFunc("POST /works/{id}/repos", guard(s.remoteOr(answerWork, s.addRepoHandler)))
	mux.HandleFunc("POST /works/{id}/tickets", guard(s.remoteOr(answerWork, s.linkTicketHandler)))
	mux.HandleFunc("POST /works/{id}/output", guard(s.outputHandler))
	mux.HandleFunc("POST /works/{id}/prs", guard(s.openPRHandler))
	mux.HandleFunc("POST /works/{id}/box/prepare", guard(s.boxPrepareHandler))
	mux.HandleFunc("POST /works/{id}/box/alive", guard(s.boxAliveHandler))
	mux.HandleFunc("POST /works/{id}/box/done", guard(s.boxDoneHandler))
	mux.HandleFunc("GET /works/{id}/box/log", guard(s.boxLogHandler))
	mux.HandleFunc("GET /works/{id}/box/progress", guard(s.boxProgressHandler))
	mux.HandleFunc("POST /works/{id}/box/look", guard(s.boxLookHandler))
	mux.HandleFunc("GET /works/{id}/approvals", guard(s.remoteOr(answerApprovals, s.approvalsHandler)))
	mux.HandleFunc("GET /works/{id}/models", guard(s.remoteOr(answerRaw, s.nativeModelsHandler)))
	mux.HandleFunc("POST /works/{id}/models", guard(s.remoteOr(answerRaw, s.nativeModelsHandler)))
	mux.HandleFunc("GET /works/{id}/chat", guard(s.remoteOr(answerChat, s.chatHandler)))
	mux.HandleFunc("GET /works/{id}/interaction", guard(s.remoteOr(answerRaw, s.interactionHandler)))
	mux.HandleFunc("POST /works/{id}/interaction", guard(s.remoteOr(answerRaw, s.interactionHandler)))
	mux.HandleFunc("GET /works/{id}/prompt", guard(s.remoteOr(answerRaw, s.promptHandler)))
	mux.HandleFunc("GET /works/{id}/mode", guard(s.remoteOr(answerRaw, s.modeHandler)))
	mux.HandleFunc("GET /works/{id}/diff", guard(s.remoteOr(answerRaw, s.diffHandler)))
	mux.HandleFunc("POST /works/{id}/prompt", guard(s.remoteOr(answerRaw, s.answerHandler)))
	mux.HandleFunc("POST /approvals/{id}", guard(s.remoteOr(answerRaw, s.decideHandler)))
	mux.HandleFunc("GET /repos", guard(s.reposHandler))
	mux.HandleFunc("POST /guard", guard(s.guardHandler))
	mux.HandleFunc("POST /works/{id}/start", guard(s.remoteOr(answerWork, s.startHandler)))
	mux.HandleFunc("POST /works/{id}/resume", guard(s.remoteOr(answerWork, s.resumeHandler)))
	mux.HandleFunc("POST /works/{id}/stop", guard(s.stopHandler))
	mux.HandleFunc("POST /works/{id}/attachments", guard(s.remoteOr(answerRaw, s.attachmentHandler)))
	mux.HandleFunc("GET /works/{id}/attachments/{n}", guard(s.remoteOr(answerRaw, s.attachmentFileHandler)))
	mux.HandleFunc("POST /works/{id}/artifacts", guard(s.presentArtifactHandler))
	mux.HandleFunc("GET /works/{id}/artifacts", guard(s.remoteOr(answerPassive, s.artifactListHandler)))
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}", guard(s.remoteOr(answerArtifact, s.artifactFileHandler)))
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/static", guard(s.remoteOr(answerArtifact, s.artifactFileHandler)))
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions", guard(s.remoteOr(answerPassive, s.artifactVersionsHandler)))
	mux.HandleFunc("POST /works/{id}/artifacts/{artifact}/versions", guard(s.remoteOr(answerPassive, s.saveArtifactVersionHandler)))
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions/{revision}", guard(s.remoteOr(answerArtifact, s.artifactVersionHandler)))
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions/{revision}/static", guard(s.remoteOr(answerArtifact, s.artifactVersionHandler)))
	mux.HandleFunc("DELETE /works/{id}/artifacts/{artifact}/versions/{revision}", guard(s.remoteOr(answerPassive, s.deleteArtifactVersionHandler)))
	mux.HandleFunc("POST /works/{id}/links", guard(s.remoteOr(answerWork, s.addLinkHandler)))
	mux.HandleFunc("POST /works/{id}/linked-prs", guard(s.remoteOr(answerWork, s.linkPRHandler)))
	mux.HandleFunc("DELETE /works/{id}/linked-prs", guard(s.remoteOr(answerWork, s.unlinkPRHandler)))
	mux.HandleFunc("DELETE /works/{id}/links/{n}", guard(s.remoteOr(answerWork, s.deleteLinkHandler)))
	mux.HandleFunc("PATCH /works/{id}/links/{n}", guard(s.remoteOr(answerWork, s.renameLinkHandler)))
	mux.HandleFunc("GET /works/{id}/servers", guard(s.remoteOr(answerPassive, s.serversHandler)))
	mux.HandleFunc("GET /works/{id}/servers/listeners", guard(s.remoteOr(answerPassive, s.listenersHandler)))
	mux.HandleFunc("POST /works/{id}/preview", guard(s.previewHandler))
	mux.HandleFunc("POST /works/{id}/api-proxy", guard(s.apiProxyHandler))
	mux.HandleFunc("POST /works/{id}/servers", guard(s.remoteOr(answerRaw, s.addServerHandler)))
	mux.HandleFunc("DELETE /works/{id}/servers", guard(s.remoteOr(answerRaw, s.removeServerHandler)))
	mux.HandleFunc("POST /hooks", guard(s.hookHandler))
	mux.HandleFunc("GET /events", guard(s.eventsHandler))
	// Other machines join and connect on the node listener
	// (nodelisten.go), never here.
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
	mux.HandleFunc("GET /providers/aws", guard(s.awsGetHandler))
	mux.HandleFunc("PUT /providers/aws", guard(s.awsSetHandler))
	mux.HandleFunc("GET /providers/aws/profiles", guard(s.awsProfilesHandler))
	mux.HandleFunc("POST /providers/aws/signin", guard(s.awsSignInHandler))
	mux.HandleFunc("POST /providers/aws/sso", guard(s.awsSSOHandler))
	mux.HandleFunc("POST /providers/aws/keys", guard(s.awsKeysHandler))
	mux.HandleFunc("POST /providers/aws/check", guard(s.awsCheckHandler))
	mux.HandleFunc("POST /providers/aws/perms", guard(s.awsPermsHandler))
	mux.HandleFunc("GET /providers/aws/networks", guard(s.awsNetworksHandler))
	mux.HandleFunc("GET /appearance", guard(s.appearanceHandler))
	mux.HandleFunc("PUT /appearance", guard(s.setAppearanceHandler))
	mux.HandleFunc("GET /use", guard(s.useHandler))
	mux.HandleFunc("PUT /use", guard(s.setUseHandler))
	mux.HandleFunc("GET /helpers", guard(s.helpersHandler))
	mux.HandleFunc("POST /helpers", guard(s.setHelpersHandler))
	s.brigadeRoutes(mux, guard)
	mux.HandleFunc("POST /nodes/invite", guard(s.inviteHandler))
	mux.HandleFunc("DELETE /nodes/{id}", guard(s.removeNodeHandler))
	mux.HandleFunc("POST /nodes/{id}/update", guard(s.updateNodeHandler))
	mux.HandleFunc("POST /nodes/update-all", guard(s.updateNodesHandler))
	mux.HandleFunc("POST /works/{id}/move", guard(s.moveHandler))
	mux.HandleFunc("POST /works/{id}/move/check", guard(s.moveCheckHandler))
	mux.HandleFunc("POST /works/{id}/move/agent", guard(s.agentMoveHandler))
	mux.HandleFunc("POST /works/{id}/move/cancel", guard(s.cancelMoveHandler))
	mux.HandleFunc("GET /remote", guard(s.remoteHandler))
	mux.HandleFunc("POST /remote", guard(s.joinMainHandler))
	mux.HandleFunc("DELETE /remote", guard(s.leaveMainHandler))
	return mux
}

func (s *Server) macControl(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !net.ParseIP(host).IsLoopback() || !bearer || token == "" || !s.hasToken(r) || isRemote(r.PathValue("id")) {
			http.Error(w, "control requires the local Mac app", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.hasToken(r) {
			next(w, r)
			return
		}
		// A browser signed in to the web UI carries a session cookie. Any
		// page on this host sends it too (cookies don't care about the
		// port), so a change must also come from the web UI's own origin.
		if s.webSignedIn(r) {
			if why := crossSite(r); why != "" {
				http.Error(w, why, http.StatusForbidden)
				return
			}
			next(w, r)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}
}

// hasToken reports whether a request carries the daemon's token, as a
// bearer token (the CLI and the Mac app) or in ?token=.
func (s *Server) hasToken(r *http.Request) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

// crossSite says why a request signed in by the session cookie can't
// change anything, or "" when it may. Reads always may. A change must have
// a JSON body (or an image, for an upload), which a plain HTML form or a
// no-CORS fetch can't send, and come from this daemon's own origin.
func crossSite(r *http.Request) string {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return ""
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	upload := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/attachments")
	if ct != "application/json" && !(upload && (ct == "application/octet-stream" || strings.HasPrefix(ct, "image/"))) {
		return "a change from the web UI must be sent as application/json"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return "a change from the web UI must come from its own page"
		}
		return ""
	}
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return ""
	}
	return "a change from the web UI must come from its own page"
}

// Reap marks works whose session is gone as ended, once.
func (s *Server) Reap() { s.watchPanes(nil) }

func (s *Server) watchPanes(retry map[string]time.Time) {
	// Check file ownership outside resumeMu. A missing hook or slow
	// process lookup must not hold up other work starting or resuming.
	now := time.Now()
	for pane, at := range retry {
		if !now.Before(at) {
			delete(retry, pane)
		}
	}
	candidates := s.reap()
	s.drainNativeOutbox()
	for _, candidate := range candidates {
		if retry != nil {
			// A pane can sit at sign-in indefinitely. Bound the cost of
			// checking its open files while still trying new panes at once.
			if _, wait := retry[candidate.pane]; wait {
				continue
			}
			retry[candidate.pane] = now.Add(6 * time.Second)
		}
		s.recoverCodex(candidate)
	}
}

// Watch marks works whose tmux session has gone as ended, and runs until
// ctx ends.
func (s *Server) Watch(ctx context.Context) {
	go func() {
		t := time.NewTicker(750 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.forwardHeld(ctx)
			}
		}
	}()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	retry := make(map[string]time.Time)
	for {
		s.watchPanes(retry)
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
	works, err := s.Store.List()
	pending := s.pendingByWorkLocked()
	s.amu.Unlock()
	s.decorateAll(works, pending)
	return works, err
}

func (s *Server) config() setup.Config {
	cfg, _ := setup.Load(s.StateDir)
	return cfg
}

// forgetWork is the end of a work that is deleted, completed or moved
// away: what the daemon keeps about it in memory goes (waiting approvals
// are answered no, its pair's timers and its plan rounds stop) and the
// clients drop it.
func (s *Server) forgetWork(id string) {
	s.guardSeen.Delete(id)
	s.activity.Delete(id)
	s.dropApprovals(id)
	s.forgetPair(id)
	s.forgetPlans(id)
	s.forgetChat(id)
	s.mu.Lock()
	delete(s.held, id)
	s.broadcastLocked(api.Event{Type: "removed", ID: id})
	s.mu.Unlock()
}

// errNoChange is what an updateConfig change returns to save nothing.
var errNoChange = errors.New("no change")

// updateConfig loads the config, lets change edit it and saves the result,
// holding configMu throughout so two changes made together can't each
// save over the other. A machine that isn't set up has no config: with
// create, change starts from an empty one; without, updateConfig returns
// an error wrapping os.ErrNotExist and changes nothing. When change
// returns an error (errNoChange included) nothing is saved.
func (s *Server) updateConfig(create bool, change func(*setup.Config) error) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	cfg, err := setup.Load(s.StateDir)
	if err != nil && (!create || !errors.Is(err, os.ErrNotExist)) {
		return err
	}
	if err := change(&cfg); err != nil {
		return err
	}
	return setup.Save(s.StateDir, cfg)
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
	cfg := s.config()
	// Every work starts in Lasagna's scratch space; with Your Lasagna's
	// Repos off its agent isn't handed the work dir's repos.
	use := useOf(cfg)
	plain := !use.Show.Repos
	if req.Plain != nil {
		plain = *req.Plain
	}
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		// A blank work: its agent starts with nothing asked.
		summary = work.BlankSummary
	}
	if summary == "" {
		return api.Work{}, badRequest("a task needs a summary")
	}
	if req.ParentID != "" {
		if _, err := s.Store.Get(req.ParentID); err != nil {
			return api.Work{}, fmt.Errorf("parent task %s: %w", req.ParentID, err)
		}
	}
	agentID, err := s.chooseAgent(req, cfg.DefaultAgent)
	if err != nil {
		return api.Work{}, err
	}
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
	box := req.BuildBox
	if box != nil && box.ID != "" {
		if err := s.checkBuildBox(box); err != nil {
			return api.Work{}, err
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
		// first prompt asks it to.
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

	// Only a directory created by this daemon can be granted workspace
	// trust. A deleted work may have left a folder with the same short ID.
	root := filepath.Join(s.StateDir, "work")
	if err := os.MkdirAll(root, 0700); err != nil {
		return api.Work{}, err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return api.Work{}, fmt.Errorf("expected a work directory at %s", root)
	}
	var id, folder string
	for {
		id = work.NewID()
		if _, err := s.Store.Get(id); err == nil {
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return api.Work{}, err
		}
		folder = filepath.Join(root, id)
		if err := os.Mkdir(folder, 0700); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return api.Work{}, err
		}
		break
	}
	// Output folders and repository worktrees are still created lazily.
	command := req.Command
	if command == "" {
		command = agentID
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
	if _, err := s.Store.Insert(api.Work{ID: id, Summary: summary, Folder: folder, Session: id, Agent: agentID, Status: status,
		ParentID: req.ParentID, Handoff: strings.TrimSpace(req.Handoff), TicketSpace: ticketSpace, Plain: plain}); err != nil {
		_ = s.removeFolder(api.Work{Folder: folder})
		return api.Work{}, err
	}
	// From here a failure takes the half-made work away again.
	fail := func(err error) (api.Work, error) {
		s.forgetPair(id)
		s.abandon(api.Work{ID: id, Session: id, Folder: folder})
		return api.Work{}, err
	}
	for _, t := range tickets {
		if err := s.Store.AddTicket(id, t); err != nil {
			return fail(err)
		}
	}
	if refreshErr != "" {
		_, _ = s.Store.SetError(id, refreshErr)
	}
	// Read back with its tickets and error.
	w, err := s.Store.Get(id)
	if err != nil {
		return fail(err)
	}
	if req.Workshop {
		if req.Project {
			_ = s.Store.SetPlan(w.ID, "", time.Now().Unix())
			s.toldTeam(s.projectsChanged().Projects[w.ID], api.MemberLead)
		}
		s.joinWorkshop(w, req)
	}
	if req.Team != "" {
		_ = os.WriteFile(filepath.Join(w.Folder, work.TeamNote), []byte(req.Team), 0o644)
	}
	if err := work.WriteClaudeMD(w); err != nil {
		return fail(err)
	}
	if mate.Login != "" {
		// Before the agent starts, so its CLAUDE.md says who pairs.
		if err := s.setPair(w, mate, ""); err != nil {
			return fail(err)
		}
	}
	if isClaude(command) {
		if err := s.setUpHelpers(w, req.Helpers); err != nil {
			return fail(err)
		}
	}
	if box != nil && box.ID != "" {
		if w, err = s.setBuildBox(id, box); err != nil {
			return fail(err)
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
		if err := s.start(w, command, s.firstPrompt(w), req.TerminalMode); err != nil {
			return fail(err)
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
	_ = s.removeFolder(w)
	s.emit(api.Event{Type: "removed", ID: w.ID})
}

// Start starts the agent of a work made with Hold, asking it first about
// the summary and the images uploaded since. Starting a started work does
// nothing.
func (s *Server) Start(id string) (api.Work, error) {
	return s.startHeld(id, "")
}

func (s *Server) startHeld(id, mode string) (api.Work, error) {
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
		// Queued works keep the originally selected agent across restarts.
		command = w.Agent
		if s.takePlanMode(id) {
			command += " " + planModeFlag
		}
		status := api.StatusRunning
		if !terminalAgent(w.Agent) && s.HookSocket != "" {
			status = api.StatusStarting
		}
		if err := s.setStatus(id, status, ""); err != nil {
			return w, err
		}
	}
	if err := s.start(w, command, s.firstPrompt(w), mode); err != nil {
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
	return s.resume(id, false, "")
}

func (s *Server) resume(id string, fresh bool, mode string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	if w.Status != api.StatusEnded {
		return w, badRequestf("task %s is %s, not ended", id, w.Status)
	}
	native := terminalAgent(w.Agent)
	if native {
		if !fresh && w.AgentSessionID == "" {
			return w, conflict("No conversation ID was reported. Start a new conversation in this task to continue.")
		}
		if _, err := agentPath(w.Agent); err != nil {
			return w, err
		}
	}
	// An ended agent's session is normally gone; make sure.
	_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
	command, prompt := w.Agent, s.firstPrompt(w)
	if w.AgentSessionID != "" || native {
		// No automatic replay when trust was declined or the first turn never started.
		prompt = ""
	} else if HasConversation(w.Folder) {
		command, prompt = "claude --continue", ""
	}
	if native && fresh {
		if err := s.Store.StartFreshAgent(id); err != nil {
			return w, err
		}
		w.AgentSessionID = ""
		s.statusChanged(id, api.StatusRunning, "")
	} else {
		status := api.StatusRunning
		if !native && s.HookSocket != "" {
			status = api.StatusStarting
		}
		if err := s.setStatus(id, status, ""); err != nil {
			return w, err
		}
	}
	if err := s.start(w, command, prompt, mode); err != nil {
		if native && fresh {
			// Setting up the pane may have failed after tmux opened it.
			_, _ = s.Tmux.Run("kill-session", "-t", "="+w.Session)
		}
		return api.Work{}, errors.Join(err, s.endAgent(w))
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
	if s.isVerifier(w.ID) {
		// The user talks first.
		return ""
	}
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
	if len(req.CopyAttachments) == 0 {
		return s.Create(req)
	}
	// The parent's attachments are found first, so a name it doesn't have
	// makes no work at all.
	parent, err := s.Store.Get(req.ParentID)
	if err != nil {
		return api.Work{}, err
	}
	var copies []api.Attachment
	for _, name := range req.CopyAttachments {
		found := false
		for _, a := range parent.Attachments {
			if a.Name == name || filepath.Base(a.Path) == name {
				copies, found = append(copies, a), true
			}
		}
		if !found {
			return api.Work{}, badRequestf("task %s has no attachment %q", parent.ID, name)
		}
	}
	start := false
	if !req.Queue && !req.Hold {
		req.Hold, start = true, true
	}
	w, err := s.Create(req)
	if err != nil {
		return w, err
	}
	for _, a := range copies {
		var data []byte
		path, err := attachmentFile(parent.Folder, a)
		if err == nil {
			data, err = os.ReadFile(path)
		}
		if err == nil {
			_, err = s.AddAttachment(w.ID, a.Name, data)
		}
		if err != nil {
			// The work never started: take it away again.
			s.mu.Lock()
			delete(s.held, w.ID)
			s.mu.Unlock()
			s.forgetPair(w.ID)
			s.abandon(w)
			return api.Work{}, err
		}
	}
	if start {
		return s.startHeld(w.ID, req.TerminalMode)
	}
	return s.Store.Get(w.ID)
}

// AddAttachment saves an image or PDF in the work's folder and lists it in its
// CLAUDE.md. A running agent is told about it once it is idle; a held one
// finds it in its first prompt.
func (s *Server) AddAttachment(id, name string, data []byte) (api.Attachment, error) {
	return s.addAttachment(id, name, data, true)
}

// The Rich Text composer includes its own references when the user presses
// Send. A pending upload must not start a separate turn in Claude.
func (s *Server) addAttachment(id, name string, data []byte, notify bool) (api.Attachment, error) {
	if err := attach.Check(data); err != nil {
		return api.Attachment{}, err
	}
	name = attach.CleanName(name)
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
	if notify && !held {
		s.tell(id, work.AttachedMessage(a), api.DeliveryAttachment)
	}
	return a, nil
}

func repoRefs(cfg setup.Config) []work.RepoRef {
	refs := make([]work.RepoRef, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		refs = append(refs, work.RepoRef{Name: r.Name, Path: r.Path})
	}
	return refs
}

// start opens the work's tmux session with the lead agent, its only pane.
// Claude is given prompt as its first message.
func (s *Server) start(w api.Work, command, prompt, mode string) error {
	if mode != "light" && mode != "dark" && (terminalAgent(w.Agent) || isClaude(command)) {
		mode = s.terminalMode()
	}
	if !terminalAgent(w.Agent) && isClaude(command) && s.HookSocket != "" {
		s.watchStart(w.ID, command, prompt, mode)
	}
	command, env, err := s.leadCommand(w, command, prompt, mode)
	if err != nil {
		return err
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
	return nil
}

// Get returns one work.
func (s *Server) Get(id string) (api.Work, error) {
	// Under amu, the work's status and its approvals are read together.
	s.amu.Lock()
	w, err := s.Store.Get(id)
	pending := s.pendingLocked(id)
	s.amu.Unlock()
	if err != nil {
		return w, err
	}
	ws := []api.Work{w}
	s.decorateAll(ws, map[string][]api.Approval{id: pending})
	return ws[0], nil
}

// SetSummary changes a work's summary and rewrites its CLAUDE.md. Branches
// already made keep their names.
func (s *Server) SetSummary(id, summary string) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return api.Work{}, badRequest("a task needs a summary")
	}
	if err := s.Store.SetSummary(id, summary); err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// SetPinned pins a work to the top of the app's sidebar, or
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

// AddRepo makes an isolated worktree. A supplied GitHub repo or PR URL
// identifies its owner even when no checkout has been registered.
func (s *Server) AddRepo(id, name string) (api.Work, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	target, err := githubForWork(w, name)
	if err != nil {
		return api.Work{}, err
	}
	var prepared func(string, string) (string, error)
	var preparedPath string
	if target.origin != "" {
		name = target.name
		for _, r := range w.Repos {
			if strings.EqualFold(r.Name, name) {
				if err := target.verify(r.Path); err != nil {
					return api.Work{}, err
				}
				return w, nil
			}
		}
		if w.Plain {
			return api.Work{}, badRequest("Use Developer mode to add a GitHub checkout to the configured code folder.")
		}
		// Cloning can take minutes. Keep the global work lock free for Chat.
		// No implicit mise trust or copying credentials from another machine.
		ref, _, err := s.repoForWithTools(name, target.origin, false)
		if err != nil {
			return api.Work{}, err
		}
		if err := target.verify(ref.Path); err != nil {
			return api.Work{}, err
		}
		repo, err := worktree.Open(ref.Path)
		if err != nil {
			return api.Work{}, err
		}
		prepared, err = repo.PrepareGitHub(target.pull)
		if err != nil {
			return api.Work{}, err
		}
		name, preparedPath = ref.Name, ref.Path
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err = s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	for _, r := range w.Repos {
		if r.Name == name {
			if err := target.verify(r.Path); err != nil {
				return api.Work{}, err
			}
			return w, nil // already there
		}
	}
	cfg := s.config()
	ref, ok := cfg.Repo(name)
	if target.origin != "" {
		if !ok || ref.Path != preparedPath || w.Status == api.StatusCompleted {
			return api.Work{}, badRequest("The repository configuration changed. Retry repo_add.")
		}
		if err := target.verify(ref.Path); err != nil {
			return api.Work{}, err
		}
	}
	if !ok && terminalAgent(w.Agent) {
		if !workdirRepoName(name) {
			return api.Work{}, badRequestf("invalid repo name %q", name)
		}
		if !w.Plain {
			ref, ok, err = s.learnWorkdirRepo(name)
			if err != nil {
				return api.Work{}, err
			}
		}
	}
	cloned := false
	if !ok {
		// On a joined machine, a repo the main has is cloned here.
		if origin := s.originFromMain(name); origin != "" {
			ref, cloned, err = s.repoFor(name, origin)
			if err != nil {
				return api.Work{}, err
			}
			ok = true
		}
	}
	if !ok {
		if terminalAgent(w.Agent) {
			return api.Work{}, badRequestf("Lasagna doesn't know a repo called %q. Retry repo_add with the full GitHub repo or PR URL, or call work_get for available checkouts.", name)
		}
		var names []string
		for _, r := range cfg.Repos {
			names = append(names, r.Name)
		}
		return api.Work{}, badRequestf("Lasagna doesn't know a repo called %q yet (it knows: %s). Retry repo_add with the full GitHub repo or PR URL.", name, strings.Join(names, ", "))
	}
	repo, err := worktree.Open(ref.Path)
	if err != nil {
		return api.Work{}, err
	}
	branch := work.Branch(w)
	path := filepath.Join(w.Folder, name)
	create := repo.Create
	if prepared != nil {
		create = prepared
	}
	if cloned {
		create = repo.CreateLocked // its git-crypt key comes from the main
	}
	if _, err := create(branch, path); err != nil {
		return api.Work{}, err
	}
	if err := s.Store.AddRepo(id, api.WorkRepo{Name: name, Path: repo.Root, Worktree: path, Branch: branch}); err != nil {
		_ = repo.Remove(path)
		return api.Work{}, err
	}
	if cloned {
		s.clonedForWork(id, name)
	}
	return s.changed(id)
}

// LinkTicket links another ticket to a work, after checking Jira knows it.
func (s *Server) LinkTicket(id string, req api.LinkTicket) (api.Work, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	key := strings.ToUpper(strings.TrimSpace(req.Key))
	if !work.IsKey(key) {
		return api.Work{}, badRequestf("%q is not an issue key", key)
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
			t.Title, t.Status, t.URL = f.Title, f.Status, webOnly(f.URL)
		}
		if err := s.Store.AddTicket(id, t); err != nil {
			return api.Work{}, err
		}
		return s.changed(id)
	}
	// Without acli the agent read the ticket with its own tools: keep what
	// it says, and when, so the UIs can show how old the status is.
	t.Title, t.Status, t.URL = strings.TrimSpace(req.Title), strings.TrimSpace(req.Status), webOnly(strings.TrimSpace(req.URL))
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
	s.emit(api.Event{Type: kind, Work: &w})
}

// StatusFor maps a Claude Code hook event to a work status. Empty means the
// event says nothing about status.
func StatusFor(event string) string {
	switch event {
	case "SessionStart", "Stop":
		return api.StatusIdle
	case "UserPromptSubmit", "PreToolUse", "PostToolUse":
		return api.StatusWorking
	case "Notification", "StopFailure":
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
		last, ok := h.Payload["last_assistant_message"].(string)
		if !ok {
			path, _ := h.Payload["transcript_path"].(string)
			last = finalReply(path)
		}
		if EndsWithQuestion(last) {
			return api.StatusNeedsInput, api.AskedDetail + lastQuestion(last)
		}
		// It goes on by itself once what it started there is done.
		if tasks, _ := h.Payload["background_tasks"].([]any); slices.ContainsFunc(tasks, func(t any) bool {
			m, _ := t.(map[string]any)
			return m["status"] == "running"
		}) {
			return status, api.BackgroundDetail
		}
		return status, ""
	case "StopFailure":
		// The turn died, and nothing goes on until someone looks.
		switch kind, _ := h.Payload["error"].(string); kind {
		case "authentication_failed", "oauth_org_not_allowed":
			return status, api.SignedOutDetail
		case "rate_limit":
			return status, "hit its usage limit"
		case "billing_error":
			return status, "is out of credit"
		}
		return status, "stopped on an error"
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
// UIs say the work waits on.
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

// finalReply is LastReply once the turn's last words are in the transcript:
// a Stop can run a moment before Claude Code writes them.
func finalReply(path string) string {
	for tries := 0; ; tries++ {
		text, done := lastReply(path)
		if done || tries == 3 {
			return text
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// LastReply is the text of Claude's last reply in a Claude Code transcript
// (JSON lines), leaving out subagents' messages. Empty when there is none
// since the last prompt, or the file can't be read.
func LastReply(path string) string {
	text, _ := lastReply(path)
	return text
}

// lastReply also says whether nothing came after the reply, so that it ends
// the turn. A file that can't be read won't get better.
func lastReply(path string) (reply string, done bool) {
	if path == "" {
		return "", true
	}
	f, err := os.Open(path)
	if err != nil {
		return "", true
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", true
	}
	start := max(info.Size()-transcriptTail, 0)
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return "", true
	}
	lines := strings.Split(string(buf), "\n")
	if start > 0 {
		lines = lines[1:] // the first line was cut by the tail
	}
	done = true
	for i := len(lines) - 1; i >= 0; i-- {
		var entry struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			IsMeta      bool   `json:"isMeta"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(lines[i]), &entry) != nil || entry.IsSidechain || entry.IsMeta ||
			entry.Type != "assistant" && entry.Type != "user" {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		listed := json.Unmarshal(entry.Message.Content, &blocks) == nil
		if entry.Type == "user" {
			done = false
			if !listed || len(blocks) > 0 && blocks[0].Type != "tool_result" {
				return "", false // what came before answered an earlier prompt
			}
			continue
		}
		if !listed {
			continue
		}
		var text []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				text = append(text, b.Text)
			}
		}
		if len(text) > 0 {
			return strings.Join(text, "\n"), done
		}
	}
	return "", done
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

// lastQuestion is what a reply that ends by asking something asks: its last
// sentence with a question mark, else its last paragraph.
func lastQuestion(reply string) string {
	var q string
	for _, l := range strings.Split(reply, "\n") {
		end := strings.LastIndex(l, "?")
		if end < 0 {
			continue
		}
		from := 0
		for _, stop := range []string{". ", "? ", "! ", ": "} {
			if i := strings.LastIndex(l[:end], stop); i >= 0 {
				from = max(from, i+len(stop))
			}
		}
		q = l[from : end+1]
	}
	if q == "" {
		paragraphs := strings.Split(strings.TrimSpace(reply), "\n\n")
		q = strings.Join(strings.Fields(paragraphs[len(paragraphs)-1]), " ")
	}
	q = strings.TrimSpace(strings.Trim(strings.TrimSpace(q), "*_#>`- "))
	if r := []rune(q); len(r) > 300 {
		q = strings.TrimSpace(string(r[:299])) + "…"
	}
	return q
}

// looksLikeList reports whether a paragraph is a numbered or bulleted list.
func looksLikeList(p string) bool {
	first := strings.TrimSpace(strings.SplitN(p, "\n", 2)[0])
	return strings.HasPrefix(first, "1.") || strings.HasPrefix(first, "- ") || strings.HasPrefix(first, "* ")
}

// Hook applies one hook event.
func (s *Server) Hook(h api.Hook) error {
	if strings.HasPrefix(h.Event, "agent-") {
		return s.recordLead(h, strings.TrimPrefix(h.Event, "agent-"))
	}
	if h.Event == "SessionStart" && h.LaunchID != "" {
		if err := s.recordLead(h, "claude"); err != nil {
			return err
		}
	}
	// What waits to be sent goes in once this handler is done: Claude
	// Code takes no input while its hook runs.
	defer s.heardHook(h)
	s.started(h.Work)
	s.hookChat(h)
	s.pairHook(h)
	if h.Event == "UserPromptSubmit" {
		s.userSpoke(h)
		if s.fromUser(h) {
			s.spoke.Store(h.Work, true)
		} else if _, noted := s.spoke.Load(h.Work); noted && !s.noted(h) {
			s.spoke.Delete(h.Work)
		}
	}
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
	if h.Event == "Stop" && status == api.StatusIdle && detail == "" {
		if _, ok := s.spoke.Load(h.Work); ok {
			if _, staged := s.TaskStages().Stages[h.Work]; staged {
				detail = api.RepliedDetail
			}
		}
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
	return nil
}

func (s *Server) setStatus(id, status, detail string) error {
	changed, err := s.Store.SetStatus(id, status, detail)
	if err != nil || !changed {
		return err
	}
	s.statusChanged(id, status, detail)
	return nil
}

func (s *Server) statusChanged(id, status, detail string) {
	s.emit(api.Event{Type: "status", ID: id, Status: status, Detail: detail})
	s.promptStatus(id, status, detail)
	s.followChat(id, status)
}

func (s *Server) endAgent(w api.Work) error {
	if err := s.setStatus(w.ID, api.StatusEnded, ""); err != nil {
		return err
	}
	if terminalAgent(w.Agent) && w.AgentSessionID == "" {
		// An ended fresh launch can make the previous conversation available again.
		if ended, err := s.Store.Get(w.ID); err == nil && ended.AgentSessionID != "" {
			s.publish("updated", ended)
		}
	}
	return nil
}

// serverOptions sets what every viewer of the agents' panes relies on: no
// delay on Escape, no status line, and the mouse.
func (s *Server) serverOptions() {
	_, _ = s.Tmux.Run("set-option", "-s", "escape-time", "0")
	_, _ = s.Tmux.Run("set-option", "-g", "status", "off")
	// Ending the work a tmux client is looking at moves the client to
	// another session instead of detaching it.
	_, _ = s.Tmux.Run("set-option", "-g", "detach-on-destroy", "off")
	// The mouse is on, unless the config turns it off (`mouse: false`).
	mouse := "on"
	if !s.config().MouseOn() {
		mouse = "off"
	}
	_, _ = s.Tmux.Run("set-option", "-g", "mouse", mouse)
}

// Delete ends a work's session and forgets it. Its folder and worktrees
// stay unless remove, which also deletes each branch git calls merged.
func (s *Server) Delete(id string, remove bool) error {
	s.control.revoke(id)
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
	s.forgetWork(id)
	s.stagesChanged()
	s.intakesChanged()
	s.projectsChanged()
	return nil
}

// reap marks works whose session is gone as ended.
func (s *Server) reap() (unlinked []codexPane) {
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	works, err := s.Store.List()
	if err != nil {
		return
	}
	out, err := s.Tmux.Run("list-sessions", "-F", "#{session_name}")
	if err != nil && !tmux.NoServer(err) {
		return
	}
	activity := map[string]int64{}
	alive := map[string]bool{}
	for _, n := range strings.Split(out, "\n") {
		alive[n] = true
	}
	// A session made before the agent was its only pane can outlive it,
	// so an agent that died, even before any hook, or whose pane was
	// killed, is found by its pane.
	panes := map[string]bool{}
	agents := map[string]string{}
	if out, err := s.Tmux.ListAllPanes("#{session_name}\t#{pane_id}\t#{@lasagna_agent}\t#{window_activity}"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			f := strings.Split(l, "\t")
			if len(f) != 4 {
				continue
			}
			activity[f[1]], _ = strconv.ParseInt(f[3], 10, 64)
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
			s.activity.Delete(w.ID)
			_ = s.endAgent(w)
		} else if terminalAgent(w.Agent) && w.Status == api.StatusRunning {
			if w.Agent == "codex" && w.AgentSessionID == "" && known && panes[agent] {
				unlinked = append(unlinked, codexPane{w, agent})
			}
			// The transcript is bound to the agent session and can advance
			// even when tmux has no pane or activity metadata for it.
			if hasNativeChat(w.Agent) {
				s.nativeNews(w)
			}
			if activity[agent] <= 0 {
				continue
			}
			level := "quiet"
			if time.Since(time.Unix(activity[agent], 0)) < 15*time.Second {
				level = "active"
			}
			if prev, _ := s.activity.Swap(w.ID, level); prev != level {
				s.publish("updated", w)
			}
		}
	}
	return unlinked
}

func (s *Server) listHandler(w http.ResponseWriter, r *http.Request) {
	var works []api.Work
	var err error
	if r.URL.Query().Get("status") == api.StatusCompleted {
		works, err = s.Store.Completed()
		names, _ := s.Store.WorkNames()
		for i := range works {
			works[i].AgentName = names[works[i].ID]
		}
	} else {
		works, err = s.AllWorks()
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
			http.Error(w, "no such task", http.StatusNotFound)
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
	if !decode(w, r, &req) {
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
	if err == nil {
		s.placeNew(wk.ID, req)
	}
	wk.NativeChat = hasNativeChat(wk.Agent)
	reply(w, http.StatusCreated, wk, err)
}

// patchHandler applies each field the body gives, in turn, and answers
// once with the work as the last change left it (or the first error). A
// blank summary next to other fields leaves the summary as it is (clients
// send one with every patch); on its own it is refused. An empty body
// changes nothing.
func (s *Server) patchHandler(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	var req api.Patch
	var given struct {
		Summary *string `json:"summary"`
	}
	if err := errors.Join(json.Unmarshal(raw, &req), json.Unmarshal(raw, &given)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	var changes []func() (api.Work, error)
	if req.BuildBox != nil {
		changes = append(changes, func() (api.Work, error) { return s.SetBuildBox(id, req.BuildBox) })
	}
	if req.Pinned != nil {
		changes = append(changes, func() (api.Work, error) { return s.SetPinned(id, *req.Pinned) })
	}
	if strings.TrimSpace(req.Summary) != "" || (len(changes) == 0 && given.Summary != nil) {
		changes = append(changes, func() (api.Work, error) { return s.SetSummary(id, req.Summary) })
	}
	if len(changes) == 0 {
		changes = append(changes, func() (api.Work, error) { return s.Get(id) })
	}
	var wk api.Work
	var err error
	for _, change := range changes {
		if wk, err = change(); err != nil {
			break
		}
	}
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) addRepoHandler(w http.ResponseWriter, r *http.Request) {
	var req api.AddRepo
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.AddRepo(r.PathValue("id"), req.Repo)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) linkTicketHandler(w http.ResponseWriter, r *http.Request) {
	var req api.LinkTicket
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.LinkTicket(r.PathValue("id"), req)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) resumeHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.resume(r.PathValue("id"), r.URL.Query().Get("fresh") == "1", r.URL.Query().Get("terminal_mode"))
	wk.NativeChat = hasNativeChat(wk.Agent)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) startHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.startHeld(r.PathValue("id"), r.URL.Query().Get("terminal_mode"))
	wk.NativeChat = hasNativeChat(wk.Agent)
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
	a, err := s.addAttachment(r.PathValue("id"), r.URL.Query().Get("name"), data, r.URL.Query().Get("draft") != "1")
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
		if fmt.Sprint(a.N) != r.PathValue("n") {
			continue
		}
		path, err := attachmentFile(wk.Folder, a)
		var data []byte
		if err == nil {
			// Uploads may since have changed on disk. Apply the size and
			// regular-file limits to automatic previews as well.
			var file *os.File
			file, _, err = openArtifact(path)
			if err == nil {
				defer file.Close()
				data, err = io.ReadAll(io.LimitReader(file, attach.MaxSize+1))
			}
		}
		if err != nil || len(data) > attach.MaxSize {
			http.Error(w, "no such attachment", http.StatusNotFound)
			return
		}
		serveAttachment(w, http.StatusOK, filepath.Base(path), data)
		return
	}
	http.Error(w, "no such attachment", http.StatusNotFound)
}

// attachmentFile is where an attachment's bytes are: its path inside the
// work's folder. A path that leads outside the folder, by .. or a link,
// is refused.
func attachmentFile(folder string, a api.Attachment) (string, error) {
	errOutside := badRequestf("attachment %d isn't in the task's folder", a.N)
	if a.Path == "" || filepath.IsAbs(a.Path) {
		return "", errOutside
	}
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(folder, a.Path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errOutside
	}
	return full, nil
}

// serveAttachment writes an attachment's bytes so a browser never runs
// them: an image type only for the images Lasagna takes (octet-stream for
// anything else), no sniffing, a sandbox, and a download for anything that
// isn't one of those images, which can open in a tab.
func serveAttachment(w http.ResponseWriter, status int, name string, data []byte) {
	h := w.Header()
	ct := attach.ContentType(data)
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	name = attach.CleanName(name)
	if name == "" {
		name = "attachment"
	}
	disposition := "attachment"
	if strings.HasPrefix(ct, "image/") {
		disposition = "inline"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.WriteHeader(status)
	_, _ = w.Write(data)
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

// statusErr is an error answered with a status of its own rather than
// errStatus's default.
type statusErr struct {
	code int
	err  error
}

func (e *statusErr) Error() string { return e.err.Error() }
func (e *statusErr) Unwrap() error { return e.err }

// badRequest is an error the person can fix by asking differently, or at
// another time: it is answered 400.
func badRequest(msg string) error { return &statusErr{http.StatusBadRequest, errors.New(msg)} }

// badRequestf is badRequest with a format.
func badRequestf(format string, a ...any) error {
	return &statusErr{http.StatusBadRequest, fmt.Errorf(format, a...)}
}

// conflict is an error about the state something is in now: it is
// answered 409.
func conflict(msg string) error { return &statusErr{http.StatusConflict, errors.New(msg)} }

// errNoJira is a ticket asked for on a machine that can't reach Jira.
var errNoJira = badRequest("this machine can't reach Jira: connect the Atlassian connector in Claude (claude.ai → Settings → Connectors) or log acli in, then run lasagna setup")

// errStatus is the status an error is answered with: its own when it has
// one, then by what it is, and 500 for anything else, a failure the
// person can't fix by asking differently.
func errStatus(err error) int {
	var se *statusErr
	var awsSignIn *cloud.AWSSignInError
	var held *heldError
	var bad *badAnswer
	switch {
	case errors.As(err, &awsSignIn):
		return http.StatusForbidden
	case errors.As(err, &se):
		return se.code
	case errors.As(err, &held):
		// A Before rule's hold: the agent reads the reason rather than a
		// server error.
		return http.StatusForbidden
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrNoArea), errors.Is(err, store.ErrNoRun), errors.Is(err, store.ErrNoPreReview),
		errors.Is(err, store.ErrNoPairItem), errors.Is(err, teammates.ErrNoTeammate), errors.Is(err, teammates.ErrNoLine),
		errors.Is(err, errNoRule), errors.Is(err, links.ErrNotFound), errors.Is(err, cloud.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, errStale), errors.Is(err, errNoPlanRound), errors.Is(err, errBuilding), errors.Is(err, errTakeState),
		errors.Is(err, errNotPending), errors.Is(err, errNothingWaits):
		return http.StatusConflict
	case errors.As(err, &bad), errors.Is(err, errNoConcerns), errors.Is(err, errNoFeedback), errors.Is(err, errRemotePlan),
		errors.Is(err, errNoProfile):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// reply answers a request: err with errStatus's status, or else v as JSON
// with status (only the status when v is nil). A rule's problems go as
// JSON, for the clients to list.
func reply(w http.ResponseWriter, status int, v any, err error) {
	var pe *ProblemsError
	switch {
	case errors.As(err, &pe):
		writeJSON(w, http.StatusBadRequest, api.WorkflowProblems{Problems: pe.Problems})
	case err != nil:
		http.Error(w, err.Error(), errStatus(err))
	case v == nil:
		w.WriteHeader(status)
	default:
		writeJSON(w, status, v)
	}
}

func (s *Server) hookHandler(w http.ResponseWriter, r *http.Request) {
	var h api.Hook
	if !decode(w, r, &h) {
		return
	}
	if err := s.Hook(h); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// emit sends events to every subscriber, in order, taking s.mu.
func (s *Server) emit(evs ...api.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range evs {
		s.broadcastLocked(ev)
	}
}

// broadcastLocked sends ev to every subscriber; the caller holds s.mu. A
// subscriber that has fallen behind loses the event rather than blocking.
// Chat and prompt events go only to the subscribers that asked for them.
func (s *Server) broadcastLocked(ev api.Event) {
	if (ev.Type == "created" || ev.Type == "updated") && ev.Work != nil && ev.Work.Status == api.StatusCompleted {
		// A completed work is gone from every list: clients drop it rather
		// than show (or add back) its record.
		debugf("event %s for completed work %s sent as removed", ev.Type, ev.Work.ID)
		ev = api.Event{Type: "removed", ID: ev.Work.ID}
	}
	if ev.Type == "removed" {
		s.control.revoke(ev.ID)
	} else if ev.Type == "updated" && ev.Work != nil && (ev.Work.Status == api.StatusEnded || ev.Work.Status == api.StatusQueued) {
		s.control.revoke(ev.Work.ID)
	}
	subs := s.subs
	if chatEvent(ev.Type) {
		subs = s.chatSubs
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
	if err := wsjson.Write(ctx, c, api.Event{Type: "snapshot", Works: works, Areas: new(s.Areas()), Stages: new(s.TaskStages()), Setups: new(s.Setups()), Intakes: new(s.Intakes()), Projects: new(s.Projects())}); err != nil {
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// maxBody is the most a JSON request body may hold. Attachments, which
// are bigger, are read by their own handlers with their own limit.
const maxBody = 1 << 20

// decode reads a JSON request body of at most maxBody bytes into v. When
// it can't, it answers 400 with the reason and returns false.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// decodeOptional is decode for a request whose body may be left out: an
// empty body leaves v as it was.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}
