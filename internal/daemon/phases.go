package daemon

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A project's plan is steps in phases. Nothing in it starts until the user
// approves the whole plan. A phase is what goes live together: when the
// project puts safety first, a phase's steps start only once every step of
// the phases before it is merged or done; otherwise they are built ahead.
// Its agent can change any of it later.

// maxPlanChanges is how many changes to an approved plan are kept to show.
const maxPlanChanges = 30

// subtaskFinished says whether nothing is left to do for a subtask: it's
// merged, or done without a PR of its own still open.
func (s *Server) subtaskFinished(t api.Subtask, stages api.TaskStages) bool {
	if t.Proposed && !t.Linked {
		return false
	}
	if t.PR != "" {
		return t.PRNow != nil && t.PRNow.State == "MERGED" || s.prMerged(t)
	}
	if t.WorkID == "" {
		return t.Linked
	}
	w, err := s.task(t.WorkID)
	if err != nil {
		return stages.Stages[t.WorkID].Stage == api.TaskDone
	}
	if allMerged(w) {
		return true
	}
	for _, r := range w.Repos {
		if slices.ContainsFunc(r.PRs, func(pr api.PR) bool { return pr.State == "OPEN" }) {
			return false
		}
	}
	return stages.Stages[t.WorkID].Stage == api.TaskDone || w.Status == api.StatusCompleted
}

// prMerged says whether the PR a subtask links to is merged, as its task
// has it.
func (s *Server) prMerged(t api.Subtask) bool {
	if t.WorkID == "" {
		return false
	}
	w, err := s.task(t.WorkID)
	if err != nil {
		return false
	}
	merged := func(pr api.PR) bool { return pr.URL == t.PR && pr.State == "MERGED" }
	return slices.ContainsFunc(w.LinkedPRs, merged) ||
		slices.ContainsFunc(w.Repos, func(r api.WorkRepo) bool { return slices.ContainsFunc(r.PRs, merged) })
}

func phaseAt(p api.Project, key string) int {
	return slices.IndexFunc(p.Phases, func(ph api.Phase) bool { return ph.Key == key })
}

// heldBy is the last phase that has to finish before t may start ("phase
// 1"), when the project puts safety first.
func (s *Server) heldBy(p api.Project, t api.Subtask, stages api.TaskStages) string {
	mine := phaseAt(p, t.Phase)
	if p.Priority != api.PrioritySafety || mine <= 0 || t.Linked {
		return ""
	}
	last := -1
	for _, o := range p.Subtasks {
		if at := phaseAt(p, o.Phase); at > last && at < mine && !s.subtaskFinished(o, stages) {
			last = at
		}
	}
	if last < 0 {
		return ""
	}
	return fmt.Sprintf("phase %d", last+1)
}

// checkPlan says what's wrong with a plan's phases and what its steps
// depend on. Steps named in placed need a phase when there are any.
func checkPlan(p api.Project, placed []string) error {
	seen := map[string]bool{}
	for _, ph := range p.Phases {
		if ph.Key == "" || ph.Title == "" {
			return badRequest("each phase needs a key and a title")
		}
		if seen[ph.Key] {
			return badRequestf("phase %s is listed twice", ph.Key)
		}
		seen[ph.Key] = true
	}
	byKey := map[string]api.Subtask{}
	for _, t := range p.Subtasks {
		byKey[t.Key] = t
	}
	for _, t := range p.Subtasks {
		if t.Phase != "" && !seen[t.Phase] {
			return badRequestf("%s is in phase %s, which isn't one of the plan's phases", t.Key, t.Phase)
		}
		if t.Phase == "" && len(p.Phases) > 0 && slices.Contains(placed, t.Key) {
			return badRequestf("say which phase %s is in", t.Key)
		}
		for _, d := range t.DependsOn {
			on, ok := byKey[d]
			if !ok {
				return badRequestf("%s depends on %s, which isn't in the plan", t.Key, d)
			}
			if t.Phase != "" && phaseAt(p, on.Phase) > phaseAt(p, t.Phase) {
				return badRequestf("%s depends on %s, which is in a later phase", t.Key, d)
			}
		}
	}
	// Whatever is left when nothing more can be taken off waits on itself.
	left := p.Subtasks
	for {
		next := slices.DeleteFunc(slices.Clone(left), func(t api.Subtask) bool {
			return !slices.ContainsFunc(t.DependsOn, func(d string) bool { return hasSubtask(left, d) })
		})
		if len(next) == 0 {
			return nil
		}
		if len(next) == len(left) {
			return badRequestf("%s waits on itself through what it depends on", next[0].Key)
		}
		left = next
	}
}

