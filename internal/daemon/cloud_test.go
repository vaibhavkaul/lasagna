package daemon_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// fakeCloud is a provider in memory: one valid key, machines that run
// as soon as they're made, and commands that pass unless the machine is
// named "broken".
type fakeCloud struct {
	key string
	mu  *sync.Mutex
	ms  map[string]*cloud.Machine
	ran *[]string
	// polls counts each box's install polls: the first says it's still
	// going, the next that it ended. A box in hold stays installing until
	// the test lets it go.
	polls map[string]int
	hold  map[string]bool
}

func (f fakeCloud) Name() string                   { return "daytona" }
func (f fakeCloud) UnitPrices() (float64, float64) { return 0.05, 0.016 }
func (f fakeCloud) DiskPrice() (float64, int)      { return 0.0001, 5 }
func (f fakeCloud) Price(v, m, d int) float64      { return float64(v)*0.05 + float64(m)*0.016 }
func (f fakeCloud) Check(context.Context) (cloud.Account, error) {
	if f.key != "dtn_sample_123" {
		return cloud.Account{}, &cloud.APIError{Status: 401, Message: "Daytona: invalid API key"}
	}
	return cloud.Account{Name: "Sample Org / default", MaxVCPU: 16, MaxMemoryGiB: 32}, nil
}
func (f fakeCloud) Create(_ context.Context, s cloud.Spec) (cloud.Machine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.VCPU > 16 {
		return cloud.Machine{}, &cloud.APIError{Status: 400, Message: "Daytona: over the plan's CPU limit"}
	}
	id := "sb-" + s.Name
	m := &cloud.Machine{ID: id, Name: s.Name, State: cloud.Running, VCPU: s.VCPU, MemoryGiB: s.MemoryGiB,
		DiskGiB: s.DiskGiB, AutoStopMinutes: s.AutoStopMinutes, Labels: s.Labels, CreatedAt: time.Now(), StartedAt: time.Now()}
	f.ms[id] = m
	return *m, nil
}
func (f fakeCloud) Get(_ context.Context, id string) (cloud.Machine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if m := f.ms[id]; m != nil {
		return *m, nil
	}
	return cloud.Machine{}, cloud.ErrNotFound
}
func (f fakeCloud) List(context.Context) ([]cloud.Machine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []cloud.Machine
	for _, m := range f.ms {
		out = append(out, *m)
	}
	return out, nil
}
func (f fakeCloud) set(id, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ms[id] == nil {
		return cloud.ErrNotFound
	}
	f.ms[id].State = state
	return nil
}
func (f fakeCloud) Start(_ context.Context, id string) error {
	f.mu.Lock()
	*f.ran = append(*f.ran, "start "+id)
	f.mu.Unlock()
	return f.set(id, cloud.Running)
}
func (f fakeCloud) SSH(_ context.Context, id string) (cloud.SSHLogin, error) {
	return cloud.SSHLogin{Host: "ssh.example.test", Port: 2222, User: id + "#tok", Expires: time.Now().Add(time.Hour)}, nil
}
func (f fakeCloud) KeepAlive(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.ran = append(*f.ran, "keepalive "+id)
	return nil
}
func (f fakeCloud) Stop(_ context.Context, id string) error { return f.set(id, cloud.Stopped) }
func (f fakeCloud) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.ms, id)
	return nil
}
func (f fakeCloud) Run(_ context.Context, id, cmd string, _ time.Duration) (cloud.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	broken := strings.HasSuffix(id, "broken")
	switch {
	case strings.Contains(cmd, "| base64 -d"):
		// The install starting: keep the script it runs, as the box would.
		enc := cmd[strings.Index(cmd, "echo ")+5 : strings.Index(cmd, " | base64 -d")]
		script, _ := base64.StdEncoding.DecodeString(enc)
		*f.ran = append(*f.ran, string(script))
		f.polls[id] = 0
		return cloud.Result{Output: "started\n"}, nil
	case cmd == cloud.PollSetup:
		f.polls[id]++
		if f.polls[id] == 1 || f.hold[id] {
			return cloud.Result{Output: "STEP:2/5 installing mise\nEXIT:running\n"}, nil
		}
		if broken {
			return cloud.Result{Output: "STEP:1/5 installing base packages\nEXIT:100\n"}, nil
		}
		return cloud.Result{Output: "STEP:5/5 checking versions\nEXIT:0\n"}, nil
	case cmd == cloud.SetupLog:
		return cloud.Result{Output: "==> base packages\nE: Unable to locate package nope\n"}, nil
	case cmd == cloud.CheckSetup:
		return cloud.Result{Output: "node v22.1.0\npsql (PostgreSQL) 16.2\n"}, nil
	}
	*f.ran = append(*f.ran, cmd)
	return cloud.Result{}, nil
}

