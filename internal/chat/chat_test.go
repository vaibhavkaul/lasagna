package chat_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func TestClaudeArtifactPresentationRetainedAfterResult(t *testing.T) {
	const path = "/private/work/brief.html"
	const transcript = `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"tool_use","id":"present","name":"mcp__lasagna__artifact_present","input":{"path":"` + path + `","title":"Project brief"}},{"type":"tool_use","id":"other","name":"mcp__other__artifact_present","input":{"path":"another.html","title":"Ignore"}}]}}
{"type":"user","uuid":"u1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"present","content":"Presented"},{"type":"tool_result","tool_use_id":"other","content":"Finished"}]}}`
	items := chat.Parse(strings.NewReader(transcript))
	if len(items) != 1 || len(items[0].Calls) != 2 {
		t.Fatalf("items = %+v", items)
	}
	call := items[0].Calls[0]
	want := api.PresentArtifact{Path: path, Title: "Project brief"}
	if !call.OK || call.Running || call.Presentation == nil || *call.Presentation != want {
		t.Fatalf("completed call = %+v, presentation = %+v", call, call.Presentation)
	}
	if items[0].Calls[1].Presentation != nil {
		t.Fatal("another server's tool supplied a presentation")
	}
	wire, err := json.Marshal(items)
	if err != nil || bytes.Contains(wire, []byte(path)) || bytes.Contains(wire, []byte(want.Title)) {
		t.Fatalf("private presentation sent to Chat: %s, %v", wire, err)
	}
}

// Each testdata/*.jsonl is a real transcript, trimmed and anonymised, and
// its .golden.json the items it reads as. testdata/*/session.jsonl are
// made-up sessions with their subagents beside them.
func TestParseGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.jsonl")
	more, _ := filepath.Glob("testdata/*/session.jsonl")
	files = append(files, more...)
	if len(files) == 0 {
		t.Fatal("no transcripts in testdata")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			in, err := os.Open(f)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			got, _ := json.MarshalIndent(chat.Parse(in), "", "  ")
			got = append(got, '\n')
			golden := strings.TrimSuffix(f, ".jsonl") + ".golden.json"
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("items differ from %s (go test ./internal/chat -update rewrites it):\n%s", golden, got)
			}
		})
	}
}

