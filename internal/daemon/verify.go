package daemon

import (
	"cmp"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/links"
)

// Each approved project gets a verifier: a task of its own whose agent the
// user talks to about testing. It opens at an empty prompt and tests a phase
// the first time when the user tells it to. It writes how the phase is
// tested, runs its PRs together, tests them and shows the user what it saw.
// The user then goes through the same checks, and only after that is the
// phase's code theirs to review. What doesn't work goes to the project's
// lead, and once that is fixed Lasagna has it tested again (retest.go).
// Once a phase is merged, it's done when it was seen working live.

// verifierNote is what a verifier's agent is told of how it works, in place
// of the workshop's note.
var verifierNote = `## You verify a project

You are the verifier of a workshop project. Its lead developer plans it and agents of their own build its steps. You find out whether what they built works, phase by phase, and show the user. They don't look at any code until a phase is verified. You never edit the project's code, push, review or merge.

**You work when the user talks to you, or when Lasagna asks you to test a phase again.** The user has you test a phase the first time. When something didn't work and the fix is in, a message starting "From Lasagna:" asks you to test that phase again: do it as if they had asked. Do what you're asked, then end your turn. Never go on to the next phase, test again or look at something live because it seems due, and leave nothing behind that wakes you later.

Whatever you're asked, first read the plan as it is now with the lasagna ` + "`subtasks_list`" + ` tool, since it may have changed since you last looked: the phases with their goal and what has to be true before the next (done_when), each step's what, check and risk, where each phase is (phase_states), your checks and how they went (trial), and what the lead developer left for you (trial's notes). Then, when it's asked for:

- **How a phase is tested.** Write it with ` + "`phase_checks`" + `, one call per phase. Read the docs and tickets the phase comes from, and the repos' own ways to run and test things.
   - Start from what the phase is for and what could go wrong, not from its PRs: about three to eight checks a phase, each something a person can do and see. Cover the main path, the riskiest thing, and that what worked before still does, also with the phase's switch off.
   - Write them for the user, who does every one by hand after you: where to go, what to press, what they should see, in plain words. For work with no screen, give the command to paste and what it prints.
   - What only shows once it's live (a deploy, an approval, real traffic) isn't a check. That is looked at after it's merged.
- **Running a phase.** The first one that isn't verified, unless they say another:

` + tryHow + `

- **Testing a phase.** Go through every check yourself, as the user will, with its PRs as they are now. Take a picture of what you saw for each and save it in this task's folder (a screenshot, or for work with no screen the real output). Then call ` + "`phase_tested`" + ` with each check's result, what you saw in a sentence, and its pictures. Record it whatever its PRs look like: a red or unfinished PR never means you keep the results to yourself. Say it works only if you saw it work. What you couldn't try (a build or a login that isn't there yet) is not_tested, with why: it goes to nobody as a problem, and the phase doesn't pass until it's tested. If only the user has what's missing, say so to them.
   - What doesn't work goes to the lead developer by itself: say what you did, what you saw and what should have happened, so they can find it without asking you.
   - When everything works, the user goes through the checks. Keep the app up until they're done.
   - Testing again after a PR changed: test what didn't work or couldn't be tested, what the change could touch, and the main path. For a merge from main alone the main path is enough. Leave out of ` + "`phase_tested`" + ` a check that worked and that you didn't do again: it keeps its result, marked as from the earlier run. Every run is kept for the user to compare. Mark again on a check whose earlier tick by the user no longer counts, and no other.
- **Looking at a merged phase live.** Look, never change: check what done_when says with what you can read (deploys, logs, a page anyone can open), and call ` + "`phase_tested`" + ` with live. Don't sign in as a customer or create anything in production. If only the user can see it, say so.

Tell the lead developer something with ` + "`subtask_message`" + `, key lead. Don't start other agents. Don't rerun test suites that CI already ran, and stop what the running app doesn't need: it runs on a computer of the user's own. Your card moves by itself. Stop with ` + "`task_needs_you`" + ` only for something only the user has: a login, a device, access. Say exactly what in a sentence, and call it with no kind once you're past it.
`

var errVerifierDoes = badRequest("this project has a verifier, which runs and tests it: leave it what you know with subtask_message, key verifier")

