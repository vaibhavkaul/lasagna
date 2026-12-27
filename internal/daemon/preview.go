package daemon

import (
	"context"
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
	URL string `json:"url"`
}

type previewRPC struct {
	Work   string `json:"work"`
	Port   int    `json:"port"`
	Family string `json:"family"`
	Method string `json:"method,omitempty"` // empty to verify the listener
	Target string `json:"target,omitempty"` // origin-relative path and query
}

type previewResponse struct {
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
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	auth, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !net.ParseIP(peer).IsLoopback() || !bearer || auth == "" || !s.hasToken(r) {
		http.Error(w, "open this preview from the Mac app on this machine", http.StatusForbidden)
		return
	}
	var body previewRequest
	if !decode(w, r, &body) {
		return
	}
	target, req, err := previewTarget(body.URL)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	id := r.PathValue("id")
	if !isRemote(id) {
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
	if _, err := s.callPreview(ctx, conn, req); err != nil {
		reply(w, 0, nil, conflict(err.Error()))
		return
	}
	opened, err := s.openPreview(conn, req, target)
	reply(w, http.StatusOK, previewRequest{URL: opened}, err)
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

func (s *Server) openPreview(conn *nodeConn, req previewRPC, target *url.URL) (string, error) {
	conn.mu.Lock()
	if conn.previews >= 8 {
		conn.mu.Unlock()
		return "", conflict("this machine already has eight previews open")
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
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), previewLifetime)
	authority, key := ln.Addr().String(), randomHex(24)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != authority {
				http.Error(w, "unknown preview address", http.StatusMisdirectedRequest)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "this preview only reads files", http.StatusMethodNotAllowed)
				return
			}
			q := r.URL.Query()
			opening := q.Get(previewOpenKey) == key
			if r.Header.Get("Sec-Fetch-Site") != "same-origin" && !opening {
				http.NotFound(w, r)
				return
			}
			q.Del(previewOpenKey)
			page := *r.URL
			page.RawQuery = q.Encode()
			page.ForceQuery = false
			rpc := req
			rpc.Method, rpc.Target = r.Method, page.RequestURI()
			request, done := context.WithTimeout(r.Context(), previewTimeout)
			defer done()
			res, err := s.callPreview(request, conn, rpc)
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
			writePreview(w, res)
		}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-conn.done:
		}
		cancel()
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
	address := url.URL{Scheme: "http", Host: authority, Path: target.Path, RawPath: target.RawPath,
		RawQuery: url.Values{previewOpenKey: {key}}.Encode()}
	return address.String(), nil
}

func writePreview(w http.ResponseWriter, res previewResponse) {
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
	if contentType, _, err := mime.ParseMediaType(res.ContentType); err == nil {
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
	if req.Port < 1024 || req.Port > 65535 ||
		(req.Method != "" && (req.Method != http.MethodGet && req.Method != http.MethodHead || !validPreviewURI(req.Target))) {
		return previewResponse{}, badRequest("invalid development preview request")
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
		return previewResponse{}, badRequest("invalid development preview address")
	}
	w, err := s.Store.Get(req.Work)
	if err != nil || w.Session == "" || w.Status == api.StatusCompleted {
		return previewResponse{}, errPreviewGone
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		return previewResponse{}, errors.New("install lsof on the machine running this work to verify development previews")
	}
	pids := s.sessionPIDs(w.Session)
	if len(pids) == 0 {
		return previewResponse{}, errPreviewGone
	}
	for _, host := range hosts {
		addr := net.JoinHostPort(host, strconv.Itoa(req.Port))
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			continue
		}
		if !workAcceptedPreview(ctx, pids, conn.RemoteAddr().String(), conn.LocalAddr().String()) {
			_ = conn.Close()
			continue
		}
		defer conn.Close()
		if req.Method == "" {
			return previewResponse{Status: http.StatusOK, Host: host}, nil
		}
		return fetchWorkPreview(ctx, conn, addr, req)
	}
	return previewResponse{}, errPreviewGone
}

// Confirm the accepted socket itself belongs to a process in this work.
// A different process can take a released port before a dial completes.
// Do not send HTTP bytes to a socket that cannot be attributed to the work.
func workAcceptedPreview(ctx context.Context, pids []int, listener, peer string) bool {
	ids := make([]string, len(pids))
	for i, pid := range pids {
		ids[i] = strconv.Itoa(pid)
	}
	want := "n" + listener + "->" + peer
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-iTCP", "-sTCP:ESTABLISHED", "-p", strings.Join(ids, ","), "-Fn").Output()
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if line == want {
			return true
		}
	}
	return false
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
