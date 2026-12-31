package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

func init() { retestSettle, retestNoCheck, leadIdle = 0, 0, 0 }

// tested is an approved project of one step with a green PR, and its
// verifier.
type tested struct {
	*Server
	t      *testing.T
	folder string // the verifier's
	pr     api.PR
}

func newTested(t *testing.T) *tested {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	x := &tested{Server: &Server{Store: db, StateDir: dir}, t: t, folder: filepath.Join(dir, "w-v"),
		pr: api.PR{Number: 1, State: "OPEN", URL: "https://github.com/acme/api/pull/1", CI: "passing", Commit: "a1"}}
	x.wire()
	for _, id := range []string{"w-lead", "w-v", "w-s1"} {
		folder := filepath.Join(dir, id)
		x.must(os.MkdirAll(folder, 0o755))
		_, err := db.Insert(api.Work{ID: id, Summary: id, Folder: folder, Session: id, Status: api.StatusRunning})
		x.must(err)
	}
	x.must(db.SetStage("w-lead", api.TaskBuilding, 1))
	x.must(db.SetStage("w-s1", api.TaskTesting, 1))
	x.must(db.SetPlan("w-lead", "", 1))
	x.must(db.ApprovePlan("w-lead", 1))
	x.must(db.SetVerifier("w-lead", "w-v"))
	x.must(db.AddSubtask("w-lead", api.Subtask{Key: "s1", Title: "Codes", WorkID: "w-s1", Repos: []string{"api"}}))
	x.must(db.AddRepo("w-s1", api.WorkRepo{Name: "api", Branch: "codes"}))
	x.push("a1")
	_, err = x.SetPhaseChecks("w-v", api.SetPhaseChecks{Checks: []api.TrialCheck{{Key: "in", Title: "Sign in"}, {Key: "bad", Title: "A wrong code"}}})
	x.must(err)
	return x
}

func (x *tested) wire() {
	x.Screen = func(api.Work) ([]string, error) { return idleScreen, nil }
	x.TypeInto = func(api.Work, string) error { return nil }
}

func (x *tested) must(err error) {
	x.t.Helper()
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *tested) push(commit string) {
	x.t.Helper()
	x.pr.Commit = commit
	_, err := x.Store.SetPRs("w-s1", "api", []api.PR{x.pr})
	x.must(err)
}

func (x *tested) report(rs ...api.CheckTested) api.PhaseTest {
	x.t.Helper()
	p, err := x.PhaseTested("w-v", api.PhaseTested{Results: rs})
	x.must(err)
	return p.Trial.Phases[0]
}

// asked advances the project until every message is in, and counts the ones
// to the verifier.
func (x *tested) asked(want int, when string) {
	x.t.Helper()
	x.quiet()
	for range 3 {
		x.advanceProjects()
	}
	ds, err := x.Store.Deliveries("w-v", 50)
	x.must(err)
	if len(ds) != want {
		x.t.Fatalf("%s: the verifier was asked %d times, want %d: %+v", when, len(ds), want, ds)
	}
	x.quiet()
}

func (x *tested) quiet() {
	x.t.Helper()
	waitFor(x.t, "the messages in", func() bool { return !x.sending("w-lead") && !x.sending("w-s1") && !x.sending("w-v") })
}

func (x *tested) needs(id string) api.TaskStage { return x.TaskStages().Stages[id] }

var (
	inWorks  = api.CheckTested{Key: "in", Works: true, Saw: "Signed in"}
	badFails = api.CheckTested{Key: "bad", Saw: "Let me in"}
	badWorks = api.CheckTested{Key: "bad", Works: true, Saw: "Refused"}
)

