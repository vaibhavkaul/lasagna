package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Intake reads a task with what it has and sends it back with what's
// missing; taking it back forgets it.
func TestIntakeSendsBack(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lasagna.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	read := make(chan string) // it reads until the test has sent the task twice
	s := &Server{Store: db, StateDir: t.TempDir()}
	s.intakeClaude = func(_ context.Context, _ []string, stdin []byte) ([]byte, error) {
		read <- string(stdin)
		return []byte(`{"result":"","structured_output":{"ready":false,"title":"","brief":"","missing":[{"what":"How to check it","suggestion":"Run the sample tests"}]}}`), nil
	}
	if _, err := db.Insert(api.Work{ID: "w-1", Summary: "Fix the sample report", Status: api.StatusIdle,
		Tickets: []api.Ticket{{Key: "ABC-1", Title: "Sample report is wrong"}}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SendToIntake("w-1", api.SendToIntake{Note: "Only the totals row"})
	if err != nil || got.Intakes["w-1"].State != api.IntakeReviewing {
		t.Fatalf("sent = %+v, %v", got, err)
	}
	if _, err := s.SendToIntake("w-1", api.SendToIntake{}); err == nil {
		t.Fatal("a task was sent twice while intake read it")
	}
	if in := <-read; !strings.Contains(in, "Fix the sample report") || !strings.Contains(in, "Only the totals row") {
		t.Fatalf("intake read:\n%s", in)
	}
	var in api.Intake
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if in = s.Intakes().Intakes["w-1"]; in.State != api.IntakeReviewing {
			break
		}
	}
	if in.State != api.IntakeReturned || len(in.Missing) != 1 || in.Missing[0].Suggestion != "Run the sample tests" {
		t.Fatalf("intake = %+v", in)
	}
	if got, err := s.TakeBack("w-1"); err != nil || len(got.Intakes) != 0 {
		t.Fatalf("taken back = %+v, %v", got, err)
	}
	if err := db.SetIntake("w-1", in); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete("w-1"); err != nil || len(s.Intakes().Intakes) != 0 {
		t.Fatalf("a deleted work kept its intake: %+v, %v", s.Intakes(), err)
	}
}
