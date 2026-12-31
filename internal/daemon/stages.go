package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// TaskStages is every task's place on the workshop board. A read that
// fails serves an empty board rather than failing the snapshot.
func (s *Server) TaskStages() api.TaskStages {
	if s.Store == nil {
		return api.TaskStages{Stages: map[string]api.TaskStage{}}
	}
	t, err := s.Store.TaskStages()
	if err != nil {
		return api.TaskStages{Stages: map[string]api.TaskStage{}}
	}
	s.setRests(t)
	return t
}

func (s *Server) stagesChanged() api.TaskStages {
	t := s.TaskStages()
	s.emit(api.Event{Type: "stages", Stages: &t})
	// A subtask may now start, or gain or lose its build box.
	go s.advanceProjects()
	return t
}

// knownWork reports store.ErrNotFound unless id is a work here or on a
// joined machine.
func (s *Server) knownWork(id string) error {
	works, err := s.AllWorks()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(works, func(w api.Work) bool { return w.ID == id }) {
		return store.ErrNotFound
	}
	return nil
}

// StageTask moves a task to a stage, clearing any Needs you.
func (s *Server) StageTask(id, stage string) (api.TaskStages, error) {
	stage = strings.ToLower(strings.TrimSpace(stage))
	if !slices.Contains(api.TaskStageOrder, stage) {
		return api.TaskStages{}, badRequest("pick planning, queued, building, verified, testing or done")
	}
	if err := s.knownWork(id); err != nil {
		return api.TaskStages{}, err
	}
	if there, err := s.stageThere(id, "stage", api.SetStage{Stage: stage}); there {
		return s.TaskStages(), err
	}
	if err := s.Store.SetStage(id, stage, time.Now().Unix()); err != nil {
		return api.TaskStages{}, err
	}
	return s.stagesChanged(), nil
}

// NeedYou stops a task for you, keeping its stage, or unblocks it when
// kind is empty. A task needs a stage before it can stop.
func (s *Server) NeedYou(id string, req api.SetNeeds) (api.TaskStages, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	reason := strings.TrimSpace(req.Reason)
	if kind != "" {
		if !slices.Contains(api.NeedsKinds, kind) {
			return api.TaskStages{}, badRequest("pick setup, plan, blocked or live")
		}
		if reason == "" {
			return api.TaskStages{}, badRequest("say what the task needs")
		}
	}
	if err := s.knownWork(id); err != nil {
		return api.TaskStages{}, err
	}
	was := s.TaskStages().Stages[id]
	if kind == "" && req.ByUser && was.Needs == api.NeedsPlan &&
		slices.ContainsFunc(s.Projects().Projects[id].Subtasks, func(t api.Subtask) bool { return t.Proposed }) {
		// Approving a plan of proposed PRs starts them.
		if _, err := s.StartProposed(id, api.StartProposed{}, strings.TrimSpace(req.Note)); err != nil {
			return api.TaskStages{}, err
		}
		return s.TaskStages(), nil
	}
	req.Kind, req.Reason, req.Then = kind, reason, strings.TrimSpace(req.Then)
	var options []string
	for _, o := range req.Options {
		if o = strings.Join(strings.Fields(o), " "); o != "" && len(options) < api.MaxOptions && !slices.Contains(options, o) {
			options = append(options, o)
		}
	}
	req.Options = options
	req.Repo, req.Check = strings.TrimSpace(req.Repo), strings.ToLower(strings.TrimSpace(req.Check))
	if req.Check != "" && !slices.Contains(api.SetupChecks, req.Check) {
		return api.TaskStages{}, badRequest("pick tests, ci, stack, data, logins, device or preview")
	}
	if there, err := s.stageThere(id, "needs", req); there {
		return s.TaskStages(), err
	}
	if kind == "" && req.ByUser && was.Needs != "" {
		s.answered.Store(id, was.Reason)
	}
	ok, err := s.Store.SetNeeds(id, req, time.Now().Unix())
	if err != nil {
		return api.TaskStages{}, err
	}
	if !ok {
		return api.TaskStages{}, badRequest("the task isn't on the board yet; give it a stage first")
	}
	if kind == "" && req.ByUser && was.Needs != "" {
		// The agent stopped and waits for its turn: tell it to go on.
		if strings.TrimSpace(req.Note) != "" {
			s.spoke.Store(id, true)
		}
		s.tell(id, unblockedMessage(was, strings.TrimSpace(req.Note)), api.DeliveryUnblocked)
	}
	return s.stagesChanged(), nil
}

