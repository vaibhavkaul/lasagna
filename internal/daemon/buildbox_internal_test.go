package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// stubBox is a provider with one box whose state the test sets; it
// records idle-timer resets.
type stubBox struct {
	cloud.Provider
	mu     sync.Mutex
	state  string
	resets int
}

func (p *stubBox) Get(context.Context, string) (cloud.Machine, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloud.Machine{ID: "sb-1", State: p.state}, nil
}

func (p *stubBox) KeepAlive(context.Context, string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resets++
	return nil
}

func (p *stubBox) took() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.resets
	p.resets = 0
	return n
}

// fakeSync answers `sync list` with the sessions the test sets, as
// Mutagen's JSON, and records the other calls.
type fakeSync struct {
	mu       sync.Mutex
	sessions string
	calls    []string
	onReset  func()
}

func (f *fakeSync) set(json string) {
	f.mu.Lock()
	f.sessions = json
	f.mu.Unlock()
}

func (f *fakeSync) use(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	old := newMutagen
	newMutagen = func(string) boxsync.Mutagen {
		return boxsync.Mutagen{DataDir: dir, Run: func(_ context.Context, _ []string, _ string, args ...string) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls = append(f.calls, strings.Join(args, " "))
			if args[1] == "reset" && f.onReset != nil {
				f.onReset()
			}
			if args[1] == "list" {
				return []byte(f.sessions), nil
			}
			return nil, nil
		}}
	}
	t.Cleanup(func() { newMutagen = old })
	return &Server{Store: db, StateDir: dir}
}

// A wake resets the idle timer; after that the box is kept awake only
// while its sync moves files or picks up changes, and left to idle once
// nothing changes.
func TestKeepBoxAwake(t *testing.T) {
	f := &fakeSync{}
	s := f.use(t)
	p := &stubBox{state: cloud.Running}

	s.afterWake(p, "sb-1")
	if n := p.took(); n != 1 {
		t.Fatalf("a wake reset the idle timer %d times", n)
	}

	w, err := s.Store.Insert(api.Work{Summary: "Invoice retries", Status: api.StatusWorking})
	if err == nil {
		err = s.Store.SetBuildBox(w.ID, &api.BuildBox{Provider: "daytona", ID: "sb-1"})
	}
	if err != nil {
		t.Fatal(err)
	}
	s.box("sb-1").cycles = map[string]int{}
	for _, c := range []struct {
		sessions string
		resets   int
	}{
		{`[{"name":"lasagna-w-1-api","status":"staging-beta","beta":{"stagingProgress":{"receivedFiles":28,"expectedFiles":100}}}]`, 1},
		{`[{"name":"lasagna-w-1-api","status":"watching","successfulCycles":1}]`, 1}, // a cycle finished
		{`[{"name":"lasagna-w-1-api","status":"watching","successfulCycles":1}]`, 0}, // nothing changed: idle
		{`[{"name":"lasagna-w-1-api","status":"watching","successfulCycles":2}]`, 1}, // a file changed
		{`[{"name":"lasagna-w-1-api","status":"watching","successfulCycles":3}]`, 0}, // its agent is idle
	} {
		if strings.Contains(c.sessions, `:3}`) {
			if _, err := s.Store.SetStatus(w.ID, api.StatusIdle, ""); err != nil {
				t.Fatal(err)
			}
		}
		f.set(c.sessions)
		if !s.syncKeepTick(p, "sb-1") {
			t.Fatal("the keeper stopped while the box runs")
		}
		if n := p.took(); n != c.resets {
			t.Fatalf("%s: %d resets, want %d", c.sessions, n, c.resets)
		}
	}
	// Quiet for its auto-stop time, it's stopped even if the provider
	// takes the sync's connection for use.
	c, now := api.CloudBox{ID: "sb-1", State: cloud.Running, Phase: api.PhaseReady, Role: api.RoleBuild, AutoStopMinutes: 30}, time.Now()
	if s.quietBox(c, now) || s.quietBox(c, now.Add(29*time.Minute)) || !s.quietBox(c, now.Add(30*time.Minute)) {
		t.Fatal("an idle box stops after 30 minutes, not before")
	}
	if _, err := s.Store.SetStatus(w.ID, api.StatusWorking, ""); err != nil || s.quietBox(c, now.Add(time.Hour)) {
		t.Fatal("a box whose agent works was stopped", err)
	}
	p.state = cloud.Stopped
	if s.syncKeepTick(p, "sb-1") {
		t.Fatal("the keeper kept going on a stopped box")
	}
}

