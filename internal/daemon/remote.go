package daemon

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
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
	// conn is the connection while it is up, and pending the requests
	// this machine made of the main that wait for an answer, by id.
	conn    *websocket.Conn
	seq     int
	pending map[string]chan api.NodeMsg
}

// errNoMain is a request for the main made while this machine isn't
// connected to it.
var errNoMain = badRequest("this machine isn't connected to its main machine right now; try again once it is")

// askMain sends the main a request and waits for its answer. The main
// answers only the few requests it takes from a joined machine.
func (s *Server) askMain(ctx context.Context, method string, body any) (json.RawMessage, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	l := s.remote()
	ch := make(chan api.NodeMsg, 1)
	l.mu.Lock()
	c := l.conn
	if c == nil {
		l.mu.Unlock()
		return nil, errNoMain
	}
	l.seq++
	id := fmt.Sprint(l.seq)
	if l.pending == nil {
		l.pending = map[string]chan api.NodeMsg{}
	}
	l.pending[id] = ch
	l.mu.Unlock()
	forget := func() {
		l.mu.Lock()
		delete(l.pending, id)
		l.mu.Unlock()
	}
	if err := wsjson.Write(ctx, c, api.NodeMsg{ID: id, Type: "req", Method: method, Body: raw}); err != nil {
		forget()
		return nil, errNoMain
	}
	select {
	case m := <-ch:
		if m.Error != "" {
			return nil, errors.New(m.Error)
		}
		return m.Body, nil
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	}
}

// setMainConn records the connection to the main, or its end (nil): the
// requests still waiting on an ended one fail.
func (s *Server) setMainConn(c *websocket.Conn) {
	l := s.remote()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn = c
	if c != nil {
		return
	}
	for id, ch := range l.pending {
		ch <- api.NodeMsg{ID: id, Type: "res", Error: errNoMain.Error()}
		delete(l.pending, id)
	}
}

