package codex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestChatActivity(t *testing.T) {
	const at = "2026-12-26T01:20:42.313Z"
	for _, tc := range []struct {
		name, payload string
		took          int64
		want          api.ChatCall
	}{
		{
			name:    "shell start",
			payload: `{"type":"exec_command_begin","call_id":"cmd1","command":["zsh","-c","SECRET_VALUE"],"parsed_cmd":[{"type":"unknown","cmd":"SECRET_VALUE"}]}`,
			want:    api.ChatCall{ID: "exec:cmd1", Tool: "Bash", Running: true},
		},
		{
			name:    "failed read",
			payload: `{"type":"exec_command_end","call_id":"cmd1","parsed_cmd":[{"type":"read","path":"/private/example/note.txt"}],"exit_code":3,"status":"failed","duration":{"secs":1,"nanos":24000000},"stdout":"SECRET_VALUE"}`,
			took:    1024,
			want:    api.ChatCall{ID: "exec:cmd1", Tool: "Read", Path: "note.txt", Summary: "note.txt · Exit code 3", ExitCode: new(3)},
		},
		{
			name:    "completed command item",
			payload: `{"type":"item_completed","started_at_ms":12000,"completed_at_ms":12024,"item":{"type":"CommandExecution","id":"cmd3","status":"completed","exit_code":0,"command":["SECRET_VALUE"],"aggregated_output":"SECRET_VALUE","parsed_cmd":[{"type":"unknown","cmd":"SECRET_VALUE"}],"duration":{"secs":0,"nanos":15000}}}`,
			took:    24,
			want:    api.ChatCall{ID: "exec:cmd3", Tool: "Bash", Summary: "Exit code 0", OK: true, ExitCode: new(0)},
		},
		{
			name:    "successful search",
			payload: `{"type":"exec_command_end","call_id":"cmd2","parsed_cmd":[{"type":"search","path":"docs","query":"SECRET_VALUE"}],"exit_code":0,"status":"completed"}`,
			want:    api.ChatCall{ID: "exec:cmd2", Tool: "Grep", Path: "docs", Summary: "docs · Exit code 0", OK: true, ExitCode: new(0)},
		},
		{
			name:    "successful patch",
			payload: `{"type":"patch_apply_end","call_id":"patch1","success":true,"changes":{"note.txt":{"type":"update","unified_diff":"--- a/note.txt\n+++ b/note.txt\n@@ -1 +1,2 @@\n-SECRET_VALUE\n+new\n++not a header\n"}}}`,
			want:    api.ChatCall{ID: "patch:patch1", Tool: "Edit", Path: "note.txt", Summary: "note.txt", OK: true, Added: 2, Removed: 1},
		},
		{
			name:    "declined patch",
			payload: `{"type":"patch_apply_end","call_id":"patch1","success":false,"status":"declined","changes":{"note.txt":{"type":"add","content":"SECRET_VALUE\n"}}}`,
			want:    api.ChatCall{ID: "patch:patch1", Tool: "Edit", Path: "note.txt", Summary: "note.txt · Declined"},
		},
		{
			name:    "completed file change item",
			payload: `{"type":"item_completed","item":{"type":"FileChange","id":"patch2","changes":{"/private/example/note.txt":{"type":"add","content":"SECRET_VALUE\n"}},"status":"completed","stdout":"SECRET_VALUE","stderr":"SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "patch:patch2", Tool: "Edit", Path: "note.txt", Summary: "note.txt", Added: 1, OK: true},
		},
		{
			name:    "mcp start",
			payload: `{"type":"mcp_tool_call_begin","call_id":"test","invocation":{"server":"local","tool":"example","arguments":{"token":"SECRET_VALUE"}}}`,
			want:    api.ChatCall{ID: "mcp:test", Tool: "mcp__local__example", Running: true},
		},
		{
			name:    "mcp result error",
			payload: `{"type":"mcp_tool_call_end","call_id":"test","invocation":{"server":"local","tool":"example"},"result":{"Ok":{"isError":true,"content":[{"type":"text","text":"SECRET_VALUE"}]}},"duration":{"secs":0,"nanos":42000000}}`,
			took:    42,
			want:    api.ChatCall{ID: "mcp:test", Tool: "mcp__local__example", Summary: "MCP tool failed"},
		},
		{
			name:    "completed MCP item",
			payload: `{"type":"item_completed","item":{"type":"McpToolCall","id":"mcp3","server":"local","tool":"example","arguments":{"token":"SECRET_VALUE"},"status":"completed","result":{"content":[{"type":"text","text":"SECRET_VALUE"}],"_meta":{"token":"SECRET_VALUE"}},"duration":{"secs":0,"nanos":35000000}}}`,
			took:    35,
			want:    api.ChatCall{ID: "mcp:mcp3", Tool: "mcp__local__example", OK: true},
		},
		{
			name:    "failed MCP item",
			payload: `{"type":"item_completed","item":{"type":"McpToolCall","id":"mcp4","server":"local","tool":"example","status":"failed","error":{"message":"SECRET_VALUE"}}}`,
			want:    api.ChatCall{ID: "mcp:mcp4", Tool: "mcp__local__example", Summary: "MCP tool failed"},
		},
		{
			name:    "mcp transport error",
			payload: `{"type":"mcp_tool_call_end","call_id":"test","invocation":{"server":"local","tool":"example"},"result":{"Err":"SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "mcp:test", Tool: "mcp__local__example", Summary: "MCP tool failed"},
		},
		{
			name:    "web lookup",
			payload: `{"type":"web_search_end","call_id":"search1","action":{"type":"open_page","url":"https://example.invalid/?token=SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "web:search1", Tool: "WebFetch", Summary: "Open page", OK: true},
		},
		{
			name:    "subagent begins",
			payload: `{"type":"item_completed","item":{"type":"SubAgentActivity","kind":"started","id":"activity1","agent_thread_id":"thread1","agent_path":"/root/sum","model":"probe-model","prompt":"SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "agent:thread1", Tool: "Agent", Summary: "sum", Running: true, Agent: &api.ChatAgent{Type: "sum", Description: "Model probe-model", Calls: []api.ChatCall{}, Running: true}},
		},
		{
			name:    "same subagent completes",
			payload: `{"type":"item_completed","item":{"type":"SubAgentActivity","kind":"completed","id":"activity2","agent_thread_id":"thread1","agent_path":"/root/sum","message":"SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "agent:thread1", Tool: "Agent", Summary: "sum", OK: true, Agent: &api.ChatAgent{Type: "sum", Calls: []api.ChatCall{}}},
		},
		{
			name:    "generated image",
			payload: `{"type":"item_completed","item":{"type":"ImageGeneration","id":"image-1","status":"completed","saved_path":"/private/work/diagram.png","result":"SECRET_VALUE"}}`,
			want:    api.ChatCall{ID: "artifact:image-1", Tool: "Image generation", Path: "diagram.png", Summary: "diagram.png", ArtifactPath: "/private/work/diagram.png", OK: true},
		},
		{
			name:    "generated image using legacy event",
			payload: `{"type":"image_generation_end","call_id":"image-2","status":"completed","saved_path":"/private/work/diagram.png","result":"SECRET_VALUE"}`,
			want:    api.ChatCall{ID: "artifact:image-2", Tool: "Image generation", Path: "diagram.png", Summary: "diagram.png", ArtifactPath: "/private/work/diagram.png", OK: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := `{"type":"event_msg","timestamp":"` + at + `","payload":` + tc.payload + `}`
			got, working := ChatRecord([]byte(line))
			tc.want.At = at
			want := []api.ChatItem{{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{tc.want}, TookMS: tc.took}}
			wire, err := json.Marshal(got)
			if err != nil || strings.Contains(string(wire), "SECRET_VALUE") || strings.Contains(string(wire), "/private/work/diagram.png") {
				t.Fatal("unsafe activity fields")
			}
			if working != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("activity = %+v, want %+v, working = %v", got, want, working)
			}
		})
	}
}

func TestCodexArtifactPresentationFromCompletedMCPCall(t *testing.T) {
	const destination = "https://example.org/brief"
	for _, payload := range []string{
		`{"type":"item_completed","item":{"type":"McpToolCall","id":"present","server":"lasagna","tool":"artifact_present","arguments":{"url":"` + destination + `","title":"Project brief"},"status":"completed","result":{}}}`,
		`{"type":"mcp_tool_call_end","call_id":"present","invocation":{"server":"lasagna","tool":"artifact_present","arguments":"{\"url\":\"` + destination + `\",\"title\":\"Project brief\"}"},"result":{"Ok":{}}}`,
	} {
		items := ChatLine([]byte(`{"type":"event_msg","payload":` + payload + `}`))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("items = %+v", items)
		}
		call := items[0].Calls[0]
		want := api.PresentArtifact{URL: destination, Title: "Project brief"}
		if !call.OK || call.Running || call.Presentation == nil || *call.Presentation != want {
			t.Fatalf("completed call = %+v, presentation = %+v", call, call.Presentation)
		}
		wire, err := json.Marshal(items)
		if err != nil || strings.Contains(string(wire), destination) || strings.Contains(string(wire), want.Title) {
			t.Fatalf("private presentation sent to Chat: %s, %v", wire, err)
		}
	}
}

func TestChatIgnoresPrivateActivityRecords(t *testing.T) {
	for _, line := range []string{
		`{"type":"response_item","payload":{"type":"function_call_output","output":"SECRET_VALUE"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","phase":"analysis","content":[{"type":"Text","text":"SECRET_VALUE"}]}}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","phase":"analysis","message":"SECRET_VALUE"}}`,
		`{"type":"event_msg","payload":{"type":"exec_command_output_delta","call_id":"cmd1","chunk":"SECRET_VALUE"}}`,
		`{"type":"event_msg","payload":{"type":"exec_command_begin","call_id":"bad\nvalue","command":["SECRET_VALUE"]}}`,
		`{"type":"event_msg","payload":{"type":"mcp_tool_call_end","call_id":"cmd2","result":{"unexpected":"SECRET_VALUE"}}}`,
	} {
		if items, working := ChatRecord([]byte(line)); len(items) != 0 || working != nil {
			t.Fatal("private, malformed or redundant record produced a chat update")
		}
	}
}

func TestChatInterrupted(t *testing.T) {
	items, working := ChatRecord([]byte(`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"private detail"}}`))
	if len(items) != 1 || items[0].Kind != api.ChatNote || items[0].Text != "Turn interrupted" || working == nil || *working {
		t.Fatalf("%+v %v", items, working)
	}
}

func TestCodexActivityDetailsAndNotes(t *testing.T) {
	for _, tc := range []struct {
		event, detail string
		link          string
		background    bool
	}{
		{
			event:  `{"type":"exec_command_end","call_id":"cmd","command":["/bin/zsh","-lc","printf ready"],"exit_code":0,"background":true,"stdout":"ready\nTOKEN=hidden","status":"completed"}`,
			detail: "Command\nprintf ready\n\nOutput\nready", background: true,
		},
		{
			event:  `{"type":"patch_apply_end","call_id":"edit","success":true,"changes":{"src/example.go":{"type":"update","unified_diff":"--- a/src/example.go\n+++ b/src/example.go\n@@ -1 +1 @@\n-old\n+new"}}}`,
			detail: "src/example.go\n-old\n+new",
		},
		{
			event:  `{"type":"item_completed","item":{"type":"McpToolCall","id":"mcp","server":"local","tool":"lookup","arguments":{"query":"the item","token":"hidden"},"status":"completed","result":{"content":[{"type":"text","text":"Found the item"},{"type":"resource_link","uri":"https://example.org/artifact"}]}}}`,
			detail: "Parameters\nquery: the item\n\nResult\nFound the item", link: "https://example.org/artifact",
		},
		{
			event:  `{"type":"item_completed","item":{"type":"WebSearch","id":"web","action":{"type":"search","query":"package docs"},"results":[{"url":"https://example.org/docs","title":"Package Docs"}]}}`,
			detail: "package docs\n\nPackage Docs", link: "https://example.org/docs",
		},
		{
			event:  `{"type":"item_completed","item":{"type":"SubAgentActivity","id":"item","kind":"completed","agent_thread_id":"child","agent_path":"/root/review","summary":"Review finished"}}`,
			detail: "Final summary\nReview finished",
		},
	} {
		items := ChatLine([]byte(`{"type":"event_msg","payload":` + tc.event + "}"))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("missing activity for %s", tc.event)
		}
		call := items[0].Calls[0]
		if call.Detail != tc.detail || call.Background != tc.background || (tc.link != "" && (len(call.Links) != 1 || call.Links[0] != tc.link)) {
			t.Fatalf("details = %q, links = %v, background = %t", call.Detail, call.Links, call.Background)
		}
	}
	for _, tc := range []struct{ event, note string }{
		{`{"type":"plan_update","plan":[{"step":"Verify replay","status":"in_progress"}]}`, "Plan updated\nIn progress · Verify replay"},
		{`{"type":"context_compacted","summary":"hidden"}`, "Context compacted"},
		{`{"type":"warning","message":"hidden"}`, "Codex reported a warning. Open Terminal for details."},
	} {
		items := ChatLine([]byte(`{"type":"event_msg","payload":` + tc.event + "}"))
		if len(items) != 1 || items[0].Kind != api.ChatNote || items[0].Text != tc.note {
			t.Fatalf("note = %+v, want %q", items, tc.note)
		}
	}
}

func TestCodexAsyncInquiryStaysOffChatWire(t *testing.T) {
	items := ChatLine([]byte(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","phase":"commentary","delivery":"async","questions":[{"title":"Choose a format","options":["JSON","CSV"]}]}}}`))
	if len(items) != 1 || len(items[0].Inquiries) != 1 || items[0].Inquiries[0].Title != "Choose a format" {
		t.Fatalf("inquiry = %+v", items)
	}
	wire, err := json.Marshal(items)
	if err != nil || strings.Contains(string(wire), "Choose a format") {
		t.Fatal("inquiry copied to general Chat wire")
	}
}

func TestCodexPresentedVersion(t *testing.T) {
	text, _ := json.Marshal(`{"id":"abc","revision":7,"title":"private"}`)
	result := `{"content":[{"type":"text","text":` + string(text) + `}]}`
	for _, payload := range []string{
		`{"type":"item_completed","item":{"type":"McpToolCall","id":"p","server":"lasagna","tool":"artifact_present","status":"completed","result":` + result + `}}`,
		`{"type":"mcp_tool_call_end","call_id":"p","invocation":{"server":"lasagna","tool":"artifact_present"},"result":{"Ok":` + result + `}}`,
	} {
		items := ChatLine([]byte(`{"type":"event_msg","payload":` + payload + `}`))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("items = %+v", items)
		}
		got := items[0].Calls[0].PresentedVersion
		if got == nil || *got != (api.ChatArtifact{ID: "abc", Revision: 7}) {
			t.Fatalf("version = %+v", got)
		}
	}
}
