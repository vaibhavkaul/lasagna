package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A phase on its way to live: the approved project gets a verifier, which
// writes the checks and tests the phase, sends what fails to the lead and
// what works to the user. A PR that changes needs testing again, and once
// merged it's looked at live.
func TestVerifyPhase(t *testing.T) {
	c, _, srv := startServer(t)
	project, err := c.Create(api.CreateWork{Summary: "Sign-in", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	id := project.ID
	if err := srv.Store.SetStage(id, api.TaskPlanning, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ProposePRs(id, api.ProposePRs{
		Phases: []api.Phase{{Key: "p1", Title: "Codes work", DoneWhen: "a code signs you in"}, {Key: "p2", Title: "For everyone"}},
		PRs: []api.AddSubtask{{Key: "s1", Title: "Codes", Brief: "b", Phase: "p1", Repos: []string{"api"}},
			{Key: "s2", Title: "Everyone", Brief: "b", Phase: "p2", Repos: []string{"api"}}},
	}); err != nil {
		t.Fatal(err)
	}
	srv.AdvanceProjects()
	if p := srv.Projects().Projects[id]; p.Verifier != "" || p.PhaseStates != nil {
		t.Fatalf("before approval: %+v", p)
	}
	if _, err := srv.StartProposed(id, api.StartProposed{}, ""); err != nil {
		t.Fatal(err)
	}
	srv.AdvanceProjects()
	p := srv.Projects().Projects[id]
	v, err := c.Get(p.Verifier)
	if err != nil || !v.BuildsHere || v.Status == api.StatusQueued {
		t.Fatalf("verifier: %+v %v", v, err)
	}
	state := func(want string) {
		t.Helper()
		srv.AdvanceProjects()
		if got := srv.Projects().Projects[id].PhaseStates["p1"]; got != want {
			t.Fatalf("phase 1 is %s, want %s", got, want)
		}
	}
	told := func(work, text string) {
		t.Helper()
		ds, err := srv.Store.Deliveries(work, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if strings.Contains(d.Text, text) {
				return
			}
		}
		t.Fatalf("%s wasn't told %q", work, text)
	}
	checks := api.SetPhaseChecks{Phase: "p1", Checks: []api.TrialCheck{{Key: "in", Title: "Sign in"}, {Key: "bad", Title: "A wrong code"}}}
	if _, err := c.SetPhaseChecks(id, checks); err == nil {
		t.Fatal("the lead wrote the verifier's checks")
	}
	if _, err := c.SetPhaseChecks(v.ID, checks); err != nil {
		t.Fatal(err)
	}
	report := func(works bool, proof string) error {
		_, err := c.PhaseTested(v.ID, api.PhaseTested{Phase: "p1", Results: []api.CheckTested{
			{Key: "in", Works: true, Saw: "Signed in", Proof: []string{proof}}, {Key: "bad", Works: works, Saw: "Let me in"}}})
		return err
	}
	if err := os.WriteFile(filepath.Join(v.Folder, "in.png"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// What it saw is kept before the phase is built, which it still isn't.
	if err := report(true, "in.png"); err != nil {
		t.Fatal(err)
	}
	state(api.PhaseBuilding)

	step := subtask(srv, id, "s1").WorkID
	if err := srv.Store.AddRepo(step, api.WorkRepo{Name: "api", Branch: "codes"}); err != nil {
		t.Fatal(err)
	}
	pr := api.PR{Number: 1, State: "OPEN", URL: "https://github.com/acme/api/pull/1", CI: "pending", Commit: "a1"}
	push := func(ci, commit, prState string) {
		t.Helper()
		pr.CI, pr.Commit, pr.State = ci, commit, prState
		if _, err := srv.Store.SetPRs(step, "api", []api.PR{pr}); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.Store.SetStage(step, api.TaskTesting, 2); err != nil {
		t.Fatal(err)
	}
	push("pending", "a1", "OPEN")
	state(api.PhaseBuilding)
	push("passing", "a1", "OPEN")
	state(api.PhaseTesting)

	if report(false, "/etc/hosts") == nil || report(false, "none.png") == nil {
		t.Fatal("took a picture that isn't one of its own")
	}
	if err := report(false, "in.png"); err != nil {
		t.Fatal(err)
	}
	state(api.PhaseFixing)
	told(id, "A wrong code (bad): Let me in")
	// A red PR doesn't hold up the results, nor the user.
	push("failing", "a2", "OPEN")
	state(api.PhaseFixing)
	if err := report(true, "in.png"); err != nil {
		t.Fatal(err)
	}
	state(api.PhaseYours)
	push("passing", "a2", "OPEN")
	state(api.PhaseYours)

	check := func(key, result, note string) {
		t.Helper()
		if _, err := c.CheckTrial(id, key, api.CheckTrial{Result: result, Note: note}); err != nil {
			t.Fatal(err)
		}
	}
	check("in", api.CheckWorks, "")
	check("bad", api.CheckWrong, "No message")
	state(api.PhaseFixing)
	told(id, "No message")
	push("passing", "a3", "OPEN")
	state(api.PhaseTesting)
	if err := report(true, "in.png"); err != nil {
		t.Fatal(err)
	}
	// The tick from before the fix stays.
	state(api.PhaseYours)
	check("bad", api.CheckWorks, "")
	state(api.PhaseReview)

	// Changed in review, it goes back; merged, it's looked at live.
	push("passing", "a4", "OPEN")
	state(api.PhaseTesting)
	if err := report(true, "in.png"); err != nil {
		t.Fatal(err)
	}
	state(api.PhaseReview)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events := listen(t, ctx, c)
	push("passing", "a4", "MERGED")
	srv.RefreshPlanPRs()
	nextEvent(t, ctx, events, "the merged phase", func(ev api.Event) bool {
		return ev.Projects != nil && ev.Projects.Projects[id].PhaseStates["p1"] == api.PhaseLive
	})
	state(api.PhaseLive)
	if _, err := c.PhaseTested(v.ID, api.PhaseTested{Phase: "p1", Live: true, Works: true, Note: "It's out"}); err != nil {
		t.Fatal(err)
	}
	state(api.PhaseDone)

	// The verifier talks to the lead, and not past it; the lead leaves it a
	// note, which isn't sent to it. It started at an empty prompt.
	if p, err := c.MessageSubtask(id, api.MessageSubtask{Key: "verifier", Text: "The flag is on"}); err != nil || !slices.Equal(p.Trial.Notes, []string{"The flag is on"}) {
		t.Fatalf("the lead's note: %+v %v", p.Trial, err)
	}
	if ds, err := srv.Store.Deliveries(v.ID, 50); err != nil || srv.FirstPrompt(v) != "" ||
		slices.ContainsFunc(ds, func(d api.Delivery) bool { return strings.Contains(d.Text, "The flag is on") }) {
		t.Fatalf("the verifier was sent %+v, first %q (%v)", ds, srv.FirstPrompt(v), err)
	}
	if _, err := c.MessageSubtask(v.ID, api.MessageSubtask{Key: "lead", Text: "Which flag?"}); err != nil {
		t.Fatal(err)
	}
	told(id, ", the verifier: Which flag?")
	if _, err := c.MessageSubtask(v.ID, api.MessageSubtask{Key: "s2", Text: "x"}); err == nil {
		t.Fatal("the verifier told a step directly")
	}
}
