package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/claudesetup"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Cloud Lasagna machines: a box at a provider, or any host in
// ~/.ssh/config, that agents run on. Its record (<home>/boxes/<id>.json)
// gets the role "machine" and the stages that bring it up: Install (the
// build box bootstrap plus tmux, gh, the chosen agent and Lasagna), Connect (its
// daemon, a tunnel or relay back to this one, and a join), Sign in and
// Check. Each stage is safe to run again; the runner goes
// through them in order and stops at the first that needs the person.

// machineRecord is a Lasagna machine's part of its box record.
type machineRecord struct {
	ApplySecurityUpdates bool     `json:"apply_security_updates,omitempty"`
	Agents               []string `json:"agents,omitempty"`
	DeveloperTools       []string `json:"developer_tools"`
	InstalledAgents      []string `json:"installed_agents"`
	Agent                string   `json:"agent,omitempty"`
	Name                 string   `json:"name"`
	// Alias is an SSH host's alias in ~/.ssh/config.
	Alias string `json:"alias,omitempty"`
	// Home is the box user's home folder, where its end of the tunnel is.
	Home         string             `json:"home,omitempty"`
	Stages       []api.MachineStage `json:"stages"`
	SleepMinutes int                `json:"sleep_minutes"`
	Transport    string             `json:"transport,omitempty"`
	Systemd      bool               `json:"systemd,omitempty"`
	NodeID       string             `json:"node_id,omitempty"`
	LastBusy     int64              `json:"last_busy,omitempty"`
	Asleep       bool               `json:"asleep,omitempty"`
	// WokeAt is when it last woke (Unix seconds).
	WokeAt int64              `json:"woke_at,omitempty"`
	Checks []api.MachineCheck `json:"checks,omitempty"`
	// SignIn is the sign-ins as last seen on the box.
	SignIn api.MachineSignIns `json:"signin"`
	// LifecycleAt is when the provider's lifetime countdown was last
	// restarted (Unix seconds).
	LifecycleAt int64 `json:"lifecycle_at,omitempty"`
	// Resume are the works (the node's own ids) whose agents were alive
	// when it went to sleep: their agents are started again once it's
	// back, as Enter on a work does.
	Resume []string `json:"resume,omitempty"`
	// Seen is each of its works' PR states when it went to sleep, which
	// the Mac watches while it sleeps.
	Seen map[string]workflows.Snapshot `json:"seen,omitempty"`
}

// Hooks for tests and the end-to-end run.
var (
	// machineBinary is a Linux lasagna to upload when this daemon isn't a
	// release (a development build): install.sh can only fetch releases.
	machineBinary = func() string { return os.Getenv("LASAGNA_MACHINE_BINARY") }
	// machineStepTimeout bounds one ssh command of a stage.
	machineStepTimeout = 5 * time.Minute
	// connectWait bounds waiting for the joined daemon to connect.
	connectWait = 90 * time.Second
)

// machineMu serializes changes to machine records: the stage runner, the
// sign-ins, the lifecycle loop and the handlers all write them.
var machineMu sync.Mutex

// updateBox changes a box's record under machineMu and saves it. A box
// whose record is gone (it was deleted meanwhile) is left gone.
func (s *Server) updateBox(id string, f func(r *boxRecord)) bool {
	machineMu.Lock()
	defer machineMu.Unlock()
	rec, ok := s.boxRecord(id)
	if !ok {
		return false
	}
	f(&rec)
	s.writeBox(id, rec)
	return true
}

// updateMachine changes the machine part of a box's record, if the box is
// still there and still a machine.
func (s *Server) updateMachine(id string, f func(m *machineRecord)) bool {
	changed := false
	s.updateBox(id, func(r *boxRecord) {
		if r.Machine != nil {
			f(r.Machine)
			changed = true
		}
	})
	return changed
}

// upsertBox is updateBox for a box that may have no record yet: one being
// made, or adopted as a machine.
func (s *Server) upsertBox(id string, f func(r *boxRecord)) {
	machineMu.Lock()
	defer machineMu.Unlock()
	rec, _ := s.boxRecord(id)
	f(&rec)
	s.writeBox(id, rec)
}

func (r boxRecord) isMachine() bool { return r.Role == api.RoleMachine && r.Machine != nil }

// machine is the record's machine part, empty when it has none (the box
// was deleted, or stopped being a machine, while a caller waited).
func (r boxRecord) machine() machineRecord {
	if r.Machine == nil {
		return machineRecord{}
	}
	return *r.Machine
}

// stage finds a stage in a machine record, adding the missing ones.
func (m *machineRecord) stage(name string) *api.MachineStage {
	for i := range m.Stages {
		if m.Stages[i].Name == name {
			return &m.Stages[i]
		}
	}
	m.Stages = append(m.Stages, api.MachineStage{Name: name, State: api.StagePending})
	return &m.Stages[len(m.Stages)-1]
}

func (m machineRecord) agent() string {
	if m.Agent == "" {
		return "claude"
	}
	return m.Agent
}

func newMachineRecord(name string, sleep int, agent string) *machineRecord {
	m := &machineRecord{Name: name, SleepMinutes: sleep, Agent: agent}
	for _, st := range api.MachineStages {
		m.stage(st)
	}
	return m
}

