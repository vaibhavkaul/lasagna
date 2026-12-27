package daemon_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// An interactive Codex can write the main conversation and a guardian
// rollout in the same process without either project hook being delivered.
func TestCodexMissingHooks(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires process file inspection")
	}
	c, _, s := startServer(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Keep tmux's shell alive unless the launch command explicitly execs.
	shell := filepath.Join(root, "launch-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/sh -c \"$2\n:\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("CODEX_HOME", root)
	day := filepath.Join(root, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(day, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("cp", exe, filepath.Join(root, "codex")).Run(); err != nil {
		t.Fatal(err)
	}
	const lead = "01234567-89ab-4def-8000-000000000001"
	const child = "01234567-89ab-4def-8000-000000000002"
	script := fmt.Sprintf(`#!/bin/sh
exec 8>>"%s/rollout-2026-01-01T11-22-33-%s.jsonl"
exec 9>>"%s/rollout-2026-01-01T11-22-34-%s.jsonl"
printf '{"type":"session_meta","payload":{"id":"%s","source":"cli","originator":"codex-tui","cwd":"%%s"}}\n' "$PWD" >&8
echo '{"type":"event_msg","payload":{"type":"user_message","message":"Hello"}}' >&8
echo '{"type":"event_msg","payload":{"type":"agent_message","message":"Hi"}}' >&8
printf '{"type":"session_meta","payload":{"id":"%s","source":{"subagent":"guardian"},"cwd":"%%s"}}\n' "$PWD" >&9
printf '%%s\n' "$LASAGNA_LAUNCH_ID" "$LASAGNA_WORK" "$@" > "$LASAGNA_LAUNCH_ID.args"
export LASAGNA_TEST_CODEX_STUB=1
exec "%s/codex" -test.run=^TestCodexWriterStub$
`, day, lead, day, child, lead, child, root)
	if err := os.WriteFile(filepath.Join(s.StateDir, "bin", "codex"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	launch, _ := readLaunch(t, w, "")
	if p, err := c.Chat(w.ID, "", 10); err != nil || len(p.Items) != 0 {
		t.Fatalf("chat before discovery = %+v, %v", p, err)
	}

	// A different launch's live pane must not be able to claim this work.
	if err := s.Store.BeginAgentLaunch(w.ID, "replacement"); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	if got, err := s.Store.Get(w.ID); err != nil || got.AgentSessionID != "" {
		t.Fatal("stale launch bound", got.AgentSessionID, err)
	}
	if err := s.Store.BeginAgentLaunch(w.ID, launch); err != nil {
		t.Fatal(err)
	}
	// tmux may still report the shell briefly after exec.
	for deadline := time.Now().Add(3 * time.Second); ; {
		s.Reap()
		got, err := s.Store.Get(w.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.AgentSessionID == lead {
			break
		}
		if got.AgentSessionID != "" || time.Now().After(deadline) {
			logCodexRecoveryFixture(t, s.Tmux, root, got, launch, lead)
			t.Fatalf("recovered %q, want main conversation", got.AgentSessionID)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if p, err := c.Chat(w.ID, "", 10); err != nil || len(p.Items) != 2 || p.Items[0].Text != "Hello" || p.Items[1].Markdown != "Hi" {
		t.Fatalf("chat after recovery = %+v, %v", p, err)
	}
	if err := c.Hook(api.Hook{Work: w.ID, Event: "agent-codex", LaunchID: launch, Payload: map[string]any{"session_id": child}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Store.Get(w.ID); err != nil || got.AgentSessionID != lead {
		t.Fatal("late hook replaced lead", got.AgentSessionID, err)
	}
}

func logCodexRecoveryFixture(t *testing.T, tm tmux.Tmux, root string, w api.Work, launch, lead string) {
	t.Helper()
	t.Logf("work ID=%q session=%q folder=%q agent=%q status=%q launch=%q", w.ID, w.Session, w.Folder, w.Agent, w.Status, launch)
	version, err := tm.Run("-V")
	t.Logf("tmux version: %q (%v)", version, err)
	const paneFormat = "#{session_name}\t#{pane_id}\t#{@lasagna_agent}\t#{LASAGNA_WORK}\t#{LASAGNA_LAUNCH_ID}\t#{pane_current_command}\t#{pane_pid}"
	rows, err := tm.ListAllPanes(paneFormat)
	t.Logf("tmux session, pane, agent pane, work, launch, command, PID: %q (%v)", rows, err)
	for _, row := range strings.Split(rows, "\n") {
		f := strings.Split(row, "\t")
		if len(f) != 7 || f[0] != w.Session {
			continue
		}
		pane, err := tm.Run("-u", "display-message", "-p", "-t", f[1], paneFormat)
		t.Logf("tmux display-message: %q (%v)", pane, err)
	}
	home, homeErr := os.UserHomeDir()
	path, pathErr := codex.TranscriptPath(home, lead)
	t.Logf("home lookup error=%v, CODEX_HOME matches fixture=%t, transcript=%q (%v)", homeErr, os.Getenv("CODEX_HOME") == root, path, pathErr)
	if pathErr == nil && strings.HasPrefix(path, root+string(filepath.Separator)) {
		header, err := os.ReadFile(path)
		t.Logf("fixture rollout header: %q (%v)", strings.SplitN(string(header), "\n", 2)[0], err)
	}
	marker, err := os.ReadFile(filepath.Join(root, "writer.pid"))
	t.Logf("fixture writer PID: %q (%v)", marker, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(marker)))
	if err != nil || runtime.GOOS != "linux" {
		return
	}
	proc := fmt.Sprintf("/proc/%d", pid)
	if path, err := os.Readlink(filepath.Join(proc, "exe")); path != filepath.Join(root, "codex") {
		t.Logf("writer executable did not match fixture (readlink error=%v)", err)
		return
	}
	for _, name := range []string{"stat", "fdinfo/8", "fdinfo/9"} {
		data, err := os.ReadFile(filepath.Join(proc, name))
		t.Logf("writer /proc %s: %q (%v)", name, data, err)
	}
	for _, name := range []string{"cwd", "fd/8", "fd/9"} {
		value, err := os.Readlink(filepath.Join(proc, name))
		t.Logf("writer /proc %s: %q (%v)", name, value, err)
	}
	t.Logf("direct LiveSession on fixture writer PID: %q", codex.LiveSession(home, w.Folder, pid))
}

// Keep the fixture's rollout descriptors open under a process named codex.
func TestCodexWriterStub(t *testing.T) {
	if os.Getenv("LASAGNA_TEST_CODEX_STUB") == "1" {
		if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "writer.pid"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
	}
}
