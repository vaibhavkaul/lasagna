package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxlog"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// A work can send its heavy commands to a build box: Lasagna's guard
// rewrites them to `lasagna box exec`, which asks the daemon to get the box
// ready (wake it, refresh its ssh login, sync the work's worktrees across)
// and then runs the command over ssh itself, streaming its output, before
// telling the daemon it's done (so files the box wrote come back, and the
// box may idle again).

// Hooks for tests.
var (
	// newMutagen makes the Mutagen runner for a state dir; tests swap the
	// binary for a stub.
	newMutagen = func(stateDir string) boxsync.Mutagen {
		return boxsync.Mutagen{DataDir: boxsync.DataDir(stateDir), SSHPath: boxsync.BinDir(stateDir)}
	}
	// sshProgram runs commands on a box for the daemon (port polling).
	sshProgram = "/usr/bin/ssh"
	// wakeTimeout bounds waiting for a stopped box to run again.
	wakeTimeout = 5 * time.Minute
	// portEvery is how often a box in use is asked for its listening ports.
	portEvery = 5 * time.Second
	// keepAliveEvery resets a busy box's idle timer.
	keepAliveEvery = 2 * time.Minute
	// runLease is how long a command's run counts as running after its
	// start or last renewal. The CLI renews it every minute while the
	// command runs; one killed before it could say it was done stops
	// keeping the box busy once this passes.
	runLease = 10 * time.Minute
)

// UseMutagen swaps the Mutagen runner (tests); it returns the undo.
func UseMutagen(f func(stateDir string) boxsync.Mutagen) func() {
	old := newMutagen
	newMutagen = f
	return func() { newMutagen = old }
}

// UseRemoteMkdir swaps how the daemon makes a sync's parent folder on a box (tests).
func UseRemoteMkdir(f func(ctx context.Context, stateDir, alias, remote string) error) func() {
	old := makeRemoteParent
	makeRemoteParent = f
	return func() { makeRemoteParent = old }
}

// UseSSHProgram swaps the ssh the daemon runs (tests).
func UseSSHProgram(p string) func() {
	old := sshProgram
	sshProgram = p
	return func() { sshProgram = old }
}

// boxState is what the daemon keeps about one box while works use it.
type boxState struct {
	mu sync.Mutex
	// syncMu makes one caller at a time set up the box's sync sessions, so
	// two commands starting together don't both create the same session.
	syncMu sync.Mutex
	// wake is the wake under way, which other callers wait on.
	wake *wakeOp
	// login is the box's ssh login and when it ends.
	login cloud.SSHLogin
	// busy counts commands running; runs maps a run id to the work, and
	// leases to when the run ends unless its CLI renews it.
	busy   int
	runs   map[string]string
	leases map[string]time.Time
	// stopKeep ends the keep-alive loop while busy.
	stopKeep context.CancelFunc
	// ports maps a remote port to the local one it's forwarded to;
	// polling says the port poller runs.
	ports   map[int]int
	polling bool
	// note says what a command is waiting for while the box gets ready
	// ("Syncing appian-server to cheesy-fettuccine… 28%"); the CLI shows it.
	note string
	// keeping says the sync keep-awake loop runs; cycles is each session's
	// finished cycles at its last look, to see files changing.
	keeping bool
	cycles  map[string]int
	// used is when a command or an agent was last seen at work on it.
	used time.Time
}

type wakeOp struct {
	done chan struct{}
	err  error
}

type buildBoxes struct {
	mu    sync.Mutex
	boxes map[string]*boxState // by box id
}

var buildBoxStates sync.Map // *Server -> *buildBoxes

func (s *Server) buildBoxes() *buildBoxes {
	v, _ := buildBoxStates.LoadOrStore(s, &buildBoxes{boxes: map[string]*boxState{}})
	return v.(*buildBoxes)
}

func (s *Server) box(id string) *boxState {
	bb := s.buildBoxes()
	bb.mu.Lock()
	defer bb.mu.Unlock()
	b := bb.boxes[id]
	if b == nil {
		b = &boxState{runs: map[string]string{}, ports: map[int]int{}}
		bb.boxes[id] = b
	}
	return b
}

func (s *Server) mutagen() boxsync.Mutagen { return newMutagen(s.StateDir) }

// RemoteDir is where a work's worktree of repo lives on its box, relative
// to the box's home directory.
func RemoteDir(workID, repo string) string {
	return filepath.ToSlash(filepath.Join("lasagna", workID, repo))
}

