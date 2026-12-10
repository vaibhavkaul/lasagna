package teammates

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Suggested guests: the people who review the open source the user's code
// depends on, plus a few featured picks. Worked out in the background,
// once a week, and kept in the state dir; never live when a page opens.
// GitHub's secondary rate limit trips after about 20 searches in a
// minute, so requests go about 2 seconds apart, back off when GitHub says
// to slow down, and a run that has to stop carries on where it left off
// the next time.

// SuggestEvery is how often suggestions are worked out again.
const SuggestEvery = 7 * 24 * time.Hour

// Caps on one run.
const (
	// maxDepRepos is the most dependency repos a run reads reviewers in.
	maxDepRepos = 30
	// maxResolve is the most registry lookups one run makes.
	maxResolve = 250
	// perRepoReviewers is how many top reviewers of one repo are kept.
	perRepoReviewers = 3
	// minReviews is the fewest PRs someone must have reviewed in a repo's
	// sample to count.
	minReviews = 3
	// maxCandidates is the most dependency candidates checked in full.
	maxCandidates = 15
	// perGroup is the most suggestions shown in each group.
	perGroup = 3
	// detailPerRequest is how many candidates one GraphQL request checks.
	detailPerRequest = 3
	// sampleReviews is how many recent reviewed PRs estimate someone's
	// written comments.
	sampleReviews = 30
)

// ---- pacing ----

// Clock is the pacing's clock. Tests use a fake one.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time                                   { return time.Now() }
func (realClock) Sleep(ctx context.Context, d time.Duration) error { return Sleep(ctx, d) }

// RealClock is the wall clock.
var RealClock Clock = realClock{}

// ErrPaused means GitHub kept saying to slow down: the run stopped and
// carries on next time.
var ErrPaused = errors.New("GitHub asked Lasagna to slow down")

// Pacer spaces GitHub requests out and backs off when GitHub says to slow
// down, then gives up with ErrPaused.
type Pacer struct {
	Clock   Clock
	Gap     time.Duration
	Backoff []time.Duration
	mu      sync.Mutex
	last    time.Time
}

// NewPacer is the suggestions' pacing: 2 s apart, backing off 1, 2 and 4
// minutes.
func NewPacer(c Clock) *Pacer {
	return &Pacer{Clock: c, Gap: 2 * time.Second, Backoff: []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute}}
}

func (p *Pacer) wait(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.last.IsZero() {
		if d := p.last.Add(p.Gap).Sub(p.Clock.Now()); d > 0 {
			if err := p.Clock.Sleep(ctx, d); err != nil {
				return err
			}
		}
	}
	p.last = p.Clock.Now()
	return nil
}

// GH runs gh through the pacer.
func (p *Pacer) GH(ctx context.Context, args ...string) ([]byte, error) {
	limited, flaky := 0, 0
	for {
		if err := p.wait(ctx); err != nil {
			return nil, err
		}
		out, err := GH(ctx, args...)
		switch {
		case err == nil:
			return out, nil
		case isTransient(err) && flaky < 2:
			flaky++
			continue
		case !IsRateLimit(err):
			return out, err
		case limited >= len(p.Backoff):
			return nil, fmt.Errorf("%w: %v", ErrPaused, err)
		}
		if err := p.Clock.Sleep(ctx, p.Backoff[limited]); err != nil {
			return nil, err
		}
		limited++
	}
}

// ---- featured picks ----

//go:embed guests-featured.json
var featuredJSON []byte

// Featured is one featured pick.
type Featured struct {
	Login     string   `json:"login"`
	Group     string   `json:"group"`
	Blurb     string   `json:"blurb"`
	Reason    string   `json:"reason"`
	Languages []string `json:"languages"`
	// Repos are where they review: a dependency resolving to one makes
	// the pick that dependency's suggestion.
	Repos []string `json:"repos,omitempty"`
}

// FeaturedFile is where the user can replace the featured picks.
func FeaturedFile(home string) string { return filepath.Join(home, "guests-featured.json") }

