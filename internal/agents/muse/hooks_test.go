package muse

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

func TestRepoGuardMergesProjectHooksOnLaunchAndResume(t *testing.T) {
	work := t.TempDir()
	configDir := filepath.Join(work, ".muse")
	if err := os.Mkdir(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "hooks.json")
	const existing = `{"description":"keep","hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"read-check"}]}],"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"post-check"}]}]}}`
	if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	driver := Driver{}
	launch := agents.LaunchContext{WorkID: "work's id", Executable: "/bin/muse", LasagnaExecutable: "/opt/Lasagna's App/lasagna", Folder: work, TrustedFolder: work, HookSocket: "/tmp/hook.sock"}
	if _, err := driver.Launch(t.Context(), launch); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.Resume(t.Context(), launch, "resume-id"); err != nil {
		t.Fatal(err)
	}
	launch.HookSocket = "/tmp/new hook's socket"
	if _, err := driver.Resume(t.Context(), launch, "resume-id"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Description string
		Hooks       map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	pre, post := config.Hooks["PreToolUse"], config.Hooks["PostToolUse"]
	if config.Description != "keep" || len(pre) != 2 || len(post) != 1 {
		t.Fatalf("merged hooks = %s", data)
	}
	if pre[0].Hooks[0].Command != "read-check" || post[0].Hooks[0].Command != "post-check" {
		t.Fatalf("existing hooks changed: %s", data)
	}
	guard := pre[1]
	wantCommand := shell.Quote(launch.LasagnaExecutable) + " hook native-repo-guard " + shell.Quote(launch.WorkID) + " " + shell.Quote(launch.HookSocket)
	if len(guard.Hooks) != 1 || guard.Hooks[0].Type != "command" || guard.Hooks[0].Command != wantCommand {
		t.Fatalf("guard = %+v", guard)
	}
	match := regexp.MustCompile(guard.Matcher)
	for _, name := range []string{"Bash", "bash", "shell", "edit_file", "write_file", "apply_patch"} {
		if !match.MatchString(name) {
			t.Errorf("guard did not match %s", name)
		}
	}
	if match.MatchString("read_file") || match.MatchString("mcp__test__shell") {
		t.Fatal("guard matched an unrelated tool")
	}
}

func TestRepoGuardLeavesUntrustedAndSymlinkPathsAlone(t *testing.T) {
	work, elsewhere := t.TempDir(), t.TempDir()
	launch := agents.LaunchContext{WorkID: "work", LasagnaExecutable: "/bin/lasagna", Folder: work, HookSocket: "/tmp/hook.sock", TrustedFolder: elsewhere}
	if err := configureRepoGuard(launch); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(work, ".muse")
	if _, err := os.Lstat(project); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("untrusted configuration was touched: %v", err)
	}
	launch.TrustedFolder = work
	if err := os.Symlink(elsewhere, project); err != nil {
		t.Fatal(err)
	}
	if err := configureRepoGuard(launch); err == nil {
		t.Fatal("followed a symlinked .muse directory")
	}
	if err := os.Remove(project); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(elsewhere, "hooks.json")
	if err := os.WriteFile(otherFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherFile, filepath.Join(project, "hooks.json")); err != nil {
		t.Fatal(err)
	}
	if err := configureRepoGuard(launch); err == nil {
		t.Fatal("accepted a symlinked hooks.json")
	}
	data, err := os.ReadFile(otherFile)
	if err != nil || string(data) != "{}" {
		t.Fatalf("outside file changed: %q, %v", data, err)
	}
}
