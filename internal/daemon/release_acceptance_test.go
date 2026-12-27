package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

// Real parsers, concurrent files and independent paging. No provider login,
// running terminal or user transcript is needed.
func TestParallelHistoryRecovery(t *testing.T) {
	const turns = 1000
	for n := 0; n < 8; n++ {
		agent := []string{"codex", "muse"}[n%2]
		t.Run(fmt.Sprintf("%s-%d", agent, n), func(t *testing.T) {
			t.Parallel()
			session := fmt.Sprintf("work-%d", n)
			path := filepath.Join(t.TempDir(), "history.jsonl")
			a := nativeAdapters[agent]
			a.path = func(string, string) (string, error) { return path, nil }
			var raw strings.Builder
			for i := 0; i < turns; i++ {
				message := fmt.Sprintf("%s echo %04d 🗽", session, i)
				if agent == "codex" {
					fmt.Fprintf(&raw, `{"type":"event_msg","payload":{"type":"user_message","message":%q}}`+"\n", message)
					fmt.Fprintf(&raw, `{"type":"event_msg","payload":{"type":"agent_message","message":%q,"phase":"final_answer"}}`+"\n", message)
				} else {
					const prefix = `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":"runtime.session","payload":{"kind":"run","event":`
					fmt.Fprintf(&raw, prefix+`{"kind":"started","prompt":%q}}}`+"\n", message)
					fmt.Fprintf(&raw, prefix+`{"kind":"assistant_message_committed","text":%q,"phase":"final_answer"}}}`+"\n", message)
				}
			}
			if err := os.WriteFile(path, []byte(raw.String()), 0600); err != nil {
				t.Fatal(err)
			}
			var log nativeLog
			fresh, err := log.read(a, session)
			if err != nil || len(fresh) != turns*2 {
				t.Fatalf("initial read %d %v", len(fresh), err)
			}
			if next, err := log.read(a, session); err != nil || len(next) != 0 {
				t.Fatalf("replayed %d %v", len(next), err)
			}
			seen := map[string]bool{}
			cursor := ""
			for {
				page := chat.Page(log.items, cursor, 73)
				for _, it := range page.Items {
					if seen[it.ID] || !strings.HasPrefix(it.Text+it.Markdown, session+" ") {
						t.Fatalf("crossed work or repeated item %s", it.ID)
					}
					seen[it.ID] = true
				}
				if page.Cursor == "" {
					break
				}
				cursor = page.Cursor
			}
			if len(seen) != 2*turns {
				t.Fatal("lost messages", len(seen))
			}
		})
	}
}

func TestContextUsageIsLiveState(t *testing.T) {
	const musePrefix = `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":`
	for _, agent := range []string{"codex", "muse"} {
		t.Run(agent, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "context.jsonl")
			a := nativeAdapters[agent]
			a.path = func(string, string) (string, error) { return path, nil }
			var log nativeLog
			var raw strings.Builder
			read := func(line, want string, count int) {
				t.Helper()
				raw.WriteString(line + "\n")
				if err := os.WriteFile(path, []byte(raw.String()), 0600); err != nil {
					t.Fatal(err)
				}
				items, err := log.read(a, "session")
				if err != nil || len(items) != count || log.usage.Status() != want {
					t.Fatalf("status %q, items %+v, err %v", log.usage.Status(), items, err)
				}
			}
			reading := func(n int) string {
				if agent == "codex" {
					return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":258400,"last_token_usage":{"input_tokens":%d}}}}`, n)
				}
				return fmt.Sprintf(musePrefix+`"context.usage","payload":{"kind":"context_usage","record":{"pressure":"warning","used_tokens":%d,"window_tokens":258400}}}`, n)
			}
			read(reading(64600), "Context · 25% used", 0)
			for _, n := range []int{238624, 239341, 240164, 240483, 240617} {
				read(reading(n), fmt.Sprintf("Context · %d%% used (%d of 258400 tokens)", n*100/258400, n), 0)
			}
			compact := `{"type":"event_msg","payload":{"type":"context_compacted"}}`
			if agent == "muse" {
				compact = musePrefix + `"context.compaction.installed","payload":{}}`
			}
			read(compact, "", 1)
			if agent == "muse" {
				read(fmt.Sprintf(`{"retained_frame":"transaction","frame_schema_version":1,"children":[{"record_json":%q},{"record_json":%q}]}`, reading(238624), reading(64600)), "Context · 25% used", 0)
			}
			items, err := new(nativeLog).read(a, "session")
			if err != nil || len(items) != 1 || items[0].Text != "Context compacted" {
				t.Fatalf("replay %+v, err %v", items, err)
			}
		})
	}
}

func TestPrivateFailures(t *testing.T) {
	for _, tc := range []struct{ agent, raw, want string }{
		{"codex", `{"type":"event_msg","payload":{"type":"error","message":"rate_limit private-marker"}}`, "usage limit"},
		{"muse", `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_schema_version":1,"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"terminal","terminal":"failed","message":"token expired private-marker"}}}`, "Sign in"},
	} {
		got, busy := nativeAdapters[tc.agent].line([]byte(tc.raw), &chat.ContextUsage{})
		if len(got) != 1 || got[0].Kind != api.ChatNote || !strings.Contains(got[0].Text, tc.want) || strings.Contains(got[0].Text, "private-marker") || busy == nil || *busy {
			t.Fatal("unsafe failure", tc.agent, got)
		}
	}
}

func TestConnectionResetAfterHello(t *testing.T) {
	s := &Server{}
	if s.setRemote(false, "dial failed") || s.setRemote(true, "") || !s.setRemote(false, "") || s.setRemote(false, "retry failed") {
		t.Fatal("only a completed connection should reset the retry delay")
	}
}
