// Package tmux runs tmux commands against one server socket.
package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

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

// Run runs a tmux command and returns its output without the last newline.
func (t Tmux) Run(args ...string) (string, error) {
	out, err := t.Command(args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimRight(string(out), "\n"), nil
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
