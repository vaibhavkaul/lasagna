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
