package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/web"
)

// The browser UI signs in once and then carries a session cookie, so the
// token never sits in the page, and a link with the token is redirected
// to one without it.
const (
	sessionCookie = "lasagna_session"
	sessionTTL    = 30 * 24 * time.Hour
	// A login code (POST /web/code) signs a browser in once, and only for
	// a short while.
	loginCodeTTL = 10 * time.Minute
)

// webState is the browser UI's sign-ins: session ids and one-time login
// codes, each with when it expires. Nothing is written down: a restarted
// daemon asks browsers to sign in again.
type webState struct {
	mu       sync.Mutex
	sessions map[string]time.Time
	codes    map[string]time.Time
	// now is time.Now, swapped by tests.
	now func() time.Time
}

var webStates sync.Map // *Server -> *webState

// webAuth is the server's sign-in state, made on first use.
func (s *Server) webAuth() *webState {
	v, _ := webStates.LoadOrStore(s, &webState{sessions: map[string]time.Time{}, codes: map[string]time.Time{}, now: time.Now})
	return v.(*webState)
}

// SetWebClock replaces the clock sign-ins expire by. For tests.
func (s *Server) SetWebClock(now func() time.Time) {
	st := s.webAuth()
	st.mu.Lock()
	st.now = now
	st.mu.Unlock()
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// LoginCode makes a one-time code that signs a browser in.
func (s *Server) LoginCode() string {
	st := s.webAuth()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now()
	for c, exp := range st.codes {
		if !now.Before(exp) {
			delete(st.codes, c)
		}
	}
	code := randomHex(16)
	st.codes[code] = now.Add(loginCodeTTL)
	return code
}

// takeCode spends a login code, reporting whether it was good.
func (st *webState) takeCode(code string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	exp, ok := st.codes[code]
	delete(st.codes, code)
	return ok && st.now().Before(exp)
}

func (st *webState) newSession() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	id := randomHex(32)
	st.sessions[id] = st.now().Add(sessionTTL)
	return id
}

func (st *webState) valid(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	exp, ok := st.sessions[id]
	if ok && !st.now().Before(exp) {
		delete(st.sessions, id)
		return false
	}
	return ok
}

// webSignedIn reports whether a request carries a live session cookie.
func (s *Server) webSignedIn(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	return err == nil && c.Value != "" && s.webAuth().valid(c.Value)
}

// setSession signs the browser in. The cookie is Secure when the page came
// over HTTPS (directly, or through a proxy in front of the daemon).
func (s *Server) setSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    s.webAuth().newSession(),
		Path:     "/",
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// webRoutes adds the browser UI and the calls only it needs.
func (s *Server) webRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /{$}", s.page)
	mux.Handle("GET /app/", web.Assets())
	// /login?code=... signs in with a one-time code; /login?token=... and
	// /?token=... with the link `lasagna web` prints; plain /login is the
	// page, which asks for the token.
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if code := r.URL.Query().Get("code"); code != "" {
			if !s.webAuth().takeCode(code) {
				http.Redirect(w, r, keepWork("/?login=expired", r), http.StatusSeeOther)
				return
			}
			s.setSession(w, r)
			http.Redirect(w, r, keepWork("/", r), http.StatusSeeOther)
			return
		}
		s.page(w, r)
	})
	mux.HandleFunc("GET /web", guard(s.webStatusHandler))
	mux.HandleFunc("POST /web", guard(s.setWebHandler))
	mux.HandleFunc("POST /session", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token string `json:"token"`
		}
		// Anyone who can reach the daemon may ask: a sign-in is small.
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if !decode(w, r, &req) {
			return
		}
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(s.Token)) != 1 {
			http.Error(w, "that isn't this daemon's token", http.StatusUnauthorized)
			return
		}
		s.setSession(w, r)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil {
			st := s.webAuth()
			st.mu.Lock()
			delete(st.sessions, c.Value)
			st.mu.Unlock()
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /web/me", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": s.Version})
	}))
	mux.HandleFunc("GET /web/claude-models", guard(s.claudeModelsHandler))
	mux.HandleFunc("POST /web/code", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"code": s.LoginCode()})
	}))
	mux.HandleFunc("POST /works/{id}/send", guard(s.remoteOr(answerRaw, s.sendHandler)))
	mux.HandleFunc("GET /works/{id}/outbox", guard(s.heldHandler))
	mux.HandleFunc("GET /works/{id}/outbox/{message}", guard(s.remoteOr(answerRaw, s.nativeOutboxHandler)))
	mux.HandleFunc("DELETE /works/{id}/outbox/{message}", guard(s.remoteOr(answerRaw, s.nativeOutboxHandler)))
	mux.HandleFunc("POST /works/{id}/keys", guard(s.remoteOr(answerRaw, s.keysHandler)))
	mux.HandleFunc("POST /works/{id}/send-now", guard(s.remoteOr(answerRaw, s.sendNowHandler)))
	mux.HandleFunc("GET /works/{id}/screen", guard(s.screenHandler))
}