// fromUser says whether the user wrote a prompt. What Lasagna itself types
// in, and Claude's own notices, aren't the user.
func (s *Server) fromUser(h api.Hook) bool {
	prompt, _ := h.Payload["prompt"].(string)
	prompt = strings.TrimSpace(prompt)
	if s.Store == nil || prompt == "" || strings.HasPrefix(prompt, "<task-notification>") {
		return false
	}
	d, ok, err := s.Store.NextDelivery(h.Work)
	return err == nil && (!ok || d.Source == api.DeliveryMessage ||
		!strings.Contains(prompt, strings.TrimSpace(strings.SplitN(strings.TrimSpace(d.Text), "\n", 2)[0])))
}

// noted says whether a prompt is Lasagna passing on the user's answer, or
// Claude's own notice, neither of which ends the turn's answer to the user.
func (s *Server) noted(h api.Hook) bool {
	prompt, _ := h.Payload["prompt"].(string)
	d, ok, err := s.Store.NextDelivery(h.Work)
	return strings.HasPrefix(strings.TrimSpace(prompt), "<task-notification>") || err == nil && ok && d.Source == api.DeliveryUnblocked
}

// userSpoke clears a task's Needs you once the user has written to its
// agent, which stops again if it still can't go on.
func (s *Server) userSpoke(h api.Hook) {
	if s.Store == nil {
		return
	}
	was := s.TaskStages().Stages[h.Work]
	if was.Needs == "" || !s.fromUser(h) {
		return
	}
	s.answered.Store(h.Work, was.Reason)
	if _, err := s.Store.SetNeeds(h.Work, api.SetNeeds{}, time.Now().Unix()); err == nil {
		s.stagesChanged()
	}
}

// unblockedMessage is what a task's agent is told when the user unblocks
// it.
func unblockedMessage(was api.TaskStage, note string) string {
	var msg string
	switch was.Needs {
	case api.NeedsPlan:
		msg = "I approved your plan. Build it."
	case api.NeedsSetup:
		msg = "The setup you were waiting on is ready (" + was.Reason + "). Check your work with it and carry on."
	case api.NeedsLive:
		msg = "What you needed before this goes live is done (" + was.Reason + "). Carry on."
	default:
		msg = "I've unblocked this task (you needed: " + was.Reason + "). Carry on, and stop with task_needs_you again if it still can't be done."
	}
	if slices.Contains(was.Options, note) {
		// Picked from what it offered, which may be a no.
		return "You asked: " + was.Reason + "\n\nMy answer: " + note
	}
	if note != "" {
		msg += "\n\n" + note
	}
	return msg
}

// Handoff keeps what a task's agent decided and how to test it, shown in
// the task's detail. Each call replaces both.
func (s *Server) Handoff(id string, req api.SetHandoff) (api.TaskStages, error) {
	test := strings.TrimSpace(req.Test)
	var decisions []api.TaskDecision
	for _, d := range req.Decisions {
		d.Decision, d.Why = strings.TrimSpace(d.Decision), strings.TrimSpace(d.Why)
		d.Over, d.Phase = strings.TrimSpace(d.Over), strings.TrimSpace(d.Phase)
		if d.Decision == "" {
			return api.TaskStages{}, badRequest("each decision needs its decision")
		}
		decisions = append(decisions, d)
	}
	if len(decisions) > api.MaxDecisions {
		return api.TaskStages{}, badRequest("write down at most 12 decisions: the ones worth changing")
	}
	if test == "" && len(decisions) == 0 {
		return api.TaskStages{}, badRequest("say how to test it, or what you decided")
	}
	if err := s.knownWork(id); err != nil {
		return api.TaskStages{}, err
	}
	if there, err := s.stageThere(id, "handoff", api.SetHandoff{Decisions: decisions, Test: test}); there {
		return s.TaskStages(), err
	}
	// Asked where the project is: a phase its plan doesn't have is dropped.
	ps, err := s.Store.Projects()
	if err != nil {
		return api.TaskStages{}, err
	}
	for i, d := range decisions {
		if phaseAt(ps.Projects[id], d.Phase) < 0 {
			decisions[i].Phase = ""
		}
	}
	ok, err := s.Store.SetHandoff(id, decisions, test)
	if err != nil {
		return api.TaskStages{}, err
	}
	if !ok {
		return api.TaskStages{}, badRequest("the task isn't on the board yet; give it a stage first")
	}
	return s.stagesChanged(), nil
}