// cleanPhases is a new list of phases, taking the place of was. The short
// lines of one whose done_when stays as it was stay too.
func cleanPhases(phases, was []api.Phase) []api.Phase {
	out := make([]api.Phase, 0, len(phases))
	for _, ph := range phases {
		n := api.Phase{Key: strings.TrimSpace(ph.Key), Title: strings.TrimSpace(ph.Title),
			Goal: strings.TrimSpace(ph.Goal), DoneWhen: strings.TrimSpace(ph.DoneWhen)}
		for _, d := range ph.Done {
			if d = unwrapped(d); d != "" {
				n.Done = append(n.Done, d)
			}
		}
		var old api.Phase
		if i := slices.IndexFunc(was, func(o api.Phase) bool { return o.Key == n.Key }); i >= 0 {
			old = was[i]
		}
		switch {
		case len(n.Done) == 0 && n.DoneWhen != "" && n.DoneWhen == old.DoneWhen:
			n.Done = old.Done
		case len(n.Done) > 0 && (n.DoneWhen == "" || len(old.Done) > 0 && n.DoneWhen == joinDone(old.Done)):
			// Sent back along with new lines, the old lines joined are stale.
			n.DoneWhen = joinDone(n.Done)
		}
		out = append(out, n)
	}
	return out
}

func joinDone(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(l, ".;")
	}
	return strings.Join(out, "; ")
}

func unwrapped(s string) string { return strings.Join(strings.Fields(s), " ") }

func checkShort(t api.Subtask) error {
	if n := utf8.RuneCountInString(t.Short); n > api.MaxShort {
		return badRequestf("the short name of %s has %d characters, and at most %d fit on the drawing: %q", t.Key, n, api.MaxShort, t.Short)
	}
	return nil
}

// phasesChanged is the phases that differ between two states of a plan, or
// have a step that does, in the plan's order. One that moved is changed too.
func phasesChanged(was, now api.Project) []string {
	hit := map[string]bool{}
	for i, ph := range now.Phases {
		if at := phaseAt(was, ph.Key); at != i || !reflect.DeepEqual(was.Phases[at], ph) {
			hit[ph.Key] = true
		}
	}
	// What the plan says of a step, not how far it is.
	said := func(p api.Project) map[string]string {
		out := map[string]string{}
		for _, t := range p.Subtasks {
			out[t.Key] = fmt.Sprintf("%q", []any{t.Title, t.Short, t.Phase, t.What, t.Check, t.Risk, t.Brief, t.Why, t.PR, t.DependsOn, t.Repos, fmt.Sprint(t.Heavy)})
		}
		return out
	}
	before, after := said(was), said(now)
	for _, t := range slices.Concat(was.Subtasks, now.Subtasks) {
		if before[t.Key] != after[t.Key] {
			hit[t.Phase] = true
		}
	}
	var out []string
	for _, ph := range now.Phases {
		if hit[ph.Key] {
			out = append(out, ph.Key)
		}
	}
	return out
}

// setPriority takes a priority, if one is given.
func setPriority(p *api.Project, priority string) error {
	switch priority = strings.ToLower(strings.TrimSpace(priority)); priority {
	case "":
	case api.PrioritySafety, api.PrioritySpeed:
		p.Priority = priority
	default:
		return badRequest("the priority is safety or speed")
	}
	return nil
}

// planChanged counts a change to the plan as it was, once it is stored, and
// when the plan is approved keeps it to show the user.
func (s *Server) planChanged(was api.Project, c api.PlanChange) error {
	changes := was.Changes
	if was.Approved != 0 && c.What != "" {
		now, err := s.Store.Projects()
		if err != nil {
			return err
		}
		c.At, c.Why, c.Title = time.Now().Unix(), strings.TrimSpace(c.Why), unwrapped(c.Title)
		c.Phases = phasesChanged(was, now.Projects[was.ID])
		changes = append(slices.Clone(changes), c)
		changes = changes[max(0, len(changes)-maxPlanChanges):]
	}
	return s.Store.PlanChanged(was.ID, changes)
}

