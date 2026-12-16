package daemon

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/store"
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

	m := newMachineRecord("zesty-orzo", 30)
	m.stage(api.StageInstall).State = api.StageDone
	m.stage(api.StageConnect).State = api.StageFailed
	s.saveBox("sb-1", boxRecord{Provider: "daytona", Role: api.RoleMachine, Machine: m})

	s.runMachine("sb-1")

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
	if c := states[api.StageConnect]; c.State != api.StageFailed || !strings.Contains(c.Error, "development build") {
		t.Errorf("connect = %+v", c)
	}
	if states[api.StageSignIn].State != api.StagePending {
		t.Errorf("sign in ran past a failed connect: %+v", states[api.StageSignIn])
	}
}

// The tunnel's ssh asks for the box's 127.0.0.1:7434 to reach this
// daemon, and gives up rather than living on without the forward.
func TestForwardArgs(t *testing.T) {
	args := ForwardArgs("/tmp/cfg", "lasagna-box-x", "127.0.0.1:7433")
	if !slices.Contains(args, "127.0.0.1:7434:127.0.0.1:7433") || !slices.Contains(args, "ExitOnForwardFailure=yes") ||
		!slices.Contains(args, "-N") || args[len(args)-1] != "lasagna-box-x" {
		t.Fatalf("args = %v", args)
	}
	if r := RelayArgs("/tmp/cfg", "lasagna-box-x"); r[len(r)-1] != cloud.RelayCommand || slices.Contains(r, "-R") {
		t.Fatalf("relay args = %v", r)
	}
}

// A build-box flow saving the copy it read before the box became a
// machine keeps the machine's role and stages (it used to wipe them).
func TestSaveBoxKeepsTheMachine(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	stale := boxRecord{Provider: "daytona", Phase: api.PhaseCreating}
	s.saveBox("sb-1", stale)
	s.updateBox("sb-1", func(r *boxRecord) { r.Role, r.Machine = api.RoleMachine, newMachineRecord("zesty-orzo", 30) })
	stale.Phase = api.PhaseReady
	s.saveBox("sb-1", stale)
	if r, _ := s.boxRecord("sb-1"); !r.isMachine() || r.Phase != api.PhaseReady {
		t.Fatalf("record = %+v", r)
	}
}