// page serves the app. A link with ?token= signs the browser in and is
// sent on without the token, so it leaves the address bar and history.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	q := r.URL.Query()
	tok, ok := q["token"]
	if !ok {
		web.Index(w, r)
		return
	}
	if len(tok) != 1 || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(tok[0])), []byte(s.Token)) != 1 {
		http.Redirect(w, r, keepWork("/login?login=bad", r), http.StatusSeeOther)
		return
	}
	s.setSession(w, r)
	q.Del("token")
	to := "/"
	if len(q) > 0 {
		to += "?" + q.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// keepWork adds the work a link named (?work=<id>) to where a sign-in
// sends the browser, so a link from another device (Open on Phone) still
// opens that work once the browser is signed in, even after a stale token
// or code made it ask for one.
func keepWork(to string, r *http.Request) string {
	id := r.URL.Query().Get("work")
	if id == "" {
		return to
	}
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	return to + sep + "work=" + url.QueryEscape(id)
}

// agentPane is the tmux target of a work's agent pane.
func (s *Server) agentPane(w api.Work) (string, error) {
	if _, err := s.Tmux.Run("has-session", "-t", "="+w.Session); err != nil {
		return "", badRequest("this task has no running agent")
	}
	target, err := s.Tmux.Run("show-options", "-v", "-t", "="+w.Session+":", "@lasagna_agent")
	target = strings.TrimSpace(target)
	if err != nil || target == "" {
		return "=" + w.Session + ":", nil
	}
	return target, nil
}

// Send is the body of POST /works/{id}/send.
type Send struct {
	// The conversation the composer was showing. An empty ID represents
	// a new work still waiting for its first native conversation.
	AgentSessionID *string `json:"agent_session_id,omitempty"`
	QueueIfBusy    bool    `json:"queue_if_busy,omitempty"`
	NativeChat     bool    `json:"native_chat,omitempty"`
	Text           string  `json:"text"`
	Enter          bool    `json:"enter"`
	// Deliver sends it as a delivery instead of typing it in now: the main
	// asks for it when the work's machine just woke, and its agent may not
	// be at its prompt yet (still starting, or at Claude's login). The
	// answer waits for how it went.
	Deliver bool `json:"deliver,omitempty"`
	// Source is api.DeliveryProject or api.DeliveryUnblocked when Lasagna
	// or a project's agent sends it, not the person.
	Source string `json:"source,omitempty"`
}

// sendHandler types text into a work's agent as a paste, so several lines
// arrive as one message, then presses Enter when asked.
func (s *Server) sendHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, "no such task", http.StatusNotFound)
		return
	}
	var req Send
	if !decode(w, r, &req) {
		return
	}
	if req.NativeChat {
		id, err := s.nativeSend(wk, req)
		if id != "" {
			writeJSON(w, http.StatusAccepted, map[string]string{"queued": id})
		} else if err == nil && isNativeCommand(req.Text) {
			writeJSON(w, http.StatusOK, map[string]bool{"terminal": true})
		} else {
			reply(w, http.StatusNoContent, nil, err)
		}
		return
	}
	if req.Deliver && req.Enter && strings.TrimSpace(req.Text) != "" {
		s.sendAsDelivery(w, wk.ID, req.Text, req.Source)
		return
	}
	pane, err := s.agentPane(wk)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.paste(pane, req.Text, req.Enter); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.Enter && !terminalAgent(wk.Agent) {
		s.chatNewsSoon(wk.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// quickKeys are the keys the web UI's buttons may press, by tmux name.
var quickKeys = map[string]bool{
	"Escape": true, "C-c": true, "Enter": true, "Tab": true, "BTab": true, "BSpace": true, "Space": true,
	"Up": true, "Down": true, "Left": true, "Right": true,
	"1": true, "2": true, "3": true, "4": true, "5": true, "y": true, "n": true,
}

// keysHandler presses named keys in a work's agent pane.
func (s *Server) keysHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, "no such task", http.StatusNotFound)
		return
	}
	var req struct {
		Keys []string `json:"keys"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Keys) == 0 {
		http.Error(w, "no keys", http.StatusBadRequest)
		return
	}
	for _, k := range req.Keys {
		if !quickKeys[k] {
			http.Error(w, fmt.Sprintf("key %q isn't one the web UI may press", k), http.StatusBadRequest)
			return
		}
	}
	pane, err := s.agentPane(wk)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.leaveMode(pane)
	if _, err := s.Tmux.Run(append([]string{"send-keys", "-t", pane}, req.Keys...)...); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Screen is one frame of a work's agent pane on GET /works/{id}/screen:
// the pane's size, its lines with their colours, and the cursor.
type Screen struct {
	T    string   `json:"t"` // "screen"
	Cols int      `json:"cols"`
	Rows int      `json:"rows"`
	Text []string `json:"lines"`
	CX   int      `json:"cx"`
	CY   int      `json:"cy"`
	// Cursor says the program shows the cursor.
	Cursor bool `json:"cursor"`
	// Fitted says the window was resized to this browser's screen.
	Fitted bool `json:"fitted"`
	// Scrolled says the pane is scrolled back (in tmux's copy mode), and
	// Back how many lines: the frame shows that part of its history.
	Scrolled bool `json:"scrolled,omitempty"`
	Back     int  `json:"back,omitempty"`
}

// screenMsg is what the browser sends on the screen stream: typed input,
// a request to resize the work's window to its screen and back, a wheel's
// scroll (Lines, negative for up), or "live" to stop looking back.
type screenMsg struct {
	T     string `json:"t"` // input, fit, unfit, scroll, live
	Data  string `json:"data,omitempty"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Lines int    `json:"lines,omitempty"`
}

