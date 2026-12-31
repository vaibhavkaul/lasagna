package daemon

import (
	"net/http"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// Which commands run on a work's build box: Lasagna's own list, less the
// ones the person turned off, plus the ones they added. The guard reads the
// config on every command, so a change applies to the next one.

// BoxCommands is GET /build-box/commands.
func (s *Server) BoxCommands() api.BoxCommands {
	cfg := s.config()
	off := map[string]bool{}
	for _, n := range cfg.BuildBox.Off {
		off[n] = true
	}
	out := api.BoxCommands{Defaults: []api.BoxCommand{}, Extra: append([]string{}, cfg.BuildBox.Heavy...), MacOnly: boxsync.MacOnlyNames(), EveryTask: cfg.BuildBox.EveryTask}
	for _, n := range boxsync.DefaultNames() {
		var subs []string
		for _, sub := range boxsync.Heavy[n] {
			if sub != "" {
				subs = append(subs, sub)
			}
		}
		out.Defaults = append(out.Defaults, api.BoxCommand{Name: n, Subcommands: subs, On: !off[n]})
	}
	return out
}

// SetBoxCommands saves the person's changes to the list. Names are
// trimmed, kept once each, and an added name that is one of the defaults
// is taken as turning it back on.
func (s *Server) SetBoxCommands(req api.SetBoxCommands) (api.BoxCommands, error) {
	clean := func(names []string, keep func(string) bool) []string {
		seen := map[string]bool{}
		var out []string
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n == "" || strings.ContainsAny(n, " \t/") || seen[n] || !keep(n) {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
		sort.Strings(out)
		return out
	}
	isDefault := func(n string) bool { _, ok := boxsync.Heavy[n]; return ok }
	added := clean(req.Extra, func(n string) bool { return !isDefault(n) && !boxsync.MacOnly[n] })
	readded := map[string]bool{}
	for _, n := range req.Extra {
		readded[strings.TrimSpace(n)] = isDefault(strings.TrimSpace(n))
	}
	off := clean(req.Off, func(n string) bool { return isDefault(n) && !readded[n] })
	if err := s.updateConfig(true, func(cfg *setup.Config) error {
		cfg.BuildBox.Off, cfg.BuildBox.Heavy = off, added
		if req.EveryTask != nil {
			cfg.BuildBox.EveryTask = *req.EveryTask
		}
		return nil
	}); err != nil {
		return api.BoxCommands{}, err
	}
	go s.retryHeld()
	return s.BoxCommands(), nil
}

func (s *Server) boxCommandsHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.BoxCommands())
}

func (s *Server) setBoxCommandsHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetBoxCommands
	if !decode(w, r, &req) {
		return
	}
	out, err := s.SetBoxCommands(req)
	reply(w, http.StatusOK, out, err)
}
