package daemon

import (
	"net"
	"net/url"
	"testing"
	"time"
)

func TestTunnelLostAppHeartbeat(t *testing.T) {
	s := &Server{}
	node := &nodeConn{done: make(chan struct{})}
	defer close(node.done)
	lease, err := s.openTunnel(node, "remote:w", previewRPC{}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := s.tunnels.Load(lease.Key)
	if !ok {
		t.Fatal("missing forward")
	}
	tunnel := v.(*portTunnel)
	defer tunnel.stop()
	tunnel.mu.Lock()
	tunnel.heartbeat = time.Now().Add(-2 * tunnelHeartbeatTimeout)
	tunnel.mu.Unlock()
	if tunnel.alive(true) {
		t.Fatal("late heartbeat revived expired forward")
	}
	select {
	case <-tunnel.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("client disappeared but port stayed open")
	}
	u, err := url.Parse(lease.URL)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := net.DialTimeout("tcp4", u.Host, 100*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("listener survived expiry")
	}
}

func TestTunnelPreferredPortBusyAndReused(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	node := &nodeConn{done: make(chan struct{})}
	defer close(node.done)
	s := &Server{}
	open := func(preferred int) (string, *portTunnel) {
		t.Helper()
		lease, err := s.openTunnel(node, "remote:w", previewRPC{}, 0, preferred)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := s.tunnels.Load(lease.Key)
		if !ok {
			t.Fatal("missing forward")
		}
		tunnel := v.(*portTunnel)
		t.Cleanup(tunnel.stop)
		return lease.URL, tunnel
	}
	first, tunnel := open(busy.Addr().(*net.TCPAddr).Port)
	u, err := url.Parse(first)
	if err != nil || u.Host == busy.Addr().String() || u.Hostname() != "127.0.0.1" {
		t.Fatalf("expected a free loopback port, got %q", first)
	}
	addr, err := net.ResolveTCPAddr("tcp4", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	tunnel.stop()
	if second, _ := open(addr.Port); second != first {
		t.Fatalf("did not reuse available port: %s became %s", first, second)
	}
}
