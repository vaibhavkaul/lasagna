package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
	"github.com/vaibhavkaul/lasagna/internal/release"
)

// Brigade's releases change the models on offer. The daemon looks up its
// newest release once a day (and when Settings > Models' Check again is
// pressed), keeps the answer in brigade-latest.json, and GET /helpers
// shows it on the brigade tool. POST /helpers/brigade/update runs the
// update when brigade came from mise or cargo. New installs can also use a release binary.

// brigadeCheckEvery is how often the daemon looks up brigade's releases.
const brigadeCheckEvery = 24 * time.Hour

// brigadeUpdateTimeout bounds an install or update, including cargo builds.
const brigadeUpdateTimeout = 15 * time.Minute

// brigadeCache is brigade-latest.json: brigade's releases, newest first,
// when they were last looked up, and why the last look failed. A failure
// keeps the releases found before.
type brigadeCache struct {
	Checked  int64             `json:"checked"`
	Releases []helpers.Release `json:"releases,omitempty"`
	Error    string            `json:"error,omitempty"`
}

// lookupBrigade lists brigade's releases; tests point
// $LASAGNA_BRIGADE_RELEASES_API at a fake.
var lookupBrigade = func() ([]helpers.Release, error) {
	return helpers.BrigadeReleases(helpers.BrigadeReleasesURL())
}

type brigadeState struct {
	checking sync.Mutex
	updating sync.Mutex
}

var brigadeStates sync.Map // *Server -> *brigadeState

func (s *Server) brigade() *brigadeState {
	v, _ := brigadeStates.LoadOrStore(s, &brigadeState{})
	return v.(*brigadeState)
}

func (s *Server) brigadeCachePath() string { return filepath.Join(s.StateDir, "brigade-latest.json") }

