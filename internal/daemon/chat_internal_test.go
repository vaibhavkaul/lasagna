package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// A transcript read in pieces, with a line cut off at each read's end,
// reads as the whole of it does.
func TestReadChatInPieces(t *testing.T) {
	data, err := os.ReadFile("../chat/testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{Store: db}
	w, err := db.Insert(api.Work{ID: "w-1", Summary: "x", Folder: dir, Session: "w-1"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "t.jsonl")
	if _, err := db.SetTranscript(w.ID, path); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var all []api.ChatItem
	for off := 0; off < len(data); {
		// Pieces that end mid-line, of every size up to a few lines.
		n := min(len(data)-off, 337+off%911)
		if _, err := f.Write(data[off : off+n]); err != nil {
			t.Fatal(err)
		}
		off += n
		if _, all, _, err = s.readChat(w); err != nil {
			t.Fatal(err)
		}
	}
	want := chat.Parse(bytes.NewReader(data))
	if len(all) != len(want) {
		t.Fatalf("read in pieces: %d items, at once: %d", len(all), len(want))
	}
	for i := range want {
		if all[i].ID != want[i].ID || all[i].Kind != want[i].Kind || len(all[i].Calls) != len(want[i].Calls) {
			t.Fatalf("item %d: %+v, want %+v", i, all[i], want[i])
		}
	}
}

// fakeTmux puts a tmux on PATH whose pane is Claude Code's input box: a
// paste shows as its placeholder until Enter has been pressed more than
// lost times. It returns how many times Enter was pressed.
func fakeTmux(t *testing.T, lost int) func() int {
	t.Helper()
	dir := t.TempDir()
	enters := filepath.Join(dir, "enters")
	script := `#!/bin/sh
case "$*" in
*display-message*) echo "160 50 2 10 1" ;;
*send-keys*Enter*) echo x >> "` + enters + `" ;;
*capture-pane*)
  n=$(cat "` + enters + `" 2>/dev/null | wc -l | tr -d ' ')
  echo "────────────────────────────────────────"
  if [ -f "` + filepath.Join(dir, "pasted") + `" ] && [ "$n" -le ` + string(rune('0'+lost)) + ` ]; then
    echo "❯ [Pasted text #1 +10 lines]"
  else
    echo "❯ "
  fi
  echo "────────────────────────────────────────"
  echo "  ⏸ manual mode on · ? for shortcuts" ;;
*paste-buffer*) touch "` + filepath.Join(dir, "pasted") + `" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		b, _ := os.ReadFile(enters)
		return strings.Count(string(b), "x")
	}
}

// A long message sent to Claude Code 2.1.339 sits in the box as "[Pasted
// text #1 +10 lines]" when its Enter is lost: paste presses Enter again
// until it goes. A Claude Code that takes the first Enter gets one.
func TestPasteSubmitsLongMessage(t *testing.T) {
	old := pasteCheck
	pasteCheck = 10 * time.Millisecond
	t.Cleanup(func() { pasteCheck = old })
	text := strings.Repeat("Retry failed invoice webhooks in billing-service.\n", 11)
	for lost, want := range []int{1, 2} {
		enters := fakeTmux(t, lost)
		s := &Server{Tmux: tmux.Tmux{Socket: "lasagna-fixture-test"}}
		if err := s.paste("%1", text, true); err != nil {
			t.Fatal(err)
		}
		if got := enters(); got != want {
			t.Fatalf("with %d Enter lost, pressed Enter %d times; want %d", lost, got, want)
		}
	}
}
