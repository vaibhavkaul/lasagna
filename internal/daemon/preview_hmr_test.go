package daemon_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/shell"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

const testViteTarget = "/vite/%2Fstream?token=hmr%2Btest&order=2"

func TestWorkPreviewViteChild(t *testing.T) {
	ready := os.Getenv("LASAGNA_VITE_HMR_TEST_FILE")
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
	var feeds atomic.Int32
	err = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != testViteTarget || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Origin") != "" || r.Header.Get("Referer") != "" || r.Header.Get("X-Test-Private") != "" {
			http.Error(w, "unexpected request on the work server", http.StatusBadRequest)
			return
		}
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"vite-hmr"}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		feed := fmt.Sprintf("%s.%d", ready, feeds.Add(1))
		defer os.WriteFile(feed+".closed", nil, 0o600)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, frame := range []struct {
			kind websocket.MessageType
			body string
		}{
			{websocket.MessageText, `{"type":"connected","data":"secret"}`},
			{websocket.MessageBinary, `{"type":"full-reload"}`},
			{websocket.MessageText, `{"type":"custom","data":"secret"}`},
			{websocket.MessageText, `{"type":"error","err":{"stack":"secret"}}`},
			{websocket.MessageText, `{"type":"update","updates":[{"path":"/secret"}]}`},
			{websocket.MessageText, `{"type":"full-reload","path":"https://example.invalid"}`},
			{websocket.MessageText, `{"type":"connected"}`},
		} {
			if ws.Write(ctx, frame.kind, []byte(frame.body)) != nil {
				return
			}
		}
		for {
			_, message, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			_ = os.WriteFile(feed+".payload", message, 0o600)
		}
	}))
	t.Fatal(err)
}

func TestWorkPreviewViteNotifications(t *testing.T) {
	for _, exe := range []string{"tmux", "lsof"} {
		if _, err := exec.LookPath(exe); err != nil {
			t.Skip(exe + " is needed to verify work process ownership")
		}
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	node.Tmux = tmux.Tmux{Socket: "lasagna-vite-hmr-test-" + strconv.Itoa(os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() { _, _ = node.Tmux.Run("kill-server") })
	ready := filepath.Join(t.TempDir(), "listen")
	command := "LASAGNA_VITE_HMR_TEST_FILE=" + shell.Quote(ready) + " " + shell.Quote(os.Args[0]) + " -test.run '^TestWorkPreviewViteChild$'"
	if _, err := node.Tmux.Run("new-session", "-d", "-s", "vite", command); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "Vite", Folder: t.TempDir(), Session: "vite"}); err != nil {
		t.Fatal(err)
	}
	var addr string
	eventually(t, "the Vite listener", func() bool {
		data, _ := os.ReadFile(ready)
		addr = string(data)
		return addr != ""
	})
	join(t, main, node)
	open := func() (string, string) {
		t.Helper()
		status, opened, key := openLivePreview(t, clientOf(main), "mini:w1", "http://"+addr)
		if status != http.StatusOK {
			t.Fatalf("opening Vite preview returned %d", status)
		}
		return opened, key
	}
	opened, key := open()
	dial := func(opened, key string, protocols []string) (*websocket.Conn, *http.Response, error) {
		t.Helper()
		u, err := url.Parse(opened)
		if err != nil {
			t.Fatal(err)
		}
		origin := u.Scheme + "://" + u.Host
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return websocket.Dial(ctx, "ws://"+u.Host+testViteTarget, &websocket.DialOptions{
			Subprotocols: protocols,
			HTTPHeader: http.Header{
				"Origin":         {origin},
				"Cookie":         {"lasagna_live=" + key + "; unrelated=private"},
				"Authorization":  {"Bearer browser-secret"},
				"Referer":        {origin + "/private"},
				"X-Test-Private": {"browser-secret"},
			},
		})
	}
	for _, protocols := range [][]string{nil, {"VITE-HMR"}, {"vite-hmr", "other"}} {
		if ws, res, err := dial(opened, key, protocols); err == nil || res == nil || res.StatusCode != http.StatusBadRequest {
			if ws != nil {
				_ = ws.CloseNow()
			}
			t.Fatalf("subprotocols %q were not refused: %v", protocols, err)
		}
	}
	connect := func(opened, key string) *websocket.Conn {
		t.Helper()
		ws, _, err := dial(opened, key, []string{"vite-hmr"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.CloseNow() })
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for _, want := range []string{`{"type":"connected"}`, `{"type":"full-reload"}`, `{"type":"full-reload"}`} {
			kind, body, err := ws.Read(ctx)
			if err != nil || kind != websocket.MessageText || string(body) != want {
				t.Fatalf("Vite notice = (%s, %q, %v), want %q", kind, body, err, want)
			}
		}
		return ws
	}
	closed := func(feed int) {
		t.Helper()
		name := fmt.Sprintf("%s.%d", ready, feed)
		eventually(t, "the work's Vite socket to close", func() bool {
			_, err := os.Stat(name + ".closed")
			return err == nil
		})
		if _, err := os.Stat(name + ".payload"); !os.IsNotExist(err) {
			t.Fatal("a browser frame reached the work's Vite socket")
		}
	}
	browserClosed := func(ws *websocket.Conn) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		if _, body, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
			t.Fatalf("browser feed remained open: message %q, read error %v", body, err)
		}
	}
	ws := connect(opened, key)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"type":"custom","event":"inject"}`)); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	if err := ws.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	closed(1)

	ws = connect(opened, key)
	ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
	for range 32 {
		if ws.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)) != nil {
			break
		}
	}
	cancel()
	closed(2)

	ws = connect(opened, key)
	if status, _, _ := liveRequest(t, strings.TrimRight(opened, "/")+"/", http.MethodDelete, key, "", ""); status != http.StatusNoContent {
		t.Fatalf("closing live preview returned %d", status)
	}
	browserClosed(ws)
	closed(3)

	opened, key = open()
	ws = connect(opened, key)
	node.StopRemote()
	browserClosed(ws)
	closed(4)

	node.RestoreRemote()
	eventually(t, "the node to reconnect", func() bool { return node.RemoteStatus().Connected })
	opened, key = open()
	ws = connect(opened, key)
	if _, err := node.Store.SetStatus("w1", api.StatusCompleted, ""); err != nil {
		t.Fatal(err)
	}
	browserClosed(ws)
	closed(5)
}
