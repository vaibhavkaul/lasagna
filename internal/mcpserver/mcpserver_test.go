package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

type fake struct {
	w             api.Work
	spun          []api.CreateWork
	looks         []api.BoxLook
	presentations []artifactCall
	control       []api.ControlAction
	controlWork   string
	// pair is the login pairing on the work; asked the questions put to
	// them.
	pair  string
	asked []api.AskPair
	stage api.TaskStage
}

type artifactCall struct {
	workID string
	req    api.PresentArtifact
}

func (f *fake) AddRepo(string, string) (api.Work, error) { return f.w, nil }

func (f *fake) SetStage(id, stage string) (api.TaskStages, error) {
	f.stage = api.TaskStage{Stage: stage}
	return api.TaskStages{Stages: map[string]api.TaskStage{id: f.stage}}, nil
}

func (f *fake) SetNeeds(id string, req api.SetNeeds) (api.TaskStages, error) {
	f.stage.Needs, f.stage.Reason = req.Kind, req.Reason
	return api.TaskStages{Stages: map[string]api.TaskStage{id: f.stage}}, nil
}

func (f *fake) SetHandoff(id string, req api.SetHandoff) (api.TaskStages, error) {
	f.stage.Decisions, f.stage.Test = req.Decisions, req.Test
	return api.TaskStages{Stages: map[string]api.TaskStage{id: f.stage}}, nil
}

func (f *fake) SetSetup(req api.SetRepoSetup) (api.Setups, error) {
	return api.Setups{Setups: []api.RepoSetup{{Repo: req.Repo, Check: req.Check, State: req.State, Note: req.Note}}}, nil
}

func (f *fake) AgentMove(string, api.AgentMove) (api.AgentMoved, error) {
	return api.AgentMoved{}, nil
}

func (f *fake) ControlStep(id string, action api.ControlAction) (api.ControlObservation, error) {
	f.controlWork = id
	f.control = append(f.control, action)
	return api.ControlObservation{
		ControlView: api.ControlView{Message: "Observed preview", Width: 100, Height: 100},
		Screenshot:  []byte("image payload"),
	}, nil
}

func (f *fake) AskTeammate(_ string, req api.AskPair) (api.PairItem, error) {
	if f.pair == "" {
		return api.PairItem{}, &client.StatusError{Method: "POST", Path: "/works/w-1/pair/ask", Status: "400 Bad Request",
			Msg: "no review profile is pairing on this work, so there's none to ask"}
	}
	f.asked = append(f.asked, req)
	return api.PairItem{Login: f.pair, Name: "Dana Ortiz", Kind: api.PairAnswer, Question: req.Question,
		Say: "The job queue. It already has backoff and dead-lettering.", Evidence: []string{"https://github.com/acme/billing-service/pull/640"}}, nil
}

func (f *fake) BoxLook(_ string, req api.BoxLook) (api.BoxLooked, error) {
	f.looks = append(f.looks, req)
	if req.Path == "../secrets" {
		return api.BoxLooked{Error: "../secrets leads outside this work's worktrees"}, nil
	}
	return api.BoxLooked{Text: "     1\t<testsuite/>\n"}, nil
}

func (f *fake) Create(req api.CreateWork) (api.Work, error) {
	f.spun = append(f.spun, req)
	return api.Work{ID: "w-2", Summary: req.Summary, Status: api.StatusQueued, ParentID: req.ParentID}, nil
}

func (f *fake) List() ([]api.Work, error) {
	works := []api.Work{f.w}
	for _, req := range f.spun {
		works = append(works, api.Work{ID: "w-2", Summary: req.Summary, Status: api.StatusQueued, ParentID: req.ParentID})
	}
	return works, nil
}

func (f *fake) Get(string) (api.Work, error) { return f.w, nil }
func (f *fake) ReposForWork(string) ([]work.RepoRef, error) {
	return []work.RepoRef{{Name: "tb", Path: "/code/tb"}}, nil
}
func (f *fake) SetSummary(_, s string) (api.Work, error)           { f.w.Summary = s; return f.w, nil }
func (f *fake) OutputFolder(_, _ string) (api.Work, error)         { return f.w, nil }
func (f *fake) AddServer(_, _, _ string) ([]api.WorkServer, error) { return nil, nil }
func (f *fake) RemoveServer(_, _ string) ([]api.WorkServer, error) { return nil, nil }
func (f *fake) LinkTicket(_ string, req api.LinkTicket) (api.Work, error) {
	f.w.Tickets = append(f.w.Tickets, api.Ticket{Key: req.Key, How: api.TicketLinked, Status: req.Status})
	return f.w, nil
}

