package agy

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

func TestLaunchAndResume(t *testing.T) {
	driver := Driver{}
	if info := driver.Info(); info.ID != agents.AGY || info.InstructionsFile != "AGENTS.md" {
		t.Fatalf("driver info = %+v", info)
	}
	bin := executable(t, "fake agy", `printf '%s\n' "$PWD" "$LASAGNA_WORK" "$LASAGNA_HOOK_SOCKET" "$LASAGNA_LAUNCH_ID" "$@"`)
	lasagna := executable(t, "lasagna's $hook", `printf '%s\n' "$LASAGNA_WORK" "$LASAGNA_HOOK_SOCKET" "$LASAGNA_LAUNCH_ID" "$@"; cat`)
	first := agents.LaunchContext{
		Folder: t.TempDir(), Executable: bin, LasagnaExecutable: lasagna,
		WorkID: "work-one", HookSocket: "/tmp/work-one.sock", LaunchID: "launch-one", Prompt: "Read the files",
	}
	second := agents.LaunchContext{
		Folder: t.TempDir(), Executable: bin, LasagnaExecutable: lasagna,
		WorkID: "work two", HookSocket: "/tmp/work two's $hook.sock", LaunchID: "launch-two",
	}
	for _, launch := range []*agents.LaunchContext{&first, &second} {
		folder, err := filepath.EvalSymlinks(launch.Folder)
		if err != nil {
			t.Fatal(err)
		}
		launch.Folder = folder
	}
	for _, launch := range []agents.LaunchContext{first, second} {
		cmd, err := driver.Launch(t.Context(), launch)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{launch.Folder, launch.WorkID, launch.HookSocket, launch.LaunchID}
		if launch.Prompt != "" {
			want = append(want, "--prompt-interactive", mcpInstructions+"\n\n"+launch.Prompt)
		}
		if got := runCLI(t, launch.Folder, cmd); got != strings.Join(want, "\n")+"\n" {
			t.Fatalf("launch of %q = %q", launch.WorkID, got)
		}
		assertConfig(t, launch)
	}

	first.LaunchID = "launch-three"
	cmd, err := driver.Resume(t.Context(), first, "exact-native-id")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{first.Folder, first.WorkID, first.HookSocket, first.LaunchID, "--conversation", "exact-native-id"}
	if got := runCLI(t, first.Folder, cmd); got != strings.Join(want, "\n")+"\n" {
		t.Fatalf("resume = %q", got)
	}
	assertConfig(t, first)
	assertConfig(t, second)
}

