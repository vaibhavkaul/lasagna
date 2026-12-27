package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const (
	viteHMRProtocol  = "vite-hmr"
	viteHMRStart     = "preview.hmr.start"
	viteHMRStop      = "preview.hmr.stop"
	viteHMRConnected = "preview.hmr.connected"
	viteHMRReload    = "preview.hmr.reload"
	viteHMREnd       = "preview.hmr.end"

	viteFeedLimit = 8
	viteWriteWait = 2 * time.Second
)

func validViteHMR(req previewRPC) bool {
	return req.Live && req.PID > 0 && req.Method == "" && req.Work != "" && len(req.Work) <= 256 &&
		req.Port >= 1024 && req.Port <= 65535 && (req.Family == "ip4" || req.Family == "ip6") &&
		validPreviewURI(req.Target) && !strings.Contains(req.Target, "#") && strings.IndexFunc(req.Target, unicode.IsControl) < 0
}

// serveViteHMR is called after the private preview listener authorizes the browser.
func (s *Server) serveViteHMR(ctx context.Context, w http.ResponseWriter, r *http.Request, conn *nodeConn, req previewRPC) {
	protocols := r.Header.Values("Sec-WebSocket-Protocol")
	req.Method = ""
	if r.Method != http.MethodGet || len(protocols) != 1 || protocols[0] != viteHMRProtocol || !validViteHMR(req) {
		http.Error(w, "invalid Vite preview request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, previewLifetime)
	defer cancel()
	id := randomHex(8)
	feed := viteFeed{notices: make(chan string, viteFeedLimit), cancel: cancel}
	if conn == nil || !s.addViteFeed(conn, id, feed) {
		http.Error(w, "Vite preview unavailable", http.StatusServiceUnavailable)
		return
	}
	defer func() {
		conn.mu.Lock()
		delete(conn.viteFeeds, id)
		conn.mu.Unlock()
	}()
	// The control-frame callbacks run synchronously in the same read loop.
	var nextWindow time.Time
	var budget int
	allowFrame := func() bool {
		if now := time.Now(); !now.Before(nextWindow) {
			nextWindow, budget = now.Add(time.Second), 16
		}
		budget--
		if budget < 0 {
			cancel()
			return false
		}
		return true
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:   []string{viteHMRProtocol},
		OnPingReceived: func(context.Context, []byte) bool { return allowFrame() },
		OnPongReceived: func(context.Context, []byte) { allowFrame() },
	})
	if err != nil {
		return
	}
	defer client.CloseNow()
	ready := time.AfterFunc(2*previewTimeout, cancel)
	defer ready.Stop()
	client.SetReadLimit(4 << 10)
	// Vite's client may send application-level pings. Drain browser frames
	// here so they can never reach the work's dev server or the joined node.
	go func() {
		defer cancel()
		for {
			if _, _, err := client.Read(ctx); err != nil || !allowFrame() {
				return
			}
		}
	}()
	connected := false
	send := func(notice string) error {
		var out string
		switch {
		case notice == viteHMRConnected && !connected:
			connected = true
			ready.Stop()
			out = `{"type":"connected"}`
		case notice == viteHMRReload && connected:
			out = `{"type":"full-reload"}`
		default:
			return nil
		}
		write, done := context.WithTimeout(ctx, viteWriteWait)
		defer done()
		return client.Write(write, websocket.MessageText, []byte(out))
	}
	conn.relayViteHMR(ctx, id, feed.notices, req, send)
}

func (s *Server) relayWorkViteHMR(ctx context.Context, req previewRPC, send func(string) error) {
	session := s.activeViteSession(req.Work)
	if session == "" {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		check := time.NewTicker(time.Second)
		defer check.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-check.C:
				if s.activeViteSession(req.Work) != session {
					cancel()
					return
				}
			}
		}
	}()
	handshake, done := context.WithTimeout(ctx, previewTimeout)
	socket, err := s.dialWorkPreview(handshake, req)
	if err != nil {
		done()
		return
	}
	defer socket.Close()
	upstream, err := dialViteHMR(handshake, socket, req.Target)
	done()
	if err != nil {
		return
	}
	defer upstream.CloseNow()
	upstream.SetReadLimit(256 << 10)
	for {
		kind, body, err := upstream.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			continue
		}
		var message struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(body, &message) != nil {
			continue
		}
		var notice string
		switch message.Type {
		case "connected":
			notice = viteHMRConnected
		case "update", "full-reload":
			notice = viteHMRReload
		}
		if notice != "" && send(notice) != nil {
			return
		}
	}
}

