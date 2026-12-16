package daemon

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Helpers are other models a work's agent hands tasks to through brigade.
// Claude stays the lead agent; with helpers on and brigade installed, the
// agent gets brigade's MCP server beside Lasagna's and a line in its
// CLAUDE.md saying who the helpers are and when to use them.

// helperFinder finds the CLIs; it reads PATH and HOME, which tests set.
var helperFinder = helpers.Default

// rosterTTL is how long brigade's roster is kept before it is asked again.
const rosterTTL = 30 * time.Second

// noHelpers, in a work's folder, keeps helpers off for that work.
const noHelpers = "no-helpers"

type rosterCache struct {
	mu     sync.Mutex
	at     time.Time
	path   string
	roster []api.HelperAgent
	err    string
}

var rosterCaches sync.Map // *Server -> *rosterCache

func (s *Server) rosterCache() *rosterCache {
	v, _ := rosterCaches.LoadOrStore(s, &rosterCache{})
	return v.(*rosterCache)
}

// roster is brigade's roster, asked at most every rosterTTL. With cached
// only, it never runs brigade: what was read last, if anything.
func (s *Server) roster(path string, cachedOnly bool) ([]api.HelperAgent, string) {
	c := s.rosterCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if cachedOnly || (c.path == path && time.Since(c.at) < rosterTTL) {
		return c.roster, c.err
	}
	roster, err := helperFinder().Roster(path)
	c.at, c.path, c.roster, c.err = time.Now(), path, roster, ""
	if err != nil {
		c.roster, c.err = nil, "brigade agents: "+err.Error()
	}
	return c.roster, c.err
}

// HelpersStatus is GET /helpers on this machine.
func (s *Server) HelpersStatus() api.Helpers {
	cfg := s.config()
	f := helperFinder()
	h := api.Helpers{Tools: f.Tools(), Roster: []api.HelperAgent{}, Enabled: cfg.HelpersOn(),
		Allowed: append([]string{}, cfg.Helpers.Allowed...)}
	s.withBrigadeLatest(f, h.Tools)
	if path := brigadePath(h.Tools); path != "" {
		h.Roster, h.Error = s.roster(path, false)
		if h.Roster == nil {
			h.Roster = []api.HelperAgent{}
		}
		h.Roster = helpers.WithStatus(h.Roster, h.Tools)
		h.Ready = h.Enabled
	}
	return h
}

func brigadePath(tools []api.HelperTool) string {
	for _, t := range tools {
		if t.Name == helpers.Brigade && t.Installed {
			return t.Path
		}
	}
	return ""
}

// SetHelpers changes the machine's helpers setting.
func (s *Server) SetHelpers(req api.SetHelpers) (api.Helpers, error) {
	cfg, err := setup.Load(s.StateDir)
	if err != nil {
		return api.Helpers{}, err
	}
	on := req.Enabled
	cfg.Helpers.Enabled = &on
	cfg.Helpers.Allowed = req.Allowed
	if err := setup.Save(s.StateDir, cfg); err != nil {
		return api.Helpers{}, err
	}
	return s.HelpersStatus(), nil
}

// helpersHandler is GET /helpers, or with ?node=<name> a joined machine's.
func (s *Server) helpersHandler(w http.ResponseWriter, r *http.Request) {
	if name := r.URL.Query().Get("node"); name != "" {
		n, on, err := s.nodeNamed(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if !on && s.wakeForNode(r.Context(), name) {
			n, on, _ = s.nodeNamed(name)
		}
		if !on {
			http.Error(w, name+" is offline", http.StatusServiceUnavailable)
			return
		}
		s.forward(w, r.Context(), n, api.NodeHTTP{Method: http.MethodGet, Path: "/helpers"}, answerRaw)
		return
	}
	writeJSON(w, http.StatusOK, s.HelpersStatus())
}

// setHelpersHandler is POST /helpers.
func (s *Server) setHelpersHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetHelpers
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h, err := s.SetHelpers(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// helpersFor says whether a work's agent gets helpers, and brigade's path
// when it does: they're on for the machine, brigade is here, and the work
// didn't turn them off.
func (s *Server) helpersFor(w api.Work) (string, bool) {
	if !s.config().HelpersOn() {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(w.Folder, noHelpers)); err == nil {
		return "", false
	}
	path := brigadePath(helperFinder().Tools())
	return path, path != ""
}

// setUpHelpers records a new work's helpers choice and, when it gets
// them, tells its agent about them in its CLAUDE.md (through the helpers
// note, which every rewrite of CLAUDE.md keeps). want is the work's
// own choice; nil takes the machine's.
func (s *Server) setUpHelpers(w api.Work, want *bool) error {
	if want != nil && !*want {
		return os.WriteFile(filepath.Join(w.Folder, noHelpers), nil, 0o644)
	}
	if _, ok := s.helpersFor(w); !ok {
		return nil
	}
	roster, _ := s.roster("", true)
	names := helpers.Allowed(roster, s.config().Helpers.Allowed)
	if len(roster) == 0 {
		names = s.config().Helpers.Allowed
	}
	if err := os.WriteFile(filepath.Join(w.Folder, work.HelpersNote), []byte(helpers.InstructionsFor(names, roster)), 0o644); err != nil {
		return err
	}
	return work.WriteClaudeMD(w)
}
