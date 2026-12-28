package daemon_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

func TestLivePreviewChild(t *testing.T) {
	ready := os.Getenv("LASAGNA_LIVE_TEST_FILE")
	if ready == "" {
		return
	}
	bind := "127.0.0.1:0"
	if os.Getenv("LASAGNA_LIVE_TEST_WILDCARD") != "" {
		bind = "0.0.0.0:0"
	}
	ln, err := net.Listen("tcp4", bind)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(struct {
		Addr string
		PID  int
	}{ln.Addr().String(), os.Getpid()})
	if err := os.WriteFile(ready, data, 0o600); err != nil {
		t.Fatal(err)
	}
	err = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Origin") != "" {
			http.Error(w, "client credentials forwarded", http.StatusBadRequest)
			return
		}
		w.Header().Set("Set-Cookie", "upstream-secret=1")
		switch r.URL.Path {
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			_, _ = io.WriteString(w, "export const value = 1;")
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<script type=module src=/app.js></script>")
		}
	}))
	t.Fatal(err)
}

func openLivePreview(t *testing.T, c *client.Client, id, target string) (int, string, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"url": target, "live": true})
	req, err := http.NewRequest(http.MethodPost, c.Base+"/works/"+url.PathEscape(id)+"/preview", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, "", ""
	}
	var result struct {
		URL string `json:"url"`
		Key string `json:"key"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, result.URL, result.Key
}

func liveRequest(t *testing.T, address, method, key, origin, host string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.AddCookie(&http.Cookie{Name: "lasagna_live", Value: key})
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Authorization", "Bearer mac-secret")
	req.Header.Set("Referer", "http://127.0.0.1/private")
	res, err := (&http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, string(body)
}

func TestRemoteLivePreview(t *testing.T) {
	for _, exe := range []string{"tmux", "lsof"} {
		if _, err := exec.LookPath(exe); err != nil {
			t.Skip(exe + " is needed to verify work process ownership")
		}
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	node.Tmux = tmux.Tmux{Socket: "lasagna-live-test-" + strconv.Itoa(os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() { _, _ = node.Tmux.Run("kill-server") })
	start := func(session string, wildcard bool) (string, int) {
		t.Helper()
		ready := filepath.Join(t.TempDir(), "listen")
		command := "LASAGNA_LIVE_TEST_FILE=" + shell.Quote(ready)
		if wildcard {
			command += " LASAGNA_LIVE_TEST_WILDCARD=1"
		}
		command += " " + shell.Quote(os.Args[0]) + " -test.run '^TestLivePreviewChild$'; sleep 120"
		if _, err := node.Tmux.Run("new-session", "-d", "-s", session, command); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Addr string
			PID  int
		}
		eventually(t, "live listener", func() bool {
			data, _ := os.ReadFile(ready)
			return json.Unmarshal(data, &result) == nil && result.PID != 0
		})
		return result.Addr, result.PID
	}
	addr, pid := start("live", false)
	wild, _ := start("wild", true)
	ending, _ := start("ending", false)
	online, _ := start("online", false)
	_, wildPort, _ := net.SplitHostPort(wild)
	if _, err := node.Tmux.Run("new-session", "-d", "-s", "other", "sleep 120"); err != nil {
		t.Fatal(err)
	}
	for _, work := range []api.Work{
		{ID: "w1", Summary: "Live", Folder: t.TempDir(), Session: "live"},
		{ID: "w2", Summary: "Other", Folder: t.TempDir(), Session: "other"},
		{ID: "w3", Summary: "Wildcard", Folder: t.TempDir(), Session: "wild"},
		{ID: "w5", Summary: "Online", Folder: t.TempDir(), Session: "online"},
		{ID: "w4", Summary: "Ending", Folder: t.TempDir(), Session: "ending"},
	} {
		if _, err := node.Store.Insert(work); err != nil {
			t.Fatal(err)
		}
	}
	if status, _, _ := openLivePreview(t, clientOf(node), "w1", "http://"+addr); status < 400 || status >= 500 {
		t.Fatalf("local live preview returned %d", status)
	}
	join(t, main, node)
	c := clientOf(main)
	for _, tc := range []struct{ work, target string }{
		{"mini:w2", "http://" + addr},
		{"mini:w3", "http://127.0.0.1:" + wildPort},
	} {
		if status, _, _ := openLivePreview(t, c, tc.work, tc.target); status < 400 {
			t.Fatalf("unowned or wildcard listener %s returned %d", tc.work, status)
		}
	}
	status, opened, key := openLivePreview(t, c, "mini:w1", "http://"+addr+"/")
	u, err := url.Parse(opened)
	if status != http.StatusOK || err != nil || u.Hostname() != "127.0.0.1" || u.Host == addr || key == "" || strings.Contains(opened, key) {
		t.Fatalf("invalid live preview: status %d URL %q", status, opened)
	}
	for _, tc := range []struct{ key, origin, host string }{
		{"", "", ""},
		{"incorrect", "", ""},
		{key, "https://example.invalid", ""},
		{key, "", "example.invalid"},
	} {
		if status, _, _ := liveRequest(t, opened, http.MethodGet, tc.key, tc.origin, tc.host); status < 400 {
			t.Fatalf("unauthorized request %+v returned %d", tc, status)
		}
	}
	status, h, body := liveRequest(t, opened, http.MethodGet, key, "", "")
	csp := h.Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "worker-src 'none'"} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("missing %q in CSP %q", directive, csp)
		}
	}
	if status != http.StatusOK || !strings.Contains(body, "type=module") || h.Get("Set-Cookie") != "" {
		t.Fatalf("live document status %d, headers %v, body %q", status, h, body)
	}
	asset := u.ResolveReference(&url.URL{Path: "/app.js"}).String()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		status, h, body = liveRequest(t, asset, method, key, "", "")
		if status != http.StatusOK || !strings.Contains(h.Get("Content-Type"), "javascript") || (method == http.MethodHead && body != "") {
			t.Fatalf("%s module status %d, headers %v, body %q", method, status, h, body)
		}
	}
	if status, _, _ := liveRequest(t, asset, http.MethodPost, key, "", ""); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST returned %d", status)
	}
	if status, _, _ := liveRequest(t, u.ResolveReference(&url.URL{Path: "/"}).String(), http.MethodDelete, "", "", ""); status < 400 {
		t.Fatalf("unauthorized revocation returned %d", status)
	}
	if status, _, _ := liveRequest(t, u.ResolveReference(&url.URL{Path: "/"}).String(), http.MethodDelete, key, "", ""); status >= 300 {
		t.Fatalf("revocation returned %d", status)
	}
	eventually(t, "revoked listener to close", func() bool {
		conn, err := net.DialTimeout("tcp", u.Host, 100*time.Millisecond)
		if err != nil {
			return true
		}
		conn.Close()
		return false
	})
	status, endedURL, endedKey := openLivePreview(t, c, "mini:w4", "http://"+ending+"/")
	if status != http.StatusOK {
		t.Fatalf("opening ending work returned %d", status)
	}
	if _, err := node.Store.SetStatus("w4", api.StatusCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := liveRequest(t, endedURL, http.MethodGet, endedKey, "", ""); status < 400 {
		t.Fatalf("completed work returned %d", status)
	}

	// Keep the tmux session alive while a different process claims its port.
	_, opened, key = openLivePreview(t, c, "mini:w1", "http://"+addr+"/")
	if opened == "" || key == "" {
		t.Fatal("could not reopen preview")
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
	var replacement net.Listener
	eventually(t, "replacement listener", func() bool {
		replacement, _ = net.Listen("tcp4", addr)
		return replacement != nil
	})
	received := make(chan struct{}, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		_, _ = io.WriteString(w, "other process")
	})}
	go func() { _ = server.Serve(replacement) }()
	t.Cleanup(func() { _ = server.Close() })
	if status, _, _ := liveRequest(t, opened, http.MethodGet, key, "", ""); status < 400 {
		t.Fatalf("replacement listener returned %d", status)
	}
	select {
	case <-received:
		t.Fatal("HTTP request reached another process")
	default:
	}
	status, fresh, freshKey := openLivePreview(t, c, "mini:w4", "http://"+ending+"/")
	if status < 400 || freshKey != "" || fresh != "" {
		t.Fatal("completed work reopened")
	}
	// Check disconnect independently of the revoked preview above.
	status, fresh, freshKey = openLivePreview(t, c, "mini:w5", "http://"+online+"/")
	if status != http.StatusOK {
		t.Fatal("could not open a fresh listener")
	}
	watch, err := http.NewRequest(http.MethodHead, fresh, nil)
	if err != nil {
		t.Fatal(err)
	}
	watch.AddCookie(&http.Cookie{Name: "lasagna_live", Value: freshKey})
	watch.Header.Set("X-Lasagna-Watch", freshKey)
	result := make(chan int, 1)
	go func() {
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(watch)
		if err != nil {
			result <- 0
			return
		}
		res.Body.Close()
		result <- res.StatusCode
	}()
	select {
	case code := <-result:
		t.Fatalf("watch returned early: %d", code)
	case <-time.After(150 * time.Millisecond):
	}
	node.StopRemote()
	if code := <-result; code != http.StatusNoContent {
		t.Fatalf("disconnect watch returned %d", code)
	}
	disconnected, err := url.Parse(fresh)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "disconnected listener to close", func() bool {
		conn, err := net.DialTimeout("tcp", disconnected.Host, 100*time.Millisecond)
		if err != nil {
			return true
		}
		conn.Close()
		return false
	})
}
