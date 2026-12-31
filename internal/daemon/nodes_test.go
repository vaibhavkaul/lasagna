package daemon_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// nodeDaemon is a set-up daemon without tmux, serving on addr ("" picks a
// port), with its node socket. It finds no network address, so an invite
// names the loopback address of its network listener.
func nodeDaemon(t *testing.T, dir, addr string, db *store.Store) *daemon.Server {
	t.Helper()
	if db == nil {
		var err error
		if db, err = store.Open(filepath.Join(dir, "test.db")); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
	}
	if _, err := setup.Load(dir); err != nil {
		if err := setup.Save(dir, setup.Config{Workdir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	var ln net.Listener
	var err error
	if addr != "" {
		ln, err = net.Listen("tcp", addr)
	} else {
		// Below the range the system hands out: the network listener takes
		// the next port up, and must get the same one after a restart.
		for i := 0; i < 50; i++ {
			if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(25000))); err == nil {
				break
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	srv := &daemon.Server{Token: "test-token", Store: db, StateDir: dir, Version: "v1.0.0",
		ClaudeConfig: filepath.Join(dir, "claude.json"),
		Addr:         ln.Addr().String(), ReconnectMin: 20 * time.Millisecond, ReconnectMax: 100 * time.Millisecond,
		NetworkIP: func() (string, error) { return "", errors.New("no network address here") }, WebBind: "127.0.0.1",
		// Never this machine's real Claude and gh: gh's check reads the
		// keychain.
		LoginCheck: func() []string { return nil }}
	// The node socket in a short folder: a unix socket's path has a
	// small limit, which a test's temp dir can pass.
	sockDir, err := os.MkdirTemp("", "ln")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	srv.NodeSocket = filepath.Join(sockDir, "n.sock")
	if err := srv.ListenNodes(); err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler()}
	go func() { _ = hs.Serve(ln) }()
	stops[srv] = func() { srv.StopRemote(); srv.CloseNodes(); srv.StopNodes(); srv.StopWeb(); _ = hs.Close() }
	t.Cleanup(stops[srv])
	return srv
}

var stops = map[*daemon.Server]func(){}

// stop is a daemon going away: its listener, its connection to its main
// and its nodes' connections.
func stop(srv *daemon.Server) { stops[srv]() }

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func connected(srv *daemon.Server) func() bool {
	return func() bool {
		nodes, err := srv.Nodes()
		return err == nil && len(nodes) == 1 && nodes[0].Connected
	}
}

func join(t *testing.T, main, node *daemon.Server) api.Node {
	t.Helper()
	inv, err := main.Invite("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Command, "lasagna join "+inv.Main+" ") || !strings.HasPrefix(inv.Main, "127.0.0.1:") {
		t.Fatalf("invite command %q", inv.Command)
	}
	if _, err := node.JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: inv.Code, Name: "mini"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node to connect", connected(main))
	nodes, _ := main.Nodes()
	return nodes[0]
}

// A machine joins with an invite and the main reaches it over the
// connection the node opened.
func TestNodeJoinAndCall(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	n := join(t, main, node)
	if n.Name != "mini" || n.Version != "v1.0.0" || n.Warning != "" {
		t.Fatalf("node %+v", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if body, err := main.Call(ctx, n.ID, "ping", nil); err != nil || string(body) != `{"pong":true}` {
		t.Fatalf("ping: %s %v", body, err)
	}
	body, err := main.Call(ctx, n.ID, "info", nil)
	var info api.NodeInfo
	if err != nil || json.Unmarshal(body, &info) != nil || info.Name != "mini" || info.Version != "v1.0.0" {
		t.Fatalf("info: %s %v", body, err)
	}
	cfg, _ := setup.Load(nodeDir)
	if cfg.Remote.NodeID != n.ID || cfg.Remote.Token == "" || cfg.Remote.CA == "" {
		t.Fatalf("node config %+v", cfg.Remote)
	}
	if st := node.RemoteStatus(); !st.Connected {
		t.Fatalf("node status %+v", st)
	}
}

// An invite code works once, and not after it expires.
func TestNodeInviteOnce(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	main.InviteTTL = 100 * time.Millisecond
	node := nodeDaemon(t, t.TempDir(), "", nil)
	inv, _ := main.Invite("")
	if _, err := node.JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: inv.Code}); err != nil {
		t.Fatal(err)
	}
	if _, err := node.JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: inv.Code}); err == nil || !strings.Contains(err.Error(), "used or expired") {
		t.Fatalf("a used code: %v", err)
	}
	inv, _ = main.Invite("")
	time.Sleep(200 * time.Millisecond)
	if _, err := node.JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: inv.Code}); err == nil {
		t.Fatal("an expired code joined")
	}
}

// A removed node is disconnected, stops retrying, and its certificate and
// token are refused.
func TestNodeRemoved(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	n := join(t, main, node)
	if err := main.RemoveNode("mini"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node to see it was removed", func() bool {
		st := node.RemoteStatus()
		return !st.Connected && strings.Contains(st.Error, "refused")
	})
	if _, err := main.Call(context.Background(), n.ID, "ping", nil); !errors.Is(err, daemon.ErrNodeOffline) {
		t.Fatalf("call to a removed node: %v", err)
	}
	// Trying again from its config: refused, not just told to go.
	node.StopRemote()
	node.RestoreRemote()
	time.Sleep(100 * time.Millisecond)
	eventually(t, "the main to refuse the removed node", func() bool {
		return strings.Contains(node.RemoteStatus().Error, "refused")
	})
	if nodes, _ := main.Nodes(); len(nodes) != 0 {
		t.Fatalf("nodes after the removal: %+v", nodes)
	}
}

