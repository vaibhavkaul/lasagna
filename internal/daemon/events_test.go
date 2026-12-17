package daemon

import (
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A burst of chat events, more than any queue holds, costs no subscriber
// the status event after it: one that didn't ask for chat gets none of
// them, and one that did gets them on a queue of their own.
func TestChatBurstKeepsStatusEvents(t *testing.T) {
	s := &Server{}
	plain, none, stopPlain := s.subscribe(false)
	defer stopPlain()
	events, chats, stopChat := s.subscribe(true)
	defer stopChat()
	if none != nil {
		t.Fatal("a plain subscriber has a chat queue")
	}
	s.mu.Lock()
	for i := 0; i < 1000; i++ {
		s.broadcastLocked(api.Event{Type: "chat", ID: "w-1", Items: []api.ChatItem{{ID: "x", Kind: api.ChatNote}}})
		s.broadcastLocked(api.Event{Type: "prompt", ID: "w-1"})
	}
	s.broadcastLocked(api.Event{Type: "status", ID: "w-1", Status: api.StatusIdle})
	s.mu.Unlock()
	for name, ch := range map[string]chan api.Event{"plain": plain, "chat": events} {
		if len(ch) != 1 {
			t.Fatalf("%s subscriber has %d events queued, want the status alone", name, len(ch))
		}
		if ev := <-ch; ev.Type != "status" {
			t.Fatalf("%s subscriber got %+v", name, ev)
		}
	}
	if len(chats) != cap(chats) {
		t.Fatalf("chat queue holds %d of %d", len(chats), cap(chats))
	}
	stopChat()
	s.mu.Lock()
	s.broadcastLocked(api.Event{Type: "chat", ID: "w-1"})
	n := len(s.chatSubs)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d chat subscribers left after cancel", n)
	}
}
