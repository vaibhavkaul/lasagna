package daemon_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// windowSize is the window-size option set on a session's window itself:
// "manual" while sized by hand, "" while it follows its clients.
func windowSize(t *testing.T, srv *daemon.Server, session string) string {
	t.Helper()
	out, err := srv.Tmux.Run("show-options", "-w", "-v", "-t", "="+session+":", "window-size")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func waitSize(t *testing.T, srv *daemon.Server, session, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for windowSize(t, srv, session) != want {
		if time.Now().After(deadline) {
			t.Fatalf("window-size = %q, want %q", windowSize(t, srv, session), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Two browsers fit a work's window; it follows its clients again only when
// the last of them goes.
func TestWebFitGivesTheWindowBack(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "fit", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	view := func(cols, rows int) *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.Base, "http")+"/works/"+w.ID+"/screen",
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Token}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := wsjson.Write(ctx, conn, map[string]any{"t": "fit", "cols": cols, "rows": rows}); err != nil {
			t.Fatal(err)
		}
		// Read until this viewer's frame says it fitted.
		for {
			var f daemon.Screen
			if err := wsjson.Read(ctx, conn, &f); err != nil {
				t.Fatal(err)
			}
			if f.Fitted {
				return conn
			}
		}
	}
	a := view(100, 30)
	b := view(90, 25)
	waitSize(t, srv, w.Session, "manual")

	a.CloseNow()
	time.Sleep(300 * time.Millisecond)
	if got := windowSize(t, srv, w.Session); got != "manual" {
		t.Fatalf("one of two viewers left: window-size = %q", got)
	}
	b.CloseNow()
	waitSize(t, srv, w.Session, "")
}

// A daemon that starts gives back windows a stopped one left sized by
// hand.
func TestResetWindowSizes(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "fit", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Tmux.Run("resize-window", "-t", "="+w.Session+":", "-x", "220", "-y", "60"); err != nil {
		t.Fatal(err)
	}
	waitSize(t, srv, w.Session, "manual")
	srv.ResetWindowSizes()
	waitSize(t, srv, w.Session, "")
}
