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
			return api.TaskStages{}, badRequest("pick setup, plan or blocked")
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
	req.Kind, req.Reason = kind, reason
	req.Repo, req.Check = strings.TrimSpace(req.Repo), strings.ToLower(strings.TrimSpace(req.Check))
	if req.Check != "" && !slices.Contains(api.SetupChecks, req.Check) {
		return api.TaskStages{}, badRequest("pick tests, ci, stack, data, logins, device or preview")
	}
	if there, err := s.stageThere(id, "needs", req); there {
		return s.TaskStages(), err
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
		s.tell(id, unblockedMessage(was, strings.TrimSpace(req.Note)), api.DeliveryUnblocked)
	}
	return s.stagesChanged(), nil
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
	default:
		msg = "I've unblocked this task (you needed: " + was.Reason + "). Carry on, and stop with task_needs_you again if it still can't be done."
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
- Stop for the user with ` + "`task_needs_you`" + ` only for what you can't get past: kind setup when you built it but can't check it until a setup exists (a phone, test data, a login), kind blocked for missing access or secrets, or a step that can't be undone or reaches other people. Say exactly what you need in one sentence. Call it with no kind once you're past it.
- Show, don't tell. The user reviews things they can look at and code, not descriptions. Before you move it to testing, put the result in front of them with ` + "`artifact_present`" + `: the running page or app (its local URL), a screenshot or short recording of it working, or, for work with no screen, one small HTML page showing it at work (the real request and response, before and after, the plan's resources). Use sample data, never customers' or secrets. Take it from a real run, and say on it what you didn't run. When a design could go more than one way and the user will have a taste, build the versions and present each.
- Then call ` + "`task_handoff`" + `: how to test it in at most three short steps (open this, press that, see this), and only the decisions the user might want to change, each in one plain line with why and the option you passed over. What a reviewer needs beyond that goes in the PR. The user changes a decision from the board, and the task comes back to you with their note.
- Keep the Setup tab true with ` + "`repo_setup`" + `: for each repo you work in, report which checks agents can run there on their own (tests, ci, stack, data, logins, device, preview), as ready, draft (you made it; it waits on the user), missing, or na. When a task stops for a setup, pass the repo and check to ` + "`task_needs_you`" + `.
- Never merge a PR yourself.

### When this task is a project

When the brief points at a design doc or RFC, an epic or several tickets, or phases, this task is a project. You plan it and the subtasks build it:

1. Read the docs and tickets (use the user's tools for Jira, Confluence and the like). Stay at planning while you do.
2. Find what is already under way with ` + "`tasks_find`" + ` (by the ticket keys, then by words) and look at those tasks' PRs and branches. Work under way is never redone or taken over.
3. Propose the PRs with ` + "`prs_propose`" + `, every one the project needs, in dependency order: the plan is this list, not a document. Each is one PR in one repo, titled as the PR will be, with a brief its fresh agent can build from alone, depends_on, and why it can't start before those. Link what is already under way (link with its work_id or PR). Mark heavy the ones that run big builds or test suites (they get a cloud build box while they build). Split for parallel work: a PR in the same repo starts on a stack as soon as the one it depends on is open, a PR in another repo only once that one is ready for testing, so depend only on what it really can't start without, and make as many as you can depend on nothing.
4. Show what it will be: for anything with a screen, a clickable sketch or prototype with ` + "`artifact_present`" + `. Put the choices the user may want to change in ` + "`task_handoff`" + ` as decisions (your pick, why, and the other option), at most three. Keep ` + "`project_plan`" + ` to a few lines: the goal and what is out of scope. Then stop with ` + "`task_needs_you`" + `, kind plan. This is the one time a project waits for the user before building. They agree to all the PRs or some, or say what to change; then propose again. Lasagna makes the tasks for the ones they agree to: don't add those yourself.
5. Move this task to building and follow the subtasks with ` + "`subtasks_list`" + `. The user talks to you about the whole project while it is built: answer from what the subtasks have done, and pass on what they ask for with ` + "`subtask_message`" + ` to the subtask it is about. When one hands off something that changes the plan, add a small missing PR with ` + "`subtask_add`" + ` (it starts without asking), or propose again and stop with kind plan when the direction changes. Once the user agrees to a plan that replaces subtasks, take the old ones off with ` + "`subtasks_retire`" + `. Steps that reach other people or can't be undone (a rollout, a migration in production, removing the old system) are subtasks too, and their agents stop in Needs you before acting.
6. As soon as the PRs that are ready add up to something a person can use, get it running for the user and keep it up to date as more become ready. They verify the project there, in one app, never PR by PR:

` + tryHow + `

7. When every subtask is ready for testing or done and all of it is in the running app, hand off this task with the decisions you made, then move it to testing.

You don't build the subtasks' code yourself.
`

// planReviewNote is added for a task whose plan the user asked to review.
const planReviewNote = `
### The user reviews this plan

The user asked to review this task's plan before you build. Once the plan is written, post it in the chat, then call ` + "`task_needs_you`" + ` with kind plan and a one-sentence summary of the plan as the reason. Don't build until they unblock it or answer; their answer changes the plan.
`

// joinWorkshop puts a new work on the board at Planning and tells its
// agent how the workshop runs, and to stop with its plan when reviewPlan.
// Intake calls it for the work it makes for an accepted task. It never
// fails the work: a board that can't be written is left as is.
func (s *Server) joinWorkshop(w api.Work, reviewPlan bool) {
	if s.Store == nil {
		return
	}
	note := workshopNote
	if reviewPlan {
		note += planReviewNote
	}
	_ = os.WriteFile(filepath.Join(w.Folder, work.WorkshopNote), []byte(note), 0o644)
	if s.Store.SetStage(w.ID, api.TaskPlanning, time.Now().Unix()) == nil {
		s.stagesChanged()
	}
}