// Fed a line at a time, the parser reads what Parse does, and Changed
// gives each new or changed item once.
func TestParserIncremental(t *testing.T) {
	data, err := os.ReadFile("testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	p := chat.NewParser()
	seen := map[string]api.ChatItem{}
	var order []string
	for _, l := range bytes.Split(data, []byte("\n")) {
		p.Line(l)
		for _, it := range p.Changed() {
			if _, ok := seen[it.ID]; !ok {
				order = append(order, it.ID)
			}
			seen[it.ID] = it
		}
	}
	if len(p.Changed()) != 0 {
		t.Fatal("Changed repeated items")
	}
	whole := chat.Parse(bytes.NewReader(data))
	if len(whole) != len(order) {
		t.Fatalf("%d items fed a line at a time, %d at once", len(order), len(whole))
	}
	for i, it := range whole {
		a, _ := json.Marshal(it)
		b, _ := json.Marshal(seen[order[i]])
		if order[i] != it.ID || !bytes.Equal(a, b) {
			t.Fatalf("item %d: %s, then %s", i, b, a)
		}
	}
}

func TestParserSkipsWhatIsntChat(t *testing.T) {
	lines := []string{
		`not json`,
		`{"type":"user","uuid":"u0","timestamp":"2026-12-01T10:00:00Z","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>x</local-command-caveat>"}}`,
		`{"type":"user","uuid":"u1","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"<local-command-stdout>ok</local-command-stdout>"}}`,
		`{"type":"user","uuid":"u2","timestamp":"2026-12-01T10:00:01Z","message":{"role":"user","content":"<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args>opus</command-args>"}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"s1","timestamp":"2026-12-01T10:00:02Z"}`,
		`{"type":"something-new","uuid":"n1","timestamp":"2026-12-01T10:00:03Z"}`,
		`{"type":"user","uuid":"u3","timestamp":"2026-12-01T10:00:04Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-01T10:00:05Z","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"a subagent's words"}]}}`,
	}
	p := chat.NewParser()
	for _, l := range lines {
		p.Line([]byte(l))
	}
	got, _ := json.Marshal(p.Items())
	want := `[{"id":"u2","kind":"user","at":"2026-12-01T10:00:01Z","text":"/model opus"},{"id":"u3","kind":"note","at":"2026-12-01T10:00:04Z","text":"Interrupted"}]`
	if string(got) != want {
		t.Fatalf("items:\n%s\nwant\n%s", got, want)
	}
}

func TestSummary(t *testing.T) {
	long := strings.Repeat("x", 200)
	for _, c := range []struct{ tool, input, want string }{
		{"Bash", `{"command":"gh pr view 21491\n  --json state","description":"Check"}`, "gh pr view 21491 --json state"},
		{"Edit", `{"file_path":"/w/a.go","old_string":"x","new_string":"y"}`, "/w/a.go"},
		{"Write", `{"file_path":"/w/b.go","content":"x"}`, "/w/b.go"},
		{"Read", `{"file_path":"/w/c.go"}`, "/w/c.go"},
		{"Grep", `{"pattern":"func Parse","path":"/w"}`, "func Parse"},
		{"Glob", `{"pattern":"**/*.go"}`, "**/*.go"},
		{"Agent", `{"description":"Read the log","prompt":"long"}`, "Read the log"},
		{"mcp__x__search", `{"query":"failures"}`, "failures"},
		{"Other", `{"b":"second","a":"first"}`, "first"},
		{"Bash", `{"command":"` + long + `"}`, strings.Repeat("x", 119) + "…"},
	} {
		if got := chat.Summary(c.tool, json.RawMessage(c.input)); got != c.want {
			t.Errorf("Summary(%s, %s) = %q, want %q", c.tool, c.input, got, c.want)
		}
	}
}

func TestCapped(t *testing.T) {
	it := chat.Capped(api.ChatItem{ID: "x", Kind: api.ChatAssistant, Markdown: strings.Repeat("é", api.MaxChatItem)})
	b, _ := json.Marshal(it)
	if !it.Truncated || len(b) > api.MaxChatItem || !json.Valid(b) {
		t.Fatalf("capped to %d bytes, truncated %v", len(b), it.Truncated)
	}
	calls := make([]api.ChatCall, 2000)
	for i := range calls {
		calls[i] = api.ChatCall{Tool: "Bash", Summary: strings.Repeat("y", 100)}
	}
	it = chat.Capped(api.ChatItem{ID: "g", Kind: api.ChatTools, Calls: calls})
	b, _ = json.Marshal(it)
	if !it.Truncated || len(b) > api.MaxChatItem || len(it.Calls) == 0 {
		t.Fatalf("group capped to %d bytes, %d calls", len(b), len(it.Calls))
	}
	small := api.ChatItem{ID: "s", Kind: api.ChatUser, Text: "hi"}
	if chat.Capped(small).Truncated {
		t.Fatal("a small item was cut")
	}
}

func TestPage(t *testing.T) {
	var items []api.ChatItem
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		items = append(items, api.ChatItem{ID: id, Kind: api.ChatNote})
	}
	ids := func(p api.ChatPage) string {
		var s []string
		for _, it := range p.Items {
			s = append(s, it.ID)
		}
		return strings.Join(s, "") + "|" + p.Cursor
	}
	for _, c := range []struct {
		after string
		limit int
		want  string
	}{
		{"", 2, "de|d"},
		{"d", 2, "bc|b"},
		{"b", 2, "a|"},
		{"", 200, "abcde|"},
		{"a", 2, "|"},
	} {
		if got := ids(chat.Page(items, c.after, c.limit)); got != c.want {
			t.Errorf("Page(after %q, %d) = %s, want %s", c.after, c.limit, got, c.want)
		}
	}
}

