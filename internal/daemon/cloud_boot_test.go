package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

const bootTestInstanceID = "i-001"

type bootTestProvider struct {
	cloud.Provider
	name    string
	states  []string
	creates int
	lookups int
}

func (p *bootTestProvider) Name() string { return p.name }

func (p *bootTestProvider) List(context.Context) ([]cloud.Machine, error) {
	return nil, nil
}

func (p *bootTestProvider) Create(_ context.Context, spec cloud.Spec) (cloud.Machine, error) {
	p.creates++
	return cloud.Machine{ID: bootTestInstanceID, Name: spec.Name, State: cloud.Starting}, nil
}

func (p *bootTestProvider) Get(_ context.Context, id string) (cloud.Machine, error) {
	index := p.lookups
	p.lookups++
	if id != bootTestInstanceID || index >= len(p.states) || p.states[index] == "" {
		return cloud.Machine{}, fmt.Errorf("describe %s: %w", id, cloud.ErrNotFound)
	}
	return cloud.Machine{ID: id, State: p.states[index]}, nil
}

func (p *bootTestProvider) Price(int, int, int) float64 { return 0 }

func (p *bootTestProvider) DiskPrice() (float64, int) { return 0, 0 }

func (p *bootTestProvider) Run(_ context.Context, _, command string, _ time.Duration) (cloud.Result, error) {
	switch command {
	case cloud.PollSetup, installPoll:
		return cloud.Result{Output: "EXIT:0\n"}, nil
	case cloud.CheckSetup:
		return cloud.Result{Output: "installed\n"}, nil
	}
	return cloud.Result{}, nil
}

func TestNewEC2BoxSurvivesDelayedVisibility(t *testing.T) {
	for _, role := range []string{api.RoleBuild, api.RoleMachine} {
		t.Run(role, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(filepath.Join(dir, "lasagna.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s := &Server{Store: db, StateDir: dir, Version: "dev"}
			if err := writeJSONFile(s.awsSettingsPath(), api.AWSSettings{Profile: "fake"}); err != nil {
				t.Fatal(err)
			}
			p := &bootTestProvider{name: "aws", states: []string{"", "", cloud.Starting, cloud.Running}}
			oldProvider := newProvider
			newProvider = func(name, _ string) cloud.Provider {
				if name == p.Name() {
					return p
				}
				return nil
			}
			defer func() { newProvider = oldProvider }()
			t.Setenv("LASAGNA_MACHINE_BINARY", "")

			synctest.Test(t, func(t *testing.T) {
				req := api.NewMachine{Provider: p.Name(), Name: "new-rigatoni", VCPU: 2, MemoryGiB: 2}
				var id string
				if role == api.RoleMachine {
					machine, err := s.MakeMachine(t.Context(), api.MakeMachine{Provider: req.Provider, New: &req, Agent: "muse"})
					if err != nil {
						t.Fatal(err)
					}
					id = machine.ID
				} else {
					box, err := s.NewMachine(t.Context(), req)
					if err != nil {
						t.Fatal(err)
					}
					id = box.ID
				}
				time.Sleep(20 * time.Second)
				synctest.Wait()

				if id != bootTestInstanceID || p.creates != 1 || p.lookups != 4 {
					t.Fatalf("id = %q, Create called %d times, Get called %d times", id, p.creates, p.lookups)
				}
				rec, ok := s.boxRecord(id)
				if !ok || rec.Phase != api.PhaseReady || !rec.Verified {
					t.Fatalf("box didn't complete install: %+v", rec)
				}
				if role == api.RoleMachine && (!rec.isMachine() || rec.Machine.stage(api.StageInstall).State != api.StageDone) {
					t.Fatalf("machine didn't complete Install: %+v", rec.Machine)
				}
			})
		})
	}
}

func TestBootLookupStopsRetryingMissingInstances(t *testing.T) {
	tests := []struct {
		name         string
		provider     string
		newlyCreated bool
		firstVisible bool
		wantElapsed  time.Duration
	}{
		{name: "existing AWS instance", provider: "aws"},
		{name: "new Daytona sandbox", provider: "daytona", newlyCreated: true},
		{name: "new AWS instance disappears", provider: "aws", newlyCreated: true, firstVisible: true},
		{name: "new AWS instance stays missing", provider: "aws", newlyCreated: true, wantElapsed: ec2VisibilityTimeout},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &bootTestProvider{name: tc.provider}
				if tc.firstVisible {
					p.states = []string{cloud.Starting}
				}
				get := bootLookup(p, bootTestInstanceID, tc.newlyCreated)
				if tc.firstVisible {
					if _, err := get(); err != nil {
						t.Fatalf("initial Get: %v", err)
					}
				}
				start := time.Now()
				if _, err := get(); !errors.Is(err, cloud.ErrNotFound) {
					t.Fatalf("Get error = %v, want ErrNotFound", err)
				}
				if elapsed := time.Since(start); elapsed != tc.wantElapsed {
					t.Fatalf("Get returned after %s, want %s", elapsed, tc.wantElapsed)
				}
			})
		})
	}
}
