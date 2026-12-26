package agents_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

type fakeDriver struct {
	id agents.ID
}

func (d fakeDriver) Info() agents.Info {
	return agents.Info{ID: d.id, Name: "Fake", InstructionsFile: "AGENTS.md"}
}

func (d fakeDriver) Discover(ctx context.Context) agents.Discovery {
	found := agents.Discovery{SignIn: agents.SignInUnknown}
	executable, err := exec.LookPath(string(d.id))
	if err != nil {
		return found
	}
	found.Executable = executable
	if out, err := exec.CommandContext(ctx, executable, "--version").Output(); err == nil {
		found.Version = strings.TrimSpace(string(out))
	}
	return found
}

func (d fakeDriver) Launch(_ context.Context, launch agents.LaunchContext) (agents.Command, error) {
	return d.command(launch, "start", launch.Prompt), nil
}

func (d fakeDriver) Resume(_ context.Context, launch agents.LaunchContext, id string) (agents.Command, error) {
	if strings.TrimSpace(id) == "" {
		return agents.Command{}, agents.ErrConversationIDRequired
	}
	return d.command(launch, "resume", id), nil
}

func (d fakeDriver) command(launch agents.LaunchContext, args ...string) agents.Command {
	mcp := launch.MCPCommand()
	args = append(args, "--mcp", mcp.Executable)
	args = append(args, mcp.Args...)
	return agents.Command{Executable: launch.Executable, Args: args, Env: mcp.Env}
}

func TestRegistry(t *testing.T) {
	ids := []agents.ID{agents.Claude, agents.Codex, agents.Muse, agents.AGY}
	drivers := make([]agents.Driver, 0, len(ids))
	for _, id := range ids {
		drivers = append(drivers, fakeDriver{id: id})
	}
	r, err := agents.NewRegistry(drivers...)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Drivers()
	if !slices.Equal(got, drivers) {
		t.Fatalf("drivers = %v, want %v", got, drivers)
	}
	got[0] = nil
	for _, id := range ids {
		if d, ok := r.Get(id); !ok || d.Info().ID != id {
			t.Fatalf("no registry entry for %q", id)
		}
	}
	if r.Drivers()[0] == nil {
		t.Fatal("modifying the returned slice changed the registry")
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("unknown agent was found")
	}
	if _, err := agents.NewRegistry(drivers[0], drivers[0]); err == nil {
		t.Fatal("duplicate agent was registered")
	}
	if _, err := agents.NewRegistry(fakeDriver{id: "missing"}); err == nil {
		t.Fatal("unknown agent was registered")
	}
	if _, err := agents.NewRegistry(nil); err == nil {
		t.Fatal("nil driver was registered")
	}
}

func TestDriverLaunchAndExactResume(t *testing.T) {
	ctx := context.Background()
	bin := t.TempDir()
	executable := filepath.Join(bin, string(agents.Codex))
	t.Setenv("PATH", bin)
	driver := fakeDriver{id: agents.Codex}
	if got := driver.Discover(ctx); got.Installed() || got.SignIn != agents.SignInUnknown {
		t.Fatalf("discovery with no executable = %+v", got)
	}
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
    printf '%s\n' 'fake 1.2.3'
    exit 0
fi
printf '%s\n' "$PWD" "$LASAGNA_WORK" "$LASAGNA_HOOK_SOCKET" "$LASAGNA_LAUNCH_ID" "$@"
`
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	discovery := driver.Discover(ctx)
	if !discovery.Installed() || discovery.Executable != executable || discovery.Version != "fake 1.2.3" || discovery.SignIn != agents.SignInUnknown {
		t.Fatalf("discovery = %+v", discovery)
	}
	launch := agents.LaunchContext{
		WorkID:            "work-1",
		Folder:            t.TempDir(),
		Prompt:            "write a note about 'spaces'",
		Executable:        discovery.Executable,
		LasagnaExecutable: filepath.Join(bin, "lasagna with spaces"),
		HookSocket:        filepath.Join(bin, "hook one.sock"),
		LaunchID:          "start-1",
	}
	assertCommand := func(prepared agents.Command, operation, argument string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, prepared.Executable, prepared.Args...)
		cmd.Dir = launch.Folder
		cmd.Env = prepared.Env
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if len(out) == 0 {
			t.Fatal("fake CLI did not print its invocation")
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		folder, err := filepath.EvalSymlinks(launch.Folder)
		if err != nil {
			t.Fatal(err)
		}
		gotFolder, err := filepath.EvalSymlinks(lines[0])
		if err != nil {
			t.Fatal(err)
		}
		lines[0] = gotFolder
		want := []string{folder, launch.WorkID, launch.HookSocket, launch.LaunchID, operation, argument, "--mcp", launch.LasagnaExecutable, "mcp"}
		if !slices.Equal(lines, want) {
			t.Fatalf("invocation = %q, want %q", lines, want)
		}
	}
	start, err := driver.Launch(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	assertCommand(start, "start", launch.Prompt)
	if _, err := driver.Resume(ctx, launch, ""); !errors.Is(err, agents.ErrConversationIDRequired) {
		t.Fatalf("resume without an ID returned %v", err)
	}

	launch.WorkID = "work-2"
	launch.Folder = t.TempDir()
	launch.HookSocket = filepath.Join(bin, "hook two.sock")
	launch.LaunchID = "resume-2"
	resume, err := driver.Resume(ctx, launch, "native conversation 2")
	if err != nil {
		t.Fatal(err)
	}
	assertCommand(resume, "resume", "native conversation 2")
}

func TestIDReportMatchesOnlyCurrentLaunch(t *testing.T) {
	launch := agents.LaunchContext{WorkID: "work-1", LaunchID: "launch-1"}
	report := agents.IDReport{
		WorkID: launch.WorkID, Agent: agents.Claude, LaunchID: launch.LaunchID, ConversationID: "native-1",
	}
	if !report.Matches(agents.Claude, launch) {
		t.Fatal("rejected a report for the current launch")
	}
	for _, tc := range []struct {
		name   string
		change func(*agents.IDReport)
	}{
		{"different work", func(r *agents.IDReport) { r.WorkID = "work-2" }},
		{"different agent", func(r *agents.IDReport) { r.Agent = agents.Muse }},
		{"different launch", func(r *agents.IDReport) { r.LaunchID = "launch-2" }},
		{"blank conversation", func(r *agents.IDReport) { r.ConversationID = " " }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mismatched := report
			tc.change(&mismatched)
			if mismatched.Matches(agents.Claude, launch) {
				t.Fatal("accepted a mismatched report")
			}
		})
	}
}