// A file edit's call carries its file and the lines it added and removed,
// from the patch Claude Code kept; a failed edit counts nothing. The model
// is the latest real one.
func TestEditsAndModel(t *testing.T) {
	f, err := os.Open("testdata/edits/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := chat.NewParser()
	data, _ := io.ReadAll(f)
	for _, l := range bytes.SplitAfter(data, []byte("\n")) {
		p.Line(l)
	}
	edits := map[string][2]int{}
	for _, it := range p.Items() {
		for _, c := range it.Calls {
			if c.Path != "" {
				edits[filepath.Base(c.Path)] = [2]int{c.Added, c.Removed}
			}
			if c.At == "" {
				t.Errorf("call %s has no time", c.Tool)
			}
		}
	}
	want := map[string][2]int{"limit.go": {4, 0}, "routes.go": {2, 1}, "README.md": {0, 0}}
	for k, v := range want {
		if edits[k] != v {
			t.Errorf("%s: +%d -%d, want +%d -%d", k, edits[k][0], edits[k][1], v[0], v[1])
		}
	}
	if got := p.Model(); got != "claude-sonnet-5-5" {
		t.Errorf("model %q, want claude-sonnet-5-5", got)
	}
}

// A subagent's own transcript reads as its calls and how long it ran, and
// lands on the Agent call that started it, whichever is read first.
func TestAgents(t *testing.T) {
	agents := chat.NewAgents()
	runs := agents.Read("testdata/edits/session.jsonl")
	run, ok := runs["toolu_e_agent"]
	if !ok {
		t.Fatalf("no run for the Agent call: %v", runs)
	}
	if run.Type != "general-purpose" || run.Description != "Check the search tests" || run.Running {
		t.Errorf("run = %+v", run)
	}
	if len(run.Calls) != 2 || run.Calls[0].Tool != "Grep" || run.Calls[1].Tool != "Bash" || !run.Calls[1].OK {
		t.Errorf("calls = %+v", run.Calls)
	}
	if run.TookMS != 26000 {
		t.Errorf("took %dms, want 26000", run.TookMS)
	}
	if again := agents.Read("testdata/edits/session.jsonl"); len(again) != 0 {
		t.Errorf("nothing changed, but read %v", again)
	}

	data, _ := os.ReadFile("testdata/edits/session.jsonl")
	lines := bytes.SplitAfter(data, []byte("\n"))
	find := func(p *chat.Parser) *api.ChatAgent {
		for _, it := range p.Items() {
			for _, c := range it.Calls {
				if c.Tool == "Agent" {
					return c.Agent
				}
			}
		}
		return nil
	}
	// Told before the call is read.
	early := chat.NewParser()
	early.SetAgent("toolu_e_agent", run)
	for _, l := range lines {
		early.Line(l)
	}
	if a := find(early); a == nil || len(a.Calls) != 2 {
		t.Errorf("told early: agent %+v", a)
	}
	// Told after: the group changes.
	late := chat.NewParser()
	for _, l := range lines {
		late.Line(l)
	}
	late.Changed()
	late.SetAgent("toolu_e_agent", run)
	if ch := late.Changed(); len(ch) != 1 || ch[0].Kind != api.ChatTools {
		t.Errorf("changed after SetAgent: %+v", ch)
	}
	late.SetAgent("toolu_e_agent", run)
	if ch := late.Changed(); len(ch) != 0 {
		t.Errorf("the same run again changed %d items", len(ch))
	}
	if a := find(late); a == nil || a.Description != "Check the search tests" {
		t.Errorf("told late: agent %+v", a)
	}

	// The chat as the daemon serves it, subagent and all: the Mac app's
	// tests decode it.
	got, _ := json.MarshalIndent(late.Items(), "", "  ")
	got = append(got, '\n')
	golden := "testdata/edits/chat.golden.json"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(golden); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("chat differs from %s (go test ./internal/chat -update rewrites it):\n%s", golden, got)
	}
}

// A work started before v0.3.2 had a reminder for its agent after the
// user's first message; the chat shows only the user's words.
func TestOldReminderHidden(t *testing.T) {
	reminder := "Use the lasagna tools (work_get) to see this work's tickets and repos. Keep the work's links complete without being asked: pr_link a PR you push to, sync, fix or merge for it, ticket_link a ticket you work from or change, link_add a doc you read or write for it."
	line := `{"type":"user","uuid":"u1","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"Speed up login\n\n` + reminder + `"}}`
	items := chat.Parse(strings.NewReader(line + "\n"))
	if len(items) != 1 || items[0].Text != "Speed up login" {
		t.Fatalf("items = %+v", items)
	}
}

