package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
)

// IntakeModel reads tasks at intake.
const IntakeModel = "sonnet"

// intakeTimeout bounds one intake read.
const intakeTimeout = 4 * time.Minute

// intakeSystem is the intake agent's instructions.
const intakeSystem = `You are the intake agent for a software workshop. A developer has been working on a task with their own agent and now wants the workshop to take it over. Workshop agents build on their own: they can read the code, run it and open PRs, but they can't ask the developer what was meant. Your job is to decide whether this task is ready for them, and if not, to say exactly what is missing.

A task is ready when a builder who never saw the developer's chat could finish it:
- Goal: what should change, and how anyone would know it is done (acceptance criteria). Goal and acceptance criteria are the same thing here.
- How to check it: the tests, commands or steps that show it works.
- Where: which repos it touches, and the branch to start from when work has already begun.

You can read the repos Lasagna knows (Read, Glob, Grep; they are listed with their paths). Look briefly: enough to know what the task refers to and how the repo is checked (its README, package.json, test setup), a handful of files at most. Don't ask for anything a builder can find by reading the code, and don't ask which repo or organisation when the task names a repo Lasagna knows: name it yourself. Work not started yet starts from the repo's default branch. Decisions already made in the chat count as settled. Be strict about the three points above and lenient about everything else.

A task can be a whole project: an RFC or design doc, an epic or several tickets, phases that depend on each other. That is fine; don't send it back for being big. The workshop's agent for it reads the docs and tickets itself (it has the developer's tools, so links to Confluence, Google Docs, Jira or claude.ai pages it can open count as written down), plans it, links the work already under way and splits the rest into subtasks. For a project, the Goal and Done when can be the project's, by reference to its doc and tickets; How to check can be per phase or "each subtask's PR passes the repo's checks". In the brief, list the docs, tickets and existing tasks or PRs you saw, and say it is a project. Set project to true for one, and only for one that takes more than one PR.

If it is ready, set ready to true, write a short title (at most eight words, starting with the ticket key when there is one), and write the brief in markdown with the sections: Goal, Done when, How to check, Where, and Notes (decisions already made, anything to avoid). Leave missing empty.

If it is not ready, set ready to false and list what is missing, each with a suggestion the developer can accept as is: draft the wording for them from what the task and the code already say, about this app as it really is. Avoid placeholders in brackets; when you must guess the developer's intent, offer one concrete option. Leave title and brief empty.`

var intakeSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"ready":   map[string]any{"type": "boolean"},
		"title":   map[string]any{"type": "string"},
		"brief":   map[string]any{"type": "string"},
		"project": map[string]any{"type": "boolean"},
		"missing": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"what":       map[string]any{"type": "string"},
				"suggestion": map[string]any{"type": "string"},
			},
			"required": []string{"what", "suggestion"},
		}},
	},
	"required": []string{"ready", "title", "brief", "project", "missing"},
}

type intakeAnswer struct {
	Ready   bool            `json:"ready"`
	Title   string          `json:"title"`
	Brief   string          `json:"brief"`
	Project bool            `json:"project"`
	Missing []api.IntakeGap `json:"missing"`
}

// Intakes is every task sent to intake. A read that fails serves none.
func (s *Server) Intakes() api.Intakes {
	if s.Store == nil {
		return api.Intakes{Intakes: map[string]api.Intake{}}
	}
	out, err := s.Store.Intakes()
	if err != nil {
		return api.Intakes{Intakes: map[string]api.Intake{}}
	}
	return out
}

func (s *Server) intakesChanged() api.Intakes {
	out := s.Intakes()
	s.emit(api.Event{Type: "intakes", Intakes: &out})
	return out
}

