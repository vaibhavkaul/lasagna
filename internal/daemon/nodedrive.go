package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// Driving a joined machine's works from the main: the main's UI calls its
// own API with the "<node>:<id>" ids it shows, and the main hands each call
// to the node over the connection the node opened. The node serves them
// with its own handlers, but only the ones on its allow-list. A work's
// agent pane streams the same way, as frames down and keys up.

// ---- the main side ----

// errOldNode means the node answered that it doesn't know a request: it
// runs a Lasagna from before driving works from the main.
var errOldNode = errors.New("runs an older Lasagna: run `lasagna update` on it")

// splitRemote splits a main's id for a node's work into the node's name and
// the node's own id for it.
func splitRemote(id string) (node, local string) {
	node, local, _ = strings.Cut(id, api.RemoteSep)
	return node, local
}

// nodeNamed finds a joined node by name, and whether it is connected.
func (s *Server) nodeNamed(name string) (api.Node, bool, error) {
	n, err := s.Store.FindNode(name)
	if err != nil {
		return n, false, fmt.Errorf("no machine called %s has joined this one", name)
	}
	h := s.hub()
	h.mu.Lock()
	_, on := h.conns[n.ID]
	h.mu.Unlock()
	return n, on, nil
}

// callHTTP has a node serve one of its API calls.
func (s *Server) callHTTP(ctx context.Context, n api.Node, req api.NodeHTTP) (api.NodeHTTPRes, error) {
	var res api.NodeHTTPRes
	body, err := s.Call(ctx, n.ID, "http", req)
	if errors.Is(err, ErrNodeOffline) {
		return res, fmt.Errorf("%s is offline", n.Name)
	}
	if err != nil && strings.HasPrefix(err.Error(), "unknown method") {
		return res, fmt.Errorf("%s %w", n.Name, errOldNode)
	}
	if err != nil {
		return res, err
	}
	err = json.Unmarshal(body, &res)
	return res, err
}

// proxyKind says what a proxied call answers with, so the main can give
// the ids in it the node's prefix.
type proxyKind int

const (
	answerRaw       proxyKind = iota // nothing with ids in it
	answerWork                       // an api.Work
	answerApprovals                  // []api.Approval
	answerChat                       // an api.ChatPage: the main adds its takes
)

// remoteOr hands calls about a joined machine's work to that machine, and
// the rest to h.
func (s *Server) remoteOr(kind proxyKind, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isRemote(r.PathValue("id")) {
			s.proxy(w, r, kind)
			return
		}
		h(w, r)
	}
}

