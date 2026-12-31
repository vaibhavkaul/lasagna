package daemon

import (
	"context"
	"encoding/json"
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
	s.nameAgents("", "")
	p := s.Projects()
	s.phasesSent.Store(phasesNow(p))
	s.emit(api.Event{Type: "projects", Projects: &p})
	return p
}

// phasesNow is where every project's phases are, to tell when one moved.
func phasesNow(p api.Projects) string {
	at := map[string]map[string]string{}
	for id, pr := range p.Projects {
		at[id] = pr.PhaseStates
	}
	b, _ := json.Marshal(at)
	return string(b)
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
	names, _ := s.Store.AgentNames()
	for id, pr := range p.Projects {
		pr.Team = teamOf(pr, names[id])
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
		for i, t := range pr.Subtasks {
			pr.Subtasks[i].Finished = s.subtaskFinished(t, stages)
			pr.Subtasks[i].HeldBy = s.heldBy(pr, t, stages)
		}
		pr.PhaseStates = s.phaseStates(pr, stages)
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
			have[t.PR] = pr
			if t.PRNow == nil || !reflect.DeepEqual(*t.PRNow, pr) {
				s.planPRs.Store(t.PR, pr)
				changed = true
			}
		}
	}
	changed = s.findCommits(have) || changed
	// A task's own PR moves its phase too: merged or pushed to, here or on
	// a joined machine.
	if changed || s.phasesSent.Load() != any(phasesNow(s.Projects())) {
		s.projectsChanged()
		// A merged one may have been the last of its phase.
		go s.advanceProjects()
	}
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
	if s.verifies(id) != id {
		return w, badRequest("you verify this project, you don't plan it: tell its lead developer with subtask_message, key lead")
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
	if err := s.Store.SetProjectSummary(id, unwrapped(req.Summary), unwrapped(req.OutOfScope)); err != nil {
		return api.Project{}, err
	}
	return s.projectsChanged().Projects[id], nil
}

