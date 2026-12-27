package daemon_test

import (
	"bytes"
	"encoding/json"
	"errors"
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

func TestDevelopmentPreviewChild(t *testing.T) {
	ready := os.Getenv("LASAGNA_PREVIEW_TEST_FILE")
	if ready == "" {
		return
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ready, []byte(ln.Addr().String()), 0o600); err != nil {
		t.Fatal(err)
	}
	err = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" ||
			r.URL.Query().Has("_lasagna_preview") || r.URL.Query().Has("token") {
			http.Error(w, "credential reached the work server", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/docs/?from=redirect", http.StatusFound)
		case "/elsewhere":
			http.Redirect(w, r, "https://example.invalid/", http.StatusFound)
		case "/style.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = io.WriteString(w, "body { color: green; }")
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Set-Cookie", "app-secret=1")
			_, _ = io.WriteString(w, "<html><link rel=stylesheet href=/style.css><p>Work preview</p></html>")
		}
	}))
	t.Fatal(err)
}

func requestPreview(t *testing.T, c *client.Client, id, target string) (status int, opened string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"url": target})
	r, err := http.NewRequest(http.MethodPost, c.Base+"/works/"+url.PathEscape(id)+"/preview", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(res.Body)
		t.Logf("preview response %d: %s", res.StatusCode, data)
		return res.StatusCode, ""
	}
	var result struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, result.URL
}

func readPreview(t *testing.T, target, method, fetchSite string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", fetchSite)
	req.Header.Set("Cookie", "other-app-secret=1")
	req.Header.Set("Authorization", "Bearer other-app-secret")
	req.Header.Set("Referer", "https://example.invalid/?token=other-app-secret")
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

func TestWorkDevelopmentPreview(t *testing.T) {
	for _, exe := range []string{"tmux", "lsof"} {
		if _, err := exec.LookPath(exe); err != nil {
			t.Skip(exe + " is needed to verify work process ownership")
		}
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	node.Tmux = tmux.Tmux{Socket: "lasagna-preview-test-" + strconv.Itoa(os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() { _, _ = node.Tmux.Run("kill-server") })
	ready := filepath.Join(t.TempDir(), "listen")
	command := "LASAGNA_PREVIEW_TEST_FILE=" + shell.Quote(ready) + " " + shell.Quote(os.Args[0]) + " -test.run '^TestDevelopmentPreviewChild$'"
	if _, err := node.Tmux.Run("new-session", "-d", "-s", "preview", command); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "Preview", Folder: t.TempDir(), Session: "preview"}); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Tmux.Run("new-session", "-d", "-s", "other-work", "sleep 120"); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.Insert(api.Work{ID: "w2", Summary: "Other", Folder: t.TempDir(), Session: "other-work"}); err != nil {
		t.Fatal(err)
	}
	var addr string
	eventually(t, "the work's development server", func() bool {
		data, _ := os.ReadFile(ready)
		addr = string(data)
		return addr != ""
	})
	localClient := clientOf(node)
	if status, opened := requestPreview(t, localClient, "w1", "http://"+addr+"/docs?token=hidden"); status != http.StatusOK ||
		opened != "http://"+addr+"/docs" {
		t.Fatalf("local preview status %d, URL %q", status, opened)
	}
	join(t, main, node)
	c := clientOf(main)
	if status, _ := requestPreview(t, c, "mini:w2", "http://"+addr); status != http.StatusConflict {
		t.Fatalf("other work's listener returned %d", status)
	}
	for _, rejected := range []string{"https://example.invalid:3000", "http://127.0.0.1.example.invalid:3000",
		"http://user:pass@" + addr, "http://127.0.0.1:22", "http://0.0.0.0:3000"} {
		if status, _ := requestPreview(t, c, "mini:w1", rejected); status != http.StatusBadRequest {
			t.Fatalf("invalid address %q returned %d", rejected, status)
		}
	}
	status, opened := requestPreview(t, c, "mini:w1", "http://"+addr+"/redirect?token=hidden")
	if status != http.StatusOK {
		t.Fatalf("open joined preview returned %d", status)
	}
	preview, err := url.Parse(opened)
	if err != nil || preview.Hostname() != "127.0.0.1" || preview.Host == addr || preview.Path != "/redirect" {
		t.Fatalf("invalid local preview URL %q, %v", opened, err)
	}
	status, response, _ := readPreview(t, opened, http.MethodGet, "none")
	destination, err := url.Parse(response.Get("Location"))
	if status != http.StatusFound || err != nil || destination.Host != "" || destination.Path != "/docs/" {
		t.Fatalf("preview redirect status %d, headers %v", status, response)
	}
	status, response, body := readPreview(t, preview.ResolveReference(destination).String(), http.MethodGet, "none")
	if status != http.StatusOK || !strings.Contains(body, "Work preview") || response.Get("Set-Cookie") != "" ||
		!strings.Contains(response.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("preview status %d, headers %v, body %q", status, response, body)
	}
	assets := preview.ResolveReference(&url.URL{Path: "/style.css"}).String()
	if status, response, _ := readPreview(t, assets, http.MethodGet, "same-origin"); status != http.StatusOK ||
		response.Get("Content-Type") != "text/css" {
		t.Fatalf("same-origin asset status %d, headers %v", status, response)
	}
	if status, _, _ := readPreview(t, assets, http.MethodGet, "cross-site"); status != http.StatusNotFound {
		t.Fatalf("cross-site asset status %d", status)
	}
	if status, _, _ := readPreview(t, opened, http.MethodPost, "same-origin"); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST preview returned %d", status)
	}
	extern := preview.ResolveReference(&url.URL{Path: "/elsewhere"}).String()
	if status, response, _ := readPreview(t, extern, http.MethodGet, "same-origin"); status != http.StatusFound ||
		response.Get("Location") != "" {
		t.Fatalf("external redirect status %d, headers %v", status, response)
	}
	if status, _, body := readPreview(t, assets, http.MethodHead, "same-origin"); status != http.StatusOK || body != "" {
		t.Fatalf("HEAD preview status %d, body %q", status, body)
	}
	status, second := requestPreview(t, c, "mini:w1", "http://"+addr)
	if status != http.StatusOK {
		t.Fatalf("another preview status %d", status)
	}
	if _, err := node.Store.SetStatus("w1", api.StatusCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := readPreview(t, assets, http.MethodGet, "same-origin"); status != http.StatusBadGateway {
		t.Fatalf("stale preview status %d", status)
	}
	closed := func(address string) func() bool {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		return func() bool {
			conn, err := net.DialTimeout("tcp", u.Host, 100*time.Millisecond)
			if err != nil {
				var netErr *net.OpError
				return errors.As(err, &netErr)
			}
			conn.Close()
			return false
		}
	}
	eventually(t, "the stale preview to close", closed(opened))
	node.StopRemote()
	eventually(t, "the disconnected preview to close", closed(second))
	if status, _ := requestPreview(t, c, "mini:w1", "http://"+addr); status != http.StatusServiceUnavailable {
		t.Fatalf("offline preview status %d", status)
	}
}
