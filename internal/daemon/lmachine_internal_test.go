package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// countingBox is a provider with one running box that counts the commands
// run on it.
type countingBox struct {
	cloud.Provider
	runs *atomic.Int32
}

func (b countingBox) Name() string { return "daytona" }
func (b countingBox) Get(_ context.Context, id string) (cloud.Machine, error) {
	return cloud.Machine{ID: id, Name: "zesty-orzo", State: cloud.Running}, nil
}
func (b countingBox) Run(context.Context, string, string, time.Duration) (cloud.Result, error) {
	b.runs.Add(1)
	return cloud.Result{}, nil
}

// A machine whose Install is done doesn't install again when its stages
// run after a failure: the runner picks up at Connect, and stops there.
func TestMachineStagesResumeAfterTheDoneOnes(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "lasagna.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{Store: db, StateDir: dir, Version: "dev"}
	var runs atomic.Int32
	oldProvider, oldBinary := newProvider, machineBinary
	newProvider = func(string, string) cloud.Provider { return countingBox{runs: &runs} }
	machineBinary = func() string { return "" }
	t.Cleanup(func() { newProvider, machineBinary = oldProvider, oldBinary })
	if err := s.keys().Save("daytona", "sample-key"); err != nil {
		t.Fatal(err)
	}

	m := newMachineRecord("zesty-orzo", 30, "")
	m.stage(api.StageInstall).State = api.StageDone
	m.stage(api.StageConnect).State = api.StageFailed
	s.saveBox("sb-1", boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m})

	s.runMachine("sb-1", false)

	if n := runs.Load(); n != 0 {
		t.Fatalf("the install ran again (%d commands)", n)
	}
	got := s.machineSetup("daytona", "sb-1")
	states := map[string]api.MachineStage{}
	for _, st := range got.Stages {
		states[st.Name] = st
	}
	if states[api.StageInstall].State != api.StageDone {
		t.Errorf("install = %+v", states[api.StageInstall])
	}
	if c := states[api.StageConnect]; c.State != api.StageFailed || !strings.Contains(c.Error, "test build") {
		t.Errorf("connect = %+v", c)
	}
	if states[api.StageSignIn].State != api.StagePending {
		t.Errorf("sign in ran past a failed connect: %+v", states[api.StageSignIn])
	}
}

// The tunnel's ssh asks for the box's socket to reach this daemon's node
// socket, and gives up rather than living on without the forward.
func TestForwardArgs(t *testing.T) {
	args := ForwardArgs("/tmp/cfg", "lasagna-box-x", "/home/u/.lasagna/main.sock", "/tmp/nodes.sock")
	if !slices.Contains(args, "/home/u/.lasagna/main.sock:/tmp/nodes.sock") || !slices.Contains(args, "ExitOnForwardFailure=yes") ||
		!slices.Contains(args, "ConnectTimeout=15") || !slices.Contains(args, "-N") || args[len(args)-1] != "lasagna-box-x" {
		t.Fatalf("args = %v", args)
	}
	if r := RelayArgs("/tmp/cfg", "lasagna-box-x"); r[len(r)-1] != cloud.RelayCommand || slices.Contains(r, "-R") ||
		!slices.Contains(r, "ConnectTimeout=15") {
		t.Fatalf("relay args = %v", r)
	}
}

type transportTestProvider struct {
	cloud.Provider
	name     string
	login    cloud.SSHLogin
	kick     chan<- struct{}
	cancel   context.CancelFunc
	gets     int
	sshCalls int
}

func (p *transportTestProvider) Name() string { return p.name }

func (p *transportTestProvider) Get(_ context.Context, id string) (cloud.Machine, error) {
	p.gets++
	if p.gets > 2 {
		return cloud.Machine{}, cloud.ErrNotFound
	}
	if p.cancel != nil {
		p.cancel()
	}
	p.kick <- struct{}{}
	return cloud.Machine{ID: id, State: cloud.Running}, nil
}