// screenInterval is how often the screen stream looks at an idle pane.
const screenInterval = 120 * time.Millisecond

// typedLooks are when, after the last keys typed, the screen stream looks
// at the pane again, besides the look it takes as soon as they are in:
// the program draws what was typed a moment after it arrives.
var typedLooks = []time.Duration{16 * time.Millisecond, 40 * time.Millisecond, 90 * time.Millisecond}

// paneView is a work's agent pane as a stream of frames: what is on it,
// and what is typed into it. A view can fit the work's window to its
// viewer's screen and puts it back when done.
type paneView struct {
	s       *Server
	session string
	pane    string
	mu      sync.Mutex
	fitted  bool
	// scrolled is whether the pane was in a mode (scrolled back) when last
	// looked at or scrolled, so typing leaves it first.
	scrolled bool
	// keys types what the viewer typed and scrolls what it scrolled, in
	// order, one tmux call at a time.
	keys *keyQueue
	// wake tells the frame loop that keys went in. It holds one wake at
	// most, so keys typed while the loop is busy make one look, not many.
	wake chan struct{}
}

func (s *Server) paneView(wk api.Work) (*paneView, error) {
	pane, err := s.agentPane(wk)
	if err != nil {
		return nil, err
	}
	return newPaneView(s, wk.Session, pane), nil
}

