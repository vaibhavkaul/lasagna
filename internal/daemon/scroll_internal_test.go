package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// modeTmux puts a tmux on PATH whose pane is in copy mode after copy-mode
// and out of it after cancel. Its live screen shows "live", the history
// "history". It returns every call made, one per line.
func modeTmux(t *testing.T) func() string {
	t.Helper()
	dir := t.TempDir()
	mode, calls := filepath.Join(dir, "mode"), filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> "` + calls + `"
case "$*" in
*display-message*)
  if [ -f "` + mode + `" ]; then echo "80 24 0 0 1 1 7"; else echo "80 24 0 0 1 0"; fi
  echo live ;;
*capture-pane*-S*) echo history ;;
*copy-mode*) touch "` + mode + `" ;;
*"-X cancel"*) rm -f "` + mode + `" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(calls)
		return string(b)
	}
}

// screens runs v's frame loop and hands each frame to the returned channel.
func screens(t *testing.T, v *paneView) <-chan Screen {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	out := make(chan Screen, 256)
	go func() {
		_ = v.frames(ctx, func(b []byte) error {
			var f Screen
			_ = json.Unmarshal(b, &f)
			out <- f
			return nil
		})
	}()
	return out
}

func waitScreen(t *testing.T, frames <-chan Screen, ok func(Screen) bool, what string) Screen {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f := <-frames:
			if ok(f) {
				return f
			}
		case <-deadline:
			t.Fatalf("no frame %s", what)
		}
	}
}

// Scrolling puts the pane in copy mode and scrolls it, a fast wheel's
// events going in as few tmux calls; the frames then come from the
// history; typing leaves copy mode before the keys go in.
func TestScrollEntersCopyModeAndTypingLeavesIt(t *testing.T) {
	calls := modeTmux(t)
	s := &Server{Tmux: tmux.Tmux{Socket: "lasagna-fixture-test"}}
	v := newPaneView(s, "w", "%1")
	frames := screens(t, v)
	waitScreen(t, frames, func(f Screen) bool { return len(f.Text) > 0 && f.Text[0] == "live" }, "showing the live screen")

	for range 20 {
		v.scroll(-3)
	}
	f := waitScreen(t, frames, func(f Screen) bool { return f.Scrolled }, "scrolled back")
	if f.Text[0] != "history" || f.Back != 7 || f.Cursor {
		t.Fatalf("scrolled frame = %+v, want the history 7 lines back, no cursor", f)
	}
	log := calls()
	if !strings.Contains(log, "capture-pane -p -e -t %1 -S -7 -E 16") {
		t.Fatalf("frames didn't read the scrolled-to history:\n%s", log)
	}
	ups := regexp.MustCompile(`copy-mode -e -t %1 ; send-keys -t %1 -X -N (\d+) scroll-up`).FindAllStringSubmatch(log, -1)
	total := 0
	for _, m := range ups {
		n, _ := strconv.Atoi(m[1])
		total += n
	}
	if total != 60 || len(ups) > 10 {
		t.Fatalf("20 wheel events of 3 lines made %d scroll calls for %d lines; want 60 lines in a few calls", len(ups), total)
	}

	v.input("x")
	waitScreen(t, frames, func(f Screen) bool { return !f.Scrolled }, "back to live")
	for deadline := time.Now().Add(3 * time.Second); !strings.Contains(log, "-H 78") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		log = calls()
	}
	cancel, typed := strings.Index(log, "send-keys -t %1 -X cancel"), strings.Index(log, "send-keys -t %1 -H 78")
	if cancel < 0 || typed < 0 || cancel > typed {
		t.Fatalf("want copy mode cancelled before the key went in:\n%s", log)
	}
}

// One look at real tmux, on its own socket: the wheel scrolls the pane's
// history, scrolling back down past the bottom leaves copy mode, and Esc's
// "live" leaves it too.
func TestScrollRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-%d-scroll", os.Getpid()), Config: "/dev/null"}
	t.Cleanup(func() {
		_, _ = tm.Run("kill-server")
		dir := os.Getenv("TMUX_TMPDIR")
		if dir == "" {
			dir = "/tmp"
		}
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), tm.Socket))
	})
	if _, err := tm.Run("new-session", "-d", "-s", "w", "-x", "80", "-y", "10", "seq 1 200; cat"); err != nil {
		t.Fatal(err)
	}
	v := newPaneView(&Server{Tmux: tm}, "w", "=w:")
	frames := screens(t, v)
	top := func(f Screen) string {
		if len(f.Text) == 0 {
			return ""
		}
		return strings.TrimSpace(f.Text[0])
	}
	live := waitScreen(t, frames, func(f Screen) bool { return strings.Contains(strings.Join(f.Text, "\n"), "200") }, "showing seq's end")

	v.scroll(-5)
	f := waitScreen(t, frames, func(f Screen) bool { return f.Scrolled }, "scrolled back")
	if want := strconv.Itoa(atoi(top(live)) - 5); top(f) != want || f.Back != 5 {
		t.Fatalf("scrolled 5 back: top line %q (%d back), want %q", top(f), f.Back, want)
	}
	v.scroll(9)
	f = waitScreen(t, frames, func(f Screen) bool { return !f.Scrolled }, "out of copy mode past the bottom")
	if top(f) != top(live) {
		t.Fatalf("top line %q after scrolling down, want the live %q", top(f), top(live))
	}
	v.scroll(-2)
	waitScreen(t, frames, func(f Screen) bool { return f.Scrolled }, "scrolled back again")
	v.live()
	waitScreen(t, frames, func(f Screen) bool { return !f.Scrolled && top(f) == top(live) }, "live after Esc")
}