func (s *Server) activeViteSession(id string) string {
	work, err := s.Store.Get(id)
	if err != nil || work.Status == api.StatusEnded || work.Status == api.StatusQueued || work.Status == api.StatusCompleted {
		return ""
	}
	return work.Session
}

func dialViteHMR(ctx context.Context, socket net.Conn, target string) (*websocket.Conn, error) {
	u, err := url.ParseRequestURI(target)
	if err != nil {
		return nil, err
	}
	u.Scheme, u.Host = "ws", socket.RemoteAddr().String()
	if deadline, ok := ctx.Deadline(); ok {
		if err := socket.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	var used atomic.Bool
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				if used.Swap(true) {
					return nil, net.ErrClosed
				}
				return socket, nil
			},
			DisableCompression:     true,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 16 << 10,
		},
	}
	upstream, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: client, Subprotocols: []string{viteHMRProtocol}})
	if err != nil {
		return nil, err
	}
	if upstream.Subprotocol() != viteHMRProtocol {
		_ = upstream.CloseNow()
		return nil, errors.New("preview upstream did not accept vite-hmr")
	}
	if err := socket.SetDeadline(time.Time{}); err != nil {
		_ = upstream.CloseNow()
		return nil, err
	}
	return upstream, nil
}

type viteFeed struct {
	notices chan string
	cancel  context.CancelFunc
}

func (s *Server) addViteFeed(conn *nodeConn, id string, feed viteFeed) bool {
	h := s.hub()
	h.mu.Lock()
	current := h.conns[conn.id] == conn
	h.mu.Unlock()
	if !current {
		return false
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.viteFeeds) >= viteFeedLimit {
		return false
	}
	if conn.viteFeeds == nil {
		conn.viteFeeds = make(map[string]viteFeed)
	}
	conn.viteFeeds[id] = feed
	return true
}

func (nc *nodeConn) deliverViteNotice(m api.NodeMsg) {
	if len(m.Body) != 0 {
		return
	}
	nc.mu.Lock()
	feed, ok := nc.viteFeeds[m.ID]
	nc.mu.Unlock()
	if ok {
		select {
		case feed.notices <- m.Method:
		default:
			feed.cancel()
		}
	}
}

func (nc *nodeConn) relayViteHMR(ctx context.Context, id string, notices <-chan string, req previewRPC, send func(string) error) {
	body, _ := json.Marshal(req)
	// Browser cancellation must not interrupt a write to the shared node link.
	link := context.WithoutCancel(ctx)
	if writeViteEvent(link, nc.c, api.NodeMsg{ID: id, Method: viteHMRStart, Body: body}) != nil {
		return
	}
	defer writeViteEvent(link, nc.c, api.NodeMsg{ID: id, Method: viteHMRStop})
	for {
		select {
		case <-nc.done:
			return
		case <-ctx.Done():
			return
		case notice := <-notices:
			if notice == viteHMREnd || send(notice) != nil {
				return
			}
		}
	}
}

// nodeViteFeeds belongs to one node connection. Only start and stop cross
// from the main, and only the three fixed notices go back.
type nodeViteFeeds struct {
	server *Server
	conn   *websocket.Conn
	ctx    context.Context
	mu     sync.Mutex
	active map[string]context.CancelFunc
}

func (v *nodeViteFeeds) handle(m api.NodeMsg) {
	if len(m.ID) != 16 || (m.Method != viteHMRStart && m.Method != viteHMRStop) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	current := v.active[m.ID]
	if m.Method == viteHMRStop {
		if current != nil {
			current()
		}
		return
	}
	var req previewRPC
	if len(m.Body) > 64<<10 || json.Unmarshal(m.Body, &req) != nil || !validViteHMR(req) || current != nil || len(v.active) >= viteFeedLimit {
		return
	}
	ctx, cancel := context.WithTimeout(v.ctx, previewLifetime)
	v.active[m.ID] = cancel
	go func() {
		defer cancel()
		defer func() {
			v.mu.Lock()
			delete(v.active, m.ID)
			v.mu.Unlock()
		}()
		v.server.relayWorkViteHMR(ctx, req, func(notice string) error {
			return writeViteEvent(v.ctx, v.conn, api.NodeMsg{ID: m.ID, Method: notice})
		})
		_ = writeViteEvent(v.ctx, v.conn, api.NodeMsg{ID: m.ID, Method: viteHMREnd})
	}()
}

func writeViteEvent(ctx context.Context, conn *websocket.Conn, msg api.NodeMsg) error {
	write, done := context.WithTimeout(ctx, viteWriteWait)
	defer done()
	msg.Type = "event"
	return wsjson.Write(write, conn, msg)
}