func newPaneView(s *Server, session, pane string) *paneView {
	v := &paneView{s: s, session: session, pane: pane, wake: make(chan struct{}, 1)}
	v.keys = &keyQueue{send: func(op paneOp) {
		v.apply(op)
		select {
		case v.wake <- struct{}{}:
		default:
		}
	}}
	return v
}

// input types what the viewer's terminal produced. It returns at once:
// keys that come while earlier ones are being typed go in together.
func (v *paneView) input(data string) { v.keys.add(data) }

// scroll scrolls the pane lines back (negative) or forward, as a wheel
// does in tmux; scroll events that come while one is applied add up.
func (v *paneView) scroll(lines int) { v.keys.scroll(lines) }

// live stops looking back: the pane shows what the agent shows now.
func (v *paneView) live() { v.keys.live() }

// apply does one queued thing to the pane. Typing leaves copy mode first,
// so keys never land in it.
func (v *paneView) apply(op paneOp) {
	switch {
	case op.live:
		v.s.leaveMode(v.pane)
		v.setScrolled(false)
	case op.lines != 0:
		if v.s.scrollPane(v.pane, op.lines) && op.lines < 0 {
			v.setScrolled(true)
		}
	default:
		v.mu.Lock()
		was := v.scrolled
		v.scrolled = false
		v.mu.Unlock()
		if was {
			_, _ = v.s.Tmux.Run("send-keys", "-t", v.pane, "-X", "cancel")
		}
		_ = v.s.typeRaw(v.pane, string(op.data))
	}
}

func (v *paneView) setScrolled(on bool) {
	v.mu.Lock()
	v.scrolled = on
	v.mu.Unlock()
}

// paneOp is one thing a viewer does to a pane: keys typed (data), a scroll
// (lines), or going back to live.
type paneOp struct {
	data  []byte
	lines int
	live  bool
}

// keyQueue hands what a viewer does to send in the order it came, one call
// at a time. What comes while a call runs waits and goes in the next call
// along with anything like it that came meanwhile (keys joined, scrolls
// added up), so fast typing or a fast wheel makes few calls, and at most
// one goroutine sends.
type keyQueue struct {
	mu     sync.Mutex
	queued []paneOp
	busy   bool
	send   func(paneOp)
}

func (q *keyQueue) add(data string) {
	if data == "" {
		return
	}
	q.push(paneOp{data: []byte(data)})
}

func (q *keyQueue) scroll(lines int) {
	if lines != 0 {
		q.push(paneOp{lines: lines})
	}
}

func (q *keyQueue) live() { q.push(paneOp{live: true}) }

func (q *keyQueue) push(op paneOp) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n := len(q.queued); n > 0 {
		last := &q.queued[n-1]
		switch {
		case op.data != nil && last.data != nil:
			last.data = append(last.data, op.data...)
			op = paneOp{}
		case op.lines != 0 && last.lines != 0:
			last.lines += op.lines
			if last.lines == 0 {
				q.queued = q.queued[:n-1]
			}
			op = paneOp{}
		case op.live && last.live:
			op = paneOp{}
		}
	}
	if op.data != nil || op.lines != 0 || op.live {
		q.queued = append(q.queued, op)
	}
	if !q.busy {
		q.busy = true
		go q.run()
	}
}

func (q *keyQueue) run() {
	for {
		q.mu.Lock()
		if len(q.queued) == 0 {
			q.busy = false
			q.mu.Unlock()
			return
		}
		op := q.queued[0]
		q.queued = q.queued[1:]
		q.mu.Unlock()
		q.send(op)
	}
}