// verifies is the project a verifier's task is for; any other id is itself.
func (s *Server) verifies(id string) string {
	if s.Store == nil {
		return id
	}
	ps, _ := s.Store.Projects()
	for _, p := range ps.Projects {
		if p.Verifier == id && id != "" {
			return p.ID
		}
	}
	return id
}

// isVerifier says whether a task here verifies a project, of this machine or
// of its main.
func (s *Server) isVerifier(id string) bool {
	return s.verifies(id) != id || s.Store != nil && s.Store.IsVerifier(id)
}

// projectFor is the project a task leads or verifies, empty for none.
func (s *Server) projectFor(id string) api.Project {
	return s.Projects().Projects[s.verifies(id)]
}

// phasesOf is a project's phases; one without any is one phase, whose key
// is empty.
func phasesOf(p api.Project) []api.Phase {
	if len(p.Phases) == 0 {
		return []api.Phase{{Title: "The whole project"}}
	}
	return p.Phases
}

func stepsOf(p api.Project, phase string) []api.Subtask {
	return slices.DeleteFunc(slices.Clone(p.Subtasks), func(t api.Subtask) bool { return t.Phase != phase && len(p.Phases) > 0 })
}

// phaseTest is the record of testing a phase, made if there is none.
func phaseTest(t *api.Trial, key string) *api.PhaseTest {
	i := slices.IndexFunc(t.Phases, func(f api.PhaseTest) bool { return f.Key == key })
	if i < 0 {
		t.Phases = append(t.Phases, api.PhaseTest{Key: key})
		i = len(t.Phases) - 1
	}
	return &t.Phases[i]
}

func checksOf(t *api.Trial, phase string) []*api.TrialCheck {
	var out []*api.TrialCheck
	for i := range t.Checks {
		if t.Checks[i].Phase == phase {
			out = append(out, &t.Checks[i])
		}
	}
	return out
}

// settle works out from its checks whether a phase passed for the verifier
// and is verified by the user.
func settle(t *api.Trial, f *api.PhaseTest) {
	checks := checksOf(t, f.Key)
	all := func(ok func(*api.TrialCheck) bool) bool {
		return len(checks) > 0 && !slices.ContainsFunc(checks, func(c *api.TrialCheck) bool { return !ok(c) })
	}
	now := time.Now().Unix()
	if !all(func(c *api.TrialCheck) bool { return c.Tested == api.CheckWorks }) {
		f.Passed = 0
	} else if f.Passed == 0 {
		f.Passed = now
	}
	if f.Passed == 0 || !all(func(c *api.TrialCheck) bool { return c.Result == api.CheckWorks }) {
		f.Verified = 0
	} else if f.Verified == 0 {
		f.Verified = now
	}
}

// phaseBuild is how far the building of a phase is.
type phaseBuild struct {
	// finished: every step is merged or done. coded: every step has its PR
	// and its agent has finished; steps with no repo, such as a rollout,
	// come after and don't count. built: coded, and every PR is green.
	// merging: some PR has merged.
	finished, coded, built, merging bool
	// heads is each PR's last commit, by address.
	heads map[string]string
	// unchecked: an open PR shows no checks, passing or not.
	unchecked bool
}

func (s *Server) buildOf(p api.Project, phase string, stages api.TaskStages) phaseBuild {
	b := phaseBuild{finished: true, coded: true, built: true, heads: map[string]string{}}
	counted := false
	steps := stepsOf(p, phase)
	for _, t := range steps {
		prs := s.stepPRs(t)
		for _, pr := range prs {
			b.unchecked = b.unchecked || pr.State == "OPEN" && pr.CI == ""
			b.heads[pr.URL] = pr.Commit
			b.merging = b.merging || pr.State == "MERGED"
		}
		if s.subtaskFinished(t, stages) {
			counted = true
			continue
		}
		b.finished = false
		open := slices.DeleteFunc(prs, func(pr api.PR) bool { return pr.State != "OPEN" })
		if len(open) == 0 && len(t.Repos) == 0 {
			continue
		}
		counted = true
		stage := stages.Stages[t.WorkID].Stage
		ready := t.Linked && len(open) > 0 || !t.Linked && (stage == api.TaskTesting || stage == api.TaskDone)
		b.coded = b.coded && ready
		if !ready || slices.ContainsFunc(open, func(pr api.PR) bool {
			return pr.CI == "failing" || pr.CI == "pending" || pr.Conflict || pr.Commit == ""
		}) {
			b.built = false
		}
	}
	b.finished = b.finished && len(steps) > 0
	b.coded, b.built = b.coded && counted, b.built && counted
	return b
}

