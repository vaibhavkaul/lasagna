// Package tmux runs tmux commands against one server socket.
package tmux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/shell"
)

// Tmux is one tmux server, named by its -L socket.
type Tmux struct {
	Socket string
	// Config, when set, is passed as -f. Tests use /dev/null so a user's
	// tmux.conf can't change what they see.
	Config string
}

func (t Tmux) args(args []string) []string {
	base := []string{"-L", t.Socket}
	if t.Config != "" {
		base = append(base, "-f", t.Config)
	}
	return append(base, args...)
}

// Command builds a tmux command that runs outside any tmux the caller is in.
func (t Tmux) Command(args ...string) *exec.Cmd {
	c := exec.Command("tmux", t.args(args)...)
	c.Env = EnvWithoutTmux()
	return c
}

// RunTimeout bounds one Run: tmux answers at once, so a command still
// going is a server that stopped answering.
const RunTimeout = 30 * time.Second

// Run runs a tmux command and returns its output without the last newline.
func (t Tmux) Run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), RunTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, "tmux", t.args(args)...)
	c.Env = EnvWithoutTmux()
	c.WaitDelay = time.Second
	out, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// ListAllPanes preserves tab separators in formatted rows. Without -u, tmux
// can replace tabs with underscores when a service has no UTF-8 locale.
func (t Tmux) ListAllPanes(format string) (string, error) {
	return t.Run("-u", "list-panes", "-a", "-F", format)
}

// NoServer reports whether err means the server isn't running yet.
func NoServer(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "no server running") || strings.Contains(s, "error connecting")
}

// EnvWithoutTmux is the process environment minus TMUX and TMUX_PANE, so a
// command started from inside tmux talks to the server it names, not the one
// it runs in.
func EnvWithoutTmux() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// Quote quotes s for the shell command strings tmux runs.
func Quote(s string) string { return shell.Quote(s) }