// fit resizes the work's window so its agent pane is cols by rows.
func (v *paneView) fit(cols, rows int) {
	if cols < 20 || rows < 5 {
		return
	}
	// A window made by an older version can still hold other panes
	// beside the agent's, so it is made bigger than the agent pane by
	// what they take.
	geo, err := v.s.Tmux.Run("display-message", "-p", "-t", v.pane, "#{window_width} #{pane_width} #{window_height} #{pane_height}")
	if err != nil {
		return
	}
	f := strings.Fields(geo)
	if len(f) != 4 {
		return
	}
	ww, pw, wh, ph := atoi(f[0]), atoi(f[1]), atoi(f[2]), atoi(f[3])
	v.s.holdFit(v)
	v.mu.Lock()
	v.fitted = true
	v.mu.Unlock()
	_, _ = v.s.Tmux.Run("resize-window", "-t", "="+v.session+":",
		"-x", strconv.Itoa(cols+ww-pw), "-y", strconv.Itoa(rows+wh-ph))
}

// unfit hands the window's size back to the clients attached to it, once
// no other viewer is fitting it.
func (v *paneView) unfit() {
	v.mu.Lock()
	was := v.fitted
	v.fitted = false
	v.mu.Unlock()
	if was {
		v.s.releaseFit(v)
	}
}

// A viewer that fits a work's window sets its size by hand (tmux makes the
// window's window-size "manual"). The window goes back to following its
// clients when the last such viewer leaves, and when the daemon starts.

// holdFit records that v is fitting its window.
func (s *Server) holdFit(v *paneView) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	if s.fits == nil {
		s.fits = map[string]map[*paneView]struct{}{}
	}
	if s.fits[v.session] == nil {
		s.fits[v.session] = map[*paneView]struct{}{}
	}
	s.fits[v.session][v] = struct{}{}
}

// releaseFit drops v's hold on its window, and gives the window back to
// its clients when v was the last viewer fitting it.
func (s *Server) releaseFit(v *paneView) {
	s.fmu.Lock()
	set := s.fits[v.session]
	delete(set, v)
	last := len(set) == 0
	if last {
		delete(s.fits, v.session)
	}
	s.fmu.Unlock()
	if last {
		s.followClients(v.session)
	}
}

// followClients makes a session's window follow the size of the client
// looking at it again. Unsetting window-size is what does it: tmux's
// resize-window -A would set the window back to "manual".
func (s *Server) followClients(session string) {
	_, _ = s.Tmux.Run("set-option", "-w", "-u", "-t", "="+session+":", "window-size")
}

// ResetWindowSizes makes every window on the socket follow its clients
// again. At start no viewer is fitting one, so a window still sized by
// hand was left so by a daemon that stopped first.
func (s *Server) ResetWindowSizes() {
	out, err := s.Tmux.Run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return
	}
	for _, name := range strings.Fields(out) {
		s.followClients(name)
	}
}

// frame is what the pane shows now: while it is scrolled back, the part
// of its history it is scrolled to.
func (v *paneView) frame() (Screen, error) {
	f, err := v.s.captureView(v.pane)
	if err != nil {
		return f, err
	}
	v.mu.Lock()
	f.Fitted = v.fitted
	v.scrolled = f.Scrolled
	v.mu.Unlock()
	return f, nil
}

// frames sends each new frame to send until ctx ends or the pane goes,
// which it reports as errPaneGone. It looks at the pane every
// screenInterval, and when keys go in, at once and then at typedLooks.
func (v *paneView) frames(ctx context.Context, send func([]byte) error) error {
	var last string
	t := time.NewTimer(screenInterval)
	defer t.Stop()
	var typed time.Time
	next := len(typedLooks)
	for {
		frame, err := v.frame()
		if err != nil {
			return errPaneGone
		}
		b, _ := json.Marshal(frame)
		if string(b) != last {
			last = string(b)
			if err := send(b); err != nil {
				return err
			}
		}
		wait := screenInterval
		for next < len(typedLooks) {
			d := time.Until(typed.Add(typedLooks[next]))
			next++
			if d > 0 {
				wait = d
				break
			}
		}
		t.Reset(wait)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		case <-v.wake:
			typed, next = time.Now(), 0
		}
	}
}

// errPaneGone means a work's agent pane closed: its agent ended.
var errPaneGone = badRequest("the agent's pane is gone")

