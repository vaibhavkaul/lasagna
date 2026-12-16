package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/relay"
)

// The way back from a Lasagna machine to this daemon. The box can't reach
// this Mac, but this Mac reaches the box over ssh, so the Mac opens it and
// keeps it open: an `ssh -R` forward where the box's sshd allows one (plain
// hosts, AWS), or `lasagna relay` over the ssh session's stdin and stdout
// (Daytona's gateway refuses every -R). Either way the box's daemon reaches
// this one at 127.0.0.1:7434 and this daemon is never exposed.

// transport is one machine's supervisor.
type transport struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	up      bool
	err     string
	upCh    chan struct{} // closed when it comes up; replaced when it drops
	kick    chan struct{}
	started time.Time
}

type transports struct {
	mu sync.Mutex
	by map[string]*transport
}

var transportStates sync.Map // *Server -> *transports

func (s *Server) transports() *transports {
	v, _ := transportStates.LoadOrStore(s, &transports{by: map[string]*transport{}})
	return v.(*transports)
}

func (s *Server) transportFor(id string) *transport {
	ts := s.transports()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	t := ts.by[id]
	if t == nil {
		t = &transport{upCh: make(chan struct{}), kick: make(chan struct{}, 1)}
		ts.by[id] = t
	}
	return t
}

func (s *Server) transportUp(id string) bool {
	t := s.transportFor(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.up
}

func (s *Server) transportError(id string) string {
	t := s.transportFor(id)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

func (t *transport) setUp(up bool, err string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if up && !t.up {
		close(t.upCh)
	}
	if !up && t.up {
		t.upCh = make(chan struct{})
	}
	t.up = up
	if err != "" || up {
		t.err = err
	}
}

// Hooks for tests.
var (
	// transportBackoffMax bounds the wait between tries.
	transportBackoffMax = 30 * time.Second
	// relayRenewBefore is how long before the ssh login ends a fresh relay
	// session is opened beside the old one.
	relayRenewBefore = 9 * time.Minute
	// relayOldGrace is how long a renewed-away relay session may finish
	// what it carries.
	relayOldGrace = 2 * time.Minute
)

// startTransport starts a machine's supervisor, once, and waits up to wait
// for it to be up.
func (s *Server) startTransport(p cloud.Provider, id string, wait time.Duration) error {
	t := s.transportFor(id)
	t.mu.Lock()
	if t.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		t.cancel, t.started = cancel, time.Now()
		go s.superviseTransport(ctx, p, id, t)
	} else {
		select {
		case t.kick <- struct{}{}:
		default:
		}
	}
	ch := t.upCh
	up := t.up
	t.mu.Unlock()
	if up || wait <= 0 {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-time.After(wait):
		msg := s.transportError(id)
		if msg == "" {
			msg = "no answer"
		}
		return fmt.Errorf("the way back to this Mac didn't come up within %s: %s", wait, msg)
	}
}

// stopTransport ends a machine's supervisor and its ssh.
func (s *Server) stopTransport(id string) {
	t := s.transportFor(id)
	t.mu.Lock()
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.err = ""
	t.mu.Unlock()
	t.setUp(false, "")
}

// RestoreMachines brings back every machine's transport when the daemon
// starts; the lifecycle loop keeps them from then on.
func (s *Server) RestoreMachines() {
	for _, id := range s.boxIDs() {
		rec, ok := s.boxRecord(id)
		if !ok || !rec.isMachine() || rec.Machine.stage("connect").State != "done" {
			continue
		}
		if p := s.machineProvider(rec.Provider); p != nil {
			_ = s.startTransport(p, id, 0)
		}
		// Sign-in flows don't outlive the daemon: a waiting stage says
		// what's left, not the flow that was under way.
		if st := rec.Machine.stage(api.StageSignIn); st.State == api.StageWaiting {
			var missing []string
			if rec.Machine.SignIn.GitHub.State != api.SignInDone {
				missing = append(missing, "GitHub")
			}
			if rec.Machine.SignIn.Claude.State != api.SignInDone {
				missing = append(missing, "Claude")
			}
			if len(missing) > 0 {
				s.setStage(id, api.StageSignIn, func(st *api.MachineStage) { st.Step = "sign in to " + strings.Join(missing, " and ") })
			}
		}
	}
}

// superviseTransport keeps a machine's tunnel or relay up while the
// machine runs, reconnecting with backoff, until stopped.
func (s *Server) superviseTransport(ctx context.Context, p cloud.Provider, id string, t *transport) {
	backoff := time.Second
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-t.kick:
			return true
		case <-time.After(d):
			return true
		}
	}
	for ctx.Err() == nil {
		gctx, cancel := context.WithTimeout(ctx, listTimeout)
		m, err := p.Get(gctx, id)
		cancel()
		if errors.Is(err, cloud.ErrNotFound) {
			t.setUp(false, "the box is gone")
			return
		}
		if err == nil && m.State != cloud.Running {
			// Asleep: it's dialed again once it's woken.
			t.setUp(false, "it's "+m.State)
			if !wait(30 * time.Second) {
				return
			}
			continue
		}
		if err := s.refreshSSH(ctx, p, id); err != nil {
			if ctx.Err() != nil {
				return
			}
			t.setUp(false, err.Error())
			if !wait(backoff) {
				return
			}
			backoff = min(backoff*2, transportBackoffMax)
			continue
		}
		login := s.boxLogin(id)
		began := time.Now()
		if login.ReverseForward {
			err = s.forwardOnce(ctx, id, t)
			if err != nil && strings.Contains(err.Error(), "remote port forwarding failed") && ctx.Err() == nil {
				// A session that died without the box noticing (this Mac
				// slept, its network changed) still holds the port there.
				fctx, cancel := context.WithTimeout(ctx, time.Minute)
				_, _ = s.boxSSH(fctx, p, id, freeMainPort, nil)
				cancel()
			}
		} else {
			err = s.relayOnce(ctx, p, id, t)
		}
		if ctx.Err() != nil {
			// Stopped on purpose (asleep, destroyed): not an error.
			t.setUp(false, "")
			return
		}
		msg := "the connection ended"
		if err != nil {
			msg = err.Error()
		}
		t.setUp(false, msg)
		debugf("machine %s: transport down: %s", id, msg)
		if time.Since(began) > time.Minute {
			backoff = time.Second
		}
		if !wait(backoff) {
			return
		}
		backoff = min(backoff*2, transportBackoffMax)
	}
}