// setStage changes one stage of a machine and saves it.
func (s *Server) setStage(id, name string, f func(st *api.MachineStage)) {
	s.updateBox(id, func(r *boxRecord) {
		if r.Machine == nil {
			return
		}
		st := r.Machine.stage(name)
		wasDone := st.State == api.StageDone
		f(st)
		if wasDone && st.State == api.StageRunning {
			// Run again on a machine that's up (Connect and Check run on
			// every pass): it shows as done until a real result comes.
			st.State = api.StageDone
		}
		switch st.State {
		case api.StageRunning:
			if st.Started == 0 || st.Ended != 0 {
				st.Started, st.Ended = time.Now().Unix(), 0
			}
		case api.StageDone, api.StageFailed:
			st.Ended = time.Now().Unix()
			if st.State == api.StageDone {
				st.Error, st.LogTail = "", ""
			}
		}
		// The box's own fields show the current stage, as a build box's
		// install shows its step.
		if st.State == api.StageRunning && st.Step != "" {
			r.Step = st.Step
		} else if st.State != api.StageRunning {
			r.Step = ""
		}
	})
}

// ---- providers ----

// sshHosts is the SSH host provider over the machine records.
func (s *Server) sshHosts() *cloud.SSHHost {
	return &cloud.SSHHost{Program: sshProgram, KnownHostsFile: boxsync.KnownHostsPath(s.StateDir), Hosts: func() map[string]string {
		out := map[string]string{}
		for _, id := range s.boxIDs() {
			if rec, ok := s.boxRecord(id); ok && rec.Provider == cloud.SSHProviderName && rec.Machine != nil {
				out[id] = rec.Machine.Alias
			}
		}
		return out
	}}
}

// boxIDs is every box Lasagna keeps a record of.
func (s *Server) boxIDs() []string {
	entries, _ := os.ReadDir(filepath.Join(s.StateDir, "boxes"))
	var out []string
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".json") {
			out = append(out, strings.TrimSuffix(n, ".json"))
		}
	}
	sort.Strings(out)
	return out
}

// machineProvider is a box's provider: a cloud one by its key, or the SSH
// hosts.
func (s *Server) machineProvider(name string) cloud.Provider {
	if name == cloud.SSHProviderName {
		return s.sshHosts()
	}
	return s.provider(name)
}

// ---- making a machine ----

// Resolve this once at creation so retries retain the original image policy.
func securityUpdatesForNewMachine(p cloud.Provider, enabled *bool) bool {
	a, ok := p.(*cloud.AWS)
	return ok && a.AMI == "" && a.SSHUser == "" && (enabled == nil || *enabled)
}

// MakeMachine makes a box a Lasagna machine: one of Lasagna's build boxes
// (it keeps building for its works), another box in the provider's account
// (adopted: Lasagna's labels are added), a new box, or a host from
// ~/.ssh/config. The stages run in the background; GET .../machine follows
// them.
func (s *Server) MakeMachine(ctx context.Context, req api.MakeMachine) (api.MachineSetup, error) {
	// Reject unsupported selections before allocating a box or pinning a key.
	if api.MachineAgentName(req.Agent) == "" {
		return api.MachineSetup{}, badRequest("choose claude, muse or codex for remote setup")
	}
	if err := validateMachineOptions(req); err != nil {
		return api.MachineSetup{}, err
	}
	sleep := req.SleepMinutes
	if sleep <= 0 {
		sleep = api.DefaultSleepMinutes
	}
	if req.Provider == cloud.SSHProviderName {
		return s.addSSHMachine(ctx, req)
	}
	p := s.provider(req.Provider)
	if p == nil {
		return api.MachineSetup{}, badRequest(req.Provider + " isn't set up: add its API key in Settings > Providers")
	}
	if req.New != nil {
		n := *req.New
		n.Provider = req.Provider
		machine := configuredMachine("", sleep, req)
		machine.ApplySecurityUpdates = securityUpdatesForNewMachine(p, req.ApplySecurityUpdates)
		box, err := s.newBox(ctx, n, machine)
		if err != nil {
			return api.MachineSetup{}, err
		}
		s.markMachine(p, box.ID, "", sleep, req.Agent, true)
		return s.machineSetup(req.Provider, box.ID), nil
	}
	if req.ID == "" {
		return api.MachineSetup{}, badRequest("which box? give its id, an SSH host alias, or a new box")
	}
	if err := s.checkMachineAgent(req.ID, req.Agent); err != nil {
		return api.MachineSetup{}, err
	}
	m, err := p.Get(ctx, req.ID)
	if err != nil {
		return api.MachineSetup{}, err
	}
	if m.Ephemeral {
		return api.MachineSetup{}, badRequest("that box loses its disk when it stops, so it can't sleep and wake as a Lasagna machine: make a persistent one")
	}
	name := cloud.CleanName(m.Name)
	if m.Labels[cloud.Label] == "" {
		// Adopted: it gets Lasagna's labels, and a name no other machine has.
		taken := s.takenNames(ctx)
		if name == "" || taken[name] {
			name = cloud.PastaName(taken, nil)
		}
		l, ok := p.(cloud.Labeler)
		if !ok {
			return api.MachineSetup{}, badRequest(req.Provider + " can't label a box, so Lasagna can't adopt one")
		}
		labels := map[string]string{}
		for k, v := range m.Labels {
			labels[k] = v
		}
		labels[cloud.Label], labels[cloud.LabelName], labels[cloud.LabelRole] = "1", name, cloud.RoleMachine
		if err := l.SetLabels(ctx, req.ID, labels); err != nil {
			return api.MachineSetup{}, fmt.Errorf("labelling it: %w", err)
		}
	} else if l, ok := p.(cloud.Labeler); ok && m.Labels[cloud.LabelRole] != cloud.RoleMachine {
		labels := map[string]string{}
		for k, v := range m.Labels {
			labels[k] = v
		}
		labels[cloud.LabelRole] = cloud.RoleMachine
		_ = l.SetLabels(ctx, req.ID, labels)
	}
	if name == "" {
		name = cloud.CleanName(req.ID)
	}
	s.markMachine(p, req.ID, name, sleep, req.Agent, false)
	return s.machineSetup(req.Provider, req.ID), nil
}