// SendToIntake sends a task to the intake agent, which reads it in the
// background and accepts it into the workshop or sends it back.
func (s *Server) SendToIntake(id string, req api.SendToIntake) (api.Intakes, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Intakes{}, err
	}
	if s.TaskStages().Stages[id].Stage != "" {
		return api.Intakes{}, badRequest("this task is already in the workshop")
	}
	if in, ok := s.Intakes().Intakes[id]; ok {
		switch in.State {
		case api.IntakeReviewing:
			return api.Intakes{}, badRequest("intake is already reading this task")
		case api.IntakeAccepted:
			return api.Intakes{}, badRequest("this task is already in the workshop; take it back first to send it again")
		}
	}
	now := time.Now().Unix()
	in := api.Intake{State: api.IntakeReviewing, Note: strings.TrimSpace(req.Note), ReviewPlan: req.ReviewPlan, Submitted: now, Updated: now}
	if err := s.Store.SetIntake(id, in); err != nil {
		return api.Intakes{}, err
	}
	go s.runIntake(w, in)
	return s.intakesChanged(), nil
}

// runIntake has the intake agent read a task and keeps its answer. An
// accepted task is built in a new work, spun off from this one, with a
// fresh agent on the board.
func (s *Server) runIntake(w api.Work, in api.Intake) {
	ctx, cancel := context.WithTimeout(context.Background(), intakeTimeout)
	defer cancel()
	ans, err := s.askIntake(ctx, w, in.Note)
	in.Updated = time.Now().Unix()
	switch {
	case err != nil:
		in.State, in.Error = api.IntakeFailed, err.Error()
	case !ans.Ready || strings.TrimSpace(ans.Brief) == "":
		in.State, in.Missing = api.IntakeReturned, ans.Missing
		if len(in.Missing) == 0 {
			in.Missing = []api.IntakeGap{{What: "The intake agent couldn't write a brief from what the task has.", Suggestion: "Add the goal, how to check it, and the repos to the task, then send it again."}}
		}
	default:
		in.Title, in.Brief = strings.TrimSpace(ans.Title), strings.TrimSpace(ans.Brief)
		if in.Title == "" {
			in.Title = w.Summary
		}
		handoff := "The workshop's intake agent accepted that work and wrote this brief from its summary, chat, tickets and repos. " +
			"You are a fresh agent: the developer keeps working there with their own agent. Build from the brief.\n\n" + in.Brief
		child, err := s.CreateWork(api.CreateWork{Summary: in.Title, ParentID: w.ID, Handoff: handoff,
			Area: s.Areas().Places[w.ID].Area, Workshop: true, ReviewPlan: in.ReviewPlan, Project: ans.Project})
		if err != nil {
			in.State, in.Error = api.IntakeFailed, "accepted, but the workshop task couldn't start: "+err.Error()
		} else {
			in.State, in.WorkshopID = api.IntakeAccepted, child.ID
		}
	}
	// The task may have been taken back while intake read it.
	if cur, ok := s.Intakes().Intakes[w.ID]; !ok || cur.Submitted != in.Submitted {
		return
	}
	_ = s.Store.SetIntake(w.ID, in)
	s.intakesChanged()
}

func (s *Server) askIntake(ctx context.Context, w api.Work, note string) (intakeAnswer, error) {
	run := s.intakeClaude
	if run == nil {
		run = claudebin.Run
	}
	args := s.intakeArgs(w)
	out, err := run(ctx, args, []byte(s.intakeDossier(w, note)))
	if err != nil {
		return intakeAnswer{}, err
	}
	raw, err := claudebin.Structured(out)
	if err != nil {
		return intakeAnswer{}, err
	}
	var ans intakeAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return intakeAnswer{}, fmt.Errorf("reading the intake agent's answer: %w", err)
	}
	return ans, nil
}

// intakeTurns bounds how many steps intake takes reading the repos.
const intakeTurns = 16

// intakeArgs are Claude Code's arguments for intake: one answer in
// intakeSchema, with read-only tools over the repos Lasagna knows and the
// work's own folder, and nothing else.
func (s *Server) intakeArgs(w api.Work) []string {
	schema, _ := json.Marshal(intakeSchema)
	tools := "Read,Glob,Grep"
	args := []string{"-p", "--output-format", "json", "--model", IntakeModel,
		"--tools", tools, "--allowedTools", tools, "--max-turns", fmt.Sprint(intakeTurns),
		"--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands",
		"--setting-sources", "project",
		"--system-prompt", intakeSystem, "--json-schema", string(schema)}
	for _, r := range s.Repos() {
		args = append(args, "--add-dir", r.Path)
	}
	if w.Folder != "" {
		args = append(args, "--add-dir", w.Folder)
	}
	// --add-dir takes several values, so the prompt comes on stdin.
	return args
}

