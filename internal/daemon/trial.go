package daemon

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A project's trial is everything it has built so far running in one place,
// for the user to use: its verifier combines the PRs, keeps the app up and
// says what to check in it (verify.go).

// tryHow is how a project's running app is put together.
const tryHow = `- Work out what a person would open (a web app with its API, a service with its console) and how each repo runs locally: its README, scripts and skills say.
- Combine the PRs that are ready: a worktree of your own per repo, on a throwaway branch, with every ready PR merged in (for a stack, its last one). Never push that branch, and leave the subtasks' own worktrees alone. Sort out small conflicts there; tell the subtask about a big one.
- Run it on this machine with the project's flags on and made-up data, never production or customers' data, on ports nothing uses. Start it in a tmux session of its own (` + "`tmux -L lasagna new-session -d -s <this task's id>-try`" + `), so it stays up when your turn ends. Every part of it listens on 127.0.0.1 and runs in that session: when this isn't the machine the user sits at, Lasagna brings those ports to them.
- Use it yourself first: open it, sign in and go through the main path.
- Then call the lasagna ` + "`project_try`" + ` tool with where to open it, how to sign in (a test account), the keys of the PRs in it, and what you left out and why.
- If you can't get it running without something only the user has, stop with ` + "`task_needs_you`" + `, kind setup, and say exactly what.`

// trialProject is the project id with its trial, made if it has none. id
// may be its verifier's. The caller holds trialMu until it has saved it.
func (s *Server) trialProject(id string) (api.Project, *api.Trial, error) {
	id = s.verifies(id)
	if _, err := s.workshopProject(id); err != nil {
		return api.Project{}, nil, err
	}
	p := s.Projects().Projects[id]
	if p.Trial == nil {
		p.Trial = &api.Trial{}
	}
	if _, err := s.firstRuns(p, p.Trial); err != nil {
		return p, nil, err
	}
	return p, p.Trial, nil
}

func (s *Server) saveTrial(id string, t *api.Trial) (api.Project, error) {
	if err := s.Store.SetTrial(id, t, time.Now().Unix()); err != nil {
		return api.Project{}, err
	}
	return s.projectsChanged().Projects[id], nil
}

// SetTrial is what a project's agent has running. A check that worked keeps
// its tick, by key; one that didn't is to be tried again.
func (s *Server) SetTrial(id string, req api.SetTrial) (api.Project, error) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, was, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	if id == p.ID && p.Verifier != "" {
		return p, errVerifierDoes
	}
	if len(req.Apps) == 0 {
		return p, badRequest("say what is running: at least one app with its url")
	}
	for i := range req.Apps {
		a := &req.Apps[i]
		a.Name = strings.TrimSpace(a.Name)
		u, err := url.Parse(strings.TrimSpace(a.URL))
		if a.Name == "" || err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return p, badRequestf("app %q needs a name and an http address", a.Name)
		}
		a.URL = u.String()
	}
	for _, k := range req.Includes {
		if !slices.ContainsFunc(p.Subtasks, func(t api.Subtask) bool { return t.Key == k }) {
			return p, badRequestf("%q isn't one of the project's PRs", k)
		}
	}
	if len(req.Checks) > 0 {
		if err := cleanChecks(req.Checks, was.Checks); err != nil {
			return p, err
		}
		was.Checks = req.Checks
	}
	was.Apps, was.Includes, was.LeftOut = req.Apps, req.Includes, req.LeftOut
	was.Updated = time.Now().Unix()
	return s.saveTrial(p.ID, was)
}

// cleanChecks checks new checks. One that worked for the user before keeps
// its tick, by key; how it went for the verifier stays too.
func cleanChecks(checks, was []api.TrialCheck) error {
	seen := map[string]bool{}
	for i := range checks {
		c := &checks[i]
		c.Key, c.Title = strings.TrimSpace(c.Key), strings.TrimSpace(c.Title)
		if c.Key == "" || c.Title == "" || seen[c.Key] {
			return badRequest("each check needs a title and a key of its own")
		}
		seen[c.Key] = true
		c.Result, c.Note, c.Tested, c.Saw, c.Proof = "", "", "", "", nil
		if j := slices.IndexFunc(was, func(o api.TrialCheck) bool { return o.Key == c.Key }); j >= 0 {
			c.Tested, c.Saw, c.Proof = was[j].Tested, was[j].Saw, was[j].Proof
			if was[j].Result == api.CheckWorks {
				c.Result = api.CheckWorks
			}
		}
	}
	return nil
}

// CheckTrial is the user's word on one check. The lead hears about one that
// doesn't work, and a phase whose checks all do is verified.
func (s *Server) CheckTrial(id, key string, req api.CheckTrial) (api.Project, error) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, t, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	i := slices.IndexFunc(t.Checks, func(c api.TrialCheck) bool { return c.Key == key })
	if i < 0 {
		return p, badRequestf("there is no check %q", key)
	}
	c := &t.Checks[i]
	c.Note = strings.TrimSpace(req.Note)
	switch req.Result {
	case api.CheckWorks, "":
		c.Note = ""
	case api.CheckWrong:
		if c.Note == "" {
			return p, badRequest("say what's wrong")
		}
		msg := "I tried the running app. \"" + c.Title + "\" (" + c.Key + ") isn't right: " + c.Note
		if p.Verifier == "" {
			msg += "\n\nFind which PR it's in and pass it on with subtask_message. When the fix is ready, put it in the running app and call project_try again."
		} else {
			msg += "\n\nFind which step it's in and pass it on with subtask_message. If it isn't in a PR but in how the app runs here, tell me."
		}
		if _, err := s.deliver(p.ID, msg, api.DeliveryUnblocked); err != nil {
			return p, err
		}
	default:
		return p, badRequestf("a check is %q, %q or empty", api.CheckWorks, api.CheckWrong)
	}
	c.Result = req.Result
	if f := phaseTest(t, c.Phase); f.Tested != 0 {
		settle(t, f)
		if n := len(f.Runs); n > 0 {
			checks := f.Runs[n-1].Checks
			if i := slices.IndexFunc(checks, func(r api.RunCheck) bool { return r.Key == key }); i >= 0 {
				checks[i].User, checks[i].UserNote = c.Result, c.Note
			}
		}
	}
	return s.saveTrial(p.ID, t)
}