// LoadFeatured is the featured picks: the user's file when there is one
// that reads, else the list shipped with Lasagna.
func LoadFeatured(home string) []Featured {
	parse := func(b []byte) ([]Featured, bool) {
		var f struct {
			Featured []Featured `json:"featured"`
		}
		if json.Unmarshal(b, &f) != nil {
			return nil, false
		}
		var out []Featured
		for _, x := range f.Featured {
			x.Login = CleanLogin(x.Login)
			if ValidLogin(x.Login) {
				out = append(out, x)
			}
		}
		return out, true
	}
	if home != "" {
		if b, err := os.ReadFile(FeaturedFile(home)); err == nil {
			if f, ok := parse(b); ok {
				return f
			}
		}
	}
	f, _ := parse(featuredJSON)
	return f
}

// ---- state ----

// SuggestState is what the suggestions keep in the state dir between
// runs.
type SuggestState struct {
	Version int `json:"version"`
	// Updated is when the last run finished; Tried when one last started
	// or carried on.
	Updated int64 `json:"updated,omitempty"`
	Tried   int64 `json:"tried,omitempty"`
	// Run is a run that had to stop, to carry on.
	Run         *SuggestRun           `json:"run,omitempty"`
	Suggestions []api.GuestSuggestion `json:"suggestions"`
	Thin        []api.GuestSuggestion `json:"thin,omitempty"`
	Note        string                `json:"note,omitempty"`
	Hidden      bool                  `json:"hidden,omitempty"`
	// Seen is the Updated the Teammates page last showed.
	Seen int64 `json:"seen,omitempty"`
	// Dismissed are logins the user dismissed for good; DismissedOn,
	// logins dismissed on a repo's works (owner/name, lower case).
	Dismissed   []string            `json:"dismissed,omitempty"`
	DismissedOn map[string][]string `json:"dismissed_on,omitempty"`
	// Resolved caches each dependency's repo (Dep.Key -> owner/name, ""
	// when the registry doesn't say).
	Resolved map[string]string `json:"resolved,omitempty"`
	// Deps are the suggestions' dependencies, by login (lower case), for
	// a work's suggestion line.
	Deps map[string]Dep `json:"deps,omitempty"`
}

// SuggestRun is a run's progress: the dependency repos to read, how far
// it got, and who it found.
type SuggestRun struct {
	Started int64                 `json:"started"`
	Targets []DepTarget           `json:"targets"`
	Done    int                   `json:"done"`
	Cands   map[string]*Candidate `json:"candidates"`
}

// clone is a deep copy, so the state in memory and the state saved never
// share a run.
func (r *SuggestRun) clone() *SuggestRun {
	b, _ := json.Marshal(r)
	var c SuggestRun
	_ = json.Unmarshal(b, &c)
	if c.Cands == nil {
		c.Cands = map[string]*Candidate{}
	}
	return &c
}

// DepTarget is a dependency repo to read reviewers in, and why.
type DepTarget struct {
	Repo    string `json:"repo"`
	ForRepo string `json:"for_repo"`
	Dep     Dep    `json:"dep"`
	Group   string `json:"group"`
	UsedBy  int    `json:"used_by"`
	Stars   int    `json:"stars,omitempty"`
	langs   []string
}

// ecoLangs are the languages each ecosystem's code is in.
var ecoLangs = map[string][]string{EcoNPM: {"TypeScript", "JavaScript"}, EcoPyPI: {"Python"}, EcoMaven: {"Kotlin", "Java", "Scala"},
	EcoGo: {"Go"}, EcoCargo: {"Rust"}, EcoTerraform: {"Terraform"}}

// betterDep says whether dependency d (in a repo with langs) names a
// dependency repo better in a reason than the one so far: in a repo whose
// language fits, then the shorter name (@tanstack/react-query over
// @tanstack/query-async-storage-persister, from the same repo).
func betterDep(d Dep, langs []string, was Dep, wasLangs []string) bool {
	if a, b := ecoFits(d.Eco, langs), ecoFits(was.Eco, wasLangs); a != b {
		return a
	}
	return len(d.Name) < len(was.Name)
}