// stepPRs is a step's PRs that weren't closed: the one the plan names, or
// its task's.
func (s *Server) stepPRs(t api.Subtask) []api.PR {
	var out []api.PR
	add := func(pr api.PR) {
		if pr.Commit == "" {
			if v, ok := s.planPRs.Load(pr.URL); ok {
				pr = v.(api.PR)
			}
		}
		if pr.State != "CLOSED" && !slices.ContainsFunc(out, func(o api.PR) bool { return o.URL == pr.URL }) {
			out = append(out, pr)
		}
	}
	if t.PRNow != nil {
		add(*t.PRNow)
	}
	if t.WorkID == "" || t.PR != "" && t.PRNow != nil {
		return out
	}
	w, err := s.task(t.WorkID)
	if err != nil {
		return out
	}
	var mine []api.PR
	for _, r := range w.Repos {
		mine = append(mine, r.PRs...)
	}
	for _, pr := range mine {
		if t.PR == "" || pr.URL == t.PR {
			add(pr)
		}
	}
	return out
}

// findCommits looks up the last commit of the plans' open PRs that came
// without one, as from a joined machine with an older Lasagna, and says
// whether any changed.
func (s *Server) findCommits(have map[string]api.PR) bool {
	changed := false
	for _, p := range s.Projects().Projects {
		if p.Verifier == "" {
			continue
		}
		for _, t := range p.Subtasks {
			if t.Linked || t.Finished || t.WorkID == "" {
				continue
			}
			w, err := s.task(t.WorkID)
			if err != nil {
				continue
			}
			for _, r := range w.Repos {
				for _, pr := range r.PRs {
					if pr.Commit != "" || pr.State != "OPEN" {
						continue
					}
					now, ok := have[pr.URL]
					if !ok || now.Commit == "" {
						if now, err = links.PR(pr.URL); err != nil || now.Commit == "" {
							continue
						}
						have[pr.URL] = now
					}
					was, ok := s.planPRs.Swap(pr.URL, now)
					changed = changed || !ok || was.(api.PR).Commit != now.Commit || was.(api.PR).CI != now.CI
				}
			}
		}
	}
	return changed
}

// upToDate says a phase was last tested as its PRs are now. Once it's
// verified and being merged, a stack's PRs change by themselves, so that
// doesn't send it back.
func (b phaseBuild) upToDate(f api.PhaseTest) bool {
	return f.Tested != 0 && (f.Verified != 0 && b.merging || maps.Equal(f.Heads, b.heads))
}

// phaseStates is where each phase of an approved project is.
func (s *Server) phaseStates(p api.Project, stages api.TaskStages) map[string]string {
	if p.Approved == 0 {
		return nil
	}
	t := p.Trial
	if t == nil {
		t = &api.Trial{}
	}
	out := map[string]string{}
	first := true
	for _, ph := range phasesOf(p) {
		if len(stepsOf(p, ph.Key)) == 0 {
			continue
		}
		var f api.PhaseTest
		if i := slices.IndexFunc(t.Phases, func(f api.PhaseTest) bool { return f.Key == ph.Key }); i >= 0 {
			f = t.Phases[i]
		}
		st := phaseState(s.buildOf(p, ph.Key, stages), f, checksOf(t, ph.Key))
		passed := st == api.PhaseReview || st == api.PhaseLive || st == api.PhaseDone
		if st == api.PhaseTesting && !first {
			st = api.PhaseNext
		}
		first = first && passed
		out[ph.Key] = st
	}
	return out
}

