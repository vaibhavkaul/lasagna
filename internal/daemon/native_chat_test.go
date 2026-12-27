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

// The native chat does not choose a transcript by recency. Without a live
// writer only a matching hook can bind it. New sessions drop the old tail.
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
	const started = `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n"
	const reply = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"**Hi**"}],"phase":"commentary"}}}`
	const completed = `{"type":"event_msg","payload":{"type":"task_complete"}}` + "\n"
	appendTo(id, started+prompt+"\n"+reply)
	appendTo(other, strings.Replace(prompt, "Hello", "Different", 1)+"\n")
	get := func(after string, n int) api.ChatPage {
		t.Helper()
		p, err := c.Chat(w.ID, after, n)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := get("", 10); len(p.Items) != 0 || p.NativeTurn != nil {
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
	working, idle := api.NativeTurn{Session: id, Working: true}, api.NativeTurn{Session: id}
	if len(p.Items) != 1 || p.Items[0].Text != "Hello" || p.NativeTurn == nil || *p.NativeTurn != working {
		t.Fatal(p)
	}
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 1 || ev.Items[0].ID != p.Items[0].ID || ev.NativeTurn == nil || *ev.NativeTurn != working {
		t.Fatal(ev)
	}
	// Losing the tmux agent option must not stop live transcript delivery.
	if _, err := s.Tmux.Run("set-option", "-u", "-t", "="+w.Session+":", "@lasagna_agent"); err != nil {
		t.Fatal(err)
	}
	appendTo(id, "\n")
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 1 || ev.Items[0].Markdown != "**Hi**" || ev.NativeTurn == nil || *ev.NativeTurn != working || ev.NativeReset != nil {
		t.Fatal(ev)
	}
	last := get("", 1)
	if len(last.Items) != 1 || last.Items[0].Markdown != "**Hi**" || last.Cursor == "" {
		t.Fatal(last)
	}
	if first := get(last.Cursor, 1); len(first.Items) != 1 || first.Items[0].ID != p.Items[0].ID || first.NativeTurn == nil || *first.NativeTurn != working {
		t.Fatal(first)
	}
	appendTo(id, completed)
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 0 || ev.NativeTurn == nil || *ev.NativeTurn != idle {
		t.Fatal(ev)
	}
	if p := get("", 10); len(p.Items) != 2 || p.NativeTurn == nil || *p.NativeTurn != idle {
		t.Fatal("re-reading duplicated items", p)
	}
	appendTo(id, started)
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 0 || ev.NativeTurn == nil || *ev.NativeTurn != working {
		t.Fatal(ev)
	}
	if err := s.Store.SetAgentSessionID(w.ID, other); err != nil {
		t.Fatal(err)
	}
	if p := get("", 10); len(p.Items) != 1 || p.Items[0].Text != "Different" || p.NativeTurn != nil {
		t.Fatal(p)
	}
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 1 || ev.NativeTurn != nil {
		t.Fatal(ev)
	}
	appendTo(other, started)
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 0 || ev.NativeTurn == nil || ev.NativeTurn.Session != other || !ev.NativeTurn.Working {
		t.Fatal(ev)
	}
	if err := os.Truncate(file(other), 0); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	if ev := next("chat"); ev.ID != w.ID || len(ev.Items) != 0 || ev.NativeTurn == nil || ev.NativeTurn.Session != other || ev.NativeTurn.Working ||
		ev.NativeReset == nil || ev.NativeReset.Session != other || ev.NativeReset.Cursor != "" {
		t.Fatal(ev)
	}
	if p := get("", 10); len(p.Items) != 0 || p.NativeTurn != nil {
		t.Fatal(p)
	}
	replacement := `{"type":"session_meta","payload":{"id":"` + other + `"}}` + "\n" +
		strings.Repeat(prompt+"\n", 25)
	if err := os.WriteFile(file(other)+".new", []byte(replacement), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file(other)+".new", file(other)); err != nil {
		t.Fatal(err)
	}
	s.Reap()
	ev := next("chat")
	if ev.ID != w.ID || len(ev.Items) != 20 || ev.NativeReset == nil || ev.NativeReset.Session != other || ev.NativeReset.Cursor != ev.Items[0].ID {
		t.Fatal(ev)
	}
	if p := get(ev.NativeReset.Cursor, 20); len(p.Items) != 5 || p.Cursor != "" {
		t.Fatal(p)
	}
	// A burst bigger than one event must include its first item.
	appendTo(other, strings.Replace(prompt, "Hello", "Keep me", 1)+"\n"+strings.Repeat(prompt+"\n", 24))
	s.Reap()
	firstBurst, rest := next("chat"), next("chat")
	if len(firstBurst.Items) != 20 || firstBurst.Items[0].Text != "Keep me" || len(rest.Items) != 5 {
		t.Fatal("lost part of a live burst", firstBurst, rest)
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

func TestNativeChatThroughNode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	const session = "01234567-89ab-4def-8000-000000000001"
	const remoteID = "mini:w-1"
	if _, err := node.Store.Insert(api.Work{ID: "w-1", Agent: "muse", AgentSessionID: session}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "sessions")
	t.Setenv("MUSE_SESSIONS_DIR", root)
	dir := filepath.Join(root, "2026", "01", "01", session)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	record := func(kind string) {
		t.Helper()
		line := `{"schema_version":1,"record_type":"event","durability":"durable","stream":{"kind":"session"},"payload_type":"runtime.session","payload_schema_version":1,"payload":{"kind":"run","event":{"kind":"` + kind + `"}}}` + "\n"
		if _, err := log.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}
	join(t, main, node)
	c := clientOf(main)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	get := func(working bool) {
		t.Helper()
		page, err := c.Chat(remoteID, "", 1)
		if err != nil || len(page.Items) != 0 || page.NativeTurn == nil || *page.NativeTurn != (api.NativeTurn{Session: session, Working: working}) {
			t.Fatalf("native chat page for working=%v = %+v, %v", working, page, err)
		}
	}
	// The node subscribes asynchronously. Keep reading new boundaries
	// until the main receives a completion without any visible chat items.
	for ctx.Err() == nil {
		record("started")
		get(true)
		record("terminal")
		get(false)
		timeout := time.After(150 * time.Millisecond)
	wait:
		for {
			select {
			case ev := <-events:
				if ev.Type == "chat" && ev.ID == remoteID && len(ev.Items) == 0 && ev.NativeTurn != nil && *ev.NativeTurn == (api.NativeTurn{Session: session}) {
					return
				}
			case <-timeout:
				break wait
			case <-ctx.Done():
				break wait
			}
		}
	}
	t.Fatal("no native completion event from the node")
}
