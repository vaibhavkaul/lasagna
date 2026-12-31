package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
)

// Driving a joined machine's works from the main: the main's UI calls its
// own API with the "<node>:<id>" ids it shows, and the main hands each call
// to the node over the connection the node opened. The node serves them
// with its own handlers, but only the ones on its allow-list. A work's
// agent pane streams the same way, as frames down and keys up.

// ---- the main side ----

// errOldNode means the node answered that it doesn't know a request: it
// runs a Lasagna from before driving works from the main.
var errOldNode = badRequest("runs an older Lasagna: run `lasagna update` on it")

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
		return n, false, badRequestf("no machine called %s has joined this one", name)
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
	s.forwardTerminalMode(&req)
	body, err := s.Call(ctx, n.ID, "http", req)
	if errors.Is(err, ErrNodeOffline) {
		return res, badRequestf("%s is offline", n.Name)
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
	answerArtifact                   // a work's downloadable file
	answerPassive                    // JSON reads that must never wake a machine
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
	if s.offlineRequest(w, r, n, on) {
		return
	}
	woke := false
	// Receipt checks and automatic attachment previews must never start a machine.
	_, preview := attachmentNumber(api.NodeHTTP{Method: r.Method, Path: r.URL.Path})
	if !on && kind != answerArtifact && kind != answerPassive && r.PathValue("message") == "" && !preview {
		// A sleeping Lasagna machine wakes for its work.
		on = s.wakeForNode(r.Context(), name)
		woke = on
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
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/send") && (woke || s.justWoke(name)) {
		body = asDelivery(body)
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
		if !strings.Contains(req.Query, "after=") {
			out = s.appendHeld(n, req.Path, out)
		}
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
				// A work made there starts in the area and at the priority
				// it was made with, which only this machine knows.
				var made api.CreateWork
				if req.Method == http.MethodPost && req.Path == "/works" && json.Unmarshal(req.Body, &made) == nil {
					s.placeNew(wk.ID, made)
				}
			}
		}
	}
	// The node's own Content-Type is never passed on: this machine decides
	// what its answer is served as.
	if kind == answerArtifact && res.Status == http.StatusOK {
		if len(out) > attach.MaxSize {
			http.Error(w, "artifact is too large", http.StatusBadGateway)
			return
		}
		query, _ := url.ParseQuery(req.Query)
		serveArtifact(w, res.FileName, out, query.Get("download") == "1" || strings.HasSuffix(req.Path, "/static"))
		return
	}
	if n, ok := attachmentNumber(req); ok && res.Status < 300 {
		ext, _ := attach.Sniff(out)
		serveAttachment(w, res.Status, "attachment-"+n+ext, out)
		return
	}
	if strings.HasSuffix(req.Path, "/interaction") || strings.HasSuffix(req.Path, "/artifacts") || strings.Contains(req.Path, "/artifacts/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if res.Status < 300 {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.WriteHeader(res.Status)
	_, _ = w.Write(out)
}