// Setups is what agents can check on their own, per repo.
func (s *Server) Setups() api.Setups {
	if s.Store == nil {
		return api.Setups{Setups: []api.RepoSetup{}}
	}
	list, err := s.Store.RepoSetups()
	if err != nil {
		return api.Setups{Setups: []api.RepoSetup{}}
	}
	return api.Setups{Setups: list}
}

// SetSetup keeps one repo's check, as an agent or the user reports it.
func (s *Server) SetSetup(req api.SetRepoSetup) (api.Setups, error) {
	r := api.RepoSetup{
		Repo:    strings.TrimSpace(req.Repo),
		Check:   strings.ToLower(strings.TrimSpace(req.Check)),
		State:   strings.ToLower(strings.TrimSpace(req.State)),
		Note:    strings.TrimSpace(req.Note),
		Updated: time.Now().Unix(),
	}
	if r.Repo == "" {
		return api.Setups{}, badRequest("name the repo")
	}
	if !slices.Contains(api.SetupChecks, r.Check) {
		return api.Setups{}, badRequest("pick tests, ci, stack, data, logins, device or preview")
	}
	if !slices.Contains(api.SetupStates, r.State) {
		return api.Setups{}, badRequest("pick ready, draft, missing or na")
	}
	if err := s.Store.SetRepoSetup(r); err != nil {
		return api.Setups{}, err
	}
	out := s.Setups()
	s.emit(api.Event{Type: "setups", Setups: &out})
	return out, nil
}

func (s *Server) stageRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /stages", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.TaskStages())
	}))
	s.taskStageRoutes(mux, guard)
	mux.HandleFunc("GET /setups", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Setups())
	}))
	mux.HandleFunc("PUT /setups", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetRepoSetup
		if !decode(w, r, &req) {
			return
		}
		out, err := s.SetSetup(req)
		reply(w, http.StatusOK, out, err)
	}))
}

// taskStageRoutes are the ones that change a task's place on the board. A
// joined machine serves them to its main too, for its own tasks.
func (s *Server) taskStageRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("PUT /works/{id}/stage", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetStage
		if !decode(w, r, &req) {
			return
		}
		out, err := s.StageTask(r.PathValue("id"), req.Stage)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /works/{id}/needs", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetNeeds
		if !decode(w, r, &req) {
			return
		}
		out, err := s.NeedYou(r.PathValue("id"), req)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /works/{id}/handoff", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetHandoff
		if !decode(w, r, &req) {
			return
		}
		out, err := s.Handoff(r.PathValue("id"), req)
		reply(w, http.StatusOK, out, err)
	}))
}