// Retrying setup must not change the installer or sign-in on an existing machine.
func (s *Server) checkMachineAgent(id, agent string) error {
	if rec, ok := s.boxRecord(id); ok && rec.Machine != nil && agent != "" && rec.Machine.agent() != agent {
		return badRequestf("this machine is already set up for %s", api.MachineAgentName(rec.Machine.agent()))
	}
	return nil
}

// markMachine gives a box the machine role (once) and starts its stages.
func (s *Server) markMachine(p cloud.Provider, id, name string, sleep int, agent string, newlyCreated bool) {
	s.upsertBox(id, func(r *boxRecord) {
		r.Provider = p.Name()
		r.Role = api.RoleMachine
		if r.Machine == nil {
			r.Machine = newMachineRecord(name, sleep, agent)
		}
		r.Machine.LastBusy = time.Now().Unix()
	})
	if lc, ok := p.(cloud.Lifecycle); ok {
		// The Mac decides when it sleeps; the provider's idle stop is only
		// a backstop for a Mac that went away.
		ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
		_ = lc.SetLifecycle(ctx, id, machineBackstopMinutes, machineLifetime)
		cancel()
	}
	s.kickMachineForBoot(id, newlyCreated)
}

// sshConfigAlias checks alias is a host in ~/.ssh/config.
func (s *Server) sshConfigAlias(alias string) (string, error) {
	alias = strings.TrimSpace(alias)
	for _, a := range cloud.SSHConfigHosts(s.sshHosts().HostsPath()) {
		if a == alias {
			return alias, nil
		}
	}
	return "", badRequestf("no host %q in ~/.ssh/config", alias)
}

// SSHHostKey fetches the key an SSH host shows now, for the person to
// check its fingerprint before the host is added. Nothing is pinned.
func (s *Server) SSHHostKey(ctx context.Context, alias string) (api.SSHHostKey, error) {
	alias, err := s.sshConfigAlias(alias)
	if err != nil {
		return api.SSHHostKey{}, err
	}
	h := s.sshHosts()
	l, err := h.Resolve(ctx, alias)
	if err != nil {
		return api.SSHHostKey{}, err
	}
	key, err := h.ProbeHostKey(ctx, alias)
	if err != nil {
		return api.SSHHostKey{}, badRequest(err.Error())
	}
	fp, err := hostkeys.Fingerprint(key)
	if err != nil {
		return api.SSHHostKey{}, err
	}
	out := api.SSHHostKey{Alias: alias, Key: key, Type: strings.Fields(key)[0], Fingerprint: fp}
	for _, k := range hostkeys.Keys(h.KnownHostsFile, cloud.HostKeyName(l)) {
		if k == key {
			out.Pinned = true
		}
	}
	out.Changed = !out.Pinned && hostkeys.Has(h.KnownHostsFile, cloud.HostKeyName(l))
	return out, nil
}

// addSSHMachine adds a host from ~/.ssh/config as a Lasagna machine. Its
// host key is the one the person confirmed (hostKey), pinned in Lasagna's
// known_hosts before anything connects; a host whose key Lasagna already
// pins may leave hostKey empty to keep it.
func (s *Server) addSSHMachine(ctx context.Context, req api.MakeMachine) (api.MachineSetup, error) {
	alias, hostKey, agent := req.Alias, req.HostKey, req.Agent
	alias, err := s.sshConfigAlias(alias)
	if err != nil {
		return api.MachineSetup{}, err
	}
	id := cloud.SSHHostID(alias)
	if err := s.checkMachineAgent(id, agent); err != nil {
		return api.MachineSetup{}, err
	}
	name := cloud.CleanName(alias)
	if rec, ok := s.boxRecord(id); !ok || rec.Machine == nil {
		if s.takenNames(ctx)[name] {
			return api.MachineSetup{}, badRequestf("a machine is already called %s", name)
		}
	}
	h := s.sshHosts()
	l, err := h.Resolve(ctx, alias)
	if err != nil {
		return api.MachineSetup{}, err
	}
	keyName := cloud.HostKeyName(l)
	if hostKey != "" {
		if _, err := hostkeys.Parse(hostKey); err != nil {
			return api.MachineSetup{}, badRequest("the host key: " + err.Error())
		}
		if err := hostkeys.Pin(h.KnownHostsFile, keyName, hostKey); err != nil {
			return api.MachineSetup{}, err
		}
	} else if !hostkeys.Has(h.KnownHostsFile, keyName) {
		return api.MachineSetup{}, badRequestf("confirm %s's host key first: Lasagna pins it before connecting", alias)
	}
	s.upsertBox(id, func(r *boxRecord) {
		r.Provider, r.Role = cloud.SSHProviderName, api.RoleMachine
		if r.Machine == nil {
			r.Machine = configuredMachine(name, 0, req)
		}
		r.Machine.Alias = alias
	})
	s.kickMachine(id)
	return s.machineSetup(cloud.SSHProviderName, id), nil
}

// ---- the stage runner ----

type machineRuns struct {
	mu      sync.Mutex
	running map[string]bool
	again   map[string]bool
}

var machineRunStates sync.Map // *Server -> *machineRuns

func (s *Server) machineRuns() *machineRuns {
	v, _ := machineRunStates.LoadOrStore(s, &machineRuns{running: map[string]bool{}, again: map[string]bool{}})
	return v.(*machineRuns)
}

