// Package update helps `lasagna update` and a starting daemon: it lists
// the approvals an update would lose, and closes the panes older versions
// put beside every agent (the rail, the work pane and the home session's
// welcome), which the terminal UI they belonged to no longer runs. Agent
// panes are never touched, so Claude keeps running.
package update

import (
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// roleOption is the pane option older versions named their own panes by.
const roleOption = "@lasagna_role"

// oldRoles are the roles of those panes.
var oldRoles = map[string]bool{"rail": true, "workpane": true, "welcome": true}

// startCommand matches the start command of such a pane made before panes
// carried roleOption: the binary, then only the role.
var startCommand = regexp.MustCompile(`^'?[^' ]*lasagna'? (rail|workpane|welcome)$`)

// oldPanes lists the panes older versions of Lasagna ran beside the
// agents: ones marked with roleOption, and older ones by their start
// command.
func oldPanes(t tmux.Tmux) ([]string, error) {
	out, err := t.Run("list-panes", "-a", "-F", "#{pane_id}\t#{"+roleOption+"}\t#{pane_start_command}")
	if err != nil {
		if tmux.NoServer(err) {
			return nil, nil
		}
		return nil, err
	}
	var panes []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 2 || f[0] == "" {
			continue
		}
		role := f[1]
		if role == "" && len(f) == 3 {
			cmd := strings.Trim(strings.TrimSpace(f[2]), `"`)
			if m := startCommand.FindStringSubmatch(cmd); m != nil {
				role = m[1]
			}
		}
		if oldRoles[role] {
			panes = append(panes, f[0])
		}
	}
	return panes, nil
}

// CloseOldPanes closes the panes older versions of Lasagna ran beside the
// agents, and the hook that kept their widths, and returns how many it
// closed. A session left with no pane (the old home session) ends.
func CloseOldPanes(t tmux.Tmux) (int, error) {
	panes, err := oldPanes(t)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range panes {
		_, _ = t.Run("set-hook", "-u", "-w", "-t", p, "window-resized")
		if _, err := t.Run("kill-pane", "-t", p); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Pending lists the approvals waiting in works, as lines to show.
func Pending(works []api.Work) []string {
	var out []string
	for _, w := range works {
		for _, a := range w.Approvals {
			out = append(out, w.ID+": "+a.Summary)
		}
	}
	return out
}
