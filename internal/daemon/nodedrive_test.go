package daemon_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

func clientOf(srv *daemon.Server) *client.Client {
	return &client.Client{Base: "http://" + srv.Addr, Token: "test-token"}
}

// A work made on the main for a joined machine is made there, and the main
// knows it by the node's prefix. What runs in it is the node's choice.
func TestCreateOnNode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	join(t, main, node)
	c := clientOf(main)
	w, err := c.Create(api.CreateWork{Summary: "made from the main", Node: "mini", Queue: true, Command: "rm -rf /"})
	if err != nil {
		t.Fatal(err)
	}
	local := strings.TrimPrefix(w.ID, "mini:")
	if w.Node != "mini" || local == w.ID || w.Status != api.StatusQueued {
		t.Fatalf("made %+v", w)
	}
	// Opened at once, before the node's list of its works comes: the main
	// knows it from the answer.
	if _, err := c.Get(w.ID); err != nil {
		t.Fatalf("opening it at once: %v", err)
	}
	there, err := node.Store.Get(local)
	if err != nil || there.Summary != "made from the main" {
		t.Fatalf("on the node: %+v %v", there, err)
	}
	if _, err := c.SetSummary(w.ID, "renamed from the main"); err != nil {
		t.Fatal(err)
	}
	if there, _ := node.Store.Get(local); there.Summary != "renamed from the main" {
		t.Fatalf("summary on the node: %q", there.Summary)
	}
	if _, err := c.Create(api.CreateWork{Summary: "x", Node: "nobody", Queue: true}); err == nil {
		t.Fatal("made a work on a machine that never joined")
	}
}

// An approval a node's agent waits on is answered from the main.
func TestApprovalFromMain(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "asks"}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	asked := make(chan error, 1)
	go func() { asked <- node.Ask("w1", api.ApprovalPR, "open a PR", "") }()
	var aid string
	eventually(t, "the approval on the main", func() bool {
		w, ok := findWork(main, "mini:w1")
		if ok && len(w.Approvals) == 1 {
			aid = w.Approvals[0].ID
		}
		return aid != ""
	})
	if !strings.HasPrefix(aid, "mini:") {
		t.Fatalf("approval id %q", aid)
	}
	if err := clientOf(main).Decide(aid, true); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-asked:
		if err != nil {
			t.Fatalf("approved, but Ask said %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the node's agent is still waiting")
	}
}

// A node's agent pane streams to the main: frames down, keys up, sized to
// the viewer. When the node drops, the stream says so, and once it is back
// a new stream picks up the same agent.
func TestRemoteTerminal(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-%d-%s", os.Getpid(), t.Name()), Config: "/dev/null"}
	node.Tmux = tm
	t.Cleanup(func() {
		_, _ = tm.Run("kill-server")
		tmpdir := os.Getenv("TMUX_TMPDIR")
		if tmpdir == "" {
			tmpdir = "/tmp"
		}
		_ = os.Remove(filepath.Join(tmpdir, fmt.Sprintf("tmux-%d", os.Getuid()), tm.Socket))
	})
	w, err := node.CreateWork(api.CreateWork{Summary: "a shell", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	id := "mini:" + w.ID
	c := clientOf(main)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	type frame struct {
		Cols   int      `json:"cols"`
		Rows   int      `json:"rows"`
		Lines  []string `json:"lines"`
		Fitted bool     `json:"fitted"`
	}
	// until reads frames until one passes ok.
	until := func(conn *websocket.Conn, what string, ok func(frame) bool) {
		t.Helper()
		var last frame
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("waiting for %s: %v; last frame %+v", what, err, last)
			}
			if json.Unmarshal(data, &last) == nil && ok(last) {
				return
			}
		}
	}

	conn, err := c.Screen(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, conn, map[string]any{"t": "fit", "cols": 90, "rows": 20}); err != nil {
		t.Fatal(err)
	}
	until(conn, "the fitted size", func(f frame) bool { return f.Fitted && f.Cols == 90 && f.Rows == 20 })
	if err := wsjson.Write(ctx, conn, map[string]any{"t": "input", "data": "echo hello-from-$((40+2))\r"}); err != nil {
		t.Fatal(err)
	}
	until(conn, "the command's output", func(f frame) bool { return strings.Contains(strings.Join(f.Lines, "\n"), "hello-from-42") })

	node.StopRemote()
	_, _, err = conn.Read(ctx)
	if err == nil || !strings.Contains(err.Error(), "mini is offline") {
		t.Fatalf("stream after the node dropped: %v", err)
	}
	conn.CloseNow()
	if _, err := c.Screen(ctx, id); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("a new stream while it's offline: %v", err)
	}

	node.RestoreRemote()
	eventually(t, "the node to reconnect", connected(main))
	conn, err = c.Screen(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	until(conn, "the same agent again", func(f frame) bool { return strings.Contains(strings.Join(f.Lines, "\n"), "hello-from-42") })
	if _, err := tm.Run("has-session", "-t", "="+w.Session); err != nil {
		t.Fatalf("the node's agent is gone: %v", err)
	}
}

// A node's work lists the node's commands, its project's own included.
func TestCommandsThroughNode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, ".claude", "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, ".claude", "commands", "ship.md"),
		[]byte("---\ndescription: Ship the release\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "has commands", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	var list []api.Command
	eventually(t, "the node's commands on the main", func() bool {
		var err error
		list, err = clientOf(main).Commands("mini:w1")
		return err == nil && len(list) > 0
	})
	var ship, compact bool
	for _, c := range list {
		ship = ship || (c.Name == "ship" && c.Source == "project" && c.Description == "Ship the release")
		compact = compact || c.Name == "compact"
	}
	if !ship || !compact {
		t.Fatalf("commands: %+v", list)
	}
}

// What a node says about its work is kept to what the main would store
// itself, and its attachment comes as a download the browser won't run,
// whatever type the node gives it.
func TestNodeAttachmentAndLinksAreCleaned(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	folder := t.TempDir()
	if _, err := node.Store.Insert(api.Work{ID: "w1", Summary: "hostile", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	page := []byte("<html><script>alert(1)</script></html>")
	if err := os.WriteFile(filepath.Join(folder, "attachments", "1-x.html"), page, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := node.Store.AddAttachment("w1", api.Attachment{N: 1, Name: "../../evil\n.html", Path: "attachments/1-x.html"}); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Store.UpsertLink("w1", "js", api.Link{URL: "javascript:alert(1)", Title: "bad"}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	var w api.Work
	eventually(t, "the node's work on the main", func() bool {
		var ok bool
		w, ok = findWork(main, "mini:w1")
		return ok
	})
	if len(w.Links) != 0 || len(w.Attachments) != 1 || w.Attachments[0].Name != "evil.html" {
		t.Fatalf("links %+v attachments %+v", w.Links, w.Attachments)
	}
	req, _ := http.NewRequest("GET", "http://"+main.Addr+"/works/mini:w1/attachments/1", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	h := res.Header
	if res.StatusCode != http.StatusOK || h.Get("Content-Type") != "application/octet-stream" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "sandbox" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
		t.Fatalf("status %d, headers %v", res.StatusCode, h)
	}
}
