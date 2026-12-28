package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func TestRemoteAbandonsSilentForward(t *testing.T) {
	// Accept the node's hello, then leave the connection open without
	// reading. This models an SSH forward stranded on the old network.
	release := make(chan struct{})
	hello := make(chan struct{})
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		var m api.NodeMsg
		if err := wsjson.Read(r.Context(), c, &m); err != nil || m.Method != "hello" {
			t.Errorf("hello: %v %s", err, m.Method)
			return
		}
		close(hello)
		<-release
	}))
	defer main.Close()
	defer close(release)
	s := &Server{StateDir: t.TempDir(), LoginCheck: func() []string { return nil }}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	cfg := setup.Remote{Main: strings.TrimPrefix(main.URL, "http://"), Name: "test"}
	err := s.remoteOnce(ctx, cfg, 50*time.Millisecond, 150*time.Millisecond)
	if err == nil || ctx.Err() != nil {
		t.Fatalf("silent forward was not dropped by heartbeat: %v, parent %v", err, ctx.Err())
	}
	select {
	case <-hello:
	default:
		t.Fatal("node never connected")
	}
}