// The node comes back on its own when the main restarts, and connects
// again from its config when it restarts itself.
func TestNodeReconnects(t *testing.T) {
	mainDir := t.TempDir()
	db, err := store.Open(filepath.Join(mainDir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	main := nodeDaemon(t, mainDir, "", db)
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	join(t, main, node)

	addr := main.Addr
	stop(main)
	main2 := nodeDaemon(t, mainDir, addr, db)
	// Its network listener comes back for the node, on the same port.
	main2.RestoreWeb(t.Context())
	eventually(t, "the node to reconnect to the restarted main", connected(main2))

	stop(node)
	eventually(t, "the main to see the node go", func() bool { return !connected(main2)() })
	node2 := nodeDaemon(t, nodeDir, "", nil)
	node2.RestoreRemote()
	eventually(t, "the restarted node to connect from its config", connected(main2))
}

// A node tells the main when a login runs out there, and when it's fixed;
// the main flags it.
func TestNodeLoginWarning(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	var mu sync.Mutex
	problems := []string{api.ClaudeLoggedOut}
	node.LoginEvery = 20 * time.Millisecond
	node.LoginCheck = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return problems
	}
	join(t, main, node)
	flagged := func(want bool) func() bool {
		return func() bool {
			nodes, _ := main.Nodes()
			return len(nodes) == 1 && (len(nodes[0].Logins) > 0) == want && strings.HasSuffix(api.NodeCount(nodes), " !") == want
		}
	}
	eventually(t, "the main to flag the login", flagged(true))
	mu.Lock()
	problems = nil
	mu.Unlock()
	eventually(t, "the flag to clear", flagged(false))
}

// The login check reads Claude's JSON and gh's exit status, and leaves out
// a tool that isn't installed.
func TestLoginProblems(t *testing.T) {
	run := func(claude string, ghErr error) daemon.LoginRunner {
		return func(name string, _ ...string) (string, error) {
			if name == "claude" {
				return claude, nil
			}
			return "", ghErr
		}
	}
	if got := daemon.LoginProblems(run(`{"loggedIn":true}`, nil)); len(got) != 0 {
		t.Fatalf("all logged in: %v", got)
	}
	got := daemon.LoginProblems(run(`{"loggedIn":false}`, errors.New("exit status 1")))
	if strings.Join(got, ",") != "claude logged out,gh logged out" {
		t.Fatalf("both logged out: %v", got)
	}
}

// A machine can't take the name of one that has joined, unless its invite
// was made for that name; an invite made for a name takes only that name.
func TestNodeNameTakeover(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	join(t, main, nodeDaemon(t, t.TempDir(), "", nil))
	before, _ := main.Nodes()
	other := nodeDaemon(t, t.TempDir(), "", nil)
	ctx := context.Background()
	inv, _ := main.Invite("")
	if _, err := other.JoinMain(ctx, api.JoinMain{Main: inv.Main, Code: inv.Code, Name: "mini"}); err == nil || !strings.Contains(err.Error(), "already joined") {
		t.Fatalf("a second machine took the name mini: %v", err)
	}
	if after, _ := main.Nodes(); len(after) != 1 || after[0].ID != before[0].ID {
		t.Fatalf("nodes after the refused join: %+v", after)
	}
	inv, _ = main.Invite("mini")
	if _, err := other.JoinMain(ctx, api.JoinMain{Main: inv.Main, Code: inv.Code, Name: "studio"}); err == nil || !strings.Contains(err.Error(), "for a machine called mini") {
		t.Fatalf("an invite for mini joined as studio: %v", err)
	}
	if _, err := other.JoinMain(ctx, api.JoinMain{Main: inv.Main, Code: inv.Code, Name: "mini"}); err != nil {
		t.Fatalf("the invite made for mini: %v", err)
	}
}

// The network listener stays up for machines that joined over the network,
// not for cloud machines, which join through their tunnel or relay.
func TestNetworkListenerOnlyForNetworkNodes(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	t.Cleanup(main.StopWeb)
	box := nodeDaemon(t, t.TempDir(), "", nil)
	if _, err := box.JoinMain(context.Background(), api.JoinMain{Main: "127.0.0.1:1", Socket: main.NodeSocket, Code: main.MachineInvite("box"), Name: "box"}); err != nil {
		t.Fatal(err)
	}
	main.RestoreWeb(t.Context())
	if main.ListensOnNetwork() {
		t.Fatal("listening on the network for a cloud machine")
	}
	inv, _ := main.Invite("")
	if _, err := nodeDaemon(t, t.TempDir(), "", nil).JoinMain(context.Background(), api.JoinMain{Main: inv.Main, Code: inv.Code, Name: "mini"}); err != nil {
		t.Fatal(err)
	}
	main.RestoreWeb(t.Context())
	if !main.ListensOnNetwork() {
		t.Fatal("not listening on the network for a machine that joined over it")
	}
}