// mainAnswered hands the main's answer to the request waiting for it.
func (s *Server) mainAnswered(m api.NodeMsg) {
	l := s.remote()
	l.mu.Lock()
	ch := l.pending[m.ID]
	delete(l.pending, m.ID)
	l.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

var remoteLinks sync.Map // *Server -> *remoteLink

func (s *Server) remote() *remoteLink {
	v, _ := remoteLinks.LoadOrStore(s, &remoteLink{})
	return v.(*remoteLink)
}

// mainHost turns what `lasagna join` was given (host, host:port or a URL)
// into the main's host:port. The port defaults to the daemon's.
func mainHost(main string) (string, error) {
	m := strings.TrimSpace(main)
	m = strings.TrimPrefix(strings.TrimPrefix(m, "http://"), "https://")
	m = strings.TrimSuffix(m, "/")
	if m == "" {
		return "", badRequest("which machine? give its address, as `lasagna node invite` prints it")
	}
	if _, _, err := net.SplitHostPort(m); err != nil {
		m = net.JoinHostPort(m, "7433")
	}
	return m, nil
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

// JoinMain trades an invite for a node token and a client certificate at
// the main, over TLS checked against the pin in the invite, keeps them
// (the key and certificate in <state>/node.pem, the rest in the config)
// and connects. Joining again replaces the old main.
func (s *Server) JoinMain(ctx context.Context, req api.JoinMain) (api.RemoteStatus, error) {
	host, err := mainHost(req.Main)
	if err != nil {
		return s.RemoteStatus(), err
	}
	code, pin := nodetls.SplitInvite(req.Code)
	if pin == "" {
		return s.RemoteStatus(), badRequest("this invite has no certificate pin: the main machine runs a Lasagna from before encrypted node connections; update it there and make a new invite")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = NodeName()
	}
	keyPEM, csrPEM, err := nodetls.NewKey()
	if err != nil {
		return s.RemoteStatus(), err
	}
	body, _ := json.Marshal(api.NodeJoin{Code: code, Name: name, Version: s.Version, CSR: string(csrPEM)})
	hreq, err := http.NewRequestWithContext(ctx, "POST", "https://"+host+"/nodes/join", bytes.NewReader(body))
	if err != nil {
		return s.RemoteStatus(), err
	}
	hreq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 15 * time.Second, Transport: mainTransport(req.Socket, pin, nil)}
	resp, err := client.Do(hreq)
	if err != nil {
		return s.RemoteStatus(), explainDial(host, err)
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
	if joined.Cert == "" {
		return s.RemoteStatus(), errors.New("the main machine sent no certificate")
	}
	s.stopRemote()
	if err := nodetls.WriteFile(s.nodeCertPath(), append(keyPEM, joined.Cert...)); err != nil {
		return s.RemoteStatus(), err
	}
	rem := setup.Remote{Main: host, NodeID: joined.NodeID, Name: name, Token: joined.Token, CA: pin, Socket: req.Socket}
	if err := s.updateConfig(true, func(cfg *setup.Config) error {
		cfg.Remote = rem
		return nil
	}); err != nil {
		return s.RemoteStatus(), err
	}
	s.startRemote(rem)
	return s.RemoteStatus(), nil
}

// nodeCertPath holds this node's key and client certificate, readable by
// its user only.
func (s *Server) nodeCertPath() string { return filepath.Join(s.StateDir, "node.pem") }

// mainTransport reaches the main over TLS pinned to its authority, with
// this node's certificate when given, trying socket (a cloud machine's
// tunnel) before the main's address.
func mainTransport(socket, pin string, cert *tls.Certificate) *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if socket != "" {
				if c, err := d.DialContext(ctx, "unix", socket); err == nil {
					return c, nil
				}
			}
			return d.DialContext(ctx, network, addr)
		},
		TLSClientConfig:     nodetls.ClientConfig(pin, cert),
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

// explainDial says why the main couldn't be reached, in words for the
// cases where the plain error misleads.
func explainDial(host string, err error) error {
	switch {
	case errors.Is(err, nodetls.ErrNotPinned):
		return fmt.Errorf("the machine at %s isn't the main in this invite: its certificate doesn't match the invite's pin", host)
	case strings.Contains(err.Error(), "first record does not look like a TLS handshake"),
		strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		return fmt.Errorf("%s doesn't answer over TLS: the main machine runs a Lasagna from before encrypted node connections; update it", host)
	}
	return fmt.Errorf("can't reach %s: %w", host, err)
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

func (s *Server) setRemote(connected bool, err string) bool {
	l := s.remote()
	l.mu.Lock()
	wasConnected := l.connected
	l.connected, l.err = connected, err
	l.mu.Unlock()
	return wasConnected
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
	if r.CA == "" {
		log.Printf("main %s: connecting without encryption: this machine joined before Lasagna encrypted node connections; join again with a new invite (`lasagna node invite --name %s` on the main)", r.Main, r.Name)
	}
	for {
		err := s.remoteOnce(ctx, r, pingEvery, writeTimeout)
		connected := s.setRemote(false, "")
		if ctx.Err() != nil {
			return
		}
		var stop stopRetrying
		if errors.Is(err, errRefused) || errors.As(err, &stop) {
			s.setRemote(false, err.Error())
			log.Printf("main %s: %v", r.Main, err)
			return
		}
		if err != nil {
			s.setRemote(false, err.Error())
		}
		// A successful hello resets earlier failures, even if this connection
		// was short. A second drop should not inherit a 30-second delay.
		if connected {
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
func (s *Server) remoteOnce(ctx context.Context, r setup.Remote, interval, timeout time.Duration) error {
	c, err := s.dialMain(ctx, r)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(nodeReadLimit)
	hello, _ := json.Marshal(s.nodeInfo(r.Name))
	if err := wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "hello", Body: hello}); err != nil {
		return err
	}
	s.setRemote(true, "")
	s.setMainConn(c)
	defer s.setMainConn(nil)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// A VPN change can leave the old SSH forward open on this end even
	// after the Mac has replaced it. Cancel the read so remoteLoop dials
	// the new socket instead of waiting for the old sshd to time out.
	go pingWebSocket(ctx, stop, c, interval, timeout)
	// The main asks for its works' chat with "events.chat"; a main that
	// never asks never gets it.
	chatOn := make(chan struct{})
	var chatOnce sync.Once
	go s.pushWorks(ctx, c, chatOn)
	go s.watchLogins(ctx, c)
	if r.CA != "" {
		go s.keepNodeCert(ctx, r)
	}
	terms := newTerms(ctx, s, c)
	defer terms.closeAll()
	vite := nodeViteFeeds{server: s, conn: c, ctx: ctx, active: map[string]context.CancelFunc{}}
	for {
		var m api.NodeMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusPolicyViolation {
				// The main removed this node, or it joined again elsewhere.
				return errRefused
			}
			return err
		}
		if m.Type == "res" {
			s.mainAnswered(m)
			continue
		}
		if m.Type == "event" {
			vite.handle(m)
			continue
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
			var body any
			var err error
			if m.Method == "tunnel.open" {
				err = s.connectTunnel(ctx, r, m.Body)
			} else {
				body, err = s.serveMain(ctx, m.Method, m.Body, r.Name)
			}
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
func (s *Server) serveMain(ctx context.Context, method string, body json.RawMessage, name string) (any, error) {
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
		works, err := s.worksForMain()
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
	case "preview":
		var req previewRPC
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, previewTimeout)
		defer cancel()
		return s.workPreview(ctx, req)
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
		// A main from before approvals were dropped sends its Approvals
		// settings: there is nothing to keep them for.
		return nil, nil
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
	if !decode(w, r, &req) {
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
