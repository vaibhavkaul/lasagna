package daemon

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/api"
)

type codexPane struct {
	work api.Work
	pane string
}

// Both Codex hooks can be absent (e.g. pending project hook review).
// Verify the live pane before and after discovery. RecordLead atomically
// checks the launch token and never overwrites a concurrent hook.
func (s *Server) recoverCodex(c codexPane) {
	w := c.work
	identify := func() (string, error) {
		return s.Tmux.Run("-u", "display-message", "-p", "-t", c.pane,
			"#{session_name}\t#{pane_id}\t#{@lasagna_agent}\t#{LASAGNA_WORK}\t#{LASAGNA_LAUNCH_ID}\t#{pane_current_command}\t#{pane_pid}")
	}
	row, err := identify()
	f := strings.Split(row, "\t")
	if err != nil || len(f) != 7 || f[0] != w.Session || f[1] != c.pane || f[2] != c.pane || f[3] != w.ID || f[4] == "" || f[5] != "codex" {
		return
	}
	pid, err := strconv.Atoi(f[6])
	if err != nil {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	id := codex.LiveSession(home, w.Folder, pid)
	if id == "" {
		return
	}
	if again, err := identify(); err != nil || again != row {
		return
	}
	if changed, err := s.Store.RecordLead(w.ID, "codex", f[4], id, false); err == nil && changed {
		log.Printf("work %s: recovered missing Codex conversation from the lead process", w.ID)
		_, _ = s.publishWork(w.ID)
	}
}
