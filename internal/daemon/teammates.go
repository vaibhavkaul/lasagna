package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/gitdiff"
	"github.com/vaibhavkaul/lasagna/internal/helpers"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Teammates: profiles of how the people the user works with review and
// write code, kept in the state dir's teammates folder. Builds run in the
// background and report progress on "teammates" events. Each work gets
// "Who will review this" (from the teammates' areas and the user's picks)
// in its CLAUDE.md, and a teammate's take on its plan, changes or PR as a
// chat card.

type tmJob struct {
	cancel   context.CancelFunc
	progress api.TeammateBuild
	stopped  bool
}

type tmState struct {
	mu     sync.Mutex
	builds map[string]*tmJob
	// repos maps a main checkout to its owner/name.
	repos map[string]string
	// onPR is each work's reviewers asked on its PRs, and when it was read.
	onPR map[string]prAsked
	// notesAt is when the works' reviewer notes were last brought up to
	// date by the poll.
	notesAt time.Time
	// takes are the takes running now, by id.
	takes map[string]bool
}

type prAsked struct {
	at     time.Time
	logins []string
	open   *api.PR
}

var tmStates sync.Map // *Server -> *tmState

func (s *Server) tm() *tmState {
	v, _ := tmStates.LoadOrStore(s, &tmState{builds: map[string]*tmJob{}, repos: map[string]string{},
		onPR: map[string]prAsked{}, takes: map[string]bool{}})
	return v.(*tmState)
}

func (s *Server) tmDir() string { return teammates.Dir(s.StateDir) }

// Errors the teammates API answers with.
var (
	errBuilding  = errors.New("that profile is being built already")
	errNoProfile = errors.New("that teammate's profile isn't built yet")
)

// Teammates lists the profiles, with any build's progress.
func (s *Server) Teammates() api.TeammateList {
	list, err := teammates.List(s.tmDir())
	if err != nil {
		log.Printf("teammates: %v", err)
	}
	st := s.tm()
	st.mu.Lock()
	for i := range list {
		if j, ok := st.builds[strings.ToLower(list[i].Login)]; ok {
			p := j.progress
			list[i].Build = &p
		}
	}
	st.mu.Unlock()
	return api.TeammateList{Teammates: list}
}

func (s *Server) teammate(login string) (api.Teammate, error) {
	t, ok := teammates.Find(s.Teammates().Teammates, login)
	if !ok {
		return t, teammates.ErrNoTeammate
	}
	return t, nil
}

func (s *Server) teammatesChanged() {
	list := s.Teammates()
	s.mu.Lock()
	s.broadcast(api.Event{Type: "teammates", Teammates: &list})
	s.mu.Unlock()
}

// knownRepos are the repos Lasagna knows, by name: the config's and the
// works', each with its owner/name on GitHub (empty when it isn't there).
func (s *Server) knownRepos() []api.TeammateRepoHit {
	paths := map[string]string{} // name -> main checkout
	var names []string
	add := func(name, path string) {
		if name == "" || path == "" {
			return
		}
		if _, ok := paths[name]; !ok {
			names = append(names, name)
			paths[name] = path
		}
	}
	for _, r := range s.config().Repos {
		add(r.Name, r.Path)
	}
	if works, err := s.Store.List(); err == nil {
		for _, w := range works {
			for _, r := range w.Repos {
				add(r.Name, r.Path)
			}
		}
	}
	sort.Strings(names)
	out := []api.TeammateRepoHit{}
	for _, n := range names {
		out = append(out, api.TeammateRepoHit{Name: n, Repo: s.ownerName(paths[n])})
	}
	return out
}

// ownerName is a checkout's owner/name on GitHub, remembered.
func (s *Server) ownerName(path string) string {
	st := s.tm()
	st.mu.Lock()
	n, ok := st.repos[path]
	st.mu.Unlock()
	if ok {
		return n
	}
	n, _ = links.Repo(path)
	st.mu.Lock()
	st.repos[path] = n
	st.mu.Unlock()
	return n
}

var ownerNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// resolveRepos turns repo names from the config and owner/name into
// owner/name, once each.
func (s *Server) resolveRepos(in []string) ([]string, error) {
	known := s.knownRepos()
	seen := map[string]bool{}
	var out []string
	for _, r := range in {
		r = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r), "https://github.com/"), ".git"))
		if r == "" {
			continue
		}
		full := ""
		if ownerNameRE.MatchString(r) {
			full = r
		} else {
			for _, k := range known {
				if strings.EqualFold(k.Name, r) {
					full = k.Repo
				}
			}
			if full == "" {
				return nil, fmt.Errorf("Lasagna doesn't know a repo %q on GitHub; give it as owner/name", r)
			}
		}
		if !seen[strings.ToLower(full)] {
			seen[strings.ToLower(full)] = true
			out = append(out, full)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("choose at least one repo to learn from")
	}
	return out, nil
}

