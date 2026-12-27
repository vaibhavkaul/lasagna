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
	lease, err := s.openTunnel(node, "remote:w", previewRPC{}, 0)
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