func (p *transportTestProvider) SSH(context.Context, string) (cloud.SSHLogin, error) {
	p.sshCalls++
	login := p.login
	login.Expires = time.Now().Add(time.Hour)
	return login, nil
}

func TestTransportRefreshOnReconnect(t *testing.T) {
	ssh := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\nexit 255\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(UseSSHProgram(ssh))

	for _, tc := range []struct {
		name           string
		provider       string
		proxy          string
		forward        bool
		stop           bool
		wantExtraLogin int
	}{
		{name: "AWS direct", provider: "aws", forward: true, wantExtraLogin: 1},
		{name: "AWS Session Manager", provider: "aws", proxy: "aws ssm start-session", forward: true},
		{name: "SSH host", provider: cloud.SSHProviderName, forward: true},
		{name: "Daytona relay", provider: "daytona"},
		{name: "intentional stop", provider: "aws", forward: true, stop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{StateDir: t.TempDir()}
			const id = "box-1"
			m := newMachineRecord("test-machine", 30, "")
			m.Home = "/home/test"
			s.saveBox(id, boxRecord{Provider: tc.provider, Role: api.RoleMachine, Machine: m})
			state := s.transportFor(id)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := &transportTestProvider{
				name: tc.provider,
				login: cloud.SSHLogin{Host: "192.0.2.1", Port: 22, User: "test", ProxyCommand: tc.proxy,
					ReverseForward: tc.forward},
				kick: state.kick,
			}
			if tc.stop {
				p.cancel = cancel
			}
			if err := s.refreshSSH(ctx, p, id); err != nil {
				t.Fatal(err)
			}
			initial := s.boxLogin(id)
			s.superviseTransport(ctx, p, id, state)
			if want := 1 + tc.wantExtraLogin; p.sshCalls != want {
				t.Fatalf("provider SSH calls = %d, want %d", p.sshCalls, want)
			}
			if got := s.boxLogin(id); tc.wantExtraLogin == 0 && got != initial {
				t.Errorf("cached login changed: got %+v, want %+v", got, initial)
			}
		})
	}
}

// A build-box flow saving the copy it read before the box became a
// machine keeps the machine's role and stages (it used to wipe them).
func TestSaveBoxKeepsTheMachine(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	stale := boxRecord{Provider: "daytona", Phase: api.PhaseCreating}
	s.saveBox("sb-1", stale)
	s.updateBox("sb-1", func(r *boxRecord) { r.Role, r.Machine = api.RoleMachine, newMachineRecord("zesty-orzo", 30, "") })
	stale.Phase = api.PhaseReady
	s.saveBox("sb-1", stale)
	if r, _ := s.boxRecord("sb-1"); !r.isMachine() || r.Phase != api.PhaseReady {
		t.Fatalf("record = %+v", r)
	}
}

// lifeBox records what the lifecycle loop asks of the provider.
type lifeBox struct {
	countingBox
	calls []string
}

func (b *lifeBox) Get(_ context.Context, id string) (cloud.Machine, error) {
	return cloud.Machine{ID: id, State: cloud.Running}, nil
}
func (b *lifeBox) Stop(context.Context, string) error {
	b.calls = append(b.calls, "stop")
	return nil
}
func (b *lifeBox) KeepAlive(context.Context, string) error {
	b.calls = append(b.calls, "keepalive")
	return nil
}
func (b *lifeBox) SetLifecycle(context.Context, string, int, int) error {
	b.calls = append(b.calls, "lifecycle")
	return nil
}

// The Mac's idle rule is for machines only: a build box keeps the
// provider's own idle stop and lifetime, untouched.
func TestLifecycleLeavesBuildBoxesAlone(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	box := &lifeBox{}
	old := newProvider
	newProvider = func(string, string) cloud.Provider { return box }
	t.Cleanup(func() { newProvider = old })
	if err := s.keys().Save("daytona", "sample-key"); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-48 * time.Hour)
	s.saveBox("build-1", boxRecord{Provider: "daytona", Phase: api.PhaseReady})
	s.lifeTick("build-1", time.Now())
	if len(box.calls) != 0 {
		t.Fatalf("build box: %v", box.calls)
	}
	m := newMachineRecord("zesty-orzo", 30, "")
	m.LastBusy = long.Unix()
	s.upsertBox("mach-1", func(r *boxRecord) { *r = boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m} })
	s.lifeTick("mach-1", time.Now())
	if !slices.Contains(box.calls, "stop") {
		t.Fatalf("idle machine: %v", box.calls)
	}
}