// Each time a phase is tested is kept as it was: its pictures when the
// verifier saves over them, the user's word with the run it was about, a
// check left out as from its earlier run. What couldn't be tested goes to
// nobody and keeps the phase from passing.
func TestPhaseRuns(t *testing.T) {
	x := newTested(t)
	shot := func(what string) { x.must(os.WriteFile(filepath.Join(x.folder, "in.png"), []byte(what), 0o644)) }
	shot("first")
	in, untried := inWorks, api.CheckTested{Key: "bad", NotTested: true, Saw: "The build isn't there yet"}
	in.Proof = []string{"in.png"}
	x.report(in, untried)
	if st := x.Projects().Projects["w-lead"].PhaseStates[""]; st != api.PhaseTesting {
		t.Fatalf("not all tested, and the phase is %s", st)
	}
	if ds, _ := x.Store.Deliveries("w-lead", 5); len(ds) != 0 {
		t.Fatalf("the lead was told of a check nobody tried: %+v", ds)
	}

	// What an older Lasagna kept is its first run.
	trial := x.Projects().Projects["w-lead"].Trial
	trial.Phases[0].Runs = nil
	x.must(x.Store.SetTrial("w-lead", trial, 1))
	if _, err := x.CheckTrial("w-lead", "in", api.CheckTrial{Result: api.CheckWrong, Note: "Too slow"}); err != nil {
		t.Fatal(err)
	}
	shot("second")
	x.push("a2")
	if _, err := x.PhaseTested("w-v", api.PhaseTested{Results: []api.CheckTested{inWorks}}); err == nil {
		t.Fatal("left out a check that never worked")
	}
	x.report(in, badWorks)
	f := x.report(badFails)

	pic := func(c api.RunCheck) string { b, _ := os.ReadFile(c.Proof[0]); return string(b) }
	one, two, three := f.Runs[0], f.Runs[1], f.Runs[2]
	if one.N != 1 || one.Commits[x.pr.URL] != "a1" || one.Checks[0].User != api.CheckWrong || one.Checks[0].UserNote != "Too slow" ||
		pic(one.Checks[0]) != "first" || one.Checks[1].Result != api.CheckNotTested {
		t.Fatalf("run 1 = %+v", one)
	}
	if two.Commits[x.pr.URL] != "a2" || pic(two.Checks[0]) != "second" || two.Checks[0].User != "" || two.Checks[1].Result != api.CheckWorks {
		t.Fatalf("run 2 = %+v", two)
	}
	if c := three.Checks[0]; three.N != 3 || c.From != 2 || c.Result != api.CheckWorks || three.Checks[1].From != 0 || three.Checks[1].Result != api.CheckWrong {
		t.Fatalf("run 3 = %+v", three)
	}
}

// A phase with problems is tested again once per build, when its fixes are
// green and nobody works on it, also over a restart. The user has it tested
// the first time, and is asked after three tries, or when the verifier
// isn't there.
func TestRetestLoop(t *testing.T) {
	x := newTested(t)
	x.asked(0, "before the user had it tested")
	x.report(inWorks, badFails)
	x.asked(0, "before a fix")
	x.pr.CI = "pending"
	x.push("a2")
	x.asked(0, "while its checks run")
	x.pr.CI = "passing"
	x.push("a2")
	status := func(id, st string) { _, err := x.Store.SetStatus(id, st, ""); x.must(err) }
	status("w-s1", api.StatusWorking)
	x.asked(0, "while its agent works")
	status("w-s1", api.StatusRunning)
	x.asked(1, "fixed")

	// Stopped before it noted that the message went out.
	trial := x.Projects().Projects["w-lead"].Trial
	trial.Phases[0].Retest = nil
	x.must(x.Store.SetTrial("w-lead", trial, 1))
	x.Server = &Server{Store: x.Store, StateDir: x.StateDir}
	x.wire()
	x.asked(1, "after a restart")

	x.report(inWorks, badFails)
	x.push("a3")
	x.asked(2, "a second fix")
	x.report(inWorks, api.CheckTested{Key: "bad", NotTested: true, Saw: "No build"})
	x.report(inWorks, badFails)
	if x.advanceProjects(); strings.Contains(x.needs("w-lead").Reason, "times") {
		t.Fatalf("asked the user after two: %+v", x.needs("w-lead"))
	}
	x.push("a4")
	x.asked(3, "a third fix")
	x.report(inWorks, badFails)
	x.push("a5")
	x.asked(3, "after three tries")
	if n := x.needs("w-lead"); n.Needs != api.NeedsBlocked || !strings.Contains(n.Reason, "3 times") {
		t.Fatalf("the user wasn't asked: %+v", n)
	}
	_, err := x.NeedYou("w-lead", api.SetNeeds{ByUser: true, Note: "Try the other way"})
	x.must(err)
	x.asked(4, "once the user answered")

	x.report(inWorks, badFails)
	status("w-v", api.StatusEnded)
	x.push("a6")
	x.asked(4, "with no verifier running")
	if n := x.needs("w-lead"); n.Needs != api.NeedsBlocked || !strings.Contains(n.Reason, "isn't running") {
		t.Fatalf("the user wasn't told: %+v", n)
	}
	status("w-v", api.StatusRunning)
	x.asked(5, "with it back")
	if n := x.needs("w-lead"); n.Needs != "" {
		t.Fatalf("still asks: %+v", n)
	}
}

