package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

func TestNativeTranscriptLongPartialAndRotated(t *testing.T) {
	const private = "private-fixture-marker"
	const commentary = "Working on it"
	const replacement = "Replacement transcript"
	const prompt = "Check **this**: café 漢字 👩🏽‍💻"
	reply := "| Column | Value |\n| --- | --- |\n| 字 | 👩🏽‍💻 |\n\n> A quote\n\n```go\nfmt.Println(\"ok\")\n```\n"
	long := reply + strings.Repeat("é漢👩🏽‍💻", api.MaxChatItem/8)

	for _, agent := range []string{"codex", "muse"} {
		t.Run(agent, func(t *testing.T) {
			encode := func(v any) string {
				t.Helper()
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			promptLine := func(message string) string {
				if agent == "codex" {
					return `{"type":"event_msg","payload":{"type":"user_message","message":` + encode(message) + "}}"
				}
				return `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"started","prompt":` + encode(message) + "}}}"
			}
			replyLine := func(message, phase string) string {
				if agent == "codex" {
					return `{"type":"event_msg","payload":{"type":"agent_message","message":` + encode(message) + `,"phase":` + encode(phase) + "}}"
				}
				return `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_message_committed","text":` + encode(message) + `,"phase":` + encode(phase) + "}}}"
			}
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			write := func(path, value string, appendMode bool) {
				t.Helper()
				flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
				if appendMode {
					flag = os.O_WRONLY | os.O_APPEND
				}
				f, err := os.OpenFile(path, flag, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.WriteString(value)
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
			a := nativeAdapters[agent]
			a.path = func(string, string) (string, error) { return path, nil }
			var log nativeLog
			read := func() []api.ChatItem {
				t.Helper()
				items, err := log.read(a, "session")
				if err != nil {
					t.Fatal(err)
				}
				return items
			}

			// Split the unfinished record mid-rune to exercise byte offsets
			// as well as the newline boundary.
			line := replyLine(long, "final_answer")
			cut := strings.Index(line, "é") + 1
			write(path, promptLine(prompt)+"\n"+replyLine(private, "private")+"\n"+replyLine(commentary, "commentary")+"\n"+line[:cut], false)
			if got := read(); len(got) != 2 || got[0].Text != prompt || got[1].Markdown != commentary {
				t.Fatal("initial replay did not preserve the public prompt and commentary")
			}
			if got := read(); len(got) != 0 {
				t.Fatal("unchanged partial record was emitted")
			}
			write(path, line[cut:]+"\n"+replyLine("After the long record", "commentary")+"\n", true)
			got := read()
			if len(got) != 2 || got[1].Markdown != "After the long record" {
				t.Fatal("reader did not recover the partial record and the next record")
			}
			item := got[0]
			if !item.Truncated || !utf8.ValidString(item.Markdown) || !strings.HasPrefix(item.Markdown, reply) || len(encode(item)) > api.MaxChatItem {
				t.Fatal("long Markdown did not retain valid UTF-8 and its complete opening")
			}

			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			write(path, strings.Replace(string(before), "After the long record", "Below the long record", 1), false)
			mtime := original.ModTime().Add(time.Second)
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			if got := read(); len(got) != 4 || got[3].Markdown != "Below the long record" || len(log.items) != 4 || !log.replaced {
				t.Fatal("same-length in-place rewrite did not rebuild transcript history")
			}

			next := path + ".new"
			write(next, replyLine(replacement, "final_answer")+"\n", false)
			if err := os.Rename(next, path); err != nil {
				t.Fatal(err)
			}
			if got := read(); len(got) != 1 || got[0].Markdown != replacement || len(log.items) != 1 {
				t.Fatal("rotation did not rebuild transcript history")
			}
		})
	}
}

func TestNativeParallelFailureAndChildCancellation(t *testing.T) {
	codex := func(kind, fields string) string {
		return `{"type":"event_msg","payload":{"type":"` + kind + `",` + fields + "}}"
	}
	muse := func(kind, version, fields string) string {
		return `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":` +
			version + `,"payload_type":"` + kind + `","payload":{` + fields + "}}"
	}
	const childID = "01234567-89ab-4def-8000-000000000001"
	for _, fixture := range []struct {
		agent                                                string
		readStart, shellStart, childStart                    string
		shellFailure, childFailure, readDone, duplicateStart string
		shellSummary, childStatus                            string
	}{
		{
			agent:          "codex",
			readStart:      codex("exec_command_begin", `"call_id":"read","parsed_cmd":[{"type":"read","path":"a.txt"}]`),
			shellStart:     codex("exec_command_begin", `"call_id":"shell","command":["private-command"]`),
			childStart:     codex("item_completed", `"item":{"type":"SubAgentActivity","id":"start","kind":"started","agent_thread_id":"child","agent_path":"/root/reviewer","model":"test-model","task":"private-task"}`),
			shellFailure:   codex("exec_command_end", `"call_id":"shell","status":"failed","exit_code":7,"duration":{"secs":1,"nanos":500000000},"aggregated_output":"private-output"`),
			childFailure:   codex("item_completed", `"item":{"type":"SubAgentActivity","id":"end","kind":"interrupted","agent_thread_id":"child","result":"private-result"}`),
			readDone:       codex("exec_command_end", `"call_id":"read","parsed_cmd":[{"type":"read","path":"a.txt"}],"status":"completed","exit_code":0`),
			duplicateStart: codex("exec_command_begin", `"call_id":"shell","command":["private-command"]`),
			shellSummary:   "Exit code 7",
			childStatus:    "Interrupted",
		},
		{
			agent:          "muse",
			readStart:      muse("tool_batch.effect.started", "1", `"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"read","tool_name":"read","arguments":{"path":"private-path"}}`),
			shellStart:     muse("tool_batch.effect.started", "1", `"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"shell","tool_name":"bash","arguments":{"command":"private-command"}}`),
			childStart:     muse("subagent.control.spawn_accepted", "4", `"kind":"subagent_control","record":{"kind":"spawn_accepted","subagent_id":"`+childID+`","role":"reviewer","task":"private-task"}`),
			shellFailure:   muse("tool_batch.effect.terminal", "1", `"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"shell","outcome":{"kind":"failed","output":"private-output"}}`),
			childFailure:   muse("subagent.control.result_ready", "2", `"kind":"subagent_control","record":{"kind":"result_ready","subagent_id":"`+childID+`","error_kind":"cancelled","result":"private-result"}`),
			readDone:       muse("tool_batch.effect.terminal", "1", `"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"read","outcome":{"kind":"completed","task_completion":{"kind":"complete"}}}`),
			duplicateStart: muse("tool_batch.effect.started", "1", `"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"shell","tool_name":"bash"}`),
			shellSummary:   "Tool failed",
			childStatus:    "Failed",
		},
	} {
		t.Run(fixture.agent, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			lines := func(records ...string) []byte {
				return []byte(strings.Join(records, "\n") + "\n")
			}
			starts := lines(fixture.readStart, fixture.shellStart, fixture.childStart)
			if err := os.WriteFile(path, starts, 0600); err != nil {
				t.Fatal(err)
			}
			a := nativeAdapters[fixture.agent]
			a.path = func(string, string) (string, error) { return path, nil }
			var log nativeLog
			initial, err := log.read(a, "session")
			if err != nil || len(initial) != 3 {
				t.Fatal("parallel starts", len(initial), err)
			}
			for _, row := range initial {
				if !row.Calls[0].Running {
					t.Fatal("tool was not running before its completion")
				}
			}

			if err := os.WriteFile(path, append(starts, lines(fixture.shellFailure, fixture.childFailure, fixture.duplicateStart)...), 0600); err != nil {
				t.Fatal(err)
			}
			updates, err := log.read(a, "session")
			if err != nil || len(updates) != 2 || len(log.items) != 3 {
				t.Fatal("parallel updates", len(updates), err)
			}
			if shell := updates[0].Calls[0]; updates[0].ID != initial[1].ID || shell.OK || shell.Running || shell.Tool != "Bash" || shell.Summary != fixture.shellSummary {
				t.Fatal("shell failure did not update its start")
			}
			if child := updates[1].Calls[0]; updates[1].ID != initial[2].ID || child.OK || child.Running || child.Agent == nil || child.Agent.Running || child.Agent.Type != "reviewer" || child.Agent.Description != fixture.childStatus {
				t.Fatal("child failure did not update its start")
			}
			if !log.items[0].Calls[0].Running || !initial[1].Calls[0].Running || !initial[2].Calls[0].Running {
				t.Fatal("completion changed a sibling or a published start")
			}

			if err := os.WriteFile(path, append(starts, lines(fixture.shellFailure, fixture.childFailure, fixture.duplicateStart, fixture.readDone)...), 0600); err != nil {
				t.Fatal(err)
			}
			updates, err = log.read(a, "session")
			if err != nil || len(updates) != 1 || updates[0].ID != initial[0].ID || updates[0].Calls[0].Tool != "Read" || !updates[0].Calls[0].OK || updates[0].Calls[0].Running {
				t.Fatal("the remaining read did not complete independently", len(updates), err)
			}
			public, err := json.Marshal(log.items)
			if err != nil || strings.Contains(string(public), "private-") {
				t.Fatal("private fixture data escaped into the public transcript", err)
			}
		})
	}
}

func TestNativeActivityBackgroundEnrichment(t *testing.T) {
	var log nativeLog
	const at = "2026-12-27T01:52:22.748328Z"
	start := api.ChatItem{ID: "first", Kind: api.ChatTools, At: at, Calls: []api.ChatCall{{
		ID: "effect:job", ActivityAlias: "task:job", Tool: "Bash", At: at, Running: true, Detail: "Command\nprintf ready",
		Links: []string{"https://example.org/start"},
	}}}
	if pos := log.record(start); pos != 0 {
		t.Fatalf("start position = %d", pos)
	}
	background := api.ChatItem{ID: "second", Kind: api.ChatTools, Calls: []api.ChatCall{{
		ID: "task:job", Running: true, Background: true,
	}}}
	if pos := log.record(background); pos != 0 || !log.items[0].Calls[0].Background || log.items[0].ID != start.ID {
		t.Fatal("background update did not fold into the existing row")
	}
	result := api.ChatItem{ID: "third", Kind: api.ChatTools, At: "2026-12-27T01:52:23.748328Z", Calls: []api.ChatCall{{
		ID: "effect:job", OK: true, Summary: "Exit code 0", Detail: "Output\nready",
		Links: []string{"https://example.org/done", "https://example.org/start"},
	}}}
	if pos := log.record(result); pos != 0 {
		t.Fatalf("completion position = %d", pos)
	}
	got := log.items[0]
	call := got.Calls[0]
	if got.TookMS != 1000 || got.ID != start.ID || !call.Background || call.Running || !call.OK ||
		call.Detail != "Command\nprintf ready\n\nOutput\nready" || len(call.Links) != 2 || start.Calls[0].Background {
		t.Fatalf("folded row = %+v", got)
	}
	if log.record(result) != -1 || log.record(background) != -1 || len(log.items) != 1 {
		t.Fatal("replayed activity changed the completed row")
	}
}

func TestNativeMuseSplitActivityRecords(t *testing.T) {
	const tracker = `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":`
	event := func(kind, payload string) string { return tracker + `"` + kind + `","payload":` + payload + "}\n" }
	input := event("runtime.session", `{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"call_id":"call-1","name":"bash","args":"{\"command\":\"printf ready\"}"}]}}`)
	start := event("tool_batch.effect.started", `{"kind":"tool_batch_effect","record":{"kind":"started","effect_id":"effect-1","task_id":"task-1","call_id":"call-1","tool_name":"bash"}}`)
	terminal := event("tool_batch.effect.terminal", `{"kind":"tool_batch_effect","record":{"kind":"terminal","effect_id":"effect-1","task_id":"task-1","call_id":"call-1","outcome":{"kind":"completed","task_completion":{"kind":"terminal","terminal":{"kind":"completed"}}}}}`)
	result := event("runtime.session", `{"kind":"task","task_id":"task-1","event":{"kind":"output","final_result":true,"chunk":"{\"command\":\"printf ready\",\"terminal_status\":\"completed\",\"exit_code\":0,\"output\":\"ready\\nTOKEN=hidden\"}"}}`)

	path := filepath.Join(t.TempDir(), "muse.jsonl")
	adapter := nativeAdapters["muse"]
	adapter.path = func(string, string) (string, error) { return path, nil }
	var log nativeLog
	if err := os.WriteFile(path, []byte(input+start), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := log.read(adapter, "muse-session")
	if err != nil || len(items) != 1 || items[0].Calls[0].Detail != "Command\nprintf ready" || !items[0].Calls[0].Running {
		t.Fatalf("split tool arguments did not populate one running row: %v, %v", items, err)
	}
	id := items[0].ID

	if err := os.WriteFile(path, []byte(input+start+terminal+result), 0600); err != nil {
		t.Fatal(err)
	}
	items, err = log.read(adapter, "muse-session")
	if err != nil || len(items) != 1 || len(log.items) != 1 || items[0].ID != id {
		t.Fatalf("late output did not update the same row once: %v, %v", items, err)
	}
	call := items[0].Calls[0]
	if !call.OK || call.Running || call.Summary != "Exit code 0" || call.Detail != "Command\nprintf ready\n\nOutput\nready" {
		t.Fatalf("late result = %+v", call)
	}
}

func TestNativeCodexYieldedShellKeepsItsRow(t *testing.T) {
	const runningOutput = `{"type":"response_item","payload":{"type":"custom_tool_call_output","output":[{"type":"input_text","text":"{\"chunk_id\":\"abc123\",\"wall_time_seconds\":0.4,\"session_id\":9234,\"original_token_count\":0,\"output\":\"do not publish from this envelope\"}"}]}}`
	const initial = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"first","command":["sleep","15"],"status":"completed","source":"unified_exec_startup","process_id":"9234","exit_code":0}}}`
	const finish = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"poll","status":"completed","source":"unified_exec_interaction","process_id":"9234","exit_code":0,"aggregated_output":"done"}}}`
	var log nativeLog
	record := func(line, id string) {
		t.Helper()
		items, _ := nativeAdapters["codex"].line([]byte(line), &chat.ContextUsage{})
		if len(items) != 1 {
			t.Fatalf("decoded %d items for %s", len(items), id)
		}
		items[0].ID = id
		if pos := log.record(items[0]); pos != 0 {
			t.Fatalf("record %s at %d", id, pos)
		}
	}
	record(initial, "start")
	if call := log.items[0].Calls[0]; call.Background || call.Running || call.ExitCode == nil || *call.ExitCode != 0 {
		t.Fatalf("quick terminal-shaped event = %+v", call)
	}
	record(runningOutput, "yield")
	if call := log.items[0].Calls[0]; !call.Background || !call.Running || call.OK || call.ExitCode != nil || strings.Contains(call.Detail, "envelope") {
		t.Fatalf("yielded tool = %+v", call)
	}
	if updated := log.settleBackground(); len(updated) != 1 || updated[0] != 0 {
		t.Fatalf("completed turn changes = %v", updated)
	}
	if call := log.items[0].Calls[0]; call.Running || call.OK || call.ExitCode != nil || call.Summary != exitStatusUnavailable {
		t.Fatalf("unobserved exit = %+v", call)
	}
	record(finish, "finish")
	item := log.items[0]
	call := item.Calls[0]
	if len(log.items) != 1 || item.ID != "start" || !call.Background || call.Running || !call.OK ||
		call.ExitCode == nil || *call.ExitCode != 0 || call.Detail != "Command\nsleep 15\n\nOutput\ndone" {
		t.Fatalf("settled background tool = %+v", item)
	}
}
