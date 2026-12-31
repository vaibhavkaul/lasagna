package daemon

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// restSettle is how long an agent has been quiet before it says anything
// about its task: between two turns it's only a moment.
var restSettle = time.Minute

// backgroundMax is how long something running in the background explains a
// quiet agent. Past it, it's more likely a server left running.
const backgroundMax = time.Hour

// rest is why a task's agent is quiet: something is wrong with the task and
// nobody is on it, or what it waits for.
type rest struct {
	stopped bool
	why     string
}

// setRests puts why each quiet task's agent is quiet on its stage.
func (s *Server) setRests(t api.TaskStages) {
	for id, st := range t.Stages {
		if v, ok := s.rests.Load(id); ok && st.Needs == "" && unfinished(st) {
			st.Stopped, st.Idle = v.(rest).stopped, v.(rest).why
			t.Stages[id] = st
		}
	}
}

func unfinished(st api.TaskStage) bool {
	return st.Stage == api.TaskPlanning || st.Stage == api.TaskBuilding || st.Stage == api.TaskVerified
}

// watchRests looks at every unfinished task whose agent is quiet. One that
// is finished but whose card wasn't moved along is moved; for the others it
// keeps why, and calls only what it knows to be wrong stopped.
func (s *Server) watchRests(projects map[string]api.Project, stages api.TaskStages) {
	works, err := s.AllWorks()
	if err != nil {
		return
	}
	if s.hasMain.Load() {
		stages.Stages = nil // the main has the plans that say what a task waits for
		s.rests.Clear()
	}
	changed := false
	for id, st := range stages.Stages {
		r, known := s.restOf(id, st, works, projects, stages)
		if !known {
			_, had := s.rests.LoadAndDelete(id)
			changed = changed || had
			continue
		}
		if was, had := s.rests.Swap(id, r); !had || was != r {
			changed = true
		}
	}
	if changed {
		t := s.TaskStages()
		s.emit(api.Event{Type: "stages", Stages: &t})
	}
}

// restOf is why a task's agent is quiet, once it has been for a while; not
// known while anyone is at work on it, it waits for the user, or it's done.
func (s *Server) restOf(id string, st api.TaskStage, works []api.Work, projects map[string]api.Project, stages api.TaskStages) (rest, bool) {
	at := slices.IndexFunc(works, func(w api.Work) bool { return w.ID == id })
	if at < 0 {
		return rest{}, false
	}
	w := works[at]
	var p api.Project
	t := api.Subtask{WorkID: id}
	for _, q := range projects {
		if q.Verifier == id || q.ID == id && len(q.Subtasks) > 0 {
			return rest{}, false // it follows the others
		}
		if i := slices.IndexFunc(q.Subtasks, func(t api.Subtask) bool { return t.WorkID == id && !t.Linked }); i >= 0 {
			p, t = q, q.Subtasks[i]
		}
	}
	prs := s.stepPRs(t)
	heads := map[string]string{}
	for _, pr := range prs {
		heads[pr.URL] = pr.Commit
	}
	if st.Stage == api.TaskTesting || st.Stage == api.TaskDone {
		// Sent back from here, it isn't finished again before something new
		// is pushed.
		s.finishedAt.Store(id, heads)
		return rest{}, false
	}
	child := slices.ContainsFunc(works, func(c api.Work) bool { return c.ParentID == id && c.Status == api.StatusNeedsInput })
	if !unfinished(st) || st.Needs != "" || t.MoveTo != "" || w.Offline || child || !s.agentRests(id) ||
		w.Status != api.StatusIdle && w.Status != api.StatusEnded || s.subtaskFinished(t, stages) {
		s.settling.Delete("rest " + id)
		return rest{}, false
	}
	r, finished := s.whyQuiet(p, t, w, st, prs, heads)
	if !s.settled("rest "+id, fmt.Sprint(r, finished, heads), restSettle) {
		return rest{}, false
	}
	if finished {
		s.finishedAt.Store(id, heads)
		move := func() {
			if _, err := s.StageTask(id, api.TaskTesting); err != nil {
				s.finishedAt.Delete(id)
			}
		}
		if isRemote(id) {
			go move()
		} else {
			move()
		}
		return rest{}, false
	}
	return r, true
}

// whyQuiet says why a task's agent rests, or that the task is finished: its
// PRs are open and green, and nobody has more to do on them.
func (s *Server) whyQuiet(p api.Project, t api.Subtask, w api.Work, st api.TaskStage, prs []api.PR, heads map[string]string) (rest, bool) {
	if w.Status == api.StatusEnded {
		return rest{true, "Its agent was closed"}, false
	}
	if w.StatusDetail == api.BackgroundDetail && !s.settled("background "+w.ID, "", backgroundMax) {
		return rest{why: "Working in the background"}, false
	} else if w.StatusDetail != api.BackgroundDetail {
		s.settling.Delete("background " + w.ID)
	}
	open := slices.DeleteFunc(slices.Clone(prs), func(pr api.PR) bool { return pr.State != "OPEN" })
	pending, unchecked, draft := false, false, false
	for _, pr := range open {
		switch {
		case pr.Conflict:
			return rest{true, "Conflicts with " + orBase(pr.Base)}, false
		case pr.CI == "failing":
			return rest{true, failing(pr)}, false
		}
		pending = pending || pr.CI == "pending"
		unchecked = unchecked || pr.CI == ""
		draft = draft || pr.Draft
	}
	if unchecked && !s.settled("checks "+w.ID, fmt.Sprint(heads), retestNoCheck) {
		pending = true // they may not have started
	}
	if pending {
		return rest{why: "Waits for its checks"}, false
	}
	done, _ := s.finishedAt.Load(w.ID)
	same := done != nil && maps.Equal(done.(map[string]string), heads)
	if st.Stage != api.TaskPlanning && len(open) > 0 && len(prs) >= len(t.Repos) && !draft && !same {
		return rest{}, true
	}
	if p.ID != "" {
		if on := s.waitingOn(p, t); len(on) > 0 {
			return rest{why: "Waits for " + strings.Join(on, ", ")}, false
		}
	}
	if w.StatusDetail == api.RepliedDetail {
		return rest{why: "Replied to you"}, false
	}
	return rest{true, "Agent stopped before it finished"}, false
}

func orBase(base string) string {
	if base == "" {
		return "its base"
	}
	return base
}

// failing names the check that failed.
func failing(pr api.PR) string {
	switch len(pr.Failing) {
	case 0:
		return "Checks failing"
	case 1:
		return pr.Failing[0] + " is failing"
	}
	return fmt.Sprintf("%s and %d more are failing", pr.Failing[0], len(pr.Failing)-1)
}