// A step whose agent was passed a problem and stopped with nothing pushed
// needs the user, until something is.
func TestStoppedWithoutAFix(t *testing.T) {
	x := newTested(t)
	x.report(inWorks, badFails)
	x.asked(0, "before a fix")
	if n := x.needs("w-s1"); n.Needs != "" {
		t.Fatalf("nobody asked it for anything: %+v", n)
	}
	_, err := x.MessageSubtask("w-lead", api.MessageSubtask{Key: "s1", Text: "A wrong code gets in"})
	x.must(err)
	x.asked(0, "stopped")
	if n := x.needs("w-s1"); n.Needs != api.NeedsBlocked {
		t.Fatalf("stopped = %+v", n)
	}
	x.push("a2")
	x.asked(1, "pushed")
	if n := x.needs("w-s1"); n.Needs != "" {
		t.Fatalf("pushed = %+v", n)
	}
}

// The user's tick goes through while a pass over the projects is held up
// starting a task, and the pass doesn't put back what was there before.
func TestTickDuringASlowPass(t *testing.T) {
	x := newTested(t)
	x.report(inWorks, badFails)
	x.quiet()
	_, err := x.Store.SetStatus("w-v", api.StatusQueued, "")
	x.must(err)
	x.changing.Lock() // starting the verifier waits for this
	passed := make(chan struct{})
	go func() { x.advanceProjects(); close(passed) }()
	waitFor(t, "the pass to start the verifier", func() bool {
		x.moves.mu.Lock()
		defer x.moves.mu.Unlock()
		return x.moves.busy["w-v"]
	})
	ticked := make(chan error, 1)
	go func() {
		_, err := x.CheckTrial("w-lead", "in", api.CheckTrial{Result: api.CheckWorks})
		ticked <- err
	}()
	select {
	case err = <-ticked:
	case <-time.After(5 * time.Second):
		t.Error("the tick waited for the pass")
	}
	_, serr := x.Store.SetStatus("w-v", api.StatusRunning, "") // so that nothing really starts
	x.changing.Unlock()
	<-passed
	x.must(serr)
	x.must(err)
	if c := x.Projects().Projects["w-lead"].Trial.Checks[0]; c.Result != api.CheckWorks {
		t.Fatalf("after the pass: %+v", c)
	}
}

// A lead that sits on what didn't work is reminded once, also over a
// restart, and then the user hears that nobody is fixing it, until it's
// passed on.
func TestNobodyOnAProblem(t *testing.T) {
	x := newTested(t)
	x.report(inWorks, badFails)
	x.quiet()
	x.advanceProjects()
	reminders := func() (n int) {
		ds, err := x.Store.Deliveries("w-lead", 50)
		x.must(err)
		for _, d := range ds {
			if strings.HasPrefix(d.Text, retestStart) && strings.Contains(d.Text, "A wrong code (bad)") && !strings.Contains(d.Text, "Sign in") {
				n++
			}
		}
		return n
	}
	x.quiet()
	trial := x.Projects().Projects["w-lead"].Trial
	trial.Phases[0].Retest = nil // stopped before it noted the reminder
	x.must(x.Store.SetTrial("w-lead", trial, 1))
	x.asked(0, "left lying")
	if n := x.needs("w-lead"); reminders() != 1 || n.Needs != api.NeedsBlocked || !strings.Contains(n.Reason, "A wrong code") {
		t.Fatalf("%d reminders, %+v", reminders(), n)
	}
	_, err := x.NeedYou("w-lead", api.SetNeeds{ByUser: true})
	x.must(err)
	if x.asked(0, "answered"); x.needs("w-lead").Needs != "" || reminders() != 1 {
		t.Fatalf("asked again: %+v", x.needs("w-lead"))
	}

	x.report(inWorks, badFails)
	x.asked(0, "left lying again")
	x.asked(0, "after the reminder")
	if x.needs("w-lead").Needs == "" {
		t.Fatal("the user wasn't told of the second run")
	}
	_, err = x.MessageSubtask("w-lead", api.MessageSubtask{Key: "s1", Text: "A wrong code gets in"})
	x.must(err)
	if x.asked(0, "passed on"); x.needs("w-lead").Needs != "" {
		t.Fatalf("still asks: %+v", x.needs("w-lead"))
	}
}