// screenHandler streams the agent pane by reading the pane's contents and
// sending what the browser types as keys. Another machine's work streams
// the same way, from that machine.
func (s *Server) screenHandler(w http.ResponseWriter, r *http.Request) {
	if isRemote(r.PathValue("id")) {
		s.remoteScreen(w, r)
		return
	}
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, "no such task", http.StatusNotFound)
		return
	}
	v, err := s.paneView(wk)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer v.unfit()

	// A viewer that went away without closing (a phone asleep, a dropped
	// network) stops answering pings; ending the view then gives the
	// window back.
	go keepAlive(ctx, cancel, c)
	go func() {
		defer cancel()
		for {
			var m screenMsg
			if err := wsjson.Read(ctx, c, &m); err != nil {
				return
			}
			switch m.T {
			case "input":
				v.input(m.Data)
			case "fit":
				v.fit(m.Cols, m.Rows)
			case "unfit":
				v.unfit()
			case "scroll":
				v.scroll(m.Lines)
			case "live":
				v.live()
			}
		}
	}()
	err = v.frames(ctx, func(b []byte) error {
		wctx, done := context.WithTimeout(ctx, writeTimeout)
		defer done()
		return c.Write(wctx, websocket.MessageText, b)
	})
	if errors.Is(err, errPaneGone) {
		_ = c.Close(websocket.StatusNormalClosure, errPaneGone.Error())
	}
}

// How often a screen stream pings its viewer, and how long a ping or a
// frame may take before the viewer counts as gone.
var (
	pingEvery    = 20 * time.Second
	writeTimeout = 10 * time.Second
)

// keepAlive pings c until ctx ends, and cancels when a ping goes
// unanswered.
func keepAlive(ctx context.Context, cancel context.CancelFunc, c *websocket.Conn) {
	pingWebSocket(ctx, cancel, c, pingEvery, writeTimeout)
}

func pingWebSocket(ctx context.Context, cancel context.CancelFunc, c *websocket.Conn, interval, timeout time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, done := context.WithTimeout(ctx, timeout)
			err := c.Ping(pctx)
			done()
			if err != nil {
				cancel()
				return
			}
		}
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// capture reads a pane's size, cursor and lines with their colours, in one
// tmux call: the geometry's line, then the pane's. The lines are the live
// screen even while the pane is scrolled back, which Scrolled and Back
// say, so reading the agent's dialogs never reads its history instead.
func (s *Server) capture(pane string) (Screen, error) {
	out, err := s.Tmux.Run("display-message", "-p", "-t", pane, "#{pane_width} #{pane_height} #{cursor_x} #{cursor_y} #{cursor_flag} #{pane_in_mode} #{scroll_position}",
		";", "capture-pane", "-p", "-e", "-t", pane)
	if err != nil {
		return Screen{}, err
	}
	geo, text, _ := strings.Cut(out, "\n")
	f := strings.Fields(geo)
	if len(f) < 5 {
		return Screen{}, fmt.Errorf("unexpected pane geometry %q", geo)
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	sc := Screen{T: "screen", Cols: atoi(f[0]), Rows: atoi(f[1]), CX: atoi(f[2]), CY: atoi(f[3]), Cursor: f[4] == "1", Text: lines}
	if len(f) > 5 && f[5] == "1" {
		sc.Scrolled = true
		if len(f) > 6 {
			sc.Back = atoi(f[6])
		}
	}
	return sc, nil
}

// typeRaw sends what a browser terminal produced (letters, Enter, escape
// sequences for arrows) to a pane byte for byte.
func (s *Server) typeRaw(pane, data string) error {
	if data == "" {
		return nil
	}
	const chunk = 256
	b := []byte(data)
	for len(b) > 0 {
		n := min(chunk, len(b))
		args := []string{"send-keys", "-t", pane, "-H"}
		for _, c := range b[:n] {
			args = append(args, fmt.Sprintf("%02x", c))
		}
		if _, err := s.Tmux.Run(args...); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}