// kickMachine runs a machine's stages in the background, once at a time;
// a kick while they run makes them run again after.
func (s *Server) kickMachine(id string) {
	s.kickMachineForBoot(id, false)
}

func (s *Server) kickMachineForBoot(id string, newlyCreated bool) {
	mr := s.machineRuns()
	mr.mu.Lock()
	if mr.running[id] {
		mr.again[id] = true
		mr.mu.Unlock()
		return
	}
	mr.running[id] = true
	mr.mu.Unlock()
	go func() {
		for {
			s.runMachine(id, newlyCreated)
			newlyCreated = false
			mr.mu.Lock()
			if !mr.again[id] {
				delete(mr.running, id)
				mr.mu.Unlock()
				return
			}
			delete(mr.again, id)
			mr.mu.Unlock()
		}
	}()
}

func (s *Server) machineRunning(id string) bool {
	mr := s.machineRuns()
	mr.mu.Lock()
	defer mr.mu.Unlock()
	return mr.running[id]
}

// runMachine goes through a machine's stages in order, running each that
// isn't done, and stops at the first that fails or needs the person.
func (s *Server) runMachine(id string, newlyCreated bool) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return
	}
	p := s.machineProvider(rec.Provider)
	if p == nil || rec.Machine.Asleep {
		// An asleep machine's stages run again once something wakes it.
		return
	}
	if err := s.waitRunning(p, id, newlyCreated); err != nil {
		s.setStage(id, api.StageInstall, func(st *api.MachineStage) {
			st.State, st.Error = api.StageFailed, err.Error()
		})
		return
	}
	for _, name := range api.MachineStages {
		// Destroy can remove the record between stages.
		if rec, ok = s.boxRecord(id); !ok || !rec.isMachine() {
			return
		}
		st := *rec.Machine.stage(name)
		var err error
		switch name {
		case api.StageInstall:
			if st.State != api.StageDone {
				err = s.machineInstall(p, id)
			}
		case api.StageConnect:
			// Always: it's cheap when all is up, and it brings a woken or
			// restarted machine back.
			err = s.machineConnect(p, id)
		case api.StageSignIn:
			if !s.machineSignedIn(id) {
				return
			}
		case api.StageCheck:
			err = s.machineCheck(id)
		}
		if err != nil {
			return
		}
	}
}

// waitRunning waits for a box to run (a new one booting); a stopped one is
// woken.
func (s *Server) waitRunning(p cloud.Provider, id string, newlyCreated bool) error {
	deadline := time.Now().Add(bootTimeout)
	get := bootLookup(p, id, newlyCreated)
	for {
		m, err := get()
		switch {
		case err == nil && m.State == cloud.Running:
			return nil
		case err == nil && (m.State == cloud.Stopped || m.State == cloud.Stopping):
			ctx, cancel := context.WithTimeout(context.Background(), wakeTimeout+time.Minute)
			err := s.wakeBox(ctx, p, id, true)
			cancel()
			return err
		case err == nil && m.State == cloud.Failed:
			return errors.New("the provider says it failed: " + m.Error)
		case errors.Is(err, cloud.ErrNotFound):
			return err
		case time.Now().After(deadline):
			return fmt.Errorf("it didn't start within %s", bootTimeout)
		}
		time.Sleep(pollEvery)
	}
}

// failStage records a stage's failure and returns it as an error.
func (s *Server) failStage(id, name string, err error, logTail string) error {
	s.setStage(id, name, func(st *api.MachineStage) {
		st.State, st.Error, st.LogTail, st.Step = api.StageFailed, err.Error(), logTail, ""
	})
	return err
}

// machineInstall runs the machine's first-boot install through the
// provider (Daytona's toolbox, or ssh for an SSH host): the build box
// bootstrap with a Lasagna machine's steps added.
// installPoll is PollSetup, first saying whether the install still runs
// ("ALIVE:1"), looked at before its exit file so an install ending
// between the two isn't taken for a lost one.
// The pattern's [h] keeps pgrep from matching the shell running this.
const installPoll = `if pgrep -f "bash ` + cloud.SetupDir + `/setup.s[h]" >/dev/null; then echo ALIVE:1; else echo ALIVE:0; fi; ` + cloud.PollSetup