// workshopNote is what a task's agent is told in Software workshop mode.
var workshopNote = `## Software workshop

This work is a task on the user's workshop board. Build rather than ask:

- Move this task's card yourself with the lasagna ` + "`task_stage`" + ` tool: planning while you read and plan, queued once the plan is written, building while you build, verified while you check your own work (tests, CI, a read of your diff; the board calls it Verifying), testing once those pass and it's ready for the user to try (a PR, a preview, how to test it), and done after it merges.
- Use your best judgement. When there is a choice, pick one, say what you picked and why in your hand-off, and keep going. Questions of taste never stop a task; rewriting is cheap.
- Stop for the user with ` + "`task_needs_you`" + ` only when something needs them to step in, not when something is ready for them to look at. A missing secret, account or test device never stops the code: read it from the environment, use a fake here, and finish the PR. Then say what it stops: kind setup if you built it but can't check it for real until a setup exists (a phone, test data, a login, a secret), kind live if it only has to be there or be agreed before this goes live, and kind blocked only if you can't write the code at all without their answer, or the next step can't be undone or reaches other people. Lasagna shows setup and live when the user gets to that phase, so call it once and don't chase them. Say exactly what you need in one sentence the user can answer without reading anything else, with then (what you do next) and, when short answers fit, options to click; never end a message with a question instead. Start it with "Ask early:" if it takes someone else days. When the user writes to you Lasagna clears it: call it again if you still can't go on. Call it with no kind once you're past it.
- Show, don't tell. The user reviews things they can look at and code, not descriptions. Before you move it to testing, put the result in front of them with ` + "`artifact_present`" + `: the running page or app (its local URL), a screenshot or short recording of it working, or, for work with no screen, one small HTML page showing it at work (the real request and response, before and after, the plan's resources). Use sample data, never customers' or secrets. Take it from a real run, and say on it what you didn't run. When a design could go more than one way and the user will have a taste, build the versions and present each.
- Then call ` + "`task_handoff`" + `: how to test it in at most three short steps (open this, press that, see this), and only the decisions the user might want to change, each in one plain line, with why in a sentence and what you passed over in a few words. What a reviewer needs beyond that goes in the PR. The user changes a decision from the board, and the task comes back to you with their note.
- Keep the Setup tab true with ` + "`repo_setup`" + `: for each repo you work in, report which checks agents can run there on their own (tests, ci, stack, data, logins, device, preview), as ready, draft (you made it; it waits on the user), missing, or na. When a task stops for a setup, pass the repo and check to ` + "`task_needs_you`" + `.
- Commit and push to your own branch and its PR whenever you want, force-pushes after a rebase included. Never ask first, unless the repo's own instructions say to. Never push to main or master.
- Never merge a PR yourself.

### When this task is a project

When the user started this as a project, or the brief points at a design doc or RFC, an epic or several tickets, or phases, this task is a project. You are its lead developer: you plan it, the user approves the plan once, agents of their own build its steps, and a verifier tests each phase before the user looks at any code.

1. Give it a short, plain name with ` + "`" + `work_set_summary` + "`" + `. Read the docs, tickets and code (use the user's tools for Jira, Confluence and the like). Stay at planning while you do.
2. Find what is already under way with ` + "`" + `tasks_find` + "`" + ` (by the ticket keys, then by words) and look at those tasks' PRs and branches. Work under way is never redone or taken over.
3. Talk to the user before you plan. Ask in the chat, in one message, only what would change the plan: at most three questions, each with what you'd pick. One of them is always whether safety or speed matters more here, unless they have said: suggest one from what the project touches (money, sign-in, customers' data or a live migration is safety; an internal tool or a prototype is speed). If they have to answer before you can go on, also stop with ` + "`" + `task_needs_you` + "`" + `, kind blocked, and the questions in a sentence; call it with no kind when they have.
4. Propose the plan with ` + "`" + `prs_propose` + "`" + `: every step the project needs, in phases, in dependency order. The plan is this drawing, not a document.
   - A phase is what goes live together. Each leaves things working if the next one never comes. Give each its goal (what is live, and for whom) and in two to four short lines (done) what has to be true before the next, each something that can be seen or tried: the verifier tests the phase against it. Put the smallest thing that proves the idea in the first. With safety first: more and smaller phases, each switched off or easy to undo until checked, and anything that can't be undone late and on its own; a phase starts only once the one before is merged or done. With speed first: fewer phases, and steps built ahead side by side. A small project has one phase.
   - A step is one PR in one repo, titled as the PR will be. A rollout, a migration run or a removal is a step too, with no repo when it has no PR; its agent stops in Needs you before anything that reaches other people or can't be undone.
   - The user reads the plan beside a drawing of it, so keep it short. Phase titles and each step's short name say what the user gets, in two to five plain words: no codes, tool names or "phase 2" unless they need it.
   - Write what, check and risk for the user: they approve by reading those. Write brief for the step's fresh agent, which starts from it alone.
   - Split for parallel work: a PR in the same repo starts on a stack as soon as the one it depends on is open, a PR in another repo only once that one is ready for testing, so depend only on what it really can't start without. Mark heavy the ones that run big builds or test suites (they get a cloud build box while they build). Link what is already under way (link with its work_id or PR).
5. For anything with a screen, show what it will be: a clickable sketch or prototype with ` + "`" + `artifact_present` + "`" + `. Put the choices the user may want to change in ` + "`" + `task_handoff` + "`" + ` as decisions (your pick, why, what you passed over, and the phase it is for), at most three. Keep ` + "`" + `project_plan` + "`" + ` to a few lines, with its summary and what is out of scope. Then stop with ` + "`" + `task_needs_you` + "`" + `, kind plan. The user approves the whole plan, or tells you what to change; then change it (` + "`" + `plan_change` + "`" + `, or ` + "`" + `prs_propose` + "`" + ` again) and stop with kind plan again. Until they approve, no agent starts: don't build any of it, and don't start agents another way (` + "`" + `work_create` + "`" + `).
6. Once they approve, Lasagna makes the steps' tasks: don't add those yourself. Move this task to building and follow them with ` + "`" + `subtasks_list` + "`" + `. The user talks to you about the whole project while it is built: answer from what the steps have done, and pass on what they ask for with ` + "`" + `subtask_message` + "`" + ` to the step it is about.
7. The plan is yours to keep right, for as long as the project runs. When the user asks, or a step shows that something in it was wrong, change it with ` + "`" + `plan_change` + "`" + `: any step, the phases, or what comes first. Give the change a title of one short line and say why in a sentence; the user sees each change. Add a small missing step with ` + "`" + `subtask_add` + "`" + ` (it starts without asking) and take off what is no longer needed with ` + "`" + `subtasks_retire` + "`" + `. When the direction changes, propose again and stop with kind plan.
8. Testing isn't yours. Once the plan is approved there is a verifier, an agent of its own that the user talks to. It tests a phase the first time when they ask it to: it writes how the phase is tested, runs its PRs together once all are green and tests it. The user reviews the code only after that. When something doesn't work you're told what and where: find the step it's in, pass it on with ` + "`" + `subtask_message` + "`" + ` and see that it's fixed, pushed and green. Never tell a step to ask before it pushes. Lasagna then has the verifier test it again by itself, so don't ask the user to. After three tries that don't get it working it stops and asks the user: tell them what you think is wrong, and wait for their answer. If the verifier has something wrong, or needs to know something, leave it a note with ` + "`" + `subtask_message` + "`" + `, key verifier. Never send the user to a PR, or ask for a review, before its phase is verified (` + "`" + `subtasks_list` + "`" + ` has phase_states).
9. When every phase is done, hand off this task with the decisions you made, then move it to testing.

You don't build the subtasks' code yourself.
`