// LookUpTeammate says who a login is and where in the repos Lasagna knows
// they review and open PRs lately.
func (s *Server) LookUpTeammate(ctx context.Context, login, since string) (api.TeammateLookup, error) {
	login = teammates.CleanLogin(login)
	since = teammates.CleanSince(since)
	u, err := teammates.LookUp(ctx, login)
	if err != nil {
		return api.TeammateLookup{}, friendly("looking up "+login, err)
	}
	out := api.TeammateLookup{Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL, Since: since, Repos: []api.TeammateRepoHit{}}
	from := teammates.SinceTime(since, time.Now())
	hits := s.knownRepos()
	var repos []string
	for i := range hits {
		if hits[i].Repo == "" {
			hits[i].Error = "not on GitHub"
			continue
		}
		repos = append(repos, hits[i].Repo)
	}
	// One GraphQL request counts every repo: the search API allows only
	// 30 a minute.
	counts, err := teammates.RepoCounts(ctx, u.Login, repos, from)
	if err != nil {
		return api.TeammateLookup{}, friendly("counting "+login+"'s activity", err)
	}
	for i := range hits {
		if c, ok := counts[hits[i].Repo]; ok {
			hits[i].Reviewed, hits[i].Authored = c.Reviewed, c.Authored
		}
	}
	// Most active first: the add sheet ticks the top few.
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].Reviewed+hits[i].Authored > hits[j].Reviewed+hits[j].Authored
	})
	for _, h := range hits {
		out.Reviewed += h.Reviewed
		out.Authored += h.Authored
	}
	out.Repos = hits
	return out, nil
}

// AddTeammate saves a new profile and starts building it.
func (s *Server) AddTeammate(ctx context.Context, req api.AddTeammate) (api.Teammate, error) {
	login := teammates.CleanLogin(req.Login)
	if !teammates.ValidLogin(login) {
		return api.Teammate{}, fmt.Errorf("%q isn't a GitHub username", req.Login)
	}
	if _, err := teammates.Load(s.tmDir(), login); err == nil {
		return api.Teammate{}, fmt.Errorf("%s is a teammate already; refresh their profile instead", login)
	}
	repos, err := s.resolveRepos(req.Repos)
	if err != nil {
		return api.Teammate{}, err
	}
	u, err := teammates.LookUp(ctx, login)
	if err != nil {
		return api.Teammate{}, friendly("looking up "+login, err)
	}
	t := api.Teammate{Login: u.Login, Name: u.Name, AvatarURL: u.AvatarURL, Repos: repos,
		Since: teammates.CleanSince(req.Since), Comments: req.Comments == nil || *req.Comments,
		PRs: req.PRs == nil || *req.PRs, Created: time.Now().Unix()}
	if req.Guest {
		// A guest reads public GitHub; Lasagna never contacts them.
		t.Source, t.Suggested = api.SourceGuest, strings.TrimSpace(req.Suggested)
	}
	if !t.Comments && !t.PRs {
		return api.Teammate{}, errors.New("learn from their review comments, their own PRs, or both")
	}
	if err := teammates.Save(s.tmDir(), teammates.File{Profile: t}); err != nil {
		return api.Teammate{}, err
	}
	// The picture comes first, so the card that shows the build has it.
	s.saveAvatar(ctx, t.Login, u.AvatarURL)
	if err := s.startBuild(t.Login); err != nil {
		return api.Teammate{}, err
	}
	if req.Guest {
		// They leave the suggestions.
		s.guestsChanged()
	}
	return s.teammate(t.Login)
}