// SetBuildBox sends a work's heavy commands to a build box, or (nil or an
// empty id) back to this Mac. The box must be one of this machine's build
// boxes. Moving away ends the work's sync sessions; a new box gets them on
// its first command.
func (s *Server) SetBuildBox(id string, b *api.BuildBox) (api.Work, error) {
	if _, err := s.Store.Get(id); err != nil {
		return api.Work{}, err
	}
	if b != nil && b.Provider == api.BuildOwn && b.ID == "" {
		return s.setBuildBox(id, nil)
	}
	if err := s.checkBuildBox(b); err != nil {
		return api.Work{}, err
	}
	w, err := s.setBuildBox(id, b)
	if err != nil || !s.ownBoxes(s.config()) {
		return w, err
	}
	msg := "The user has this task's heavy commands run on another build box now. Run what you need again."
	if b == nil || b.ID == "" {
		msg = "The user has this task build on this Mac now. Run what you need again."
		if err := s.Store.SetBuildsHere(id); err != nil {
			return w, err
		}
		if w, err = s.Get(id); err != nil {
			return w, err
		}
		s.publish("updated", w)
	}
	s.boxReady(id, msg)
	return w, nil
}

// checkBuildBox makes sure a box a work is to build on exists, and fills
// in its name and whether it runs Docker. A nil box or one with an empty
// id (this Mac) needs no check.
func (s *Server) checkBuildBox(b *api.BuildBox) error {
	if b == nil || b.ID == "" {
		return nil
	}
	p := s.provider(b.Provider)
	if p == nil {
		return badRequest(b.Provider + " isn't set up")
	}
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	m, err := p.Get(ctx, b.ID)
	cancel()
	if err != nil {
		return fmt.Errorf("build box %s: %w", b.ID, err)
	}
	if b.Name == "" {
		b.Name = m.Name
	}
	rec, _ := s.boxRecord(b.ID)
	b.Docker = rec.Docker()
	if b.Fallback != "" && b.Fallback != api.FallbackLocal {
		return badRequest(`fallback is "" (fail) or "local"`)
	}
	return nil
}

// setBuildBox is SetBuildBox for a box checkBuildBox has checked.
func (s *Server) setBuildBox(id string, b *api.BuildBox) (api.Work, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	if terminalAgent(w.Agent) && b != nil && b.ID != "" {
		return api.Work{}, badRequest("build box routing requires Claude Code")
	}
	if w.BuildBox != nil && (b == nil || b.ID != w.BuildBox.ID) {
		ctx, cancel := boxsync.Context()
		_ = s.mutagen().Terminate(ctx, boxsync.LabelWork+"="+workLabel(id))
		cancel()
	}
	if b != nil && b.ID == "" {
		b = nil
	}
	if err := s.Store.SetBuildBox(id, b); err != nil {
		return api.Work{}, err
	}
	s.forgetMachines()
	got, err := s.Get(id)
	if err != nil {
		return api.Work{}, err
	}
	s.publish("updated", got)
	if got.Folder != "" {
		// The agent reads where its builds run in its CLAUDE.md.
		_ = work.WriteClaudeMD(got)
	}
	return got, nil
}

func workLabel(id string) string { return strings.Trim(strings.ToLower(id), "-") }

// errBoxWaking says a box is being woken; the caller asks again with wait.
var errBoxWaking = errors.New("waking")

