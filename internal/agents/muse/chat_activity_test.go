package muse_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
	"github.com/vaibhavkaul/lasagna/internal/api"
)

func activityRecord(kind, payload string) string {
	return activityRecordVersion(kind, payload, 1)
}

func activityRecordVersion(kind, payload string, version int) string {
	return `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"recorded_at":1798336342748328,"payload_type":"` +
		kind + `","payload_schema_version":` + strconv.Itoa(version) + `,"payload":` + payload + `}`
}

func TestMuseActivitiesInRetainedFrame(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	const shell = `{"kind":"user_shell_command","record":{"command_id":"` + id + `","command_text":"SECRET_VALUE"}}`
	const result = `{"kind":"user_shell_result","record":{"command_id":"` + id + `","terminal_state":"failed","duration_ms":93,"exit_code":7,"visible_output":"SECRET_VALUE"}}`
	const startEffect = `{"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"effect-1","task_id":"task-1","call_id":"call-1","tool_name":"bash","input":"SECRET_VALUE"}}`
	const endEffect = `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect-1","task_id":"task-1","call_id":"call-1","outcome":{"kind":"completed","task_completion":{"kind":"terminal","terminal":{"kind":"failed","output":"SECRET_VALUE"}}}}}`
	const endSkill = `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect-2","task_id":"task-2","call_id":"call-2","outcome":{"kind":"completed","task_completion":{"kind":"complete","value":"SECRET_VALUE"}}}}`
	const taskMirror = `{"kind":"task","task_id":"task-1","event":{"kind":"started","task_id":"task-1","span_id":"SECRET_VALUE"}}`
	const at = "2026-12-27T01:52:22.748328Z"
	var children []map[string]string
	for _, record := range []string{
		activityRecord("user_shell.command", shell),
		activityRecord("tool_batch.effect.started", startEffect),
		activityRecord("runtime.session", taskMirror),
		activityRecord("tool_batch.effect.terminal", endEffect),
		activityRecord("user_shell.result", result),
		activityRecord("tool_batch.effect.terminal", endSkill),
	} {
		children = append(children, map[string]string{"record_json": record})
	}
	frame := map[string]any{"retained_frame": "session_permission_transaction", "frame_schema_version": 1, "children": children}
	line, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	got, working := muse.ChatRecord(line)
	want := []api.ChatItem{
		{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{{ID: "user-shell:" + id, At: at, Tool: "Bash", Summary: "Terminal command", Running: true}}},
		{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{{ID: "effect:effect-1", ActivityAlias: "task:task-1", ActivityInputID: "input:call-1", At: at, Tool: "Bash", Running: true}}},
		{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{{ID: "effect:effect-1", ActivityAlias: "task:task-1", ActivityInputID: "input:call-1", At: at, Summary: "Tool failed"}}},
		{Kind: api.ChatTools, At: at, TookMS: 93, Calls: []api.ChatCall{{ID: "user-shell:" + id, At: at, Tool: "Bash", Summary: "Terminal command failed · exit code 7", ExitCode: new(7)}}},
		{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{{ID: "effect:effect-2", ActivityAlias: "task:task-2", ActivityInputID: "input:call-2", At: at, OK: true}}},
	}
	wire, err := json.Marshal(got)
	if err != nil || strings.Contains(string(wire), "SECRET_VALUE") {
		t.Fatal("unsafe activity fields")
	}
	if working != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("activity = %s, want %+v, working = %v", wire, want, working)
	}
}

func TestMuseArtifactPresentationFromToolInputAndCompletion(t *testing.T) {
	const path = "/private/work/brief.html"
	const args = `{"path":"` + path + `","title":"Project brief"}`
	const input = `{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"mcp__lasagna__artifact_present","call_id":"present","args":` + args + `}]}}`
	const terminal = `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect","call_id":"present","tool_name":"mcp__lasagna__artifact_present","arguments":` + args + `,"outcome":{"kind":"completed","task_completion":{"kind":"complete","value":{"isError":false}}}}}`
	for _, tc := range []struct {
		kind, payload string
		ok            bool
	}{
		{"runtime.session", input, false},
		{"tool_batch.effect.terminal", terminal, true},
		{"tool_batch.effect.terminal", strings.Replace(terminal, `"isError":false`, `"isError":true`, 1), false},
	} {
		items, _ := muse.ChatRecord([]byte(activityRecord(tc.kind, tc.payload)))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("%s items = %+v", tc.kind, items)
		}
		call := items[0].Calls[0]
		want := api.PresentArtifact{Path: path, Title: "Project brief"}
		if call.OK != tc.ok || call.Running || call.Presentation == nil || *call.Presentation != want || call.ActivityInputID != "input:present" {
			t.Fatalf("%s call = %+v, presentation = %+v", tc.kind, call, call.Presentation)
		}
		wire, err := json.Marshal(items)
		if err != nil || strings.Contains(string(wire), path) || strings.Contains(string(wire), want.Title) {
			t.Fatalf("private presentation sent to Chat: %s, %v", wire, err)
		}
	}
}