// While a machine sleeps the Mac watches its works' PRs: a change a
// workflow acts on wakes it, and nothing else does.
func TestAsleepMachineWakesForAWorkflow(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	if err := workflows.Save(s.rulesPath(), []api.Workflow{{ID: "r1", Name: "after a merge", On: true,
		Trigger: api.WorkflowTrigger{Kind: api.TriggerMerged}}}); err != nil {
		t.Fatal(err)
	}
	url := "https://github.com/example/api/pull/7"
	nodeWorksMu.Lock()
	s.nodeWorksLocked()["n1"] = &nodeWorks{name: "zesty-orzo", offline: true, works: []api.Work{{
		ID: "zesty-orzo:w-1a2b", Status: api.StatusIdle,
		Repos: []api.WorkRepo{{Name: "api", Branch: "fix", PRs: []api.PR{{Number: 7, State: "OPEN", URL: url}}}}}}}
	nodeWorksMu.Unlock()
	t.Cleanup(func() { nodeWorksMu.Lock(); delete(nodeWorksBy, s); nodeWorksMu.Unlock() })
	s.upsertBox("mach-1", func(r *boxRecord) {
		*r = boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: newMachineRecord("zesty-orzo", 30, "")}
	})
	s.markAsleep("mach-1", "zesty-orzo")
	rec, _ := s.boxRecord("mach-1")
	if !slices.Equal(rec.Machine.Resume, []string{"w-1a2b"}) {
		t.Fatalf("resume = %v", rec.Machine.Resume)
	}

	state := "OPEN"
	old := prState
	prState = func(string) (api.PR, error) { return api.PR{Number: 7, State: state, URL: url}, nil }
	t.Cleanup(func() { prState = old })
	if why := s.changedWhileAsleep(rec.Machine); why != "" {
		t.Fatalf("nothing changed, yet: %s", why)
	}
	state = "MERGED"
	if why := s.changedWhileAsleep(rec.Machine); !strings.Contains(why, "after a merge") {
		t.Fatalf("merged: %q", why)
	}
}

// A machine whose Claude isn't signed in sleeps once idle even though its
// works sit starting (at Claude's login); signed in, a starting work keeps
// it awake.
func TestStartingWorksBlockedOnSignInDontKeepAMachineAwake(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	box := &lifeBox{}
	old := newProvider
	newProvider = func(string, string) cloud.Provider { return box }
	t.Cleanup(func() { newProvider = old })
	if err := s.keys().Save("daytona", "sample-key"); err != nil {
		t.Fatal(err)
	}
	nodeWorksMu.Lock()
	s.nodeWorksLocked()["n1"] = &nodeWorks{name: "zesty-orzo", works: []api.Work{{ID: "zesty-orzo:w-1a2b", Status: api.StatusStarting}}}
	nodeWorksMu.Unlock()
	t.Cleanup(func() { nodeWorksMu.Lock(); delete(nodeWorksBy, s); nodeWorksMu.Unlock() })

	for _, c := range []struct {
		claude string
		sleeps bool
	}{{api.SignInDone, false}, {api.SignInNone, true}, {api.SignInFailed, true}} {
		box.calls = nil
		m := newMachineRecord("zesty-orzo", 30, "")
		m.LastBusy = time.Now().Add(-2 * time.Hour).Unix()
		m.SignIn.Claude.State = c.claude
		s.upsertBox("mach-1", func(r *boxRecord) { *r = boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m} })
		s.lifeTick("mach-1", time.Now())
		if got := slices.Contains(box.calls, "stop"); got != c.sleeps {
			t.Errorf("claude %s: stopped = %v (%v)", c.claude, got, box.calls)
		}
	}
}

