package muse_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestMuseAdvertisesChat(t *testing.T) {
	want := agents.Capabilities{Chat: true}
	if got := (muse.Driver{}).Info().Capabilities; got != want {
		t.Errorf("capabilities = %+v, want %+v", got, want)
	}
}

func TestTranscriptPath(t *testing.T) {
	const id = "01a2afe4-e485-76c2-8dee-7332e022d4fe"
	const olderID = "f2480b5d-6891-4fea-8efb-a05359daf4e0"
	home, xdg := t.TempDir(), t.TempDir()
	override := filepath.Join(t.TempDir(), "sessions")
	for _, tc := range []struct {
		name, id, data, override, root string
	}{
		{"home", id, "relative-data", "", filepath.Join(home, ".local", "share", "muse", "sessions")},
		{"XDG", id, xdg, filepath.Join(t.TempDir(), "invalid"), filepath.Join(xdg, "muse", "sessions")},
		{"sessions override", id, xdg, override, override},
		{"older UUID", olderID, xdg, override, override},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", tc.data)
			t.Setenv("MUSE_SESSIONS_DIR", tc.override)
			// The UUIDv7 date is December 26 UTC, December 25 locally.
			want := filepath.Join(tc.root, "2026", "12", "25", tc.id, "session.jsonl")
			if err := os.MkdirAll(filepath.Dir(want), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(want, nil, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := muse.TranscriptPath(home, tc.id)
			if err != nil || got != want {
				t.Fatalf("TranscriptPath = %q, %v, want %q", got, err, want)
			}
		})
	}

	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("MUSE_SESSIONS_DIR", "")
	if path, err := muse.TranscriptPath(t.TempDir(), id); path != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing log = %q, %v", path, err)
	}
	for _, invalid := range []string{"", "..", "*", "../" + id, id + "/session.jsonl", id[:8], strings.ToUpper(id)} {
		if path, err := muse.TranscriptPath(home, invalid); path != "" || err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("invalid ID %q resolved to %q, %v", invalid, path, err)
		}
	}
}

func TestChatLineReadsOnlyVisibleEventsFromEchoSession(t *testing.T) {
	file, err := os.Open("testdata/echo-chat.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var got []api.ChatItem
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		got = append(got, muse.ChatLine(scanner.Bytes())...)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	want := []api.ChatItem{
		{Kind: api.ChatUser, At: "2026-12-26T01:09:09.599436Z", Text: "isolated-tui-marker-57046"},
		{Kind: api.ChatAssistant, At: "2026-12-26T01:09:09.719353Z", Markdown: "echo: isolated-tui-marker-57046"},
		{Kind: api.ChatUser, At: "2026-12-26T01:09:09.843816Z", Text: "isolated-msp-marker-57046"},
		{Kind: api.ChatAssistant, At: "2026-12-26T01:09:09.948282Z", Markdown: "echo: isolated-msp-marker-57046"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chat items = %#v, want %#v", got, want)
	}
}

func TestChatLineRetainedFrameAndPrivateEvents(t *testing.T) {
	record := func(event string) string {
		return `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_type":"runtime.session","payload_schema_version":1,"payload":{"kind":"run","event":` + event + `}}`
	}
	children := []map[string]string{
		{"record_json": record(`{"kind":"started","prompt":"**a public prompt**"}`)},
		{"record_json": record(`{"kind":"reasoning_committed","text":"hidden reasoning"}`)},
		{"record_json": record(`{"kind":"text_delta","text":"partial"}`)},
		{"record_json": record(`{"kind":"assistant_message_committed","phase":"analysis","text":"hidden assistant reasoning"}`)},
		{"record_json": record(`{"kind":"assistant_message_committed","phase":"commentary","text":"public commentary"}`)},
		{"record_json": record(`{"kind":"assistant_message_committed","phase":"final_answer","text":"## Public answer"}`)},
		{"record_json": record(`{"kind":"tool_result","text":"private tool output"}`)},
	}
	if items, working := muse.ChatRecord([]byte(record(`{"kind":"started"}`))); len(items) != 0 || working == nil || !*working {
		t.Fatalf("start without a visible prompt: %#v, %v", items, working)
	}
	if items, working := muse.ChatRecord([]byte(record(`{"kind":"terminal"}`))); len(items) != 0 || working == nil || *working {
		t.Fatalf("terminal record: %#v, %v", items, working)
	}
	frame := map[string]any{"retained_frame": "session_permission_transaction", "frame_schema_version": 1, "children": children}
	line, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	want := []api.ChatItem{
		{Kind: api.ChatUser, Text: "**a public prompt**"},
		{Kind: api.ChatAssistant, Markdown: "public commentary"},
		{Kind: api.ChatAssistant, Markdown: "## Public answer"},
	}
	if got, working := muse.ChatRecord(line); !reflect.DeepEqual(got, want) || working == nil || !*working {
		t.Fatalf("chat items = %#v, want %#v, working = %v", got, want, working)
	}
	if got, working := muse.ChatRecord(line[:len(line)-1]); len(got) != 0 || working != nil {
		t.Errorf("partial frame returned items or status: %#v, %v", got, working)
	}
	frame["children"] = append(children, map[string]string{"record_json": record(`{"kind":"terminal"}`)})
	line, err = json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if got, working := muse.ChatRecord(line); !reflect.DeepEqual(got, want) || working == nil || *working {
		t.Fatalf("finished frame items = %#v, want %#v, working = %v", got, want, working)
	}
}

func TestChatReady(t *testing.T) {
	const idle = `
❯ synthetic-first

◆ echo: synthetic-first

── Voice input (⌥ + v to start) ─────────────────────────
❯
─────────────────────────────────────────────────────────
  echo · empty · /tmp/work · Auto-review


`
	for _, tc := range []struct {
		name, screen string
		want         bool
	}{
		{"idle", idle, true},
		{"voice inactive without hint", strings.Replace(idle, "── Voice input (⌥ + v to start) ", "──", 1), true},
		{"working", strings.Replace(idle, "◆ echo: synthetic-first", "◆ Working (esc to interrupt)", 1), false},
		{"checking", strings.Replace(idle, "◆ echo: synthetic-first", "◆ Double checking (5s · esc to interrupt)\n└ Checking that the task is finished · send a message to skip", 1), false},
		{"draft", strings.Replace(idle, "\n❯\n", "\n❯ synthetic-draft\n", 1), false},
		{"multiline draft", strings.Replace(idle, "\n❯\n", "\n❯ \n  draft on a later line\n", 1), false},
		{"slash menu", strings.Replace(idle, "\n❯\n", "\n❯ /\n", 1), false},
		{"recording", strings.Replace(idle, "Voice input (⌥ + v to start)", "Recording (⌥ + v to finish)", 1), false},
		{"side chat", strings.Replace(idle, "Voice input (⌥ + v to start)", "Side Chat", 1), false},
		{"confirmation", idle + "Press Enter to confirm\n", false},
		{"trust", "Do you trust this workspace?\n 1. Trust and continue\n 2. Quit\n", false},
		{"bare glyph", "❯\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := muse.ChatReady(tc.screen); got != tc.want {
				t.Errorf("ChatReady = %v, want %v for %q", got, tc.want, tc.screen)
			}
		})
	}
}

