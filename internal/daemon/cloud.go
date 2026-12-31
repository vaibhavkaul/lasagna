package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/reposcan"
)

// Cloud machines: machines Lasagna makes at a provider (Daytona for now)
// to run builds on. No agent runs on them. A provider's key is saved from
// the app over this API into <home>/providers, never echoed back; a new
// machine gets the scanned tools installed at first boot, and its progress
// is kept in <home>/boxes so the app can show it.

// knownProviders are the providers Lasagna can make machines at.
var knownProviders = []struct{ name, title, keyURL string }{
	{"daytona", "Daytona", cloud.DaytonaKeyURL},
	{"aws", "AWS", ""},
}

// newProvider makes a provider client for a key (for AWS, its settings as
// JSON); tests point it at a fake.
var newProvider = func(name, key string) cloud.Provider {
	switch name {
	case "daytona":
		return &cloud.Daytona{Key: key}
	case "aws":
		var set api.AWSSettings
		_ = json.Unmarshal([]byte(key), &set)
		return newAWS(set)
	}
	return nil
}

// Timeouts for a machine coming up: the provider booting it, then the
// first-boot install.
var (
	bootTimeout    = 10 * time.Minute
	installTimeout = 30 * time.Minute
	pollEvery      = 3 * time.Second
	settleTimeout  = 20 * time.Minute
	listTimeout    = 5 * time.Second
)

type providerCheck struct {
	ok      bool
	err     string
	account cloud.Account
	key     string // the key it was checked with, to notice a change
	at      time.Time
	signIn  bool // an AWS profile whose sign-in has run out
}

type cloudState struct {
	mu     sync.Mutex
	checks map[string]providerCheck
}

var cloudStates sync.Map // *Server -> *cloudState

func (s *Server) cloudState() *cloudState {
	v, _ := cloudStates.LoadOrStore(s, &cloudState{checks: map[string]providerCheck{}})
	return v.(*cloudState)
}

func (s *Server) keys() cloud.Keys {
	return cloud.Keys{Dir: filepath.Join(s.StateDir, "providers")}
}

// providerKey is what a provider signs in with and where it's from: a
// saved or environment key, or, for AWS, its settings (a profile name, no
// secret) as JSON.
func (s *Server) providerKey(name string) (key, source string) {
	if name == "aws" {
		set, ok := s.awsSettings()
		if !ok {
			return "", ""
		}
		b, _ := json.Marshal(set)
		return string(b), "profile"
	}
	return s.keys().Load(name)
}

// provider is a configured provider's client, or nil without a key.
func (s *Server) provider(name string) cloud.Provider {
	key, _ := s.providerKey(name)
	if key == "" {
		return nil
	}
	p := newProvider(name, key)
	if a, ok := p.(*cloud.AWS); ok {
		a.KeyDir = s.awsKeyDir()
	}
	return p
}

// check asks the provider whether its key works, at most once a minute per
// key, and remembers the answer.
func (s *Server) check(ctx context.Context, name string, force bool) providerCheck {
	key, _ := s.providerKey(name)
	cs := s.cloudState()
	cs.mu.Lock()
	c, ok := cs.checks[name]
	cs.mu.Unlock()
	if ok && !force && c.key == key && time.Since(c.at) < time.Minute {
		return c
	}
	c = providerCheck{key: key, at: time.Now()}
	if p := newProvider(name, key); p != nil && key != "" {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		acct, err := p.Check(cctx)
		cancel()
		if err != nil {
			c.err = err.Error()
			var si *cloud.AWSSignInError
			c.signIn = errors.As(err, &si)
		} else {
			c.ok, c.account = true, acct
		}
	}
	cs.mu.Lock()
	cs.checks[name] = c
	cs.mu.Unlock()
	return c
}