func (s *Server) machineInstall(p cloud.Provider, id string) error {
	rec, _ := s.boxRecord(id)
	s.setStage(id, api.StageInstall, func(st *api.MachineStage) {
		st.State, st.Step, st.Error, st.LogTail = api.StageRunning, "starting", "", ""
	})
	claudeV := ""
	selected := rec.machine().selectedAgents()
	if slices.Contains(selected, "claude") {
		if ci := s.claudeInstall(); ci != nil {
			claudeV, _, _ = strings.Cut(strings.TrimSpace(ci.Version), " ")
		}
	}
	bootstrap := cloud.MachineBootstrap
	if rec.Machine.ApplySecurityUpdates {
		bootstrap = cloud.MachineBootstrapWithSecurity
	}
	script := bootstrap(rec.Needs, s.Version, claudeV, selected, rec.Machine.DeveloperTools)
	run := func(cmd string, t time.Duration) (cloud.Result, error) {
		ctx, cancel := context.WithTimeout(context.Background(), t+30*time.Second)
		defer cancel()
		return p.Run(ctx, id, cmd, t)
	}
	logTail := func() string {
		if r, err := run(cloud.SetupLog, time.Minute); err == nil {
			return tail(r.Output, 40)
		}
		return ""
	}
	res, err := run(cloud.StartSetup(script), 2*time.Minute)
	if err != nil {
		return s.failStage(id, api.StageInstall, fmt.Errorf("the install couldn't start: %w", err), "")
	}
	if res.ExitCode != 0 {
		return s.failStage(id, api.StageInstall, fmt.Errorf("the install couldn't start (exit code %d)", res.ExitCode), tail(res.Output, 40))
	}
	deadline := time.Now().Add(installTimeout)
	last := ""
	for {
		time.Sleep(pollEvery)
		res, err := run(installPoll, time.Minute)
		if err != nil {
			if time.Now().After(deadline) {
				return s.failStage(id, api.StageInstall, fmt.Errorf("lost touch with the install: %w", err), "")
			}
			continue
		}
		st := cloud.ParseSetup(res.Output)
		if st.Step != "" && st.Step != last {
			last = st.Step
			s.setStage(id, api.StageInstall, func(ms *api.MachineStage) { ms.Step = st.Step })
		}
		if !st.Done {
			if strings.Contains(res.Output, "ALIVE:0") {
				// The box restarted (put to sleep, say) mid-install.
				return s.failStage(id, api.StageInstall, errors.New("the install stopped before it finished: run it again"), logTail())
			}
			if time.Now().After(deadline) {
				return s.failStage(id, api.StageInstall, fmt.Errorf("the install didn't finish within %s", installTimeout), logTail())
			}
			continue
		}
		if st.ExitCode != 0 {
			return s.failStage(id, api.StageInstall, fmt.Errorf("the install stopped with exit code %d", st.ExitCode), logTail())
		}
		chk, err := run(cloud.CheckSetup, time.Minute)
		if err != nil || chk.ExitCode != 0 {
			return s.failStage(id, api.StageInstall, errors.New("the install ended but its ready marker isn't there"), logTail())
		}
		versions := strings.TrimSpace(chk.Output)
		s.updateBox(id, func(r *boxRecord) {
			if r.Machine != nil {
				r.Machine.InstalledAgents = selected
			}
			// It's a build box's install too.
			r.Phase, r.Verified, r.Versions, r.Error, r.LogTail = api.PhaseReady, true, versions, "", ""
		})
		s.setStage(id, api.StageInstall, func(ms *api.MachineStage) {
			ms.State, ms.Step, ms.Detail = api.StageDone, "", oneLine(versions)
		})
		return nil
	}
}

func oneLine(s string) string {
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, " · ")
}

// ---- ssh to a machine ----

// machineEnv puts the box's tool folders on PATH for a command run over
// ssh, which reads no profile.
const machineEnv = `export PATH="$HOME/.local/bin:$HOME/.local/share/mise/shims:$PATH"; `

// boxSSH runs a command on a box over Lasagna's ssh config (refreshing the
// box's login first), with stdin when given. A non-zero exit is an error
// carrying the end of its output.
func (s *Server) boxSSH(ctx context.Context, p cloud.Provider, id, command string, stdin io.Reader) (string, error) {
	if err := s.refreshSSH(ctx, p, id); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, machineStepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, sshProgram, sshArgs(boxsync.ConfigPath(s.StateDir), boxsync.Alias(id), machineEnv+command)...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		if hk := hostkeys.Check(out.String()); hk != nil {
			return out.String(), hk
		}
		return out.String(), fmt.Errorf("%w: %s", err, tail(strings.TrimSpace(out.String()), 8))
	}
	return out.String(), nil
}

// ---- connect ----

// machineConnect makes sure the box's Lasagna runs and is joined to this
// daemon through a tunnel or relay: the binary (uploaded when this daemon
// is a development build), its config, its daemon (a systemd unit where
// there is one), the transport, and the join.
func (s *Server) machineConnect(p cloud.Provider, id string) error {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return badRequest("it isn't a Lasagna machine any more")
	}
	name := rec.Machine.Name
	step := func(what string) {
		s.setStage(id, api.StageConnect, func(st *api.MachineStage) { st.State, st.Step, st.Error = api.StageRunning, what, "" })
	}
	ctx := context.Background()
	if n, on := s.machineNode(name); on && s.transportUp(id) && !n.Legacy {
		s.setStage(id, api.StageConnect, func(st *api.MachineStage) {
			st.State, st.Step, st.Detail = api.StageDone, "", "joined as "+n.Name+" over "+rec.Machine.Transport
		})
		return nil
	}
	// A machine that joined before node connections were encrypted moves
	// over: its daemon restarts on the binary checked below, and it joins
	// again over TLS.
	old, err := s.Store.FindNode(name)
	legacy := err == nil && old.Legacy
	step("checking Lasagna on it")
	if err := s.ensureBinary(ctx, p, id); err != nil {
		return s.failStage(id, api.StageConnect, err, "")
	}
	if _, err := s.boxSSH(ctx, p, id, cloud.MachineSetupScript(rec.Machine.agent()), nil); err != nil {
		return s.failStage(id, api.StageConnect, fmt.Errorf("setting up Lasagna on it: %w", err), "")
	}
	// Claude Code's first-run questions (theme, trust) would stop every
	// agent's pane until someone answered them in a terminal.
	if rec.Machine.hasAgent("claude") {
		if err := s.skipClaudeOnboarding(ctx, p, id); err != nil {
			return s.failStage(id, api.StageConnect, fmt.Errorf("setting up Claude Code on it: %w", err), "")
		}
	}
	step("starting its daemon")
	out, err := s.boxSSH(ctx, p, id, cloud.DaemonScript(legacy), nil)
	systemd, running := cloud.ParseDaemon(out)
	if err != nil || !running {
		return s.failStage(id, api.StageConnect, errors.New("its daemon didn't start"), tail(out, 20))
	}
	step("opening the way back to this Mac")
	login := s.boxLogin(id)
	transport := api.TransportRelay
	if login.ReverseForward {
		transport = api.TransportForward
	}
	s.updateMachine(id, func(m *machineRecord) { m.Systemd, m.Transport = systemd, transport })
	if err := s.startTransport(p, id, 60*time.Second); err != nil {
		return s.failStage(id, api.StageConnect, err, "")
	}
	if n, on := s.machineNode(name); !on || n.Legacy {
		step("joining this Mac")
		code, err := s.newInvite(name, false)
		if err != nil {
			return s.failStage(id, api.StageConnect, err, "")
		}
		// The invite goes on stdin: never in the box's process list.
		if out, err := s.boxSSH(ctx, p, id, cloud.JoinCommand(name), strings.NewReader(code+"\n")); err != nil {
			return s.failStage(id, api.StageConnect, errors.New("lasagna join failed"), tail(out, 20))
		}
		deadline := time.Now().Add(connectWait)
		for {
			if n, on := s.machineNode(name); on && !n.Legacy {
				break
			}
			if time.Now().After(deadline) {
				return s.failStage(id, api.StageConnect, fmt.Errorf("it joined but didn't connect within %s", connectWait), s.transportError(id))
			}
			time.Sleep(time.Second)
		}
	}
	n, _ := s.machineNode(name)
	s.updateMachine(id, func(m *machineRecord) { m.NodeID = n.ID })
	s.setStage(id, api.StageConnect, func(st *api.MachineStage) {
		st.State, st.Step, st.Detail = api.StageDone, "", "joined as "+name+" over "+transport
	})
	return nil
}