// ecoFits reports whether a repo's main language is its ecosystem's.
func ecoFits(eco string, langs []string) bool {
	if len(langs) == 0 {
		return false
	}
	for _, l := range ecoLangs[eco] {
		if l == langs[0] {
			return true
		}
	}
	return false
}

// Candidate is someone found reviewing a dependency repo.
type Candidate struct {
	Login   string    `json:"login"`
	Score   int       `json:"score"`
	From    DepTarget `json:"from"`
	FromPRs int       `json:"from_prs"`
}

// SuggestFile is where the state is kept.
func SuggestFile(home string) string { return filepath.Join(home, "guests-suggestions.json") }

var suggestMu sync.Mutex

// LoadSuggest reads the state; none yet is an empty one.
func LoadSuggest(home string) SuggestState {
	suggestMu.Lock()
	defer suggestMu.Unlock()
	return loadSuggest(home)
}

func loadSuggest(home string) SuggestState {
	var st SuggestState
	if b, err := os.ReadFile(SuggestFile(home)); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// UpdateSuggest changes the state under one lock and writes it.
func UpdateSuggest(home string, change func(*SuggestState)) (SuggestState, error) {
	suggestMu.Lock()
	defer suggestMu.Unlock()
	st := loadSuggest(home)
	change(&st)
	st.Version = 1
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return st, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return st, err
	}
	return st, writeAtomic(SuggestFile(home), b)
}

// Due reports whether a run should start or carry on: a stopped run after
// an hour, else a week after the last.
func (st SuggestState) Due(now time.Time) bool {
	if st.Run != nil {
		return now.Sub(time.Unix(st.Tried, 0)) >= time.Hour
	}
	return now.Sub(time.Unix(st.Updated, 0)) >= SuggestEvery
}

// View is the suggestions as the pages show them: without anyone already
// a teammate or dismissed.
func (st SuggestState) View(tms []api.Teammate, running bool) api.GuestSuggestions {
	out := api.GuestSuggestions{Suggestions: []api.GuestSuggestion{}, Updated: st.Updated, Running: running, Note: st.Note, Hidden: st.Hidden}
	gone := map[string]bool{}
	for _, d := range st.Dismissed {
		gone[strings.ToLower(d)] = true
	}
	for _, t := range tms {
		gone[strings.ToLower(t.Login)] = true
	}
	for _, s := range st.Suggestions {
		if !gone[strings.ToLower(s.Login)] {
			out.Suggestions = append(out.Suggestions, s)
		}
	}
	for _, s := range st.Thin {
		if !gone[strings.ToLower(s.Login)] {
			out.Thin = append(out.Thin, s)
		}
	}
	out.New = !st.Hidden && st.Updated > st.Seen && len(out.Suggestions) > 0
	return out
}

// ---- a run ----

// SuggestEnv is what a run reads: the user's repos (scanned), who the
// user is, their orgs, the featured picks and the clock.
type SuggestEnv struct {
	Repos    []OwnerRepo
	Me       string
	Orgs     []string
	Featured []Featured
	Clock    Clock
	// Save keeps the state as the run goes, so a stop loses nothing.
	Save func(func(*SuggestState)) error
}