func (f *fake) AddLink(_ string, req api.AddLink) (api.Work, error) {
	f.w.Links = append(f.w.Links, api.Link{N: len(f.w.Links) + 1, URL: req.URL, Title: req.Title, Kind: req.Kind, Source: req.Source})
	return f.w, nil
}

func (f *fake) PresentArtifact(workID string, req api.PresentArtifact) (api.ChatArtifact, error) {
	f.presentations = append(f.presentations, artifactCall{workID: workID, req: req})
	return api.ChatArtifact{ID: "d02035c9e36a4749ab802b068de04093", URL: req.URL, Title: req.Title}, nil
}

func (f *fake) LinkPR(_ string, u string) (api.Work, error) {
	f.w.LinkedPRs = append(f.w.LinkedPRs, api.PR{URL: u})
	return f.w, nil
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("%s failed: %+v", name, res.Content)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

func TestTools(t *testing.T) {
	f := &fake{w: api.Work{ID: "w-1", Summary: "Fix login", Folder: "/state/work/w-1",
		Tickets:     []api.Ticket{{Key: "B2B-1", Status: "To Do"}},
		Repos:       []api.WorkRepo{{Name: "tb", Worktree: "/state/work/w-1/tb", Branch: "B2B-1-fix-login"}},
		Attachments: []api.Attachment{{N: 1, Name: "shot.png", Path: "attachments/1-shot.png"}}}}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New(func(context.Context) Backend { return f }, "w-1").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	if got := strings.Join(names, ","); !strings.Contains(got, "work_get") || strings.Contains(got, "ticket_create") || strings.Contains(got, "pr_create") || !strings.Contains(got, "pr_link") || !strings.Contains(got, "work_create") ||
		!strings.Contains(got, "artifact_present") || !strings.Contains(got, "preview_control") || !strings.Contains(got, "task_stage") || !strings.Contains(got, "task_needs_you") || !strings.Contains(got, "task_handoff") || !strings.Contains(got, "repo_setup") || !strings.Contains(got, "subtask_add") || !strings.Contains(got, "plan_change") || len(names) != 33 || !strings.Contains(got, "phase_checks") || !strings.Contains(got, "phase_tested") || !strings.Contains(got, "subtask_message") || !strings.Contains(got, "prs_propose") || !strings.Contains(got, "project_try") {
		t.Fatalf("tools = %s", got)
	}
	// The link tools tell the agent to link what it touches without being asked.
	for _, tl := range tools.Tools {
		switch tl.Name {
		case "pr_link", "ticket_link", "link_add":
			if !strings.Contains(tl.Description, "without being asked") || !strings.Contains(tl.Description, "already") {
				t.Fatalf("%s description doesn't ask for unprompted, harmless linking: %q", tl.Name, tl.Description)
			}
		case "artifact_present":
			for _, want := range []string{"Static file previews disable scripts", "explicit HTTP port", "Markdown link", "link_add for reference docs"} {
				if !strings.Contains(tl.Description, want) {
					t.Errorf("artifact_present description lacks %q: %q", want, tl.Description)
				}
			}
		}
	}

	var v View
	if err := json.Unmarshal([]byte(call(t, cs, "work_get", nil)), &v); err != nil {
		t.Fatal(err)
	}
	if v.Summary != "Fix login" || v.Tickets[0].Key != "B2B-1" || v.Repos[0].Worktree != "/state/work/w-1/tb" ||
		v.Attachments[0].Path != "/state/work/w-1/attachments/1-shot.png" || v.WorkdirRepos[0].Name != "tb" {
		t.Fatalf("work_get = %+v", v)
	}
	call(t, cs, "task_stage", map[string]any{"stage": "building"})
	if out := call(t, cs, "task_needs_you", map[string]any{"kind": "setup", "reason": "Needs a phone"}); !strings.Contains(out, `"stage": "building"`) || !strings.Contains(out, `"needs": "setup"`) {
		t.Fatalf("task_needs_you = %s", out)
	}
	if out := call(t, cs, "attachments_list", nil); !strings.Contains(out, "/state/work/w-1/attachments/1-shot.png") {
		t.Fatalf("attachments_list = %s", out)
	}
	call(t, cs, "work_set_summary", map[string]any{"summary": "Fix login on Safari"})
	if f.w.Summary != "Fix login on Safari" {
		t.Fatalf("summary = %q", f.w.Summary)
	}
	if out := call(t, cs, "ticket_link", map[string]any{"key": "B2B-2", "status": "In Progress"}); !strings.Contains(out, "B2B-2") || !strings.Contains(out, "In Progress") {
		t.Fatalf("ticket_link = %s", out)
	}
	call(t, cs, "link_add", map[string]any{"url": "https://example.com/runbook", "title": "Runbook"})
	if len(f.w.Links) != 1 || f.w.Links[0].Source != api.SourceAgent || f.w.Links[0].Title != "Runbook" {
		t.Fatalf("links after link_add = %+v", f.w.Links)
	}
	if out := call(t, cs, "work_get", nil); !strings.Contains(out, "https://example.com/runbook") {
		t.Fatalf("work_get lacks the link: %s", out)
	}

	file := api.PresentArtifact{Path: "/state/work/w-1/demo/index.html", Title: "Login demo"}
	url := api.PresentArtifact{URL: "http://localhost:5173/demo"}
	for _, req := range []api.PresentArtifact{file, url} {
		args := map[string]any{"title": req.Title}
		if req.Path != "" {
			args["path"] = req.Path
		} else {
			args["url"] = req.URL
		}
		var artifact api.ChatArtifact
		if err := json.Unmarshal([]byte(call(t, cs, "artifact_present", args)), &artifact); err != nil ||
			artifact.ID == "" || artifact.Title != req.Title || artifact.URL != req.URL {
			t.Fatalf("artifact_present returned %+v, %v", artifact, err)
		}
	}
	if len(f.presentations) != 2 || f.presentations[0] != (artifactCall{workID: "w-1", req: file}) ||
		f.presentations[1] != (artifactCall{workID: "w-1", req: url}) {
		t.Fatalf("artifact_present sent %+v", f.presentations)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"neither", map[string]any{"title": "Missing target"}},
		{"both", map[string]any{"path": file.Path, "url": url.URL}},
		{"blank", map[string]any{"path": " \t"}},
		{"malformed", map[string]any{"path": 1}},
		{"work override", map[string]any{"path": file.Path, "work_id": "w-2"}},
	} {
		t.Run("artifact_present "+tc.name, func(t *testing.T) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "artifact_present", Arguments: tc.args})
			if err == nil && !res.IsError {
				t.Errorf("artifact_present accepted %+v", tc.args)
			}
			if len(f.presentations) != 2 {
				t.Errorf("artifact_present sent %+v", f.presentations[2:])
			}
		})
	}

	// work_create spins off a queued child of this work.
	call(t, cs, "work_create", map[string]any{"summary": "Audit the other roles", "handoff": "Start with infra/iam.tf", "copy_attachments": []string{"shot.png"}})
	if len(f.spun) != 1 || f.spun[0].ParentID != "w-1" || f.spun[0].Queue || f.spun[0].Handoff != "Start with infra/iam.tf" || f.spun[0].CopyAttachments[0] != "shot.png" {
		t.Fatalf("work_create sent %+v", f.spun)
	}
	var got View
	if err := json.Unmarshal([]byte(call(t, cs, "work_get", nil)), &got); err != nil || len(got.Children) != 1 ||
		got.Children[0] != (Related{ID: "w-2", Summary: "Audit the other roles", Status: api.StatusQueued}) {
		out := fmt.Sprint(got.Children, err)
		t.Fatalf("work_get lacks the child: %s", out)
	}
	// A spun-off work starts unless the agent says to queue it.
	call(t, cs, "work_create", map[string]any{"summary": "Later: audit the rest", "queue": true})
	if !f.spun[1].Queue {
		t.Fatalf("queue: true started it: %+v", f.spun[1])
	}
	// Tools that touch only Lasagna's records or the box are read-only, so
	// plan mode doesn't ask for them; ones that act elsewhere aren't. The
	// box tools pass the agent's arguments through; a refusal is a tool
	// error.
	writes := map[string]bool{"work_create": true, "work_move": true, "repo_add": true, "artifact_present": true, "preview_control": true}
	for _, tl := range tools.Tools {
		ro := tl.Annotations != nil && tl.Annotations.ReadOnlyHint
		if ro == writes[tl.Name] {
			t.Fatalf("%s: read-only %v", tl.Name, ro)
		}
	}
	if out := call(t, cs, "box_read", map[string]any{"path": "build/test-results/TEST-a.xml", "offset": 5}); !strings.Contains(out, "<testsuite/>") {
		t.Fatalf("box_read = %q", out)
	}
	call(t, cs, "box_find", map[string]any{"name": "*.xml", "changed_within_minutes": 30})
	call(t, cs, "box_grep", map[string]any{"pattern": "FAILED", "glob": "*.xml", "max": 20})
	if len(f.looks) != 3 || f.looks[0] != (api.BoxLook{Op: api.BoxRead, Path: "build/test-results/TEST-a.xml", Offset: 5}) ||
		f.looks[1] != (api.BoxLook{Op: api.BoxFind, Name: "*.xml", Minutes: 30}) ||
		f.looks[2] != (api.BoxLook{Op: api.BoxGrep, Pattern: "FAILED", Glob: "*.xml", Max: 20}) {
		t.Fatalf("looks = %+v", f.looks)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "box_read", Arguments: map[string]any{"path": "../secrets"}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "outside") {
		t.Fatalf("escape = %+v %v", res, err)
	}
}