// A command waits until the work's sessions are watching, with the
// progress noted for the CLI; a session that errors is reset once, and an
// error that stays fails the command instead of running it on a missing
// folder.
func TestWaitSynced(t *testing.T) {
	defer func(old time.Duration) { syncPollEvery = old }(syncPollEvery)
	syncPollEvery = 5 * time.Millisecond
	f := &fakeSync{}
	s := f.use(t)
	p := &stubBox{state: cloud.Running}
	box := api.BuildBox{ID: "sb-1", Name: "cheesy-fettuccine"}
	ctx := context.Background()

	staging := `[{"name":"lasagna-w-1-api","status":"staging-beta","beta":{"stagingProgress":{"receivedFiles":28,"expectedFiles":100}}}]`
	f.set(staging)
	done := make(chan error, 1)
	go func() { done <- s.waitSynced(ctx, p, box, "w-1", nil) }()
	deadline := time.Now().Add(2 * time.Second)
	note := ""
	for note == "" && time.Now().Before(deadline) {
		s.box("sb-1").mu.Lock()
		note = s.box("sb-1").note
		s.box("sb-1").mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	if !strings.Contains(note, "cheesy-fettuccine") || !strings.HasSuffix(note, "28%") {
		t.Fatalf("progress note %q", note)
	}
	select {
	case err := <-done:
		t.Fatalf("returned while staging: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	f.set(`[{"name":"lasagna-w-1-api","status":"watching","successfulCycles":1}]`)
	if err := <-done; err != nil {
		t.Fatalf("watching: %v", err)
	}

	broken := `[{"name":"lasagna-w-1-api","status":"halted-on-root-emptied","lastError":"unable to connect to beta: closed by remote host"}]`
	f.set(broken)
	err := s.waitSynced(ctx, p, box, "w-1", nil)
	if err == nil || !strings.Contains(err.Error(), "closed by remote host") {
		t.Fatalf("a lasting error: %v", err)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "sync reset lasagna-w-1-api") {
		t.Fatalf("the stuck session wasn't reset: %v", f.calls)
	}

	// A reset that clears the error lets the command go ahead.
	f.onReset = func() { f.sessions = `[{"name":"lasagna-w-1-api","status":"watching"}]` }
	f.sessions = broken
	if err := s.waitSynced(ctx, p, box, "w-1", nil); err != nil {
		t.Fatalf("after a reset: %v", err)
	}
}

// A run whose CLI stops renewing it (killed before it could say it was
// done) stops holding the box once its lease runs out; a renewed one
// keeps it.
func TestBoxRunLease(t *testing.T) {
	s := (&fakeSync{}).use(t)
	p := &stubBox{state: cloud.Running}
	if _, err := s.Store.Insert(api.Work{ID: "w-1", Summary: "lease", Session: "w-1", Status: api.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetBuildBox("w-1", &api.BuildBox{Provider: "stub", ID: "sb-1"}); err != nil {
		t.Fatal(err)
	}
	killed := s.markBusy(p, "sb-1", "w-1")
	alive := s.markBusy(p, "sb-1", "w-1")
	b := s.box("sb-1")
	b.mu.Lock()
	b.leases[killed] = time.Now().Add(-time.Second)
	b.mu.Unlock()

	s.expireRuns("sb-1", time.Now())
	if n := s.boxBusy("sb-1"); n != 1 {
		t.Fatalf("%d runs hold the box after the killed one's lease ran out, want 1", n)
	}
	if err := s.RenewBox("w-1", alive); err != nil {
		t.Fatal(err)
	}
	s.expireRuns("sb-1", time.Now().Add(runLease/2))
	if n := s.boxBusy("sb-1"); n != 1 {
		t.Fatalf("a renewed run ended: %d busy", n)
	}
	s.expireRuns("sb-1", time.Now().Add(2*runLease))
	b.mu.Lock()
	n, keep := b.busy, b.stopKeep != nil
	b.mu.Unlock()
	if n != 0 || keep {
		t.Fatalf("after every lease ran out: %d busy, keep-alive running %v", n, keep)
	}
}