// unreachableBox is a running box that ssh can't reach.
type unreachableBox struct{ countingBox }

func (unreachableBox) SSH(context.Context, string) (cloud.SSHLogin, error) {
	return cloud.SSHLogin{}, errors.New("connection timed out")
}

// A sign-in probe that can't reach the box says nothing: a machine
// signed in before stays signed in, and one that never was shows as
// still checking, not signed out.
func TestUnreachableSignInProbeKeepsWhatWasKnown(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	old := newProvider
	newProvider = func(string, string) cloud.Provider { return unreachableBox{} }
	t.Cleanup(func() { newProvider = old })
	if err := s.keys().Save("daytona", "sample-key"); err != nil {
		t.Fatal(err)
	}
	m := newMachineRecord("zesty-orzo", 30, "")
	m.stage(api.StageSignIn).State = api.StageDone
	m.SignIn.GitHub, m.SignIn.Claude = api.SignIn{State: api.SignInDone}, api.SignIn{State: api.SignInDone}
	s.saveBox("sb-1", boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m})
	if !s.machineSignedIn("sb-1") {
		t.Fatal("a signed-in machine went back to waiting on a failed probe")
	}
	rec, _ := s.boxRecord("sb-1")
	if in := rec.Machine.SignIn; in.Claude.State != api.SignInDone || in.GitHub.State != api.SignInDone {
		t.Fatalf("sign-ins = %+v", in)
	}

	s.updateMachine("sb-1", func(m *machineRecord) { m.stage(api.StageSignIn).State = api.StagePending })
	if s.machineSignedIn("sb-1") {
		t.Fatal("a never signed-in machine counted as signed in")
	}
	rec, _ = s.boxRecord("sb-1")
	if st := rec.Machine.stage(api.StageSignIn); st.State != api.StageRunning || st.Step != "checking the sign-ins" {
		t.Fatalf("sign in = %+v", st)
	}
}

// The sign-in probe trusts claude auth status only as far as the token
// works: a 401 from Claude's API is a refused token, not a sign-in.
func TestReadSignInProbe(t *testing.T) {
	ok := "GH:yes:dana\nCLAUDE:{\"loggedIn\":true,\"authMethod\":\"oauth_token\"}\nCLAUDE_CHECK:200\n"
	gh, cl := readSignInProbe(ok)
	if gh.State != api.SignInDone || gh.Account != "dana" || cl.State != api.SignInDone {
		t.Fatalf("good token: %+v %+v", gh, cl)
	}
	_, cl = readSignInProbe("GH:no\nCLAUDE:{\"loggedIn\":true}\nCLAUDE_CHECK:401\n")
	if cl.State != api.SignInFailed || cl.Error == "" {
		t.Fatalf("refused token: %+v", cl)
	}
	// No answer from the API (offline, timed out) isn't a refusal.
	_, cl = readSignInProbe("GH:no\nCLAUDE:{\"loggedIn\":true}\nCLAUDE_CHECK:000\n")
	if cl.State != api.SignInDone {
		t.Fatalf("unreachable: %+v", cl)
	}
	_, cl = readSignInProbe("GH:no\nCLAUDE:{\"loggedIn\":false}\n")
	if cl.State != api.SignInNone {
		t.Fatalf("signed out: %+v", cl)
	}
}

// A machine destroyed while its stages or sign-ins run stays gone: a late
// change neither brings its record back nor trips on its missing machine.
func TestDeletedMachineStaysGone(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "lasagna.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{Store: db, StateDir: dir}

	if s.updateMachine("sb-gone", func(m *machineRecord) { m.Asleep = true }) {
		t.Error("changed a machine with no record")
	}
	s.setStage("sb-gone", api.StageConnect, func(st *api.MachineStage) { st.State = api.StageRunning })
	if _, ok := s.boxRecord("sb-gone"); ok {
		t.Fatal("a late change brought the record back")
	}

	s.upsertBox("sb-box", func(r *boxRecord) { r.Provider = "daytona" })
	if s.updateMachine("sb-box", func(m *machineRecord) { m.Asleep = true }) {
		t.Error("changed the machine of a build box")
	}
	if rec, _ := s.boxRecord("sb-box"); rec.Machine != nil || rec.machine().Name != "" {
		t.Errorf("build box record = %+v", rec)
	}
}