// Claude Code 2.1.346 keeps a long paste wrapped in <pasted_content>: it's
// still the user's message, not system output.
func TestPastedContentIsTheUsersTurn(t *testing.T) {
	line := `{"type":"user","uuid":"u1","timestamp":"2026-12-14T20:45:17Z","message":{"role":"user","content":"\n\n<pasted_content id=\"4014\">\nBefore this PR opens, here is what your teammates would likely flag.\n\n1. Cap the retries.\n</pasted_content>"}}`
	items := chat.Parse(strings.NewReader(line + "\n"))
	if len(items) != 1 || items[0].Kind != api.ChatUser || !strings.HasPrefix(items[0].Text, "Before this PR opens") || strings.Contains(items[0].Text, "pasted_content") {
		t.Fatalf("items = %+v", items)
	}
}

func TestClaudePresentedVersion(t *testing.T) {
	content, _ := json.Marshal(`{"id":"abc","revision":7,"title":"private"}`)
	transcript := `{"type":"assistant","uuid":"a","message":{"role":"assistant","content":[{"type":"tool_use","id":"p","name":"mcp__lasagna__artifact_present","input":{"path":"brief.html"}}]}}
{"type":"user","uuid":"u","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"p","content":` + string(content) + `}]}}`
	items := chat.Parse(strings.NewReader(transcript))
	if len(items) != 1 || len(items[0].Calls) != 1 {
		t.Fatalf("items = %+v", items)
	}
	got := items[0].Calls[0].PresentedVersion
	if got == nil || *got != (api.ChatArtifact{ID: "abc", Revision: 7}) {
		t.Fatalf("version = %+v", got)
	}
}

// Messages typed while Claude works: shown queued where typed, kept when
// Claude takes them mid-turn (whose attachment then adds nothing), and
// withdrawn when one goes in as a turn of its own (its user line shows it).
// A mid-turn message with no queue line shows from its attachment.
func TestParserQueuedMessages(t *testing.T) {
	const transcript = `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-02T10:00:00Z","content":"rename the export"}
{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-02T10:00:01Z","content":"<task-notification>done</task-notification>"}
{"type":"queue-operation","operation":"dequeue","timestamp":"2026-01-02T10:00:02Z"}
{"type":"user","uuid":"u1","timestamp":"2026-01-02T10:00:02Z","message":{"role":"user","content":"rename the export"}}
{"type":"queue-operation","operation":"enqueue","timestamp":"2026-01-02T10:01:00Z","content":"also update the docs"}
`
	p := chat.NewParser()
	for _, l := range strings.SplitAfter(transcript, "\n") {
		p.Line([]byte(l))
	}
	kinds := func(items []api.ChatItem) (out []string) {
		for _, it := range items {
			out = append(out, it.Kind+":"+it.Queue+":"+it.Text)
		}
		return out
	}
	got := strings.Join(kinds(p.Items()), " | ")
	if want := "withdrawn::rename the export | user::rename the export | user:queued:also update the docs"; got != want {
		t.Fatalf("while queued:\n got %s\nwant %s", got, want)
	}
	const later = `{"type":"queue-operation","operation":"remove","timestamp":"2026-01-02T10:01:05Z","content":"also update the docs","reason":"absorbed_mid_turn","commandUuid":"c1"}
{"type":"attachment","uuid":"a1","timestamp":"2026-01-02T10:01:05Z","attachment":{"type":"queued_command","prompt":"also update the docs","source_uuid":"c1","commandMode":"prompt","origin":{"kind":"human"}}}
{"type":"attachment","uuid":"a2","timestamp":"2026-01-02T10:02:00Z","attachment":{"type":"queued_command","prompt":"and the changelog","source_uuid":"c2","commandMode":"prompt","origin":{"kind":"human"}}}
{"type":"attachment","uuid":"a3","timestamp":"2026-01-02T10:02:01Z","attachment":{"type":"queued_command","prompt":"<task-notification>x</task-notification>","commandMode":"task-notification"}}
`
	for _, l := range strings.SplitAfter(later, "\n") {
		p.Line([]byte(l))
	}
	got = strings.Join(kinds(p.Items()), " | ")
	if want := "withdrawn::rename the export | user::rename the export | user::also update the docs | user::and the changelog"; got != want {
		t.Fatalf("once taken:\n got %s\nwant %s", got, want)
	}
}
