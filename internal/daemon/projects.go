package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// A workshop task can be a project: its agent writes a plan, links work
// already under way to the subtasks it covers, and adds the rest as
// subtasks, each a workshop task of its own with a fresh agent. Subtasks
// start at once unless they wait on another, and start when that one is
// ready for testing (a linked one counts as ready). A heavy subtask gets a
// cloud build box while it builds, within a daily spend cap.

// projectsChanged tells every client about the projects.
func (s *Server) projectsChanged() api.Projects {
	p := s.Projects()
	s.emit(api.Event{Type: "projects", Projects: &p})
	return p
}

// Projects is every project's plan and subtasks. A read that fails serves
// none rather than failing the snapshot.
func (s *Server) Projects() api.Projects {
	if s.Store == nil {
		return api.Projects{Projects: map[string]api.Project{}}
	}
	p, err := s.Store.Projects()
	if err != nil {
		return api.Projects{Projects: map[string]api.Project{}}
	}
	stages := s.TaskStages()
	for id, pr := range p.Projects {
		for i, t := range pr.Subtasks {
			if t.WorkID == "" {
				continue
			}
			pr.Subtasks[i].Stage = stages.Stages[t.WorkID].Stage
			if w, err := s.Store.Get(t.WorkID); err == nil {
				pr.Subtasks[i].Status = w.Status
			}
		}
		p.Projects[id] = pr
	}
	return p
}

// projectOf is the project a subtask's task belongs to, and its key.
func (s *Server) projectOf(workID string) (api.Project, string, bool) {
	for _, p := range s.Projects().Projects {
		for _, t := range p.Subtasks {
			if !t.Linked && t.WorkID == workID {
				return p, t.Key, true
			}
		}
	}
	return api.Project{}, "", false
}

// workshopProject checks id is a workshop task that may be a project.
func (s *Server) workshopProject(id string) (api.Work, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	if _, ok := s.TaskStages().Stages[id]; !ok {
		return w, badRequest("only a workshop task can be a project")
	}
	if _, _, ok := s.projectOf(id); ok {
		return w, badRequest("this task is a subtask: subtasks don't split again; tell the project's agent in your hand-off instead")
	}
	return w, nil
}

// SetProjectPlan keeps a project's plan.
func (s *Server) SetProjectPlan(id string, req api.SetPlan) (api.Project, error) {
	if strings.TrimSpace(req.Plan) == "" {
		return api.Project{}, badRequest("the plan is empty")
	}
	if _, err := s.workshopProject(id); err != nil {
		return api.Project{}, err
	}
	if err := s.Store.SetPlan(id, req.Plan, time.Now().Unix()); err != nil {
		return api.Project{}, err
	}
	return s.projectsChanged().Projects[id], nil
}