// ChangePlan changes steps where they stand, the phases, or what the
// project puts first. A step whose agent has its brief is told the new one.
func (s *Server) ChangePlan(projectID string, req api.ChangePlan) (api.Project, error) {
	if len(req.Steps) == 0 && len(req.Phases) == 0 && strings.TrimSpace(req.Priority) == "" {
		return api.Project{}, badRequest("say what to change: steps, phases or the priority")
	}
	if _, err := s.workshopProject(projectID); err != nil {
		return api.Project{}, err
	}
	// Not while steps are being started from the plan as it was.
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	p, ok := s.Projects().Projects[projectID]
	if !ok {
		return p, badRequest("this project has no plan yet: propose one first")
	}
	was := p
	if err := setPriority(&p, req.Priority); err != nil {
		return p, err
	}
	var said, placed []string
	if p.Priority != was.Priority {
		said = append(said, "Puts "+p.Priority+" first")
	}
	if len(req.Phases) > 0 {
		p.Phases = cleanPhases(req.Phases, was.Phases)
		said = append(said, "Changed the phases")
	}
	p.Subtasks = slices.Clone(p.Subtasks)
	rebriefed := map[string]string{}
	var changed []api.Subtask
	for _, c := range req.Steps {
		key, err := findStep(p, c.Key)
		if err != nil {
			return p, err
		}
		i := slices.IndexFunc(p.Subtasks, func(t api.Subtask) bool { return t.Key == key })
		if i < 0 {
			return p, badRequestf("the plan has no step %s", c.Key)
		}
		t := &p.Subtasks[i]
		brief := t.Brief
		for _, f := range []struct {
			to   *string
			from *string
		}{{&t.Title, c.Title}, {&t.Short, c.Short}, {&t.Phase, c.Phase}, {&t.What, c.What}, {&t.Check, c.Check}, {&t.Risk, c.Risk}, {&t.Brief, c.Brief}, {&t.Why, c.Why}} {
			if f.from != nil {
				*f.to = strings.TrimSpace(*f.from)
			}
		}
		if c.DependsOn != nil {
			t.DependsOn = *c.DependsOn
		}
		if c.Repos != nil {
			t.Repos = *c.Repos
		}
		if c.Heavy != nil {
			t.Heavy = *c.Heavy && !t.Linked
		}
		if t.Title == "" || t.Brief == "" && brief != "" {
			return p, badRequestf("%s needs a title and a brief", t.Key)
		}
		if c.Short != nil {
			t.Short = unwrapped(t.Short)
			if err := checkShort(*t); err != nil {
				return p, err
			}
		}
		if t.Brief != brief && !t.Linked && t.WorkID != "" {
			rebriefed[t.Key] = t.Brief
		}
		if c.Phase != nil {
			placed = append(placed, t.Key)
		}
		changed = append(changed, *t)
		said = append(said, "Changed "+t.Key+": "+t.Title)
	}
	if err := checkPlan(p, placed); err != nil {
		return p, err
	}
	if err := s.Store.SetPhases(projectID, p.Phases, p.Priority); err != nil {
		return p, err
	}
	for _, t := range changed {
		if err := s.Store.UpdateSubtask(projectID, t); err != nil {
			return p, err
		}
	}
	if err := s.planChanged(was, api.PlanChange{What: strings.Join(said, ". "), Why: req.Reason, Title: req.Title}); err != nil {
		return p, err
	}
	for key, brief := range rebriefed {
		if _, err := s.MessageSubtask(projectID, api.MessageSubtask{Key: key, Text: "The plan for your step changed. Your brief is now:\n\n" + brief}); err != nil {
			return p, fmt.Errorf("the plan has changed, but %s's agent couldn't be told: %w", key, err)
		}
	}
	if req.ByUser && p.Priority != was.Priority {
		s.tell(projectID, priorityMessage(p), api.DeliveryUnblocked)
	}
	out := s.projectsChanged().Projects[projectID]
	// A step may be free to start now.
	go s.advanceProjects()
	return out, nil
}

func priorityMessage(p api.Project) string {
	msg := "I've put speed first for this project: phases are built ahead, and only decide what goes live when."
	if p.Priority == api.PrioritySafety {
		msg = "I've put safety first for this project: a phase starts only once every step of the one before it is merged or done."
	}
	return msg + " Look at the plan again with subtasks_list. If the phases or steps should be different for that, change them with plan_change, or propose the plan again if I haven't approved it, and tell me in a sentence what you changed."
}