// projectNote is added for a task the user started as a project.
const projectNote = `
### This task is a project

The user started it as a new project: what they wrote is where the talk begins, not a brief. Work as its lead, from step 1 of "When this task is a project".
`

// planReviewNote is added for a task whose plan the user asked to review.
const planReviewNote = `
### The user reviews this plan

The user asked to review this task's plan before you build. Once the plan is written, post it in the chat, then call ` + "`task_needs_you`" + ` with kind plan and a one-sentence summary of the plan as the reason. Don't build until they unblock it or answer; their answer changes the plan.
`

// joinWorkshop puts a new work on the board at Planning and tells its
// agent how the workshop runs, and what it is there: a project's lead or
// its verifier, or a task whose plan the user reviews.
// Intake calls it for the work it makes for an accepted task. It never
// fails the work: a board that can't be written is left as is.
func (s *Server) joinWorkshop(w api.Work, req api.CreateWork) {
	if s.Store == nil {
		return
	}
	note := workshopNote
	switch {
	case req.Verifies != "":
		note = verifierNote
	case req.Project:
		note += projectNote
	case req.ReviewPlan:
		note += planReviewNote
	}
	_ = os.WriteFile(filepath.Join(w.Folder, work.WorkshopNote), []byte(note), 0o644)
	if s.Store.SetStage(w.ID, api.TaskPlanning, time.Now().Unix()) == nil {
		if req.Verifies != "" {
			_ = s.Store.MarkVerifier(w.ID)
		}
		s.stagesChanged()
	}
}
