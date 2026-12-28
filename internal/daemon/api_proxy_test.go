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
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

func TestAPIProxyChild(t *testing.T) {
	ready := os.Getenv("LASAGNA_API_PROXY_TEST_FILE")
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
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		_ = json.NewEncoder(w).Encode(struct {
			Method      string      `json:"method"`
			Body        []byte      `json:"body"`
			Path        string      `json:"path"`
			EscapedPath string      `json:"escapedPath"`
			Query       string      `json:"query"`
			Address     string      `json:"address"`
			Headers     http.Header `json:"headers"`
		}{r.Method, body, r.URL.Path, r.URL.EscapedPath(), r.URL.RawQuery, r.Context().Value(http.LocalAddrContextKey).(net.Addr).String(), r.Header})
	}))
	t.Fatal(err)
}

func openAPIProxy(t *testing.T, c *client.Client, work, target string) (int, string, string) {
	t.Helper()
	return openAPIProxyAt(t, c, work, target, 0)
}

func openAPIProxyAt(t *testing.T, c *client.Client, work, target string, port int) (int, string, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"url": target, "local_port": port})
	req, err := http.NewRequest(http.MethodPost, c.Base+"/works/"+url.PathEscape(work)+"/api-proxy", bytes.NewReader(body))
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

func twoAPIServers(t *testing.T) (*client.Client, string, string, func()) {
	for _, exe := range []string{"tmux", "lsof"} {
		if _, err := exec.LookPath(exe); err != nil {
			t.Skip(exe + " is needed to verify work process ownership")
		}
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	node.Tmux = tmux.Tmux{Socket: "lasagna-api-proxy-test-" + strconv.Itoa(os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() { _, _ = node.Tmux.Run("kill-server") })
	start := func(session, id string) string {
		t.Helper()
		ready := filepath.Join(t.TempDir(), "listen")
		command := "LASAGNA_API_PROXY_TEST_FILE=" + shell.Quote(ready) + " " + shell.Quote(os.Args[0]) + " -test.run '^TestAPIProxyChild$'; sleep 120"
		if _, err := node.Tmux.Run("new-session", "-d", "-s", session, command); err != nil {
			t.Fatal(err)
		}
		var addr string
		eventually(t, "API listener", func() bool {
			data, _ := os.ReadFile(ready)
			addr = string(data)
			return addr != ""
		})
		if _, err := node.Store.Insert(api.Work{ID: id, Summary: "API", Folder: t.TempDir(), Session: session}); err != nil {
			t.Fatal(err)
		}
		return addr
	}
	addr, addr2 := start("api", "w1"), start("api2", "w2")
	target := "http://" + addr + "/"
	if status, _, _ := openAPIProxy(t, clientOf(node), "w1", target); status < 400 {
		t.Fatalf("local work returned %d", status)
	}
	join(t, main, node)
	c := clientOf(main)
	if status, _, _ := openAPIProxy(t, c, "mini:w2", target); status < 400 {
		t.Fatalf("wrong work returned %d", status)
	}
	return c, addr, addr2, node.StopRemote
}

type tunnelState struct{ Active bool }

func tunnelControl(t *testing.T, c *client.Client, work, key, action string) (int, tunnelState) {
	t.Helper()
	data, _ := json.Marshal(map[string]string{"key": key, "action": action})
	req, err := http.NewRequest("POST", c.Base+"/works/"+url.PathEscape(work)+"/api-proxy", bytes.NewReader(data))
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
	var state tunnelState
	if res.StatusCode == 200 {
		if err := json.NewDecoder(res.Body).Decode(&state); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode, state
}

func TestRemoteAPIProxy(t *testing.T) {
	c, addr, addr2, disconnect := twoAPIServers(t)
	status, address, key := openAPIProxy(t, c, "mini:w1", "http://"+addr+"/")
	u, err := url.Parse(address)
	if status != http.StatusOK || err != nil || u.Hostname() != "127.0.0.1" || u.Host == addr || key == "" {
		t.Fatalf("invalid proxy: status %d URL %q", status, address)
	}
	if u.Path != "/" || u.RawQuery != "" {
		t.Fatal("expected plain loopback URL")
	}
	for _, port := range []int{-1, 80, 65536} {
		if code, _, _ := openAPIProxyAt(t, c, "mini:w2", "http://"+addr2+"/", port); code != 400 {
			t.Fatalf("invalid port %d: status %d", port, code)
		}
	}
	taken, _ := strconv.Atoi(u.Port())
	if code, _, _ := openAPIProxyAt(t, c, "mini:w2", "http://"+addr2+"/", taken); code != 409 {
		t.Fatalf("occupied port: status %d", code)
	}
	status2, address2, key2 := openAPIProxy(t, c, "mini:w2", "http://"+addr2+"/")
	if status2 != 200 || address == address2 || key == key2 {
		t.Fatalf("second port %d %s", status2, address2)
	}
	if code, _ := tunnelControl(t, c, "mini:w2", key, "poll"); code < 400 {
		t.Fatal("control accepted across works")
	}
	if code, _ := tunnelControl(t, c, "mini:w1", "fake", "poll"); code < 400 {
		t.Fatal("bogus key accepted")
	}
	if code, state := tunnelControl(t, c, "mini:w1", key, "poll"); code != 200 || !state.Active {
		t.Fatal("no active forward")
	}
	if curl, err := exec.LookPath("curl"); err == nil {
		if out, err := exec.Command(curl, "-qsS", "--noproxy", "*", "--max-time", "8", address).Output(); err != nil || !bytes.Contains(out, []byte(addr)) {
			t.Fatalf("plain curl: %v %s", err, out)
		}
	}
	check := func(base, addr, method string, body []byte) {
		t.Helper()
		req, err := http.NewRequest(method, base+"items/a%2Fb%20c?limit=2&sort=asc", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer app-key")
		req.Header.Set("X-Test-Custom", "hello")
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Close = true
		res, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var result struct {
			Method, Address, EscapedPath, Query string
			Body                                []byte
			Headers                             http.Header
		}
		if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || result.Address != addr || result.Method != method || result.EscapedPath != "/items/a%2Fb%20c" || result.Query != "limit=2&sort=asc" || !bytes.Equal(result.Body, body) || result.Headers.Get("Authorization") != "Bearer app-key" || result.Headers.Get("X-Test-Custom") != "hello" || result.Headers.Get("X-Lasagna-Stream") != "" {
			t.Fatalf("bad %s response %d, address %s, body length %d", method, res.StatusCode, result.Address, len(result.Body))
		}
	}
	var sockets []net.Conn
	for _, v := range []string{address, address2} {
		endpoint, _ := url.Parse(v)
		conn, err := net.DialTimeout("tcp4", endpoint.Host, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		sockets = append(sockets, conn)
		if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: localhost\r\n\r\n")); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		if _, err := conn.Read(make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
	}
	// An HTTP client may close its upload before reading the response.
	half, err := net.DialTimeout("tcp4", u.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer half.Close()
	_ = half.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = io.WriteString(half, "GET /half HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err = half.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(half); err != nil || !bytes.Contains(b, []byte(`"path":"/half"`)) {
		t.Fatalf("half close: %v %s", err, b)
	}
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "PROPFIND"} {
		check(address, addr, method, []byte{0, 42, 255, 128})
	}
	check(address2, addr2, "POST", bytes.Repeat([]byte("test"), 64000))
	if code, _ := tunnelControl(t, c, "mini:w1", key, "stop"); code != 200 {
		t.Fatalf("stop %d", code)
	}
	eventually(t, "revoked API proxy to close", func() bool {
		conn, err := net.DialTimeout("tcp", u.Host, 100*time.Millisecond)
		if err != nil {
			return true
		}
		conn.Close()
		return false
	})
	_ = sockets[0].SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.Copy(io.Discard, sockets[0]); err != nil {
		t.Fatal(err)
	}
	check(address2, addr2, "DELETE", nil)
	// Reuse the released port, then disconnect the machine. Both forwards
	// and their established connections must close without app intervention.
	code, again, _ := openAPIProxyAt(t, c, "mini:w1", "http://"+addr+"/", taken)
	if code != 200 || again != address {
		t.Fatalf("requested port %d got %d %s", taken, code, again)
	}
	check(again, addr, "POST", []byte("exact port"))
	disconnect()
	eventually(t, "all listeners to close on disconnect", func() bool {
		for _, base := range []string{again, address2} {
			u, _ := url.Parse(base)
			conn, err := net.DialTimeout("tcp4", u.Host, 100*time.Millisecond)
			if err == nil {
				conn.Close()
				return false
			}
		}
		return true
	})
	_ = sockets[1].SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.Copy(io.Discard, sockets[1]); err != nil {
		t.Fatal(err)
	}
}
