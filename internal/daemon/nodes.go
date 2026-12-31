package daemon

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// A second machine joins this one, its main: `lasagna node invite` here
// makes a one-time code, `lasagna join` there trades it for a node token,
// and the node's daemon then keeps one WebSocket open to this daemon. The
// node always dials out; this daemon never connects to it or needs its
// address. Requests from here to the node, and events from the node, travel
// on that connection as api.NodeMsg.

// ErrNodeOffline means the node isn't connected.
var ErrNodeOffline = badRequest("node is offline")

// nodeReadLimit is the largest message on a node's connection: an image
// attached from the main travels in one.
const nodeReadLimit = 64 << 20

// inviteTTL is how long an invite code works.
const inviteTTL = 10 * time.Minute

// nodeHub is the main side: the invite codes not used yet and the nodes
// connected now, under mu.
type nodeHub struct {
	mu      sync.Mutex
	invites map[string]invite
	conns   map[string]*nodeConn
}

// invite is one invite code not used yet.
type invite struct {
	expires time.Time
	// name is the machine it was made for, or "" for any new name.
	name string
	// lan is set for an invite to join over the network, which keeps the
	// network listener up until it is used or expires.
	lan bool
}

// nodeConn is one connected node.
type nodeConn struct {
	id      string
	c       *websocket.Conn
	version string
	logins  []string
	// features are what the node said it can do in its hello.
	features    []string
	mu          sync.Mutex
	seq         int
	pending     map[string]chan api.NodeMsg
	previews    int           // loopback previews tied to this connection
	forwards    int           // background port forwards have their own budget
	tunnelSlots chan struct{} // shared across forwards, leaving room for relay control traffic
	viteFeeds   map[string]viteFeed
	// streams are the terminal streams open on the node, by stream id.
	streams map[string]chan api.TermMsg
	// done closes when the connection ends.
	done chan struct{}
}

var nodeHubs sync.Map // *Server -> *nodeHub

func (s *Server) hub() *nodeHub {
	v, _ := nodeHubs.LoadOrStore(s, &nodeHub{invites: map[string]invite{}, conns: map[string]*nodeConn{}})
	return v.(*nodeHub)
}