func waitPhase(t *testing.T, c *client.Client, name, phase string) api.CloudBox {
	t.Helper()
	last := "not listed"
	for i := 0; i < 300; i++ {
		list, err := c.Machines()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.Name == name && m.Cloud != nil {
				if m.Cloud.Phase == phase {
					return *m.Cloud
				}
				last = m.Cloud.State + "/" + m.Cloud.Phase + " " + m.Cloud.Error
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	files, _ := filepath.Glob(filepath.Join(stateDir[c.Base], "boxes", "*"))
	t.Fatalf("%s never reached %q (last: %s) records %v", name, phase, last, files)
	return api.CloudBox{}
}

// A key is checked before it's saved, saved readable by the person only
// and never sent back; a machine is made from the scan, gets its tools
// installed, shows in Machines with its price, and stops and goes; a failed
// install says why.
func TestCloudMachines(t *testing.T) {
	var mu sync.Mutex
	machines := map[string]*cloud.Machine{}
	var ran []string
	polls := map[string]int{}
	hold := map[string]bool{"sb-web-box": true}
	let := func(id string, held bool) {
		mu.Lock()
		hold[id] = held
		mu.Unlock()
	}
	defer daemon.UseProvider(func(_, key string) cloud.Provider {
		return fakeCloud{key: key, mu: &mu, ms: machines, ran: &ran, polls: polls, hold: hold}
	})()
	t.Setenv("DAYTONA_API_KEY", "")
	c, _ := start(t)
	dir := stateDir[c.Base]

	ps, err := c.Providers()
	if err != nil || len(ps) != 2 || ps[0].Name != "daytona" || ps[0].Configured || ps[0].KeyURL == "" ||
		ps[1].Name != "aws" || ps[1].Configured {
		t.Fatalf("providers before: %+v %v", ps, err)
	}
	if _, err := c.SetProviderKey("daytona", "wrong"); err == nil || !strings.Contains(err.Error(), "invalid API key") {
		t.Fatalf("a bad key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "providers", "daytona.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a key that didn't work was saved")
	}
	p, err := c.SetProviderKey("daytona", "dtn_sample_123")
	if err != nil || !p.Configured || !p.OK || p.Source != cloud.SourceFile || p.MaxVCPU != 16 {
		t.Fatalf("saved: %+v %v", p, err)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "dtn_sample_123") {
		t.Fatal("the key came back in the answer")
	}
	if info, err := os.Stat(filepath.Join(dir, "providers", "daytona.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", info, err)
	}

	web := filepath.Join(t.TempDir(), "web")
	os.MkdirAll(web, 0o755)
	os.WriteFile(filepath.Join(web, "package.json"), []byte(`{"engines":{"node":"22"}}`), 0o644)
	os.WriteFile(filepath.Join(web, "compose.yaml"), []byte("services:\n  db:\n    image: postgres:16\n"), 0o644)
	if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(web), Repos: []setup.Repo{{Name: "web", Path: web}}}); err != nil {
		t.Fatal(err)
	}
	scan, err := c.ScanRepos([]string{"web"})
	if err != nil || len(scan.Needs) != 3 || !api.WantsDocker(scan.Needs) || scan.VCPU != 4 {
		t.Fatalf("scan: %+v %v", scan, err)
	}

	box, err := c.NewMachine(api.NewMachine{Provider: "daytona", Name: "web-box", Repos: []string{"web"},
		Needs: scan.Needs, VCPU: scan.VCPU, MemoryGiB: scan.MemoryGiB, AutoStopMinutes: 45})
	if err != nil || box.ID != "sb-web-box" || box.PricePerHour == 0 {
		t.Fatalf("new machine: %+v %v", box, err)
	}
	// Creating, then installing with the step it's on, then ready with
	// what it installed, only once the install exited 0 and checked out.
	installing := waitPhase(t, c, "web-box", api.PhaseInstalling)
	if installing.State != api.CloudRunning {
		t.Fatalf("installing box: %+v", installing)
	}
	let("sb-web-box", false)
	got := waitPhase(t, c, "web-box", api.PhaseReady)
	if got.State != api.CloudRunning || got.VCPU != 4 || got.DiskGiB != cloud.DefaultDiskGiB || len(got.Repos) != 1 ||
		!strings.Contains(got.Versions, "node v22") {
		t.Fatalf("ready box: %+v", got)
	}
	mu.Lock()
	install := ran[0]
	mu.Unlock()
	if !strings.Contains(install, "mise use -g --yes node@22") || !strings.Contains(install, "postgresql") {
		t.Fatalf("install script:\n%s", install)
	}

	if _, err := c.NewMachine(api.NewMachine{Provider: "daytona", Name: "broken", VCPU: 2, MemoryGiB: 4}); err != nil {
		t.Fatal(err)
	}
	// No name: it gets a pasta one; a taken name is refused. Its disk is
	// billed while stopped, so a stopped price comes back too.
	named, err := c.NewMachine(api.NewMachine{Provider: "daytona", VCPU: 2, MemoryGiB: 4})
	if err != nil || named.StoppedPerHour <= 0 {
		t.Fatalf("unnamed machine: %+v %v", named, err)
	}
	if _, err := c.NewMachine(api.NewMachine{Provider: "daytona", Name: "Web Box", VCPU: 2, MemoryGiB: 4}); err == nil {
		t.Fatal("a second web-box was made")
	}
	failed := waitPhase(t, c, "broken", api.PhaseFailed)
	if !strings.Contains(failed.Error, "exit code 100") || !strings.Contains(failed.LogTail, "Unable to locate package") {
		t.Fatalf("failed box: %+v", failed)
	}

	// This Mac is a Lasagna machine; the box is a build box.
	list, err := c.Machines()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		want := api.KindLasagna
		if m.Cloud != nil {
			want = api.KindBuild
		}
		if m.Kind != want {
			t.Fatalf("%s is a %q machine, want %q", m.Name, m.Kind, want)
		}
	}

	// Re-run setup runs the install again, through the same phases.
	let("sb-web-box", true)
	if err := c.CloudMachine("daytona", "sb-web-box", "setup"); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c, "web-box", api.PhaseInstalling)
	let("sb-web-box", false)
	waitPhase(t, c, "web-box", api.PhaseReady)

	// Stop and Destroy return at once; the box shows the action as
	// pending until the provider's state settles, then it's stopped, or
	// gone from the list.
	if err := c.CloudMachine("daytona", "sb-web-box", "stop"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		b := boxNamed(t, c, "web-box")
		return b != nil && b.Pending == "" && b.State == api.CloudStopped
	}, "web-box stopped")
	if err := c.CloudMachine("daytona", "sb-web-box", "delete"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return boxNamed(t, c, "web-box") == nil }, "web-box gone")
	if _, err := os.Stat(filepath.Join(dir, "boxes", "sb-web-box.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a deleted machine's record stayed")
	}
	if p, err := c.RemoveProviderKey("daytona"); err != nil || p.Configured {
		t.Fatalf("remove: %+v %v", p, err)
	}
}

