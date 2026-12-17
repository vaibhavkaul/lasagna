// Package stop ends everything Lasagna runs (the agents, the daemon and the
// tmux server) and keeps every work, worktree and record, so starting
// again and pressing Enter on a work resumes it.
package stop

import (
	"fmt"
	"io"
	"os/signal"
	"strings"
	"syscall"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/uninstall"
)

// Plan is what stopping would end.
type Plan struct {
	Home, Socket string
	// Daemon: the daemon answered. Tmux: its tmux server has sessions.
	Daemon, Tmux bool
	// Agents runs, of which Working are mid-task and Waiting wait on the
	// user; Approvals are the requests for a yes that would be declined.
	Agents, Working, Waiting, Approvals int
}

// Prepare looks at what runs. list reads the daemon's works, and fails
// when no daemon answers.
func Prepare(home, socket string, list func() ([]api.Work, error)) Plan {
	p := Plan{Home: home, Socket: socket}
	if works, err := list(); err == nil {
		p.Daemon = true
		for _, w := range works {
			switch w.Status {
			case api.StatusEnded, api.StatusQueued, api.StatusCompleted:
				continue
			case api.StatusWorking:
				p.Working++
			case api.StatusNeedsInput:
				p.Waiting++
			}
			p.Agents++
			p.Approvals += len(w.Approvals)
		}
	}
	if out, err := (tmux.Tmux{Socket: socket}).Run("list-sessions", "-F", "#{session_name}"); err == nil && strings.TrimSpace(out) != "" {
		p.Tmux = true
	}
	return p
}

// Running reports whether there is anything to stop.
func (p Plan) Running() bool { return p.Daemon || p.Tmux }

// Describe says what stopping ends and what it keeps.
func (p Plan) Describe(w io.Writer) {
	if !p.Running() {
		fmt.Fprintln(w, "Lasagna isn't running: nothing to stop.")
		return
	}
	fmt.Fprintln(w, "Stopping Lasagna ends:")
	if p.Agents > 0 {
		fmt.Fprintf(w, "  %s (%d working, %d waiting on you)\n", plural(p.Agents, "agent"), p.Working, p.Waiting)
	}
	if p.Approvals > 0 {
		fmt.Fprintf(w, "  %s waiting for your OK, which will be declined\n", plural(p.Approvals, "request"))
	}
	if p.Daemon {
		fmt.Fprintln(w, "  the daemon")
	}
	if p.Tmux {
		fmt.Fprintf(w, "  the tmux server on socket %q and every session on it\n", p.Socket)
	}
	fmt.Fprintln(w, "Works, worktrees, branches and records are kept: start Lasagna again and open a work to resume its agent.")
}

// Run ends the tmux server, so the agents end with it, then the daemon.
// Run from a pane on that server, this process loses its terminal along
// with it, so it ignores the hangup to finish the job.
func Run(p Plan, w io.Writer) error {
	signal.Ignore(syscall.SIGHUP)
	if _, err := (tmux.Tmux{Socket: p.Socket}).Run("kill-server"); err != nil && !tmux.NoServer(err) &&
		!strings.Contains(err.Error(), "no server") && !strings.Contains(err.Error(), "No such file") {
		return err
	} else if err == nil {
		fmt.Fprintln(w, "Ended the agents and the tmux server.")
	}
	stopped, err := uninstall.StopDaemon(p.Home)
	if err != nil {
		return err
	}
	if stopped {
		fmt.Fprintln(w, "Stopped the daemon.")
	}
	return nil
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