func (s *Server) inviteTTL() time.Duration {
	if s.InviteTTL > 0 {
		return s.InviteTTL
	}
	return inviteTTL
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// nodesWant reports whether the network listener must stay up for nodes:
// some joined over the network, or an invite to join that way is waiting
// to be used. Cloud machines join through their tunnel or relay to the
// loopback listener, and don't need it.
func (s *Server) nodesWant() bool {
	h := s.hub()
	h.mu.Lock()
	now := time.Now()
	waiting := false
	for code, inv := range h.invites {
		if now.After(inv.expires) {
			delete(h.invites, code)
			continue
		}
		waiting = waiting || inv.lan
	}
	h.mu.Unlock()
	if waiting {
		return true
	}
	if s.Store == nil {
		return false
	}
	lan, err := s.Store.AnyLANNode()
	return err == nil && lan
}

// Invite makes a one-time code another machine joins with. It serves this
// daemon's node listener on the network so the node can reach it, at the
// same host as the web UI's link; without a network address it names the
// loopback address, which only works from this machine. A name ties the
// invite to that machine, which may then join again under it; without
// one, the machine must join under a name not taken yet. The code carries
// the pin of this machine's node certificate authority, so the command
// the person copies is all the joining machine needs to know it reached
// this one.
func (s *Server) Invite(name string) (api.NodeInvite, error) {
	name = strings.TrimSpace(name)
	if name != "" && !validNodeName(name) {
		return api.NodeInvite{}, badRequest(nodeNameRule)
	}
	s.wmu.Lock()
	err := s.startWebLocked()
	_, port, _ := net.SplitHostPort(s.web.addr)
	s.wmu.Unlock()
	if err != nil {
		return api.NodeInvite{}, err
	}
	code, err := s.newInvite(name, true)
	if err != nil {
		return api.NodeInvite{}, err
	}
	inv := api.NodeInvite{Code: code, Expires: time.Now().Add(s.inviteTTL()).Unix()}
	host, err := s.networkHost()
	if err != nil {
		host = "127.0.0.1"
		inv.Warning = fmt.Sprintf("%v; this address only works from this machine", err)
	}
	inv.Main = net.JoinHostPort(host, port)
	inv.Command = "lasagna join " + inv.Main + " " + code
	if name != "" {
		inv.Command += " --name " + shell.Quote(name)
	}
	return inv, nil
}

// newInvite makes a one-time invite for the machine called name (""
// for any new name), as CODE.PIN. It doesn't serve this daemon on the
// network: Invite does that for an invite with lan set, while a cloud
// Lasagna machine joins through its tunnel or relay to the node socket.
func (s *Server) newInvite(name string, lan bool) (string, error) {
	pin, err := s.nodePin()
	if err != nil {
		return "", err
	}
	code := randomHex(6)
	h := s.hub()
	h.mu.Lock()
	h.invites[code] = invite{expires: time.Now().Add(s.inviteTTL()), name: name, lan: lan}
	h.mu.Unlock()
	return nodetls.JoinInvite(code, pin), nil
}

// errBadInvite is a join with an invite code that is wrong, used or
// expired.
var errBadInvite = errors.New("that invite code is wrong, used or expired: run `lasagna node invite` on the main machine for a new one")

// takeInvite uses up an invite code for a machine joining as name. An
// invite made for another name is refused and kept; so is a name already
// taken, unless the invite was made for that name (the same machine
// joining again).
func (s *Server) takeInvite(code, name string) (invite, error) {
	h := s.hub()
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, inv := range h.invites {
		if subtle.ConstantTimeCompare([]byte(c), []byte(code)) != 1 {
			continue
		}
		if !time.Now().Before(inv.expires) {
			delete(h.invites, c)
			return invite{}, errBadInvite
		}
		if inv.name != "" && inv.name != name {
			return invite{}, fmt.Errorf("that invite is for a machine called %s, not %s", inv.name, name)
		}
		if _, err := s.Store.FindNode(name); err == nil && inv.name != name {
			return invite{}, fmt.Errorf("a machine called %s has already joined: to let it join again, run `lasagna node invite --name %s` on the main machine, or join under another name", name, name)
		}
		delete(h.invites, c)
		return inv, nil
	}
	return invite{}, errBadInvite
}

// nodeNameRule is what a node's name must be.
const nodeNameRule = "a node needs a name of up to 64 characters, without spaces, : or /"

func validNodeName(name string) bool {
	return name != "" && len(name) <= 64 && !strings.ContainsAny(name, api.RemoteSep+"/ \t")
}

// joinHandler is POST /nodes/join, over the node listener's TLS: a node
// trades an invite code and a certificate request for its id, token and
// client certificate. It needs no other sign-in: the code is the proof.
func (s *Server) joinHandler(w http.ResponseWriter, r *http.Request) {
	var req api.NodeJoin
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validNodeName(name) {
		http.Error(w, nodeNameRule, http.StatusBadRequest)
		return
	}
	if r.TLS == nil || req.CSR == "" {
		http.Error(w, errNeedTLS.Error(), http.StatusUpgradeRequired)
		return
	}
	ca, err := s.nodeCA()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The request is checked before the code is used up.
	n := api.Node{ID: "n-" + randomHex(4), Name: name, Version: req.Version, Created: time.Now().Unix()}
	cert, serial, err := ca.SignNode([]byte(req.CSR), n.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	inv, err := s.takeInvite(req.Code, name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if old, err := s.Store.FindNode(name); err == nil {
		// The same machine joining again: its old token and certificate
		// stop working.
		s.dropConn(old.ID)
		s.forgetNodeWorks(old.ID)
	}
	token := randomHex(24)
	if err := s.Store.AddNode(n, hashToken(token), inv.lan, serial); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.warnVersion(n.Name, req.Version)
	s.nodesChanged()
	writeJSON(w, http.StatusOK, api.NodeJoined{NodeID: n.ID, Token: token, Cert: string(cert)})
}

func (s *Server) warnVersion(name, v string) {
	if w := s.versionWarning(v); w != "" {
		log.Printf("node %s: %s", name, w)
	}
}

func (s *Server) versionWarning(v string) string {
	if v == "" || s.Version == "" || v == s.Version {
		return ""
	}
	return fmt.Sprintf("runs %s, this machine %s", v, s.Version)
}

// connectHandler is GET /nodes/connect, over the node listener's TLS: a
// node's lasting connection, signed in with its client certificate and
// its node token.
func (s *Server) connectHandler(w http.ResponseWriter, r *http.Request) {
	n, ok := s.certNode(w, r)
	if !ok {
		return
	}
	s.serveNodeConn(w, r, n)
}

// serveNodeConn serves a signed-in node's lasting connection.
func (s *Server) serveNodeConn(w http.ResponseWriter, r *http.Request, n api.Node) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(nodeReadLimit)
	nc := &nodeConn{id: n.ID, c: c, version: n.Version, pending: map[string]chan api.NodeMsg{},
		streams: map[string]chan api.TermMsg{}, done: make(chan struct{})}
	h := s.hub()
	h.mu.Lock()
	old := h.conns[n.ID]
	h.conns[n.ID] = nc
	h.mu.Unlock()
	if old != nil {
		// A node that reconnected before its old connection timed out.
		go old.c.Close(websocket.StatusGoingAway, "replaced by a newer connection")
	}
	_ = s.Store.SeenNode(n.ID, "", time.Now().Unix())
	s.nodesChanged()
	go s.fetchNodeWorks(n)

	defer func() {
		h.mu.Lock()
		if h.conns[n.ID] == nc {
			delete(h.conns, n.ID)
		}
		h.mu.Unlock()
		nc.failPending()
		close(nc.done)
		_ = s.Store.SeenNode(n.ID, "", time.Now().Unix())
		_ = c.CloseNow()
		if !replaced(h, n.ID, nc) {
			s.nodeOffline(n.ID)
		}
		s.nodesChanged()
	}()
	ctx := r.Context()
	for {
		var m api.NodeMsg
		if err := wsjson.Read(ctx, c, &m); err != nil {
			return
		}
		switch m.Type {
		case "res":
			nc.mu.Lock()
			ch := nc.pending[m.ID]
			delete(nc.pending, m.ID)
			nc.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case "event":
			s.nodeEvent(n, nc, m)
		case "req":
			// What a joined machine may ask: that the user be asked,
			// here, to move one of its works; where a repo is cloned
			// from; that a repo it cloned for a work be offered its
			// secrets; and what a project's verifier there reads and
			// says of its project.
			if m.Method == "repo.origin" || m.Method == "repo.cloned" {
				go func(m api.NodeMsg) {
					res := api.NodeMsg{ID: m.ID, Type: "res"}
					out, err := s.nodeAsksRepo(n, m.Method, m.Body)
					if err != nil {
						res.Error = err.Error()
					} else {
						res.Body, _ = json.Marshal(out)
					}
					_ = wsjson.Write(ctx, c, res)
				}(m)
				continue
			}
			if m.Method == "project.verify" {
				go func(m api.NodeMsg) {
					res := api.NodeMsg{ID: m.ID, Type: "res"}
					out, err := s.nodeVerifies(n, m.Body)
					if err != nil {
						res.Error = err.Error()
					} else {
						res.Body, _ = json.Marshal(out)
					}
					_ = wsjson.Write(ctx, c, res)
				}(m)
				continue
			}
			if m.Method != "work.move.ask" {
				_ = wsjson.Write(ctx, c, api.NodeMsg{ID: m.ID, Type: "res", Error: "unknown method " + m.Method})
				continue
			}
			go func(m api.NodeMsg) {
				res := api.NodeMsg{ID: m.ID, Type: "res"}
				out, err := s.nodeAsksMove(n, m.Body)
				if err != nil {
					res.Error = err.Error()
				} else {
					res.Body, _ = json.Marshal(out)
				}
				_ = wsjson.Write(ctx, c, res)
			}(m)
		}
	}
}

// nodeEvent handles what a node tells this daemon unasked.
func (s *Server) nodeEvent(n api.Node, nc *nodeConn, m api.NodeMsg) {
	switch m.Method {
	case "hello":
		var info api.NodeInfo
		if json.Unmarshal(m.Body, &info) != nil {
			return
		}
		nc.mu.Lock()
		nc.version, nc.logins, nc.features = info.Version, info.Logins, info.Features
		nc.mu.Unlock()
		_ = s.Store.SeenNode(n.ID, info.Version, time.Now().Unix())
		s.nodeBack(n.ID, info)
		s.warnVersion(n.Name, info.Version)
		s.nodesChanged()
		// Ask for its works' chat and dialogs, for this daemon's chat
		// subscribers. A node from before them says it doesn't know the
		// request, which changes nothing.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = s.Call(ctx, n.ID, "events.chat", nil)
		}()
		// Subtasks that waited for this machine can move or start now.
		s.moves.retry()
		go s.advanceProjects()
		// Its copy of the rules, so they fire for its works too.
		if (api.Node{Features: info.Features}).HasFeature(FeatureWorkflows) {
			go s.pushRulesTo(n)
		}
	case "logins":
		var info api.NodeInfo
		if json.Unmarshal(m.Body, &info) != nil {
			return
		}
		nc.mu.Lock()
		same := strings.Join(nc.logins, ",") == strings.Join(info.Logins, ",")
		nc.logins = info.Logins
		nc.mu.Unlock()
		if !same {
			if len(info.Logins) > 0 {
				log.Printf("node %s: %s", n.Name, strings.Join(info.Logins, ", "))
			}
			s.nodesChanged()
		}
	case "works.changed":
		var works []api.Work
		if json.Unmarshal(m.Body, &works) == nil {
			s.setNodeWorks(n, works)
		}
	case "work.event":
		// One of the node's works' chat or dialog: told to this daemon's
		// clients under the main's id for the work.
		var ev api.Event
		if json.Unmarshal(m.Body, &ev) != nil || ev.ID == "" ||
			(ev.Type != "chat" && ev.Type != "prompt" && ev.Type != "notify" && ev.Type != "workflow") {
			return
		}
		ev.ID = RemoteID(n.Name, ev.ID)
		if ev.Notice != nil {
			ev.Notice.Work = ev.ID
		}
		if ev.Run != nil {
			ev.Run.Work = ev.ID
			s.recordRemoteRun(*ev.Run)
		}
		s.emit(ev)
	case "term.frame", "term.end":
		var t api.TermMsg
		if json.Unmarshal(m.Body, &t) == nil {
			if m.Method == "term.end" && t.Reason == "" {
				t.Reason = "the stream ended"
			}
			nc.deliver(t, m.Method == "term.end")
		}
	case viteHMRConnected, viteHMRReload, viteHMREnd:
		nc.deliverViteNotice(m)
	}
}

// clearNodeGitHubWarning updates the login report after an SSH sign-in probe.
// Later login reports from the node still take precedence.
func (s *Server) clearNodeGitHubWarning(nodeID string) {
	h := s.hub()
	h.mu.Lock()
	changed := false
	if nc := h.conns[nodeID]; nc != nil {
		nc.mu.Lock()
		if slices.Contains(nc.logins, githubLoggedOut) {
			// Node list readers may still hold the previous report.
			nc.logins = slices.DeleteFunc(slices.Clone(nc.logins), func(warning string) bool {
				return warning == githubLoggedOut
			})
			changed = true
		}
		nc.mu.Unlock()
	}
	h.mu.Unlock()
	if changed {
		s.nodesChanged()
	}
}

// replaced reports whether a newer connection of the node took over from
// nc, so its works are still live.
func replaced(h *nodeHub, id string, nc *nodeConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	cur := h.conns[id]
	return cur != nil && cur != nc
}

func (nc *nodeConn) failPending() {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	for id, ch := range nc.pending {
		ch <- api.NodeMsg{ID: id, Type: "res", Error: ErrNodeOffline.Error()}
		delete(nc.pending, id)
	}
}

// Call sends a request to a connected node and waits for its answer.
func (s *Server) Call(ctx context.Context, nodeID, method string, body any) (json.RawMessage, error) {
	h := s.hub()
	h.mu.Lock()
	nc := h.conns[nodeID]
	h.mu.Unlock()
	if nc == nil {
		return nil, ErrNodeOffline
	}
	return nc.call(ctx, method, body)
}

func (nc *nodeConn) call(ctx context.Context, method string, body any) (json.RawMessage, error) {
	var raw json.RawMessage
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	ch := make(chan api.NodeMsg, 1)
	nc.mu.Lock()
	nc.seq++
	id := fmt.Sprint(nc.seq)
	nc.pending[id] = ch
	nc.mu.Unlock()
	if err := wsjson.Write(ctx, nc.c, api.NodeMsg{ID: id, Type: "req", Method: method, Body: raw}); err != nil {
		nc.mu.Lock()
		delete(nc.pending, id)
		nc.mu.Unlock()
		return nil, ErrNodeOffline
	}
	select {
	case m := <-ch:
		if m.Error != "" {
			if m.Error == ErrNodeOffline.Error() {
				return nil, ErrNodeOffline
			}
			return nil, errors.New(m.Error)
		}
		return m.Body, nil
	case <-nc.done:
		return nil, ErrNodeOffline
	case <-ctx.Done():
		nc.mu.Lock()
		delete(nc.pending, id)
		nc.mu.Unlock()
		return nil, ctx.Err()
	}
}

// dropConn closes a node's connection, if it has one.
func (s *Server) dropConn(id string) {
	h := s.hub()
	h.mu.Lock()
	nc := h.conns[id]
	delete(h.conns, id)
	h.mu.Unlock()
	if nc != nil {
		_ = nc.c.Close(websocket.StatusPolicyViolation, "this node was removed")
		nc.failPending()
	}
}

// Nodes lists the joined nodes and which are connected.
func (s *Server) Nodes() ([]api.Node, error) {
	nodes, err := s.Store.Nodes()
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		nodes[i] = s.withLive(nodes[i])
	}
	return nodes, nil
}