func phaseState(b phaseBuild, f api.PhaseTest, checks []*api.TrialCheck) string {
	some := func(on func(*api.TrialCheck) bool) bool { return slices.ContainsFunc(checks, on) }
	switch {
	case b.finished && f.Live == api.CheckWorks:
		return api.PhaseDone
	case b.finished && f.Live == api.CheckWrong:
		return api.PhaseFixing
	case b.finished:
		return api.PhaseLive
	case f.Verified != 0 && b.merging:
		return api.PhaseReview
	case some(func(c *api.TrialCheck) bool { return c.Tested == api.CheckWrong || c.Result == api.CheckWrong }) && (!b.built || b.upToDate(f)):
		return api.PhaseFixing
	case !b.built && !(b.coded && b.upToDate(f) && f.Passed != 0):
		// A red PR doesn't undo a test that passed on the same code.
		return api.PhaseBuilding
	case !b.upToDate(f) || f.Passed == 0:
		return api.PhaseTesting
	case f.Verified == 0:
		return api.PhaseYours
	}
	return api.PhaseReview
}

// advanceVerify gives an approved project its verifier, and moves its tested
// phases on. It runs with projectMu held.
func (s *Server) advanceVerify(p api.Project, stages api.TaskStages) {
	if p.Approved == 0 || len(p.Subtasks) == 0 {
		return
	}
	lead, err := s.Store.Get(p.ID)
	if err != nil || lead.Status == api.StatusCompleted {
		return
	}
	if p.Verifier == "" {
		if stages.Stages[p.ID].Stage != api.TaskDone {
			s.openVerifier(lead, p)
		}
		return
	}
	if v, err := s.task(p.Verifier); err == nil && v.Status == api.StatusQueued {
		s.startVerifier(p)
	}
	s.advanceTrial(p.ID)
}

// advanceTrial moves a project's tested phases on, from its trial as it is
// now: the pass it's part of may have been held up since it began.
func (s *Server) advanceTrial(id string) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p := s.Projects().Projects[id]
	if p.Trial == nil {
		return
	}
	stages := s.TaskStages()
	changed, err := s.firstRuns(p, p.Trial)
	if err != nil {
		debugf("project %s: its first runs couldn't be kept: %v", p.ID, err)
		return
	}
	for i := range p.Trial.Phases {
		// A phase that got another step since is no longer seen live.
		f := &p.Trial.Phases[i]
		if f.Live != "" && !s.buildOf(p, f.Key, stages).finished {
			f.Live, f.LiveNote, changed = "", "", true
		}
		changed = s.advanceRetest(p, f, stages) || changed
	}
	if changed {
		_, _ = s.saveTrial(p.ID, p.Trial)
	}
}

func named(ph api.Phase) string {
	if ph.Key == "" {
		return "\"" + ph.Title + "\""
	}
	return ph.Key + " (" + ph.Title + ")"
}

// openVerifier makes a project's verifier and opens its session at an empty
// prompt (firstPrompt), for the user to talk to.
func (s *Server) openVerifier(lead api.Work, p api.Project) {
	named := s.newMember(p.ID, api.MemberVerifier)
	w, err := s.CreateWork(api.CreateWork{Summary: "Verifier: " + lead.Summary, ParentID: lead.ID,
		Workshop: true, Verifies: p.ID, Queue: true, Team: teamNote(named, api.MemberVerifier)})
	if err != nil {
		return
	}
	if err := s.Store.SetVerifier(p.ID, w.ID); err != nil {
		return
	}
	s.toldTeam(named, api.MemberVerifier)
	s.writeTeam(p.ID)
	s.republish(w.ID)
	_ = s.Store.SetBuildsHere(w.ID)
	s.placeLike(w.ID, lead.ID)
	p.Verifier = w.ID
	s.startVerifier(p)
	s.projectsChanged()
}

