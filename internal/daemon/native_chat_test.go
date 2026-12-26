package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// The native chat does not choose a transcript by recency. Only a hook
// from this launch can bind it, and a new session must drop the old tail.
func TestNativeChatLifecycle(t *testing.T) {
	c, _, s := startServer(t)
	stubLeads(t, s.StateDir)
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	w, err := c.Create(api.CreateWork{Agent: "codex"})
	if err != nil || !w.NativeChat {
		t.Fatal(w, err)
	}
	launch, _ := readLaunch(t, w, "")
	day := filepath.Join(root, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(day, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "01234567-89ab-4def-8000-000000000001"
	const other = "01234567-89ab-4def-8000-000000000002"
	file := func(sid string) string { return filepath.Join(day, "rollout-2026-01-01T11-22-33-"+sid+".jsonl") }
	appendTo := func(sid, data string) {
		t.Helper()
		f, err := os.OpenFile(file(sid), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(data); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range []string{id, other} {
		appendTo(sid, `{"type":"session_meta","payload":{"id":"`+sid+`"}}`+"\n")
	}
	const prompt = `{"type":"event_msg","payload":{"type":"user_message","message":"Hello"}}`
	const reply = `{"type":"event_msg","payload":{"type":"agent_message","message":"**Hi**"}}`
	appendTo(id, prompt+"\n"+reply)
	appendTo(other, strings.Replace(prompt, "Hello", "Different", 1)+"\n")
	get := func(after string, n int) api.ChatPage {
		t.Helper()
		p, err := c.Chat(w.ID, after, n)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := get("", 10); len(p.Items) != 0 {
		t.Fatal("unbound conversation leaked", p)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan api.Event, 32)
	go func() { _ = c.ChatEvents(ctx, func(ev api.Event) { events <- ev }) }()
	next := func(kind string) api.Event {
		t.Helper()
		timeout := time.After(4 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.Type == kind {
					return ev
				}
			case <-timeout:
				t.Fatal("no event", kind)
			}
		}
	}
	next("snapshot")
	if err := c.Hook(api.Hook{Work: w.ID, LaunchID: launch, Event: "agent-codex", Payload: map[string]any{"session_id": id}}); err != nil {
		t.Fatal(err)
	}
	if ev := next("updated"); ev.Work == nil || ev.Work.AgentSessionID != id || !ev.Work.NativeChat {
		t.Fatal(ev)
	}
	p := get("", 10)
	if len(p.Items) != 1 || p.Items[0].Text != "Hello" {
		t.Fatal(p)
	}
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 1 || ev.Items[0].ID != p.Items[0].ID {
		t.Fatal(ev)
	}
	// Losing the tmux agent option must not stop live transcript delivery.
	if _, err := s.Tmux.Run("set-option", "-u", "-t", "="+w.Session+":", "@lasagna_agent"); err != nil {
		t.Fatal(err)
	}
	appendTo(id, "\n")
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 1 || ev.Items[0].Markdown != "**Hi**" {
		t.Fatal(ev)
	}
	last := get("", 1)
	if len(last.Items) != 1 || last.Items[0].Markdown != "**Hi**" || last.Cursor == "" {
		t.Fatal(last)
	}
	if first := get(last.Cursor, 1); len(first.Items) != 1 || first.Items[0].ID != p.Items[0].ID {
		t.Fatal(first)
	}
	if p := get("", 10); len(p.Items) != 2 {
		t.Fatal("re-reading duplicated items", p)
	}
	if err := s.Store.SetAgentSessionID(w.ID, other); err != nil {
		t.Fatal(err)
	}
	if p := get("", 10); len(p.Items) != 1 || p.Items[0].Text != "Different" {
		t.Fatal(p)
	}
	// The stub has no ready composer. An explicit Chat request must not
	// paste into the terminal or enqueue a Claude delivery in this case.
	leadRequest(t, c, "POST", "/works/"+w.ID+"/send", `{"enter":true,"native_chat":true,"text":"do not type"}`, 409)
	if reason := leadRequest(t, c, "POST", "/works/"+w.ID+"/send", `{"enter":true,"native_chat":true,"text":"do not type","agent_session_id":"stale"}`, 409); !strings.Contains(string(reason), "conversation changed") {
		t.Fatal(string(reason))
	}
	if p, err := s.Tmux.Run("capture-pane", "-p", "-t", "="+w.Session+":"); err != nil || strings.Contains(p, "do not type") {
		t.Fatal(p, err)
	}
}