// RemoveNode forgets a node by id or name: its token and certificate stop
// working and its connection closes.
func (s *Server) RemoveNode(idOrName string) error {
	n, err := s.Store.FindNode(idOrName)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteNode(n.ID); err != nil {
		return err
	}
	s.dropConn(n.ID)
	s.forgetNodeWorks(n.ID)
	// The network listener was only up for nodes: with none left, and the
	// web UI off, it goes.
	s.wmu.Lock()
	if !s.web.enabled && !s.nodesWant() {
		s.stopWebLocked()
	}
	s.wmu.Unlock()
	s.nodesChanged()
	return nil
}

// nodesChanged tells the UIs how many nodes are connected, as
// "connected/total".
func (s *Server) nodesChanged() {
	// A machine came or went: the machines list is out of date.
	s.forgetMachines()
	nodes, err := s.Nodes()
	if err != nil {
		return
	}
	s.emit(api.Event{Type: "nodes", Status: api.NodeCount(nodes)})
}

func (s *Server) nodesHandler(w http.ResponseWriter, _ *http.Request) {
	nodes, err := s.Nodes()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if nodes == nil {
		nodes = []api.Node{}
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) inviteHandler(w http.ResponseWriter, r *http.Request) {
	var req api.MakeInvite
	if !decodeOptional(w, r, &req) {
		return
	}
	inv, err := s.Invite(req.Name)
	reply(w, http.StatusOK, inv, err)
}

func (s *Server) removeNodeHandler(w http.ResponseWriter, r *http.Request) {
	err := s.RemoveNode(r.PathValue("id"))
	if errors.Is(err, store.ErrNoNode) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CloseNodes closes every node's connection, for a daemon shutting down:
// the nodes keep trying until it is back.
func (s *Server) CloseNodes() {
	h := s.hub()
	h.mu.Lock()
	conns := h.conns
	h.conns = map[string]*nodeConn{}
	h.mu.Unlock()
	for _, nc := range conns {
		_ = nc.c.Close(websocket.StatusGoingAway, "the main daemon is stopping")
		nc.failPending()
	}
}