// startVerifier opens the session of a verifier that hasn't started, on the
// project's machine. One that couldn't is tried again later, as a step's
// task is. One that has started stays where it is when the project's machine
// changes: the user moves it, since that ends its session.
func (s *Server) startVerifier(p api.Project) {
	id := p.Verifier
	if !s.moves.take(id) {
		return
	}
	if !isRemote(id) && p.Machine == "" {
		_, err := s.Start(id)
		s.moves.release(id, err == nil)
		if err != nil {
			_, _ = s.NeedYou(id, api.SetNeeds{Kind: api.NeedsBlocked, Reason: cmp.Or(memberOf(p, api.MemberVerifier).Name, "The verifier") + " couldn't start: " + err.Error()})
		}
		return
	}
	go func() {
		if !isRemote(id) {
			moved, err := s.Move(id, p.Machine, false)
			s.moves.release(id, false)
			if moved.ID == "" {
				debugf("project %s: its verifier couldn't go to %s: %v", p.ID, p.Machine, err)
				return
			}
			s.advanceProjects() // starts it there
			return
		}
		_, err := s.askNodeAbout(id, http.MethodPost, "start", struct{}{})
		s.moves.release(id, false) // its machine says it started in a moment
		if err != nil {
			debugf("project %s: its verifier couldn't start there: %v", p.ID, err)
		}
	}()
}

// noteVerifier leaves the verifier something from the lead, to read when the
// user next talks to it.
func (s *Server) noteVerifier(id, text string) (api.Project, error) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, t, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	t.Notes = append(t.Notes, text)
	t.Notes = t.Notes[max(0, len(t.Notes)-20):]
	return s.saveTrial(p.ID, t)
}

// SetPhaseChecks is how one phase is tested, from the verifier.
func (s *Server) SetPhaseChecks(id string, req api.SetPhaseChecks) (api.Project, error) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, t, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	if id == p.ID && p.Verifier != "" {
		return p, errVerifierDoes
	}
	if err := hasPhase(p, req.Phase); err != nil {
		return p, err
	}
	if len(req.Checks) == 0 {
		return p, badRequest("write at least one check")
	}
	if err := cleanChecks(req.Checks, t.Checks); err != nil {
		return p, err
	}
	for i := range req.Checks {
		req.Checks[i].Phase = req.Phase
	}
	// The ones from before there were phases to test go too.
	rest := slices.DeleteFunc(t.Checks, func(c api.TrialCheck) bool { return c.Phase == req.Phase || c.Phase == "" })
	for _, c := range rest {
		if slices.ContainsFunc(req.Checks, func(n api.TrialCheck) bool { return n.Key == c.Key }) {
			return p, badRequestf("phase %s already has a check %s: give this one another key", c.Phase, c.Key)
		}
	}
	t.Checks = append(rest, req.Checks...)
	at := func(c api.TrialCheck) int { return phaseAt(p, c.Phase) }
	slices.SortStableFunc(t.Checks, func(a, b api.TrialCheck) int { return at(a) - at(b) })
	settle(t, phaseTest(t, req.Phase))
	return s.saveTrial(p.ID, t)
}

func hasPhase(p api.Project, key string) error {
	phases := phasesOf(p)
	if !slices.ContainsFunc(phases, func(ph api.Phase) bool { return ph.Key == key }) {
		if phases[0].Key == "" {
			return badRequest("this project has no phases: leave phase empty")
		}
		return badRequestf("the plan has no phase %q", key)
	}
	return nil
}

