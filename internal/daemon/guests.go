package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// Guests: teammates built from public GitHub. Their lookup reads where
// they review anywhere; suggestions come from the user's dependencies and
// a featured list, worked out in the background once a week. Profiles
// stay on the main machine, like teammates'.

type guestState struct {
	mu sync.Mutex
	// me and orgs are the user's login and orgs, read at most hourly.
	me     string
	orgs   []string
	orgsAt time.Time
	// owners are the user's repos as scanned on disk, at most hourly.
	owners   []teammates.OwnerRepo
	ownersAt time.Time
	// running says a suggestions run is going.
	running bool
}

var guestStates sync.Map // *Server -> *guestState

func (s *Server) guests() *guestState {
	v, _ := guestStates.LoadOrStore(s, &guestState{})
	return v.(*guestState)
}

// whoAmI is the user's gh login and orgs: the orgs gh lists, and the
// owners of the repos Lasagna knows that aren't the user. Lower case.
func (s *Server) whoAmI(ctx context.Context) (string, []string) {
	g := s.guests()
	g.mu.Lock()
	if time.Since(g.orgsAt) < time.Hour && g.me != "" {
		me, orgs := g.me, g.orgs
		g.mu.Unlock()
		return me, orgs
	}
	g.mu.Unlock()
	me := ""
	if b, err := teammates.GH(ctx, "api", "user", "--jq", ".login"); err == nil {
		me = strings.TrimSpace(string(b))
	}
	set := map[string]bool{}
	if b, err := teammates.GH(ctx, "api", "user/orgs", "--jq", ".[].login"); err == nil {
		for _, o := range strings.Fields(string(b)) {
			set[strings.ToLower(o)] = true
		}
	}
	for _, k := range s.knownRepos() {
		if owner, _, ok := strings.Cut(k.Repo, "/"); ok && !strings.EqualFold(owner, me) {
			set[strings.ToLower(owner)] = true
		}
	}
	orgs := make([]string, 0, len(set))
	for o := range set {
		orgs = append(orgs, o)
	}
	sort.Strings(orgs)
	if me != "" {
		g.mu.Lock()
		g.me, g.orgs, g.orgsAt = me, orgs, time.Now()
		g.mu.Unlock()
	}
	return me, orgs
}

// ownerRepos are the user's repos from the config, scanned on disk for
// their languages and dependencies, with the repos those resolve to as
// far as the suggestions found out. At most hourly.
func (s *Server) ownerRepos() []teammates.OwnerRepo {
	g := s.guests()
	g.mu.Lock()
	if time.Since(g.ownersAt) < time.Hour && g.owners != nil {
		out := g.owners
		g.mu.Unlock()
		return out
	}
	g.mu.Unlock()
	resolved := teammates.LoadSuggest(s.StateDir).Resolved
	var out []teammates.OwnerRepo
	for _, r := range s.config().Repos {
		if r.Path == "" {
			continue
		}
		if _, err := os.Stat(r.Path); err != nil {
			continue
		}
		langs, deps := teammates.ScanRepo(r.Path)
		o := teammates.OwnerRepo{Name: r.Name, Full: s.ownerName(r.Path), Languages: langs, Deps: deps, DepRepos: map[string]string{}}
		for _, d := range deps {
			if gh := resolved[d.Key()]; gh != "" {
				o.DepRepos[d.Key()] = gh
			}
		}
		out = append(out, o)
	}
	g.mu.Lock()
	g.owners, g.ownersAt = out, time.Now()
	g.mu.Unlock()
	return out
}

// LookUpGuest says who a login is on public GitHub and where they review.
func (s *Server) LookUpGuest(ctx context.Context, login, since, prefer string) (api.TeammateLookup, error) {
	_, orgs := s.whoAmI(ctx)
	if prefer = strings.TrimSpace(prefer); !ownerNameRE.MatchString(prefer) {
		prefer = ""
	}
	l, err := teammates.LookUpGuest(ctx, teammates.GuestLookupOptions{Login: teammates.CleanLogin(login), Since: since,
		OwnerOrgs: orgs, Prefer: prefer})
	if err != nil {
		return api.TeammateLookup{}, friendly("looking up "+login+" on public GitHub", err)
	}
	return l, nil
}

// guestFits works out where a guest fits the user's code, after a build.
func (s *Server) guestFits(t api.Teammate) []api.GuestFit {
	return teammates.Fits(t, s.ownerRepos())
}

// ---- suggestions ----

// GuestSuggestions are the suggested guests as the pages show them.
func (s *Server) GuestSuggestions() api.GuestSuggestions {
	g := s.guests()
	g.mu.Lock()
	running := g.running
	g.mu.Unlock()
	tms, _ := teammates.List(s.tmDir())
	return teammates.LoadSuggest(s.StateDir).View(tms, running)
}

func (s *Server) guestsChanged() {
	v := s.GuestSuggestions()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "guests", Guests: &v})
	s.mu.Unlock()
}

func (s *Server) updateSuggest(change func(*teammates.SuggestState)) (api.GuestSuggestions, error) {
	if _, err := teammates.UpdateSuggest(s.StateDir, change); err != nil {
		return api.GuestSuggestions{}, err
	}
	s.guestsChanged()
	return s.GuestSuggestions(), nil
}

// SeenSuggestions marks the suggestions shown: the sidebar's pill and
// the page's banner go.
func (s *Server) SeenSuggestions() (api.GuestSuggestions, error) {
	return s.updateSuggest(func(st *teammates.SuggestState) { st.Seen = st.Updated })
}

// HideSuggestions hides the suggestions, or shows them again.
func (s *Server) HideSuggestions(hidden bool) (api.GuestSuggestions, error) {
	return s.updateSuggest(func(st *teammates.SuggestState) {
		st.Hidden = hidden
		st.Seen = st.Updated
	})
}

