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

	// The project's agent can tell a subtask's agent something: s2, which
	// hasn't started, reads it with its brief.
	if _, err := c.MessageSubtask(project.ID, api.MessageSubtask{Key: "s2", Text: "Use the v2 path."}); err != nil {
		t.Fatal(err)
	}
	if w, _ := srv.Store.Get(second.WorkID); !strings.Contains(w.Handoff, "Use the v2 path.") {
		t.Fatalf("s2 is handed %q", w.Handoff)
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

	// s3 works in the repo s2 does: it starts once s2 has an open PR, and
	// is told what to stack on. s4 works elsewhere, so it still waits.
	third := add(api.AddSubtask{Key: "s3", Title: "Rate limit", Brief: "Add it.", DependsOn: []string{"s2"}, Repos: []string{"acme/demo"}})
	fourth := add(api.AddSubtask{Key: "s4", Title: "Web form", Brief: "Add it.", DependsOn: []string{"s2"}, Repos: []string{"web"}})
	if err := srv.Store.AddRepo(second.WorkID, api.WorkRepo{Name: "demo", Branch: "sign-in"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.SetPRs(second.WorkID, "demo", []api.PR{{Number: 7, State: "OPEN", Draft: true, URL: "https://github.com/acme/demo/pull/7"}}); err != nil {
		t.Fatal(err)
	}
	srv.AdvanceProjects()
	if w, _ := srv.Store.Get(third.WorkID); w.Status == api.StatusQueued || !strings.Contains(w.Handoff, "pull/7 (still being built") {
		t.Fatalf("s3 with a PR to stack on = %s, handed %q", w.Status, w.Handoff)
	}
	if w, _ := c.Get(fourth.WorkID); w.Status != api.StatusQueued {
		t.Fatalf("s4 started without s2 being ready: %+v", w)
	}

	// Moving the project to an area takes its own subtasks along, not the
	// task it only links to.
	areas, err := srv.NewArea(api.NewArea{Name: "Sign-in", Color: "#3fb950", Work: project.ID})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{first.WorkID: areas.Areas[0].ID, fourth.WorkID: areas.Areas[0].ID, old.ID: ""} {
		if got := areas.Places[id].Area; got != want {
			t.Fatalf("%s is in area %q, want %q", id, got, want)
		}
	}
}

// A plan's proposed PRs start only when the user agrees: the ones agreed
// become tasks, in order, and the rest stay proposed. One whose PRs have
// all merged holds nothing up.
func TestProposedPRs(t *testing.T) {
	c, _, srv := startServer(t)
	project, err := c.Create(api.CreateWork{Summary: "Device lab", Command: "sh", Workshop: true, Project: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.Projects().Projects[project.ID]; !ok {
		t.Fatal("a project has no room until it has a plan")
	}
	pr := func(key string, on ...string) api.AddSubtask {
		return api.AddSubtask{Key: key, Title: "PR " + key, Brief: "Build " + key, Repos: []string{"demo"}, DependsOn: on, Why: "needs it"}
	}
	if _, err := c.ProposePRs(project.ID, api.ProposePRs{PRs: []api.AddSubtask{pr("p2", "p1"), pr("p1")}}); err == nil {
		t.Fatal("PRs out of order were accepted")
	}
	for _, prs := range [][]api.AddSubtask{{pr("old")}, {pr("p1"), pr("p2", "p1"), pr("p3", "p2")}} {
		if _, err := c.ProposePRs(project.ID, api.ProposePRs{PRs: prs}); err != nil {
			t.Fatal(err)
		}
	}
	if got := srv.Projects().Projects[project.ID].Subtasks; len(got) != 3 || !got[0].Proposed || got[0].WorkID != "" || got[1].Why == "" {
		t.Fatalf("proposed = %+v", got)
	}
	if _, err := c.StartProposed(project.ID, api.StartProposed{Keys: []string{"p1"}}); err != nil {
		t.Fatal(err)
	}
	first := subtask(srv, project.ID, "p1")
	if w, _ := c.Get(first.WorkID); first.Proposed || w.Status == api.StatusQueued || !subtask(srv, project.ID, "p2").Proposed {
		t.Fatalf("after agreeing to p1: %+v is %s", first, w.Status)
	}

	// Approving the plan from anywhere agrees to the rest.
	if _, err := srv.NeedYou(project.ID, api.SetNeeds{Kind: api.NeedsPlan, Reason: "Two more PRs"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.NeedYou(project.ID, api.SetNeeds{ByUser: true}); err != nil {
		t.Fatal(err)
	}
	second := subtask(srv, project.ID, "p2")
	if w, _ := c.Get(second.WorkID); second.Proposed || w.Status != api.StatusQueued || srv.TaskStages().Stages[project.ID].Needs != "" {
		t.Fatalf("after approving: %+v is %s", second, w.Status)
	}
	if err := srv.Store.AddRepo(first.WorkID, api.WorkRepo{Name: "demo", Branch: "p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.SetPRs(first.WorkID, "demo", []api.PR{{Number: 1, State: "MERGED", URL: "https://github.com/acme/demo/pull/1"}}); err != nil {
		t.Fatal(err)
	}
	srv.AdvanceProjects()
	if w, _ := srv.Store.Get(second.WorkID); w.Status == api.StatusQueued {
		t.Fatal("p2 still waits for a merged PR")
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