// PrepareBox gets a work's box ready for a command: it wakes the box when
// it's stopped (one wake at a time; others wait for it), refreshes its ssh
// login, makes sure the work's worktrees have sync sessions and flushes
// them (this Mac's edits are on the box), and marks the box busy so it
// isn't stopped mid-run. Without wait, a box that needs waking returns
// errBoxWaking at once, so the caller can say so before it waits.
func (s *Server) PrepareBox(ctx context.Context, workID string, wait bool) (api.BoxPrepare, error) {
	w, err := s.Store.Get(workID)
	if err != nil {
		return api.BoxPrepare{}, err
	}
	if w.BuildBox == nil && s.keepsOffMac(w, s.config()) {
		return api.BoxPrepare{}, errors.New("this task's build box is gone; run the command again and Lasagna makes another")
	}
	if w.BuildBox == nil {
		return api.BoxPrepare{Local: true, Reason: "this work's builds run on this Mac"}, nil
	}
	b := *w.BuildBox
	out := api.BoxPrepare{Box: b}
	p := s.provider(b.Provider)
	if p == nil {
		return s.fallback(w, out, errors.New(b.Provider+" isn't set up"))
	}
	err = s.wakeBox(ctx, p, b.ID, wait)
	// The chat shows "Waking <box>…" while it starts, and stops once it runs.
	s.announceBox(w.ID)
	if err == nil {
		err = s.refreshSSH(ctx, p, b.ID)
	}
	if err != nil {
		if errors.Is(err, errBoxWaking) {
			return out, err
		}
		if errors.Is(err, cloud.ErrNotFound) {
			// The box is gone: the work builds on this Mac from now on.
			s.boxGone(b.ID)
			if s.keepsOffMac(w, s.config()) {
				return api.BoxPrepare{}, errors.New("this task's build box is gone; run the command again and Lasagna makes another")
			}
			return api.BoxPrepare{Local: true, Reason: cmp.Or(b.Name, b.ID) + " no longer exists, so this work builds on this Mac now"}, nil
		}
		return s.fallback(w, out, err)
	}
	out.SSHConfig = boxsync.ConfigPath(s.StateDir)
	out.Alias = boxsync.Alias(b.ID)
	out.Dirs = map[string]string{}
	mg := s.mutagen()
	st := s.box(b.ID)
	st.syncMu.Lock()
	defer st.syncMu.Unlock()
	for _, r := range w.Repos {
		if r.Worktree == "" {
			continue
		}
		remote := RemoteDir(w.ID, r.Name)
		out.Dirs[r.Worktree] = remote
		sctx, cancel := boxsync.Context()
		// Mutagen won't make the folders above the synced one on the box.
		if err := makeRemoteParent(sctx, s.StateDir, out.Alias, remote); err != nil {
			cancel()
			return api.BoxPrepare{}, fmt.Errorf("making %s on %s: %w", path.Dir(remote), b.Name, err)
		}
		err := mg.Ensure(sctx, boxsync.Sync{Work: workLabel(w.ID), Repo: r.Name, BoxID: b.ID,
			Local: r.Worktree, Host: out.Alias, Remote: remote})
		cancel()
		if err != nil {
			return api.BoxPrepare{}, fmt.Errorf("starting the sync of %s: %w", r.Name, err)
		}
	}
	if len(out.Dirs) > 0 {
		// A session paused, or left erroring when the box stopped mid-upload,
		// picks up again before anything waits on it.
		rctx, rcancel := boxsync.Context()
		_ = mg.Resume(rctx, workLabel(w.ID))
		rcancel()
		fctx, cancel := boxsync.Context()
		err := mg.Flush(fctx, workLabel(w.ID))
		cancel()
		if err != nil {
			return api.BoxPrepare{}, fmt.Errorf("syncing to %s: %w", b.Name, err)
		}
		// Flush can return before a first big upload is done: the command
		// would run in a folder that isn't there yet. Wait until every
		// session is up to date.
		wctx, wcancel := boxsync.Context()
		err = s.waitSynced(wctx, p, b, w.ID, out.Dirs)
		wcancel()
		if err != nil {
			return api.BoxPrepare{}, err
		}
		s.keepSyncAwake(p, b.ID)
	}
	out.Run = s.markBusy(p, b.ID, w.ID)
	s.announceBox(w.ID)
	s.pollPorts(p, b.ID)
	return out, nil
}

// fallback answers a box that can't be readied: the work's fallback runs
// the command here; otherwise it fails with why.
func (s *Server) fallback(w api.Work, out api.BoxPrepare, err error) (api.BoxPrepare, error) {
	if out.Box.Fallback == api.FallbackLocal && !s.keepsOffMac(w, s.config()) {
		out.Local, out.Reason = true, err.Error()
		return out, nil
	}
	return api.BoxPrepare{}, fmt.Errorf("build box %s isn't available: %w", cmp.Or(out.Box.Name, out.Box.ID), err)
}

