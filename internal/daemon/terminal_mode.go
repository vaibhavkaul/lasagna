package daemon

import (
	"context"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/theme"
)

// Resolve before the first terminal frame. Detached tmux panes have no
// attached client to answer a CLI's initial background colour query.
func (s *Server) terminalMode() string {
	a := s.appearance()
	dark := a.Mode != theme.ModeLight
	if a.Mode == theme.ModeSystem && runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		// macOS leaves AppleInterfaceStyle unset in light mode.
		style, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleInterfaceStyle").Output()
		if err == nil || (ctx.Err() == nil && isDefaultsMissing(err)) {
			dark = strings.EqualFold(strings.TrimSpace(string(style)), "dark")
		}
	}
	t, _ := theme.Get(a.Theme)
	return t.For(dark).TerminalMode()
}

func isDefaultsMissing(err error) bool {
	exit, ok := err.(*exec.ExitError)
	return ok && exit.ExitCode() == 1
}

// Keep this hint on the request. A shared node may launch concurrent works
// for different displays and must not save the main's appearance as its own.
func (s *Server) forwardTerminalMode(req *api.NodeHTTP) {
	if req.Method != http.MethodPost || (req.Path != "/works" && !strings.HasSuffix(req.Path, "/start") && !strings.HasSuffix(req.Path, "/resume")) {
		return
	}
	q, _ := url.ParseQuery(req.Query)
	q.Set("terminal_mode", s.terminalMode())
	req.Query = q.Encode()
}
