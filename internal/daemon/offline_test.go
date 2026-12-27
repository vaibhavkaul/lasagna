package daemon_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestOfflineQueueReconnect(t *testing.T) {
	main := nodeDaemon(t, t.TempDir(), "", nil)
	node := nodeDaemon(t, t.TempDir(), "", nil)
	node.Tmux, _ = interactionTmux(t)
	for _, id := range []string{"held", "stale"} {
		if _, err := node.Store.Insert(api.Work{ID: id, Status: api.StatusRunning, Session: "approval-session", Agent: "codex", AgentSessionID: "linked"}); err != nil {
			t.Fatal(err)
		}
		if err := node.Store.BeginAgentLaunch(id, "original"); err != nil {
			t.Fatal(err)
		}
	}
	join(t, main, node)
	c := clientOf(main)
	eventually(t, "work snapshot", func() bool { return len(main.RemoteWorks()) == 2 })
	node.StopRemote()
	eventually(t, "offline", func() bool { return !connected(main)() && main.RemoteWorks()[0].Offline })
	send := func(id, text, session string, status int) string {
		t.Helper()
		raw := leadRequest(t, c, "POST", "/works/mini:"+id+"/send", fmt.Sprintf(`{"text":%q,"native_chat":true,"queue_if_busy":true,"enter":true,"agent_session_id":%q}`, text, session), status)
		if status != 202 {
			return ""
		}
		var receipt struct{ Queued string }
		if err := json.Unmarshal(raw, &receipt); err != nil || receipt.Queued == "" {
			t.Fatalf("expected receipt: %s", raw)
		}
		return receipt.Queued
	}
	send("held", "/model", "linked", 503)
	send("held", "  $skill do this", "linked", 503)
	send("held", "hello", "different", 503)
	first := send("held", "first", "linked", 202)
	skip := send("held", "cancel me", "linked", 202)
	second := send("held", "second", "linked", 202)
	stale := send("stale", "old launch", "linked", 202)
	const path = "/works/mini:held/outbox"
	if raw := leadRequest(t, c, "DELETE", path+"/"+skip, "", 200); !strings.Contains(string(raw), "cancelled") {
		t.Fatalf("cancel: %s", raw)
	}
	var page api.ChatPage
	if err := json.Unmarshal(leadRequest(t, c, "GET", path, "", 200), &page); err != nil || len(page.Outbox) != 2 || page.Outbox[0].ID != first || page.Outbox[1].ID != second {
		t.Fatal("lost offline receipts", page.Outbox, err)
	}
	if err := node.Store.BeginAgentLaunch("stale", "replacement"); err != nil {
		t.Fatal(err)
	}
	node.RestoreRemote()
	eventually(t, "online", connected(main))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go main.Watch(ctx)
	w, err := node.Store.Get("held")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "remote queue transfer", func() bool { ms, _ := node.Store.NativePending(w); return len(ms) == 2 })
	ms, _ := node.Store.NativePending(w)
	if ms[0].ID != first || ms[0].Text != "first" || ms[1].ID != second || ms[1].Text != "second" {
		t.Fatalf("order: %+v", ms)
	}
	if raw := leadRequest(t, c, "GET", "/works/mini:stale/outbox/"+stale, "", 200); !strings.Contains(string(raw), "failed") {
		t.Fatalf("changed launch accepted: %s", raw)
	}
	eventually(t, "receipt handed over", func() bool { pending, _ := main.Store.OfflineMessages("mini:held"); return len(pending) == 0 })
	if raw := leadRequest(t, c, "DELETE", path+"/"+second, "", 200); !strings.Contains(string(raw), "cancelled") {
		t.Fatalf("remote cancel: %s", raw)
	}
}