// DismissSuggestion drops a suggestion for good, or (repo) only on that
// repo's works.
func (s *Server) DismissSuggestion(login, repo string) (api.GuestSuggestions, error) {
	login = teammates.CleanLogin(login)
	if !teammates.ValidLogin(login) {
		return api.GuestSuggestions{}, fmt.Errorf("%q isn't a GitHub username", login)
	}
	return s.updateSuggest(func(st *teammates.SuggestState) {
		k := strings.ToLower(login)
		if repo = strings.ToLower(strings.TrimSpace(repo)); repo != "" {
			if st.DismissedOn == nil {
				st.DismissedOn = map[string][]string{}
			}
			for _, r := range st.DismissedOn[k] {
				if r == repo {
					return
				}
			}
			st.DismissedOn[k] = append(st.DismissedOn[k], repo)
			return
		}
		for _, d := range st.Dismissed {
			if d == k {
				return
			}
		}
		st.Dismissed = append(st.Dismissed, k)
	})
}

// errSuggesting means a run is going already.
var errSuggesting = errors.New("suggestions are being worked out already")

// StartSuggestions starts a run now, in the background: or carries on a
// stopped one. Never on a joined machine: its teammates are on the main.
func (s *Server) StartSuggestions() error {
	if s.config().Remote.Main != "" {
		return errors.New("guests are suggested on the main machine, " + s.config().Remote.Main)
	}
	g := s.guests()
	g.mu.Lock()
	if g.running {
		g.mu.Unlock()
		return errSuggesting
	}
	g.running = true
	g.mu.Unlock()
	s.guestsChanged()
	go func() {
		defer func() {
			g.mu.Lock()
			g.running = false
			g.ownersAt = time.Time{} // new resolutions: scan again for fits
			g.mu.Unlock()
			s.guestsChanged()
		}()
		s.runSuggestions(context.Background())
	}()
	return nil
}

func (s *Server) runSuggestions(ctx context.Context) {
	me, orgs := s.whoAmI(ctx)
	env := teammates.SuggestEnv{Repos: s.ownerRepos(), Me: me, Orgs: orgs, Featured: teammates.LoadFeatured(s.StateDir),
		Clock: teammates.RealClock,
		Save: func(change func(*teammates.SuggestState)) error {
			_, err := teammates.UpdateSuggest(s.StateDir, change)
			return err
		}}
	if _, err := teammates.RunSuggest(ctx, env, teammates.LoadSuggest(s.StateDir)); err != nil {
		log.Printf("guests: suggestions: %v", err)
	}
}

// KeepSuggestions works suggestions out once a week, and carries on a
// stopped run an hour later, while no profile is building (they share
// GitHub's budget), until ctx ends. Not on a joined machine.
func (s *Server) KeepSuggestions(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Minute):
	}
	for {
		st := s.tm()
		st.mu.Lock()
		busy := len(st.builds) > 0
		st.mu.Unlock()
		cfg := s.config()
		if !busy && cfg.Remote.Main == "" && len(cfg.Repos) > 0 && teammates.LoadSuggest(s.StateDir).Due(time.Now()) {
			_ = s.StartSuggestions()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// guestHint is a work's suggested-guest line: a suggestion whose
// dependency or language the work's changes touch.
func (s *Server) guestHint(w api.Work, changed []teammates.Changed) *api.GuestHint {
	st := teammates.LoadSuggest(s.StateDir)
	if st.Hidden || len(st.Suggestions) == 0 {
		return nil
	}
	tms, _ := teammates.List(s.tmDir())
	sugs := st.View(tms, false).Suggestions
	if len(sugs) == 0 {
		return nil
	}
	var read func(repo, path string) []byte
	if !isRemote(w.ID) {
		trees := map[string]string{}
		for _, r := range w.Repos {
			if full := s.ownerName(r.Path); full != "" && r.Worktree != "" {
				trees[strings.ToLower(full)] = r.Worktree
			}
		}
		read = func(repo, p string) []byte {
			dir := trees[strings.ToLower(repo)]
			if dir == "" || strings.Contains(p, "..") {
				return nil
			}
			f, err := os.Open(filepath.Join(dir, filepath.FromSlash(p)))
			if err != nil {
				return nil
			}
			defer f.Close()
			b := make([]byte, 256<<10)
			n, _ := f.Read(b)
			return b[:n]
		}
	}
	return teammates.Hint(sugs, st.Deps, changed, read, st.DismissedOn)
}

func (s *Server) guestRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /teammates/suggestions", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.GuestSuggestions())
	}))
	mux.HandleFunc("POST /teammates/suggestions/seen", guard(func(w http.ResponseWriter, _ *http.Request) {
		v, err := s.SeenSuggestions()
		tmReply(w, http.StatusOK, v, err)
	}))
	mux.HandleFunc("POST /teammates/suggestions/hide", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.HideSuggestions
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		v, err := s.HideSuggestions(req.Hidden)
		tmReply(w, http.StatusOK, v, err)
	}))
	mux.HandleFunc("POST /teammates/suggestions/refresh", guard(func(w http.ResponseWriter, _ *http.Request) {
		if err := s.StartSuggestions(); err != nil && !errors.Is(err, errSuggesting) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusAccepted, s.GuestSuggestions())
	}))
	mux.HandleFunc("POST /teammates/suggestions/{login}/dismiss", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.DismissSuggestion
		_ = json.NewDecoder(r.Body).Decode(&req)
		v, err := s.DismissSuggestion(r.PathValue("login"), req.Repo)
		tmReply(w, http.StatusOK, v, err)
	}))
}