// machineNode is the joined node a machine is, by name, and whether it's
// connected.
func (s *Server) machineNode(name string) (api.Node, bool) {
	n, err := s.Store.FindNode(name)
	if err != nil {
		return api.Node{}, false
	}
	h := s.hub()
	h.mu.Lock()
	_, on := h.conns[n.ID]
	h.mu.Unlock()
	return n, on
}

// boxLogin is a box's ssh login as last minted.
func (s *Server) boxLogin(id string) cloud.SSHLogin {
	b := s.box(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.login
}

// ensureBinary makes sure the box has this daemon's lasagna. A release is
// installed (by the bootstrap, or here when this Mac moved to another
// one); a test build is uploaded when the box's copy differs, from
// LASAGNA_MACHINE_BINARY or else <state>/machine-bin/lasagna-linux-<arch>
// (Linux builds of the same source).
func (s *Server) ensureBinary(ctx context.Context, p cloud.Provider, id string) error {
	if cloud.IsRelease(s.Version) {
		out, err := s.boxSSH(ctx, p, id, cloud.LasagnaInstallScript(s.Version), nil)
		if err != nil || !strings.Contains(out, s.Version) {
			return fmt.Errorf("lasagna %s isn't on it (re-run the install): %s", s.Version, strings.TrimSpace(out))
		}
		return nil
	}
	path := machineBinary()
	dir := filepath.Join(s.StateDir, "machine-bin")
	if ents, _ := os.ReadDir(dir); path == "" && len(ents) > 0 {
		arch, _ := s.boxSSH(ctx, p, id, "uname -m", nil)
		goarch := map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[strings.TrimSpace(arch)]
		name := filepath.Join(dir, "lasagna-linux-"+goarch)
		if _, err := os.Stat(name); goarch != "" && err == nil {
			path = name
		}
	}
	if path == "" {
		return fmt.Errorf("this Mac runs a test build of Lasagna (%s), which isn't on GitHub: put a Linux build of it in %s, or set LASAGNA_MACHINE_BINARY", s.Version, dir)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	want := hex.EncodeToString(sum[:])
	out, _ := s.boxSSH(ctx, p, id, "sha256sum "+cloud.LasagnaBin+" 2>/dev/null", nil)
	if strings.HasPrefix(strings.TrimSpace(out), want) {
		return nil
	}
	_, err = s.boxSSH(ctx, p, id, `mkdir -p "$HOME/.local/bin" && cat > "$HOME/.local/bin/.lasagna.new" && chmod +x "$HOME/.local/bin/.lasagna.new" && mv "$HOME/.local/bin/.lasagna.new" `+cloud.LasagnaBin, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("uploading lasagna: %w", err)
	}
	return nil
}

// ---- the machine's state for the app ----

// machineSetup is a machine's MachineSetup.
func (s *Server) machineSetup(provider, id string) api.MachineSetup {
	rec, _ := s.boxRecord(id)
	out := api.MachineSetup{Provider: provider, ID: id, Stages: []api.MachineStage{}}
	if rec.Machine == nil {
		return out
	}
	m := *rec.Machine
	out.Agent, out.Name, out.Node = m.agent(), m.Name, m.Name
	for _, name := range api.MachineStages {
		st := *m.stage(name)
		if st.State == api.StageRunning && !s.machineRunning(id) && name != api.StageSignIn {
			// The daemon restarted while it ran: Resume picks it up.
			st.State, st.Error = api.StageFailed, "Lasagna restarted while this ran; resume to run it again"
		}
		out.Stages = append(out.Stages, st)
	}
	_, out.Connected = s.machineNode(m.Name)
	out.Transport, out.Systemd = m.Transport, m.Systemd
	out.TransportUp, out.TransportError = s.transportUp(id), s.transportError(id)
	out.SleepMinutes, out.Asleep, out.LastBusy = m.SleepMinutes, m.Asleep, m.LastBusy
	out.CanSleep = provider != cloud.SSHProviderName
	out.InstalledAgents = m.InstalledAgents
	out.SignIn = s.signInView(id, m.agent(), m.SignIn, m.InstalledAgents...)
	out.Checks = m.Checks
	return out
}

// findMachine resolves a machine by provider and id, checking it is one.
func (s *Server) findMachine(provider, id string) (cloud.Provider, boxRecord, error) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() || rec.Provider != provider {
		return nil, rec, badRequestf("%s isn't a Lasagna machine", id)
	}
	p := s.machineProvider(provider)
	if p == nil {
		return nil, rec, badRequest(provider + " isn't set up")
	}
	return p, rec, nil
}

// ---- listing ----

// sshMachines lists the SSH hosts that are Lasagna machines, as machines.
func (s *Server) sshMachines() []api.Machine {
	var out []api.Machine
	h := s.sshHosts()
	for id := range h.Hosts() {
		m, err := h.Get(context.Background(), id)
		if err != nil {
			continue
		}
		box := s.cloudBox(h, m, cloud.SSHProviderName)
		out = append(out, api.Machine{Name: m.Name, Kind: api.KindLasagna, Online: true, Cloud: &box})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// mergeMachines lists each cloud Lasagna machine once: with the joined node
// of the same name (its stats, its version) when there is one, under the
// Lasagna machines; build boxes stay where they are.
func mergeMachines(list []api.Machine) []api.Machine {
	joined := map[string]int{}
	for i, m := range list {
		if m.Cloud == nil && m.Kind == api.KindLasagna && !m.This {
			joined[m.Name] = i
		}
	}
	out := make([]api.Machine, 0, len(list))
	merged := map[int]*api.CloudBox{}
	for _, m := range list {
		if m.Cloud == nil || m.Cloud.Role != api.RoleMachine {
			continue
		}
		if i, ok := joined[m.Name]; ok {
			merged[i] = m.Cloud
		}
	}
	for i, m := range list {
		switch {
		case merged[i] != nil:
			m.Cloud = merged[i]
			if m.Cloud.Asleep || m.Cloud.State != api.CloudRunning {
				m.Online = false
			}
		case m.Cloud != nil && m.Cloud.Role == api.RoleMachine:
			if _, ok := joined[m.Name]; ok {
				continue // listed with its node
			}
			// Not joined yet: it's on its way to being a Lasagna machine.
			m.Kind, m.Online = api.KindLasagna, false
		}
		out = append(out, m)
	}
	return out
}

// ---- handlers ----

func (s *Server) machineRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /machines/lasagna", guard(s.makeMachineHandler))
	// Older daemons ignore new JSON fields. An explicit agent must never
	// accidentally provision a Claude machine on one of those daemons.
	mux.HandleFunc("POST /machines/lasagna/agent", guard(s.makeMachineHandler))
	mux.HandleFunc("POST /machines/lasagna/options", guard(s.makeMachineHandler))
	mux.HandleFunc("GET /machines/adoptable", guard(s.adoptableHandler))
	mux.HandleFunc("GET /machines/ssh-hosts", guard(s.sshHostsHandler))
	mux.HandleFunc("POST /machines/ssh-hosts/hostkey", guard(s.sshHostKeyHandler))
	base := "/machines/cloud/{provider}/{id}/machine"
	mux.HandleFunc("POST "+base+"/agents", guard(s.machineAgentHandler))
	mux.HandleFunc("GET "+base, guard(s.machineSetupHandler))
	mux.HandleFunc("POST "+base+"/resume", guard(s.machineResumeHandler))
	mux.HandleFunc("POST "+base+"/wake", guard(s.machineWakeHandler))
	mux.HandleFunc("POST "+base+"/sleep-now", guard(s.machineSleepNowHandler))
	mux.HandleFunc("PUT "+base+"/sleep", guard(s.machineSleepHandler))
	mux.HandleFunc("GET "+base+"/signin", guard(s.signInStatusHandler))
	mux.HandleFunc("POST "+base+"/signin/github", guard(s.signInHandler("github")))
	mux.HandleFunc("POST "+base+"/signin/claude", guard(s.signInHandler("claude")))
	mux.HandleFunc("POST "+base+"/signin/codex", guard(s.signInHandler("codex")))
	mux.HandleFunc("POST "+base+"/signin/muse", guard(s.signInHandler("muse")))
	mux.HandleFunc("POST "+base+"/signin/claude/code", guard(s.claudeCodeHandler))
	mux.HandleFunc("POST "+base+"/check", guard(s.machineCheckHandler))
	mux.HandleFunc("POST "+base+"/check/fix", guard(s.machineFixHandler))
}

func (s *Server) makeMachineHandler(w http.ResponseWriter, r *http.Request) {
	var req api.MakeMachine
	if !decode(w, r, &req) {
		return
	}
	out, err := s.MakeMachine(r.Context(), req)
	reply(w, http.StatusOK, out, err)
}

func (s *Server) machineSetupHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if _, _, err := s.findMachine(provider, id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, s.machineSetup(provider, id))
}

func (s *Server) machineResumeHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if _, _, err := s.findMachine(provider, id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	// A failed stage runs again from the start.
	s.updateMachine(id, func(m *machineRecord) {
		for i := range m.Stages {
			if st := &m.Stages[i]; st.State == api.StageFailed || (st.State == api.StageRunning && !s.machineRunning(id)) {
				st.State = api.StagePending
			}
		}
	})
	s.kickMachine(id)
	writeJSON(w, http.StatusOK, s.machineSetup(provider, id))
}

// machineSleepNowHandler is POST .../machine/sleep-now[?force=1]: sleep
// now rather than after the idle time. A machine with a work running or
// waiting on the person is refused unless forced.
func (s *Server) machineSleepNowHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	_, rec, err := s.findMachine(provider, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if provider == cloud.SSHProviderName {
		http.Error(w, "Lasagna can't stop a host from ~/.ssh/config", http.StatusBadRequest)
		return
	}
	if s.machineBusy(rec.Machine.Name) && r.URL.Query().Get("force") != "1" {
		http.Error(w, rec.Machine.Name+" has a work running or waiting on you", http.StatusConflict)
		return
	}
	err = s.SleepMachine(id)
	reply(w, http.StatusOK, s.machineSetup(provider, id), err)
}

func (s *Server) machineWakeHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if _, _, err := s.findMachine(provider, id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	err := s.WakeMachine(r.Context(), id)
	reply(w, http.StatusOK, s.machineSetup(provider, id), err)
}

func (s *Server) machineSleepHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if _, _, err := s.findMachine(provider, id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	var req api.SetSleep
	if !decode(w, r, &req) {
		return
	}
	if req.SleepMinutes < 1 || provider == cloud.SSHProviderName {
		http.Error(w, "sleep_minutes is 1 or more, for a machine Lasagna can stop", http.StatusBadRequest)
		return
	}
	s.updateMachine(id, func(m *machineRecord) { m.SleepMinutes = req.SleepMinutes })
	writeJSON(w, http.StatusOK, s.machineSetup(provider, id))
}

// adoptable lists the boxes in each configured provider's account that can
// become Lasagna machines.
func (s *Server) adoptable(ctx context.Context) []api.AdoptableBox {
	out := []api.AdoptableBox{}
	for _, kp := range knownProviders {
		p := s.provider(kp.name)
		if p == nil {
			continue
		}
		add := func(m cloud.Machine, lasagna bool) {
			rec, _ := s.boxRecord(m.ID)
			role := ""
			if lasagna {
				role = cmp.Or(rec.Role, api.RoleBuild)
			}
			out = append(out, api.AdoptableBox{Provider: kp.name, ID: m.ID, Name: m.Name, State: m.State,
				VCPU: m.VCPU, MemoryGiB: m.MemoryGiB, DiskGiB: m.DiskGiB, Lasagna: lasagna, Role: role,
				Ephemeral: m.Ephemeral, PricePerHour: p.Price(m.VCPU, m.MemoryGiB, m.DiskGiB)})
		}
		cctx, cancel := context.WithTimeout(ctx, 2*listTimeout)
		if list, err := p.List(cctx); err == nil {
			for _, m := range list {
				add(m, true)
			}
		}
		if o, ok := p.(cloud.Others); ok {
			if list, err := o.ListOthers(cctx); err == nil {
				for _, m := range list {
					add(m, false)
				}
			}
		}
		cancel()
	}
	return out
}

func (s *Server) adoptableHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.adoptable(r.Context()))
}