// attachmentNumber is the attachment a call fetches (GET
// /works/{id}/attachments/{n}), when it is one: only its digits.
func attachmentNumber(req api.NodeHTTP) (string, bool) {
	f := strings.Split(strings.Trim(req.Path, "/"), "/")
	if req.Method != http.MethodGet || len(f) != 4 || f[0] != "works" || f[2] != "attachments" || f[3] == "" {
		return "", false
	}
	for _, c := range f[3] {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return f[3], true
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
		on = s.wakeForNode(r.Context(), req.Node)
	}
	if !on {
		http.Error(w, req.Node+" is offline", http.StatusServiceUnavailable)
		return
	}
	if req.Agent != "" && req.Agent != "claude" {
		if err := s.checkNodeAgent(r.Context(), n, req.Agent); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	req.Node = ""
	if req.Plain == nil {
		// The joined machine follows this one's Your Lasagna.
		plain := !s.Use().Show.Repos
		req.Plain = &plain
	}
	if node, local := splitRemote(req.ParentID); isRemote(req.ParentID) && node == n.Name {
		req.ParentID = local
	} else {
		req.ParentID, req.CopyAttachments = "", nil
	}
	body, _ := json.Marshal(req)
	s.forward(w, r.Context(), n, api.NodeHTTP{Method: "POST", Path: "/works", ContentType: "application/json", Body: body}, answerWork)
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
	if !on {
		on = s.wakeForNode(r.Context(), name)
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
	mux.HandleFunc("GET /agents", s.localAgentsHandler)
	mux.HandleFunc("POST /works", s.createForMain)
	mux.HandleFunc("GET /works/{id}", s.getHandler)
	mux.HandleFunc("GET /works/{id}/commands", s.commandsHandler)
	mux.HandleFunc("GET /helpers", s.helpersHandler)
	mux.HandleFunc("PATCH /works/{id}", s.patchHandler)
	mux.HandleFunc("PUT /works/{id}/agent-name", s.renameAgentHandler)
	mux.HandleFunc("POST /works/{id}/complete", s.completeHandler)
	mux.HandleFunc("GET /works/{id}/unsaved", s.unsavedHandler)
	mux.HandleFunc("GET /works/{id}/output/files", s.outputFilesHandler)
	mux.HandleFunc("POST /works/{id}/repos", s.addRepoHandler)
	mux.HandleFunc("POST /works/{id}/repo-secrets", s.repoSecretsHandler)
	mux.HandleFunc("POST /works/{id}/tickets", s.linkTicketHandler)
	mux.HandleFunc("POST /works/{id}/start", s.startHandler)
	mux.HandleFunc("POST /works/{id}/resume", s.resumeHandler)
	mux.HandleFunc("POST /works/{id}/stop", s.stopHandler)
	mux.HandleFunc("POST /works/{id}/attachments", s.attachmentHandler)
	mux.HandleFunc("GET /works/{id}/attachments/{n}", s.attachmentFileHandler)
	mux.HandleFunc("GET /works/{id}/artifacts", s.artifactListHandler)
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}", s.artifactFileHandler)
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/static", s.artifactFileHandler)
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions", s.artifactVersionsHandler)
	mux.HandleFunc("POST /works/{id}/artifacts/{artifact}/versions", s.saveArtifactVersionHandler)
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions/{revision}", s.artifactVersionHandler)
	mux.HandleFunc("GET /works/{id}/artifacts/{artifact}/versions/{revision}/static", s.artifactVersionHandler)
	mux.HandleFunc("DELETE /works/{id}/artifacts/{artifact}/versions/{revision}", s.deleteArtifactVersionHandler)
	mux.HandleFunc("POST /works/{id}/links", s.addLinkHandler)
	mux.HandleFunc("DELETE /works/{id}/links/{n}", s.deleteLinkHandler)
	mux.HandleFunc("PATCH /works/{id}/links/{n}", s.renameLinkHandler)
	mux.HandleFunc("GET /works/{id}/servers", s.serversHandler)
	mux.HandleFunc("GET /works/{id}/servers/listeners", s.listenersHandler)
	mux.HandleFunc("POST /works/{id}/servers", s.addServerHandler)
	mux.HandleFunc("DELETE /works/{id}/servers", s.removeServerHandler)
	mux.HandleFunc("POST /works/{id}/linked-prs", s.linkPRHandler)
	mux.HandleFunc("DELETE /works/{id}/linked-prs", s.unlinkPRHandler)
	mux.HandleFunc("GET /works/{id}/approvals", s.approvalsHandler)
	mux.HandleFunc("POST /approvals/{id}", s.decideHandler)
	mux.HandleFunc("POST /works/{id}/send", s.sendHandler)
	mux.HandleFunc("POST /works/{id}/outbox/{message}", s.receiveHeld)
	mux.HandleFunc("GET /works/{id}/outbox/{message}", s.nativeOutboxHandler)
	mux.HandleFunc("DELETE /works/{id}/outbox/{message}", s.nativeOutboxHandler)
	mux.HandleFunc("POST /works/{id}/keys", s.keysHandler)
	mux.HandleFunc("POST /works/{id}/send-now", s.sendNowHandler)
	mux.HandleFunc("GET /works/{id}/models", s.nativeModelsHandler)
	mux.HandleFunc("POST /works/{id}/models", s.nativeModelsHandler)
	mux.HandleFunc("GET /works/{id}/chat", s.chatHandler)
	mux.HandleFunc("GET /works/{id}/interaction", s.interactionHandler)
	mux.HandleFunc("POST /works/{id}/interaction", s.interactionHandler)
	mux.HandleFunc("GET /works/{id}/prompt", s.promptHandler)
	mux.HandleFunc("GET /works/{id}/mode", s.modeHandler)
	mux.HandleFunc("GET /works/{id}/diff", s.diffHandler)
	mux.HandleFunc("POST /works/{id}/prompt", s.answerHandler)
	mux.HandleFunc("GET /works/{id}/workflow-runs", s.runsHandler)
	mux.HandleFunc("POST /works/{id}/workflow-runs/{run}/{do}", s.runActionHandler)
	mux.HandleFunc("PUT /works/{id}/reviewers-note", s.reviewersNoteHandler)
	s.taskStageRoutes(mux, func(h http.HandlerFunc) http.HandlerFunc { return h })
	return mux
}

// createForMain makes a work the main asked for. It strips the command
// override, but preserves an explicitly selected native agent.
func (s *Server) createForMain(w http.ResponseWriter, r *http.Request) {
	var req api.CreateWork
	if !decode(w, r, &req) {
		return
	}
	req.Command, req.Node = "", ""
	req.TerminalMode = r.URL.Query().Get("terminal_mode")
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
	res := api.NodeHTTPRes{Status: rec.status, ContentType: rec.header.Get("Content-Type"), Body: rec.body.Bytes()}
	if strings.Contains(req.Path, "/artifacts/") && rec.status == http.StatusOK {
		_, params, _ := mime.ParseMediaType(rec.header.Get("Content-Disposition"))
		res.FileName = params["filename"]
	}
	return res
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
		return errors.New("no such task")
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

// asDelivery marks a /send body to go in as a delivery, at the agent's
// prompt: a message with text that's submitted. Anything else is left.
func asDelivery(body []byte) []byte {
	var snd Send
	if json.Unmarshal(body, &snd) != nil || !snd.Enter || strings.TrimSpace(snd.Text) == "" {
		return body
	}
	snd.Deliver = true
	if b, err := json.Marshal(snd); err == nil {
		return b
	}
	return body
}