func TestResumeRequiresConversationID(t *testing.T) {
	folder := t.TempDir()
	_, err := (Driver{}).Resume(t.Context(), agents.LaunchContext{Folder: folder}, "  ")
	if !errors.Is(err, agents.ErrConversationIDRequired) {
		t.Fatalf("missing ID = %v, want %v", err, agents.ErrConversationIDRequired)
	}
	if _, err := os.Stat(filepath.Join(folder, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing ID touched workspace configuration: %v", err)
	}
}

func TestRetainsWorkspaceConfig(t *testing.T) {
	folder := t.TempDir()
	dir := filepath.Join(folder, ".agents")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(dir, "mcp_config.json")
	hookPath := filepath.Join(dir, "hooks.json")
	for path, body := range map[string]string{
		mcpPath:  `{"mcpServers":{"custom":{"command":"other-tool"}},"setting":123}`,
		hookPath: `{"custom":{"enabled":false}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	launch := agents.LaunchContext{Folder: folder, Executable: "/bin/agy", LasagnaExecutable: "/bin/lasagna"}
	if _, err := (Driver{}).Launch(t.Context(), launch); err != nil {
		t.Fatal(err)
	}
	var mcp struct {
		Setting int
		Servers map[string]struct{ Command string } `json:"mcpServers"`
	}
	readJSON(t, mcpPath, &mcp)
	if mcp.Setting != 123 || mcp.Servers["custom"].Command != "other-tool" || mcp.Servers["lasagna"].Command != launch.LasagnaExecutable {
		t.Fatalf("merged MCP config = %+v", mcp)
	}
	var hooks map[string]json.RawMessage
	readJSON(t, hookPath, &hooks)
	var custom struct{ Enabled *bool }
	if err := json.Unmarshal(hooks["custom"], &custom); err != nil || custom.Enabled == nil || *custom.Enabled {
		t.Fatalf("merged hooks config = %s, %v", hooks["custom"], err)
	}
}

func assertConfig(t *testing.T, launch agents.LaunchContext) {
	t.Helper()
	dir := filepath.Join(launch.Folder, ".agents")
	var mcp struct {
		Servers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
			Tools   map[string]struct{ Eager bool }
		} `json:"mcpServers"`
	}
	readJSON(t, filepath.Join(dir, "mcp_config.json"), &mcp)
	server := mcp.Servers["lasagna"]
	wantEnv := map[string]string{agents.WorkEnv: launch.WorkID, agents.HookSocketEnv: launch.HookSocket, agents.LaunchEnv: launch.LaunchID}
	if server.Command != launch.LasagnaExecutable || !reflect.DeepEqual(server.Args, []string{"mcp"}) ||
		!reflect.DeepEqual(server.Env, wantEnv) || !server.Tools["work_get"].Eager || !server.Tools["repo_add"].Eager {
		t.Fatalf("workspace MCP server = %+v", server)
	}

	var hooks map[string]map[string][]struct{ Command string }
	readJSON(t, filepath.Join(dir, "hooks.json"), &hooks)
	for _, event := range []string{"SessionStart", "PreInvocation"} {
		handlers := hooks["lasagna-conversation"][event]
		if len(handlers) != 1 {
			t.Fatalf("%s handlers = %+v", event, handlers)
		}
		payload := `{"hookEventName":"` + event + `","conversationId":"native-id"}`
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", handlers[0].Command)
		cmd.Env = append(os.Environ(), agents.WorkEnv+"=shared-work", agents.HookSocketEnv+"=/shared.sock", agents.LaunchEnv+"=shared-launch")
		cmd.Stdin = strings.NewReader(payload)
		got, err := cmd.CombinedOutput()
		want := strings.Join([]string{launch.WorkID, launch.HookSocket, launch.LaunchID, "hook", "agent-agy", payload}, "\n")
		if err != nil || string(got) != want {
			t.Fatalf("%s hook = %q, %v, want %q", event, got, err, want)
		}
	}
	if rule, err := os.ReadFile(filepath.Join(dir, "rules", "lasagna-mcp.md")); err != nil ||
		!strings.Contains(string(rule), "trigger: always_on") || !strings.Contains(string(rule), mcpInstructions) {
		t.Fatalf("workspace MCP instructions = %q, %v", rule, err)
	}
}

func runCLI(t *testing.T, folder string, command agents.Command) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), command.Executable, command.Args...)
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), command.Env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fake agy: %v\n%s", err, out)
	}
	return string(out)
}

func executable(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func readJSON(t *testing.T, path string, target any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func TestScopedFolderTrustOnLaunchAndResume(t *testing.T) {
	folder := filepath.Join(t.TempDir(), `work with a "quote" and $`)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	launch := agents.LaunchContext{
		Folder: folder, TrustedFolder: folder, Executable: "/bin/agy", LasagnaExecutable: "/bin/lasagna",
		Prompt: "Hello Antigravity", TerminalMode: "dark",
	}
	fresh, err := (Driver{}).Launch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := (Driver{}).Resume(t.Context(), launch, "exact-id")
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []agents.Command{fresh, resumed} {
		if len(cmd.Args) != 4 || cmd.Args[2] != "--settings" {
			t.Fatalf("args = %v", cmd.Args)
		}
		var settings map[string]any
		if err := json.Unmarshal([]byte(cmd.Args[3]), &settings); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"trustedWorkspaces": []any{folder}, "colorScheme": "dark"}
		if !reflect.DeepEqual(settings, want) {
			t.Errorf("settings = %v, want %v", settings, want)
		}
	}
}

func TestTerminalThemeWithoutFolderTrust(t *testing.T) {
	launch := agents.LaunchContext{
		Folder: t.TempDir(), Executable: "/bin/agy", LasagnaExecutable: "/bin/lasagna",
		TerminalMode: "light",
	}
	cmd, err := (Driver{}).Launch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--settings", `{"colorScheme":"light"}`}; !reflect.DeepEqual(cmd.Args, want) {
		t.Errorf("args = %v, want %v", cmd.Args, want)
	}
	launch.TerminalMode = "system"
	cmd, err = (Driver{}).Launch(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmd.Args) != 0 {
		t.Errorf("invalid theme produced args %v", cmd.Args)
	}
}