// intakeChatChars caps how much of a task's chat intake reads, from its
// end.
const intakeChatChars = 16000

// intakeDossier is what the intake agent reads about a task.
func (s *Server) intakeDossier(w api.Work, note string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Read this task and decide.\n\n# Task\n\n%s\n", w.Summary)
	if note != "" {
		fmt.Fprintf(&b, "\n## The developer's note\n\n%s\n", note)
	}
	if w.Handoff != "" {
		fmt.Fprintf(&b, "\n## Handed on from an earlier task\n\n%s\n", w.Handoff)
	}
	if len(w.Tickets) > 0 {
		b.WriteString("\n## Tickets\n\n")
		for _, t := range w.Tickets {
			fmt.Fprintf(&b, "- %s %s (%s) %s\n", t.Key, t.Title, t.Status, t.URL)
		}
	}
	if len(w.Repos) > 0 {
		b.WriteString("\n## Repos\n\n")
		for _, r := range w.Repos {
			fmt.Fprintf(&b, "- %s on branch %s\n", r.Name, r.Branch)
			for _, pr := range r.PRs {
				fmt.Fprintf(&b, "  - PR #%d %s (%s)\n", pr.Number, pr.Title, pr.State)
			}
		}
	}
	for _, pr := range w.LinkedPRs {
		fmt.Fprintf(&b, "- Linked PR %s #%d %s (%s)\n", pr.Repo, pr.Number, pr.Title, pr.State)
	}
	if len(w.Links) > 0 {
		b.WriteString("\n## Docs\n\n")
		for _, l := range w.Links {
			fmt.Fprintf(&b, "- %s %s\n", l.Title, l.URL)
		}
	}
	if repos := s.Repos(); len(repos) > 0 {
		b.WriteString("\n## Repos Lasagna knows (you can read them)\n\n")
		for _, r := range repos {
			fmt.Fprintf(&b, "- %s: %s\n", r.Name, r.Path)
		}
	}
	if w.Node == "" {
		if _, items, _, err := s.readChat(w); err == nil {
			if chat := chatTail(items, intakeChatChars); chat != "" {
				fmt.Fprintf(&b, "\n## The chat so far (latest last)\n\n%s", chat)
			}
		}
	}
	return b.String()
}

// chatTail is a chat's messages as text, the latest ones up to max chars.
func chatTail(items []api.ChatItem, max int) string {
	var parts []string
	n := 0
	for i := len(items) - 1; i >= 0 && n < max; i-- {
		it := items[i]
		var line string
		switch it.Kind {
		case api.ChatUser:
			line = "Developer: " + strings.TrimSpace(it.Text)
		case api.ChatAssistant:
			line = "Agent: " + strings.TrimSpace(it.Markdown)
		default:
			continue
		}
		if left := max - n; len(line) > left {
			line = line[len(line)-left:]
		}
		parts = append(parts, line)
		n += len(line)
	}
	var b strings.Builder
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
		b.WriteString("\n\n")
	}
	return b.String()
}

// TakeBack forgets a task's intake. A workshop work it started stays, off
// the board, for you to finish or remove.
func (s *Server) TakeBack(id string) (api.Intakes, error) {
	in, ok := s.Intakes().Intakes[id]
	if !ok {
		return api.Intakes{}, badRequest("this task hasn't been sent to intake")
	}
	if err := s.Store.ForgetIntake(id); err != nil {
		return api.Intakes{}, err
	}
	if in.WorkshopID != "" && s.Store.ForgetStage(in.WorkshopID) == nil {
		s.stagesChanged()
	}
	return s.intakesChanged(), nil
}

func (s *Server) intakeRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /intakes", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Intakes())
	}))
	mux.HandleFunc("POST /works/{id}/intake", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SendToIntake
		if !decode(w, r, &req) {
			return
		}
		out, err := s.SendToIntake(r.PathValue("id"), req)
		reply(w, http.StatusAccepted, out, err)
	}))
	mux.HandleFunc("DELETE /works/{id}/intake", guard(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.TakeBack(r.PathValue("id"))
		reply(w, http.StatusOK, out, err)
	}))
}
