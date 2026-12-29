package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// A workshop task can be a project: its agent writes a plan, links work
// already under way to the subtasks it covers, and adds the rest as
// subtasks, each a workshop task of its own with a fresh agent. Subtasks
// start at once unless they wait on another. They start when that one is
// ready for testing (a linked one counts as ready), or already has an open
// PR in a repo they share, which they stack on. A heavy subtask gets a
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
			pr.Subtasks[i].Ready = !t.Proposed && s.subtaskReady(t, stages)
			if v, ok := s.planPRs.Load(t.PR); ok {
				now := v.(api.PR)
				pr.Subtasks[i].PRNow = &now
			}
			if t.WorkID == "" {
				continue
			}
			pr.Subtasks[i].Stage = stages.Stages[t.WorkID].Stage
			if w, err := s.task(t.WorkID); err == nil {
				pr.Subtasks[i].Status = w.Status
			}
		}
		p.Projects[id] = pr
	}
	return p
}

// refreshPlanPRs keeps the PRs that projects link to as works has them, and
// looks up the ones none has, so their place in the plan shows where they
// really stand.
func (s *Server) refreshPlanPRs(works []api.Work) {
	have := map[string]api.PR{}
	for _, w := range works {
		for _, r := range w.Repos {
			for _, pr := range r.PRs {
				have[pr.URL] = pr
			}
		}
		for _, pr := range w.LinkedPRs {
			have[pr.URL] = pr
		}
	}
	changed := false
	for _, p := range s.Projects().Projects {
		for _, t := range p.Subtasks {
			if !t.Linked || t.PR == "" || t.PRNow != nil && t.PRNow.State == "MERGED" {
				continue
			}
			pr, ok := have[t.PR]
			if !ok {
				var err error
				if pr, err = links.PR(t.PR); err != nil {
					continue
				}
				have[t.PR] = pr
			}
			pr.URL = t.PR
			if t.PRNow == nil || !reflect.DeepEqual(*t.PRNow, pr) {
				s.planPRs.Store(t.PR, pr)
				changed = true
			}
		}
	}
	if changed {
		s.projectsChanged()
	}
}

// fromProject starts a project agent's message to a subtask.
const fromProject = "From the project's agent: "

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
	t, err := s.newSubtask(req)
	if err != nil {
		return api.Project{}, err
	}
	// Recorded first, so a subtask whose task fails to start isn't lost
	// and its key can't be added twice.
	if err := s.Store.AddSubtask(projectID, t); err != nil {
		return api.Project{}, subtaskErr(err)
	}
	if t.Linked {
		p := s.projectsChanged().Projects[projectID]
		go s.advanceProjects()
		return p, nil
	}
	if err := s.startSubtask(parent, project, t, req.Brief); err != nil {
		return api.Project{}, err
	}
	return s.projectsChanged().Projects[projectID], nil
}

// newSubtask is the subtask a request asks for, checked but not recorded.
func (s *Server) newSubtask(req api.AddSubtask) (api.Subtask, error) {
	t := api.Subtask{Key: strings.TrimSpace(req.Key), Title: strings.TrimSpace(req.Title), DependsOn: req.DependsOn,
		Heavy: req.Heavy, Repos: req.Repos, PR: strings.TrimSpace(req.PR), Why: strings.TrimSpace(req.Why), Created: time.Now().Unix()}
	if t.Key == "" || t.Title == "" {
		return t, badRequest("a subtask needs a key and a title")
	}
	if !req.Link {
		if strings.TrimSpace(req.Brief) == "" {
			return t, badRequestf("%s needs a brief: its agent starts from it alone", t.Key)
		}
		return t, nil
	}
	if req.WorkID == "" && t.PR == "" {
		return t, badRequest("a linked subtask needs the task id or PR of the work already under way")
	}
	if req.WorkID != "" {
		if _, err := s.Store.Get(req.WorkID); err != nil {
			return t, fmt.Errorf("task %s: %w", req.WorkID, err)
		}
	}
	t.Linked, t.WorkID, t.Heavy = true, req.WorkID, false
	return t, nil
}

