package daemon

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Control stays on the authenticated daemon API. The forwarded socket has no
// Lasagna protocol, credentials, HTTP parser or privileged control paths.
func (s *Server) apiProxyHandler(w http.ResponseWriter, r *http.Request) {
	s.openDevelopmentService(w, r, true)
}

const tunnelHeartbeatTimeout = 12 * time.Second

type portTunnel struct {
	work      string
	ctx       context.Context
	stop      context.CancelFunc
	mu        sync.Mutex
	heartbeat time.Time
}

func (t *portTunnel) alive(refresh bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || time.Since(t.heartbeat) > tunnelHeartbeatTimeout {
		return false
	}
	if refresh {
		t.heartbeat = time.Now()
	}
	return true
}

func (s *Server) controlTunnel(w http.ResponseWriter, r *http.Request, key, action string) {
	v, ok := s.tunnels.Load(key)
	if !ok || v.(*portTunnel).work != r.PathValue("id") {
		http.Error(w, "port forward expired", http.StatusGone)
		return
	}
	t := v.(*portTunnel)
	switch action {
	case "stop":
		t.stop()
	case "poll":
		if !t.alive(true) {
			t.stop()
		}
	default:
		http.Error(w, "unknown port forward action", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"active": t.ctx.Err() == nil})
}

func (s *Server) openTunnel(n *nodeConn, work string, req previewRPC, localPort int) (previewRequest, error) {
	n.mu.Lock()
	if n.previews >= 8 {
		n.mu.Unlock()
		return previewRequest{}, conflict("too many previews or port forwards on this machine")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(localPort))
	if err != nil {
		n.mu.Unlock()
		return previewRequest{}, conflict("cannot bind that local port; choose another one")
	}
	n.previews++
	if n.tunnelSlots == nil {
		n.tunnelSlots = make(chan struct{}, 24)
	}
	slots := n.tunnelSlots
	n.mu.Unlock()
	ctx, stop := context.WithCancel(context.Background())
	key := randomHex(24)
	t := &portTunnel{ctx: ctx, stop: stop, work: work, heartbeat: time.Now()}
	s.tunnels.Store(key, t)
	go func() {
		defer stop()
		defer ln.Close()
		defer s.tunnels.Delete(key)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-n.done:
				return
			case <-ticker.C:
				if !t.alive(false) {
					return
				}
			}
		}
	}()
	go func() {
		defer stop()
		defer func() { n.mu.Lock(); n.previews--; n.mu.Unlock() }()

		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					defer c.Close()
					if t.alive(false) {
						if err := s.forwardSocket(ctx, n, req, c); err != nil && err.Error() == errPreviewGone.Error() {
							// Never silently retarget a restarted server on the same port.
							stop()
						}
					}
				}()
			default:
				_ = c.Close()
			}
		}
	}()
	return previewRequest{URL: "http://" + ln.Addr().String() + "/", Key: key}, nil
}