func TestMuseIgnoresUnknownToolRecords(t *testing.T) {
	const valid = `{"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"effect-1","tool_name":"bash"}}`
	const terminal = `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect-1","tool_name":"bash","outcome":{"kind":"completed","task_completion":{"kind":"unknown"}}}}`
	record := activityRecord("tool_batch.effect.started", valid)
	for _, line := range []string{
		strings.Replace(record, `"payload_schema_version":1`, `"payload_schema_version":2`, 1),
		strings.Replace(record, `"kind":"session"`, `"kind":"task"`, 1),
		strings.Replace(record, `"durability":"durable"`, `"durability":"transient"`, 1),
		strings.Replace(record, `"effect_id":"effect-1"`, `"effect_id":""`, 1),
		activityRecord("tool_batch.effect.terminal", terminal),
		activityRecord("tool_batch.effect.terminal", valid),
		strings.Replace(record, `"tool_name":"bash"`, `"tool_name":"subagent_spawn"`, 1),
		strings.Replace(record, `"tool_name":"bash"`, `"tool_name":"subagent_wait"`, 1),
	} {
		if items, working := muse.ChatRecord([]byte(line)); len(items) != 0 || working != nil {
			t.Fatal("unknown tool record produced a chat update")
		}
	}
}

func TestMuseSubagentActivity(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000002"
	const at = "2026-12-27T01:52:22.748328Z"
	for _, tc := range []struct {
		kind, payload string
		version       int
		want          api.ChatCall
	}{
		{
			kind:    "spawn_accepted",
			version: 4,
			payload: `{"agent_path":"main/calculator/1","role":"calculator","objective":"SECRET_VALUE"}`,
			want:    api.ChatCall{Summary: "calculator", Running: true, Agent: &api.ChatAgent{Type: "calculator", Calls: []api.ChatCall{}, Running: true}},
		},
		{
			kind:    "result_ready",
			version: 2,
			payload: `{"error_kind":null,"result_report_outcome":"reported","result":"SECRET_VALUE"}`,
			want:    api.ChatCall{OK: true, Agent: &api.ChatAgent{Calls: []api.ChatCall{}}},
		},
		{
			kind:    "result_ready",
			version: 2,
			payload: `{"error_kind":"failed","result_report_outcome":"reported","result":"SECRET_VALUE"}`,
			want:    api.ChatCall{Agent: &api.ChatAgent{Description: "Failed", Calls: []api.ChatCall{}}},
		},
	} {
		event := `{"kind":"subagent_control","record":{"kind":"` + tc.kind + `","subagent_id":"` + id + `",` + strings.TrimPrefix(tc.payload, "{") + `}`
		kind := "subagent.control." + tc.kind
		got, working := muse.ChatRecord([]byte(activityRecordVersion(kind, event, tc.version)))
		tc.want.At, tc.want.ID, tc.want.Tool = at, "agent:"+id, "Agent"
		want := []api.ChatItem{{Kind: api.ChatTools, At: at, Calls: []api.ChatCall{tc.want}}}
		wire, err := json.Marshal(got)
		if err != nil || strings.Contains(string(wire), "SECRET_VALUE") {
			t.Fatal("unsafe subagent fields")
		}
		if working != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s activity = %s, want %+v, working = %v", tc.kind, wire, want, working)
		}
		if items := muse.ChatLine([]byte(activityRecord(kind, event))); len(items) != 0 {
			t.Errorf("%s accepted unsupported payload version", tc.kind)
		}
	}
}

func TestMuseInterrupted(t *testing.T) {
	items, working := muse.ChatRecord([]byte(activityRecord("runtime.session", `{"kind":"run","event":{"kind":"terminal","terminal":"cancelled","reason":"private detail"}}`)))
	if len(items) != 1 || items[0].Kind != api.ChatNote || items[0].Text != "Turn interrupted" || working == nil || *working {
		t.Fatalf("%+v %v", items, working)
	}
}