// RefreshTeammate builds a profile again. What the request sets (repos,
// range, comments or PRs) is checked like an add and saved first; the rest
// stays as it was. The user's edits are kept either way.
func (s *Server) RefreshTeammate(login string, req api.RefreshTeammate) (api.Teammate, error) {
	f, err := teammates.Load(s.tmDir(), login)
	if err != nil {
		return api.Teammate{}, err
	}
	st := s.tm()
	st.mu.Lock()
	_, busy := st.builds[strings.ToLower(f.Profile.Login)]
	st.mu.Unlock()
	if busy {
		return api.Teammate{}, errBuilding
	}
	p := f.Profile
	if req.Since != "" {
		since, ok := teammates.ParseSince(req.Since)
		if !ok {
			return api.Teammate{}, fmt.Errorf("%q isn't a range Lasagna reads: 3m, 6m, 12m or 24m", req.Since)
		}
		p.Since = since
	}
	if req.Repos != nil {
		if p.Repos, err = s.resolveRepos(req.Repos); err != nil {
			return api.Teammate{}, err
		}
	}
	if req.Comments != nil {
		p.Comments = *req.Comments
	}
	if req.PRs != nil {
		p.PRs = *req.PRs
	}
	if !p.Comments && !p.PRs {
		return api.Teammate{}, errors.New("learn from their review comments, their own PRs, or both")
	}
	if p.Since != f.Profile.Since || p.Comments != f.Profile.Comments || p.PRs != f.Profile.PRs ||
		!slices.Equal(p.Repos, f.Profile.Repos) {
		if _, err := teammates.Update(s.tmDir(), login, func(f *teammates.File) error {
			f.Profile.Since, f.Profile.Repos, f.Profile.Comments, f.Profile.PRs = p.Since, p.Repos, p.Comments, p.PRs
			return nil
		}); err != nil {
			return api.Teammate{}, err
		}
	}
	if err := s.startBuild(f.Profile.Login); err != nil {
		return api.Teammate{}, err
	}
	return s.teammate(login)
}

// StopTeammate stops a build; the profile keeps what it had.
func (s *Server) StopTeammate(login string) error {
	st := s.tm()
	st.mu.Lock()
	defer st.mu.Unlock()
	j, ok := st.builds[strings.ToLower(login)]
	if !ok {
		return errors.New("that profile isn't being built")
	}
	j.stopped = true
	j.cancel()
	return nil
}

// RemoveTeammate deletes a profile and takes them off every work.
func (s *Server) RemoveTeammate(login string) error {
	_ = s.StopTeammate(login)
	if err := teammates.Remove(s.tmDir(), login); err != nil {
		return err
	}
	_ = s.Store.ForgetTeammate(login)
	s.teammatesChanged()
	s.guestsChanged()
	go s.reviewerNotes()
	return nil
}

// EditTeammate keeps the user's change to a profile line.
func (s *Server) EditTeammate(login string, e api.ProfileEdit) (api.Teammate, error) {
	_, err := teammates.Update(s.tmDir(), login, func(f *teammates.File) error {
		_, err := teammates.ApplyEdit(f, e, time.Now())
		return err
	})
	if err != nil {
		return api.Teammate{}, err
	}
	s.teammatesChanged()
	go s.reviewerNotes()
	return s.teammate(login)
}

