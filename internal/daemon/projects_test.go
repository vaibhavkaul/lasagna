package daemon_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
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
	approved(t, srv, project.ID)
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

// Nothing in a plan starts before the user approves the whole of it. With
// safety first a phase starts once the one before is finished; its agent
// can move steps between phases and change them at any time.
func TestPhases(t *testing.T) {
	c, _, srv := startServer(t)
	project, err := c.Create(api.CreateWork{Summary: "Move sign-in", Command: "sh", Workshop: true, Project: true})
	if err != nil {
		t.Fatal(err)
	}
	step := func(key, phase string, on ...string) api.AddSubtask {
		return api.AddSubtask{Key: key, Title: "Step " + key, Brief: "Do " + key, Phase: phase, What: "It does " + key, DependsOn: on}
	}
	// Phases an early build kept, with no key, aren't this plan's.
	if err := srv.Store.SetPlan(project.ID, "Move it.", 1); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetPhases(project.ID, []api.Phase{{Title: "Build"}}, ""); err != nil {
		t.Fatal(err)
	}
	if all, err := srv.Store.Projects(); err != nil || len(all.Projects[project.ID].Phases) != 0 {
		t.Fatalf("kept %+v %v", all.Projects[project.ID].Phases, err)
	}
	two := []api.Phase{{Key: "p1", Title: "Try it", Goal: "Staff use it", Done: []string{"Codes arrive.", " ", "Staff sign in"}}, {Key: "p2", Title: "Everyone", DoneWhen: "It holds"}}
	named := step("a", "p1")
	named.Short = "A name on the drawing 25!"
	for name, bad := range map[string]api.ProposePRs{
		"no phase":        {Phases: two, PRs: []api.AddSubtask{step("a", "")}},
		"unknown phase":   {Phases: two, PRs: []api.AddSubtask{step("a", "p9")}},
		"later phase":     {Phases: two, PRs: []api.AddSubtask{step("a", "p2"), step("b", "p1", "a")}},
		"long name":       {Phases: two, PRs: []api.AddSubtask{named}},
		"unknown urgency": {Phases: two, Priority: "asap", PRs: []api.AddSubtask{step("a", "p1")}},
	} {
		if _, err := c.ProposePRs(project.ID, bad); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	named.Short = "Sign in by código, 24 ch"
	if _, err := c.ProposePRs(project.ID, api.ProposePRs{Phases: two, Priority: api.PrioritySafety, Summary: "Sign-in moves.", OutOfScope: "Passkeys",
		PRs: []api.AddSubtask{named, step("b", "p2")}}); err != nil {
		t.Fatal(err)
	}
	// Proposed again without them, the summary stays.
	p, err := c.ProposePRs(project.ID, api.ProposePRs{PRs: []api.AddSubtask{named, step("b", "p2")}})
	if err != nil || p.Summary != "Sign-in moves." || p.OutOfScope != "Passkeys" || p.Subtasks[0].Short != named.Short ||
		len(p.Phases[0].Done) != 2 || p.Phases[0].DoneWhen != "Codes arrive; Staff sign in" {
		t.Fatalf("proposed = %+v, %v", p, err)
	}
	seen, err := c.AddSubtask(project.ID, step("c", "p2", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if got := subtask(srv, project.ID, "c"); !got.Proposed || got.WorkID != "" || got.HeldBy != "phase 1" || got.What == "" {
		t.Fatalf("a step added before approval = %+v", got)
	}

	// The user approves the plan they saw, not one changed since.
	text := func(s string) *string { return &s }
	if _, err := c.ChangePlan(project.ID, api.ChangePlan{Steps: []api.StepChange{{Key: "a", What: text("It does more")}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartProposed(project.ID, api.StartProposed{Rev: seen.Rev}); err == nil || subtask(srv, project.ID, "a").WorkID != "" {
		t.Fatalf("approved a plan that had changed: %v", err)
	}
	p, err = c.StartProposed(project.ID, api.StartProposed{})
	if err != nil || p.Approved == 0 || len(p.Changes) != 0 {
		t.Fatalf("approved = %+v, %v", p, err)
	}
	queued := func(key string) bool {
		w, _ := srv.Store.Get(subtask(srv, project.ID, key).WorkID)
		return w.Status == api.StatusQueued
	}
	if queued("a") || !queued("b") {
		t.Fatal("phase 1 should have started and phase 2 not")
	}

	// b can't wait on what waits on it. Changed, its agent will read the
	// new brief, and the user sees what changed and why.
	if _, err := c.ChangePlan(project.ID, api.ChangePlan{Steps: []api.StepChange{{Key: "b", DependsOn: &[]string{"c"}}}}); err == nil {
		t.Fatal("steps that wait on each other were accepted")
	}
	p, err = c.ChangePlan(project.ID, api.ChangePlan{Steps: []api.StepChange{{Key: "b", Brief: text("Do b with the v2 path")}}, Title: "Use v2", Reason: "v1 is going away"})
	if err != nil || len(p.Changes) != 1 || p.Changes[0].Why != "v1 is going away" {
		t.Fatalf("changed = %+v, %v", p.Changes, err)
	}
	if got := p.Changes[0]; got.Title != "Use v2" || !slices.Equal(got.Phases, []string{"p2"}) {
		t.Fatalf("the change = %+v", got)
	}

	// A phase put in moves the ones after it; the others keep their lines
	// unless what they say of being done changes.
	p, err = c.ChangePlan(project.ID, api.ChangePlan{Phases: []api.Phase{{Key: "p1", Title: "Try it", Goal: "Staff use it", DoneWhen: "Codes arrive; Staff sign in"}, {Key: "p0", Title: "Beta"}, two[1]}})
	if err != nil || len(p.Phases[0].Done) != 2 || !slices.Equal(p.Changes[1].Phases, []string{"p0", "p2"}) {
		t.Fatalf("a phase put in = %+v, %v", p, err)
	}
	p, err = c.ChangePlan(project.ID, api.ChangePlan{Phases: []api.Phase{{Key: "p1", Title: "Try it", DoneWhen: "Staff like it"}, two[1]}, Steps: []api.StepChange{{Key: "a", Short: text("Codes")}}})
	if err != nil || p.Phases[0].Done != nil || subtask(srv, project.ID, "a").Short != "Codes" {
		t.Fatalf("done_when changed = %+v, %v", p, err)
	}
	stages, err := c.SetHandoff(project.ID, api.SetHandoff{Decisions: []api.TaskDecision{{Decision: "Codes", Over: "Links", Phase: "p1"}, {Decision: "SMS", Phase: "p9"}}})
	if d := stages.Stages[project.ID].Decisions; err != nil || len(d) != 2 || d[0].Over != "Links" || d[0].Phase != "p1" || d[1].Phase != "" {
		t.Fatalf("decisions = %+v, %v", d, err)
	}
	if w, _ := srv.Store.Get(subtask(srv, project.ID, "b").WorkID); !strings.Contains(w.Handoff, "v2 path") {
		t.Fatalf("b is handed %q", w.Handoff)
	}

	// Phase 1 done: phase 2 starts.
	if _, err := c.SetStage(subtask(srv, project.ID, "a").WorkID, api.TaskTesting); err != nil {
		t.Fatal(err)
	}
	srv.AdvanceProjects()
	if !queued("b") {
		t.Fatal("phase 2 started before phase 1 was finished")
	}
	if _, err := c.SetStage(subtask(srv, project.ID, "a").WorkID, api.TaskDone); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !queued("b") }, "phase 2 to start")
}

// approved gives a project a plan the user has agreed to, so what's added
// to it starts.
func approved(t *testing.T, srv *daemon.Server, id string) {
	t.Helper()
	if err := srv.Store.SetPlan(id, "Move it.", 1); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.ApprovePlan(id, 1); err != nil {
		t.Fatal(err)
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
