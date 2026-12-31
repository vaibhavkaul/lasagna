package daemon

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// RetireSubtasks takes subtasks off a project's plan when something else
// replaces them, or puts them back. A retired one's agent stops where it
// is, and it never starts if it hadn't. Nothing is deleted: its task,
// files, branch and PR stay, so it can go back on the plan.
func (s *Server) RetireSubtasks(projectID string, req api.RetireSubtasks) (api.Project, error) {
	if len(req.Keys) == 0 {
		return api.Project{}, badRequest("say which subtasks, by key")
	}
	if _, err := s.workshopProject(projectID); err != nil {
		return api.Project{}, err
	}
	// Not while subtasks are being started, so none starts as it's retired.
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	p := s.Projects().Projects[projectID]
	defer func() { s.writeTeam(projectID) }()
	keys, by := make([]string, len(req.Keys)), strings.TrimSpace(req.By)
	var err error
	for i, who := range req.Keys {
		if keys[i], err = findStep(p, who); err != nil {
			return p, err
		}
	}
	if by != "" {
		if by, err = findStep(p, by); err != nil {
			return p, err
		}
	}
	req.Keys = keys
	if req.Undo {
		for _, k := range req.Keys {
			if !hasSubtask(p.Retired, k) {
				return p, badRequestf("%s isn't a retired subtask of this project", k)
			}
		}
		for _, k := range req.Keys {
			if err := s.Store.RetireSubtask(projectID, k, 0, "", ""); err != nil {
				return p, err
			}
		}
		if err := s.planChanged(p, api.PlanChange{What: "Put back " + strings.Join(req.Keys, ", "), Why: req.Why}); err != nil {
			return p, err
		}
		for _, t := range p.Retired {
			if slices.Contains(req.Keys, t.Key) && !t.Linked && t.WorkID != "" {
				go s.resumeAgent(t.WorkID)
			}
		}
		return s.projectsChanged().Projects[projectID], nil
	}
	if by != "" && (!hasSubtask(p.Subtasks, by) || slices.Contains(req.Keys, by)) {
		return p, badRequestf("%s, which is to replace them, isn't a subtask that stays on the plan", by)
	}
	var out []api.Subtask
	rewired := map[string][]string{}
	for _, t := range p.Subtasks {
		if slices.Contains(req.Keys, t.Key) {
			out = append(out, t)
			continue
		}
		deps := slices.DeleteFunc(slices.Clone(t.DependsOn), func(d string) bool { return slices.Contains(req.Keys, d) })
		if len(deps) == len(t.DependsOn) {
			continue
		}
		if by == "" {
			return p, badRequestf("%s builds on one of them: say in by which subtask replaces them, or retire it too", t.Key)
		}
		if t.Key != by && !slices.Contains(deps, by) {
			deps = append(deps, by)
		}
		rewired[t.Key] = deps
	}
	for _, k := range req.Keys {
		if !hasSubtask(p.Subtasks, k) {
			return p, badRequestf("this project has no subtask %s on its plan", k)
		}
	}
	now := time.Now().Unix()
	for key, deps := range rewired {
		if err := s.Store.SetSubtaskDeps(projectID, key, deps); err != nil {
			return p, err
		}
	}
	for _, t := range out {
		if err := s.Store.RetireSubtask(projectID, t.Key, now, by, strings.TrimSpace(req.Why)); err != nil {
			return p, err
		}
	}
	for _, t := range out {
		if t.Linked || t.WorkID == "" {
			// A linked one is the user's own task: only its box goes.
			continue
		}
		if t.BoxID != "" {
			go s.dropSubtaskBox(projectID, t)
		} else {
			go s.dropOwnBox(t.WorkID)
		}
		go s.stopAll(t.WorkID)
	}
	what := "Took off " + strings.Join(req.Keys, ", ")
	if by != "" {
		what += ", replaced by " + by
	}
	if err := s.planChanged(p, api.PlanChange{What: what, Why: req.Why}); err != nil {
		return p, err
	}
	// The ones that waited for them may be free to start.
	go s.advanceProjects()
	return s.projectsChanged().Projects[projectID], nil
}

func hasSubtask(ts []api.Subtask, key string) bool {
	return slices.ContainsFunc(ts, func(t api.Subtask) bool { return t.Key == key })
}

// stopAll ends a task's agent and every agent its task was split into.
// Their conversations and files stay, to open and resume later.
func (s *Server) stopAll(id string) {
	works, err := s.AllWorks()
	if err != nil {
		return
	}
	seen := map[string]bool{}
	var stop func(id string)
	stop = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		_ = s.stopAgent(id)
		for _, w := range works {
			if w.ParentID == id {
				stop(w.ID)
			}
		}
	}
	stop(id)
}

// stopAgent ends the session a task's agent runs in, on whichever machine
// it is. One that hasn't started or has ended already is left as it is.
func (s *Server) stopAgent(id string) error {
	if isRemote(id) {
		_, err := s.askNodeAbout(id, http.MethodPost, "stop", struct{}{})
		return err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	switch w.Status {
	case api.StatusQueued, api.StatusEnded, api.StatusCompleted:
		return nil
	}
	if _, err := s.Tmux.Run("kill-session", "-t", "="+w.Session); err != nil && !strings.Contains(err.Error(), "can't find") && !tmux.NoServer(err) {
		return err
	}
	return s.endAgent(w)
}

// resumeAgent starts an ended agent again where its conversation was.
func (s *Server) resumeAgent(id string) {
	w, err := s.task(id)
	if err != nil || w.Status != api.StatusEnded {
		return
	}
	if isRemote(id) {
		_, _ = s.askNodeAbout(id, http.MethodPost, "resume", struct{}{})
		return
	}
	_, _ = s.resume(id, false, "")
}

func (s *Server) stopHandler(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, struct{}{}, s.stopAgent(r.PathValue("id")))
}
