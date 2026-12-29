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
	req.Kind, req.Reason = kind, reason
	req.Repo, req.Check = strings.TrimSpace(req.Repo), strings.ToLower(strings.TrimSpace(req.Check))
	if req.Check != "" && !slices.Contains(api.SetupChecks, req.Check) {
		return api.TaskStages{}, badRequest("pick tests, ci, stack, data, logins, device or preview")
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
const workshopNote = `## Software workshop

This work is a task on the user's workshop board. Build rather than ask:

- Move this task's card yourself with the lasagna ` + "`task_stage`" + ` tool: planning while you read and plan, queued once the plan is written, building while you build, verified while you check your own work (tests, CI, a read of your diff; the board calls it Verifying), testing once those pass and it's ready for the user to try (a PR, a preview, how to test it), and done after it merges.
- Use your best judgement. When there is a choice, pick one, say what you picked and why in your hand-off, and keep going. Questions of taste never stop a task; rewriting is cheap.
- Stop for the user with ` + "`task_needs_you`" + ` only for what you can't get past: kind setup when you built it but can't check it until a setup exists (a phone, test data, a login), kind blocked for missing access or secrets, or a step that can't be undone or reaches other people. Say exactly what you need in one sentence. Call it with no kind once you're past it.
- Before you move it to testing, call ` + "`task_handoff`" + ` with how to test it (where it runs, what to press, what the user should see) and the decisions you made, each with why and the option you passed over. The user changes a decision from the board, and the task comes back to you with their note.
- Keep the Setup tab true with ` + "`repo_setup`" + `: for each repo you work in, report which checks agents can run there on their own (tests, ci, stack, data, logins, device, preview), as ready, draft (you made it; it waits on the user), missing, or na. When a task stops for a setup, pass the repo and check to ` + "`task_needs_you`" + `.
- Never merge a PR yourself.

### When this task is a project

When the brief points at a design doc or RFC, an epic or several tickets, or phases, this task is a project. You plan it and the subtasks build it:

1. Read the docs and tickets (use the user's tools for Jira, Confluence and the like). Stay at planning while you do.
2. Find what is already under way with ` + "`tasks_find`" + ` (by the ticket keys, then by words) and look at those tasks' PRs and branches. Work under way is never redone or taken over.
3. Save the plan with ` + "`project_plan`" + `: the goal, the phases, each subtask with its key and what it depends on and why, and what you linked instead of building.
4. Add subtasks with ` + "`subtask_add`" + ` in dependency order. Link each piece already under way (link with its work_id or PR). Give each new piece one PR's worth of work, a brief its fresh agent can build from alone, its repos, depends_on, and heavy when it runs big builds or test suites (it then gets a cloud build box while it builds). Subtasks start right away, or once what they depend on is ready for testing.
5. Move this task to building and follow the subtasks with ` + "`subtasks_list`" + `. Add or re-plan when one hands off something that changes the plan. Steps that reach other people or can't be undone (a rollout, a migration in production, removing the old system) are subtasks too, and their agents stop in Needs you before acting.
6. When every subtask is ready for testing or done, hand off this task with how to test the whole and the decisions you made, then move it to testing.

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
