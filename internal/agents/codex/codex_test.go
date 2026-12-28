package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

const fakeCLI = `#!/bin/sh
if [ "$1" = "--version" ]; then
    printf '%s\n' 'codex-cli 0.180.0-test'
    exit 0
fi
printf '%s\n' "$LASAGNA_WORK" "$LASAGNA_HOOK_SOCKET" "$LASAGNA_LAUNCH_ID" "$@"
`

func writeTestFile(t *testing.T, path, contents string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

func runCommand(t *testing.T, launch agents.LaunchContext, command agents.Command) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), command.Executable, command.Args...)
	cmd.Dir = launch.Folder
	cmd.Env = append(os.Environ(), command.Env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run test command: %v\n%s", err, out)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
}

func TestLaunchAndResume(t *testing.T) {
	bin := t.TempDir()
	codex := filepath.Join(bin, "codex")
	lasagna := filepath.Join(bin, `Lasagna's "$app"`)
	writeTestFile(t, codex, fakeCLI, 0o700)
	writeTestFile(t, lasagna, fakeCLI, 0o700)
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", t.TempDir())
	driver := Driver{}
	if info := driver.Info(); info.ID != agents.Codex || info.InstructionsFile != "AGENTS.md" || info.Capabilities != (agents.Capabilities{Chat: true}) {
		t.Fatalf("unexpected driver info: %+v", info)
	}
	if discovery := driver.Discover(t.Context()); discovery.Executable != codex || discovery.Version == "" {
		t.Fatalf("unexpected discovery: %+v", discovery)
	}
	start := agents.LaunchContext{
		Folder:            t.TempDir(),
		WorkID:            "first",
		LaunchID:          "first-launch",
		HookSocket:        "/tmp/first socket",
		LasagnaExecutable: lasagna,
		Prompt:            "--resume is part of the prompt",
	}
	encoded, _ := json.Marshal(lasagna)
	override := `mcp_servers.lasagna={command=` + string(encoded) + `,args=["mcp"],env_vars=["LASAGNA_WORK","LASAGNA_HOOK_SOCKET","LASAGNA_LAUNCH_ID"]}`
	command, err := driver.Launch(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{start.WorkID, start.HookSocket, start.LaunchID, "-c", override, "--", start.Prompt}
	if got := runCommand(t, start, command); !slices.Equal(got, want) {
		t.Fatalf("launch = %q, want %q", got, want)
	}
	hookPath := filepath.Join(start.Folder, ".codex", "hooks.json")
	hookData, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(hookData, &config); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		groups := config.Hooks[event]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s hook configuration = %+v", event, groups)
		}
		handler := groups[0].Hooks[0]
		want := []string{start.WorkID, start.HookSocket, start.LaunchID, "hook", "agent-codex"}
		got := runCommand(t, start, agents.Command{Executable: "/bin/sh", Args: []string{"-c", handler.Command}, Env: command.Env})
		if !slices.Equal(got, want) {
			t.Fatalf("%s hook invocation = %q, want %q", event, got, want)
		}
	}

	resumed := start
	resumed.LaunchID = "second-launch"
	resumed.Executable = codex
	conversationID := "--last"
	command, err = driver.Resume(t.Context(), resumed, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{resumed.WorkID, resumed.HookSocket, resumed.LaunchID, "resume", "-c", override, "--", conversationID}
	if got := runCommand(t, resumed, command); !slices.Equal(got, want) {
		t.Fatalf("resume = %q, want %q", got, want)
	}
	after, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, hookData) {
		t.Fatal("resuming changed the hook configuration")
	}
	if _, err := driver.Resume(t.Context(), resumed, " "); !errors.Is(err, agents.ErrConversationIDRequired) {
		t.Fatalf("resume without ID = %v", err)
	}

	blank := start
	blank.Folder, blank.WorkID, blank.Prompt = t.TempDir(), "second", ""
	blank.LaunchID, blank.HookSocket = "blank-launch", "/tmp/second socket"
	command, err = driver.Launch(t.Context(), blank)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{blank.WorkID, blank.HookSocket, blank.LaunchID, "-c", override}
	if got := runCommand(t, blank, command); !slices.Equal(got, want) {
		t.Fatalf("blank launch = %q, want %q", got, want)
	}
	if files, err := os.ReadDir(os.Getenv("CODEX_HOME")); err != nil || len(files) != 0 {
		t.Fatalf("unexpected global configuration changes: %v, %v", files, err)
	}
}