// RunSuggest works suggestions out, or carries on a run that stopped,
// keeping its progress with env.Save after every step. ErrPaused means
// GitHub asked to slow down too many times: the run carries on next time.
func RunSuggest(ctx context.Context, env SuggestEnv, st SuggestState) (SuggestState, error) {
	if env.Clock == nil {
		env.Clock = RealClock
	}
	p := NewPacer(env.Clock)
	if st.Run != nil {
		st.Run = st.Run.clone()
	}
	save := func(change func(*SuggestState)) error {
		change(&st)
		if env.Save != nil {
			return env.Save(change)
		}
		return nil
	}
	stop := func(err error) (SuggestState, error) {
		if errors.Is(err, ErrPaused) {
			_ = save(func(s *SuggestState) {
				s.Note = "GitHub asked Lasagna to slow down; suggestions carry on next time."
			})
		}
		return st, err
	}
	_ = save(func(s *SuggestState) { s.Tried = env.Clock.Now().Unix() })
	if st.Run == nil {
		run, resolved, err := plan(ctx, env, p, st.Resolved)
		_ = save(func(s *SuggestState) {
			if s.Resolved == nil {
				s.Resolved = map[string]string{}
			}
			for k, v := range resolved {
				s.Resolved[k] = v
			}
		})
		if err != nil {
			return stop(err)
		}
		_ = save(func(s *SuggestState) { s.Run = run.clone() })
	}
	for st.Run.Done < len(st.Run.Targets) {
		t := st.Run.Targets[st.Run.Done]
		found, err := topReviewers(ctx, p, t.Repo, env.Me, env.Clock.Now())
		if err != nil && !errors.Is(err, ErrPaused) && ctx.Err() == nil {
			// A repo that can't be read is skipped, not the run.
			found, err = nil, nil
		}
		if err != nil {
			return stop(err)
		}
		_ = save(func(s *SuggestState) {
			if s.Run.Cands == nil {
				s.Run.Cands = map[string]*Candidate{}
			}
			for _, r := range found {
				k := strings.ToLower(r.login)
				c := s.Run.Cands[k]
				if c == nil {
					c = &Candidate{Login: r.login, From: t, FromPRs: r.prs}
					s.Run.Cands[k] = c
				}
				c.Score += r.prs
				if r.prs > c.FromPRs {
					c.From, c.FromPRs = t, r.prs
				}
			}
			s.Run.Done++
		})
	}
	sugs, thin, deps, err := rank(ctx, env, p, st.Run, st.Resolved)
	if err != nil {
		return stop(err)
	}
	now := env.Clock.Now().Unix()
	err = save(func(s *SuggestState) {
		s.Suggestions, s.Thin, s.Deps = sugs, thin, deps
		s.Updated, s.Run, s.Note = now, nil, ""
	})
	return st, err
}

// plan reads the user's dependencies, resolves them to repos, and picks
// the repos to read: direct dependencies first, then the most used across
// the user's repos, then the best known (stars), at most maxDepRepos.
func plan(ctx context.Context, env SuggestEnv, p *Pacer, cache map[string]string) (*SuggestRun, map[string]string, error) {
	resolved := map[string]string{}
	lookups := 0
	resolve := func(d Dep) string {
		if r, ok := cache[d.Key()]; ok {
			return r
		}
		if r, ok := resolved[d.Key()]; ok {
			return r
		}
		if lookups >= maxResolve {
			return ""
		}
		if d.Eco == EcoNPM || d.Eco == EcoPyPI || d.Eco == EcoCargo {
			lookups++
		}
		r, err := Resolve(ctx, d)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "" // not kept: try again next run
		}
		resolved[d.Key()] = r
		return r
	}
	mine := map[string]bool{strings.ToLower(env.Me): true}
	for _, o := range env.Orgs {
		mine[strings.ToLower(o)] = true
	}
	byRepo := map[string]*DepTarget{}
	users := map[string]map[string]bool{}
	for _, o := range env.Repos {
		for _, d := range o.Deps {
			if !d.Direct {
				continue
			}
			gh := resolve(d)
			owner, _, ok := strings.Cut(gh, "/")
			if !ok || mine[strings.ToLower(owner)] {
				continue
			}
			k := strings.ToLower(gh)
			if users[k] == nil {
				users[k] = map[string]bool{}
			}
			users[k][o.Name] = true
			// The reason names the repo whose language fits the
			// dependency best: a Python package in a Kotlin repo's
			// scripts reads oddly.
			if byRepo[k] == nil || betterDep(d, o.Languages, byRepo[k].Dep, byRepo[k].langs) {
				g := api.GuestGroupBackEnd
				if d.Eco == EcoNPM {
					g = api.GuestGroupFrontEnd
				}
				byRepo[k] = &DepTarget{Repo: gh, ForRepo: o.Name, Dep: d, Group: g, langs: o.Languages}
			}
		}
	}
	targets := make([]DepTarget, 0, len(byRepo))
	for k, t := range byRepo {
		t.UsedBy = len(users[k])
		targets = append(targets, *t)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Repo < targets[j].Repo })
	if err := stars(ctx, p, targets); errors.Is(err, ErrPaused) || ctx.Err() != nil {
		return nil, resolved, err
	} else if err != nil {
		// Stars only order the repos; without them, use goes first.
		log.Printf("guests: reading stars: %v", err)
	}
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.UsedBy != b.UsedBy {
			return a.UsedBy > b.UsedBy
		}
		return a.Stars > b.Stars
	})
	if len(targets) > maxDepRepos {
		targets = targets[:maxDepRepos]
	}
	return &SuggestRun{Started: env.Clock.Now().Unix(), Targets: targets, Cands: map[string]*Candidate{}}, resolved, nil
}

