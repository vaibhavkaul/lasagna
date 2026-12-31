package daemon_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// With a box for every task on, the first heavy command makes the task's
// box and is refused until it's ready; none runs on this Mac meanwhile. A
// box that can't be made stops the task for the user, who can have it
// build here, and a finished task's box goes.
func TestOwnBox(t *testing.T) {
	c, _, srv := startServer(t)
	w, tree := workWithRepo(t, c, "Invoice retries")
	other, err := c.Create(api.CreateWork{Summary: "Invoice footer", Command: "sh"})
	if err == nil {
		other, err = c.AddRepo(other.ID, "billing-service")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{w.ID, other.ID} {
		if err := srv.Store.SetStage(id, api.TaskBuilding, 1); err != nil {
			t.Fatal(err)
		}
	}
	var broken atomic.Bool
	broken.Store(true)
	// What the task's own branch needs, not the main checkout.
	if err := os.WriteFile(filepath.Join(tree, "package.json"), []byte(`{"packageManager":"bun@1.4.2"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.UseProjectBox(func(_ context.Context, req api.NewMachine) (api.CloudBox, error) {
		if strings.HasSuffix(req.Name, w.ID) && !slices.ContainsFunc(req.Needs, func(n api.Need) bool { return n.Name == "bun" && n.Version == "1.4.2" }) {
			t.Errorf("needs %+v", req.Needs)
		}
		if broken.Load() {
			return api.CloudBox{}, errors.New("no room there")
		}
		return api.CloudBox{ID: "box-" + req.Name, PricePerHour: 0.5}, nil
	})
	guard := func(work, cwd, cmd string) api.GuardDecision {
		t.Helper()
		d, err := c.Guard(api.Guard{Work: work, Tool: "Bash", Cwd: cwd, Input: map[string]any{"command": cmd}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := guard(w.ID, tree, "npm test"); d.Decision != "" || d.UpdatedInput != nil {
		t.Fatalf("off, yet %+v", d)
	}
	on := true
	if got, err := c.SetBoxCommands(api.SetBoxCommands{EveryTask: &on}); err != nil || !got.EveryTask {
		t.Fatalf("turning it on: %+v %v", got, err)
	}

	// Light work stays, and what would have slipped by here is refused, as
	// is asking this Mac about Docker.
	for _, cmd := range []string{"ls", "git commit -m x"} {
		if d := guard(w.ID, tree, cmd); d.Decision != "" || d.UpdatedInput != nil {
			t.Fatalf("%s: %+v", cmd, d)
		}
	}
	for cwd, cmds := range map[string][]string{
		tree:                               {"npm test && git push", "git commit -m x && npm test", "npm test > /tmp/x.log", "docker info | head -2; ls"},
		filepath.Join(srv.Repos()[0].Path): {"npm test"},
	} {
		for _, cmd := range cmds {
			if d := guard(w.ID, cwd, cmd); d.Decision != "deny" {
				t.Fatalf("%s in %s: %+v", cmd, cwd, d)
			}
		}
	}
	if n, _ := srv.Store.ProjectBoxes(0); len(n) != 0 {
		t.Fatalf("a box was made before one was needed: %+v", n)
	}

	// None can be made: both tasks stop for the user.
	for _, x := range []api.Work{w, other} {
		if d := guard(x.ID, x.Repos[0].Worktree, "LASAGNA_LOCAL=1 npm test"); d.Decision != "deny" {
			t.Fatalf("with no box: %+v", d)
		}
	}
	needs := func(id string) string { return srv.TaskStages().Stages[id].Reason }
	waitFor(t, func() bool { return strings.Contains(needs(w.ID), "no room there") && needs(other.ID) != "" }, "the tasks to stop for you")

	// One builds here by the user's choice.
	got, err := c.SetBuildBox(other.ID, &api.BuildBox{})
	if err != nil || !got.BuildsHere || needs(other.ID) != "" {
		t.Fatalf("this Mac: %+v, needs %q, %v", got, needs(other.ID), err)
	}
	if d := guard(other.ID, other.Repos[0].Worktree, "npm test"); d.Decision != "" || d.UpdatedInput != nil {
		t.Fatalf("a task the user has build here: %+v", d)
	}

	// The other gets its box on the next try, and builds there, also from a
	// `cd` into its worktree.
	broken.Store(false)
	srv.SweepOwnBoxes()
	waitFor(t, func() bool { x, _ := c.Get(w.ID); return x.BuildBox != nil && needs(w.ID) == "" }, "its box")
	var d api.GuardDecision
	waitFor(t, func() bool { d = guard(w.ID, os.TempDir(), "cd "+tree+" && npm test"); return d.Decision == "" }, "its box to be ready")
	if cmd, _ := d.UpdatedInput["command"].(string); cmd != "cd "+tree+" && lasagna box exec --work "+w.ID+" -- 'npm test'" {
		t.Fatalf("routed as %q", cmd)
	}

	// Built and quiet: the box goes.
	if err := srv.Store.SetStage(w.ID, api.TaskTesting, 2); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { srv.SweepOwnBoxes(); x, _ := c.Get(w.ID); return x.BuildBox == nil }, "its box to go")
}
