package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

const (
	previewLifetime = 15 * time.Minute
	previewTimeout  = 8 * time.Second
	previewMaxBytes = 8 << 20
	previewOpenKey  = "_lasagna_preview"
)

var errPreviewGone = errors.New("the preview is no longer running in this work")

type previewRequest struct {
	URL  string `json:"url"`
	Live bool   `json:"live,omitempty"`
	Key  string `json:"key,omitempty"`
}

type previewRPC struct {
	Live   bool   `json:"live,omitempty"`
	PID    int    `json:"pid,omitempty"`
	Work   string `json:"work"`
	Port   int    `json:"port"`
	Family string `json:"family"`
	Method string `json:"method,omitempty"` // empty to verify the listener
	Target string `json:"target,omitempty"` // origin-relative path and query
}

type previewResponse struct {
	Tunnel      bool   `json:"tunnel,omitempty"`
	Live        bool   `json:"live,omitempty"`
	PID         int    `json:"pid,omitempty"`
	Status      int    `json:"status"`
	Host        string `json:"host,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Location    string `json:"location,omitempty"`
	Data        []byte `json:"data,omitempty"`
}

func previewTarget(raw string) (*url.URL, previewRPC, error) {
	u, port := chat.LocalPreviewURL(raw)
	if u == nil {
		return nil, previewRPC{}, badRequest("use a local HTTP address with an explicit port from 1024 to 65535")
	}
	family := "localhost"
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1":
		family = "ip4"
	case "::1":
		family = "ip6"
	}
	return u, previewRPC{Port: port, Family: family}, nil
}

func (s *Server) previewHandler(w http.ResponseWriter, r *http.Request) {
	s.openDevelopmentService(w, r, false)
}

func (s *Server) openDevelopmentService(w http.ResponseWriter, r *http.Request, tunnel bool) {
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	auth, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !net.ParseIP(peer).IsLoopback() || !bearer || auth == "" || !s.hasToken(r) {
		http.Error(w, "open this preview from the Mac app on this machine", http.StatusForbidden)
		return
	}
	var body struct {
		previewRequest
		LocalPort     int    `json:"local_port"`
		PreferredPort int    `json:"preferred_port"`
		PID           int    `json:"pid"`
		Action        string `json:"action"`
	}
	if !decode(w, r, &body) {
		return
	}
	if tunnel {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "use the local Mac app", http.StatusForbidden)
			return
		}
		if body.Action != "" || body.Key != "" {
			s.controlTunnel(w, r, body.Key, body.Action)
			return
		}
		if body.PreferredPort != 0 && (body.LocalPort != 0 || body.PreferredPort < 1024 || body.PreferredPort > 65535) ||
			body.LocalPort != 0 && (body.LocalPort < 1024 || body.LocalPort > 65535) {
			http.Error(w, "choose a port between 1024 and 65535", http.StatusBadRequest)
			return
		}
		body.Live = true
	}
	target, req, err := previewTarget(body.URL)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	id := r.PathValue("id")
	req.Live = body.Live
	if tunnel {
		req.PID = body.PID
	}
	if !isRemote(id) {
		if req.Live {
			http.Error(w, "live previews require a joined machine", http.StatusBadRequest)
			return
		}
		req.Work = id
		ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
		defer cancel()
		verified, err := s.workPreview(ctx, req)
		if err != nil {
			reply(w, 0, nil, conflict(err.Error()))
			return
		}
		target.Host = net.JoinHostPort(verified.Host, strconv.Itoa(req.Port))
		writeJSON(w, http.StatusOK, previewRequest{URL: target.String()})
		return
	}
	name, work := splitRemote(id)
	req.Work = work
	node, online, err := s.nodeNamed(name)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	hub := s.hub()
	hub.mu.Lock()
	conn := hub.conns[node.ID]
	hub.mu.Unlock()
	if !online || conn == nil {
		http.Error(w, "the machine is offline", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	verified, err := s.callPreview(ctx, conn, req)
	if err != nil {
		reply(w, 0, nil, conflict(err.Error()))
		return
	}
	if req.Live {
		// Old nodes silently ignore unknown fields. Require explicit support before enabling scripts.
		if !verified.Live || verified.PID <= 0 || (verified.Host != "127.0.0.1" && verified.Host != "::1") {
			reply(w, 0, nil, conflict("update Lasagna on the remote machine to use live previews"))
			return
		}
		req.PID = verified.PID
		req.Family = "ip4"
		if verified.Host == "::1" {
			req.Family = "ip6"
		}
	}
	if tunnel {
		if !verified.Tunnel {
			reply(w, 0, nil, errOldNode)
			return
		}
		if body.PID != 0 && verified.PID != body.PID {
			reply(w, 0, nil, errPreviewGone)
			return
		}
		opened, err := s.openTunnel(conn, id, req, body.LocalPort, body.PreferredPort)
		reply(w, http.StatusOK, opened, err)
		return
	}
	opened, err := s.openPreview(conn, req, target, time.Now)
	w.Header().Set("Cache-Control", "no-store")
	reply(w, http.StatusOK, opened, err)
}

func (s *Server) callPreview(ctx context.Context, conn *nodeConn, req previewRPC) (previewResponse, error) {
	h := s.hub()
	h.mu.Lock()
	current := h.conns[conn.id]
	h.mu.Unlock()
	if current != conn {
		return previewResponse{}, ErrNodeOffline
	}
	body, err := conn.call(ctx, "preview", req)
	if err != nil {
		if err.Error() == errPreviewGone.Error() {
			return previewResponse{}, errPreviewGone
		}
		if strings.HasPrefix(err.Error(), "unknown method") {
			return previewResponse{}, errOldNode
		}
		return previewResponse{}, err
	}
	var out previewResponse
	err = json.Unmarshal(body, &out)
	return out, err
}

func (s *Server) openPreview(conn *nodeConn, req previewRPC, target *url.URL, now func() time.Time) (previewRequest, error) {
	conn.mu.Lock()
	if conn.previews >= 8 {
		conn.mu.Unlock()
		return previewRequest{}, conflict("this machine already has eight previews open")
	}
	conn.previews++
	conn.mu.Unlock()
	release := func() {
		conn.mu.Lock()
		conn.previews--
		conn.mu.Unlock()
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		release()
		return previewRequest{}, err
	}
	// Go's monotonic clock can pause during sleep. Also enforce a wall
	// deadline, keeping the duration timeout if the clock moves backwards.
	expires := now().Round(0).Add(previewLifetime)
	ctx, cancel := context.WithTimeout(context.Background(), previewLifetime)
	expired := func() bool {
		if !now().Before(expires) {
			cancel()
		}
		return ctx.Err() != nil
	}
	authority, key := ln.Addr().String(), randomHex(24)
	slots := make(chan struct{}, 8)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if expired() {
				http.NotFound(w, r)
				return
			}
			if r.Host != authority {
				http.Error(w, "unknown preview address", http.StatusMisdirectedRequest)
				return
			}
			rpc := req
			page := *r.URL
			opening := false
			if req.Live {
				if !liveAuthorized(r, authority, key) {
					http.NotFound(w, r)
					return
				}
				// A native request watches the lifetime of this exact connection.
				// The page never receives the separate header needed to hold it.
				if watch := r.Header.Get("X-Lasagna-Watch"); watch != "" {
					if r.Method != http.MethodHead || r.RequestURI != "/" || subtle.ConstantTimeCompare([]byte(watch), []byte(key)) != 1 {
						http.NotFound(w, r)
						return
					}
					select {
					case <-ctx.Done():
					case <-r.Context().Done():
						cancel()
					}
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if r.Method == http.MethodDelete && r.RequestURI == "/" {
					w.WriteHeader(http.StatusNoContent)
					cancel()
					return
				}
			} else {
				q := page.Query()
				opening = q.Get(previewOpenKey) == key
				if r.Header.Get("Sec-Fetch-Site") != "same-origin" && !opening {
					http.NotFound(w, r)
					return
				}
				q.Del(previewOpenKey)
				page.RawQuery = q.Encode()
				page.ForceQuery = false
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "this preview only reads files", http.StatusMethodNotAllowed)
				return
			}
			rpc.Method, rpc.Target = r.Method, page.RequestURI()
			if !validPreviewURI(rpc.Target) {
				http.NotFound(w, r)
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-r.Context().Done():
				return
			}
			// A slot may have been queued across sleep.
			if expired() {
				http.NotFound(w, r)
				return
			}
			if req.Live && r.Header.Get("Upgrade") != "" {
				if r.Method != http.MethodGet || r.Header.Get("Origin") != "http://"+authority || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					http.NotFound(w, r)
					return
				}
				s.serveViteHMR(ctx, w, r, conn, rpc)
				return
			}
			request, done := context.WithTimeout(r.Context(), previewTimeout)
			defer done()
			res, err := s.callPreview(request, conn, rpc)
			if expired() {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				if errors.Is(err, errPreviewGone) || errors.Is(err, ErrNodeOffline) {
					cancel()
				}
				return
			}
			if opening && validPreviewURI(res.Location) {
				location, _ := url.ParseRequestURI(res.Location)
				q := location.Query()
				q.Set(previewOpenKey, key)
				location.RawQuery = q.Encode()
				res.Location = location.RequestURI()
			}
			if req.Live && (!res.Live || res.PID != req.PID) {
				http.Error(w, "preview ended", http.StatusBadGateway)
				cancel()
				return
			}
			writePreview(w, res, req.Live, authority)
		}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		// Idle viewers and open WebSockets may have no new requests on wake.
		check := time.NewTicker(time.Second)
		defer check.Stop()
		for !expired() {
			select {
			case <-ctx.Done():
			case <-conn.done:
				cancel()
			case <-check.C:
			}
		}
		shutdown, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
	}()
	go func() {
		_ = srv.Serve(ln)
		cancel()
		release()
	}()
	address := url.URL{Scheme: "http", Host: authority, Path: target.Path, RawPath: target.RawPath}
	if req.Live {
		return previewRequest{URL: address.String(), Live: true, Key: key}, nil
	}
	address.RawQuery = url.Values{previewOpenKey: {key}}.Encode()
	return previewRequest{URL: address.String()}, nil
}

// The WKWebView's ephemeral, HttpOnly cookie is a per-window capability.
// Browser fetch metadata alone is never proof of authority.
func liveAuthorized(r *http.Request, authority, key string) bool {
	if r.URL.IsAbs() || r.URL.Host != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		return false
	}
	if origin := r.Header.Values("Origin"); len(origin) > 1 || len(origin) == 1 && origin[0] != "http://"+authority {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	cookie, err := r.Cookie("lasagna_live")
	return err == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(key)) == 1
}

func writePreview(w http.ResponseWriter, res previewResponse, live bool, authority string) {
	if res.Status < 200 || res.Status > 599 || len(res.Data) > previewMaxBytes {
		http.Error(w, "invalid preview response", http.StatusBadGateway)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; media-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if live {
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; media-src 'self'; connect-src http://"+authority+" ws://"+authority+"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), display-capture=(), clipboard-read=(), clipboard-write=(), payment=(), usb=()")
		h.Set("X-DNS-Prefetch-Control", "off")
		h.Set("Content-Type", "application/octet-stream")
	}
	if contentType, _, err := mime.ParseMediaType(res.ContentType); err == nil {
		if live && (contentType == "text/html" || contentType == "text/css" || contentType == "text/javascript" || contentType == "application/javascript") {
			contentType += "; charset=utf-8"
		}
		h.Set("Content-Type", contentType)
	}
	if validPreviewURI(res.Location) {
		h.Set("Location", res.Location)
	}
	w.WriteHeader(res.Status)
	_, _ = w.Write(res.Data)
}

func validPreviewURI(path string) bool {
	if len(path) > 8192 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		return false
	}
	u, err := url.ParseRequestURI(path)
	return err == nil && u.Host == "" && !u.IsAbs() && !strings.HasPrefix(u.Path, "//") &&
		!strings.Contains(u.Path, "\\") && strings.IndexFunc(u.Path, unicode.IsControl) < 0
}

func (s *Server) workPreview(ctx context.Context, req previewRPC) (previewResponse, error) {
	if req.Method != "" && (req.Method != http.MethodGet && req.Method != http.MethodHead || !validPreviewURI(req.Target)) {
		return previewResponse{}, badRequest("invalid development preview request")
	}
	conn, pid, err := s.verifiedWorkPreview(ctx, req)
	if err != nil {
		return previewResponse{}, err
	}
	defer conn.Close()
	addr := conn.RemoteAddr().String()
	host, _, _ := net.SplitHostPort(addr)
	result := previewResponse{Status: http.StatusOK, Host: host}
	if req.Method != "" {
		result, err = fetchWorkPreview(ctx, conn, addr, req)
	}
	if req.Live {
		result.Live, result.PID, result.Tunnel = true, pid, true
	}
	return result, err
}

func (s *Server) dialWorkPreview(ctx context.Context, req previewRPC) (net.Conn, error) {
	if !req.Live || req.PID <= 0 {
		return nil, errPreviewGone
	}
	conn, _, err := s.verifiedWorkPreview(ctx, req)
	return conn, err
}

func (s *Server) verifiedWorkPreview(ctx context.Context, req previewRPC) (net.Conn, int, error) {
	if req.Port < 1024 || req.Port > 65535 {
		return nil, 0, errPreviewGone
	}
	var hosts []string
	switch req.Family {
	case "localhost":
		hosts = []string{"127.0.0.1", "::1"}
	case "ip4":
		hosts = []string{"127.0.0.1"}
	case "ip6":
		hosts = []string{"::1"}
	default:
		return nil, 0, badRequest("invalid development preview address")
	}
	w, err := s.Store.Get(req.Work)
	if err != nil || w.Session == "" || w.Status == api.StatusCompleted ||
		(req.Live && (w.Status == api.StatusEnded || w.Status == api.StatusQueued)) {
		return nil, 0, errPreviewGone
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		return nil, 0, errors.New("install lsof on the machine running this work to verify development previews")
	}
	pids := s.sessionPIDs(w.Session)
	if len(pids) == 0 {
		return nil, 0, errPreviewGone
	}
	for _, host := range hosts {
		addr := net.JoinHostPort(host, strconv.Itoa(req.Port))
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			continue
		}
		pid := previewOwner(ctx, pids, conn.RemoteAddr().String(), conn.LocalAddr().String(), req.Live)
		if pid > 0 && (req.PID == 0 || pid == req.PID) {
			return conn, pid, nil
		}
		_ = conn.Close()
	}
	return nil, 0, errPreviewGone
}

// Verify the accepted socket, not just the port. For live previews require
// the same process to own a loopback-only listener; pin it across requests.
func previewOwner(ctx context.Context, pids []int, listener, peer string, live bool) int {
	ids := make([]string, len(pids))
	for i, pid := range pids {
		ids[i] = strconv.Itoa(pid)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-iTCP", "-sTCP:LISTEN,ESTABLISHED", "-p", strings.Join(ids, ","), "-Fpn").Output()
	if err != nil {
		return 0
	}
	var pid int
	var listening, accepted bool
	for line := range strings.SplitSeq(string(out), "\n") {
		if value, ok := strings.CutPrefix(line, "p"); ok {
			pid, _ = strconv.Atoi(value)
			listening, accepted = false, false
		}
		listening = listening || line == "n"+listener
		accepted = accepted || line == "n"+listener+"->"+peer
		if accepted && (!live || listening) {
			return pid
		}
	}
	return 0
}

func fetchWorkPreview(ctx context.Context, conn net.Conn, addr string, req previewRPC) (previewResponse, error) {
	r, err := http.NewRequestWithContext(ctx, req.Method, "http://"+addr+req.Target, nil)
	if err != nil {
		return previewResponse{}, err
	}
	// RoundTrip never follows redirects and the transport can only write to
	// the socket already verified for this exact request.
	t := &http.Transport{
		DialContext:            func(context.Context, string, string) (net.Conn, error) { return conn, nil },
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	res, err := t.RoundTrip(r)
	if err != nil {
		return previewResponse{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, previewMaxBytes+1))
	if err != nil {
		return previewResponse{}, err
	}
	if len(body) > previewMaxBytes {
		return previewResponse{}, badRequest("the preview response is over 8 MiB")
	}
	out := previewResponse{Status: res.StatusCode, ContentType: res.Header.Get("Content-Type"), Data: body}
	if location, err := res.Location(); err == nil && location.User == nil && location.Scheme == "http" &&
		(location.Host == addr || location.Host == "localhost:"+strconv.Itoa(req.Port)) && validPreviewURI(location.RequestURI()) {
		out.Location = location.RequestURI()
	}
	return out, nil
}

func (s *Server) activePreviewSession(id string) string {
	work, err := s.Store.Get(id)
	if err != nil || work.Status == api.StatusEnded || work.Status == api.StatusQueued || work.Status == api.StatusCompleted {
		return ""
	}
	return work.Session
}

// Keep long-lived WebSocket and TCP streams tied to the original work session.
func (s *Server) watchPreviewSession(ctx context.Context, work, session string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)

	go func() {
		check := time.NewTicker(time.Second)
		defer check.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-check.C:
				if s.activePreviewSession(work) != session {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}