// stars reads each repo's stargazers, 25 repos a request: how well known
// a dependency is.
func stars(ctx context.Context, p *Pacer, targets []DepTarget) error {
	for start := 0; start < len(targets); start += 25 {
		var b strings.Builder
		b.WriteString("query {")
		end := min(start+25, len(targets))
		for i := start; i < end; i++ {
			owner, name, _ := strings.Cut(targets[i].Repo, "/")
			fmt.Fprintf(&b, " s%d: repository(owner: %s, name: %s) { stargazerCount }", i, strconv.Quote(owner), strconv.Quote(name))
		}
		b.WriteString(" }")
		data, err := gqlRaw(ctx, p.GH, b.String())
		if err != nil {
			return err
		}
		for i := start; i < end; i++ {
			var r struct {
				Stars int `json:"stargazerCount"`
			}
			_ = json.Unmarshal(data[fmt.Sprintf("s%d", i)], &r)
			targets[i].Stars = r.Stars
		}
	}
	return nil
}

type reviewerCount struct {
	login string
	prs   int
}

// topReviewers reads a repo's 50 most recently merged PRs and counts, for
// those merged in the last year, who reviewed them: not their author, not
// a bot, not the user. The top few who reviewed at least minReviews.
func topReviewers(ctx context.Context, p *Pacer, repo, me string, now time.Time) ([]reviewerCount, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, nil
	}
	q := fmt.Sprintf(`query { repository(owner: %s, name: %s) { pullRequests(states: MERGED, first: 50, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes { mergedAt author { login } reviews(first: 30) { nodes { author { __typename login } } } } } } }`,
		strconv.Quote(owner), strconv.Quote(name))
	data, err := gqlRaw(ctx, p.GH, q)
	if err != nil {
		return nil, err
	}
	var r struct {
		PullRequests struct {
			Nodes []struct {
				MergedAt string `json:"mergedAt"`
				Author   *struct {
					Login string `json:"login"`
				} `json:"author"`
				Reviews struct {
					Nodes []struct {
						Author *struct {
							Type  string `json:"__typename"`
							Login string `json:"login"`
						} `json:"author"`
					} `json:"nodes"`
				} `json:"reviews"`
			} `json:"nodes"`
		} `json:"pullRequests"`
	}
	if err := json.Unmarshal(data["repository"], &r); err != nil {
		return nil, nil
	}
	yearAgo := now.AddDate(-1, 0, 0)
	count := map[string]int{}
	logins := map[string]string{}
	for _, pr := range r.PullRequests.Nodes {
		if at, err := time.Parse(time.RFC3339, pr.MergedAt); err == nil && at.Before(yearAgo) {
			continue
		}
		author := ""
		if pr.Author != nil {
			author = strings.ToLower(pr.Author.Login)
		}
		seen := map[string]bool{}
		for _, rv := range pr.Reviews.Nodes {
			// Apps review too, some with no [bot] in their login.
			if rv.Author == nil || rv.Author.Login == "" || (rv.Author.Type != "" && rv.Author.Type != "User") {
				continue
			}
			k := strings.ToLower(rv.Author.Login)
			if k == author || seen[k] || IsBot(k) || strings.EqualFold(k, me) {
				continue
			}
			seen[k] = true
			count[k]++
			logins[k] = rv.Author.Login
		}
	}
	var out []reviewerCount
	for k, n := range count {
		if n >= minReviews {
			out = append(out, reviewerCount{logins[k], n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].prs != out[j].prs {
			return out[i].prs > out[j].prs
		}
		return out[i].login < out[j].login
	})
	if len(out) > perRepoReviewers {
		out = out[:perRepoReviewers]
	}
	return out, nil
}