// SSHHostOptions lists ~/.ssh/config's hosts as `ssh -G` resolves them.
func (s *Server) SSHHostOptions(ctx context.Context) []api.SSHHostOption {
	h := s.sshHosts()
	added := map[string]bool{}
	for _, a := range h.Hosts() {
		added[a] = true
	}
	out := []api.SSHHostOption{}
	for _, a := range cloud.SSHConfigHosts(h.HostsPath()) {
		gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		b, err := exec.CommandContext(gctx, sshProgram, "-G", a).Output()
		cancel()
		if err != nil {
			continue
		}
		l := cloud.ParseSSHG(string(b), "", func(string) bool { return false })
		out = append(out, api.SSHHostOption{Alias: a, Host: l.Host, User: l.User, Port: l.Port,
			Proxy: l.ProxyCommand != "", Added: added[a]})
	}
	// Whether each one's ssh port answers, all at once.
	var wg sync.WaitGroup
	for i := range out {
		if out[i].Proxy || out[i].Host == "" {
			continue
		}
		wg.Add(1)
		go func(o *api.SSHHostOption) {
			defer wg.Done()
			port := o.Port
			if port == 0 {
				port = 22
			}
			var d net.Dialer
			dctx, cancel := context.WithTimeout(ctx, sshReachTimeout)
			defer cancel()
			c, err := d.DialContext(dctx, "tcp", net.JoinHostPort(o.Host, fmt.Sprint(port)))
			ok := err == nil
			if ok {
				_ = c.Close()
			}
			o.Reachable = &ok
		}(&out[i])
	}
	wg.Wait()
	return out
}