func TestMusePublicActivityDetails(t *testing.T) {
	const shellID = "00000000-0000-4000-8000-000000000003"
	for _, tc := range []struct {
		kind, payload, detail, link string
		version                     int
		background                  bool
	}{
		{
			kind:    "user_shell.command",
			payload: `{"kind":"user_shell_command","record":{"command_id":"` + shellID + `","command_text":"printf ready","background":true}}`,
			detail:  "Command\nprintf ready", background: true,
		},
		{
			kind:    "user_shell.result",
			payload: `{"kind":"user_shell_result","record":{"command_id":"` + shellID + `","terminal_state":"completed","exit_code":0,"visible_output":"ready\nAuthorization: Bearer do-not-copy"}}`,
			detail:  "Output\nready",
		},
		{
			kind:    "tool_batch.effect.started",
			payload: `{"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"effect","tool_name":"mcp__local__find","arguments":{"query":"needle","password":"hidden"}}}`,
			detail:  "Parameters\nquery: needle",
		},
		{
			kind:    "tool_batch.effect.terminal",
			payload: `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect","outcome":{"kind":"completed","task_completion":{"kind":"complete","value":{"content":[{"type":"text","text":"Found one match"},{"type":"resource_link","uri":"https://example.org/result"}]}}}}}`,
			detail:  "Result\nFound one match", link: "https://example.org/result",
		},
		{
			kind: "subagent.control.spawn_accepted", version: 4,
			payload: `{"kind":"subagent_control","record":{"kind":"spawn_accepted","subagent_id":"` + shellID + `","role":"reviewer","model":"test-model","objective":"Review the sample files"}}`,
			detail:  "Task\nReview the sample files",
		},
		{
			kind: "subagent.control.result_ready", version: 2,
			payload: `{"kind":"subagent_control","record":{"kind":"result_ready","subagent_id":"` + shellID + `","result_report_outcome":"reported","result":{"summary":"No findings"}}}`,
			detail:  "Final summary\nNo findings",
		},
	} {
		items := muse.ChatLine([]byte(activityRecordVersion(tc.kind, tc.payload, max(tc.version, 1))))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("missing tool activity for %s", tc.kind)
		}
		call := items[0].Calls[0]
		if call.Detail != tc.detail || call.Background != tc.background || (tc.link != "" && (len(call.Links) != 1 || call.Links[0] != tc.link)) {
			t.Fatalf("%s detail = %q, links = %v, background = %t", tc.kind, call.Detail, call.Links, call.Background)
		}
	}
}

func TestMuseBackgroundTaskLifecycle(t *testing.T) {
	for _, tc := range []struct {
		event                   string
		running, background, ok bool
		summary                 string
	}{
		{
			event:   `{"kind":"output","final_result":true,"chunk":"{\"command\":\"sleep 75\",\"execution_state\":\"background_running\",\"session_id\":123,\"model_guidance\":\"internal-only\"}"}`,
			running: true, background: true,
		},
		{
			event:   `{"kind":"output","chunk":"{\"command\":\"sleep 75\",\"terminal_status\":\"cancelled\",\"terminal_reason\":\"internal-only\"}"}`,
			summary: "Command stopped",
		},
		{
			event:      `{"kind":"cancelled","reason":"internal-only"}`,
			background: true, summary: "Command stopped",
		},
		{
			event: `{"kind":"output","chunk":"{\"command\":\"sleep 75\",\"terminal_status\":\"completed\",\"exit_code\":0}"}`,
			ok:    true, summary: "Exit code 0",
		},
	} {
		payload := `{"kind":"task","task_id":"sleep-task","event":` + tc.event + "}"
		items := muse.ChatLine([]byte(activityRecord("runtime.session", payload)))
		if len(items) != 1 || len(items[0].Calls) != 1 {
			t.Fatalf("missing task update for %s", tc.event)
		}
		call := items[0].Calls[0]
		if call.ID != "task:sleep-task" || call.Running != tc.running || call.Background != tc.background ||
			call.OK != tc.ok || call.Summary != tc.summary {
			t.Fatalf("task update = %+v", call)
		}
		if tc.ok && (call.ExitCode == nil || *call.ExitCode != 0) {
			t.Fatalf("completion exit = %v", call.ExitCode)
		}
		wire, err := json.Marshal(items)
		if err != nil || strings.Contains(string(wire), "internal-only") || strings.Contains(string(wire), "session_id") {
			t.Fatal("private task fields escaped into the transcript")
		}
	}
}

func TestMusePresentedVersion(t *testing.T) {
	text, _ := json.Marshal(`{"id":"abc","revision":7,"title":"private"}`)
	payload := `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"p","call_id":"input","tool_name":"mcp__lasagna__artifact_present","outcome":{"kind":"completed","task_completion":{"kind":"complete","value":{"content":[{"type":"text","text":` + string(text) + `}]}}}}}`
	items, _ := muse.ChatRecord([]byte(activityRecord("tool_batch.effect.terminal", payload)))
	if len(items) != 1 || len(items[0].Calls) != 1 {
		t.Fatalf("items = %+v", items)
	}
	got := items[0].Calls[0].PresentedVersion
	if got == nil || *got != (api.ChatArtifact{ID: "abc", Revision: 7}) {
		t.Fatalf("version = %+v", got)
	}
}

func TestMuseArtifactVersionOnSeparateTaskStream(t *testing.T) {
	const data = `{"kind":"task","task_id":"present-task","event":{"kind":"output","final_result":true,"chunk":"{\"id\":\"abc\",\"revision\":2}"}}`
	items := muse.ChatLine([]byte(activityRecord("runtime.session", data)))
	if len(items) != 1 || len(items[0].Calls) != 1 {
		t.Fatalf("missing task result: %+v", items)
	}
	call := items[0].Calls[0]
	if call.ID != "task:present-task" || call.PresentedVersion == nil || call.PresentedVersion.Revision != 2 {
		t.Fatalf("wrong reference: %+v", call)
	}
}
