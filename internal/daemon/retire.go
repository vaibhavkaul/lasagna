package daemon

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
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
		return s.projectsChanged().Projects[projectID], nil
	}
	by := strings.TrimSpace(req.By)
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
		}
		go s.interruptAll(t.WorkID)
	}
	return s.projectsChanged().Projects[projectID], nil
}

func hasSubtask(ts []api.Subtask, key string) bool {
	return slices.ContainsFunc(ts, func(t api.Subtask) bool { return t.Key == key })
}

// interruptAll stops the turn of a task's agent and of every agent its
// task was split into. Their sessions stay, to open or carry on later.
func (s *Server) interruptAll(id string) {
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
		if w, err := s.task(id); err == nil && w.Status == api.StatusWorking {
			s.interrupt(w)
		}
		for _, w := range works {
			if w.ParentID == id {
				stop(w.ID)
			}
		}
	}
	stop(id)
}

func (s *Server) interrupt(w api.Work) {
	if isRemote(w.ID) {
		_, _ = s.askNodeAbout(w.ID, http.MethodPost, "keys", map[string][]string{"keys": {"Escape"}})
		return
	}
	if pane, err := s.agentPane(w); err == nil {
		s.leaveMode(pane)
		_, _ = s.Tmux.Run("send-keys", "-t", pane, "Escape")
	}
}
