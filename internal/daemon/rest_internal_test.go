package daemon

import (
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A quiet agent is only called stopped for something known to be wrong, and
// a finished step moves on by itself, once for each push.
func TestRests(t *testing.T) {
	was := restSettle
	restSettle = 0
	t.Cleanup(func() { restSettle = was })
	x := newTested(t)
	look := func(status, detail, stage string, change func(*api.PR)) api.TaskStage {
		t.Helper()
		pr := x.pr
		change(&pr)
		_, err := x.Store.SetPRs("w-s1", "api", []api.PR{pr})
		x.must(err)
		_, err = x.Store.SetStatus("w-s1", status, detail)
		x.must(err)
		x.must(x.Store.SetStage("w-s1", stage, 2))
		x.advanceProjects()
		return x.needs("w-s1")
	}
	is := func(st api.TaskStage, stage string, stopped bool, idle string) {
		t.Helper()
		if st.Stage != stage || st.Stopped != stopped || st.Idle != idle {
			t.Fatalf("%s, stopped %v, %q; want %s, %v, %q", st.Stage, st.Stopped, st.Idle, stage, stopped, idle)
		}
	}
	same := func(*api.PR) {}
	idle, built := api.StatusIdle, api.TaskVerified
	is(look(idle, api.BackgroundDetail, built, same), built, false, "Working in the background")
	is(look(idle, "", built, func(p *api.PR) { p.CI = "pending" }), built, false, "Waits for its checks")
	is(look(idle, "", built, func(p *api.PR) { p.Conflict, p.Base = true, "main" }), built, true, "Conflicts with main")
	is(look(idle, "", built, func(p *api.PR) { p.CI, p.Failing = "failing", []string{"lint"} }), built, true, "lint is failing")
	is(look(idle, api.RepliedDetail, built, func(p *api.PR) { p.Draft = true }), built, false, "Replied to you")
	is(look(idle, "", built, func(p *api.PR) { p.Draft = true }), built, true, "Agent stopped before it finished")
	is(look(api.StatusWorking, "", built, same), built, false, "")

	is(look(idle, "", built, same), api.TaskTesting, false, "")
	is(look(idle, "", api.TaskBuilding, same), api.TaskBuilding, true, "Agent stopped before it finished")
	is(look(idle, "", api.TaskBuilding, func(p *api.PR) { p.Commit = "a2" }), api.TaskTesting, false, "")

	// A joined machine leaves it to its main, which has the plan.
	_, err := x.worksForMain()
	x.must(err)
	is(look(idle, "", built, func(p *api.PR) { p.Conflict = true }), built, false, "")
}