// tailBuffer keeps the end of what a process wrote to stderr.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	if b.buf.Len() > 8192 {
		rest := b.buf.Bytes()[b.buf.Len()-4096:]
		b.buf.Reset()
		b.buf.Write(rest)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return tail(strings.TrimSpace(b.buf.String()), 4)
}

// ForwardArgs is ssh's arguments for a machine's reverse forward: the box's
// 127.0.0.1:7434 reaches this daemon at main, and a forward that can't be
// set up ends the session (to be tried again) rather than leaving it dead.
func ForwardArgs(config, alias, main string) []string {
	return []string{"-F", config, "-N", "-T", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-R", "127.0.0.1:" + strconv.Itoa(cloud.MainPort) + ":" + main, alias}
}

// RelayArgs is ssh's arguments for a machine's relay session.
func RelayArgs(config, alias string) []string {
	return []string{"-F", config, "-T", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3", alias, cloud.RelayCommand}
}

// forwardOnce runs one ssh -R session until it ends.
func (s *Server) forwardOnce(ctx context.Context, id string, t *transport) error {
	var stderr tailBuffer
	alias := boxsync.Alias(id)
	pidFile := filepath.Join(boxsync.SSHDir(s.StateDir), "forward-"+alias+".pid")
	// An ssh -R left by a daemon that stopped still holds the box's port.
	killStale(pidFile, alias)
	cmd := exec.CommandContext(ctx, sshProgram, ForwardArgs(boxsync.ConfigPath(s.StateDir), alias, s.mainAddr())...)
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	defer os.Remove(pidFile)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return fmt.Errorf("ssh -R ended: %v %s", err, stderr.String())
	case <-time.After(3 * time.Second):
		// Still up with ExitOnForwardFailure: the forward is in place.
		t.setUp(true, "")
	}
	err := <-done
	return fmt.Errorf("ssh -R ended: %v %s", err, stderr.String())
}

// relaySession is one ssh session running `lasagna relay` on the box.
type relaySession struct {
	cmd   *exec.Cmd
	done  chan error
	ready chan struct{}
}

func (s *Server) startRelay(ctx context.Context, id string) (*relaySession, error) {
	var stderr tailBuffer
	cmd := exec.CommandContext(ctx, sshProgram, RelayArgs(boxsync.ConfigPath(s.StateDir), boxsync.Alias(id))...)
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	rs := &relaySession{cmd: cmd, done: make(chan error, 1), ready: make(chan struct{})}
	main := s.mainAddr()
	go func() {
		err := relay.ServeMain(relay.Stream{Reader: out, Writer: in, Closers: []io.Closer{in}},
			func() (net.Conn, error) { return net.DialTimeout("tcp", main, 10*time.Second) }, rs.ready)
		_ = cmd.Process.Kill()
		werr := cmd.Wait()
		if err == nil {
			err = werr
		}
		rs.done <- fmt.Errorf("the relay ended: %v %s", err, stderr.String())
	}()
	return rs, nil
}

// relayOnce runs relay sessions until the current one ends. Before the
// box's ssh login (a Daytona token, good for an hour) runs out, a new
// session opens beside the old one: the box's new relay takes over the
// listening port, and the old session serves what it has until it ends.
func (s *Server) relayOnce(ctx context.Context, p cloud.Provider, id string, t *transport) error {
	cur, err := s.startRelay(ctx, id)
	if err != nil {
		return err
	}
	select {
	case <-cur.ready:
		t.setUp(true, "")
	case err := <-cur.done:
		return err
	case <-time.After(45 * time.Second):
		_ = cur.cmd.Process.Kill()
		return errors.New("the relay didn't answer within 45s")
	}
	for {
		renew := time.Until(s.boxLogin(id).Expires.Add(-relayRenewBefore))
		if renew < time.Minute {
			renew = time.Minute
		}
		select {
		case err := <-cur.done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(renew):
		}
		if err := s.refreshSSH(ctx, p, id); err != nil {
			debugf("machine %s: renewing the ssh login: %v", id, err)
			continue
		}
		next, err := s.startRelay(ctx, id)
		if err != nil {
			continue
		}
		select {
		case <-next.ready:
			// The old session ends on its own when its login does; if it
			// doesn't, it goes after a grace, and a connection still on it
			// (the box daemon's) reconnects through the new one.
			old := cur
			cur = next
			go func() {
				select {
				case <-old.done:
				case <-time.After(relayOldGrace):
					_ = old.cmd.Process.Kill()
					<-old.done
				}
			}()
			debugf("machine %s: relay renewed", id)
		case err := <-next.done:
			debugf("machine %s: the renewed relay didn't start: %v", id, err)
		case <-time.After(45 * time.Second):
			_ = next.cmd.Process.Kill()
		}
	}
}

// freeMainPort ends the stale ssh session on the box holding MainPort:
// only an sshd process, which serves that one session.
var freeMainPort = `for p in $( { sudo -n ss -tlnpH 'sport = :` + strconv.Itoa(cloud.MainPort) + `' 2>/dev/null || ss -tlnpH 'sport = :` + strconv.Itoa(cloud.MainPort) + `'; } | grep -o 'pid=[0-9]*' | cut -d= -f2 | sort -u); do
  case "$(ps -o comm= -p "$p")" in sshd*) sudo -n kill "$p" 2>/dev/null || kill "$p" ;; esac
done; true`

// killStale ends the ssh a pid file names, when it still runs and is the
// one for alias (a pid can be reused), and waits a moment for it to go.
func killStale(pidFile, alias string) {
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil || !strings.Contains(string(out), alias) {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil && proc.Kill() == nil {
		time.Sleep(time.Second)
	}
}
