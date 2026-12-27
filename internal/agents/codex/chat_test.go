package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestTranscriptPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")

	// The UUID encodes Dec 26 UTC, while Codex named the file on Dec 25
	// in the timezone of the isolated TUI.
	const id = "01a2afe3-3a02-7590-b7f2-333eb7bcfe1a"
	const otherID = "01a2afe3-3a02-7590-b7f2-333eb7bcfe1b"
	root := filepath.Join(home, ".codex", "sessions")
	putRollout(t, root, "2026/12/25", "2026-12-25T20-07-14", otherID, otherID)
	if _, err := TranscriptPath(home, id); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing exact ID returned %v", err)
	}
	want := putRollout(t, root, "2026/12/25", "2026-12-25T20-07-14", id, id)
	if got, err := TranscriptPath(home, strings.ToUpper(id)); err != nil || got != want {
		t.Fatalf("TranscriptPath = %q, %v, want %q", got, err, want)
	}

	for _, invalid := range []string{"", "*", "../" + id, id + ".jsonl"} {
		if _, err := TranscriptPath(home, invalid); err == nil {
			t.Errorf("accepted invalid conversation ID %q", invalid)
		}
	}
}

func TestTranscriptPathLegacyAndOverride(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	const otherID = "00000000-0000-4000-8000-000000000002"
	home, override := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", override)
	putRollout(t, filepath.Join(home, ".codex", "sessions"), "2025/02/03", "2025-02-03T00-00-00", id, id)
	root := filepath.Join(override, "sessions")
	path := putRollout(t, root, "2024/01/02", "2024-01-02T00-00-00", id, otherID)
	if _, err := TranscriptPath(home, id); err == nil {
		t.Fatal("accepted a rollout with a different session ID in its metadata")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	want := putRollout(t, root, "2024/01/02", "2024-01-02T00-00-00", id, id)
	if got, err := TranscriptPath(home, id); err != nil || got != want {
		t.Fatalf("TranscriptPath = %q, %v, want %q", got, err, want)
	}

	putRollout(t, root, "2024/01/03", "2024-01-03T00-00-00", id, id)
	if _, err := TranscriptPath(home, id); err == nil {
		t.Fatal("accepted multiple rollouts with the same ID")
	}
}

func putRollout(t *testing.T, root, date, stamp, fileID, metaID string) string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(date))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+stamp+"-"+fileID+".jsonl")
	line := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q}}\n", metaID)
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChatLine(t *testing.T) {
	// These current record shapes came from Codex 0.180.0 talking to a
	// disposable local model fixture and the isolated TUI.
	lines := []string{
		`{"timestamp":"2026-12-26T01:20:42.312Z","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"private instructions"}]}}`,
		`{"timestamp":"2026-12-26T01:20:42.312Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>"}]}}`,
		`{"timestamp":"2026-12-26T01:20:42.312Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"LOCAL MOCK PROMPT"}]}}`,
		`{"timestamp":"2026-12-26T01:20:42.313Z","ordinal":8,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"LOCAL MOCK PROMPT","text_elements":[]}]}}}`,
		`{"timestamp":"2026-12-26T01:20:42.318Z","ordinal":9,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"**Assistant** probe\n\n- One\n- Two"}],"phase":"final_answer"}}}`,
		`{"timestamp":"2026-12-26T01:20:42.319Z","ordinal":10,"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"**Assistant** probe\n\n- One\n- Two"}],"phase":"final_answer"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","content":[{"type":"Text","text":"private reasoning"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","content":[{"type":"Text","text":"tool output"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_started","item":{"type":"AgentMessage","content":[{"type":"Text","text":"draft"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"localImage","path":"/example.png"}]}}}`,
		`{"type":"event_msg","payload":{"type":"agent_reasoning","text":"old reasoning"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"legacy user"}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"legacy assistant"}}`,
		`{"type":"event_msg","payload":`,
	}
	var got []api.ChatItem
	for _, line := range lines {
		got = append(got, ChatLine([]byte(line))...)
	}
	want := []api.ChatItem{
		{Kind: api.ChatUser, At: "2026-12-26T01:20:42.313Z", Text: "LOCAL MOCK PROMPT"},
		{Kind: api.ChatAssistant, At: "2026-12-26T01:20:42.318Z", Markdown: "**Assistant** probe\n\n- One\n- Two"},
		{Kind: api.ChatUser, Text: "legacy user"},
		{Kind: api.ChatAssistant, Markdown: "legacy assistant"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ChatLine decoded %#v, want %#v", got, want)
	}
}

func TestChatReady(t *testing.T) {
	idle := `────────────────────────────────────────────────────────────────────────────────
› Ask Codex to do anything
────────────────────────────────────────────────────────────────────────────────
  probe-model default · /private/tmp/work
  ← for agents · ? for shortcuts
`
	cases := []struct {
		name   string
		screen string
		want   bool
	}{
		{"idle", idle, true},
		{"plan with warnings", strings.Replace(idle, "? for shortcuts", "? for shortcuts     Plan mode (⇧tab to cycle) · ⚠ 1 warning · f2 to view", 1), true},
		{"plan narrow", strings.Replace(idle, "? for shortcuts", "? for shortcuts     Plan mode · ⚠ 2 warnings · f2 to view", 1), true},
		{"idle with warning counter", strings.Replace(idle, "? for shortcuts\n", "? for shortcuts     ⚠ 1 warning · f2 to view\n", 1), true},
		{"idle short footer", strings.Replace(idle, "  probe-model default · /private/tmp/work\n  ← for agents · ? for shortcuts", "  ? for shortcuts", 1), true},
		{"draft", strings.Replace(idle, "Ask Codex to do anything", "Call the user", 1), false},
		{"empty shell", "work $ ", false},
		{"working", "• Working (1s • esc to interrupt)\n\n" + idle, false},
		{"reconnecting", "• Reconnecting... waiting for network (5s • esc to interrupt)\n\n" + idle, false},
		{"trust", "Do you trust the contents of this directory?\n› 1. Yes\n2. No\n", false},
		{"approval", "Would you like to run the following command?\n\n" + idle, false},
		{"overlay after composer", idle + "Esc to cancel\n", false},
		{"cursor busy", strings.Replace(idle, "← for agents · ? for shortcuts", "esc to interrupt", 1), false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := ChatReady(tt.screen); got != tt.want {
				t.Errorf("ChatReady = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestFollowUpWhileWorking(t *testing.T) {
	const rule = "─────────────────────────────────────────────────────────────────"
	const header = "• Working (2m 10s • esc to interrupt)\n  ↳ Tip: Use /vim\n\n"
	const composer = rule + "\n› Ask Codex to do anything\n" + rule + "\n  probe-model default · ~/work · Initial mock\n  ← for agents · ? for shortcuts   ⚠ 1 warning · f2 to view"
	screen := header + composer
	background := strings.Replace(screen, "esc to interrupt)", "esc to interrupt) · 1 background terminal running · /ps to view · /stop to close", 1)
	animated := strings.Replace(background, "• Working", "◦ Working", 1)
	if !MessageReady(animated, 4) || ChatReady(animated) {
		t.Fatal("animated working line rejected follow-up or accepted a command")
	}
	if !MessageReady(background, 4) || ChatReady(background) {
		t.Fatal("background terminal should still allow follow-ups only")
	}
	if !MessageReady(screen, 4) || ChatReady(screen) {
		t.Fatal("expected message-only readiness")
	}
	for _, bad := range []string{
		strings.Replace(screen, "Working", "Reconnecting", 1),
		strings.Replace(screen, "Ask Codex to do anything", "draft", 1),
		strings.Replace(screen, "  ↳ Tip: Use /vim", "Would you like to run this command?", 1),
		screen + "\nEsc to cancel",
	} {
		if MessageReady(bad, 4) {
			t.Fatalf("accepted blocked input %q", bad)
		}
	}
	if MessageReady(screen, 3) || MessageReady(screen, 5) {
		t.Fatal("accepted misplaced cursor")
	}
}