// checkedCand is a candidate checked in full.
type checkedCand struct {
	sug     api.GuestSuggestion
	score   int
	written int
	issues  int
}

// rank checks the best dependency candidates and the featured picks on
// GitHub (who they are, how much they review, how much of it is written),
// leaves out anyone in the user's orgs, splits off the thin ones, and
// fills each group: dependency reviewers first, then featured picks.
func rank(ctx context.Context, env SuggestEnv, p *Pacer, run *SuggestRun, resolved map[string]string) ([]api.GuestSuggestion, []api.GuestSuggestion, map[string]Dep, error) {
	var cands []*Candidate
	for _, c := range run.Cands {
		cands = append(cands, c)
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].Score != cands[j].Score {
			return cands[i].Score > cands[j].Score
		}
		return cands[i].Login < cands[j].Login
	})
	if len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}
	deps := map[string]Dep{}
	for _, c := range cands {
		deps[strings.ToLower(c.Login)] = c.From.Dep
	}
	featured := map[string]Featured{}
	for _, f := range env.Featured {
		featured[strings.ToLower(f.Login)] = f
	}
	var list []checkedCand
	have := map[string]bool{}
	for _, c := range cands {
		s := api.GuestSuggestion{Login: c.Login, Group: c.From.Group, Repo: c.From.Repo, ForRepo: c.From.ForRepo, Dep: c.From.Dep.Name,
			Reason: depReason(c.From)}
		if f, ok := featured[strings.ToLower(c.Login)]; ok {
			s.Blurb, s.Languages = f.Blurb, f.Languages
			if f.Group == api.GuestGroupSecurity {
				s.Group = f.Group
			}
		}
		have[strings.ToLower(c.Login)] = true
		list = append(list, checkedCand{sug: s, score: c.Score})
	}
	for _, f := range env.Featured {
		if have[strings.ToLower(f.Login)] {
			continue
		}
		s := api.GuestSuggestion{Login: f.Login, Group: f.Group, Blurb: f.Blurb, Reason: featuredReason(f, env.Repos), Languages: f.Languages, Featured: true}
		score := 0
		if t, ok := featuredDep(f, env.Repos, resolved); ok {
			// A pick who reviews a dependency of the user's is that
			// dependency's suggestion first.
			s.Reason, s.Repo, s.ForRepo, s.Dep = depReason(t), t.Repo, t.ForRepo, t.Dep.Name
			deps[strings.ToLower(f.Login)] = t.Dep
			score = 1
		}
		list = append(list, checkedCand{sug: s, score: score})
	}
	now := env.Clock.Now()
	for start := 0; start < len(list); start += detailPerRequest {
		end := min(start+detailPerRequest, len(list))
		err := details(ctx, p, list[start:end], now)
		if err != nil && !errors.Is(err, ErrPaused) && ctx.Err() == nil {
			// gh fails the whole request for one login GitHub won't
			// search (an app, someone gone): check them one at a time,
			// and leave out the ones that still fail.
			for i := start; i < end; i++ {
				if one := details(ctx, p, list[i:i+1], now); one != nil {
					if errors.Is(one, ErrPaused) || ctx.Err() != nil {
						return nil, nil, nil, one
					}
					list[i].sug.Reviewed, list[i].sug.Name, list[i].sug.AvatarURL = 0, "", ""
				}
			}
			err = nil
		}
		if err != nil {
			return nil, nil, nil, err
		}
	}
	var keep []checkedCand
	for _, c := range list {
		if c.sug.Reviewed == 0 {
			continue // not a user (an org, an app, or gone), or no reviews at all
		}
		in := false
		for _, org := range env.Orgs {
			if IsOrgMemberWith(ctx, p.GH, org, c.sug.Login) {
				in = true
				break
			}
		}
		if ctx.Err() != nil {
			return nil, nil, nil, ctx.Err()
		}
		if !in {
			keep = append(keep, c)
		}
	}
	var thin []api.GuestSuggestion
	groups := map[string][]checkedCand{}
	for _, c := range keep {
		if c.sug.Strength == api.StrengthThin {
			c.sug.Thin = thinWhy(c)
			thin = append(thin, c.sug)
			continue
		}
		groups[c.sug.Group] = append(groups[c.sug.Group], c)
	}
	var out []api.GuestSuggestion
	for _, g := range []string{api.GuestGroupSecurity, api.GuestGroupFrontEnd, api.GuestGroupBackEnd} {
		cs := groups[g]
		sort.SliceStable(cs, func(i, j int) bool {
			// Reviewers of the user's dependencies first, picks after.
			if a, b := cs[i].sug.Dep != "", cs[j].sug.Dep != ""; a != b {
				return a
			}
			if cs[i].score != cs[j].score {
				return cs[i].score > cs[j].score
			}
			return cs[i].sug.Reviewed > cs[j].sug.Reviewed
		})
		for i, c := range cs {
			if i == perGroup {
				break
			}
			out = append(out, c.sug)
		}
	}
	return out, thin, deps, nil
}