// proxy sends one API call about a node's work to the node and writes its
// answer, with the node's ids made the main's.
func (s *Server) proxy(w http.ResponseWriter, r *http.Request, kind proxyKind) {
	id := r.PathValue("id")
	name, local := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !on {
		http.Error(w, name+" is offline", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, attach.MaxSize+1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req := api.NodeHTTP{Method: r.Method, Path: strings.Replace(r.URL.Path, "/"+id, "/"+local, 1),
		Query: r.URL.RawQuery, ContentType: r.Header.Get("Content-Type"), Body: body}
	s.forward(w, r.Context(), n, req, kind)
}

// forward makes req on node n and writes its answer.
func (s *Server) forward(w http.ResponseWriter, ctx context.Context, n api.Node, req api.NodeHTTP, kind proxyKind) {
	// Completing a work removes its worktrees, which can take a while.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, err := s.callHTTP(ctx, n, req)
	if strings.HasSuffix(req.Path, "/complete") {
		debugf("node %s: complete %s: status %d, err %v", n.Name, req.Path, res.Status, err)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	out := res.Body
	if res.Status < 300 && kind == answerChat {
		out = s.chatWithTakes(n.Name, req, out)
	}
	if res.Status < 300 {
		out = remoteAnswer(n.Name, kind, out)
		if kind == answerWork {
			// The node's list of its works comes a moment later; keep this
			// one now, so a work just made there can be opened at once. A
			// completed one is dropped now instead: completing it again
			// changes nothing there, so no new list would come to drop it.
			var wk api.Work
			if json.Unmarshal(out, &wk) == nil && wk.ID != "" {
				s.keepNodeWork(n, wk)
			}
		}
	}
	if res.ContentType != "" {
		w.Header().Set("Content-Type", res.ContentType)
	}
	w.WriteHeader(res.Status)
	_, _ = w.Write(out)
}

// remoteAnswer gives the ids in a node's answer the node's prefix.
func remoteAnswer(node string, kind proxyKind, body []byte) []byte {
	switch kind {
	case answerWork:
		var wk api.Work
		if json.Unmarshal(body, &wk) == nil && wk.ID != "" {
			b, _ := json.Marshal(asRemote(node, wk))
			return b
		}
	case answerApprovals:
		var as []api.Approval
		if json.Unmarshal(body, &as) == nil {
			for i := range as {
				as[i].Work = RemoteID(node, as[i].Work)
				as[i].ID = RemoteID(node, as[i].ID)
			}
			b, _ := json.Marshal(as)
			return b
		}
	}
	return body
}

// createRemote makes a work on the joined machine req.Node names. A parent
// on another machine can't be linked there: its handoff still goes.
func (s *Server) createRemote(w http.ResponseWriter, r *http.Request, req api.CreateWork) {
	n, on, err := s.nodeNamed(req.Node)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !on {
		http.Error(w, req.Node+" is offline", http.StatusServiceUnavailable)
		return
	}
	req.Node = ""
	if node, local := splitRemote(req.ParentID); isRemote(req.ParentID) && node == n.Name {
		req.ParentID = local
	} else {
		req.ParentID, req.CopyAttachments = "", nil
	}
	body, _ := json.Marshal(req)
	s.forward(w, r.Context(), n, api.NodeHTTP{Method: "POST", Path: "/works", ContentType: "application/json", Body: body}, answerWork)
}

// mirrorSession is the tmux session on the main that shows a node's work.
// tmux names can't hold ":" or ".".
func mirrorSession(remoteID string) string {
	return "r-" + strings.NewReplacer(api.RemoteSep, "-", ".", "_").Replace(remoteID)
}

// Mirror makes sure the main has a session showing a node's work: the
// main's rail, the node's agent pane streamed by `lasagna attach`, and the
// work pane, laid out as a local work's. It returns the session's name.
func (s *Server) Mirror(ctx context.Context, id string) (string, error) {
	if !isRemote(id) {
		return "", errors.New("only another machine's work has a mirror")
	}
	if _, ok := s.remoteWork(ctx, id); !ok {
		return "", fmt.Errorf("no such work %s", id)
	}
	if s.AttachCommand == "" {
		return "", errors.New("this daemon can't show another machine's works")
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	session := mirrorSession(id)
	if _, err := s.Tmux.Run("has-session", "-t", "="+session); err == nil {
		return session, nil
	}
	home, _ := os.UserHomeDir()
	w := api.Work{ID: id, Session: session, Folder: home}
	if err := s.start(w, s.AttachCommand+" "+tmux.Quote(id), ""); err != nil {
		_, _ = s.Tmux.Run("kill-session", "-t", "="+session)
		return "", err
	}
	return session, nil
}

// dropMirror closes the session showing a node's work that is gone.
func (s *Server) dropMirror(id string) {
	if s.AttachCommand == "" {
		return
	}
	_, _ = s.Tmux.Run("kill-session", "-t", "="+mirrorSession(id))
}

func (s *Server) mirrorHandler(w http.ResponseWriter, r *http.Request) {
	session, err := s.Mirror(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, api.Mirror{Session: session})
}

// deliver hands a frame or the end of a stream to whoever reads it.
func (nc *nodeConn) deliver(t api.TermMsg, end bool) {
	nc.mu.Lock()
	ch := nc.streams[t.Stream]
	nc.mu.Unlock()
	if ch == nil {
		return
	}
	if end {
		select {
		case ch <- t:
		case <-time.After(time.Second):
		}
		return
	}
	// A frame is the whole screen: one that can't keep up is skipped.
	select {
	case ch <- t:
	default:
	}
}

func (nc *nodeConn) openStream(id string) chan api.TermMsg {
	ch := make(chan api.TermMsg, 8)
	nc.mu.Lock()
	nc.streams[id] = ch
	nc.mu.Unlock()
	return ch
}

func (nc *nodeConn) closeStream(id string) {
	nc.mu.Lock()
	delete(nc.streams, id)
	nc.mu.Unlock()
}

// remoteScreen is GET /works/{id}/screen for a node's work: the same
// stream as a local work's, relayed from the node.
func (s *Server) remoteScreen(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name, local := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	h := s.hub()
	h.mu.Lock()
	nc := h.conns[n.ID]
	h.mu.Unlock()
	if !on || nc == nil {
		http.Error(w, name+" is offline", http.StatusServiceUnavailable)
		return
	}
	sid := randomHex(8)
	frames := nc.openStream(sid)
	defer nc.closeStream(sid)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	call := func(method string, m api.TermMsg) error {
		m.Stream = sid
		cctx, done := context.WithTimeout(ctx, 15*time.Second)
		defer done()
		_, err := s.Call(cctx, n.ID, method, m)
		if err != nil && strings.HasPrefix(err.Error(), "unknown method") {
			return fmt.Errorf("%s %w", name, errOldNode)
		}
		return err
	}
	if err := call("term.open", api.TermMsg{ID: local}); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() {
		cctx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, _ = s.Call(cctx, n.ID, "term.close", api.TermMsg{Stream: sid})
	}()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	go keepAlive(ctx, cancel, c)

	// Keys go on without the reader waiting for each one's round trip;
	// what is typed meanwhile goes over in one call, still in order.
	keys := &keyQueue{send: func(op paneOp) {
		var err error
		switch {
		case op.live:
			err = call("term.live", api.TermMsg{})
		case op.lines != 0:
			err = call("term.scroll", api.TermMsg{Lines: op.lines})
		default:
			err = call("term.input", api.TermMsg{Data: string(op.data)})
		}
		if errors.Is(err, ErrNodeOffline) {
			cancel()
		}
	}}
	go func() {
		defer cancel()
		for {
			var m screenMsg
			if err := wsjson.Read(ctx, c, &m); err != nil {
				return
			}
			switch m.T {
			case "input":
				keys.add(m.Data)
			case "scroll":
				keys.scroll(m.Lines)
			case "live":
				keys.live()
			case "fit":
				err = call("term.fit", api.TermMsg{Cols: m.Cols, Rows: m.Rows})
			case "unfit":
				err = call("term.unfit", api.TermMsg{})
			}
			if errors.Is(err, ErrNodeOffline) {
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-nc.done:
			_ = c.Close(websocket.StatusGoingAway, name+" is offline")
			return
		case t := <-frames:
			if t.Reason != "" {
				_ = c.Close(websocket.StatusNormalClosure, t.Reason)
				return
			}
			wctx, done := context.WithTimeout(ctx, writeTimeout)
			err := c.Write(wctx, websocket.MessageText, t.Frame)
			done()
			if err != nil {
				return
			}
		}
	}
}

// ---- the node side ----

// mainMux is the node's allow-list of API calls the main may make about its
// works: reading and changing them, starting, completing, approvals, and
// typing into their agents. Nothing about this machine's setup, its nodes,
// the web UI, hooks or the agents' own tools.
func (s *Server) mainMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /works", s.createForMain)
	mux.HandleFunc("GET /works/{id}", s.getHandler)
	mux.HandleFunc("GET /works/{id}/commands", s.commandsHandler)
	mux.HandleFunc("GET /helpers", s.helpersHandler)
	mux.HandleFunc("PATCH /works/{id}", s.patchHandler)
	mux.HandleFunc("POST /works/{id}/complete", s.completeHandler)
	mux.HandleFunc("GET /works/{id}/unsaved", s.unsavedHandler)
	mux.HandleFunc("POST /works/{id}/repos", s.addRepoHandler)
	mux.HandleFunc("POST /works/{id}/tickets", s.linkTicketHandler)
	mux.HandleFunc("POST /works/{id}/start", s.startHandler)
	mux.HandleFunc("POST /works/{id}/resume", s.resumeHandler)
	mux.HandleFunc("POST /works/{id}/attachments", s.attachmentHandler)
	mux.HandleFunc("GET /works/{id}/attachments/{n}", s.attachmentFileHandler)
	mux.HandleFunc("POST /works/{id}/links", s.addLinkHandler)
	mux.HandleFunc("DELETE /works/{id}/links/{n}", s.deleteLinkHandler)
	mux.HandleFunc("POST /works/{id}/linked-prs", s.linkPRHandler)
	mux.HandleFunc("DELETE /works/{id}/linked-prs", s.unlinkPRHandler)
	mux.HandleFunc("GET /works/{id}/approvals", s.approvalsHandler)
	mux.HandleFunc("POST /approvals/{id}", s.decideHandler)
	mux.HandleFunc("POST /works/{id}/send", s.sendHandler)
	mux.HandleFunc("POST /works/{id}/keys", s.keysHandler)
	mux.HandleFunc("GET /works/{id}/chat", s.chatHandler)
	mux.HandleFunc("GET /works/{id}/prompt", s.promptHandler)
	mux.HandleFunc("GET /works/{id}/mode", s.modeHandler)
	mux.HandleFunc("GET /works/{id}/diff", s.diffHandler)
	mux.HandleFunc("POST /works/{id}/prompt", s.answerHandler)
	mux.HandleFunc("GET /works/{id}/workflow-runs", s.runsHandler)
	mux.HandleFunc("POST /works/{id}/workflow-runs/{run}/{do}", s.runActionHandler)
	mux.HandleFunc("PUT /works/{id}/reviewers-note", s.reviewersNoteHandler)
	return mux
}

// createForMain makes a work the main asked for. Its agent is always
// Claude: the main can't choose what runs here.
func (s *Server) createForMain(w http.ResponseWriter, r *http.Request) {
	var req api.CreateWork
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Command, req.Node = "", ""
	wk, err := s.CreateWork(req)
	reply(w, http.StatusCreated, wk, err)
}

// serveForMain serves one API call the main made, if the allow-list has it.
func (s *Server) serveForMain(req api.NodeHTTP) api.NodeHTTPRes {
	if !strings.HasPrefix(req.Path, "/") {
		return api.NodeHTTPRes{Status: http.StatusBadRequest, Body: []byte("bad path")}
	}
	target := req.Path
	if req.Query != "" {
		target += "?" + req.Query
	}
	r, err := http.NewRequest(req.Method, "http://node"+target, bytes.NewReader(req.Body))
	if err != nil {
		return api.NodeHTTPRes{Status: http.StatusBadRequest, Body: []byte(err.Error())}
	}
	if req.ContentType != "" {
		r.Header.Set("Content-Type", req.ContentType)
	}
	mux := s.mainMux()
	if _, pattern := mux.Handler(r); pattern == "" {
		return api.NodeHTTPRes{Status: http.StatusForbidden, Body: []byte("not something the main machine may do here")}
	}
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	mux.ServeHTTP(rec, r)
	return api.NodeHTTPRes{Status: rec.status, ContentType: rec.header.Get("Content-Type"), Body: rec.body.Bytes()}
}

// recorder keeps a handler's answer.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.body.Write(b)
}

// terms is the terminal streams the main has open on this node, for one
// connection to it.
type terms struct {
	ctx context.Context
	s   *Server
	c   *websocket.Conn
	mu  sync.Mutex
	by  map[string]*termStream
}

type termStream struct {
	v      *paneView
	cancel context.CancelFunc
}

func newTerms(ctx context.Context, s *Server, c *websocket.Conn) *terms {
	return &terms{ctx: ctx, s: s, c: c, by: map[string]*termStream{}}
}

// serve handles one term.* request.
func (t *terms) serve(method string, body json.RawMessage) error {
	var m api.TermMsg
	if err := json.Unmarshal(body, &m); err != nil {
		return err
	}
	if m.Stream == "" {
		return errors.New("which stream?")
	}
	if method == "term.open" {
		return t.open(m)
	}
	t.mu.Lock()
	st := t.by[m.Stream]
	t.mu.Unlock()
	if st == nil {
		if method == "term.close" {
			return nil
		}
		return errors.New("no such stream")
	}
	switch method {
	case "term.input":
		st.v.input(m.Data)
	case "term.fit":
		st.v.fit(m.Cols, m.Rows)
	case "term.unfit":
		st.v.unfit()
	case "term.scroll":
		st.v.scroll(m.Lines)
	case "term.live":
		st.v.live()
	case "term.close":
		t.close(m.Stream)
	default:
		return fmt.Errorf("unknown method %s", method)
	}
	return nil
}

// open starts sending a work's agent pane to the main.
func (t *terms) open(m api.TermMsg) error {
	wk, err := t.s.Store.Get(m.ID)
	if err != nil {
		return errors.New("no such work")
	}
	v, err := t.s.paneView(wk)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(t.ctx)
	t.mu.Lock()
	if old := t.by[m.Stream]; old != nil {
		old.cancel()
	}
	st := &termStream{v: v, cancel: cancel}
	t.by[m.Stream] = st
	t.mu.Unlock()
	go func() {
		send := func(method string, msg api.TermMsg) error {
			msg.Stream = m.Stream
			b, _ := json.Marshal(msg)
			return wsjson.Write(ctx, t.c, api.NodeMsg{Type: "event", Method: method, Body: b})
		}
		err := v.frames(ctx, func(frame []byte) error { return send("term.frame", api.TermMsg{Frame: frame}) })
		if errors.Is(err, errPaneGone) {
			_ = send("term.end", api.TermMsg{Reason: errPaneGone.Error()})
		}
		t.closeStream(m.Stream, st)
	}()
	return nil
}

// close ends a stream and gives the window's size back.
func (t *terms) close(id string) {
	t.mu.Lock()
	st := t.by[id]
	delete(t.by, id)
	t.mu.Unlock()
	if st != nil {
		st.cancel()
		st.v.unfit()
	}
}

// closeStream ends st, and forgets it only while it is still the stream
// under id: a stream opened again under the same id replaces it.
func (t *terms) closeStream(id string, st *termStream) {
	t.mu.Lock()
	if t.by[id] == st {
		delete(t.by, id)
	}
	t.mu.Unlock()
	st.cancel()
	st.v.unfit()
}

// closeAll ends every stream, for a connection that dropped.
func (t *terms) closeAll() {
	t.mu.Lock()
	ids := make([]string, 0, len(t.by))
	for id := range t.by {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	for _, id := range ids {
		t.close(id)
	}
}
