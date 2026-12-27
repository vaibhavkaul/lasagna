package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestOfflineQueuePersistsAndStaysWithNode(t *testing.T) {
	db := filepath.Join(t.TempDir(), "queue.db")
	open := func() *Store {
		s, err := Open(db)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	if err := s.AddNode(api.Node{ID: "one", Name: "mini"}, "first", false, ""); err != nil {
		t.Fatal(err)
	}
	w := api.Work{ID: "mini:work", Agent: "codex", AgentSessionID: "conversation", OfflineQueueKey: "launch"}
	for _, id := range []string{"a", "b", "c"} {
		if err := s.HoldOffline("one", w, id, "text "+id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ClaimOffline("a"); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelOffline(w.ID, "b"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	heads, err := s.OfflineMessages("")
	if err != nil || len(heads) != 1 || heads[0].ID != "a" || heads[0].State != "sending" || heads[0].Text != "text a" {
		t.Fatal(heads, err)
	}
	if !errors.Is(s.CancelOffline(w.ID, "a"), ErrNotFound) || !errors.Is(s.ClaimOffline("b"), ErrNotFound) {
		t.Fatal("cancellation and transfer both won")
	}
	if err := s.FinishOffline("a", ""); err != nil {
		t.Fatal(err)
	}
	heads, err = s.OfflineMessages("")
	if err != nil || len(heads) != 1 || heads[0].ID != "c" {
		t.Fatal(heads, err)
	}
	if err := s.AddNode(api.Node{ID: "replacement", Name: "mini"}, "second", false, ""); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.OfflineMessages(w.ID); err != nil || len(pending) != 0 {
		t.Fatal("replacement inherited messages", pending, err)
	}
}