// featuredDep is the user's dependency a featured pick reviews in, if
// any: the first, by the user's repos in order.
func featuredDep(f Featured, repos []OwnerRepo, resolved map[string]string) (DepTarget, bool) {
	theirs := map[string]bool{}
	for _, r := range f.Repos {
		theirs[strings.ToLower(r)] = true
	}
	var best DepTarget
	found := false
	for _, o := range repos {
		for _, d := range o.Deps {
			gh := resolved[d.Key()]
			if !d.Direct || gh == "" || !theirs[strings.ToLower(gh)] {
				continue
			}
			if !found || betterDep(d, o.Languages, best.Dep, best.langs) {
				best, found = DepTarget{Repo: gh, ForRepo: o.Name, Dep: d, langs: o.Languages}, true
			}
		}
	}
	return best, found
}

func depReason(t DepTarget) string {
	if t.Dep.Eco == EcoTerraform && t.Dep.Name == "terraform" {
		return "Because " + t.ForRepo + " is Terraform"
	}
	return "Because " + t.ForRepo + " uses " + t.Dep.Short()
}

// featuredReason says why a featured pick fits: a language of one of the
// user's repos, else the pick's own reason.
func featuredReason(f Featured, repos []OwnerRepo) string {
	// A repo mostly in that language first, then one with some of it.
	for _, mainOnly := range []bool{true, false} {
		for _, l := range f.Languages {
			for _, r := range repos {
				for i, rl := range r.Languages {
					if (i == 0 || !mainOnly) && strings.EqualFold(l, rl) {
						return "Because " + r.Name + " is " + rl
					}
				}
			}
		}
	}
	return f.Reason
}

func thinWhy(c checkedCand) string {
	if c.issues > 3*max(c.sug.ThisYear, 1) {
		return "reviews in issues"
	}
	return "few written reviews on GitHub"
}