// AddSubtask adds a subtask to a project: linked to work already under
// way, or a new workshop task that starts now, or once what it depends on
// is ready.
func (s *Server) AddSubtask(projectID string, req api.AddSubtask) (api.Project, error) {
	req.Key, req.Title = strings.TrimSpace(req.Key), strings.TrimSpace(req.Title)
	if req.Key == "" || req.Title == "" {
		return api.Project{}, badRequest("a subtask needs a key and a title")
	}
	parent, err := s.workshopProject(projectID)
	if err != nil {
		return api.Project{}, err
	}
	project := s.Projects().Projects[projectID]
	for _, d := range req.DependsOn {
		if !slices.ContainsFunc(project.Subtasks, func(t api.Subtask) bool { return t.Key == d }) {
			return api.Project{}, badRequestf("depends_on names %s, which isn't a subtask of this project yet: add it first", d)
		}
	}
	t := api.Subtask{Key: req.Key, Title: req.Title, DependsOn: req.DependsOn, Heavy: req.Heavy,
		Repos: req.Repos, PR: strings.TrimSpace(req.PR), Created: time.Now().Unix()}
	if req.Link {
		if req.WorkID == "" && t.PR == "" {
			return api.Project{}, badRequest("a linked subtask needs the task id or PR of the work already under way")
		}
		if req.WorkID != "" {
			if _, err := s.Store.Get(req.WorkID); err != nil {
				return api.Project{}, fmt.Errorf("task %s: %w", req.WorkID, err)
			}
		}
		t.Linked, t.WorkID, t.Heavy = true, req.WorkID, false
		if err := s.Store.AddSubtask(projectID, t); err != nil {
			return api.Project{}, subtaskErr(err)
		}
		p := s.projectsChanged().Projects[projectID]
		go s.advanceProjects()
		return p, nil
	}
	if strings.TrimSpace(req.Brief) == "" {
		return api.Project{}, badRequest("a subtask needs a brief: its agent starts from it alone")
	}
	waiting := s.waitingOn(project, req.DependsOn)
	if len(waiting) > 0 {
		t.Note = "Waits for " + strings.Join(waiting, ", ")
	}
	// Recorded first, so a subtask whose task fails to start isn't lost
	// and its key can't be added twice.
	if err := s.Store.AddSubtask(projectID, t); err != nil {
		return api.Project{}, subtaskErr(err)
	}
	child, err := s.CreateWork(api.CreateWork{Summary: req.Title, ParentID: projectID,
		Handoff: s.subtaskHandoff(parent, project, req), Area: s.Areas().Places[projectID].Area,
		Workshop: true, Queue: len(waiting) > 0})
	if err != nil {
		_ = s.Store.SetSubtaskNote(projectID, t.Key, "Couldn't start: "+err.Error())
		s.projectsChanged()
		return api.Project{}, err
	}
	_ = s.Store.SetSubtaskWork(projectID, t.Key, child.ID)
	if len(waiting) > 0 && s.Store.SetStage(child.ID, api.TaskQueued, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	return s.projectsChanged().Projects[projectID], nil
}

func subtaskErr(err error) error {
	if errors.Is(err, store.ErrSubtaskExists) {
		return badRequest(err.Error())
	}
	return err
}

// subtaskReady says whether a subtask is far enough along for the ones
// that wait on it: linked (already under way), or ready for testing, done
// or completed.
func (s *Server) subtaskReady(t api.Subtask, stages api.TaskStages) bool {
	if t.Linked {
		return true
	}
	if t.WorkID == "" {
		return false
	}
	if st, ok := stages.Stages[t.WorkID]; ok && (st.Stage == api.TaskTesting || st.Stage == api.TaskDone) {
		return true
	}
	w, err := s.Store.Get(t.WorkID)
	return err == nil && w.Status == api.StatusCompleted
}

// waitingOn is the titles of the subtasks among deps that aren't ready.
func (s *Server) waitingOn(p api.Project, deps []string) []string {
	stages := s.TaskStages()
	var out []string
	for _, d := range deps {
		for _, t := range p.Subtasks {
			if t.Key == d && !s.subtaskReady(t, stages) {
				out = append(out, t.Title)
			}
		}
	}
	return out
}

// subtaskHandoff is what a subtask's agent starts from: the project, its
// own brief, and what the subtasks it builds on did.
func (s *Server) subtaskHandoff(parent api.Work, p api.Project, req api.AddSubtask) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a fresh agent on one subtask (%s) of the workshop project %q (task %s). The project's agent planned it and wrote this brief; build only this subtask, on a branch of your own, and open its own PR. If you find the plan is wrong for your part, say so in your hand-off rather than changing other subtasks' scope.\n\n", req.Key, parent.Summary, parent.ID)
	b.WriteString("## Brief\n\n" + strings.TrimSpace(req.Brief) + "\n")
	if len(req.Repos) > 0 {
		b.WriteString("\nRepos: " + strings.Join(req.Repos, ", ") + "\n")
	}
	if len(req.DependsOn) > 0 {
		b.WriteString("\n## Builds on\n\nThese subtasks come first. Build on their branches or PRs (not main) when you need their changes:\n")
		for _, d := range req.DependsOn {
			for _, t := range p.Subtasks {
				if t.Key == d {
					b.WriteString("- " + s.describeSubtask(t) + "\n")
				}
			}
		}
	}
	return b.String()
}

// describeSubtask is one line about a subtask: its title, task, branches
// and PRs.
func (s *Server) describeSubtask(t api.Subtask) string {
	parts := []string{t.Key + ": " + t.Title}
	if t.WorkID != "" {
		parts = append(parts, "task "+t.WorkID)
		if w, err := s.Store.Get(t.WorkID); err == nil {
			for _, r := range w.Repos {
				if r.Branch != "" {
					parts = append(parts, r.Name+" branch "+r.Branch)
				}
				for _, pr := range r.PRs {
					parts = append(parts, pr.URL)
				}
			}
			for _, pr := range w.LinkedPRs {
				parts = append(parts, pr.URL)
			}
		}
	}
	if t.PR != "" {
		parts = append(parts, t.PR)
	}
	return strings.Join(parts, ", ")
}

