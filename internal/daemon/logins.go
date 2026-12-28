package daemon

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
)

// A joined machine's agents use its own Claude, gh and Jira logins, so the
// main can't see when one runs out. The node checks them when it connects
// and every so often, and tells the main.

// LoginRunner runs a command and returns its output; tests replace it.
type LoginRunner func(name string, args ...string) (string, error)

const loginTimeout = 15 * time.Second

func runLogin(name string, args ...string) (string, error) {
	if name == claudebin.Name {
		name = claudebin.Path()
	}
	if _, err := exec.LookPath(name); err != nil {
		return "", errNotInstalled
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if ctx.Err() != nil {
		return "", errTimedOut
	}
	return strings.TrimSpace(string(out)), err
}

type loginErr string

func (e loginErr) Error() string { return string(e) }

const (
	errNotInstalled = loginErr("not installed")
	errTimedOut     = loginErr("timed out")
	githubLoggedOut = "gh logged out"
)

// LoginProblems checks Claude Code's and gh's logins with run, as setup
// does. A tool that isn't installed, or a check that timed out, isn't
// reported.
func LoginProblems(run LoginRunner) []string {
	var out []string
	if res, err := run("claude", "auth", "status", "--json"); err != errNotInstalled && err != errTimedOut {
		var st struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(res), &st) != nil || !st.LoggedIn {
			out = append(out, api.ClaudeLoggedOut)
		}
	}
	if _, err := run("gh", "auth", "status"); err != nil && err != errNotInstalled && err != errTimedOut {
		out = append(out, githubLoggedOut)
	}
	return out
}

var (
	loginsMu sync.Mutex
	loginsBy = map[*Server][]string{} // what each node last found
)

// cachedLogins is what this machine last found, for its hello.
func (s *Server) cachedLogins() []string {
	loginsMu.Lock()
	defer loginsMu.Unlock()
	return loginsBy[s]
}

func (s *Server) checkLogins() []string {
	check := s.LoginCheck
	if check == nil {
		check = func() []string { return LoginProblems(runLogin) }
	}
	found := check()
	loginsMu.Lock()
	loginsBy[s] = found
	loginsMu.Unlock()
	return found
}

// watchLogins checks this machine's logins now and every LoginEvery, and
// tells the main each time, until ctx ends. It runs beside the connection,
// so a slow check never holds anything up.
func (s *Server) watchLogins(ctx context.Context, c *websocket.Conn) {
	every := s.LoginEvery
	if every == 0 {
		every = 10 * time.Minute
	}
	for {
		body, _ := json.Marshal(api.NodeInfo{Logins: s.checkLogins()})
		if ctx.Err() != nil {
			return
		}
		_ = wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "logins", Body: body})
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
