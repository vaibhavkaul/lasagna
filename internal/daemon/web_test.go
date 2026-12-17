package daemon_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// req makes a request to the test daemon, with the token when bearer is
// set and the cookie when there is one, and doesn't follow redirects.
func req(t *testing.T, c *client.Client, method, path, body string, bearer bool, cookie *http.Cookie) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, c.Base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer {
		r.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func sessionCookie(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == "lasagna_session" && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("session cookie should be HttpOnly and SameSite=Strict: %+v", c)
			}
			return c
		}
	}
	t.Fatalf("no session cookie in %v", resp.Header.Values("Set-Cookie"))
	return nil
}

// paneHas waits for the work's pane to show want.
func paneHas(t *testing.T, srv *daemon.Server, w api.Work, want string, count int) {
	t.Helper()
	var out string
	for i := 0; i < 50; i++ {
		out, _ = srv.Tmux.Run("capture-pane", "-p", "-t", "="+w.Session+":")
		if strings.Count(out, want) >= count {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("pane never showed %q %d times:\n%s", want, count, out)
}

func TestWebSendAndKeys(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "send", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if resp := req(t, c, "POST", "/works/"+w.ID+"/send", `{"text":"echo web-said-hi","enter":true}`, true, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("send: %d", resp.StatusCode)
	}
	paneHas(t, srv, w, "web-said-hi", 2) // the command and its output

	if resp := req(t, c, "POST", "/works/"+w.ID+"/keys", `{"keys":["rm -rf /"]}`, true, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a key outside the allow-list: %d, want 400", resp.StatusCode)
	}
	if resp := req(t, c, "POST", "/works/"+w.ID+"/keys", `{"keys":["C-c","Enter"]}`, true, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("allowed keys: %d", resp.StatusCode)
	}
}

// The screen stream sends the agent pane's frames and types what it's sent.
func TestWebScreen(t *testing.T) {
	c, _, _ := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "screen", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.Base, "http")+"/works/"+w.ID+"/screen",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]string{"t": "input", "data": "echo on-the-screen\r"}); err != nil {
		t.Fatal(err)
	}
	for {
		var f daemon.Screen
		if err := wsjson.Read(ctx, conn, &f); err != nil {
			t.Fatalf("reading frames: %v", err)
		}
		if f.Cols == 0 || f.Rows == 0 || len(f.Text) == 0 {
			t.Fatalf("frame without a size or lines: %+v", f)
		}
		if strings.Count(strings.Join(f.Text, "\n"), "on-the-screen") >= 2 {
			return
		}
	}
}

func TestWebSessionLoginLogout(t *testing.T) {
	c, _, _ := startServer(t)
	if resp := req(t, c, "POST", "/session", `{"token":"wrong"}`, false, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", resp.StatusCode)
	}
	resp := req(t, c, "POST", "/session", `{"token":"`+c.Token+`"}`, false, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("sign in: %d", resp.StatusCode)
	}
	cookie := sessionCookie(t, resp)
	if resp := req(t, c, "GET", "/works", "", false, cookie); resp.StatusCode != http.StatusOK {
		t.Fatalf("works with the cookie: %d", resp.StatusCode)
	}
	if resp := req(t, c, "POST", "/logout", "", false, cookie); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if resp := req(t, c, "GET", "/works", "", false, cookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("works after logout: %d, want 401", resp.StatusCode)
	}
}

