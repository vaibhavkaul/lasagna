package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// A task joins the board with a stage, stops for you without leaving it,
// goes on when moved, and keeps its place across a restart.
func TestTaskStages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lasagna.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: db, StateDir: t.TempDir()}
	if _, err := db.Insert(api.Work{ID: "w-1", Summary: "Sample task", Status: api.StatusIdle}); err != nil {
		t.Fatal(err)
	}
	blocked := api.SetNeeds{Kind: api.NeedsSetup, Reason: "Needs a phone signed in as a test business"}
	if _, err := s.NeedYou("w-1", blocked); err == nil {
		t.Fatal("a task with no stage stopped for you")
	}
	if _, err := s.StageTask("w-1", "shipping"); err == nil {
		t.Fatal("a stage not on the list was taken")
	}
	if _, err := s.StageTask("w-9", api.TaskBuilding); err == nil {
		t.Fatal("a work that doesn't exist got a stage")
	}
	if _, err := s.StageTask("w-1", api.TaskBuilding); err != nil {
		t.Fatal(err)
	}
	got, err := s.NeedYou("w-1", blocked)
	if err != nil {
		t.Fatal(err)
	}
	if st := got.Stages["w-1"]; st.Stage != api.TaskBuilding || st.Needs != api.NeedsSetup || st.Reason != blocked.Reason || st.NeedsSince == 0 {
		t.Fatalf("after stopping = %+v", st)
	}
	if got, _ = s.StageTask("w-1", api.TaskVerified); got.Stages["w-1"].Needs != "" {
		t.Fatalf("moving on kept Needs you: %+v", got.Stages["w-1"])
	}
	if _, err := s.NeedYou("w-1", api.SetNeeds{Kind: api.NeedsBlocked, Reason: "Dropping a table can't be undone"}); err != nil {
		t.Fatal(err)
	}
	handoff := api.SetHandoff{Test: "Open Limits and press Request", Decisions: []api.TaskDecision{{Decision: "One open request per business", Why: "Stops repeats. Other option: dedupe in support."}}}
	if _, err := s.Handoff("w-1", handoff); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSetup(api.SetRepoSetup{Repo: "sample-app", Check: "device", State: "missing", Note: "No Android emulator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSetup(api.SetRepoSetup{Repo: "sample-app", Check: "phone", State: "ready"}); err == nil {
		t.Fatal("an unknown check was kept")
	}
	if got, _ := s.NeedYou("w-1", api.SetNeeds{Kind: api.NeedsSetup, Reason: "No emulator", Repo: "sample-app", Check: "device"}); got.Stages["w-1"].SetupCheck != "device" {
		t.Fatalf("setup it waits on = %+v", got.Stages["w-1"])
	}
	if _, err := s.Handoff("w-1", api.SetHandoff{}); err == nil {
		t.Fatal("an empty hand-off was kept")
	}

	db.Close()
	if db, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = &Server{Store: db, StateDir: t.TempDir()}
	if st := s.TaskStages().Stages["w-1"]; st.Stage != api.TaskVerified || st.Needs != api.NeedsSetup || st.Test != handoff.Test || len(st.Decisions) != 1 || st.Decisions[0] != handoff.Decisions[0] {
		t.Fatalf("after a restart = %+v", st)
	}
	if list := s.Setups().Setups; len(list) != 1 || list[0].State != api.SetupMissing {
		t.Fatalf("setups after a restart = %+v", list)
	}
	if got, _ = s.NeedYou("w-1", api.SetNeeds{}); got.Stages["w-1"].Needs != "" || got.Stages["w-1"].Stage != api.TaskVerified || got.Stages["w-1"].SetupRepo != "" {
		t.Fatalf("after unblocking = %+v", got.Stages["w-1"])
	}
}

// In workshop mode a new work joins the board at Planning and its agent is
// told how the workshop runs; in other modes nothing changes.
func TestJoinWorkshop(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lasagna.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{Store: db, StateDir: t.TempDir()}
	w := api.Work{ID: "w-1", Summary: "Sample task", Folder: t.TempDir()}
	s.joinWorkshop(w, false)
	if _, ok := s.TaskStages().Stages["w-1"]; ok {
		t.Fatal("a work joined the board outside workshop mode")
	}
	if err := setup.Save(s.StateDir, setup.Config{Use: setup.Use{Mode: api.UseWorkshop}}); err != nil {
		t.Fatal(err)
	}
	s.joinWorkshop(w, true)
	if st := s.TaskStages().Stages["w-1"]; st.Stage != api.TaskPlanning {
		t.Fatalf("stage = %+v", st)
	}
	if err := work.WriteClaudeMD(w); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	if !strings.Contains(string(md), "task_stage") || !strings.Contains(string(md), "Never merge") || !strings.Contains(string(md), "kind plan and a one-sentence") {
		t.Fatalf("CLAUDE.md lacks the workshop note:\n%s", md)
	}
}
