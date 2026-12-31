package daemon_test

import (
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A project's running app: asking for it, what its agent says is there, and
// the user's word on each check.
func TestProjectTrial(t *testing.T) {
	c, _, srv := startServer(t)
	project, err := c.Create(api.CreateWork{Summary: "Move sign-in to the server", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetStage(project.ID, api.TaskPlanning, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSubtask(project.ID, api.AddSubtask{Key: "s1", Title: "Sign-in endpoint", Brief: "Add it."}); err != nil {
		t.Fatal(err)
	}
	told := func(text string) bool {
		ds, err := srv.Store.Deliveries(project.ID, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if strings.Contains(d.Text, text) {
				return true
			}
		}
		return false
	}
	req := api.SetTrial{
		Apps: []api.TrialApp{{Name: "The app", URL: "http://127.0.0.1:5207/"}}, Includes: []string{"s1"},
		Checks: []api.TrialCheck{{Key: "in", Title: "Sign in"}, {Key: "out", Title: "Sign out"}},
	}
	if _, err := c.SetTrial(project.ID, req); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CheckTrial(project.ID, "in", api.CheckTrial{Result: api.CheckWorks}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CheckTrial(project.ID, "out", api.CheckTrial{Result: api.CheckWrong, Note: "It stays signed in"}); err != nil || !told("It stays signed in") {
		t.Fatalf("its agent wasn't told: %v", err)
	}
	// With the fix in, what worked stays ticked and the rest is to try again.
	p, err := c.SetTrial(project.ID, req)
	if err != nil || p.Trial.Checks[0].Result != api.CheckWorks || p.Trial.Checks[1].Result != "" {
		t.Fatalf("after the fix: %+v %v", p.Trial, err)
	}
	for _, bad := range []api.SetTrial{{}, {Apps: []api.TrialApp{{Name: "X", URL: "file:///etc"}}}, {Apps: req.Apps, Includes: []string{"zz"}}} {
		if _, err := c.SetTrial(project.ID, bad); err == nil {
			t.Fatalf("took %+v", bad)
		}
	}
}

// Retiring a subtask takes it off the plan without starting it, points what
// built on it at its replacement, and can be undone.
func TestRetireSubtasks(t *testing.T) {
	c, _, srv := startServer(t)
	project, err := c.Create(api.CreateWork{Summary: "Device lab", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetStage(project.ID, api.TaskPlanning, 1); err != nil {
		t.Fatal(err)
	}
	approved(t, srv, project.ID)
	for _, r := range []api.AddSubtask{
		{Key: "old", Title: "Old", Brief: "b"}, {Key: "old2", Title: "Old 2", Brief: "b", DependsOn: []string{"old"}},
		{Key: "new", Title: "New", Brief: "b"}, {Key: "after", Title: "After", Brief: "b", DependsOn: []string{"old2"}},
	} {
		if _, err := c.AddSubtask(project.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []api.RetireSubtasks{{}, {Keys: []string{"zz"}}, {Keys: []string{"old", "old2"}}, {Keys: []string{"old"}, By: "old"}} {
		if _, err := c.RetireSubtasks(project.ID, bad); err == nil {
			t.Fatalf("took %+v", bad)
		}
	}
	// Retiring a step ends its agent's session, not only its turn.
	running, err := c.Create(api.CreateWork{Summary: "Old", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetSubtaskWork(project.ID, "old", running.ID); err != nil {
		t.Fatal(err)
	}
	p, err := c.RetireSubtasks(project.ID, api.RetireSubtasks{Keys: []string{"old", "old2"}, By: "new", Why: "one PR per phase"})
	if err != nil || len(p.Subtasks) != 2 || len(p.Retired) != 2 || p.Retired[0].RetiredBy != "new" {
		t.Fatalf("retired: %+v %v", p, err)
	}
	if deps := p.Subtasks[1].DependsOn; len(deps) != 1 || deps[0] != "new" {
		t.Fatalf("after builds on %v", deps)
	}
	if w, err := c.Get(p.Retired[1].WorkID); err != nil || w.Status != api.StatusQueued {
		t.Fatalf("the retired task: %s %v", w.Status, err)
	}
	eventually(t, "the retired agent to stop", func() bool {
		w, err := c.Get(running.ID)
		_, gone := srv.Tmux.Run("has-session", "-t", "="+running.Session)
		return err == nil && w.Status == api.StatusEnded && gone != nil
	})
	if p, err = c.RetireSubtasks(project.ID, api.RetireSubtasks{Keys: []string{"old"}, Undo: true}); err != nil || len(p.Subtasks) != 3 || len(p.Retired) != 1 {
		t.Fatalf("put back: %+v %v", p, err)
	}
	eventually(t, "the agent put back to run again", func() bool {
		w, err := c.Get(running.ID)
		return err == nil && w.Status != api.StatusEnded
	})
}