func TestPreviewControlImageResult(t *testing.T) {
	f := &fake{}
	ctx := t.Context()
	st, ct := mcp.NewInMemoryTransports()
	s, err := New(func(context.Context) Backend { return f }, "work-with-preview").Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "preview_control", Arguments: map[string]any{"action": "observe"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("preview_control result = %+v", res)
	}
	if f.controlWork != "work-with-preview" || len(f.control) != 1 || f.control[0].Action != "observe" {
		t.Fatalf("backend calls = %q %+v", f.controlWork, f.control)
	}
	if view := res.Content[0].(*mcp.TextContent).Text; strings.Contains(view, "screenshot") || !strings.Contains(view, "Observed preview") {
		t.Fatalf("preview_control text = %s", view)
	}
	if img, ok := res.Content[1].(*mcp.ImageContent); !ok || img.MIMEType != "image/png" || !bytes.Equal(img.Data, []byte("image payload")) {
		t.Fatal("preview_control didn't return image content")
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil || bytes.Contains(raw, []byte("screenshot")) {
		t.Fatalf("preview_control structured content = %s, %v", raw, err)
	}
}

// ask_teammate asks the work's pair, as the agent, and says plainly when
// no one pairs.
func TestAskTeammate(t *testing.T) {
	f := &fake{w: api.Work{ID: "w-1", Summary: "Retry failed invoice webhooks"}}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := New(func(context.Context) Backend { return f }, "w-1").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "ask_teammate", Arguments: map[string]any{"question": "Job queue or a new worker?"}})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || text != "no review profile is pairing on this work, so there's none to ask" {
		t.Fatalf("unpaired: error %v %q", res.IsError, text)
	}

	f.pair = "dortiz"
	out := call(t, cs, "ask_teammate", map[string]any{"question": "Job queue or a new worker?"})
	if !strings.HasPrefix(out, "From Dana Ortiz's review profile (simulated): The job queue.") || !strings.Contains(out, "never @mention") || !strings.Contains(out, "pull/640") {
		t.Fatalf("answer = %q", out)
	}
	if len(f.asked) != 1 || f.asked[0].Via != api.AskAgent || f.asked[0].Question != "Job queue or a new worker?" {
		t.Fatalf("asked = %+v", f.asked)
	}
}