func (s *Server) startBuild(login string) error {
	key := strings.ToLower(login)
	st := s.tm()
	st.mu.Lock()
	if _, ok := st.builds[key]; ok {
		st.mu.Unlock()
		return errBuilding
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &tmJob{cancel: cancel, progress: api.TeammateBuild{Stage: api.BuildLooking, Message: "starting", Started: time.Now().Unix()}}
	st.builds[key] = j
	st.mu.Unlock()
	s.teammatesChanged()
	go s.build(ctx, login, j)
	return nil
}

// build collects, sums up and saves one profile, and its avatar.
func (s *Server) build(ctx context.Context, login string, j *tmJob) {
	st := s.tm()
	defer func() {
		j.cancel()
		st.mu.Lock()
		delete(st.builds, strings.ToLower(login))
		st.mu.Unlock()
		s.teammatesChanged()
	}()
	progress := func(b api.TeammateBuild) {
		st.mu.Lock()
		b.Started = j.progress.Started
		j.progress = b
		st.mu.Unlock()
		s.teammatesChanged()
	}
	fail := func(err error) {
		log.Printf("teammates: building %s: %v", login, err)
		msg := teammates.Friendly(err)
		st.mu.Lock()
		if j.stopped {
			msg = "Stopped. Refresh to build it again."
		}
		st.mu.Unlock()
		_, _ = teammates.Update(s.tmDir(), login, func(f *teammates.File) error {
			f.Profile.Error = msg
			return nil
		})
	}
	f, err := teammates.Load(s.tmDir(), login)
	if err != nil {
		return
	}
	p := f.Profile
	u, err := teammates.LookUp(ctx, p.Login)
	if err != nil {
		fail(err)
		return
	}
	guest := teammates.IsGuest(p)
	c, err := teammates.Collect(ctx, teammates.Options{Login: p.Login, Repos: p.Repos,
		Since: teammates.SinceTime(p.Since, time.Now()), Comments: p.Comments, PRs: p.PRs, Guest: guest, Progress: progress})
	if err != nil {
		fail(err)
		return
	}
	progress(api.TeammateBuild{Stage: api.BuildClaude, Done: 1, Total: 1,
		Message: fmt.Sprintf("summing up %d review comments and %d PRs with Claude", len(c.Comments), len(c.PRs))})
	name := u.Name
	if name == "" {
		name = p.Login
	}
	var change func(*teammates.File) error
	if guest {
		g, err := teammates.SummarizeGuest(ctx, name, c)
		if err != nil {
			fail(err)
			return
		}
		change = func(f *teammates.File) error {
			f.Profile = teammates.BuiltGuest(f.Profile, u, c, g, time.Now())
			f.Profile.Fits = s.guestFits(f.Profile)
			return nil
		}
	} else {
		asks, style, blocks, err := teammates.Summarize(ctx, name, c)
		if err != nil {
			fail(err)
			return
		}
		change = func(f *teammates.File) error {
			f.Profile = teammates.Built(f.Profile, u, c, asks, style, blocks, time.Now())
			return nil
		}
	}
	if _, err := teammates.Update(s.tmDir(), login, change); err != nil {
		log.Printf("teammates: saving %s: %v", login, err)
		return
	}
	s.saveAvatar(ctx, login, u.AvatarURL)
	go s.reviewerNotes()
}

// KeepTeammates builds again each profile older than two weeks, one at a
// time, until ctx ends.
func (s *Server) KeepTeammates(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	for {
		st := s.tm()
		st.mu.Lock()
		busy := len(st.builds) > 0
		st.mu.Unlock()
		if !busy {
			for _, tm := range s.Teammates().Teammates {
				if teammates.Stale(tm, time.Now()) && tm.Error == "" {
					_ = s.startBuild(tm.Login)
					break
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// friendly logs the raw error and answers with plain words.
func friendly(what string, err error) error {
	log.Printf("teammates: %s: %v", what, err)
	return errors.New(teammates.Friendly(err))
}

// ---- who will review a work ----

// changed is what a work changed in each repo, as owner/name and paths.
func (s *Server) changedFor(w api.Work) []teammates.Changed {
	if isRemote(w.ID) {
		return s.remoteChanged(w)
	}
	var out []teammates.Changed
	for _, r := range w.Repos {
		repo := s.ownerName(r.Path)
		if repo == "" || r.Worktree == "" {
			continue
		}
		out = append(out, teammates.Changed{Repo: repo, Paths: changedPaths(r.Worktree)})
	}
	return out
}

// changedPaths lists the files a worktree changed since its base,
// committed or not, and new ones.
func changedPaths(dir string) []string {
	git := func(args ...string) []string {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		var out bytes.Buffer
		cmd.Stdout = &out
		if cmd.Run() != nil {
			return nil
		}
		return strings.Fields(out.String())
	}
	var paths []string
	if base := gitdiff.Base(dir); base != "" {
		paths = git("diff", "--name-only", base)
	}
	paths = append(paths, git("ls-files", "--others", "--exclude-standard")...)
	if len(paths) > 500 {
		paths = paths[:500]
	}
	return paths
}

// prReviewers are the reviewers asked on a work's open PRs, and the first
// open PR, read at most every five minutes. fresh false uses what was read
// last, without asking GitHub.
func (s *Server) prReviewers(w api.Work, fresh bool) prAsked {
	st := s.tm()
	st.mu.Lock()
	got, ok := st.onPR[w.ID]
	st.mu.Unlock()
	if !fresh || (ok && time.Since(got.at) < 5*time.Minute) {
		return got
	}
	var open []api.PR
	for _, r := range w.Repos {
		for _, p := range r.PRs {
			if p.State == "OPEN" {
				open = append(open, p)
			}
		}
	}
	for _, p := range w.LinkedPRs {
		if p.State == "OPEN" {
			open = append(open, p)
		}
	}
	got = prAsked{at: time.Now()}
	if len(open) > 0 {
		p := open[0]
		got.open = &p
	}
	for _, p := range open {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		b, err := teammates.GH(ctx, "pr", "view", p.URL, "--json", "reviewRequests,latestReviews")
		cancel()
		if err != nil {
			continue
		}
		var v struct {
			ReviewRequests []struct {
				Login string `json:"login"`
			} `json:"reviewRequests"`
			LatestReviews []struct {
				Author struct {
					Login string `json:"login"`
				} `json:"author"`
			} `json:"latestReviews"`
		}
		if json.Unmarshal(b, &v) != nil {
			continue
		}
		for _, r := range v.ReviewRequests {
			got.logins = append(got.logins, r.Login)
		}
		for _, r := range v.LatestReviews {
			got.logins = append(got.logins, r.Author.Login)
		}
	}
	st.mu.Lock()
	st.onPR[w.ID] = got
	st.mu.Unlock()
	return got
}

// WorkReviewers is who will likely review a work.
func (s *Server) WorkReviewers(w api.Work, fresh bool) api.WorkReviewers {
	tms := s.Teammates().Teammates
	if len(tms) == 0 {
		r := api.WorkReviewers{Reviewers: []api.WorkReviewer{}}
		if fresh {
			r.Guest = s.guestHint(w, s.changedFor(w))
		}
		return r
	}
	how, _ := s.Store.WorkReviewers(w.ID)
	changed := s.changedFor(w)
	r := teammates.Reviewers(tms, teammates.Suggest(tms, changed), s.prReviewers(w, fresh).logins, how)
	if fresh {
		// Only for the details panel: the CLAUDE.md note doesn't show it.
		r.Guest = s.guestHint(w, changed)
	}
	return r
}

// SetWorkReviewer adds a teammate to a work's reviewers, or takes one off.
func (s *Server) SetWorkReviewer(id string, req api.SetReviewer) (api.WorkReviewers, error) {
	w, err := s.takeWork(context.Background(), id)
	if err != nil {
		return api.WorkReviewers{}, err
	}
	if _, err := s.teammate(req.Login); err != nil {
		return api.WorkReviewers{}, err
	}
	how := "added"
	if req.Remove {
		how = "removed"
	}
	if err := s.Store.SetReviewer(id, req.Login, how); err != nil {
		return api.WorkReviewers{}, err
	}
	s.writeReviewersNote(w)
	return s.WorkReviewers(w, false), nil
}

// writeReviewersNote brings a work's "Who will review this" up to date in
// its CLAUDE.md, when it changed. A joined machine's work gets it from
// here, where the teammates are, and writes it there.
func (s *Server) writeReviewersNote(w api.Work) {
	if w.Status == api.StatusCompleted || (w.Folder == "" && !isRemote(w.ID)) {
		return
	}
	tms := s.Teammates().Teammates
	md := ""
	if len(tms) > 0 {
		md = teammates.ClaudeSection(tms, s.WorkReviewers(w, false))
	}
	if isRemote(w.ID) {
		s.sendReviewersNote(w.ID, md)
		return
	}
	putReviewersNote(w, md)
}

// putReviewersNote writes a work's "Who will review this" into its folder
// and its CLAUDE.md, when it changed; empty removes it.
func putReviewersNote(w api.Work, md string) {
	if w.Status == api.StatusCompleted || w.Folder == "" {
		return
	}
	path := filepath.Join(w.Folder, work.ReviewersNote)
	old, _ := os.ReadFile(path)
	if md == string(old) {
		return
	}
	if md == "" {
		_ = os.Remove(path)
	} else if err := os.WriteFile(path, []byte(md), 0o644); err != nil {
		return
	}
	_ = work.WriteClaudeMD(w)
}

// reviewerNotes brings every open work's note up to date, the joined
// machines' too.
func (s *Server) reviewerNotes() {
	works, err := s.Store.List()
	if err != nil {
		return
	}
	for _, w := range works {
		s.writeReviewersNote(w)
	}
	for _, w := range s.RemoteWorks() {
		if _, err := s.takesNode(w.ID); err == nil && !w.Offline {
			s.writeReviewersNote(w)
		}
	}
}

// maybeReviewerNotes runs reviewerNotes from the poll, at most every five
// minutes: what a work changes moves who should review it.
func (s *Server) maybeReviewerNotes() {
	st := s.tm()
	st.mu.Lock()
	due := time.Since(st.notesAt) >= 5*time.Minute
	if due {
		st.notesAt = time.Now()
	}
	st.mu.Unlock()
	if due {
		s.reviewerNotes()
	}
}

// ---- a teammate's take ----

func (s *Server) decoratePre(p api.PreReview) api.PreReview {
	_, err := os.Stat(teammates.AvatarPath(s.tmDir(), p.Login))
	p.Avatar = err == nil
	return p
}

func preItem(p api.PreReview) api.ChatItem {
	q := p
	return api.ChatItem{ID: "pre-" + p.ID, Kind: api.ChatPreReview, At: time.Unix(p.Created, 0).UTC().Format(time.RFC3339), PreReview: &q}
}

func (s *Server) preChanged(p api.PreReview) {
	p = s.decoratePre(p)
	s.mu.Lock()
	s.broadcast(api.Event{Type: "chat", ID: p.Work, Items: []api.ChatItem{preItem(p)}})
	s.mu.Unlock()
}

// withPreReviews merges a work's takes into its chat, by time.
func (s *Server) withPreReviews(id string, items []api.ChatItem) []api.ChatItem {
	pres, err := s.Store.PreReviews(id)
	if err != nil || len(pres) == 0 {
		return items
	}
	out := make([]api.ChatItem, 0, len(items)+len(pres))
	k := 0
	for _, it := range items {
		for k < len(pres) && it.At != "" && preItem(pres[k]).At < it.At {
			out = append(out, preItem(s.decoratePre(pres[k])))
			k++
		}
		out = append(out, it)
	}
	for ; k < len(pres); k++ {
		out = append(out, preItem(s.decoratePre(pres[k])))
	}
	return out
}

// PreReviews lists a work's takes.
func (s *Server) PreReviews(id string) ([]api.PreReview, error) {
	list, err := s.Store.PreReviews(id)
	out := []api.PreReview{}
	for _, p := range list {
		out = append(out, s.decoratePre(p))
	}
	return out, err
}

// StartPreReview starts a teammate's take on a work, in the background;
// the card shows on the chat at once and fills in when it's done.
func (s *Server) StartPreReview(id string, req api.StartPreReview) (api.PreReview, error) {
	p, t, w, err := s.newTake(id, req)
	if err != nil {
		return p, err
	}
	go s.runTake(p, t, w, req)
	return s.decoratePre(p), nil
}

// TakeNow runs a teammate's take and waits for it (workflows).
func (s *Server) TakeNow(id string, req api.StartPreReview) (api.PreReview, error) {
	p, t, w, err := s.newTake(id, req)
	if err != nil {
		return p, err
	}
	return s.runTake(p, t, w, req), nil
}

func (s *Server) newTake(id string, req api.StartPreReview) (api.PreReview, api.Teammate, api.Work, error) {
	w, err := s.takeWork(context.Background(), id)
	if err != nil {
		return api.PreReview{}, api.Teammate{}, w, err
	}
	t, err := s.teammate(req.Login)
	if err != nil {
		if errors.Is(err, teammates.ErrNoTeammate) && s.config().Remote.Main != "" {
			// A workflow fired on a joined machine: the teammates live on
			// its main.
			return api.PreReview{}, t, w, fmt.Errorf("%s isn't a teammate on this machine; teammates and their takes live on the main machine, %s", req.Login, s.config().Remote.Main)
		}
		return api.PreReview{}, t, w, err
	}
	if len(t.Asks)+len(t.Style)+len(t.Blocks) == 0 {
		return api.PreReview{}, t, w, errNoProfile
	}
	if pres, _ := s.Store.PreReviews(w.ID); len(pres) > 0 {
		for _, p := range pres {
			if p.State == api.PreReviewRunning && strings.EqualFold(p.Login, t.Login) {
				return api.PreReview{}, t, w, fmt.Errorf("%s's take on this work is still running", teammates.FirstName(t))
			}
		}
	}
	if req.Helper != "" {
		hs := s.HelpersStatus()
		ok := false
		for _, h := range helpers.Allowed(hs.Roster, hs.Allowed) {
			if h == req.Helper {
				ok = true
			}
		}
		if !hs.Enabled || !ok {
			return api.PreReview{}, t, w, fmt.Errorf("there is no helper %q", req.Helper)
		}
	}
	p := api.PreReview{Work: w.ID, Login: t.Login, Name: t.Name, Source: t.Source, Helper: req.Helper, State: api.PreReviewRunning,
		Created: time.Now().Unix()}
	if strings.TrimSpace(req.Message) != "" {
		p.Stage, p.Excerpt = api.TakeMessage, teammates.Excerpt(req.Message)
	}
	p, err = s.Store.AddPreReview(p)
	if err != nil {
		return p, t, w, err
	}
	s.preChanged(p)
	return p, t, w, nil
}

// takeInput reads what a take reviews, from the work's state: on this
// machine, or over the link to the joined machine it is on.
func (s *Server) takeInput(ctx context.Context, w api.Work, t api.Teammate, message string) (teammates.TakeInput, error) {
	d := api.Diff{Repos: []api.RepoDiff{}}
	if message == "" {
		var err error
		if d, err = s.workDiff(ctx, w); err != nil {
			return teammates.TakeInput{}, err
		}
	}
	text, files := teammates.DiffText(d)
	var open *api.PR
	if len(files) > 0 {
		open = s.prReviewers(w, true).open
	}
	in := teammates.TakeInput{Stage: teammates.PickStage(message, len(files), open), Diff: text, Files: files}
	switch in.Stage {
	case api.TakeMessage:
		in.Plan = message
	case api.TakePlan:
		if all, err := s.workChat(ctx, w); err == nil {
			in.Plan = teammates.PlanFrom(all)
		}
		if in.Plan == "" {
			in.Plan = teammates.PlanFallback(w)
		}
	case api.TakePR:
		in.PR = open.Number
		if repo, n, ok := prRef(open.URL); ok {
			in.Theirs, _ = teammates.TheirComments(ctx, t.Login, repo, n)
		}
	}
	return in, nil
}

var prURLRE = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/pull/(\d+)`)

func prRef(u string) (string, int, bool) {
	m := prURLRE.FindStringSubmatch(u)
	if m == nil {
		return "", 0, false
	}
	var n int
	fmt.Sscanf(m[2], "%d", &n)
	return m[1], n, n > 0
}

func (s *Server) runTake(p api.PreReview, t api.Teammate, w api.Work, req api.StartPreReview) api.PreReview {
	ctx := context.Background()
	in, err := s.takeInput(ctx, w, t, req.Message)
	if err != nil {
		p.State, p.Error, p.Updated = api.PreReviewFailed, "Couldn't read the work: "+err.Error(), time.Now().Unix()
		p.Findings = []api.PreReviewFinding{}
		_ = s.Store.UpdatePreReview(p)
		s.preChanged(p)
		return s.decoratePre(p)
	}
	p.Stage = in.Stage
	if in.Stage == api.TakePlan {
		p.Excerpt = teammates.Excerpt(in.Plan)
	}
	if in.Stage == api.TakePR {
		p.PR = in.PR
		if open := s.prReviewers(w, false).open; open != nil {
			p.PRURL = open.URL
		}
	}
	if req.Helper != "" {
		dir := w.Folder
		if isRemote(w.ID) {
			// The work's folder is on the other machine: the helper reads
			// the diff it is given.
			dir, _ = os.UserHomeDir()
		}
		p.Findings, p.Explains, err = teammates.TakeWith(ctx, req.Helper, dir, t, in)
	} else {
		p.Findings, p.Explains, err = teammates.Take(ctx, t, in)
	}
	p.State, p.Updated = api.PreReviewDone, time.Now().Unix()
	if err != nil {
		p.State, p.Error = api.PreReviewFailed, err.Error()
	}
	if p.Findings == nil {
		p.Findings = []api.PreReviewFinding{}
	}
	_ = s.Store.UpdatePreReview(p)
	s.preChanged(p)
	return s.decoratePre(p)
}

// errTakeState means the take's card can't do that now.
var errTakeState = errors.New("that take isn't waiting any more")

// FixPreReview tells the work's agent the checked findings: fix them (on
// code) or take them into the plan.
func (s *Server) FixPreReview(id, pid string, ids []string) (api.PreReview, error) {
	p, err := s.Store.PreReview(pid)
	if err != nil || p.Work != id {
		return p, store.ErrNoPreReview
	}
	if p.State != api.PreReviewDone && p.State != api.PreReviewFixing {
		return p, errTakeState
	}
	picked := teammates.Picked(p.Findings, ids)
	if len(picked) == 0 {
		return p, errors.New("check at least one finding")
	}
	t, err := s.teammate(p.Login)
	if err != nil {
		t = api.Teammate{Login: p.Login, Name: p.Name}
	}
	if err := s.tellWork(id, teammates.FixMessage(t, p.Stage, picked)); err != nil {
		return p, err
	}
	p.State, p.Updated = api.PreReviewFixing, time.Now().Unix()
	for _, f := range picked {
		p.Fixed = append(p.Fixed, f.ID)
	}
	if err := s.Store.UpdatePreReview(p); err != nil {
		return p, err
	}
	s.preChanged(p)
	return s.decoratePre(p), nil
}

// DismissPreReview puts a take's card away.
func (s *Server) DismissPreReview(id, pid string) (api.PreReview, error) {
	p, err := s.Store.PreReview(pid)
	if err != nil || p.Work != id {
		return p, store.ErrNoPreReview
	}
	p.State, p.Updated = api.PreReviewDismissed, time.Now().Unix()
	if err := s.Store.UpdatePreReview(p); err != nil {
		return p, err
	}
	s.preChanged(p)
	return s.decoratePre(p), nil
}

// ---- HTTP ----

func tmReply(w http.ResponseWriter, status int, v any, err error) {
	switch {
	case errors.Is(err, teammates.ErrNoTeammate), errors.Is(err, store.ErrNoPreReview), errors.Is(err, store.ErrNotFound), errors.Is(err, teammates.ErrNoLine):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, errBuilding), errors.Is(err, errTakeState):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	case v == nil:
		w.WriteHeader(status)
	default:
		writeJSON(w, status, v)
	}
}

func (s *Server) teammateRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /teammates", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Teammates())
	}))
	mux.HandleFunc("GET /teammates/lookup", guard(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("guest") == "1" || q.Get("guest") == "true" {
			l, err := s.LookUpGuest(r.Context(), q.Get("login"), q.Get("since"), q.Get("repo"))
			tmReply(w, http.StatusOK, l, err)
			return
		}
		l, err := s.LookUpTeammate(r.Context(), q.Get("login"), q.Get("since"))
		tmReply(w, http.StatusOK, l, err)
	}))
	s.guestRoutes(mux, guard)
	mux.HandleFunc("GET /teammates/repos", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.knownRepos())
	}))
	mux.HandleFunc("POST /teammates", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.AddTeammate
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		t, err := s.AddTeammate(r.Context(), req)
		tmReply(w, http.StatusCreated, t, err)
	}))
	mux.HandleFunc("GET /teammates/{login}", guard(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.teammate(r.PathValue("login"))
		tmReply(w, http.StatusOK, t, err)
	}))
	mux.HandleFunc("DELETE /teammates/{login}", guard(func(w http.ResponseWriter, r *http.Request) {
		tmReply(w, http.StatusNoContent, nil, s.RemoveTeammate(r.PathValue("login")))
	}))
	mux.HandleFunc("POST /teammates/{login}/refresh", guard(func(w http.ResponseWriter, r *http.Request) {
		// No body, or {}, builds it again as it was.
		var req api.RefreshTeammate
		if err := decode(r, &req); err != nil && !errors.Is(err, io.EOF) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		t, err := s.RefreshTeammate(r.PathValue("login"), req)
		tmReply(w, http.StatusOK, t, err)
	}))
	mux.HandleFunc("POST /teammates/{login}/stop", guard(func(w http.ResponseWriter, r *http.Request) {
		tmReply(w, http.StatusNoContent, nil, s.StopTeammate(r.PathValue("login")))
	}))
	mux.HandleFunc("POST /teammates/{login}/edits", guard(func(w http.ResponseWriter, r *http.Request) {
		var e api.ProfileEdit
		if err := decode(r, &e); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		t, err := s.EditTeammate(r.PathValue("login"), e)
		tmReply(w, http.StatusOK, t, err)
	}))
	mux.HandleFunc("GET /teammates/{login}/avatar", guard(func(w http.ResponseWriter, r *http.Request) {
		login := r.PathValue("login")
		if !teammates.ValidLogin(login) {
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(teammates.AvatarPath(s.tmDir(), login))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", http.DetectContentType(b))
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(b)
	}))
	mux.HandleFunc("GET /works/{id}/reviewers", guard(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		wk, err := s.takeWork(r.Context(), id)
		if err != nil && isRemote(id) && !errors.Is(err, store.ErrNotFound) {
			// Offline, or on a machine to update: say so instead of
			// failing.
			writeJSON(w, http.StatusOK, api.WorkReviewers{Reviewers: []api.WorkReviewer{}, Note: err.Error()})
			return
		}
		if err != nil {
			tmReply(w, 0, nil, err)
			return
		}
		writeJSON(w, http.StatusOK, s.WorkReviewers(wk, true))
	}))
	mux.HandleFunc("POST /works/{id}/reviewers", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetReviewer
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rv, err := s.SetWorkReviewer(r.PathValue("id"), req)
		tmReply(w, http.StatusOK, rv, err)
	}))
	mux.HandleFunc("POST /works/{id}/prereview", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.StartPreReview
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := s.StartPreReview(r.PathValue("id"), req)
		tmReply(w, http.StatusAccepted, p, err)
	}))
	mux.HandleFunc("GET /works/{id}/prereviews", guard(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.PreReviews(r.PathValue("id"))
		tmReply(w, http.StatusOK, list, err)
	}))
	mux.HandleFunc("POST /works/{id}/prereviews/{pid}/fix", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.FixFindings
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := s.FixPreReview(r.PathValue("id"), r.PathValue("pid"), req.IDs)
		tmReply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/prereviews/{pid}/dismiss", guard(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.DismissPreReview(r.PathValue("id"), r.PathValue("pid"))
		tmReply(w, http.StatusOK, p, err)
	}))
}

// saveAvatar keeps a copy of someone's GitHub avatar; a failure leaves
// their initials.
func (s *Server) saveAvatar(ctx context.Context, login, url string) {
	if url == "" {
		return
	}
	b, err := teammates.FetchAvatar(ctx, url)
	if err != nil {
		log.Printf("teammates: avatar of %s: %v", login, err)
		return
	}
	_ = os.WriteFile(teammates.AvatarPath(s.tmDir(), login), b, 0o600)
}
