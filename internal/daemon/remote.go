package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// The node side: this machine joined another, its main, and keeps one
// connection open to it, so the main can reach this machine's works without
// ever connecting here. The node works on its own whether or not the main
// is up.

// remoteLink is the connection to the main, under mu.
type remoteLink struct {
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	connected bool
	err       string
}

var remoteLinks sync.Map // *Server -> *remoteLink

func (s *Server) remote() *remoteLink {
	v, _ := remoteLinks.LoadOrStore(s, &remoteLink{})
	return v.(*remoteLink)
}

// mainURL turns what `lasagna join` was given (host, host:port or a URL)
// into the main's base URL. The port defaults to the daemon's.
func mainURL(main string) (string, error) {
	m := strings.TrimSpace(main)
	m = strings.TrimPrefix(strings.TrimPrefix(m, "http://"), "https://")
	m = strings.TrimSuffix(m, "/")
	if m == "" {
		return "", errors.New("which machine? give its address, as `lasagna node invite` prints it")
	}
	if _, _, err := net.SplitHostPort(m); err != nil {
		m = net.JoinHostPort(m, "7433")
	}
	return "http://" + m, nil
}

// NodeName is what a machine is called on its main unless told otherwise:
// its short host name.
func NodeName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "node"
	}
	return strings.SplitN(h, ".", 2)[0]
}

// JoinMain trades an invite code for a node token at the main, keeps both
// in the config and connects. Joining again replaces the old main.
func (s *Server) JoinMain(ctx context.Context, req api.JoinMain) (api.RemoteStatus, error) {
	base, err := mainURL(req.Main)
	if err != nil {
		return s.RemoteStatus(), err
	}
	if _, err := setup.Load(s.StateDir); err != nil {
		return s.RemoteStatus(), errors.New("this machine isn't set up yet: run `lasagna setup` first")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = NodeName()
	}
	body, _ := json.Marshal(api.NodeJoin{Code: strings.TrimSpace(req.Code), Name: name, Version: s.Version})
	hreq, err := http.NewRequestWithContext(ctx, "POST", base+"/nodes/join", bytes.NewReader(body))
	if err != nil {
		return s.RemoteStatus(), err
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(hreq)
	if err != nil {
		return s.RemoteStatus(), fmt.Errorf("can't reach %s: %w", strings.TrimPrefix(base, "http://"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<12))
		return s.RemoteStatus(), &refusedJoin{strings.TrimSpace(string(msg))}
	}
	var joined api.NodeJoined
	if err := json.NewDecoder(resp.Body).Decode(&joined); err != nil {
		return s.RemoteStatus(), err
	}
	s.stopRemote()
	rem := setup.Remote{Main: strings.TrimPrefix(base, "http://"), NodeID: joined.NodeID, Name: name, Token: joined.Token}
	if err := s.updateConfig(false, func(cfg *setup.Config) error {
		cfg.Remote = rem
		return nil
	}); err != nil {
		return s.RemoteStatus(), err
	}
	s.startRemote(rem)
	return s.RemoteStatus(), nil
}

// LeaveMain disconnects from the main and forgets it.
func (s *Server) LeaveMain() error {
	s.stopRemote()
	l := s.remote()
	l.mu.Lock()
	l.err = ""
	l.mu.Unlock()
	if err := s.updateConfig(false, func(cfg *setup.Config) error {
		if cfg.Remote.Main == "" {
			return errNoChange
		}
		cfg.Remote = setup.Remote{}
		return nil
	}); err != nil && !errors.Is(err, errNoChange) && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RestoreRemote connects to the main this machine joined, if any, when the
// daemon starts.
func (s *Server) RestoreRemote() {
	cfg, err := setup.Load(s.StateDir)
	if err != nil || cfg.Remote.Main == "" || cfg.Remote.Token == "" {
		return
	}
	s.startRemote(cfg.Remote)
}

// StopRemote closes the connection to the main without forgetting it, for
// a daemon that is shutting down.
func (s *Server) StopRemote() { s.stopRemote() }

// RemoteStatus says which main this machine joined and whether it is
// connected.
func (s *Server) RemoteStatus() api.RemoteStatus {
	cfg, _ := setup.Load(s.StateDir)
	l := s.remote()
	l.mu.Lock()
	defer l.mu.Unlock()
	return api.RemoteStatus{Main: cfg.Remote.Main, NodeID: cfg.Remote.NodeID, Name: cfg.Remote.Name,
		Connected: l.connected, Error: l.err}
}

func (s *Server) startRemote(r setup.Remote) {
	l := s.remote()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	l.mu.Lock()
	l.cancel, l.done, l.err = cancel, done, ""
	l.mu.Unlock()
	go func() {
		defer close(done)
		s.remoteLoop(ctx, r)
	}()
}

func (s *Server) stopRemote() {
	l := s.remote()
	l.mu.Lock()
	cancel, done := l.cancel, l.done
	l.cancel, l.done = nil, nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Server) setRemote(connected bool, err string) {
	l := s.remote()
	l.mu.Lock()
	l.connected, l.err = connected, err
	l.mu.Unlock()
}

// refusedJoin is the main's no to a join, with its reason.
type refusedJoin struct{ reason string }

func (e *refusedJoin) Error() string { return "the main machine said no: " + e.reason }

// errRefused means the main no longer knows this node's token: it was
// removed there, so retrying can't help.
var errRefused = errors.New("the main machine refused this node (removed there?): run `lasagna join` again with a new invite")

// remoteLoop keeps the connection to the main up, waiting longer after
// each failed try, until ctx ends or the main refuses the token.
func (s *Server) remoteLoop(ctx context.Context, r setup.Remote) {
	min, max := s.ReconnectMin, s.ReconnectMax
	if min <= 0 {
		min = time.Second
	}
	if max <= 0 {
		max = 30 * time.Second
	}
	wait := min
	for {
		start := time.Now()
		err := s.remoteOnce(ctx, r)
		s.setRemote(false, "")
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errRefused) {
			s.setRemote(false, err.Error())
			log.Printf("main %s: %v", r.Main, err)
			return
		}
		if err != nil {
			s.setRemote(false, err.Error())
		}
		// A connection that stayed up a while starts the waits over.
		if time.Since(start) > max {
			wait = min
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if wait *= 2; wait > max {
			wait = max
		}
	}
}

// remoteOnce makes one connection to the main and serves its requests until
// it drops.
func (s *Server) remoteOnce(ctx context.Context, r setup.Remote) error {
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	c, resp, err := websocket.Dial(dctx, "ws://"+r.Main+"/nodes/connect", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + r.Token}},
	})
	cancel()
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return errRefused
		}
		return fmt.Errorf("can't reach %s: %w", r.Main, err)
	}
	defer c.CloseNow()
	c.SetReadLimit(nodeReadLimit)
	hello, _ := json.Marshal(s.nodeInfo(r.Name))
	if err := wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "hello", Body: hello}); err != nil {
		return err
	}
	s.setRemote(true, "")
	pctx, stop := context.WithCancel(ctx)
	defer stop()
	// The main asks for its works' chat with "events.chat"; a main that
	// never asks never gets it.
	chatOn := make(chan struct{})
	var chatOnce sync.Once
	go s.pushWorks(pctx, c, chatOn)
	go s.watchLogins(pctx, c)
	terms := newTerms(pctx, s, c)
	defer terms.closeAll()
	for {
		var m api.NodeMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusPolicyViolation {
				// The main removed this node, or it joined again elsewhere.
				return errRefused
			}
			return err
		}
		if m.Type != "req" {
			continue
		}
		if m.Method == "events.chat" {
			chatOnce.Do(func() { close(chatOn) })
			_ = wsjson.Write(ctx, c, api.NodeMsg{ID: m.ID, Type: "res"})
			continue
		}
		if strings.HasPrefix(m.Method, "term.") {
			// In order, as they came: they are keystrokes.
			res := api.NodeMsg{ID: m.ID, Type: "res"}
			if err := terms.serve(m.Method, m.Body); err != nil {
				res.Error = err.Error()
			}
			_ = wsjson.Write(ctx, c, res)
			continue
		}
		go func(m api.NodeMsg) {
			res := api.NodeMsg{ID: m.ID, Type: "res"}
			body, err := s.serveMain(m.Method, m.Body, r.Name)
			if err != nil {
				res.Error = err.Error()
			} else if body != nil {
				res.Body, _ = json.Marshal(body)
			}
			_ = wsjson.Write(ctx, c, res)
		}(m)
	}
}