// AddSubtask adds a subtask to a project: linked to work already under
// way, or a new workshop task that starts now, or once what it depends on
// is ready. Before the user has approved the plan it is only proposed.
func (s *Server) AddSubtask(projectID string, req api.AddSubtask) (api.Project, error) {
	parent, err := s.workshopProject(projectID)
	if err != nil {
		return api.Project{}, err
	}
	project := s.Projects().Projects[projectID]
	project.ID = projectID
	was := project
	t, err := s.newSubtask(req)
	if err != nil {
		return api.Project{}, err
	}
	t.Proposed = project.Approved == 0
	project.Subtasks = append(slices.Clone(project.Subtasks), t)
	if err := checkPlan(project, []string{t.Key}); err != nil {
		return api.Project{}, err
	}
	// Recorded first, so a subtask whose task fails to start isn't lost
	// and its key can't be added twice.
	if err := s.Store.AddSubtask(projectID, t); err != nil {
		return api.Project{}, subtaskErr(err)
	}
	if err := s.planChanged(was, api.PlanChange{What: "Added " + t.Key + ": " + t.Title, Why: t.Why}); err != nil {
		return api.Project{}, err
	}
	if t.Linked || t.Proposed {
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
	t := api.Subtask{Key: strings.TrimSpace(req.Key), Title: strings.TrimSpace(req.Title), Short: unwrapped(req.Short), DependsOn: req.DependsOn,
		Heavy: req.Heavy, Repos: req.Repos, PR: strings.TrimSpace(req.PR), Why: strings.TrimSpace(req.Why), Brief: strings.TrimSpace(req.Brief), Created: time.Now().Unix(),
		Phase: strings.TrimSpace(req.Phase), What: strings.TrimSpace(req.What), Check: strings.TrimSpace(req.Check), Risk: strings.TrimSpace(req.Risk)}
	if t.Key == "" || t.Title == "" {
		return t, badRequest("a subtask needs a key and a title")
	}
	if err := checkShort(t); err != nil {
		return t, err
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
	named := s.newMember(parent.ID, t.Key)
	project.Team = named.Team
	child, err := s.CreateWork(api.CreateWork{Summary: t.Title, ParentID: parent.ID,
		Handoff: s.subtaskHandoff(parent, project, t, brief), Workshop: true, Queue: len(waiting) > 0 || project.Machine != "",
		Team: teamNote(named, t.Key)})
	if err != nil {
		_ = s.Store.SetSubtaskNote(parent.ID, t.Key, "Couldn't start: "+err.Error())
		s.projectsChanged()
		return err
	}
	_ = s.Store.SetSubtaskWork(parent.ID, t.Key, child.ID)
	s.toldTeam(named, t.Key)
	s.writeTeam(parent.ID)
	s.republish(child.ID)
	s.placeLike(child.ID, parent.ID)
	if (len(waiting) > 0 || project.Machine != "") && s.Store.SetStage(child.ID, api.TaskQueued, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	return nil
}

// ProposePRs records the steps a project's plan proposes, in place of the
// ones it proposed before, and its phases. None starts until the user
// approves the plan. A step without a repo is one with no PR, such as a
// rollout.
func (s *Server) ProposePRs(projectID string, req api.ProposePRs) (api.Project, error) {
	if len(req.PRs) == 0 {
		return api.Project{}, badRequest("propose at least one PR")
	}
	if _, err := s.workshopProject(projectID); err != nil {
		return api.Project{}, err
	}
	plan := s.Projects().Projects[projectID]
	plan.ID = projectID
	if err := setPriority(&plan, req.Priority); err != nil {
		return api.Project{}, err
	}
	if len(req.Phases) > 0 {
		plan.Phases = cleanPhases(req.Phases, plan.Phases)
	}
	known := map[string]bool{}
	plan.Subtasks = slices.DeleteFunc(slices.Clone(plan.Subtasks), func(t api.Subtask) bool { return t.Proposed })
	for _, t := range plan.Subtasks {
		known[t.Key] = true
	}
	var out []api.Subtask
	var keys []string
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
		known[t.Key] = true
		t.Proposed = true
		out, keys = append(out, t), append(keys, t.Key)
	}
	plan.Subtasks = append(plan.Subtasks, out...)
	if err := checkPlan(plan, keys); err != nil {
		return api.Project{}, err
	}
	if err := s.Store.ProposeSubtasks(projectID, out); err != nil {
		return api.Project{}, subtaskErr(err)
	}
	if err := s.Store.SetPhases(projectID, plan.Phases, plan.Priority); err != nil {
		return api.Project{}, err
	}
	if err := s.Store.SetProjectSummary(projectID, unwrapped(req.Summary), unwrapped(req.OutOfScope)); err != nil {
		return api.Project{}, err
	}
	// What is proposed shows as such, so it isn't in the list of changes.
	if err := s.planChanged(plan, api.PlanChange{}); err != nil {
		return api.Project{}, err
	}
	return s.projectsChanged().Projects[projectID], nil
}

// MessageSubtask tells a subtask's agent something from its project's
// agent. One that hasn't started reads it with its brief.
func (s *Server) MessageSubtask(projectID string, req api.MessageSubtask) (api.Project, error) {
	p := s.Projects().Projects[s.verifies(projectID)]
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return p, badRequest("the message is empty")
	}
	key, err := findMember(p, req.Key)
	if err != nil {
		return p, err
	}
	i := slices.IndexFunc(p.Subtasks, func(t api.Subtask) bool { return t.Key == key })
	switch {
	case p.Verifier == projectID && p.Verifier != "":
		if key != api.MemberLead {
			return p, badRequestf("%s passes things on to the steps: send it to them, with key lead", leadName(p))
		}
		return p, s.tellTask(p.ID, fromVerifier(p)+text, api.DeliveryProject)
	case key == api.MemberVerifier:
		return s.noteVerifier(p.ID, text)
	case key == api.MemberLead:
		return p, badRequest("that's you")
	case i < 0:
		return p, badRequestf("%s was taken off the plan", stepName(p, key))
	case p.Subtasks[i].Linked:
		return p, badRequestf("%s is the user's own task: tell them instead", key)
	case p.Subtasks[i].WorkID == "":
		return p, badRequestf("%s is only proposed: change it with plan_change", key)
	}
	w, err := s.task(p.Subtasks[i].WorkID)
	if err != nil {
		return p, err
	}
	if w.Status == api.StatusQueued && !isRemote(w.ID) {
		head, now, found := strings.Cut(w.Handoff, buildsOnHeading)
		head += "\n\n" + fromLead(p) + text
		if found {
			head += buildsOnHeading + now
		}
		return p, s.Store.SetWorkHandoff(w.ID, head)
	}
	if err := s.tellTask(w.ID, fromLead(p)+text, api.DeliveryProject); err != nil {
		return p, err
	}
	s.passedOn(p.ID, key)
	return p, nil
}

// StartProposed is the user agreeing to proposed PRs: the ones named, or
// all. Each becomes a task that starts now or waits for the ones it
// depends on, and the project's agent is told.
func (s *Server) StartProposed(projectID string, req api.StartProposed, note string) (api.Project, error) {
	parent, err := s.workshopProject(projectID)
	if err != nil {
		return api.Project{}, err
	}
	plan := s.Projects().Projects[projectID]
	if req.Rev != 0 && req.Rev != plan.Rev {
		return plan, badRequest("the plan changed while you were looking at it. Look at it again, then approve it")
	}
	if !slices.ContainsFunc(plan.Subtasks, func(t api.Subtask) bool { return t.Proposed }) {
		return api.Project{}, badRequest("there's nothing proposed to start")
	}
	if err := s.Store.ApprovePlan(projectID, time.Now().Unix()); err != nil {
		return api.Project{}, err
	}
	var agreed, left []string
	for _, t := range plan.Subtasks {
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
		agreed = append(agreed, stepName(s.Projects().Projects[projectID], t.Key))
	}
	if s.Store.SetStage(projectID, api.TaskBuilding, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
	msg := "I approved your plan: " + strings.Join(agreed, ", ") +
		". Lasagna has made their tasks already and starts each when its turn comes, so don't add them again. Follow them with subtasks_list, and change what turns out wrong with plan_change."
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
	return api.BoxBudget{PerDay: cfg.Workshop.BoxBudget(), Spent: s.boxSpentToday(time.Now()), EveryTask: s.ownBoxes(cfg)}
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
	go s.retryHeld()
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
	if held := s.heldBy(p, t, stages); held != "" {
		out = append(out, held)
	}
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
			b.WriteString("- " + s.describeSubtask(p, on))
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
	lead := "Its lead"
	if n := memberOf(p, api.MemberLead).Name; n != "" {
		lead += ", " + n + ","
	}
	fmt.Fprintf(&b, "You are %s on one subtask (%s) of the workshop project %q (task %s). %s planned it and wrote this brief; build only this subtask, on a branch of your own, and open its own PR. If you find the plan is wrong for your part, say so in your hand-off rather than changing other subtasks' scope.\n\n", titled(p, t.Key, "a fresh agent"), t.Key, parent.Summary, parent.ID, lead)
	if memberOf(p, t.Key).Name != "" {
		b.WriteString(namesInside + "\n\n")
	}
	b.WriteString("## Brief\n\n" + strings.TrimSpace(brief) + "\n")
	if len(t.Repos) > 0 {
		b.WriteString("\nRepos: " + strings.Join(t.Repos, ", ") + "\n")
	}
	if len(t.DependsOn) > 0 {
		b.WriteString("\n## Builds on\n\nThese subtasks come first. Build on their branches or PRs (not main) when you need their changes:\n")
		for _, d := range t.DependsOn {
			for _, on := range p.Subtasks {
				if on.Key == d {
					b.WriteString("- " + s.describeSubtask(p, on) + "\n")
				}
			}
		}
	}
	return b.String()
}

// describeSubtask is one line about a subtask: its title, task, branches
// and PRs.
func (s *Server) describeSubtask(p api.Project, t api.Subtask) string {
	parts := []string{t.Key + ": " + t.Title}
	if n := memberOf(p, t.Key).Name; n != "" {
		parts = append(parts, "built by "+n)
	}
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
	projects := s.Projects().Projects
	s.watchRests(projects, stages)
	stages = s.TaskStages()
	for _, p := range projects {
		s.advanceVerify(p, stages)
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
			case t.BoxID == "" && building && t.Heavy && !isRemote(t.WorkID) && w.BuildBox == nil && !w.BuildsHere:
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

// boxSpentToday is what the boxes made for tasks cost today, at their price
// when made, for the time they ran: one that stopped itself costs next to
// nothing.
func (s *Server) boxSpentToday(now time.Time) float64 {
	boxes, _ := s.Store.ProjectBoxes(dayStart(now))
	total := 0.0
	for _, b := range boxes {
		total += b.PerHour * s.ranToday(b, now) / 3600
	}
	return total
}

func dayStart(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

// ranToday is how many seconds a box ran today: by its meter, or if it has
// none (yet, or it's deleted), all the time it existed.
func (s *Server) ranToday(b store.ProjectBox, now time.Time) float64 {
	from, to := max(b.Created, dayStart(now)), now.Unix()
	if b.Deleted != 0 {
		to = b.Deleted
	}
	existed := float64(max(to-from, 0))
	if m := s.boxMeter(b.BoxID); b.Deleted == 0 && m.Day == now.Format(time.DateOnly) {
		return min(existed, max(m.ran()-m.DayBase, 0))
	}
	return existed
}

// endProjectBox marks a box deleted, keeping what it ran today: its meter
// goes with it.
func (s *Server) endProjectBox(id string, now time.Time) {
	boxes, _ := s.Store.ProjectBoxes(now.Unix() + 1)
	for _, b := range boxes {
		if b.BoxID == id && b.Deleted == 0 {
			b.Created, b.Deleted = now.Unix()-int64(s.ranToday(b, now)), now.Unix()
			_ = s.Store.AddProjectBox(b)
		}
	}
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
	box, name, err := s.makeBox(t.WorkID, t.Repos)
	if err != nil {
		if s.ownBoxes(cfg) {
			note("Waits for a box: " + err.Error())
			s.holdForBox(t.WorkID, err.Error())
		} else {
			note("Builds on this Mac: " + err.Error())
		}
		return
	}
	_ = s.Store.SetSubtaskBox(projectID, t.Key, box, "Builds on box "+name)
	s.projectsChanged()
	if s.ownBoxes(cfg) {
		// Its agent's heavy commands wait for the box's tools.
		if err := s.waitBox(box); err != nil {
			if !errors.Is(err, errBoxDropped) {
				s.holdForBox(t.WorkID, err.Error())
			}
			return
		}
		s.boxReady(t.WorkID, "This task's build box is ready. Heavy commands go there by themselves.")
	}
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
	s.endProjectBox(id, time.Now())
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
	mux.HandleFunc("GET /works/{id}/project", guard(s.onMain("project", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.projectFor(r.PathValue("id")))
	})))
	mux.HandleFunc("PUT /works/{id}/plan", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetPlan
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetProjectPlan(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("PATCH /works/{id}/plan", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.ChangePlan
		if !decode(w, r, &req) {
			return
		}
		p, err := s.ChangePlan(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("PUT /works/{id}/trial", guard(s.onMain("trial", func(w http.ResponseWriter, r *http.Request) {
		var req api.SetTrial
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetTrial(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	})))
	mux.HandleFunc("PUT /works/{id}/trial/checks", guard(s.onMain("checks", func(w http.ResponseWriter, r *http.Request) {
		var req api.SetPhaseChecks
		if !decode(w, r, &req) {
			return
		}
		p, err := s.SetPhaseChecks(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	})))
	mux.HandleFunc("PUT /works/{id}/trial/tested", guard(s.onMain("tested", func(w http.ResponseWriter, r *http.Request) {
		var req api.PhaseTested
		if !decode(w, r, &req) {
			return
		}
		p, err := s.PhaseTested(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	})))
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
	mux.HandleFunc("POST /works/{id}/subtasks/message", guard(s.onMain("message", func(w http.ResponseWriter, r *http.Request) {
		var req api.MessageSubtask
		if !decode(w, r, &req) {
			return
		}
		p, err := s.MessageSubtask(r.PathValue("id"), req)
		reply(w, http.StatusOK, p, err)
	})))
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