// advanceProjects starts subtasks whose wait is over, and gives heavy
// subtasks a build box while they build and takes it away after.
func (s *Server) advanceProjects() {
	if s.Store == nil {
		return
	}
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	stages := s.TaskStages()
	changed := false
	for _, p := range s.Projects().Projects {
		for _, t := range p.Subtasks {
			if t.Linked || t.WorkID == "" {
				continue
			}
			w, err := s.Store.Get(t.WorkID)
			gone := err != nil || w.Status == api.StatusCompleted
			st := stages.Stages[t.WorkID]
			if !gone && w.Status == api.StatusQueued {
				waiting := s.waitingOn(p, t.DependsOn)
				if len(waiting) == 0 {
					// Its wait is over before it starts, since starting takes a while.
					_ = s.Store.SetSubtaskNote(p.ID, t.Key, "")
					s.projectsChanged()
					if _, err := s.Start(t.WorkID); err != nil {
						_ = s.Store.SetSubtaskNote(p.ID, t.Key, "Couldn't start: "+err.Error())
						changed = true
					} else if s.Store.SetStage(t.WorkID, api.TaskPlanning, time.Now().Unix()) == nil {
						t := s.TaskStages()
						s.emit(api.Event{Type: "stages", Stages: &t})
					}
				} else if note := "Waits for " + strings.Join(waiting, ", "); note != t.Note {
					_ = s.Store.SetSubtaskNote(p.ID, t.Key, note)
					changed = true
				}
				continue
			}
			// A box serves building and the checks after it.
			building := !gone && (st.Stage == api.TaskBuilding || st.Stage == api.TaskVerified)
			switch {
			case t.BoxID != "" && !building && !gone && (st.Stage == api.TaskPlanning || st.Stage == api.TaskQueued):
				// Sent back before building: the box stays for when it does.
			case t.BoxID != "" && !building:
				s.dropSubtaskBox(p.ID, t)
				changed = true
			case t.BoxID == "" && building && t.Heavy:
				if _, busy := s.boxing.LoadOrStore(t.WorkID, true); !busy {
					go s.boxSubtask(p.ID, t)
				}
			}
		}
	}
	if changed {
		s.projectsChanged()
	}
}

// boxSpentToday is what the boxes made for subtasks cost today, at their
// price when made.
func (s *Server) boxSpentToday(now time.Time) float64 {
	y, m, d := now.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
	boxes, _ := s.Store.ProjectBoxes(start)
	total := 0.0
	for _, b := range boxes {
		from, to := max(b.Created, start), now.Unix()
		if b.Deleted != 0 {
			to = b.Deleted
		}
		if to > from {
			total += b.PerHour * float64(to-from) / 3600
		}
	}
	return total
}

