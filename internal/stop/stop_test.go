package stop

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

func noDaemon() ([]api.Work, error) { return nil, errors.New("no daemon") }

func TestNothingRunning(t *testing.T) {
	p := Prepare(t.TempDir(), fmt.Sprintf("lasagna-stop-none-%d", os.Getpid()), noDaemon)
	var out bytes.Buffer
	p.Describe(&out)
	if p.Running() || !strings.Contains(out.String(), "nothing to stop") {
		t.Fatalf("plan %+v said %q", p, out.String())
	}
}

// Stopping lists what ends, ends the tmux server and the daemon, and
// leaves the state directory alone.
func TestStopEndsSessionsAndDaemon(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	home := t.TempDir()
	socket := fmt.Sprintf("lasagna-stop-%d", os.Getpid())
	tm := tmux.Tmux{Socket: socket, Config: "/dev/null"}
	if _, err := tm.Run("new-session", "-d", "-s", "w-1", "sleep 300"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = tm.Run("kill-server") })

	// A stand-in daemon: a process whose command line says lasagna daemon.
	script := filepath.Join(t.TempDir(), "lasagna")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 300 &\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command(script, "daemon")
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = daemon.Wait(); close(exited) }()
	t.Cleanup(func() { _ = daemon.Process.Kill() })
	if err := os.WriteFile(config.PIDPath(home), []byte(strconv.Itoa(daemon.Process.Pid)), 0o644); err != nil {
		t.Fatal(err)
	}

	works := []api.Work{
		{ID: "w-1", Status: api.StatusWorking},
		{ID: "w-2", Status: api.StatusNeedsInput, Approvals: []api.Approval{{ID: "a-1"}}},
		{ID: "w-3", Status: api.StatusIdle},
		{ID: "w-4", Status: api.StatusEnded},
		{ID: "w-5", Status: api.StatusQueued},
	}
	p := Prepare(home, socket, func() ([]api.Work, error) { return works, nil })
	var out bytes.Buffer
	p.Describe(&out)
	for _, want := range []string{"3 agents (1 working, 1 waiting on you)", "1 request waiting for your OK", "the daemon", socket, "open a work to resume"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("description lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := Run(p, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.Run("has-session", "-t", "=w-1"); err == nil {
		t.Fatal("the session survived")
	}
	<-exited
	if !strings.Contains(out.String(), "Stopped the daemon.") {
		t.Fatalf("output = %q", out.String())
	}
	if _, err := os.Stat(config.PIDPath(home)); err != nil {
		t.Fatalf("state touched: %v", err)
	}
}
