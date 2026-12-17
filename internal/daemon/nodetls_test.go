package daemon_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/nodetls"
	"github.com/vaibhavkaul/lasagna/internal/relay"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// A cloud machine's whole way back: the box's relay listens on a unix
// socket in its own folder and carries each connection over one stream
// (the ssh session) to the main's node socket. The box joins and connects
// over TLS through it, and the main reaches it; the main's own HTTP
// surface isn't there to reach.
func TestMachineJoinsOverTLSThroughUnixSocket(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	box := nodeDaemon(t, t.TempDir(), "", nil)

	boxHome, err := os.MkdirTemp("", "bx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(boxHome) })
	sock := filepath.Join(boxHome, ".lasagna", "main.sock")
	ln, err := relay.Listen("unix:"+sock, "")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Dir(sock)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the relay's folder: %v %v", fi.Mode(), err)
	}
	boxEnd, macEnd := sessionPipe()
	go func() { _ = relay.ServeBox(ln, boxEnd) }()
	go func() {
		_ = relay.ServeMain(macEnd, func() (net.Conn, error) { return net.Dial("unix", main.NodeSocket) }, nil)
	}()
	t.Cleanup(func() { _ = macEnd.Close() })

	// The port is nobody's: the socket is the way.
	if _, err := box.JoinMain(context.Background(), api.JoinMain{Main: "127.0.0.1:1", Socket: sock,
		Code: main.MachineInvite("box"), Name: "box"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the box to connect", connected(main))
	nodes, _ := main.Nodes()
	if nodes[0].Legacy || nodes[0].Name != "box" {
		t.Fatalf("node %+v", nodes[0])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if body, err := main.Call(ctx, nodes[0].ID, "ping", nil); err != nil || string(body) != `{"pong":true}` {
		t.Fatalf("ping: %s %v", body, err)
	}

	// Through the same socket, with the box's own certificate: only the
	// node routes answer.
	cfg, _ := setup.Load(box.StateDir)
	cert, err := tls.LoadX509KeyPair(filepath.Join(box.StateDir, "node.pem"), filepath.Join(box.StateDir, "node.pem"))
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return net.Dial("unix", sock) },
		TLSClientConfig: nodetls.ClientConfig(cfg.Remote.CA, &cert),
	}}
	req, _ := http.NewRequest("GET", "https://main/works", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /works through the node socket: %d", resp.StatusCode)
	}
}

// Something else answering where the box looks for its main (another
// user on a shared host who took the loopback port first) gets neither
// the invite nor, later, the node's token: the box checks the main's
// certificate against the pin it got with the invite before it sends
// anything.
func TestSquatterGetsNoInviteOrToken(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	box := nodeDaemon(t, t.TempDir(), "", nil)

	// The squatter can make a CA and a certificate named like the main's,
	// just not the main's CA.
	fake, err := nodetls.LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeCert, err := fake.ServerCert()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	squatter := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(b))
		mu.Unlock()
		http.Error(w, "nope", http.StatusForbidden)
	}))
	squatter.TLS = &tls.Config{Certificates: []tls.Certificate{fakeCert}}
	squatter.StartTLS()
	defer squatter.Close()
	addr := squatter.Listener.Addr().String()

	_, err = box.JoinMain(context.Background(), api.JoinMain{Main: addr, Code: main.MachineInvite("box"), Name: "box"})
	if err == nil || !strings.Contains(err.Error(), "isn't the main in this invite") {
		t.Fatalf("joining the squatter: %v", err)
	}

	// The box joins the real main through its socket; then the socket
	// goes and the box falls back to the port, which the squatter holds.
	if _, err := box.JoinMain(context.Background(), api.JoinMain{Main: addr, Socket: main.NodeSocket,
		Code: main.MachineInvite("box"), Name: "box"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the box to connect", connected(main))
	main.StopNodes()
	main.CloseNodes()
	eventually(t, "the box to try the squatter", func() bool {
		return strings.Contains(box.RemoteStatus().Error, "isn't the main in this invite")
	})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 0 {
		t.Fatalf("the squatter got requests: %q", seen)
	}
}

// A node that joined before node connections were encrypted keeps
// connecting over plain HTTP with its token, flagged on the main, until
// it joins again; a join without TLS is refused with what to do, and
// joins across versions say what's wrong rather than hang.
func TestLegacyNodeAndMixedVersions(t *testing.T) {
	mainDir := t.TempDir()
	db, err := store.Open(filepath.Join(mainDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	main := nodeDaemon(t, mainDir, "", db)
	inv, err := main.Invite("")
	if err != nil {
		t.Fatal(err)
	}

	// An older node's join: plain HTTP, no certificate request.
	resp, err := http.Post("http://"+inv.Main+"/nodes/join", "application/json",
		strings.NewReader(`{"code":"`+strings.SplitN(inv.Code, ".", 2)[0]+`","name":"old","version":"v0.9.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired || !strings.Contains(string(msg), "update Lasagna on this machine") {
		t.Fatalf("an old node's join: %d %s", resp.StatusCode, msg)
	}

	// A node from before, as it is in both stores.
	if err := db.AddNode(api.Node{ID: "n-0ld", Name: "old", Created: time.Now().Unix()}, daemon.HashToken("old-token"), true, ""); err != nil {
		t.Fatal(err)
	}
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	cfg, _ := setup.Load(nodeDir)
	cfg.Remote = setup.Remote{Main: inv.Main, NodeID: "n-0ld", Name: "old", Token: "old-token"}
	if err := setup.Save(nodeDir, cfg); err != nil {
		t.Fatal(err)
	}
	node.RestoreRemote()
	eventually(t, "the old node to connect", connected(main))
	nodes, _ := main.Nodes()
	if !nodes[0].Legacy || !strings.Contains(nodes[0].Warning, "join it again") {
		t.Fatalf("node %+v", nodes[0])
	}

	// A new node, an old main's invite (no pin), or a main that doesn't
	// speak TLS: refused, saying so.
	other := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := other.JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: "0123456789ab"}); err == nil || !strings.Contains(err.Error(), "no certificate pin") {
		t.Fatalf("an invite without a pin: %v", err)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer plain.Close()
	code, _ := main.Invite("")
	if _, err := other.JoinMain(context.Background(), api.JoinMain{Main: plain.Listener.Addr().String(), Code: code.Code}); err == nil || !strings.Contains(err.Error(), "doesn't answer over TLS") {
		t.Fatalf("a main without TLS: %v", err)
	}
}

// A node renews its certificate over its connection before it runs out,
// and connects with the new one.
func TestNodeRenewsItsCertificate(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	join(t, main, node)
	pemPath := filepath.Join(nodeDir, "node.pem")
	first, _ := os.ReadFile(pemPath)
	// Its next connection finds the certificate near its end.
	defer daemon.UseNodeCertRenewal(365*24*time.Hour, time.Hour)()
	main.CloseNodes()
	eventually(t, "the node to renew its certificate", func() bool {
		now, _ := os.ReadFile(pemPath)
		return len(now) > 0 && !bytes.Equal(now, first)
	})
	main.CloseNodes()
	eventually(t, "the node to connect with the new certificate", connected(main))
}

// sessionPipe is the two ends of an ssh session's stdin and stdout.
func sessionPipe() (box, mac io.ReadWriteCloser) {
	br, mw := io.Pipe()
	mr, bw := io.Pipe()
	return relay.Stream{Reader: br, Writer: bw, Closers: []io.Closer{br, bw}},
		relay.Stream{Reader: mr, Writer: mw, Closers: []io.Closer{mr, mw}}
}