func TestWriteHooksKeepsExistingHooks(t *testing.T) {
	folder := t.TempDir()
	settings := filepath.Join(folder, ".codex")
	if err := os.Mkdir(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(settings, "hooks.json")
	writeTestFile(t, path, `{
	  "description": "Personal hooks",
	  "hooks": {
	    "SessionStart": [{"hooks":[{"type":"command","command":"read-memo"}]}],
	    "Stop": [{"hooks":[{"type":"command","command":"save-memo"}]}]
	  }
	}`, 0o600)
	for _, path := range []string{"/my old path/lasagna", "/my new path/lasagna"} {
		if err := writeHooks(folder, path, true); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Personal hooks", "read-memo", "save-memo"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("existing configuration %q was lost: %s", want, data)
		}
	}
	if bytes.Contains(data, []byte("old path")) || bytes.Count(data, []byte("new path")) != 3 || bytes.Count(data, []byte("hook native-repo-guard")) != 1 {
		t.Fatalf("old Lasagna hooks were not replaced: %s", data)
	}
}

func TestLaunchRequiresAbsoluteLasagnaPathForMCP(t *testing.T) {
	launch := agents.LaunchContext{
		WorkID: "work", Folder: t.TempDir(), Executable: "/test/bin/codex",
		HookSocket: "/socket", LasagnaExecutable: "lasagna",
	}
	if _, err := (Driver{}).Launch(context.Background(), launch); err == nil {
		t.Fatal("accepted a relative Lasagna path")
	}
}

func TestManagedFolderTrust(t *testing.T) {
	folder := `/Users/a/.lasagna/work/"quoted" folder`
	launch := agents.LaunchContext{Executable: "/bin/codex", Folder: folder, TrustedFolder: folder}
	const override = `projects={"/Users/a/.lasagna/work/\"quoted\" folder"={trust_level="trusted"}}`
	created, err := (Driver{}).Launch(t.Context(), launch)
	if err != nil || !slices.Equal(created.Args, []string{"-c", override}) {
		t.Fatalf("launch = %q, %v", created.Args, err)
	}
	resumed, err := (Driver{}).Resume(t.Context(), launch, "session")
	if err != nil || !slices.Equal(resumed.Args, []string{"resume", "-c", override, "--", "session"}) {
		t.Fatalf("resume = %q, %v", resumed.Args, err)
	}
}

func TestTerminalModeAndFolderTrust(t *testing.T) {
	for _, mode := range []string{"light", "dark", "unknown"} {
		l := agents.LaunchContext{TerminalMode: mode, Folder: "/managed/work/w-1", TrustedFolder: "/managed/work/w-1", Executable: "codex"}
		for _, id := range []string{"", "session"} {
			var c agents.Command
			var err error
			if id == "" {
				c, err = Driver{}.Launch(context.Background(), l)
			} else {
				c, err = Driver{}.Resume(context.Background(), l, id)
			}
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Join(c.Args, " ")
			if !strings.Contains(args, `projects={"/managed/work/w-1"={trust_level="trusted"}}`) || strings.Contains(args, "bypass") {
				t.Fatal(args)
			}
			if mode == "unknown" {
				if strings.Contains(args, "tui.theme") {
					t.Fatal(args)
				}
			} else if !slices.Contains(c.Args, `tui.theme="base16-ocean-`+mode+`"`) {
				t.Fatal(args)
			}
		}
	}
}