func TestWebLoginCode(t *testing.T) {
	c, _, srv := startServer(t)
	now := time.Now()
	srv.SetWebClock(func() time.Time { return now })
	code := func() string {
		var out struct{ Code string }
		resp := req(t, c, "POST", "/web/code", "", true, nil)
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Code == "" {
			t.Fatalf("code: %d %v", resp.StatusCode, err)
		}
		return out.Code
	}

	first := code()
	resp := req(t, c, "GET", "/login?code="+first, "", false, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("code exchange: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	cookie := sessionCookie(t, resp)
	if resp := req(t, c, "GET", "/web/me", "", false, cookie); resp.StatusCode != http.StatusOK {
		t.Fatalf("me with the cookie: %d", resp.StatusCode)
	}
	if resp := req(t, c, "GET", "/login?code="+first, "", false, nil); resp.Header.Get("Location") != "/?login=expired" {
		t.Fatalf("a used code should not sign in again: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	late := code()
	now = now.Add(11 * time.Minute)
	if resp := req(t, c, "GET", "/login?code="+late, "", false, nil); resp.Header.Get("Location") != "/?login=expired" {
		t.Fatalf("an expired code should not sign in: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// A link that names a work (Open on Phone's ?work=) keeps it through
// sign-in: on a good token, a good or spent code, and a stale token, so the
// work still opens once the browser is signed in.
func TestWebSignInKeepsWork(t *testing.T) {
	c, _, _ := startServer(t)
	code := func() string {
		var out struct{ Code string }
		resp := req(t, c, "POST", "/web/code", "", true, nil)
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Code == "" {
			t.Fatalf("code: %d %v", resp.StatusCode, err)
		}
		return out.Code
	}
	for _, tc := range []struct{ path, want string }{
		{"/?token=" + c.Token + "&work=mini%3Aw-92fa", "/?work=mini%3Aw-92fa"},
		{"/?token=stale&work=w-324c", "/login?login=bad&work=w-324c"},
		{"/?token=stale", "/login?login=bad"},
	} {
		if got := req(t, c, "GET", tc.path, "", false, nil).Header.Get("Location"); got != tc.want {
			t.Errorf("%s went to %q, want %q", tc.path, got, tc.want)
		}
	}
	first := code()
	if got := req(t, c, "GET", "/login?code="+first+"&work=w-cac8", "", false, nil).Header.Get("Location"); got != "/?work=w-cac8" {
		t.Errorf("a code with a work went to %q", got)
	}
	if got := req(t, c, "GET", "/login?code="+first+"&work=w-cac8", "", false, nil).Header.Get("Location"); got != "/?login=expired&work=w-cac8" {
		t.Errorf("a spent code with a work went to %q", got)
	}
}

func TestWebStaticAndAuth(t *testing.T) {
	c, _, _ := startServer(t)
	resp := req(t, c, "GET", "/", "", false, nil)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "/app/main.js") {
		t.Fatalf("index: %d %q", resp.StatusCode, body)
	}
	resp = req(t, c, "GET", "/app/main.js", "", false, nil)
	js, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bundle: %d", resp.StatusCode)
	}
	// The page is the Mac app's layout: the chat, its cards and composer,
	// and the diff and PR sheets, on the routes the app uses.
	for _, want := range []string{"/events?chat=1", "/chat?limit=", "/prompt", "/mode", "/diff", "/commands", "/prs", "/screen", "/pair", "/send-all", "/deliveries/", "/approvals/"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("the bundle doesn't use %s", want)
		}
	}
	resp = req(t, c, "GET", "/app/app.css", "", false, nil)
	css, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(css), "prefers-color-scheme:dark") && !strings.Contains(string(css), "prefers-color-scheme: dark") {
		t.Errorf("styles: %d, no dark palette", resp.StatusCode)
	}
	for _, path := range []string{"/works", "/web/me", "/events"} {
		if resp := req(t, c, "GET", path, "", false, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without a token or cookie: %d, want 401", path, resp.StatusCode)
		}
	}
	if resp := req(t, c, "POST", "/web/code", "", false, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a login code without a token: %d, want 401", resp.StatusCode)
	}
}

// A browser's session cookie is sent by any page on this host, whatever
// its port, so a change made with it must be JSON from the web UI's own
// origin. The token is enough on its own.
func TestWebCookieChangesNeedTheirOwnOrigin(t *testing.T) {
	c, _, _ := startServer(t)
	cookie := sessionCookie(t, req(t, c, "POST", "/session", `{"token":"`+c.Token+`"}`, false, nil))
	post := func(ctype, origin string, withCookie bool) int {
		r, _ := http.NewRequest("POST", c.Base+"/web/code", strings.NewReader("{}"))
		if withCookie {
			r.AddCookie(cookie)
		} else {
			r.Header.Set("Authorization", "Bearer "+c.Token)
		}
		r.Header.Set("Content-Type", ctype)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, tc := range []struct {
		ctype, origin string
		cookie        bool
		want          int
	}{
		{"application/json", c.Base, true, http.StatusOK},
		{"application/json", "http://localhost:1", true, http.StatusForbidden},
		{"application/json", "", true, http.StatusForbidden},
		{"text/plain", c.Base, true, http.StatusForbidden},
		{"text/plain", "", false, http.StatusOK},
	} {
		if got := post(tc.ctype, tc.origin, tc.cookie); got != tc.want {
			t.Errorf("%s from %q (cookie %v): %d, want %d", tc.ctype, tc.origin, tc.cookie, got, tc.want)
		}
	}
}

// A page whose own name was rebound to this machine's address still names
// itself in Host, and gets nothing; loopback names are answered.
func TestOnlyKnownHostsAreAnswered(t *testing.T) {
	c, _, _ := startServer(t)
	_, port, _ := strings.Cut(strings.TrimPrefix(c.Base, "http://"), ":")
	for host, want := range map[string]int{"rebound.example:" + port: http.StatusMisdirectedRequest, "localhost:" + port: http.StatusOK} {
		r, _ := http.NewRequest("GET", c.Base+"/health", nil)
		r.Host = host
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("Host %s: %d, want %d", host, resp.StatusCode, want)
		}
	}
}
