package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/release"
	"github.com/vaibhavkaul/lasagna/internal/selfupdate"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// Updates. The daemon looks up the newest release on the machine's channel
// once a day (when Settings says to), keeps it in latest-release.json, and
// tells the UIs with an "update" event. GET /updates says what they should
// show; the update itself is `lasagna update`, which the Mac app runs. With
// automatic installs on, the daemon downloads and checks a new version in
// the background (`lasagna update --download-only`), and the app offers to
// restart onto it. Nothing restarts by itself.

// updateCheckEvery is how often the daemon asks for the latest release.
const updateCheckEvery = 24 * time.Hour

// latestCache is latest-release.json. Tag is kept under its old name: an
// older app reads it.
type latestCache struct {
	Tag        string `json:"tag"`
	Checked    int64  `json:"checked"`
	Channel    string `json:"channel,omitempty"`
	Name       string `json:"name,omitempty"`
	Body       string `json:"body,omitempty"`
	URL        string `json:"url,omitempty"`
	Prerelease bool   `json:"prerelease,omitempty"`
	Published  string `json:"published,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Hooks for tests.
var (
	// lookupRelease finds the newest release on a channel.
	lookupRelease = release.LatestOn
	// startDownload starts `lasagna update --download-only` and returns how
	// to wait for it.
	startDownload = func(stateDir string) (func() error, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		log, err := os.Create(filepath.Join(stateDir, "last-download.log"))
		if err != nil {
			return nil, err
		}
		defer log.Close()
		cmd := exec.Command(exe, "update", "--download-only", "--json")
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd.Wait, nil
	}
)

// updater is a daemon's update state beyond its files.
type updater struct {
	mu          sync.Mutex
	checking    sync.Mutex
	downloading string // the version being downloaded, or ""
	failed      string // a version whose download failed: not retried until the next check
	kick        chan struct{}
}

var updaters sync.Map // *Server -> *updater

func (s *Server) updater() *updater {
	v, _ := updaters.LoadOrStore(s, &updater{kick: make(chan struct{}, 1)})
	return v.(*updater)
}

func (s *Server) latestPath() string { return filepath.Join(s.StateDir, "latest-release.json") }

func (s *Server) readLatest() latestCache {
	var c latestCache
	if b, err := os.ReadFile(s.latestPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

// updateConfig is the machine's update settings and answers.
func (s *Server) updateConfig() setup.Updates { return s.config().Updates }

// latest is the cached release when it is on the machine's channel and
// newer than this daemon.
func (s *Server) latest() (latestCache, bool) {
	c := s.readLatest()
	if release.NormalizeChannel(c.Channel) != release.NormalizeChannel(s.updateConfig().Channel) {
		return c, false
	}
	if newer, ok := release.Newer(c.Tag, s.Version); ok && newer {
		return c, true
	}
	return c, false
}

// LatestVersion is the newest release the daemon knows of when it is newer
// than the daemon itself, else "".
func (s *Server) LatestVersion() string {
	if c, ok := s.latest(); ok {
		return c.Tag
	}
	return ""
}

// UpdateNotice is the version the one-line notices show: LatestVersion,
// unless it was skipped.
func (s *Server) UpdateNotice() string {
	v := s.LatestVersion()
	if s.answers().Notice(v) {
		return v
	}
	return ""
}

func (s *Server) answers() selfupdate.Answers {
	u := s.updateConfig()
	return selfupdate.Answers{Skipped: u.Skipped, SnoozedUntil: u.SnoozedUntil, Prompted: u.Prompted}
}

// UpdateStatus is GET /updates.
func (s *Server) UpdateStatus() api.UpdateStatus {
	cfg := s.updateConfig()
	c, newer := s.latest()
	checks, auto := cfg.Checks(), cfg.AutoInstall
	st := api.UpdateStatus{
		Current:      s.Version,
		Checked:      c.Checked,
		CheckError:   c.Error,
		Skipped:      cfg.Skipped,
		SnoozedUntil: cfg.SnoozedUntil,
		Previous:     selfupdate.Previous(s.StateDir),
		Settings: api.UpdateSettings{AutoCheck: &checks, AutoInstall: &auto,
			Channel: release.NormalizeChannel(cfg.Channel)},
	}
	if newer {
		st.Latest, st.Name, st.Notes, st.URL = c.Tag, c.Name, c.Body, c.URL
		st.Prerelease, st.Published = c.Prerelease, c.Published
		a := s.answers()
		st.Prompt = a.Prompt(c.Tag, time.Now())
		st.Notice = a.Notice(c.Tag)
		if selfupdate.IsStaged(s.StateDir, c.Tag) {
			st.Staged = c.Tag
		}
	}
	u := s.updater()
	u.mu.Lock()
	st.Downloading = u.downloading != "" && u.downloading == st.Latest
	u.mu.Unlock()
	return st
}

// checkReleases looks up the newest release on the machine's channel and
// keeps it in latest-release.json. A failed lookup keeps the last answer
// and says why.
func (s *Server) checkReleases() error {
	u := s.updater()
	u.checking.Lock()
	defer u.checking.Unlock()
	channel := release.NormalizeChannel(s.updateConfig().Channel)
	r, err := lookupRelease(channel)
	c := s.readLatest()
	if err != nil {
		c.Checked, c.Error = time.Now().Unix(), err.Error()
	} else {
		c = latestCache{Tag: r.Tag, Checked: time.Now().Unix(), Channel: channel, Name: r.Name,
			Body: r.Body, URL: r.URL, Prerelease: r.Prerelease, Published: r.Published}
		u.mu.Lock()
		u.failed = ""
		u.mu.Unlock()
	}
	if b, merr := json.Marshal(c); merr == nil {
		_ = os.WriteFile(s.latestPath(), b, 0o600)
	}
	return err
}

// updateChanged tells every UI to read GET /updates again; its status is
// the version the notices show.
func (s *Server) updateChanged() {
	s.mu.Lock()
	s.broadcast(api.Event{Type: "update", Status: s.UpdateNotice()})
	s.mu.Unlock()
}

// CheckUpdates looks up the latest release at most once a day while
// automatic checks are on, tells the UIs, and starts a background download
// when automatic installs are on. A failed lookup is silent.
func (s *Server) CheckUpdates(ctx context.Context) {
	u := s.updater()
	for {
		cfg := s.updateConfig()
		c := s.readLatest()
		stale := release.NormalizeChannel(c.Channel) != release.NormalizeChannel(cfg.Channel)
		if cfg.Checks() && (stale || time.Since(time.Unix(c.Checked, 0)) >= updateCheckEvery) {
			_ = s.checkReleases()
		}
		s.maybeDownload()
		if s.LatestVersion() != "" {
			s.updateChanged()
		}
		select {
		case <-ctx.Done():
			return
		case <-u.kick:
		case <-time.After(time.Hour):
		}
	}
}

// kickUpdates wakes CheckUpdates now, after a settings change.
func (s *Server) kickUpdates() {
	select {
	case s.updater().kick <- struct{}{}:
	default:
	}
}

// maybeDownload starts downloading the latest version in the background
// when automatic installs are on and it isn't skipped, here, or already
// being fetched.
func (s *Server) maybeDownload() {
	cfg := s.updateConfig()
	v := s.LatestVersion()
	if !cfg.AutoInstall || v == "" || v == cfg.Skipped || selfupdate.IsStaged(s.StateDir, v) {
		return
	}
	u := s.updater()
	u.mu.Lock()
	if u.downloading != "" || u.failed == v {
		u.mu.Unlock()
		return
	}
	u.downloading = v
	u.mu.Unlock()
	go func() {
		wait, err := startDownload(s.StateDir)
		if err == nil {
			err = wait()
		}
		u.mu.Lock()
		u.downloading = ""
		if err != nil || !selfupdate.IsStaged(s.StateDir, v) {
			u.failed = v
		}
		u.mu.Unlock()
		s.updateChanged()
	}()
	s.updateChanged()
}

// SetUpdateSettings changes Settings > Updates. A new channel throws away
// the release found on the old one and looks again.
func (s *Server) SetUpdateSettings(req api.UpdateSettings) (api.UpdateStatus, error) {
	if req.Channel != "" && req.Channel != release.ChannelStable && req.Channel != release.ChannelBeta {
		return api.UpdateStatus{}, fmt.Errorf("unknown channel %q: stable or beta", req.Channel)
	}
	cfg, err := setup.Load(s.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return api.UpdateStatus{}, err
	}
	if req.AutoCheck != nil {
		on := *req.AutoCheck
		cfg.Updates.AutoCheck = &on
	}
	if req.AutoInstall != nil {
		cfg.Updates.AutoInstall = *req.AutoInstall
	}
	if req.Channel != "" {
		ch := req.Channel
		if ch == release.ChannelStable {
			ch = ""
		}
		cfg.Updates.Channel = ch
	}
	if err := setup.Save(s.StateDir, cfg); err != nil {
		return api.UpdateStatus{}, err
	}
	s.kickUpdates()
	s.updateChanged()
	return s.UpdateStatus(), nil
}

// AnswerUpdate records Skip This Version, Remind Me Later, or that the
// window opened by itself for a version.
func (s *Server) AnswerUpdate(a api.UpdateAnswer) (api.UpdateStatus, error) {
	if a.Version == "" {
		return api.UpdateStatus{}, errors.New("which version?")
	}
	cfg, err := setup.Load(s.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return api.UpdateStatus{}, err
	}
	ans := selfupdate.Answers{Skipped: cfg.Updates.Skipped, SnoozedUntil: cfg.Updates.SnoozedUntil, Prompted: cfg.Updates.Prompted}
	switch a.Action {
	case "skip":
		ans = ans.Skip(a.Version)
	case "later":
		ans = ans.Later(time.Now())
	case "shown":
		ans = ans.Shown(a.Version)
	default:
		return api.UpdateStatus{}, fmt.Errorf("unknown answer %q: skip, later or shown", a.Action)
	}
	cfg.Updates.Skipped, cfg.Updates.SnoozedUntil, cfg.Updates.Prompted = ans.Skipped, ans.SnoozedUntil, ans.Prompted
	if err := setup.Save(s.StateDir, cfg); err != nil {
		return api.UpdateStatus{}, err
	}
	s.updateChanged()
	return s.UpdateStatus(), nil
}

func (s *Server) updateRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /updates", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.UpdateStatus())
	}))
	mux.HandleFunc("PUT /updates", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.UpdateSettings
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := s.SetUpdateSettings(req)
		reply(w, http.StatusOK, st, err)
	}))
	// Check Now and Check for Updates: look whatever the settings say.
	mux.HandleFunc("POST /updates/check", guard(func(w http.ResponseWriter, _ *http.Request) {
		err := s.checkReleases()
		s.maybeDownload()
		s.updateChanged()
		st := s.UpdateStatus()
		if err != nil {
			http.Error(w, "couldn't look for updates: "+err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}))
	mux.HandleFunc("POST /updates/answer", guard(func(w http.ResponseWriter, r *http.Request) {
		var a api.UpdateAnswer
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := s.AnswerUpdate(a)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}))
}