// PhaseTested is how testing a phase went, from the verifier. What doesn't
// work goes to the lead; when all of it does, the user is told.
func (s *Server) PhaseTested(id string, req api.PhaseTested) (api.Project, error) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, t, err := s.trialProject(id)
	if err != nil {
		return p, err
	}
	if id == p.ID && p.Verifier != "" {
		return p, errVerifierDoes
	}
	if err := hasPhase(p, req.Phase); err != nil {
		return p, err
	}
	ph := phasesOf(p)[max(phaseAt(p, req.Phase), 0)]
	f := phaseTest(t, req.Phase)
	note := strings.TrimSpace(req.Note)
	build := s.buildOf(p, req.Phase, s.TaskStages())
	if req.Live {
		if !build.finished {
			return p, badRequest("this phase isn't merged yet")
		}
		if note == "" {
			return p, badRequest("say in note what you saw")
		}
		f.Live, f.LiveNote = api.CheckWorks, note
		if !req.Works {
			f.Live = api.CheckWrong
			if _, err := s.deliver(p.ID, fromVerifier(p)+"phase "+named(ph)+" is merged, but it isn't right live: "+note+"\n\nFind out why. Fix it with a step in this phase (subtask_add), or tell the user when it was something else and is put right.", api.DeliveryProject); err != nil {
				return p, err
			}
		}
		return s.saveTrial(p.ID, t)
	}
	checks := checksOf(t, req.Phase)
	if len(checks) == 0 {
		return p, badRequest("this phase has no checks: write them first with phase_checks")
	}
	from := id
	if isRemote(id) {
		from = p.ID // where its pictures were put
	}
	folder := ""
	if w, err := s.Store.Get(from); err == nil {
		folder = w.Folder
	}
	var wrong []string
	seen := map[string]bool{}
	for _, r := range req.Results {
		i := slices.IndexFunc(checks, func(c *api.TrialCheck) bool { return c.Key == r.Key })
		if i < 0 || seen[r.Key] {
			return p, badRequestf("phase %s has no check %q, or it's here twice", req.Phase, r.Key)
		}
		if r.Works && r.NotTested {
			return p, badRequestf("%s can't both work and be not tested", r.Key)
		}
		seen[r.Key] = true
		c := checks[i]
		if c.Saw = strings.TrimSpace(r.Saw); c.Saw == "" {
			return p, badRequestf("say what you saw for %s", c.Key)
		}
		if c.Proof, err = proof(folder, r.Proof); err != nil {
			return p, err
		}
		c.Tested = api.CheckWorks
		if r.NotTested {
			c.Tested = api.CheckNotTested
		} else if !r.Works {
			c.Tested = api.CheckWrong
			line := "- " + c.Title + " (" + c.Key + "): " + c.Saw
			if c.Result == api.CheckWrong {
				line += " The user said: " + c.Note
			}
			wrong = append(wrong, line)
		} else if c.Result == api.CheckWrong || r.Again {
			c.Result, c.Note = "", ""
		}
	}
	for _, c := range checks {
		if !seen[c.Key] && (c.Tested != api.CheckWorks || lastTested(*f, c.Key) == 0) {
			return p, badRequestf("say how %s went too: only a check that worked before can be left out", c.Key)
		}
	}
	for _, c := range checks {
		if seen[c.Key] {
			if c.Proof, err = s.keepProof(p.ID, c.Proof); err != nil {
				return p, err
			}
		}
	}
	was := f.Passed
	f.Note, f.Tested, f.Heads = note, time.Now().Unix(), build.heads
	settle(t, f)
	addRun(t, f, seen)
	if len(wrong) > 0 {
		msg := fromVerifier(p) + "I tested phase " + named(ph) + ". This doesn't work:\n\n" + strings.Join(wrong, "\n")
		if note != "" {
			msg += "\n\n" + note
		}
		next := "Find which step each is in and pass it on with subtask_message. Lasagna has me test it again once the fixes are pushed and green. If one isn't in a PR, say so to the user."
		if failedRetests(*f) >= maxRetests {
			next = "That was the last try by itself: Lasagna asks the user how to go on. Tell them what you think is wrong and what you'd do, and wait for their answer before you pass anything on."
		}
		if _, err := s.deliver(p.ID, msg+"\n\n"+next, api.DeliveryProject); err != nil {
			return p, err
		}
	} else if was == 0 && f.Passed != 0 && f.Verified == 0 && build.coded {
		s.notice(api.Notice{Work: p.ID, Title: "Ready for you to check: " + ph.Title, Body: "It all worked for " + titled(p, api.MemberVerifier, "the verifier") + ". Go through the checks on the project's Verify page."})
	}
	defer func() { go s.advanceProjects() }()
	return s.saveTrial(p.ID, t)
}

// proof is a check's pictures, which have to be in the verifier's folder:
// the app shows them.
func proof(folder string, paths []string) ([]string, error) {
	var out []string
	root, err := filepath.EvalSymlinks(folder)
	if err != nil && len(paths) > 0 {
		return nil, err
	}
	for _, f := range paths {
		if !filepath.IsAbs(f) {
			f = filepath.Join(folder, f)
		}
		real, err := filepath.EvalSymlinks(f)
		if err != nil {
			return nil, badRequestf("there is no picture at %s", f)
		}
		if !strings.HasPrefix(real, root+string(filepath.Separator)) || !slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp"}, strings.ToLower(filepath.Ext(real))) {
			return nil, badRequestf("%s isn't a picture in this task's folder", f)
		}
		out = append(out, real)
	}
	return out, nil
}
