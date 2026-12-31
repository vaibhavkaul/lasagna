package daemon_test

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/hook"
)

// transcript writes the first n lines of a real (anonymised) transcript
// from internal/chat/testdata into a file, and returns its path and the
// rest of its lines.
func transcript(t *testing.T, n int) (string, []byte) {
	t.Helper()
	data, err := os.ReadFile("../chat/testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, bytes.Join(lines[:n], nil), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, bytes.Join(lines[n:], nil)
}

// nextEvent waits for an event that passes ok.
func nextEvent(t *testing.T, ctx context.Context, events <-chan api.Event, what string, ok func(api.Event) bool) api.Event {
	t.Helper()
	for {
		select {
		case ev := <-events:
			if ok(ev) {
				return ev
			}
		case <-ctx.Done():
			t.Fatalf("no event: %s", what)
		}
	}
}

// listen subscribes to the daemon's events, with works' chat and prompt
// events as the Mac app asks for them.
func listen(t *testing.T, ctx context.Context, c *client.Client) <-chan api.Event {
	t.Helper()
	events := make(chan api.Event, 256)
	go func() { _ = c.ChatEvents(ctx, func(ev api.Event) { events <- ev }) }()
	if ev := <-events; ev.Type != "snapshot" {
		t.Fatalf("first event = %+v", ev)
	}
	return events
}

// A hook names the agent's transcript; the daemon reads it and tells the
// clients its new items, then only what was added since.
func TestChatEventOnHook(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "chat", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	// A client that didn't ask for chat events, as the web UI.
	plain := make(chan api.Event, 256)
	go func() { _ = c.Events(ctx, func(ev api.Event) { plain <- ev }) }()
	if ev := <-plain; ev.Type != "snapshot" {
		t.Fatalf("first event = %+v", ev)
	}
	path, rest := transcript(t, 40)
	payload := func(event string) *strings.Reader {
		return strings.NewReader(`{"hook_event_name":"` + event + `","transcript_path":"` + path + `"}`)
	}
	if err := hook.Send(ctx, sock, w.ID, "Stop", payload("Stop")); err != nil {
		t.Fatal(err)
	}
	isChat := func(ev api.Event) bool { return ev.Type == "chat" && ev.ID == w.ID }
	first := nextEvent(t, ctx, events, "chat after Stop", isChat)
	if len(first.Items) == 0 || first.Items[0].Kind != api.ChatUser {
		t.Fatalf("first chat event = %+v", first.Items)
	}
	page, err := c.Chat(w.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != len(first.Items) || page.Cursor != "" {
		t.Fatalf("chat = %d items (cursor %q), event had %d", len(page.Items), page.Cursor, len(first.Items))
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(rest); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := hook.Send(ctx, sock, w.ID, "PostToolUse", payload("PostToolUse")); err != nil {
		t.Fatal(err)
	}
	next := nextEvent(t, ctx, events, "chat after PostToolUse", isChat)
	known := map[string]bool{}
	for _, it := range page.Items {
		known[it.ID] = true
	}
	news := 0
	for _, it := range next.Items {
		if !known[it.ID] {
			news++
		}
	}
	if news == 0 || len(next.Items) >= len(page.Items)+news+2 {
		t.Fatalf("second chat event: %d items, %d new", len(next.Items), news)
	}

	for len(plain) > 0 {
		if ev := <-plain; ev.Type == "chat" || ev.Type == "prompt" {
			t.Fatalf("a client that didn't ask got a %s event", ev.Type)
		}
	}

	// Paging back from the newest items reaches the first.
	all, _ := c.Chat(w.ID, "", 1000)
	got, after := []api.ChatItem{}, ""
	for {
		p, err := c.Chat(w.ID, after, 5)
		if err != nil {
			t.Fatal(err)
		}
		got = append(p.Items, got...)
		if p.Cursor == "" {
			break
		}
		after = p.Cursor
	}
	if len(got) != len(all.Items) || got[0].ID != all.Items[0].ID {
		t.Fatalf("paged %d items, all is %d", len(got), len(all.Items))
	}
	if _, err := c.Chat("w-none", "", 0); err == nil {
		t.Fatal("chat of an unknown work")
	}
}

// A work on a joined machine: its chat events reach the main's clients
// under the main's id for it, and its chat is read through the main.
func TestChatThroughNode(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	nodeDir := t.TempDir()
	node := nodeDaemon(t, nodeDir, "", nil)
	if _, err := node.Store.Insert(api.Work{ID: "w-1", Summary: "far away", Folder: nodeDir, Session: "w-1", Status: api.StatusWorking}); err != nil {
		t.Fatal(err)
	}
	join(t, main, node)
	c := clientOf(main)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	// The main asks the node for its works' chat once it has joined; until
	// that arrives the node sends none. Each try adds lines and says so.
	path, rest := transcript(t, 10)
	lines := bytes.SplitAfter(rest, []byte("\n"))
	var ev api.Event
	for try := 0; ev.Type == "" && try < len(lines); try++ {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(lines[try])
		f.Close()
		if err := node.Hook(api.Hook{Work: "w-1", Event: "Stop", Payload: map[string]any{"transcript_path": path}}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-events:
			if got.Type == "chat" {
				ev = got
			}
		case <-time.After(300 * time.Millisecond):
		}
	}
	if ev.ID != "mini:w-1" || len(ev.Items) == 0 {
		t.Fatalf("chat event on the main = %+v", ev)
	}
	page, err := c.Chat("mini:w-1", "", 0)
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("chat through the main: %+v %v", page, err)
	}
	if p, err := c.Prompt("mini:w-1"); err != nil || p.Kind != "" {
		t.Fatalf("prompt of a work with no agent: %+v %v", p, err)
	}
}

// The agent's screen shows a permission dialog: clients read it, hear of it
// when the work starts asking, and answer it. An answer for a dialog that
// isn't the one on screen presses nothing.
func TestPromptAnswer(t *testing.T) {
	c, sock := start(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "pressed")
	fixture, err := filepath.Abs("../chat/testdata/screens/permission-bash.txt")
	if err != nil {
		t.Fatal(err)
	}
	// An agent that shows the dialog and keeps the first key pressed.
	agent := "sh -c 'clear; cat " + fixture + "; stty raw -echo; head -c 1 > " + out + "; sleep 300'"
	w, err := c.Create(api.CreateWork{Summary: "asks", Command: agent})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events := listen(t, ctx, c)

	var p api.Prompt
	for p.Kind == "" {
		if p, err = c.Prompt(w.ID); err != nil {
			t.Fatal(err)
		}
		if ctx.Err() != nil {
			t.Fatal("the dialog never showed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if p.Kind != api.PromptPermission || p.Tool != "Bash" || p.Input != "cksum greet.js" || len(p.Options) != 4 || p.Seen == "" {
		t.Fatalf("prompt = %+v", p)
	}

	if err := hook.Send(ctx, sock, w.ID, "Notification",
		strings.NewReader(`{"hook_event_name":"Notification","message":"Claude needs your permission to use Bash"}`)); err != nil {
		t.Fatal(err)
	}
	ev := nextEvent(t, ctx, events, "the prompt", func(ev api.Event) bool { return ev.Type == "prompt" && ev.ID == w.ID })
	if ev.Prompt == nil || ev.Prompt.Seen != p.Seen {
		t.Fatalf("prompt event = %+v", ev)
	}

	err = c.Answer(w.ID, api.Answer{Seen: "not-this-one", Choose: "1"})
	if err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("stale answer: %v", err)
	}
	if err := c.Answer(w.ID, api.Answer{Seen: p.Seen, Choose: "9"}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("answer with no such option: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if b, _ := os.ReadFile(out); len(b) > 0 {
		t.Fatalf("a refused answer pressed %q", b)
	}
	if err := c.Answer(w.ID, api.Answer{Seen: p.Seen, Choose: "1"}); err != nil {
		t.Fatal(err)
	}
	for {
		if b, _ := os.ReadFile(out); string(b) == "1" {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the option's key never arrived")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// The agent carries on: the dialog is cleared for the clients.
	if err := hook.Send(ctx, sock, w.ID, "PostToolUse", strings.NewReader(`{"hook_event_name":"PostToolUse"}`)); err != nil {
		t.Fatal(err)
	}
	ev = nextEvent(t, ctx, events, "the prompt cleared", func(ev api.Event) bool { return ev.Type == "prompt" && ev.ID == w.ID })
	if ev.Prompt != nil {
		t.Fatalf("prompt event after the answer = %+v", ev)
	}
}

// A dialog answered in the terminal leaves the screen with no hook to say
// so: the clients' card is cleared all the same.
func TestPromptClearedWhenTheScreenMovesOn(t *testing.T) {
	c, sock := start(t)
	fixture, err := filepath.Abs("../chat/testdata/screens/q-single-v3.txt")
	if err != nil {
		t.Fatal(err)
	}
	agent := "sh -c 'clear; cat " + fixture + "; sleep 3; clear; sleep 300'"
	w, err := c.Create(api.CreateWork{Summary: "asks", Command: agent})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	if err := hook.Send(ctx, sock, w.ID, "PreToolUse",
		strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion"}`)); err != nil {
		t.Fatal(err)
	}
	isPrompt := func(ev api.Event) bool { return ev.Type == "prompt" && ev.ID == w.ID }
	if ev := nextEvent(t, ctx, events, "the question", isPrompt); ev.Prompt == nil || ev.Prompt.Kind != api.PromptQuestion {
		t.Fatalf("prompt event = %+v", ev)
	}
	if ev := nextEvent(t, ctx, events, "the question cleared", isPrompt); ev.Prompt != nil {
		t.Fatalf("prompt event after the screen moved on = %+v", ev)
	}
}

// A dialog already up when the daemon started is known only from a client
// that read it: that client is told when it's answered too.
func TestPromptReadByAClientIsCleared(t *testing.T) {
	c, _ := start(t)
	fixture, err := filepath.Abs("../chat/testdata/screens/q-single-v3.txt")
	if err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "asks", Command: "sh -c 'clear; cat " + fixture + "; sleep 3; clear; sleep 300'"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	waitFor(t, func() bool { p, _ := c.Prompt(w.ID); return p.Kind == api.PromptQuestion }, "the question")
	nextEvent(t, ctx, events, "the question cleared", func(ev api.Event) bool {
		return ev.Type == "prompt" && ev.ID == w.ID && ev.Prompt == nil
	})
}

// The user's message shows soon after it goes in: on UserPromptSubmit the
// transcript is read at once and again shortly after, so a line Claude
// writes just after the hook arrives well before chatLate or chatPoll.
func TestChatReadOnSubmit(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "chat", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	path, _ := transcript(t, 40)
	payload := func(event string) *strings.Reader {
		return strings.NewReader(`{"hook_event_name":"` + event + `","transcript_path":"` + path + `"}`)
	}
	if err := hook.Send(ctx, sock, w.ID, "Stop", payload("Stop")); err != nil {
		t.Fatal(err)
	}
	isChat := func(ev api.Event) bool { return ev.Type == "chat" && ev.ID == w.ID }
	nextEvent(t, ctx, events, "chat after Stop", isChat)

	start := time.Now()
	if err := hook.Send(ctx, sock, w.ID, "UserPromptSubmit", payload("UserPromptSubmit")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","uuid":"u-retry","timestamp":"2026-10-20T13:30:00.000Z","message":{"role":"user","content":"Retry the invoice export twice before failing"}}` + "\n"
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
	f.Close()
	ev := nextEvent(t, ctx, events, "the submitted message", func(ev api.Event) bool {
		if !isChat(ev) {
			return false
		}
		for _, it := range ev.Items {
			if it.ID == "u-retry" {
				return true
			}
		}
		return false
	})
	took := time.Since(start)
	t.Logf("message in chat %v after its hook (%d items)", took.Round(time.Millisecond), len(ev.Items))
	if took >= 600*time.Millisecond {
		t.Fatalf("message read %v after its hook; want before chatLate", took)
	}
}

// Send now presses Claude's ctrl+x ctrl+s only once its screen shows a
// queued message.
func TestSendNowWaitsForAQueuedMessage(t *testing.T) {
	c, _ := start(t)
	out := filepath.Join(t.TempDir(), "keys")
	agent := "sh -c 'clear; echo working; sleep 2; printf \"  Queued · ctrl+x ctrl+s to send now\\n\"; stty raw -echo -ixon; head -c 2 | od -An -tx1 > " + out + "; sleep 300'"
	w, err := c.Create(api.CreateWork{Summary: "busy", Command: agent})
	if err != nil {
		t.Fatal(err)
	}
	leadRequest(t, c, "POST", "/works/"+w.ID+"/send-now", `{}`, 409)
	deadline := time.Now().Add(15 * time.Second)
	for {
		req, _ := http.NewRequest("POST", c.Base+"/works/"+w.ID+"/send-now", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+c.Token)
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("send now never found the queued message")
		}
		time.Sleep(200 * time.Millisecond)
	}
	for {
		if b, _ := os.ReadFile(out); strings.Join(strings.Fields(string(b)), " ") == "18 13" {
			return
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(out)
			t.Fatalf("keys the agent got = %q, want ctrl+x ctrl+s", b)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
