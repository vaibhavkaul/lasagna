package muse_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
)

func TestLaunchUsesWorkScopedMCPAndArgumentBoundaries(t *testing.T) {
	d := muse.Driver{}
	launch := agents.LaunchContext{
		WorkID:            `work";touch /tmp/owned`,
		Folder:            "/tmp/work folder",
		Prompt:            "Fix the first issue",
		Executable:        "/opt/Muse Code/muse",
		LasagnaExecutable: "/opt/Lasagna App/lasagna",
		HookSocket:        "/tmp/hook socket",
		LaunchID:          "launch-123",
	}
	got, err := d.Launch(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if got.Executable != launch.Executable {
		t.Fatalf("executable = %q", got.Executable)
	}
	if len(got.Args) != 3 || got.Args[0] != "-c" || !strings.HasPrefix(got.Args[1], "mcpServers.lasagna=") || got.Args[2] != launch.Prompt {
		t.Fatalf("args = %#v", got.Args)
	}
	wantConfig := `{"command":"/opt/Lasagna App/lasagna","args":["mcp"],"env":{"LASAGNA_HOOK_SOCKET":"${LASAGNA_HOOK_SOCKET}","LASAGNA_LAUNCH_ID":"${LASAGNA_LAUNCH_ID}","LASAGNA_WORK":"${LASAGNA_WORK}"}}`
	if got.Args[1] != "mcpServers.lasagna="+wantConfig {
		t.Fatalf("MCP override = %q, want %q", got.Args[1], "mcpServers.lasagna="+wantConfig)
	}
	var config struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(got.Args[1], "mcpServers.lasagna=")), &config); err != nil {
		t.Fatalf("parse MCP config: %v", err)
	}
	if config.Command != launch.LasagnaExecutable || !reflect.DeepEqual(config.Args, []string{"mcp"}) {
		t.Fatalf("MCP server = %+v", config)
	}
	if config.Env[agents.WorkEnv] != "${LASAGNA_WORK}" ||
		config.Env[agents.HookSocketEnv] != "${LASAGNA_HOOK_SOCKET}" ||
		config.Env[agents.LaunchEnv] != "${LASAGNA_LAUNCH_ID}" {
		t.Fatalf("MCP env = %#v", config.Env)
	}
	wantEnv := []string{"LASAGNA_WORK=" + launch.WorkID, "LASAGNA_HOOK_SOCKET=" + launch.HookSocket, "LASAGNA_LAUNCH_ID=" + launch.LaunchID}
	if !reflect.DeepEqual(got.Env, wantEnv) {
		t.Fatalf("process env = %#v, want %#v", got.Env, wantEnv)
	}
	// The command and prompt are separate argv elements, and hostile work IDs
	// remain one environment value rather than becoming shell syntax.
	if got.Env[0] != "LASAGNA_WORK="+launch.WorkID || len(got.Args) != 3 {
		t.Fatalf("command boundary lost: args=%#v env=%#v", got.Args, got.Env)
	}
	launch.Prompt = "-looks like a flag"
	got, err = d.Launch(context.Background(), launch)
	if err != nil || got.Args[len(got.Args)-1] != " -looks like a flag" {
		t.Fatalf("leading dash prompt args = %#v, error = %v", got.Args, err)
	}
}

func TestResumeUsesExactConversationID(t *testing.T) {
	launch := agents.LaunchContext{
		Executable:        "/bin/muse",
		LasagnaExecutable: "/bin/lasagna",
		WorkID:            "w1",
		HookSocket:        "/tmp/hook",
		LaunchID:          "launch-2",
	}
	got, err := (muse.Driver{}).Resume(context.Background(), launch, `id"; touch /tmp/owned`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Args) != 4 || got.Args[0] != "resume" || got.Args[1] != `id"; touch /tmp/owned` || !strings.HasPrefix(got.Args[2], "-c") {
		t.Fatalf("resume args = %#v", got.Args)
	}
	if _, err := (muse.Driver{}).Resume(context.Background(), launch, "  "); err != agents.ErrConversationIDRequired {
		t.Fatalf("empty resume ID error = %v", err)
	}
}

func TestMCPRequiresLasagnaExecutable(t *testing.T) {
	launch := agents.LaunchContext{Executable: "/bin/muse"}
	if _, err := (muse.Driver{}).Launch(context.Background(), launch); err == nil {
		t.Fatal("Launch accepted a missing Lasagna executable")
	}
}

func TestFolderTrustFlagOnLaunchAndResume(t *testing.T) {
	folder := t.TempDir()
	launch := agents.LaunchContext{
		Executable:        "/bin/muse",
		LasagnaExecutable: "/bin/lasagna",
		Folder:            folder,
		TrustedFolder:     folder,
		Prompt:            "Hello Muse",
	}
	driver := muse.Driver{}
	fresh, err := driver.Launch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fresh.Args[2:], []string{"--trust-workspace", launch.Prompt}) {
		t.Errorf("launch args = %v", fresh.Args)
	}
	resumed, err := driver.Resume(t.Context(), launch, "exact-id")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(resumed.Args[:2], []string{"resume", "exact-id"}) || !reflect.DeepEqual(resumed.Args[4:], []string{"--trust-workspace"}) {
		t.Errorf("resume args = %v", resumed.Args)
	}
}

func TestTerminalThemeOnLaunchAndResume(t *testing.T) {
	launch := agents.LaunchContext{
		Executable:        "/bin/muse",
		LasagnaExecutable: "/bin/lasagna",
		Folder:            t.TempDir(),
		Prompt:            "Hello Muse",
		TerminalMode:      "light",
	}
	driver := muse.Driver{}
	fresh, err := driver.Launch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-c", `tui.terminal_background="light"`, launch.Prompt}; !reflect.DeepEqual(fresh.Args[2:], want) {
		t.Errorf("launch args = %v, want suffix %v", fresh.Args, want)
	}
	launch.TerminalMode = "dark"
	resumed, err := driver.Resume(t.Context(), launch, "exact-id")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-c", `tui.terminal_background="dark"`}; !reflect.DeepEqual(resumed.Args[4:], want) {
		t.Errorf("resume args = %v, want suffix %v", resumed.Args, want)
	}
	launch.TerminalMode = "system"
	resumed, err = driver.Resume(t.Context(), launch, "exact-id")
	if err != nil {
		t.Fatal(err)
	}
	if len(resumed.Args) != 4 {
		t.Errorf("invalid theme produced extra args %v", resumed.Args[4:])
	}
}
