package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestNativeActivityLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events")
	write := func(text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(text); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	const start = `{"timestamp":"2026-01-02T03:04:05Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"SubAgentActivity","kind":"started","agent_thread_id":"child","agent_path":"/root/sum"}}}` + "\n"
	const end = `{"timestamp":"2026-01-02T03:04:07Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"SubAgentActivity","kind":"completed","agent_thread_id":"child"}}}` + "\n"
	adapter := nativeAdapters["codex"]
	adapter.path = func(string, string) (string, error) { return path, nil }
	var l nativeLog
	read := func(session string) []api.ChatItem {
		t.Helper()
		items, err := l.read(adapter, session)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	write(start)
	initial := read("one")
	if len(initial) != 1 || !initial[0].Calls[0].Running {
		t.Fatalf("initial %+v", initial)
	}
	write(end + end)
	done := read("one")
	if len(done) != 1 || done[0].ID != initial[0].ID || done[0].TookMS != 2000 || done[0].Calls[0].Running || !done[0].Calls[0].OK || done[0].Calls[0].Summary != "sum" {
		t.Fatalf("completion %+v", done)
	}
	if !initial[0].Calls[0].Running || len(l.items) != 1 {
		t.Fatal("mutated sent page or duplicated call")
	}
	if got := read("two"); len(got) != 1 || got[0].ID == done[0].ID || got[0].Calls[0].Running {
		t.Fatalf("replay %+v", got)
	}
	if err := os.WriteFile(path, []byte(start), 0600); err != nil {
		t.Fatal(err)
	}
	if got := read("two"); len(got) != 1 || !got[0].Calls[0].Running {
		t.Fatalf("truncated transcript %+v", got)
	}
}

func TestNativeActivityInterleaved(t *testing.T) {
	var l nativeLog
	event := func(id, tool string, running bool) api.ChatItem {
		return api.ChatItem{Kind: api.ChatTools, ID: "item-" + id, Calls: []api.ChatCall{{ID: id, Tool: tool, Running: running}}}
	}
	l.record(event("a", "Bash", true))
	l.record(event("b", "Read", true))
	l.record(event("b", "", false))
	l.record(event("c", "", false))
	if len(l.items) != 2 || !l.items[0].Calls[0].Running || l.items[1].Calls[0].Running || l.items[1].Calls[0].Tool != "Read" {
		t.Fatalf("%+v", l.items)
	}
}
