package agents

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DiscoverCLI probes only executables from the daemon's PATH. Login checks
// are non-interactive. Do not return account details or stderr to clients.
func DiscoverCLI(ctx context.Context, name string) Discovery {
	d := Discovery{SignIn: SignInUnknown}
	path, err := exec.LookPath(name)
	if err != nil {
		return d
	}
	d.Executable = path
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.WaitDelay = 250 * time.Millisecond
		b, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(b)), err
	}
	if out, e := run("--version"); e == nil {
		for _, line := range strings.Split(out, "\n") {
			if line != "" && !strings.HasPrefix(line, "WARNING:") && len(line) < 120 {
				d.Version = line
				break
			}
		}
	}
	var args []string
	switch filepath.Base(name) {
	case "agy":
		args = []string{"login", "--status"}
	case "codex":
		args = []string{"login", "status"}
	case "claude":
		args = []string{"auth", "status", "--json"}
	default:
		return d
	}
	out, err := run(args...)
	if err == nil {
		d.SignIn = SignInSignedIn
	} else if strings.Contains(strings.ToLower(out), "not logged in") || strings.Contains(strings.ToLower(out), "not signed in") || strings.Contains(out, `"loggedIn": false`) {
		d.SignIn = SignInSignedOut
	}
	return d
}