func TestRemoteMuseCollapsedOutput(t *testing.T) {
	const idle = "\x1b[2m\x1b[38;5;236m── \x1b[0m\x1b[38;5;239mctrl+o to expand\x1b[2m\x1b[38;5;236m ──────────\n" +
		"\x1b[0m\x1b[38;5;214m❯ \x1b[39m\n\x1b[2m\x1b[38;5;236m──────────────────────────────\n" +
		"\x1b[0m\x1b[38;5;63mmuse-wonder-1.0 · max · ~/work · YOLO\x1b[39m\n"
	if !muse.ChatReadyANSI(idle) {
		t.Fatal("empty composer with collapsed tool output should accept a message")
	}
	for _, screen := range []string{
		strings.Replace(idle, "❯ ", "❯ draft", 1),
		strings.Replace(idle, "ctrl+o to expand", "press enter to confirm", 1),
		"Working (esc to interrupt)\n" + idle,
	} {
		if muse.ChatReadyANSI(screen) {
			t.Fatal("unsafe composer accepted")
		}
	}
}

func TestMuseTaskDockComposer(t *testing.T) {
	const base = `── Voice input (⌥ + v to start) · ctrl+o to expand ──────────
❯
─────────────────────
main · ↓ to select
└ ◆ Background test  running                 12s
  muse-wonder-1.0 · high · /tmp/work · Auto-review`
	for _, screen := range []string{base, strings.ReplaceAll(base, "◆", "◈"), strings.ReplaceAll(base, "◆", "◇"), strings.ReplaceAll(base, "12s", "1m 02s")} {
		if name, selected := muse.TaskDock(screen); name != "Background test" || selected || !muse.ChatReadyANSI(screen) {
			t.Fatal("missed the idle main composer", screen)
		}
	}
	for _, bad := range []string{strings.ReplaceAll(base, "❯", "❯ unsent draft"), strings.ReplaceAll(base, "↓ to select", "Enter to view · x to stop"), strings.ReplaceAll(base, "main ·", "other ·"), "◆ Thinking (3s · esc to interrupt)\n" + base} {
		if muse.ChatReadyANSI(bad) {
			t.Fatal("would send to the wrong input", bad)
		}
	}
	if _, selected := muse.TaskDock(strings.ReplaceAll(base, "↓ to select", "Enter to view · x to stop")); !selected {
		t.Fatal("missed selected task")
	}
}