// Providers is GET /providers: each known provider, set up or not, checked.
// The key never leaves the daemon.
func (s *Server) Providers(ctx context.Context) []api.Provider {
	out := []api.Provider{}
	for _, kp := range knownProviders {
		p := api.Provider{Name: kp.name, Title: kp.title, KeyURL: kp.keyURL}
		key, src := s.providerKey(kp.name)
		if c := newProvider(kp.name, "x"); c != nil {
			p.PricePerVCPU, p.PricePerGiBMem = c.UnitPrices()
			p.PricePerGiBDisk, p.FreeDiskGiB = c.DiskPrice()
		}
		if key != "" {
			p.Configured, p.Source = true, src
			c := s.check(ctx, kp.name, false)
			p.OK, p.Error, p.NeedsSignIn = c.ok, c.err, c.signIn
			p.Account, p.MaxVCPU, p.MaxMemoryGiB = c.account.Name, c.account.MaxVCPU, c.account.MaxMemoryGiB
			if kp.name == "aws" {
				set, _ := s.awsSettings()
				p.Profile, p.Region = set.Profile, set.Region
			}
		}
		out = append(out, p)
	}
	return out
}

func (s *Server) providersHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Providers(r.Context()))
}

func knownProvider(name string) bool {
	for _, kp := range knownProviders {
		if kp.name == name {
			return true
		}
	}
	return false
}

// SetProviderKey checks a key with the provider and, when it works, saves
// it. A key that doesn't work isn't saved, and the provider's answer is
// returned. The key is never logged or sent back.
func (s *Server) SetProviderKey(ctx context.Context, name, key string) (api.Provider, error) {
	if !knownProvider(name) {
		return api.Provider{}, badRequest("unknown provider " + name)
	}
	if name == "aws" {
		return api.Provider{}, badRequest("AWS uses a profile, not a key: PUT /providers/aws")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return api.Provider{}, cloud.ErrEmptyKey
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err := newProvider(name, key).Check(cctx)
	cancel()
	if err != nil {
		return api.Provider{}, badRequest("the key didn't work: " + err.Error())
	}
	if err := s.keys().Save(name, key); err != nil {
		return api.Provider{}, err
	}
	s.check(ctx, name, true)
	s.forgetMachines()
	return s.providerStatus(ctx, name), nil
}

func (s *Server) providerStatus(ctx context.Context, name string) api.Provider {
	for _, p := range s.Providers(ctx) {
		if p.Name == name {
			return p
		}
	}
	return api.Provider{Name: name}
}

func (s *Server) setProviderHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetProviderKey
	if !decode(w, r, &req) {
		return
	}
	p, err := s.SetProviderKey(r.Context(), r.PathValue("name"), req.Key)
	req.Key = ""
	reply(w, http.StatusOK, p, err)
}

func (s *Server) removeProviderHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !knownProvider(name) {
		http.Error(w, "unknown provider "+name, http.StatusNotFound)
		return
	}
	remove := s.keys().Remove
	if name == "aws" {
		remove = func(string) error { return s.removeAWSSettings() }
	}
	if err := remove(name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.cloudState().mu.Lock()
	delete(s.cloudState().checks, name)
	s.cloudState().mu.Unlock()
	s.forgetMachines()
	writeJSON(w, http.StatusOK, s.providerStatus(r.Context(), name))
}

// Scan reads what the named repos (from the work dir) need.
func (s *Server) Scan(names []string) (api.ScanResult, error) {
	byName := map[string]string{}
	for _, r := range s.Repos() {
		byName[r.Name] = r.Path
	}
	var paths []string
	for _, n := range names {
		p, ok := byName[n]
		if !ok {
			return api.ScanResult{}, badRequest("no repo named " + n + " in the work dir")
		}
		paths = append(paths, p)
	}
	return reposcan.Scan(paths), nil
}