// details checks a few candidates in one GraphQL request: who they are,
// PRs reviewed ever and in the last year, a sample of recent reviews for
// how much is written, and issue comments, to say why one is thin.
func details(ctx context.Context, p *Pacer, cs []checkedCand, now time.Time) error {
	yearAgo := now.AddDate(-1, 0, 0).Format("2006-01-02")
	var qs []gqlSearch
	var extra strings.Builder
	for i, c := range cs {
		l := c.sug.Login
		qs = append(qs,
			gqlSearch{Alias: fmt.Sprintf("t%d", i), Query: fmt.Sprintf("is:pr reviewed-by:%s -author:%s", l, l)},
			gqlSearch{Alias: fmt.Sprintf("y%d", i), Query: fmt.Sprintf("is:pr reviewed-by:%s -author:%s created:>=%s sort:updated-desc", l, l, yearAgo), First: sampleReviews, Detail: l},
			gqlSearch{Alias: fmt.Sprintf("i%d", i), Query: fmt.Sprintf("is:issue commenter:%s -author:%s created:>=%s", l, l, yearAgo)},
		)
		fmt.Fprintf(&extra, " u%d: repositoryOwner(login: %s) { __typename avatarUrl ... on User { name } }", i, strconv.Quote(l))
	}
	res, data, err := graphQLWith(ctx, p.GH, qs, extra.String())
	if err != nil {
		return err
	}
	for i := range cs {
		c := &cs[i]
		var u struct {
			Type      string `json:"__typename"`
			Name      string `json:"name"`
			AvatarURL string `json:"avatarUrl"`
		}
		_ = json.Unmarshal(data[fmt.Sprintf("u%d", i)], &u)
		if u.Type != "User" {
			// An org, or no one: never a guest.
			c.sug.Reviewed, c.sug.Name, c.sug.AvatarURL = 0, "", ""
			continue
		}
		c.sug.Name, c.sug.AvatarURL = u.Name, u.AvatarURL
		c.sug.Reviewed = res[fmt.Sprintf("t%d", i)].IssueCount
		y := res[fmt.Sprintf("y%d", i)]
		c.sug.ThisYear = y.IssueCount
		langs := map[string]int{}
		for _, n := range y.Nodes {
			it := n.item()
			c.written += written(it.Theirs)
			if it.Lang != "" {
				langs[it.Lang]++
			}
		}
		if len(c.sug.Languages) == 0 {
			for _, e := range topKeys(langs, 3) {
				c.sug.Languages = append(c.sug.Languages, e)
			}
		}
		c.issues = res[fmt.Sprintf("i%d", i)].IssueCount
		c.sug.Strength = Strength(EstimateWritten(c.written, len(y.Nodes), y.IssueCount))
	}
	return nil
}

func topKeys(m map[string]int, n int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	if len(keys) > n {
		keys = keys[:n]
	}
	return keys
}

// IsOrgMemberWith is IsOrgMember through run.
func IsOrgMemberWith(ctx context.Context, run runner, org, login string) bool {
	if !ValidLogin(org) || !ValidLogin(login) {
		return false
	}
	_, err := run(ctx, "api", "-X", "GET", "orgs/"+org+"/members/"+login, "--silent")
	return err == nil
}

// ---- a work's suggestion line ----

// maxHintFiles is the most changed files read to see whether a work uses
// a dependency.
const maxHintFiles = 60

// Hint is the suggested guest a work's diff calls for, if any: one whose
// dependency the changed files use (in the repo the suggestion came from),
// else one whose language they're in. read gives a changed file's text
// (nil when it can't, as on a joined machine). Guests dismissed on that
// repo are skipped.
func Hint(sugs []api.GuestSuggestion, deps map[string]Dep, changed []Changed, read func(repo, path string) []byte, dismissedOn map[string][]string) *api.GuestHint {
	off := func(login, repo string) bool {
		for _, r := range dismissedOn[strings.ToLower(login)] {
			if strings.EqualFold(r, repo) {
				return true
			}
		}
		return false
	}
	for _, c := range changed {
		for _, s := range sugs {
			if s.Dep == "" || !strings.EqualFold(repoName(c.Repo), s.ForRepo) || off(s.Login, c.Repo) {
				continue
			}
			d, ok := deps[strings.ToLower(s.Login)]
			if !ok {
				continue
			}
			tok := ImportToken(d)
			if tok == "" || read == nil {
				continue
			}
			for i, p := range c.Paths {
				if i == maxHintFiles {
					break
				}
				if b := read(c.Repo, p); b != nil && strings.Contains(string(b), tok) {
					return &api.GuestHint{Login: s.Login, Name: s.Name, Avatar: s.AvatarURL, Repo: c.Repo,
						Why: "this changes code that uses " + d.Short()}
				}
			}
		}
	}
	for _, c := range changed {
		langs := map[string]bool{}
		for _, p := range c.Paths {
			if l := ExtLanguage(p); l != "" {
				langs[strings.ToLower(l)] = true
			}
		}
		for _, s := range sugs {
			if off(s.Login, c.Repo) {
				continue
			}
			for _, l := range s.Languages {
				if langs[strings.ToLower(l)] {
					return &api.GuestHint{Login: s.Login, Name: s.Name, Avatar: s.AvatarURL, Repo: c.Repo,
						Why: "this changes " + l + " code"}
				}
			}
		}
	}
	return nil
}
