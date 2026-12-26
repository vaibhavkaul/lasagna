package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	isMuse := filepath.Base(name) == "muse"
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.WaitDelay = 250 * time.Millisecond
		if isMuse {
			cmd.Env = append(cmd.Environ(), "MUSE_NO_AUTO_UPDATE=1", "NO_COLOR=1")
		}
		return cmd
	}
	run := func(args ...string) (string, error) {
		cmd := command(args...)
		if isMuse {
			out, err := cmd.Output()
			return strings.TrimSpace(string(out)), err
		}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, e := run("--version"); e == nil {
		for _, line := range strings.Split(out, "\n") {
			if line != "" && !strings.HasPrefix(line, "WARNING:") && len(line) < 120 {
				d.Version = line
				break
			}
		}
	}
	if isMuse {
		d.SignIn = discoverMuseSignIn(ctx, command("usage", "--json"))
		return d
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

// Muse reports its account usage as a versioned JSON response. A missing
// allowance can still be an authenticated response. Keep the data private
// and return unknown for any unrecognized output or command failure.
func discoverMuseSignIn(ctx context.Context, cmd *exec.Cmd) SignInState {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		return SignInUnknown
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && (museNotLoggedIn(string(stdout)) || museNotLoggedIn(stderr.String())) {
			return SignInSignedOut
		}
		return SignInUnknown
	}
	var usage struct {
		SchemaVersion int             `json:"schemaVersion"`
		Allowance     json.RawMessage `json:"allowance"`
		Reason        string          `json:"reason"`
	}
	if json.Unmarshal(stdout, &usage) != nil || usage.SchemaVersion != 1 {
		return SignInUnknown
	}
	if usage.Reason == "no_allowance" && string(usage.Allowance) == "null" {
		return SignInSignedIn
	}
	if usage.Reason == "" {
		type period struct {
			UsedPercent *float64 `json:"usedPercent"`
		}
		var allowance struct {
			Window period `json:"window"`
			Weekly period `json:"weekly"`
		}
		if json.Unmarshal(usage.Allowance, &allowance) == nil &&
			(allowance.Window.UsedPercent != nil || allowance.Weekly.UsedPercent != nil) {
			return SignInSignedIn
		}
	}
	return SignInUnknown
}

func museNotLoggedIn(output string) bool {
	const message = "not logged in: run `muse login` first"
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimPrefix(strings.TrimSpace(line), "muse usage: ") == message {
			return true
		}
	}
	return false
}