func (s *Server) scanHandler(w http.ResponseWriter, r *http.Request) {
	var names []string
	for _, n := range strings.Split(r.URL.Query().Get("repos"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	res, err := s.Scan(names)
	reply(w, http.StatusOK, res, err)
}

// boxRecord is what Lasagna keeps about a cloud machine it made: how far
// its first-boot install got, and why it failed.
type boxRecord struct {
	Provider string     `json:"provider"`
	Phase    string     `json:"phase"`
	Error    string     `json:"error,omitempty"`
	LogTail  string     `json:"log_tail,omitempty"`
	Needs    []api.Need `json:"needs,omitempty"`
	// Step is the install's current step ("3/6 installing java 21").
	Step string `json:"step,omitempty"`
	// Verified says the install ended with 0 and left its ready marker;
	// Versions is what it found installed. A box made by an older daemon
	// was marked ready without checking, so it reads unconfirmed.
	Verified bool   `json:"verified,omitempty"`
	Versions string `json:"versions,omitempty"`
	// Pending is an action under way at the provider (starting, stopping,
	// deleting) since PendingSince; ActionError is the last action's
	// failure, shown until the next one.
	Pending      string `json:"pending,omitempty"`
	PendingSince int64  `json:"pending_since,omitempty"`
	ActionError  string `json:"action_error,omitempty"`
	// Resize is a resize of this box under way, or the last one that
	// failed.
	Resize *api.BoxResize `json:"resize,omitempty"`
	// Role is api.RoleMachine for a Lasagna machine; empty is a build box.
	Role string `json:"role,omitempty"`
	// Machine is a Lasagna machine's stages and state.
	Machine *machineRecord `json:"machine,omitempty"`
}

// Docker says the box was set up with Docker.
func (r boxRecord) Docker() bool { return api.WantsDocker(r.Needs) }

// boxMeter is a box's meter for CPU and memory, kept in a file of its own
// so it never races the install's updates to the box's record:
// RunSeconds is the running time of runs that have ended; RunStart is when
// the current run began (0 when it isn't running), and RunSeen the last
// time it was seen running. A run is closed at RunSeen once it's seen
// stopped, so how often the box is looked at (the background check, every
// couple of minutes) bounds how much a run can be undercounted.
type boxMeter struct {
	RunSeconds float64 `json:"run_seconds,omitempty"`
	RunStart   int64   `json:"run_start,omitempty"`
	RunSeen    int64   `json:"run_seen,omitempty"`
	// Day is the last day it was read, and DayBase how long the box had
	// run in all when that day began, for the daily budget.
	Day     string  `json:"day,omitempty"`
	DayBase float64 `json:"day_base,omitempty"`
}

// ran is how many seconds the box has been seen running in all.
func (m boxMeter) ran() float64 {
	if m.RunStart > 0 && m.RunSeen > m.RunStart {
		return m.RunSeconds + float64(m.RunSeen-m.RunStart)
	}
	return m.RunSeconds
}

// meterRun brings a box's running-time meter up to date with what the
// provider says now, and reports whether it changed. A run that began
// after the last one was seen closes the last one at its last sighting.
func meterRun(rec *boxMeter, running bool, startedAt, now time.Time) bool {
	before := *rec
	if day := now.Format(time.DateOnly); rec.Day != day {
		if rec.Day != "" || startedAt.Unix() < dayStart(now) {
			rec.DayBase = rec.ran()
		}
		rec.Day = day
	}
	closeRun := func() {
		if rec.RunStart > 0 && rec.RunSeen > rec.RunStart {
			rec.RunSeconds += float64(rec.RunSeen - rec.RunStart)
		}
		rec.RunStart, rec.RunSeen = 0, 0
	}
	if running {
		start := now.Unix()
		if !startedAt.IsZero() {
			start = startedAt.Unix()
		}
		if rec.RunStart != 0 && rec.RunStart != start {
			closeRun()
		}
		if rec.RunStart == 0 {
			rec.RunStart = start
		}
		rec.RunSeen = now.Unix()
	} else if rec.RunStart != 0 {
		closeRun()
	}
	return *rec != before
}

// runHours is how long a box has run in all, the current run included.
func runHours(rec boxMeter, running bool, now time.Time) float64 {
	secs := rec.RunSeconds
	if running && rec.RunStart > 0 && now.Unix() > rec.RunStart {
		secs += float64(now.Unix() - rec.RunStart)
	}
	return secs / 3600
}

// meterBoxes keeps every cloud box's running-time meter current, whether
// or not anyone has the app open, so a box that ran and then stopped
// itself is still charged for the hours it ran. It also moves the works of
// a box deleted at the provider back to this Mac.
func (s *Server) meterBoxes(ctx context.Context) {
	t := time.NewTicker(2 * time.Minute)
	defer t.Stop()
	for {
		if entries, _ := os.ReadDir(filepath.Join(s.StateDir, "boxes")); len(entries) > 0 {
			for _, m := range s.cloudMachines(ctx) {
				if c := m.Cloud; c != nil && s.quietBox(*c, time.Now()) {
					_ = s.cloudAction(ctx, c.Provider, c.ID, "stop")
				}
			}
		}
		s.checkGoneBoxes(ctx)
		// Also the projects' sweep: subtasks to start, boxes to make or drop.
		s.advanceProjects()
		s.sweepOwnBoxes()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// quietBox says a build box has run with no command on it and no agent at
// work for its auto-stop time. The provider's own idle timer can't be left
// to it: the sync's open connection may count as use.
func (s *Server) quietBox(c api.CloudBox, now time.Time) bool {
	if c.State != cloud.Running || c.Phase != api.PhaseReady || c.Role != api.RoleBuild || c.AutoStopMinutes <= 0 {
		return false
	}
	used := s.boxBusy(c.ID) > 0 || s.agentOn(c.ID)
	b := s.box(c.ID)
	b.mu.Lock()
	defer b.mu.Unlock()
	if used || b.used.IsZero() {
		b.used = now
	}
	return now.Sub(b.used) >= time.Duration(c.AutoStopMinutes)*time.Minute
}

func (s *Server) boxPath(id string) string {
	return filepath.Join(s.StateDir, "boxes", filepath.Base(id)+".json")
}

func (s *Server) boxRecord(id string) (boxRecord, bool) {
	b, err := os.ReadFile(s.boxPath(id))
	if err != nil {
		return boxRecord{}, false
	}
	var r boxRecord
	return r, json.Unmarshal(b, &r) == nil
}

// saveBox saves a box's record, keeping the machine role and state on disk:
// build-box flows hold a copy for minutes, and only updateBox changes
// those.
func (s *Server) saveBox(id string, r boxRecord) {
	machineMu.Lock()
	defer machineMu.Unlock()
	if old, ok := s.boxRecord(id); ok {
		r.Role, r.Machine = old.Role, old.Machine
	}
	s.writeBox(id, r)
}

func (s *Server) writeBox(id string, r boxRecord) {
	_ = os.MkdirAll(filepath.Dir(s.boxPath(id)), 0o700)
	_ = writeJSONFile(s.boxPath(id), r)
	s.forgetMachines()
}

func (s *Server) meterPath(id string) string {
	return filepath.Join(s.StateDir, "boxes", filepath.Base(id)+".meter")
}

func (s *Server) boxMeter(id string) boxMeter {
	var m boxMeter
	if b, err := os.ReadFile(s.meterPath(id)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// saveBoxMeter saves a box's meter without dropping the cached machine
// list: the meter changes every time the list is built.
func (s *Server) saveBoxMeter(id string, m boxMeter) {
	_ = os.MkdirAll(filepath.Dir(s.meterPath(id)), 0o700)
	_ = writeJSONFile(s.meterPath(id), m)
}

// NewMachine makes a cloud machine and, in the background, waits for it to
// boot and installs what it needs. It returns once the provider accepts
// it; GET /machines shows the rest.
func (s *Server) NewMachine(ctx context.Context, req api.NewMachine) (api.CloudBox, error) {
	return s.newBox(ctx, req, nil)
}

// newBox makes a box: a build box, set up in the background, or with
// machine set, a Lasagna machine, whose own stages install it.
func (s *Server) newBox(ctx context.Context, req api.NewMachine, machine *machineRecord) (api.CloudBox, error) {
	p := s.provider(req.Provider)
	if p == nil {
		return api.CloudBox{}, badRequest(req.Provider + " isn't set up: add its API key in Settings > Providers")
	}
	if req.VCPU < 1 || req.MemoryGiB < 1 {
		return api.CloudBox{}, badRequest("choose at least 1 vCPU and 1 GiB of memory")
	}
	labels := map[string]string{}
	if len(req.Repos) > 0 {
		labels[cloud.LabelRepos] = strings.Join(req.Repos, ",")
	}
	if machine != nil {
		labels[cloud.LabelRole] = cloud.RoleMachine
	}
	name := cloud.CleanName(req.Name)
	if strings.TrimSpace(req.Name) != "" && name == "" {
		return api.CloudBox{}, badRequest("the name needs letters or digits")
	}
	taken := s.takenNames(ctx)
	if name == "" {
		name = cloud.PastaName(taken, nil)
	} else if taken[name] {
		return api.CloudBox{}, badRequestf("a machine is already called %s", name)
	}
	spec := cloud.Spec{Name: name, VCPU: req.VCPU, MemoryGiB: req.MemoryGiB,
		DiskGiB: cloud.DefaultDiskGiB, AutoStopMinutes: req.AutoStopMinutes, Labels: labels, Docker: api.WantsDocker(req.Needs)}
	if machine == nil {
		spec.Image = s.config().BuildBox.Image
	}
	createWait := time.Minute
	if spec.Docker {
		// The first box with Docker on an account waits for its image to build.
		createWait = 12 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, createWait)
	m, err := p.Create(cctx, spec)
	cancel()
	if err != nil {
		return api.CloudBox{}, err
	}
	if machine != nil {
		machine.Name = name
		s.upsertBox(m.ID, func(r *boxRecord) {
			*r = boxRecord{Provider: req.Provider, Phase: api.PhaseCreating, Needs: req.Needs, Role: api.RoleMachine, Machine: machine}
		})
		return s.cloudBox(p, m, req.Provider), nil
	}
	s.saveBox(m.ID, boxRecord{Provider: req.Provider, Phase: api.PhaseCreating, Needs: req.Needs})
	go s.bringUp(p, m.ID, req.Needs, true)
	return s.cloudBox(p, m, req.Provider), nil
}

const ec2VisibilityTimeout = time.Minute

// bootLookup allows time for a newly created EC2 instance to become visible.
// Once the instance is visible, a subsequent not-found means it is gone.
func bootLookup(p cloud.Provider, id string, newlyCreated bool) func() (cloud.Machine, error) {
	var visibleBy time.Time
	if newlyCreated && p.Name() == "aws" {
		visibleBy = time.Now().Add(ec2VisibilityTimeout)
	}
	return func() (cloud.Machine, error) {
		delay := time.Second
		for {
			ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
			m, err := p.Get(ctx, id)
			cancel()
			if err == nil {
				visibleBy = time.Time{}
			}
			remaining := time.Until(visibleBy)
			if !errors.Is(err, cloud.ErrNotFound) || remaining <= 0 {
				return m, err
			}
			time.Sleep(min(delay, remaining))
			delay = min(2*delay, 5*time.Second)
		}
	}
}

// bringUp waits for a box to run, then installs what it needs.
func (s *Server) bringUp(p cloud.Provider, id string, needs []api.Need, newlyCreated bool) {
	// Only the install's own fields change: a Stop or Destroy pressed
	// meanwhile keeps its pending state, and a deleted box stays deleted.
	fail := func(msg, tail string) {
		s.updateBox(id, func(r *boxRecord) { r.Phase, r.Error, r.LogTail, r.Step = api.PhaseFailed, msg, tail, "" })
	}
	deadline := time.Now().Add(bootTimeout)
	get := bootLookup(p, id, newlyCreated)
	for {
		m, err := get()
		switch {
		case err == nil && m.State == cloud.Running:
		case err == nil && m.State == cloud.Failed:
			fail("the provider couldn't start it: "+m.Error, "")
			return
		case errors.Is(err, cloud.ErrNotFound):
			fail("the provider no longer has it", "")
			return
		case time.Now().After(deadline):
			fail("it didn't start within "+bootTimeout.String(), "")
			return
		default:
			time.Sleep(pollEvery)
			continue
		}
		break
	}
	s.install(p, id, needs, fail)
}

// install runs the first-boot install on a running box and follows it:
// the script is started detached (cloud.StartSetup), then short commands
// read its step and, once it ends, its exit code. The box is ready only
// when the script exited 0 and its ready marker is there.
func (s *Server) install(p cloud.Provider, id string, needs []api.Need, fail func(msg, tail string)) {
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
	s.updateBox(id, func(r *boxRecord) {
		r.Phase, r.Step, r.Error, r.LogTail, r.Verified, r.Versions = api.PhaseInstalling, "", "", "", false, ""
	})
	step := ""
	res, err := run(cloud.StartSetup(cloud.Bootstrap(needs)), 2*time.Minute)
	switch {
	case err != nil:
		fail("the install couldn't start: "+err.Error(), "")
		return
	case res.ExitCode != 0:
		fail("the install couldn't start (exit code "+strconv.Itoa(res.ExitCode)+")", tail(res.Output, 40))
		return
	}
	deadline := time.Now().Add(installTimeout)
	for {
		time.Sleep(pollEvery)
		res, err := run(cloud.PollSetup, time.Minute)
		if err != nil {
			if time.Now().After(deadline) {
				fail("lost touch with the install: "+err.Error(), "")
				return
			}
			continue // a blip; ask again
		}
		st := cloud.ParseSetup(res.Output)
		if st.Step != "" && st.Step != step {
			step = st.Step
			s.updateBox(id, func(r *boxRecord) { r.Step = step })
		}
		if !st.Done {
			if time.Now().After(deadline) {
				fail("the install didn't finish within "+installTimeout.String(), logTail())
				return
			}
			continue
		}
		if st.ExitCode != 0 {
			fail("the install stopped with exit code "+strconv.Itoa(st.ExitCode), logTail())
			return
		}
		chk, err := run(cloud.CheckSetup, time.Minute)
		if err != nil || chk.ExitCode != 0 {
			fail("the install ended but its ready marker isn't there", logTail())
			return
		}
		versions := strings.TrimSpace(chk.Output)
		if api.WantsDocker(needs) {
			// Docker not coming up leaves the box usable; the versions say so.
			if st := waitDocker(p, id, dockerWait); st != "" {
				versions += "\ndocker engine: " + st
			}
		}
		s.updateBox(id, func(r *boxRecord) {
			r.Phase, r.Step, r.Error, r.LogTail = api.PhaseReady, "", "", ""
			r.Verified, r.Versions = true, versions
		})
		return
	}
}

// Rerun runs the first-boot install again on a box, starting it first if
// it's stopped. It returns once the install is under way.
func (s *Server) Rerun(ctx context.Context, provider, id string) error {
	p := s.provider(provider)
	if p == nil {
		return badRequest(provider + " isn't set up")
	}
	m, err := p.Get(ctx, id)
	if err != nil {
		return err
	}
	if m.State == cloud.Stopped {
		if err := p.Start(ctx, id); err != nil {
			return err
		}
	}
	rec, _ := s.boxRecord(id)
	rec.Provider = provider
	rec.Phase, rec.Error, rec.LogTail, rec.Step, rec.Verified = api.PhaseInstalling, "", "", "", false
	s.saveBox(id, rec)
	go s.bringUp(p, id, rec.Needs, false)
	return nil
}

func (s *Server) rerunHandler(w http.ResponseWriter, r *http.Request) {
	if err := s.Rerun(r.Context(), r.PathValue("provider"), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newMachineHandler(w http.ResponseWriter, r *http.Request) {
	var req api.NewMachine
	if !decode(w, r, &req) {
		return
	}
	box, err := s.NewMachine(r.Context(), req)
	reply(w, http.StatusOK, box, err)
}

// cloudBox is a provider machine as the app shows it.
func (s *Server) cloudBox(p cloud.Provider, m cloud.Machine, provider string) api.CloudBox {
	state := m.State
	switch state {
	case cloud.Starting:
		state = api.CloudStarting
	case cloud.Running:
		state = api.CloudRunning
	case cloud.Stopping:
		state = api.CloudStopping
	case cloud.Stopped:
		state = api.CloudStopped
	case cloud.Failed:
		state = api.CloudFailed
	case cloud.Deleting:
		state = api.CloudDeleting
	}
	box := api.CloudBox{ID: m.ID, Provider: provider, State: state, VCPU: m.VCPU, MemoryGiB: m.MemoryGiB,
		DiskGiB: m.DiskGiB, PricePerHour: p.Price(m.VCPU, m.MemoryGiB, m.DiskGiB),
		StoppedPerHour:  cloud.StoppedPrice(p, m.DiskGiB),
		AutoStopMinutes: m.AutoStopMinutes, Error: m.Error}
	if v := m.Labels[cloud.LabelRepos]; v != "" {
		box.Repos = strings.Split(v, ",")
	}
	if !m.CreatedAt.IsZero() {
		box.CreatedAt = m.CreatedAt.Unix()
		// Its disk is billed from the start, stopped or not.
		box.CostSoFar = box.StoppedPerHour * time.Since(m.CreatedAt).Hours()
	}
	if !m.StartedAt.IsZero() {
		box.StartedAt = m.StartedAt.Unix()
	}
	running := state == api.CloudRunning
	rec, haveRec := s.boxRecord(m.ID)
	if haveRec {
		// CPU and memory for every run so far, not only the current one.
		meter := s.boxMeter(m.ID)
		if meterRun(&meter, running, m.StartedAt, time.Now()) {
			s.saveBoxMeter(m.ID, meter)
		}
		box.CostSoFar += (box.PricePerHour - box.StoppedPerHour) * runHours(meter, running, time.Now())
	} else if running && !m.StartedAt.IsZero() {
		// A box Lasagna has no record of: only the current run is known.
		box.CostSoFar += (box.PricePerHour - box.StoppedPerHour) * time.Since(m.StartedAt).Hours()
	}
	if haveRec {
		box.Phase, box.SetupStep, box.Versions = rec.Phase, rec.Step, rec.Versions
		box.Pending, box.PendingSince, box.ActionError = rec.Pending, rec.PendingSince, rec.ActionError
		if rec.Phase == api.PhaseFailed {
			box.Error, box.LogTail = rec.Error, rec.LogTail
		}
		if rec.Phase == api.PhaseReady && !rec.Verified {
			// Marked ready by an older daemon without checking the install.
			box.Phase = api.PhaseUnconfirmed
		}
	} else if state == api.CloudRunning && time.Since(m.CreatedAt) < 2*time.Minute {
		// Just made: its record is being written.
		box.Phase = api.PhaseCreating
	} else if state == api.CloudRunning {
		// Lasagna has no record of setting it up.
		box.Phase = api.PhaseUnconfirmed
	}
	if haveRec && rec.Resize != nil {
		r := *rec.Resize
		if r.State != api.ResizeFailed && !s.resizing(m.ID) {
			// The daemon restarted while it ran.
			r.State, r.Error = api.ResizeFailed, "Lasagna restarted during the resize; this box and its tasks are as they were"
		}
		box.Resize = &r
	}
	box.Sync = s.boxSync(m.ID)
	box.Role = api.RoleBuild
	if haveRec && rec.isMachine() {
		box.Role = api.RoleMachine
		box.Asleep = rec.Machine.Asleep && state != api.CloudRunning
		ms := s.machineSetup(provider, m.ID)
		box.Machine = &ms
	} else if m.Labels[cloud.LabelRole] == cloud.RoleMachine {
		box.Role = api.RoleMachine
	}
	return box
}

// lastLists is each provider's last list that came back, per server.
var lastLists sync.Map // *Server -> *sync.Map of provider -> []cloud.Machine

// cloudMachines lists every configured provider's machines, each within a
// few seconds. A provider that can't answer this time shows its last
// list, so a slow answer doesn't make its machines vanish for a moment;
// one that never answered is left out.
func (s *Server) cloudMachines(ctx context.Context) []api.Machine {
	v, _ := lastLists.LoadOrStore(s, &sync.Map{})
	last := v.(*sync.Map)
	var out []api.Machine
	for _, kp := range knownProviders {
		p := s.provider(kp.name)
		if p == nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, listTimeout)
		list, err := p.List(cctx)
		cancel()
		if err != nil {
			kept, ok := last.Load(kp.name)
			if !ok {
				continue
			}
			list = slices.Clone(kept.([]cloud.Machine))
		} else {
			last.Store(kp.name, list)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.Before(list[j].CreatedAt) })
		for _, m := range list {
			box := s.cloudBox(p, m, kp.name)
			name := m.Name
			if name == "" {
				name = m.ID
			}
			out = append(out, api.Machine{Name: name, Kind: api.KindBuild, Online: box.State == api.CloudRunning, Cloud: &box})
		}
	}
	return append(out, s.sshMachines()...)
}

// cloudAction starts, stops or deletes a cloud machine.
func (s *Server) cloudAction(ctx context.Context, provider, id, action string) error {
	p := s.machineProvider(provider)
	if p == nil {
		return badRequest(provider + " isn't set up")
	}
	if provider == cloud.SSHProviderName {
		if action != "delete" {
			return badRequest("Lasagna can't start or stop a host from ~/.ssh/config")
		}
		// Forgetting it: signed out, its node removed, its record gone.
		s.signOutMachine(p, id)
		s.forgetBox(id)
		return nil
	}
	pending := map[string]string{"start": api.PendingStarting, "stop": api.PendingStopping, "delete": api.PendingDeleting}[action]
	if pending == "" {
		return badRequest("unknown action " + action)
	}
	if action == "stop" && s.boxBusy(id) > 0 {
		return badRequest("a command is running on it; stop it once that finishes")
	}
	if s.resizing(id) {
		return badRequest("it's being resized; wait for that to finish")
	}
	// Checked and set in one step, so two clicks can't both start it.
	already := ""
	s.upsertBox(id, func(r *boxRecord) {
		if already = r.Pending; already != "" {
			return
		}
		r.Provider = provider
		r.Pending, r.PendingSince, r.ActionError = pending, time.Now().Unix(), ""
		r.Resize = nil
	})
	if already != "" {
		return badRequest("it's already " + already)
	}
	// The provider can take minutes: the action runs on, the machine shows
	// it as pending meanwhile, and its record keeps that across restarts
	// of the app (not the daemon: a restarted daemon picks up from the
	// provider's own state).
	go s.settle(p, id, action)
	return nil
}

// settle asks the provider for an action and waits until the machine's
// state shows it done (or, for delete, the machine is gone), then clears
// the pending action, or keeps the provider's error for the app to show.
func (s *Server) settle(p cloud.Provider, id, action string) {
	done := func(msg string) {
		if action == "delete" && msg == "" {
			s.forgetBox(id)
			// Its sync sessions would try to reach it for good.
			ctx, cancel := boxsync.Context()
			_ = s.mutagen().Terminate(ctx, boxsync.BoxSelector(id))
			cancel()
			// Works still pointing at it build on this Mac again.
			s.detachBox(id)
			return
		}
		s.updateBox(id, func(r *boxRecord) { r.Pending, r.PendingSince, r.ActionError = "", 0, msg })
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	var err error
	switch action {
	case "start":
		err = p.Start(ctx, id)
	case "stop":
		err = p.Stop(ctx, id)
	case "delete":
		// A Lasagna machine is signed out of GitHub and Claude first.
		s.signOutMachine(p, id)
		err = p.Delete(ctx, id)
		if errors.Is(err, cloud.ErrNotFound) {
			err = nil
		}
	}
	cancel()
	if err != nil {
		done(err.Error())
		return
	}
	deadline := time.Now().Add(settleTimeout)
	for {
		gctx, cancel := context.WithTimeout(context.Background(), listTimeout)
		m, err := p.Get(gctx, id)
		cancel()
		switch {
		case action == "delete" && errors.Is(err, cloud.ErrNotFound):
			done("")
			return
		case err == nil && action == "start" && m.State == cloud.Running,
			err == nil && action == "stop" && m.State == cloud.Stopped:
			done("")
			return
		case err == nil && m.State == cloud.Failed:
			done("the provider says it failed: " + m.Error)
			return
		case time.Now().After(deadline):
			done("the provider hasn't finished after " + settleTimeout.String() + "; check its dashboard")
			return
		}
		time.Sleep(pollEvery)
	}
}

func (s *Server) cloudActionHandler(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := s.cloudAction(r.Context(), r.PathValue("provider"), r.PathValue("id"), action)
		reply(w, http.StatusOK, map[string]bool{"ok": err == nil}, err)
	}
}

// takenNames is every machine name in use: this Mac, joined machines and
// cloud machines.
func (s *Server) takenNames(ctx context.Context) map[string]bool {
	taken := map[string]bool{}
	for _, m := range s.Machines(ctx) {
		taken[m.Name] = true
	}
	return taken
}

// machineNameHandler is GET /machines/name: a pasta name no machine has
// yet, for the New machine wizard (and its shuffle button).
func (s *Server) machineNameHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"name": cloud.PastaName(s.takenNames(r.Context()), nil)})
}

// tail is the last n lines of out.
func tail(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// MeterBoxes runs meterBoxes until ctx ends; the daemon starts it.
func (s *Server) MeterBoxes(ctx context.Context) { s.meterBoxes(ctx) }