// boxSubtask makes a heavy subtask's build box and has its task build on
// it, or says on the subtask why it builds on this Mac.
func (s *Server) boxSubtask(projectID string, t api.Subtask) {
	defer s.boxing.Delete(t.WorkID)
	note := func(msg string) {
		_ = s.Store.SetSubtaskBox(projectID, t.Key, "", msg)
		s.projectsChanged()
	}
	cfg, _ := setup.Load(s.StateDir)
	budget := cfg.Workshop.BoxBudget()
	if budget <= 0 {
		note("Builds on this Mac: boxes for subtasks are turned off")
		return
	}
	if spent := s.boxSpentToday(time.Now()); spent >= budget {
		note(fmt.Sprintf("Builds on this Mac: today's box budget ($%.0f) is spent", budget))
		return
	}
	provider := cfg.Workshop.BoxProvider
	if provider == "" {
		provider = "daytona"
	}
	if s.projectBox == nil && s.provider(provider) == nil {
		note("Builds on this Mac: add a " + provider + " key in Settings > Providers to give it a box")
		return
	}
	scan, err := s.Scan(t.Repos)
	if err != nil {
		note("Builds on this Mac: " + err.Error())
		return
	}
	req := api.NewMachine{Provider: provider, Name: "ws-" + t.WorkID, Repos: t.Repos, Needs: scan.Needs,
		VCPU: max(scan.VCPU, 2), MemoryGiB: max(scan.MemoryGiB, 4), AutoStopMinutes: 30}
	mk := s.projectBox
	if mk == nil {
		mk = s.NewMachine
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	box, err := mk(ctx, req)
	cancel()
	if err != nil {
		note("Builds on this Mac: the box couldn't be made (" + err.Error() + ")")
		return
	}
	_ = s.Store.AddProjectBox(store.ProjectBox{BoxID: box.ID, Provider: provider, WorkID: t.WorkID,
		PerHour: box.PricePerHour, Created: time.Now().Unix()})
	if _, err := s.setBuildBox(t.WorkID, &api.BuildBox{Provider: provider, ID: box.ID, Name: req.Name,
		Fallback: api.FallbackLocal, Docker: api.WantsDocker(scan.Needs)}); err != nil {
		s.deleteSubtaskBox(provider, box.ID)
		note("Builds on this Mac: " + err.Error())
		return
	}
	_ = s.Store.SetSubtaskBox(projectID, t.Key, box.ID, "Builds on box "+req.Name)
	s.projectsChanged()
}

// dropSubtaskBox takes a subtask's box away once it's past building.
func (s *Server) dropSubtaskBox(projectID string, t api.Subtask) {
	if w, err := s.Store.Get(t.WorkID); err == nil && w.BuildBox != nil && w.BuildBox.ID == t.BoxID {
		_, _ = s.setBuildBox(t.WorkID, nil)
	}
	provider := "daytona"
	if boxes, err := s.Store.ProjectBoxes(0); err == nil {
		for _, b := range boxes {
			if b.BoxID == t.BoxID {
				provider = b.Provider
			}
		}
	}
	s.deleteSubtaskBox(provider, t.BoxID)
	_ = s.Store.SetSubtaskBox(projectID, t.Key, "", "")
}

func (s *Server) deleteSubtaskBox(provider, id string) {
	_ = s.Store.EndProjectBox(id, time.Now().Unix())
	if s.projectBox != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = s.cloudAction(ctx, provider, id, "delete")
}

// FindTasks is the tasks here that may already cover part of a project:
// any with one of the tickets, or whose summary has every word of query.
func (s *Server) FindTasks(tickets []string, query string) ([]api.FoundTask, error) {
	works, err := s.Store.List()
	if err != nil {
		return nil, err
	}
	stages := s.TaskStages()
	words := strings.Fields(strings.ToLower(query))
	out := []api.FoundTask{}
	for _, w := range works {
		var keys []string
		hit := false
		for _, t := range w.Tickets {
			keys = append(keys, t.Key)
			if slices.ContainsFunc(tickets, func(k string) bool { return strings.EqualFold(k, t.Key) }) {
				hit = true
			}
		}
		if !hit && len(words) > 0 {
			sum := strings.ToLower(w.Summary)
			hit = !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(sum, word) })
		}
		if !hit {
			continue
		}
		f := api.FoundTask{ID: w.ID, Summary: w.Summary, Status: w.Status, Tickets: keys, Stage: stages.Stages[w.ID].Stage}
		for _, r := range w.Repos {
			f.Repos = append(f.Repos, r.Name)
			if r.Branch != "" {
				f.Branches = append(f.Branches, r.Name+":"+r.Branch)
			}
			for _, pr := range r.PRs {
				f.PRs = append(f.PRs, pr.URL+" ("+strings.ToLower(pr.State)+")")
			}
		}
		for _, pr := range w.LinkedPRs {
			f.PRs = append(f.PRs, pr.URL+" ("+strings.ToLower(pr.State)+")")
		}
		out = append(out, f)
	}
	return out, nil
}

func (s *Server) projectRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /projects", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Projects())
	}))
	mux.HandleFunc("PUT /works/{id}/plan", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetPlan
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetProjectPlan(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/subtasks", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.AddSubtask
		if !decode(w, r, &req) {
			return
		}
		p, err := s.AddSubtask(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("GET /tasks/find", guard(func(w http.ResponseWriter, r *http.Request) {
		var tickets []string
		for _, t := range strings.Split(r.URL.Query().Get("tickets"), ",") {
			if t = strings.TrimSpace(t); t != "" {
				tickets = append(tickets, t)
			}
		}
		out, err := s.FindTasks(tickets, r.URL.Query().Get("q"))
		reply(w, http.StatusOK, out, err)
	}))
}
