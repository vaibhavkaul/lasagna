package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/theme"
)

// The machine's look is one setting in its config: an appearance mode and a
// theme. Every UI on the machine (the Mac app, the web UI on any device)
// reads it from GET /appearance and switches when an "appearance" event says
// it changed.

// Appearance is GET /appearance: the machine's mode and theme, with every
// theme resolved.
func (s *Server) Appearance() api.Appearance {
	a := s.appearance()
	a.Themes = theme.All()
	return a
}

// appearance is the machine's mode and theme, without the themes.
func (s *Server) appearance() api.Appearance {
	cfg := s.config()
	return api.Appearance{Mode: theme.NormalizeMode(cfg.Appearance.Mode), Theme: theme.Normalize(cfg.Appearance.Theme)}
}

// SetAppearance changes the machine's mode, theme or both, and tells every
// client.
func (s *Server) SetAppearance(req api.SetAppearance) (api.Appearance, error) {
	if req.Mode != "" && !theme.ValidMode(req.Mode) {
		return api.Appearance{}, fmt.Errorf("unknown appearance %q: system, light or dark", req.Mode)
	}
	var id string
	if req.Theme != "" {
		t, ok := theme.Get(req.Theme)
		if !ok {
			return api.Appearance{}, fmt.Errorf("unknown theme %q (lasagna theme list)", req.Theme)
		}
		id = t.ID
	}
	cfg, err := setup.Load(s.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return api.Appearance{}, err
	}
	if req.Mode != "" {
		cfg.Appearance.Mode = theme.NormalizeMode(req.Mode)
	}
	if id != "" {
		cfg.Appearance.Theme = id
	}
	if err := setup.Save(s.StateDir, cfg); err != nil {
		return api.Appearance{}, err
	}
	a := s.appearance()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "appearance", Appearance: &a})
	s.mu.Unlock()
	return s.Appearance(), nil
}

func (s *Server) appearanceHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Appearance())
}

func (s *Server) setAppearanceHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetAppearance
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a, err := s.SetAppearance(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, a)
}
