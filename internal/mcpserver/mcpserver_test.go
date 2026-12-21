package mcpserver

import (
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
	w       api.Work
	created []api.NewTicket
	prs     []api.NewPR
	spun    []api.CreateWork
	do      string
	looks   []api.BoxLook
	// pair is the login pairing on the work; asked the questions put to
	// them.
	pair  string
	asked []api.AskPair
}

func (f *fake) AddRepo(string, string) (api.Work, error) { return f.w, nil }

func (f *fake) AgentMove(string, api.AgentMove) (api.AgentMoved, error) {
	return api.AgentMoved{}, nil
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

func (f *fake) OpenPR(_ string, req api.NewPR) (api.OpenedPR, error) {
	f.prs = append(f.prs, req)
	return api.OpenedPR{Repo: req.Repo, URL: "https://g/pr/1"}, nil
}

func (f *fake) Get(string) (api.Work, error) { return f.w, nil }
func (f *fake) Repos() ([]work.RepoRef, error) {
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
func (f *fake) CreateTicket(_ string, req api.NewTicket) (api.NewTicketResult, error) {
	f.created = append(f.created, req)
	if f.do != "" {
		return api.NewTicketResult{Work: f.w, Do: f.do}, nil
	}
	f.w.Tickets = append(f.w.Tickets, api.Ticket{Key: "NEW-9", How: api.TicketCreated, Title: req.Summary})
	return api.NewTicketResult{Work: f.w}, nil
}

func (f *fake) AddLink(_ string, req api.AddLink) (api.Work, error) {
	f.w.Links = append(f.w.Links, api.Link{N: len(f.w.Links) + 1, URL: req.URL, Title: req.Title, Kind: req.Kind, Source: req.Source})
	return f.w, nil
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
	if got := strings.Join(names, ","); !strings.Contains(got, "work_get") || !strings.Contains(got, "ticket_create") || !strings.Contains(got, "pr_create") || !strings.Contains(got, "pr_link") || !strings.Contains(got, "work_create") || len(names) != 18 {
		t.Fatalf("tools = %s", got)
	}
	// The link tools tell the agent to link what it touches without being asked.
	for _, tl := range tools.Tools {
		switch tl.Name {
		case "pr_link", "ticket_link", "link_add":
			if !strings.Contains(tl.Description, "without being asked") || !strings.Contains(tl.Description, "already") {
				t.Fatalf("%s description doesn't ask for unprompted, harmless linking: %q", tl.Name, tl.Description)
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
	out := call(t, cs, "ticket_create", map[string]any{"space": "B2B", "summary": "Safari login", "description": "It hangs"})
	if !strings.Contains(out, `"key": "NEW-9"`) || len(f.created) != 1 || f.created[0].Description != "It hangs" {
		t.Fatalf("ticket_create = %s, created = %+v", out, f.created)
	}
	// Through the Atlassian connector, the approved call says what to do.
	f.do = "Approved: create it now"
	if out := call(t, cs, "ticket_create", map[string]any{"space": "B2B", "summary": "Two"}); out != f.do {
		t.Fatalf("ticket_create via connector = %q", out)
	}
	f.do = ""
	call(t, cs, "link_add", map[string]any{"url": "https://example.com/runbook", "title": "Runbook"})
	if len(f.w.Links) != 1 || f.w.Links[0].Source != api.SourceAgent || f.w.Links[0].Title != "Runbook" {
		t.Fatalf("links after link_add = %+v", f.w.Links)
	}
	if out := call(t, cs, "work_get", nil); !strings.Contains(out, "https://example.com/runbook") {
		t.Fatalf("work_get lacks the link: %s", out)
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
	writes := map[string]bool{"work_create": true, "ticket_create": true, "pr_create": true, "work_move": true}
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

	out = call(t, cs, "pr_create", map[string]any{"repo": "tb", "title": "B2B-1 Fix login", "draft": true})
	if !strings.Contains(out, "https://g/pr/1") || len(f.prs) != 1 || f.prs[0].Repo != "tb" || !f.prs[0].Draft {
		t.Fatalf("pr_create = %s, prs = %+v", out, f.prs)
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