func boxNamed(t *testing.T, c *client.Client, name string) *api.CloudBox {
	t.Helper()
	list, err := c.Machines()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.Name == name && m.Cloud != nil {
			return m.Cloud
		}
	}
	return nil
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waited for %s", what)
}

// Capture provisioning at the provider boundary. Stop at the end of the
// upload so a test can never SSH to an actual machine.
type provisioningBox struct{ fakeCloud }

func (b provisioningBox) Run(ctx context.Context, id, cmd string, timeout time.Duration) (cloud.Result, error) {
	if strings.Contains(cmd, "| base64 -d") {
		_, _ = b.fakeCloud.Run(ctx, id, cmd, timeout)
		return cloud.Result{ExitCode: 1}, nil
	}
	return cloud.Result{}, errors.New("unexpected provider command")
}

func TestRemoteProvisioningSelection(t *testing.T) {
	var mu sync.Mutex
	var ran []string
	machines := map[string]*cloud.Machine{
		"existing": {ID: "existing", Name: "build-box", State: cloud.Running, Labels: map[string]string{cloud.Label: "1", cloud.LabelName: "build-box"}},
	}
	box := provisioningBox{fakeCloud{key: "dtn_sample_123", mu: &mu, ms: machines, ran: &ran, polls: map[string]int{}}}
	defer daemon.UseProvider(func(_, _ string) cloud.Provider { return box })()
	t.Setenv("DAYTONA_API_KEY", "dtn_sample_123")
	c, _ := start(t)
	if _, err := c.MakeMachine(api.MakeMachine{Provider: "daytona", Agent: "agy", New: &api.NewMachine{Name: "bad", VCPU: 2, MemoryGiB: 4}}); err == nil {
		t.Fatal("created an unsupported agent")
	}
	if len(machines) != 1 {
		t.Fatal("created a box before validating the agent")
	}
	for _, tc := range []struct {
		agent, want string
		convert     bool
	}{
		{"muse", "dev.meta.ai/install.sh", false},
		{"codex", "chatgpt.com/codex/install.sh", true},
		{"", "claude.ai/install.sh", false},
	} {
		req := api.MakeMachine{Provider: "daytona", Agent: tc.agent}
		if tc.convert {
			req.ID = "existing"
		} else {
			req.New = &api.NewMachine{Name: "new-box" + tc.agent, VCPU: 2, MemoryGiB: 4}
		}
		ms, err := c.MakeMachine(req)
		if err != nil {
			t.Fatal(err)
		}
		want := tc.agent
		if want == "" {
			want = "claude"
		}
		if ms.Agent != want {
			t.Fatalf("got %q, want %q", ms.Agent, want)
		}
		waitFor(t, func() bool {
			status, err := c.MachineSetup("daytona", ms.ID)
			return err == nil && status.Agent == want && len(status.Stages) > 0 && status.Stages[0].State == api.StageFailed
		}, "installer upload")
		mu.Lock()
		scripts := strings.Join(ran, "\n")
		ran = nil
		mu.Unlock()
		for _, installer := range []string{"claude.ai/install.sh", "dev.meta.ai/install.sh", "chatgpt.com/codex/install.sh"} {
			if strings.Contains(scripts, installer) != (installer == tc.want) {
				t.Errorf("wrong installer choice for %s: %s", want, installer)
			}
		}
	}
}