// startSubtask makes the workshop task that builds a recorded subtask. It
// starts now, or is queued until what it depends on is ready.
func (s *Server) startSubtask(parent api.Work, project api.Project, t api.Subtask, brief string) error {
	waiting := s.waitingOn(project, t)
	note := ""
	if len(waiting) > 0 {
		note = "Waits for " + strings.Join(waiting, ", ")
	}
	_ = s.Store.SetSubtaskNote(parent.ID, t.Key, note)
	child, err := s.CreateWork(api.CreateWork{Summary: t.Title, ParentID: parent.ID,
		Handoff: s.subtaskHandoff(parent, project, t, brief), Workshop: true, Queue: len(waiting) > 0 || project.Machine != ""})
	if err != nil {
		_ = s.Store.SetSubtaskNote(parent.ID, t.Key, "Couldn't start: "+err.Error())
		s.projectsChanged()
		return err
	}
	_ = s.Store.SetSubtaskWork(parent.ID, t.Key, child.ID)
	s.placeLike(child.ID, parent.ID)
	if (len(waiting) > 0 || project.Machine != "") && s.Store.SetStage(child.ID, api.TaskQueued, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	return nil
}

// ProposePRs records the PRs a project's plan proposes, in place of the
// ones it proposed before. None starts until the user agrees.
func (s *Server) ProposePRs(projectID string, req api.ProposePRs) (api.Project, error) {
	if len(req.PRs) == 0 {
		return api.Project{}, badRequest("propose at least one PR")
	}
	if _, err := s.workshopProject(projectID); err != nil {
		return api.Project{}, err
	}
	known := map[string]bool{}
	for _, t := range s.Projects().Projects[projectID].Subtasks {
		if !t.Proposed {
			known[t.Key] = true
		}
	}
	var out []api.Subtask
	for _, r := range req.PRs {
		t, err := s.newSubtask(r)
		if err != nil {
			return api.Project{}, err
		}
		if known[t.Key] {
			return api.Project{}, badRequestf("%s is listed twice or already started: leave it out", t.Key)
		}
		for _, d := range t.DependsOn {
			if !known[d] {
				return api.Project{}, badRequestf("%s depends on %s, which comes later or isn't in the plan: list PRs in dependency order", t.Key, d)
			}
		}
		if !t.Linked && len(t.Repos) == 0 {
			return api.Project{}, badRequestf("say which repo %s opens its PR in", t.Key)
		}
		known[t.Key] = true
		t.Proposed, t.Brief = true, strings.TrimSpace(r.Brief)
		out = append(out, t)
	}
	if err := s.Store.ProposeSubtasks(projectID, out); err != nil {
		return api.Project{}, subtaskErr(err)
	}
	return s.projectsChanged().Projects[projectID], nil
}

// MessageSubtask tells a subtask's agent something from its project's
// agent. One that hasn't started reads it with its brief.
func (s *Server) MessageSubtask(projectID string, req api.MessageSubtask) (api.Project, error) {
	p := s.Projects().Projects[projectID]
	i := slices.IndexFunc(p.Subtasks, func(t api.Subtask) bool { return t.Key == req.Key })
	text := strings.TrimSpace(req.Text)
	switch {
	case i < 0:
		return p, badRequestf("this project has no subtask %s", req.Key)
	case text == "":
		return p, badRequest("the message is empty")
	case p.Subtasks[i].Linked:
		return p, badRequestf("%s is the user's own task: tell them instead", req.Key)
	case p.Subtasks[i].WorkID == "":
		return p, badRequestf("%s is only proposed: change it with prs_propose", req.Key)
	}
	w, err := s.task(p.Subtasks[i].WorkID)
	if err != nil {
		return p, err
	}
	if w.Status == api.StatusQueued && !isRemote(w.ID) {
		head, now, found := strings.Cut(w.Handoff, buildsOnHeading)
		head += "\n\nThe project's agent adds: " + text
		if found {
			head += buildsOnHeading + now
		}
		return p, s.Store.SetWorkHandoff(w.ID, head)
	}
	return p, s.tellTask(w.ID, fromProject+text, api.DeliveryProject)
}

// StartProposed is the user agreeing to proposed PRs: the ones named, or
// all. Each becomes a task that starts now or waits for the ones it
// depends on, and the project's agent is told.
func (s *Server) StartProposed(projectID string, req api.StartProposed, note string) (api.Project, error) {
	parent, err := s.workshopProject(projectID)
	if err != nil {
		return api.Project{}, err
	}
	var agreed, left []string
	for _, t := range s.Projects().Projects[projectID].Subtasks {
		if !t.Proposed {
			continue
		}
		if len(req.Keys) > 0 && !t.Linked && !slices.Contains(req.Keys, t.Key) {
			left = append(left, t.Key)
			continue
		}
		// Whoever changes it first starts it, so two clicks start one task.
		if ok, err := s.Store.SetProposed(projectID, t.Key, false); err != nil || !ok {
			continue
		}
		if t.Linked {
			continue
		}
		// Read again: the ones before it have tasks by now.
		if err := s.startSubtask(parent, s.Projects().Projects[projectID], t, t.Brief); err != nil {
			_, _ = s.Store.SetProposed(projectID, t.Key, true)
			s.projectsChanged()
			return api.Project{}, fmt.Errorf("starting %s: %w", t.Key, err)
		}
		agreed = append(agreed, t.Key)
	}
	if len(agreed) == 0 {
		return api.Project{}, badRequest("there's nothing proposed to start")
	}
	if s.Store.SetStage(projectID, api.TaskBuilding, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	msg := "I agreed to these PRs from your plan: " + strings.Join(agreed, ", ") +
		". Lasagna has made their tasks already and starts each when what it builds on is there, so don't add them again. Follow them with subtasks_list."
	if len(left) > 0 {
		msg += " I haven't agreed to " + strings.Join(left, ", ") + " yet: they stay proposed. Once the agreed ones are ready to try, show me what they made and stop with kind plan again."
	}
	if note != "" {
		msg += "\n\n" + note
	}
	s.tell(projectID, msg, api.DeliveryUnblocked)
	return s.projectsChanged().Projects[projectID], nil
}

// BoxBudget is what subtasks' build boxes may cost a day, and have today.
func (s *Server) BoxBudget() api.BoxBudget {
	cfg, _ := setup.Load(s.StateDir)
	return api.BoxBudget{PerDay: cfg.Workshop.BoxBudget(), Spent: s.boxSpentToday(time.Now())}
}

// SetBoxBudget changes it. Subtasks that build on this Mac because the
// budget was spent get another try at a box.
func (s *Server) SetBoxBudget(req api.BoxBudget) (api.BoxBudget, error) {
	if req.PerDay < 0 || req.PerDay > 1000 {
		return api.BoxBudget{}, badRequest("pick a daily budget from $0 to $1000")
	}
	if err := s.updateConfig(false, func(cfg *setup.Config) error {
		cfg.Workshop.BoxBudgetPerDay = req.PerDay
		if req.PerDay == 0 {
			cfg.Workshop.BoxBudgetPerDay = -1 // zero means unset there
		}
		return nil
	}); err != nil {
		return api.BoxBudget{}, err
	}
	go s.advanceProjects()
	return s.BoxBudget(), nil
}

func subtaskErr(err error) error {
	if errors.Is(err, store.ErrSubtaskExists) {
		return badRequest(err.Error())
	}
	return err
}

// subtaskReady says whether a subtask is far enough along for the ones
// that wait on it: linked (already under way), ready for testing, done,
// completed, or merged.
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
	w, err := s.task(t.WorkID)
	return err == nil && (w.Status == api.StatusCompleted || allMerged(w))
}

// allMerged says whether every repo a task works in has a merged PR and
// none still open. The task may not have moved its card yet.
func allMerged(w api.Work) bool {
	for _, r := range w.Repos {
		if !slices.ContainsFunc(r.PRs, func(pr api.PR) bool { return pr.State == "MERGED" }) ||
			slices.ContainsFunc(r.PRs, func(pr api.PR) bool { return pr.State == "OPEN" }) {
			return false
		}
	}
	return len(w.Repos) > 0
}

// waitingOn is the titles of the subtasks t still waits on: the ones that
// are neither ready nor have a PR t can stack on.
func (s *Server) waitingOn(p api.Project, t api.Subtask) []string {
	stages := s.TaskStages()
	var out []string
	for _, d := range t.DependsOn {
		for _, on := range p.Subtasks {
			if on.Key == d && !s.subtaskReady(on, stages) && !s.stackable(on, t.Repos) {
				out = append(out, on.Title)
			}
		}
	}
	return out
}

// stackable says whether a subtask working in repos can start on top of
// on before it's ready: on has an open PR in one of them, so there is a
// branch to build on.
func (s *Server) stackable(on api.Subtask, repos []string) bool {
	if on.WorkID == "" {
		return false
	}
	w, err := s.task(on.WorkID)
	if err != nil {
		return false
	}
	for _, r := range w.Repos {
		if slices.ContainsFunc(repos, func(name string) bool { return path.Base(name) == r.Name }) &&
			slices.ContainsFunc(r.PRs, func(pr api.PR) bool { return pr.State == "OPEN" }) {
			return true
		}
	}
	return false
}

// buildsOnNow tells a subtask about to start where the ones it builds on
// stand: its brief was written before they had branches.
func (s *Server) buildsOnNow(p api.Project, t api.Subtask) string {
	stages := s.TaskStages()
	var b strings.Builder
	for _, d := range t.DependsOn {
		for _, on := range p.Subtasks {
			if on.Key != d {
				continue
			}
			b.WriteString("- " + s.describeSubtask(on))
			if !s.subtaskReady(on, stages) {
				b.WriteString(" (still being built: branch from its PR's branch, open yours against that branch, and rebase on it before you hand off)")
			}
			b.WriteString("\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return buildsOnHeading + b.String()
}

const buildsOnHeading = "\n## Where those stand now\n\n"

// subtaskHandoff is what a subtask's agent starts from: the project, its
// own brief, and what the subtasks it builds on did.
func (s *Server) subtaskHandoff(parent api.Work, p api.Project, t api.Subtask, brief string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a fresh agent on one subtask (%s) of the workshop project %q (task %s). The project's agent planned it and wrote this brief; build only this subtask, on a branch of your own, and open its own PR. If you find the plan is wrong for your part, say so in your hand-off rather than changing other subtasks' scope.\n\n", t.Key, parent.Summary, parent.ID)
	b.WriteString("## Brief\n\n" + strings.TrimSpace(brief) + "\n")
	if len(t.Repos) > 0 {
		b.WriteString("\nRepos: " + strings.Join(t.Repos, ", ") + "\n")
	}
	if len(t.DependsOn) > 0 {
		b.WriteString("\n## Builds on\n\nThese subtasks come first. Build on their branches or PRs (not main) when you need their changes:\n")
		for _, d := range t.DependsOn {
			for _, on := range p.Subtasks {
				if on.Key == d {
					b.WriteString("- " + s.describeSubtask(on) + "\n")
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
		if w, err := s.task(t.WorkID); err == nil {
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
			w, err := s.task(t.WorkID)
			gone := err != nil || w.Status == api.StatusCompleted
			st := stages.Stages[t.WorkID]
			if !gone && t.MoveTo != "" {
				s.moveSubtask(p, t, w, st)
				continue
			}
			if !gone && w.Status == api.StatusQueued {
				if st.Stage == api.TaskBuilding || st.Stage == api.TaskVerified || st.Stage == api.TaskTesting || st.Stage == api.TaskDone {
					// Moved here by hand after it had started: the user starts it.
					continue
				}
				waiting := s.waitingOn(p, t)
				if len(waiting) == 0 && (p.Machine != "" || isRemote(t.WorkID)) {
					s.startThere(p, t)
				} else if len(waiting) == 0 {
					// Its wait is over before it starts, since starting takes a while.
					_ = s.Store.SetSubtaskNote(p.ID, t.Key, "")
					s.projectsChanged()
					if now := s.buildsOnNow(p, t); now != "" {
						head, _, _ := strings.Cut(w.Handoff, buildsOnHeading)
						_ = s.Store.SetWorkHandoff(t.WorkID, head+now)
					}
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
			case t.BoxID == "" && building && t.Heavy && !isRemote(t.WorkID):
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
	if w, err := s.task(t.WorkID); err == nil && w.BuildBox != nil && w.BuildBox.ID == t.BoxID {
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
	mux.HandleFunc("PUT /works/{id}/trial", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetTrial
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetTrial(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/trial/ask", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.AskTrial
		if !decode(w, r, &req) {
			return
		}
		p, err := s.AskTrial(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("PUT /works/{id}/trial/checks/{key}", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.CheckTrial
		if !decode(w, r, &req) {
			return
		}
		p, err := s.CheckTrial(r.PathValue("id"), r.PathValue("key"), req)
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
	mux.HandleFunc("POST /works/{id}/subtasks/message", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.MessageSubtask
		if !decode(w, r, &req) {
			return
		}
		p, err := s.MessageSubtask(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/subtasks/retire", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.RetireSubtasks
		if !decode(w, r, &req) {
			return
		}
		p, err := s.RetireSubtasks(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("PUT /works/{id}/machine", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetProjectMachine
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetProjectMachine(r.PathValue("id"), req.Machine)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("PUT /works/{id}/proposed", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.ProposePRs
		if !decode(w, r, &req) {
			return
		}
		p, err := s.ProposePRs(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/proposed/start", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.StartProposed
		if !decode(w, r, &req) {
			return
		}
		p, err := s.StartProposed(r.PathValue("id"), req, "")
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("GET /box-budget", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.BoxBudget())
	}))
	mux.HandleFunc("PUT /box-budget", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.BoxBudget
		if !decode(w, r, &req) {
			return
		}
		out, err := s.SetBoxBudget(req)
		reply(w, http.StatusOK, out, err)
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
