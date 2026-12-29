package daemon_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A project links work already under way, starts subtasks that wait on
// nothing, starts a waiting one once what it needs is ready for testing,
// and gives a heavy subtask a build box only while it builds.
func TestProject(t *testing.T) {
	c, _, srv := startServer(t)
	var made []api.NewMachine
	srv.UseProjectBox(func(_ context.Context, req api.NewMachine) (api.CloudBox, error) {
		made = append(made, req)
		return api.CloudBox{ID: "box-1", PricePerHour: 0.5}, nil
	})
	project, err := c.Create(api.CreateWork{Summary: "Move sign-in to the server", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetStage(project.ID, api.TaskPlanning, 1); err != nil {
		t.Fatal(err)
	}
	old, err := c.Create(api.CreateWork{Summary: "Reshape the provider", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if found, err := c.FindTasks([]string{"abc-1"}, ""); err != nil || len(found) != 0 {
		t.Fatalf("found by a ticket it doesn't have: %+v, %v", found, err)
	}
	if found, err := c.FindTasks(nil, "reshape provider"); err != nil || len(found) != 1 || found[0].ID != old.ID {
		t.Fatalf("found = %+v, %v", found, err)
	}
	add := func(req api.AddSubtask) api.Subtask {
		t.Helper()
		p, err := c.AddSubtask(project.ID, req)
		if err != nil {
			t.Fatalf("add %s: %v", req.Key, err)
		}
		return p.Subtasks[len(p.Subtasks)-1]
	}
	add(api.AddSubtask{Key: "ABC-1", Title: "Reshape the provider", Link: true, WorkID: old.ID})
	first := add(api.AddSubtask{Key: "s1", Title: "Members table", Brief: "Add the table.", DependsOn: []string{"ABC-1"}, Heavy: true})
	second := add(api.AddSubtask{Key: "s2", Title: "Sign-in endpoint", Brief: "Add the endpoint.", DependsOn: []string{"s1"}})
	if _, err := c.AddSubtask(project.ID, api.AddSubtask{Key: "s3", Title: "x", Brief: "y", DependsOn: []string{"nope"}}); err == nil {
		t.Fatal("a subtask depended on one that doesn't exist")
	}
	if _, err := c.AddSubtask(first.WorkID, api.AddSubtask{Key: "a", Title: "x", Brief: "y"}); err == nil {
		t.Fatal("a subtask was split again")
	}
	if w, _ := c.Get(first.WorkID); w.Status == api.StatusQueued || w.ParentID != project.ID {
		t.Fatalf("s1 (its only need is linked) = %+v", w)
	}
	if w, _ := c.Get(second.WorkID); w.Status != api.StatusQueued || !strings.Contains(second.Note, "Members table") {
		t.Fatalf("s2 = %+v, note %q", w, second.Note)
	}

	// s1 builds: it gets a box; ready for testing: the box goes and s2 starts.
	if _, err := c.SetStage(first.WorkID, api.TaskBuilding); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return subtask(srv, project.ID, "s1").BoxID == "box-1" }, "s1's box")
	if w, _ := c.Get(first.WorkID); w.BuildBox == nil || w.BuildBox.ID != "box-1" || len(made) != 1 {
		t.Fatalf("s1's box = %+v, made %+v", w.BuildBox, made)
	}
	if _, err := c.SetStage(first.WorkID, api.TaskTesting); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		w, _ := c.Get(second.WorkID)
		return w.Status != api.StatusQueued && subtask(srv, project.ID, "s1").BoxID == ""
	}, "s2 to start and s1's box to go")
	if w, _ := c.Get(first.WorkID); w.BuildBox != nil {
		t.Fatalf("s1 kept its box: %+v", w.BuildBox)
	}
	if st := subtask(srv, project.ID, "s2"); st.Note != "" || st.Stage == "" {
		t.Fatalf("s2 after starting = %+v", st)
	}
}

func subtask(srv interface{ Projects() api.Projects }, project, key string) api.Subtask {
	for _, t := range srv.Projects().Projects[project].Subtasks {
		if t.Key == key {
			return t
		}
	}
	return api.Subtask{}
}
