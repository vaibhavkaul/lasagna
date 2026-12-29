package daemon

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A project's trial is everything it has built so far running in one place,
// for the user to use: its agent combines the PRs, keeps the app up and
// says what to check in it.

// tryHow is how a project's agent sets its trial up.
const tryHow = `- Work out what a person would open (a web app with its API, a service with its console) and how each repo runs locally: its README, scripts and skills say.
- Combine the PRs that are ready: a worktree of your own per repo, on a throwaway branch, with every ready PR merged in (for a stack, its last one). Never push that branch, and leave the subtasks' own worktrees alone. Sort out small conflicts there; tell the subtask about a big one.
- Run it on this machine with the project's flags on and made-up data, never production or customers' data, on ports nothing uses. Start it in a tmux session of its own (` + "`tmux -L lasagna new-session -d -s <this task's id>-try`" + `), so it stays up when your turn ends.
- Use it yourself first: open it, sign in and go through the main path.
- Then call the lasagna ` + "`project_try`" + ` tool with where to open it, how to sign in (a test account), the keys of the PRs in it, what you left out and why, and the few things to check, in order: what to do and what they should see. Work backwards from what the project is for, not from the PRs: about three to eight checks for the whole.
- If you can't get it running without something only the user has, stop with ` + "`task_needs_you`" + `, kind setup, and say exactly what.`

// trialProject is the project id with its trial, made if it has none.
func (s *Server) trialProject(id string) (api.Project, *api.Trial, error) {
	if _, err := s.workshopProject(id); err != nil {
		return api.Project{}, nil, err
	}
	p := s.Projects().Projects[id]
	if p.Trial == nil {
		p.Trial = &api.Trial{}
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
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	p, was, err := s.trialProject(id)
	if err != nil {
		return p, err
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
	seen := map[string]bool{}
	for i := range req.Checks {
		c := &req.Checks[i]
		c.Key, c.Title = strings.TrimSpace(c.Key), strings.TrimSpace(c.Title)
		if c.Key == "" || c.Title == "" || seen[c.Key] {
			return p, badRequest("each check needs a title and a key of its own")
		}
		seen[c.Key] = true
		c.Result, c.Note = "", ""
		if slices.ContainsFunc(was.Checks, func(o api.TrialCheck) bool { return o.Key == c.Key && o.Result == api.CheckWorks }) {
			c.Result = api.CheckWorks
		}
	}
	return s.saveTrial(id, &api.Trial{Apps: req.Apps, Includes: req.Includes, LeftOut: req.LeftOut, Checks: req.Checks, Updated: time.Now().Unix()})
}

// AskTrial has a project's agent get the trial running, or bring it up to
// date with the PRs that are ready now.
func (s *Server) AskTrial(id string, req api.AskTrial) (api.Project, error) {
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	p, t, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	msg := "Get what this project has built so far running, so I can use it instead of reading its PRs one by one.\n\n" + tryHow
	if len(t.Apps) > 0 {
		msg = "Bring the running app I try this project in up to date: the PRs ready now in it, and up. Then call project_try again.\n\n" + tryHow
	}
	if n := strings.TrimSpace(req.Note); n != "" {
		msg += "\n\n" + n
	}
	msg += "\n\nIf you don't have the project_try tool (your session is older than it), write what you'd pass it as JSON to a file in your work folder and run `lasagna work try <file>`; `lasagna work try` alone shows the shape."
	if _, err := s.deliver(id, msg, api.DeliveryUnblocked); err != nil {
		return p, err
	}
	t.Asked = time.Now().Unix()
	return s.saveTrial(id, t)
}

// CheckTrial is the user's word on one check. The project's agent hears
// about one that doesn't work.
func (s *Server) CheckTrial(id, key string, req api.CheckTrial) (api.Project, error) {
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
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
		if _, err := s.deliver(id, "I tried the running app. \""+c.Title+"\" ("+c.Key+") isn't right: "+c.Note+
			"\n\nFind which PR it's in and pass it on with subtask_message. When the fix is ready, put it in the running app and call project_try again.", api.DeliveryUnblocked); err != nil {
			return p, err
		}
	default:
		return p, badRequestf("a check is %q, %q or empty", api.CheckWorks, api.CheckWrong)
	}
	c.Result = req.Result
	return s.saveTrial(id, t)
}