func (s *Server) readBrigadeCache() brigadeCache {
	var c brigadeCache
	if b, err := os.ReadFile(s.brigadeCachePath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

// CheckBrigade looks up brigade's releases now and keeps them. A failed
// look keeps the releases found before.
func (s *Server) CheckBrigade() error {
	st := s.brigade()
	st.checking.Lock()
	defer st.checking.Unlock()
	rs, err := lookupBrigade()
	c := s.readBrigadeCache()
	c.Checked = time.Now().Unix()
	if err != nil {
		c.Error = err.Error()
	} else {
		c.Releases, c.Error = rs, ""
	}
	if b, merr := json.Marshal(c); merr == nil {
		_ = os.WriteFile(s.brigadeCachePath(), b, 0o600)
	}
	return err
}

// CheckBrigadeIfDue looks up brigade's releases when brigade is here and
// the last look is a day old.
func (s *Server) CheckBrigadeIfDue() {
	if helperFinder().BrigadePath() == "" {
		return
	}
	if time.Since(time.Unix(s.readBrigadeCache().Checked, 0)) < brigadeCheckEvery {
		return
	}
	_ = s.CheckBrigade()
}

// WatchBrigade looks up brigade's releases at most once a day while
// automatic update checks are on. Failures are silent.
func (s *Server) WatchBrigade(ctx context.Context) {
	for {
		if s.updatesConfig().Checks() {
			s.CheckBrigadeIfDue()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// withBrigadeLatest sets the brigade tool's Latest from the cached
// releases and how brigade was installed.
func (s *Server) withBrigadeLatest(f helpers.Finder, tools []api.HelperTool) {
	c := s.readBrigadeCache()
	for i, t := range tools {
		if t.Name != helpers.Brigade || !t.Installed || t.Version == "" {
			continue
		}
		l, ok := helpers.LatestFor(c.Releases, t.Version)
		if !ok {
			continue
		}
		l.Method, l.Command, l.Auto = f.Install(t.Path, l.Version)
		l.Checked = c.Checked
		tools[i].Latest = &l
	}
}

// forget makes the next roster read ask brigade again.
func (c *rosterCache) forget() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// InstallBrigade installs Brigade on this machine if it is missing.
func (s *Server) InstallBrigade(ctx context.Context) api.HelperUpdate {
	st := s.brigade()
	if !st.updating.TryLock() {
		return api.HelperUpdate{Error: "a brigade install or update is already in progress", Helpers: s.HelpersStatus()}
	}
	defer st.updating.Unlock()
	f := helperFinder()
	if f.BrigadePath() != "" {
		h := s.HelpersStatus()
		return api.HelperUpdate{Version: findTool(h.Tools, helpers.Brigade).Version, Helpers: h}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), brigadeUpdateTimeout)
	defer cancel()
	command, out, ran, err := f.InstallBrigade(ctx)
	if ran {
		s.rosterCache().forget()
	}
	res := api.HelperUpdate{Ran: ran, Command: command, Helpers: s.HelpersStatus()}
	brigade := findTool(res.Helpers.Tools, helpers.Brigade)
	res.Version = brigade.Version
	_, validVersion := release.Parse(res.Version)
	switch {
	case err != nil:
		res.Error = err.Error()
		if command != "" {
			res.Error = res.Command + ": " + res.Error
		}
	case !brigade.Installed:
		res.Error = "the install finished, but brigade could not be found on PATH"
	case !validVersion:
		res.Error = "the install finished, but brigade --version did not report a version"
	}
	if res.Error != "" {
		res.Output = helpers.Tail(out, 20)
	}
	return res
}

// UpdateBrigade updates brigade to its newest release when it came from
// mise or cargo, then reads its roster again so new models show without a
// restart. For any other install it runs nothing and returns the command
// to run by hand.
func (s *Server) UpdateBrigade(ctx context.Context) api.HelperUpdate {
	st := s.brigade()
	if !st.updating.TryLock() {
		return api.HelperUpdate{Error: "a brigade install or update is already in progress", Helpers: s.HelpersStatus()}
	}
	defer st.updating.Unlock()
	f := helperFinder()
	brigade := findTool(f.Tools(), helpers.Brigade)
	if !brigade.Installed {
		return api.HelperUpdate{Error: "brigade isn't installed", Helpers: s.HelpersStatus()}
	}
	if len(s.readBrigadeCache().Releases) == 0 {
		if err := s.CheckBrigade(); err != nil {
			return api.HelperUpdate{From: brigade.Version, Error: "couldn't look up brigade's releases: " + err.Error(), Helpers: s.HelpersStatus()}
		}
	}
	latest := s.readBrigadeCache().Releases[0].Version
	_, command, auto := f.Install(brigade.Path, latest)
	res := api.HelperUpdate{From: brigade.Version, Command: command}
	if !auto {
		res.Helpers = s.HelpersStatus()
		return res
	}
	// A closed request doesn't stop an install halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), brigadeUpdateTimeout)
	defer cancel()
	res.Ran = true
	out, err := f.Upgrade(ctx, brigade.Path, latest)
	s.rosterCache().forget()
	res.Helpers = s.HelpersStatus()
	res.Version = findTool(res.Helpers.Tools, helpers.Brigade).Version
	switch {
	case err != nil:
		res.Error, res.Output = command+": "+err.Error(), helpers.Tail(out, 20)
	case res.Version != latest:
		res.Error = fmt.Sprintf("the update finished, but brigade still says it is %s", res.Version)
		res.Output = helpers.Tail(out, 20)
	}
	return res
}

func findTool(tools []api.HelperTool, name string) api.HelperTool {
	for _, t := range tools {
		if t.Name == name {
			return t
		}
	}
	return api.HelperTool{Name: name}
}

// brigadeRoutes registers endpoints to check, install and update Brigade.
func (s *Server) brigadeRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /helpers/brigade/check", guard(func(w http.ResponseWriter, _ *http.Request) {
		_ = s.CheckBrigade()
		writeJSON(w, http.StatusOK, s.HelpersStatus())
	}))
	mux.HandleFunc("POST /helpers/brigade/update", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.UpdateBrigade(r.Context()))
	}))
	mux.HandleFunc("POST /helpers/brigade/install", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.InstallBrigade(r.Context()))
	}))
}