// Claude's sign-in link is taken only from Claude's or Anthropic's hosts,
// whatever the box printed before it.
func TestClaudeSignInURL(t *testing.T) {
	out := "Visit https://claude.ai.example.net/oauth then\nhttps://evil.example/https://claude.ai/x\n" +
		"Browser didn't open? Use the url below to sign in:\nhttps://claude.ai/oauth/authorize?code=true&client_id=abc\n"
	if got := claudeSignInURL(out); got != "https://claude.ai/oauth/authorize?code=true&client_id=abc" {
		t.Fatalf("picked %q", got)
	}
	if got := claudeSignInURL("https://console.anthropic.com/oauth/authorize?x=1"); got == "" {
		t.Fatal("refused console.anthropic.com")
	}
	if got := claudeSignInURL("https://attacker.example/login"); got != "" {
		t.Fatalf("took %q", got)
	}
}

// A Claude token reaches the box's tmux server through a file only its
// user can read, never on a command line.
func TestTmuxEnvKeepsTheTokenOffTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	args, sourced := filepath.Join(dir, "args"), filepath.Join(dir, "sourced")
	fake := "#!/bin/sh\necho \"$@\" >> " + args + "\ncase \"$3\" in source-file) cat \"$4\" >> " + sourced + " ;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", tmuxEnv)
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "TMPDIR=" + dir}
	cmd.Stdin = strings.NewReader("CLAUDE_CODE_OAUTH_TOKEN=made-up-token-123\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	a, _ := os.ReadFile(args)
	s, _ := os.ReadFile(sourced)
	if strings.Contains(string(a), "made-up-token-123") || string(s) != "set-environment -g CLAUDE_CODE_OAUTH_TOKEN 'made-up-token-123'\n" {
		t.Fatalf("tmux was run with %q and read %q", a, s)
	}
}

func TestMachineAgentPersistedOnRetry(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "lasagna.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{Store: db, StateDir: dir}
	for _, agent := range []string{"", "claude", "muse", "codex"} {
		id := "machine-" + agent
		want := agent
		if want == "" {
			want = "claude"
		}
		s.upsertBox(id, func(r *boxRecord) {
			*r = boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: newMachineRecord(id, 30, agent)}
		})
		s.saveBox(id, boxRecord{Provider: "daytona", Phase: api.PhaseReady})
		got := s.machineSetup("daytona", id)
		if got.Agent != want || got.SignIn.Agent(want).State != api.SignInNone {
			t.Fatalf("agent %q: %+v", agent, got)
		}
		if err := s.checkMachineAgent(id, ""); err != nil {
			t.Errorf("retry with an old client: %v", err)
		}
		if err := s.checkMachineAgent(id, want); err != nil {
			t.Errorf("retry %s: %v", want, err)
		}
		other := "muse"
		if want == other {
			other = "codex"
		}
		if err := s.checkMachineAgent(id, other); err == nil {
			t.Errorf("silently switched from %s to %s", want, other)
		}
	}
}

func TestRejectUnsupportedMachineAgentBeforeProvisioning(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	for _, agent := range []string{"agy", "unrecognized", "codex; echo bad"} {
		for _, req := range []api.MakeMachine{{Provider: "ssh", Alias: "box"}, {Provider: "daytona", ID: "box"}, {Provider: "daytona", New: &api.NewMachine{}}} {
			req.Agent = agent
			if _, err := s.MakeMachine(context.Background(), req); err == nil || !strings.Contains(err.Error(), "claude, muse or codex") {
				t.Fatalf("invalid selection %q: %v", agent, err)
			}
		}
	}
}