// sshReachTimeout bounds the look at an SSH host's port.
var sshReachTimeout = 3 * time.Second

func (s *Server) sshHostsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.SSHHostOptions(r.Context()))
}

func (s *Server) sshHostKeyHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SSHHostKeyRequest
	if decode(w, r, &req) {
		k, err := s.SSHHostKey(r.Context(), req.Alias)
		reply(w, http.StatusOK, k, err)
	}
}

// needConnected says why a stage that works over ssh can't run yet.
func (s *Server) needConnected(id string) error {
	rec, _ := s.boxRecord(id)
	if rec.Machine == nil || rec.Machine.stage(api.StageConnect).State != api.StageDone {
		return badRequest("it isn't connected yet: wait for Install and Connect, or resume them")
	}
	return nil
}

// skipClaudeOnboarding marks the box's ~/.claude.json past Claude Code's
// first run, with this Mac's theme.
func (s *Server) skipClaudeOnboarding(ctx context.Context, p cloud.Provider, id string) error {
	path := s.ClaudeConfig
	if path == "" {
		path = work.ClaudeConfigPath()
	}
	mac, _ := os.ReadFile(path)
	return s.mergeRemoteJSON(ctx, p, id, `$HOME/.claude.json`, func(cur []byte) ([]byte, error) {
		return claudesetup.SkipOnboarding(cur, mac)
	})
}