func (f *fake) SetTrial(id string, req api.SetTrial) (api.Project, error) {
	return api.Project{ID: id, Trial: &api.Trial{Apps: req.Apps}}, nil
}

func (f *fake) SetPhaseChecks(id string, req api.SetPhaseChecks) (api.Project, error) {
	return api.Project{ID: id, Trial: &api.Trial{Checks: req.Checks}}, nil
}

func (f *fake) PhaseTested(id string, _ api.PhaseTested) (api.Project, error) {
	return api.Project{ID: id}, nil
}

func (f *fake) RetireSubtasks(id string, _ api.RetireSubtasks) (api.Project, error) {
	return api.Project{ID: id}, nil
}

func (f *fake) SetPlan(id string, req api.SetPlan) (api.Project, error) {
	return api.Project{ID: id, Plan: req.Plan}, nil
}

func (f *fake) AddSubtask(id string, req api.AddSubtask) (api.Project, error) {
	return api.Project{ID: id, Subtasks: []api.Subtask{{Key: req.Key, Title: req.Title}}}, nil
}

func (f *fake) MessageSubtask(string, api.MessageSubtask) (api.Project, error) {
	return api.Project{}, nil
}

func (f *fake) ProposePRs(id string, _ api.ProposePRs) (api.Project, error) {
	return api.Project{ID: id}, nil
}

func (f *fake) ChangePlan(id string, _ api.ChangePlan) (api.Project, error) {
	return api.Project{ID: id}, nil
}

func (f *fake) ProjectOf(string) (api.Project, error) {
	return api.Project{}, nil
}

func (f *fake) FindTasks([]string, string) ([]api.FoundTask, error) {
	return nil, nil
}
