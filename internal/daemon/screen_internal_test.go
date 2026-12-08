package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// typingTmux puts a tmux on PATH whose pane shows what was typed into it:
// each send-keys -H appends its bytes (as hex) to the pane's one line. It
// returns a func that counts the send-keys and capture-pane calls made.
func typingTmux(t *testing.T) func() (sends, captures int) {
	t.Helper()
	dir := t.TempDir()
	pane := filepath.Join(dir, "pane")
	calls := filepath.Join(dir, "calls")
	script := `#!/bin/sh
case "$*" in
*send-keys*) echo s >> "` + calls + `"
  shift 6
  printf '%s' "$*" | tr -d ' ' >> "` + pane + `" ;;
*capture-pane*) echo c >> "` + calls + `"; echo "80 24 0 0 1"; cat "` + pane + `" 2>/dev/null; echo ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() (int, int) {
		b, _ := os.ReadFile(calls)
		return strings.Count(string(b), "s"), strings.Count(string(b), "c")
	}
}

// watch runs v's frame loop and hands each frame's first line to the
// returned channel.
func watch(t *testing.T, v *paneView) <-chan string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lines := make(chan string, 256)
	go func() {
		_ = v.frames(ctx, func(b []byte) error {
			var f Screen
			_ = json.Unmarshal(b, &f)
			line := ""
			if len(f.Text) > 0 {
				line = f.Text[0]
			}
			lines <- line
			return nil
		})
	}()
	return lines
}

// waitFrame waits for a frame whose line is want.
func waitFrame(t *testing.T, lines <-chan string, want string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case got := <-lines:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("no frame showing %q", want)
		}
	}
}

// A key typed into a pane shows in the next frame at once, not on the
// frame loop's next tick. The pane is a real tmux running cat, so a key
// echoes as soon as it is in. Each key is typed at a different point
// between two of the loop's idle looks; the test logs the key-to-frame
// times it saw.
func TestInputWakesFrames(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-%d-typing", os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() {
		_, _ = tm.Run("kill-server")
		dir := os.Getenv("TMUX_TMPDIR")
		if dir == "" {
			dir = "/tmp"
		}
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), tm.Socket))
	})
	if _, err := tm.Run("new-session", "-d", "-s", "w", "-x", "80", "-y", "24", "cat"); err != nil {
		t.Fatal(err)
	}
	s := &Server{Tmux: tm}
	v := newPaneView(s, "w", "=w:")
	lines := watch(t, v)
	waitFrame(t, lines, "")
	var took []time.Duration
	typed := ""
	for i := range 20 {
		time.Sleep(screenInterval + time.Duration(i*13%120)*time.Millisecond)
		start := time.Now()
		v.input("a")
		typed += "a"
		waitFrame(t, lines, typed)
		took = append(took, time.Since(start))
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	var sum time.Duration
	for _, d := range took {
		sum += d
	}
	mean, p50, worst := sum/time.Duration(len(took)), took[len(took)/2], took[len(took)-1]
	t.Logf("key to frame: mean %v, p50 %v, max %v", mean.Round(time.Millisecond), p50.Round(time.Millisecond), worst.Round(time.Millisecond))
	if p50 >= screenInterval/2 {
		t.Fatalf("p50 key to frame %v; want well under the %v tick", p50, screenInterval)
	}
}

// Keys typed faster than tmux takes them go in together, and the frame
// loop, woken by each, looks a bounded number of times rather than once
// per key.
func TestFastTypingCoalesces(t *testing.T) {
	calls := typingTmux(t)
	s := &Server{Tmux: tmux.Tmux{Socket: "lasagna-fixture-test"}}
	v := newPaneView(s, "w", "%1")
	lines := watch(t, v)
	waitFrame(t, lines, "")
	const keys = 40
	for range keys {
		v.input("a")
	}
	waitFrame(t, lines, strings.Repeat("61", keys))
	sends, captures := calls()
	t.Logf("%d keys: %d send-keys, %d captures", keys, sends, captures)
	if sends > keys/4 {
		t.Fatalf("%d keys made %d send-keys; want them batched", keys, sends)
	}
	// One look per batch typed and its follow-ups, plus the idle ticks.
	if captures > 4*sends+4 {
		t.Fatalf("%d send-keys made %d captures; want wakes coalesced", sends, captures)
	}
}