// wakeBox makes sure a box runs. A stopped one is started; callers that
// come while it starts wait for the same start.
func (s *Server) wakeBox(ctx context.Context, p cloud.Provider, id string, wait bool) error {
	gctx, cancel := context.WithTimeout(ctx, listTimeout)
	m, err := p.Get(gctx, id)
	cancel()
	if err != nil {
		return err
	}
	switch m.State {
	case cloud.Running:
		return nil
	case cloud.Gone:
		return fmt.Errorf("%w: it's gone", cloud.ErrNotFound)
	case cloud.Failed, cloud.Deleting:
		return fmt.Errorf("it's %s", m.State)
	}
	b := s.box(id)
	b.mu.Lock()
	op := b.wake
	if op == nil {
		op = &wakeOp{done: make(chan struct{})}
		b.wake = op
		go func() {
			op.err = s.startAndWait(p, id)
			b.mu.Lock()
			b.wake = nil
			b.mu.Unlock()
			close(op.done)
		}()
	}
	b.mu.Unlock()
	if !wait {
		return errBoxWaking
	}
	select {
	case <-op.done:
		return op.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// startAndWait starts a box (unless it's starting already) and waits until
// it runs.
func (s *Server) startAndWait(p cloud.Provider, id string) error {
	deadline := time.Now().Add(wakeTimeout)
	started := false
	for {
		ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
		m, err := p.Get(ctx, id)
		cancel()
		switch {
		case err != nil && !started:
			return err
		case err == nil && m.State == cloud.Running:
			s.forgetMachines()
			s.afterWake(p, id)
			return nil
		case err == nil && m.State == cloud.Failed:
			return errors.New("the provider says it failed: " + m.Error)
		case err == nil && m.State == cloud.Stopped && !started:
			// One still stopping (put to sleep a moment ago) is started
			// once it has stopped: EC2 refuses to start it before.
			sctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			err := p.Start(sctx, id)
			cancel()
			if err != nil {
				return err
			}
			started = true
		case time.Now().After(deadline):
			return fmt.Errorf("it didn't start within %s", wakeTimeout)
		}
		time.Sleep(pollEvery)
	}
}

// refreshSSH mints a box's ssh login when it has none or it ends within
// ten minutes, and rewrites Lasagna's ssh config with every box's login.
func (s *Server) refreshSSH(ctx context.Context, p cloud.Provider, id string) error {
	b := s.box(id)
	b.mu.Lock()
	fresh := b.login.Host != "" && time.Until(b.login.Expires) > 10*time.Minute
	b.mu.Unlock()
	if fresh {
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, listTimeout)
	login, err := p.SSH(sctx, id)
	cancel()
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.login = login
	b.mu.Unlock()
	bb := s.buildBoxes()
	bb.mu.Lock()
	var hosts []boxsync.Host
	for bid, st := range bb.boxes {
		st.mu.Lock()
		if st.login.Host != "" {
			hosts = append(hosts, boxsync.Host{Alias: boxsync.Alias(bid), Name: st.login.Host, Port: st.login.Port, User: st.login.User,
				IdentityFile: st.login.IdentityFile, ProxyCommand: st.login.ProxyCommand,
				HostKeyAlias: st.login.HostKeyAlias, KnownHostsFile: st.login.KnownHostsFile, PinOnFirstUse: st.login.PinOnFirstUse})
		}
		st.mu.Unlock()
	}
	bb.mu.Unlock()
	return boxsync.WriteSSH(s.StateDir, hosts)
}

// markBusy counts a command running on a box, and while any does, keeps
// the provider's idle timer from stopping it. The run holds the box for
// runLease; RenewBox extends that while the command runs.
func (s *Server) markBusy(p cloud.Provider, id, work string) string {
	run := randomHex(8)
	b := s.box(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy++
	b.runs[run] = work
	if b.leases == nil {
		b.leases = map[string]time.Time{}
	}
	b.leases[run] = time.Now().Add(runLease)
	if b.stopKeep == nil {
		ctx, cancel := context.WithCancel(context.Background())
		b.stopKeep = cancel
		go func() {
			t := time.NewTicker(keepAliveEvery)
			defer t.Stop()
			for {
				s.expireRuns(id, time.Now())
				if ctx.Err() != nil {
					return
				}
				kctx, kcancel := context.WithTimeout(ctx, listTimeout)
				_ = p.KeepAlive(kctx, id)
				kcancel()
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	}
	return run
}

// expireRuns ends the box's runs whose lease ran out before now: their
// command was killed before its CLI could say it was done.
func (s *Server) expireRuns(id string, now time.Time) {
	b := s.box(id)
	b.mu.Lock()
	var works []string
	for run, until := range b.leases {
		if now.After(until) {
			works = append(works, b.runs[run])
			b.endRunLocked(run)
		}
	}
	b.mu.Unlock()
	for _, w := range works {
		s.announceBox(w)
	}
}

// RenewBox extends a command's run on its work's box by runLease; the CLI
// calls it while the command runs. A run that has already ended stays
// ended.
func (s *Server) RenewBox(workID, run string) error {
	w, err := s.Store.Get(workID)
	if err != nil || w.BuildBox == nil {
		return err
	}
	b := s.box(w.BuildBox.ID)
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.leases[run]; ok {
		b.leases[run] = time.Now().Add(runLease)
	}
	return nil
}

// DoneBox ends a command's run: files the box wrote come back to this Mac
// (the work's sessions flush), and the box may idle again once nothing
// runs on it.
func (s *Server) DoneBox(workID, run string) error {
	w, err := s.Store.Get(workID)
	if err != nil {
		return err
	}
	if w.BuildBox == nil {
		return nil
	}
	s.releaseBox(w, run)
	ctx, cancel := boxsync.Context()
	defer cancel()
	return s.mutagen().Flush(ctx, workLabel(workID))
}

// releaseBox ends a run without waiting for the sync: for a look that
// wrote nothing, so there is nothing to bring back.
func (s *Server) releaseBox(w api.Work, run string) {
	if w.BuildBox == nil {
		return
	}
	b := s.box(w.BuildBox.ID)
	b.mu.Lock()
	b.endRunLocked(run)
	b.mu.Unlock()
	s.announceBox(w.ID)
}

// endRunLocked forgets a run, and stops the keep-alive once none is left;
// the caller holds b.mu.
func (b *boxState) endRunLocked(run string) {
	if _, ok := b.runs[run]; !ok {
		return
	}
	delete(b.runs, run)
	delete(b.leases, run)
	b.busy--
	if b.busy <= 0 && b.stopKeep != nil {
		b.stopKeep()
		b.stopKeep = nil
	}
}

// boxBusy reports how many commands run on a box.
func (s *Server) boxBusy(id string) int {
	b := s.box(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.busy
}

// pollPorts starts, once per box, a loop that forwards each port a server
// on the box listens on to the same port on this Mac (the next free one
// when that's taken), and drops forwards for ports that closed. It ends
// when no work builds on the box any more or the box stops.
func (s *Server) pollPorts(p cloud.Provider, id string) {
	b := s.box(id)
	b.mu.Lock()
	if b.polling {
		b.mu.Unlock()
		return
	}
	b.polling = true
	b.mu.Unlock()
	mg, ssh := s.mutagen(), sshProgram
	go func() {
		defer func() {
			b.mu.Lock()
			b.polling = false
			b.mu.Unlock()
		}()
		for {
			works, _ := s.Store.BuildBoxWorks(id)
			ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
			m, err := p.Get(ctx, id)
			cancel()
			if len(works) == 0 || err != nil || m.State != cloud.Running {
				s.dropForwards(mg, id)
				return
			}
			if open, err := s.listening(ssh, id); err == nil {
				s.syncForwards(mg, id, open)
			}
			time.Sleep(portEvery)
		}
	}()
}

// sshArgs is ssh's arguments for running command on the host alias names
// in the ssh config at config. BatchMode and -T make a host key, password
// or passphrase question fail at once rather than wait for an answer no
// one can give.
func sshArgs(config, alias, command string) []string {
	return []string{"-F", config, "-o", "BatchMode=yes", "-T", alias, command}
}

// listening asks the box which TCP ports it listens on.
func (s *Server) listening(ssh, id string) ([]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ssh, sshArgs(boxsync.ConfigPath(s.StateDir), boxsync.Alias(id), "ss -ltnH 2>/dev/null")...).Output()
	if err != nil {
		return nil, err
	}
	return ParsePorts(string(out)), nil
}

// skipPorts are a box's own: ssh and the provider's daemon.
var skipPorts = map[int]bool{22: true, 2280: true, 2281: true, 22220: true}

// ParsePorts reads `ss -ltnH`: the local port of each listening socket,
// once each, skipping the box's own ports and those below 1024.
func ParsePorts(out string) []int {
	seen := map[int]bool{}
	var ports []int
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		addr := f[3]
		i := strings.LastIndex(addr, ":")
		if i < 0 {
			continue
		}
		port, err := strconv.Atoi(addr[i+1:])
		if err != nil || port < 1024 || skipPorts[port] || seen[port] {
			continue
		}
		seen[port] = true
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports
}

// syncForwards forwards newly opened ports and drops closed ones.
func (s *Server) syncForwards(mg boxsync.Mutagen, id string, open []int) {
	b := s.box(id)
	b.mu.Lock()
	current := map[int]int{}
	for r, l := range b.ports {
		current[r] = l
	}
	b.mu.Unlock()
	want := map[int]bool{}
	for _, r := range open {
		want[r] = true
		if _, ok := current[r]; ok {
			continue
		}
		local := freePort(r, current)
		ctx, cancel := boxsync.Context()
		err := mg.Forward(ctx, id, boxsync.Alias(id), r, local)
		cancel()
		if err == nil {
			current[r] = local
		}
	}
	for r := range current {
		if !want[r] {
			ctx, cancel := boxsync.Context()
			_ = mg.Unforward(ctx, id, r)
			cancel()
			delete(current, r)
		}
	}
	b.mu.Lock()
	b.ports = current
	b.mu.Unlock()
	s.forgetMachines()
}

func (s *Server) dropForwards(mg boxsync.Mutagen, id string) {
	b := s.box(id)
	b.mu.Lock()
	ports := b.ports
	b.ports = map[int]int{}
	b.mu.Unlock()
	for r := range ports {
		ctx, cancel := boxsync.Context()
		_ = mg.Unforward(ctx, id, r)
		cancel()
	}
}

// freePort is want when nothing on this Mac listens on it (and no other
// forward took it), else the next one that's free.
func freePort(want int, taken map[int]int) int {
	used := map[int]bool{}
	for _, l := range taken {
		used[l] = true
	}
	for p := want; p < want+200 && p < 65536; p++ {
		if used[p] {
			continue
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		ln.Close()
		return p
	}
	return want
}

// boxSync is a box's sync status for the Machines view: the works building
// on it, their sessions' health and the forwarded ports.
func (s *Server) boxSync(id string) *api.BoxSync {
	works, _ := s.Store.BuildBoxWorks(id)
	b := s.box(id)
	b.mu.Lock()
	out := &api.BoxSync{Works: works, Busy: b.busy}
	for r, l := range b.ports {
		out.Ports = append(out.Ports, api.BoxPort{Remote: r, Local: l})
	}
	b.mu.Unlock()
	sort.Slice(out.Ports, func(i, j int) bool { return out.Ports[i].Remote < out.Ports[j].Remote })
	if len(works) == 0 && len(out.Ports) == 0 {
		if out.Busy == 0 {
			return nil
		}
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if hs, err := s.mutagen().List(ctx, id); err == nil {
		for _, h := range hs {
			out.Health = append(out.Health, api.SyncHealth{Name: h.Name, Status: h.Status, Conflicts: h.Conflicts, Error: h.Error, Paused: h.Paused})
		}
	}
	return out
}

// HTTP: POST /works/{id}/box/prepare[?wait=1], POST /works/{id}/box/alive,
// POST /works/{id}/box/done, GET /works/{id}/box/progress.

func (s *Server) boxPrepareHandler(w http.ResponseWriter, r *http.Request) {
	wait := r.URL.Query().Get("wait") == "1"
	out, err := s.PrepareBox(r.Context(), r.PathValue("id"), wait)
	if errors.Is(err, errBoxWaking) {
		writeJSON(w, http.StatusAccepted, out)
		return
	}
	reply(w, http.StatusOK, out, err)
}

func (s *Server) boxAliveHandler(w http.ResponseWriter, r *http.Request) {
	var req api.BoxDone
	if !decode(w, r, &req) {
		return
	}
	err := s.RenewBox(r.PathValue("id"), req.Run)
	reply(w, http.StatusOK, map[string]bool{"ok": err == nil}, err)
}

func (s *Server) boxDoneHandler(w http.ResponseWriter, r *http.Request) {
	var req api.BoxDone
	if !decode(w, r, &req) {
		return
	}
	err := s.DoneBox(r.PathValue("id"), req.Run)
	reply(w, http.StatusOK, map[string]bool{"ok": err == nil}, err)
}

// syncPollEvery is how often waitSynced looks at the work's sessions.
var syncPollEvery = 2 * time.Second

// waitSynced waits until every sync session of a work is up to date and
// watching, keeping a note of the progress for the CLI. A session that
// errors is reset once (a first upload broken by the box stopping leaves
// it stuck); a second error, or the box stopping, fails the command so it
// never runs against files that aren't there.
func (s *Server) waitSynced(ctx context.Context, p cloud.Provider, b api.BuildBox, work string, dirs map[string]string) error {
	mg := s.mutagen()
	st := s.box(b.ID)
	defer func() {
		st.mu.Lock()
		st.note = ""
		st.mu.Unlock()
		s.announceBox(work)
	}()
	repoOf := map[string]string{}
	w, _ := s.Store.Get(work)
	for _, r := range w.Repos {
		repoOf[boxsync.SessionName(workLabel(work), r.Name)] = r.Name
	}
	name := cmp.Or(b.Name, b.ID)
	reset := map[string]bool{}
	started := time.Now()
	lastCheck := time.Now()
	for {
		lctx, cancel := context.WithTimeout(ctx, listTimeout)
		hs, err := mg.ForWork(lctx, workLabel(work))
		cancel()
		if err != nil {
			return fmt.Errorf("checking the sync to %s: %w", name, err)
		}
		done := true
		var waiting []string
		pct := -1
		for _, h := range hs {
			if h.Error != "" && !h.Synced() {
				if !reset[h.Name] {
					reset[h.Name] = true
					rctx, rcancel := context.WithTimeout(ctx, listTimeout)
					_ = mg.Reset(rctx, h.Name)
					rcancel()
					done = false
					continue
				}
				return fmt.Errorf("syncing %s to %s failed: %s", cmp.Or(repoOf[h.Name], h.Name), name, h.Error)
			}
			if !h.Synced() {
				done = false
				waiting = append(waiting, cmp.Or(repoOf[h.Name], h.Name))
				if h.Percent >= 0 && (pct < 0 || h.Percent < pct) {
					pct = h.Percent
				}
			}
		}
		if done {
			return nil
		}
		note := fmt.Sprintf("Syncing %s to %s (the first time can take a few minutes)…", strings.Join(waiting, ", "), name)
		if pct >= 0 {
			note += fmt.Sprintf(" %d%%", pct)
		} else {
			note += fmt.Sprintf(" %s", time.Since(started).Round(time.Second))
		}
		st.mu.Lock()
		changed := st.note != note
		st.note = note
		st.mu.Unlock()
		if changed {
			s.announceBox(work)
		}
		// A box that stopped can't finish the sync: say so now.
		if time.Since(lastCheck) > 15*time.Second {
			lastCheck = time.Now()
			gctx, gcancel := context.WithTimeout(ctx, listTimeout)
			m, gerr := p.Get(gctx, b.ID)
			gcancel()
			if gerr == nil && m.State != cloud.Running {
				return fmt.Errorf("%s stopped (%s) while syncing", name, m.State)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("syncing to %s took too long: %w", name, ctx.Err())
		case <-time.After(syncPollEvery):
		}
	}
}

// BoxNote is what a work's next command is waiting for on its box, for
// GET /works/{id}/box/progress; empty when nothing.
func (s *Server) BoxNote(work string) string {
	w, err := s.Store.Get(work)
	if err != nil || w.BuildBox == nil {
		return ""
	}
	st := s.box(w.BuildBox.ID)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.note
}

func (s *Server) boxProgressHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"note": s.BoxNote(r.PathValue("id"))})
}

// afterWake runs once a box is running again after a start: its idle
// timer is reset (the provider may count idle time from before it
// stopped), and on a box with Docker it waits for the engine, which the
// provider starts at boot, so a Docker build doesn't race it.
func (s *Server) afterWake(p cloud.Provider, id string) {
	// A machine can come back at a new address (EC2 gives a new public
	// IP on every start): mint its login afresh.
	b := s.box(id)
	b.mu.Lock()
	b.login = cloud.SSHLogin{}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	_ = p.KeepAlive(ctx, id)
	cancel()
	if rec, ok := s.boxRecord(id); ok && rec.Docker() {
		waitDocker(p, id, dockerWait)
	}
}

// dockerWait bounds the wait for a box's Docker Engine after a boot.
var dockerWait = time.Minute

// waitDocker waits up to limit for Docker Engine on a box to be ready and
// returns its last state ("ready", or why not), "" when the provider
// can't tell.
func waitDocker(p cloud.Provider, id string, limit time.Duration) string {
	dr, ok := p.(cloud.DockerReady)
	if !ok {
		return ""
	}
	deadline := time.Now().Add(limit)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
		state, reason, err := dr.DockerState(ctx, id)
		cancel()
		switch {
		case err == nil && state == "ready":
			return state
		case err == nil && state != "starting" && state != "deferred":
			return strings.TrimSpace(state + " " + reason)
		case time.Now().After(deadline):
			if err != nil {
				return "unknown (" + err.Error() + ")"
			}
			return strings.TrimSpace(state + " " + reason)
		}
		time.Sleep(time.Second)
	}
}

// keepSyncAwake keeps a box awake while its sync sessions move files or
// pick up changes, so a first big upload or active editing isn't cut off
// by the provider's idle stop (which doesn't count ssh or sync traffic).
// It looks every keepAliveEvery and resets the idle timer only when a
// session is staging or scanning, or finished a cycle since the last look
// while an agent works on the box. (Mutagen counts cycles that moved
// nothing too, so on their own they'd keep a quiet box up for good.)
// Once nothing changes, it stops resetting and the provider's own idle
// timer stops the box after its auto-stop time. It ends when the box isn't
// running or has no sessions left.
func (s *Server) keepSyncAwake(p cloud.Provider, id string) {
	st := s.box(id)
	st.mu.Lock()
	if st.keeping {
		st.mu.Unlock()
		return
	}
	st.keeping = true
	if st.cycles == nil {
		st.cycles = map[string]int{}
	}
	st.mu.Unlock()
	go func() {
		defer func() {
			st.mu.Lock()
			st.keeping = false
			st.mu.Unlock()
		}()
		for {
			if !s.syncKeepTick(p, id) {
				return
			}
			time.Sleep(keepAliveEvery)
		}
	}()
}

// syncKeepTick is one look of keepSyncAwake; false ends the loop.
func (s *Server) syncKeepTick(p cloud.Provider, id string) bool {
	gctx, gcancel := context.WithTimeout(context.Background(), listTimeout)
	m, err := p.Get(gctx, id)
	gcancel()
	if err != nil || m.State != cloud.Running {
		return false
	}
	lctx, lcancel := context.WithTimeout(context.Background(), listTimeout)
	hs, err := s.mutagen().List(lctx, id)
	lcancel()
	if err != nil || len(hs) == 0 {
		return false
	}
	st := s.box(id)
	busy, working := false, s.agentOn(id)
	st.mu.Lock()
	for _, h := range hs {
		if syncMoving(h.Status) || working && h.Cycles != st.cycles[h.Name] {
			busy = true
		}
		st.cycles[h.Name] = h.Cycles
	}
	st.mu.Unlock()
	if busy {
		kctx, kcancel := context.WithTimeout(context.Background(), listTimeout)
		_ = p.KeepAlive(kctx, id)
		kcancel()
	}
	return true
}

// agentOn says the agent of a work building on a box is working.
func (s *Server) agentOn(boxID string) bool {
	ids, _ := s.Store.BuildBoxWorks(boxID)
	for _, id := range ids {
		if w, err := s.Store.Get(id); err == nil && w.Status == api.StatusWorking {
			return true
		}
	}
	return false
}

// syncMoving reports a Mutagen session status of a sync at work: scanning,
// staging files, or applying them.
func syncMoving(status string) bool {
	switch {
	case strings.HasPrefix(status, "staging"), status == "scanning", status == "reconciling",
		status == "transitioning", status == "saving", status == "waiting-for-rescan":
		return true
	}
	return false
}

// makeRemoteParent makes the folder a work's repo syncs into on the box
// (Mutagen makes the repo folder itself, not the ones above it). Tests swap it.
var makeRemoteParent = func(ctx context.Context, stateDir, alias, remote string) error {
	out, err := exec.CommandContext(ctx, sshProgram, sshArgs(boxsync.ConfigPath(stateDir), alias, "mkdir -p -- "+shellQuote(path.Dir(remote)))...).CombinedOutput()
	if err != nil {
		return hostkeys.Explain(fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out))), string(out))
	}
	return nil
}

// BoxLog is GET /works/{id}/box/log: the task's latest box command and the
// end of what it printed. A command whose CLI died without saying how it
// ended counts as ended once nothing holds the box.
func (s *Server) BoxLog(workID string) (api.BoxLog, error) {
	w, err := s.Store.Get(workID)
	if err != nil {
		return api.BoxLog{}, err
	}
	last, err := boxlog.Read(workID, 16<<10)
	if err != nil {
		return api.BoxLog{}, err
	}
	out := api.BoxLog{Command: last.Command, Started: last.Started, Ended: last.Ended, Exit: last.Exit, Text: last.Text}
	if last.Command != "" && last.Exit == nil && w.BuildBox != nil {
		b := s.box(w.BuildBox.ID)
		b.mu.Lock()
		now := time.Now()
		for _, until := range b.leases {
			if until.After(now) {
				out.Running = true
			}
		}
		b.mu.Unlock()
	}
	return out, nil
}

func (s *Server) boxLogHandler(w http.ResponseWriter, r *http.Request) {
	out, err := s.BoxLog(r.PathValue("id"))
	reply(w, http.StatusOK, out, err)
}