// serveMain answers one request from the main.
func (s *Server) serveMain(method string, body json.RawMessage, name string) (any, error) {
	switch method {
	case "ping":
		return map[string]bool{"pong": true}, nil
	case "info":
		return s.nodeInfo(name), nil
	case "machine.info":
		// How busy this machine is, for the main's Machines view.
		st := s.Machine()
		st.Name = name
		return st, nil
	case "works.list":
		works, err := s.Works()
		if works == nil {
			works = []api.Work{}
		}
		return works, err
	case "work.get":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return s.Get(req.ID)
	case "update":
		return s.updateSelf()
	case "work.move.out":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return s.MoveOut(req.ID, name)
	case "work.move.in":
		var b api.MoveBundle
		if err := json.Unmarshal(body, &b); err != nil {
			return nil, err
		}
		return s.MoveIn(b)
	case "work.move.check":
		var req api.MoveCheckRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return s.MoveCheck(req.Repos)
	case "work.move.done":
		var req api.MoveDone
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return s.MoveDone(req.ID, req.To)
	case "workflows.set":
		// The main's rules, fired here for this machine's works.
		return nil, s.setMainRules(body)
	case "approvals.set":
		// The main's Approvals settings, for this machine's works.
		return nil, s.setMainApprovals(body)
	case "http":
		var req api.NodeHTTP
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return s.serveForMain(req), nil
	}
	return nil, fmt.Errorf("unknown method %s", method)
}

func (s *Server) nodeInfo(name string) api.NodeInfo {
	host, _ := os.Hostname()
	info := api.NodeInfo{Name: name, Hostname: host, Version: s.Version, Logins: s.cachedLogins(),
		Features: nodeFeatures, UpdateNote: s.updateNote()}
	if s.Store != nil {
		if works, err := s.Store.List(); err == nil {
			info.Works = len(works)
		}
	}
	return info
}

func (s *Server) remoteHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.RemoteStatus())
}

func (s *Server) joinMainHandler(w http.ResponseWriter, r *http.Request) {
	var req api.JoinMain
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, err := s.JoinMain(r.Context(), req)
	var refused *refusedJoin
	if errors.As(err, &refused) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) leaveMainHandler(w http.ResponseWriter, _ *http.Request) {
	if err := s.LeaveMain(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.RemoteStatus())
}
