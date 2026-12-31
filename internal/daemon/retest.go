package daemon

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
)

// Every time a phase is tested is kept as a run that no later one changes.
// Once a phase was tested and something in it didn't work, Lasagna has the
// verifier test it again by itself: when the phase's agents have stopped and
// what they pushed is green. The user has the verifier test a phase the
// first time. After three more tries that don't get it working, it stops
// and asks the user.

const maxRetests = 3

// How long a phase has to stay as it is before Lasagna acts on it, since a
// message to an agent elsewhere takes a moment to get going; and longer when
// a PR shows no checks at all, as it does just after a push.
var (
	retestSettle  = 30 * time.Second
	retestNoCheck = 3 * time.Minute
	// leadIdle is how long the lead may sit on problems.
	leadIdle = 3 * time.Minute
)

// ---- Runs ----

// addRun keeps how a phase just went, tested being the checks that were
// tested this time. The rest comes from the run that tested it.
func addRun(t *api.Trial, f *api.PhaseTest, tested map[string]bool) {
	run := api.PhaseRun{N: 1, At: f.Tested, Commits: maps.Clone(f.Heads), Note: f.Note}
	if n := len(f.Runs); n > 0 {
		run.N = f.Runs[n-1].N + 1
	}
	for _, c := range checksOf(t, f.Key) {
		if c.Tested == "" {
			continue
		}
		rc := api.RunCheck{Key: c.Key, Title: c.Title, Result: c.Tested, Saw: c.Saw, Proof: slices.Clone(c.Proof)}
		if !tested[c.Key] {
			rc.From = lastTested(*f, c.Key)
		}
		run.Checks = append(run.Checks, rc)
	}
	f.Runs = append(f.Runs, run)
}

// lastTested is the last run that tested a check itself, 0 for none.
func lastTested(f api.PhaseTest, key string) int {
	for _, r := range slices.Backward(f.Runs) {
		for _, c := range r.Checks {
			if c.Key == key && c.From == 0 {
				return r.N
			}
		}
	}
	return 0
}

// firstRuns makes what was kept of a phase before there were runs its first
// one, and says whether there was any.
func (s *Server) firstRuns(p api.Project, t *api.Trial) (bool, error) {
	changed := false
	for i := range t.Phases {
		f := &t.Phases[i]
		if f.Tested == 0 || len(f.Runs) > 0 {
			continue
		}
		tested := map[string]bool{}
		for _, c := range checksOf(t, f.Key) {
			tested[c.Key] = true
			kept, err := s.keepProof(p.ID, c.Proof)
			if err != nil {
				return changed, err
			}
			c.Proof = kept
		}
		addRun(t, f, tested)
		run := &f.Runs[0]
		for j := range run.Checks {
			for _, c := range checksOf(t, f.Key) {
				if c.Key == run.Checks[j].Key {
					run.Checks[j].User, run.Checks[j].UserNote = c.Result, c.Note
				}
			}
		}
		changed = true
	}
	return changed, nil
}

// keepProof copies a check's pictures into the project's folder, so that the
// verifier saving over one leaves its earlier run as it was. One that is
// gone is left out.
func (s *Server) keepProof(project string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	w, err := s.Store.Get(project)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		at, err := keepPicture(w.Folder, data, path, strings.ToLower(filepath.Ext(path)))
		if err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, nil
}

var (
	pictureHash = regexp.MustCompile(`^[0-9a-f]{16}(-|$)`)
	pictureOdd  = regexp.MustCompile(`[^\pL\pN_.]+`)
)

// keepPicture saves a picture in a project's folder as "<hash>-<its name>",
// the hash 16 characters made from what it holds: another picture never
// takes its place. The app shows the name without the hash.
func keepPicture(folder string, data []byte, name, ext string) (string, error) {
	dir := filepath.Join(folder, verifiedPictures)
	name = attach.CleanName(name)
	name = pictureHash.ReplaceAllString(strings.TrimSuffix(name, filepath.Ext(name)), "")
	name = strings.Trim(pictureOdd.ReplaceAllString(name, "-"), "-.")
	if r := []rune(name); len(r) > 50 {
		name = strings.TrimRight(string(r[:50]), "-.")
	}
	if name != "" {
		name = "-" + name
	}
	sum := sha256.Sum256(data)
	at := filepath.Join(dir, hex.EncodeToString(sum[:8])+name+ext)
	if st, err := os.Stat(at); err == nil && st.Size() == int64(len(data)) {
		return at, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return at, os.WriteFile(at, data, 0o644)
}

// ---- Testing again ----

// openProblems says whether something in a phase didn't work when it was
// last tried.
func openProblems(t *api.Trial, phase string) bool {
	return slices.ContainsFunc(checksOf(t, phase), func(c *api.TrialCheck) bool {
		return c.Tested == api.CheckWrong || c.Result == api.CheckWrong
	})
}

// failedRetests counts the tries at a phase that still found something
// wrong, since it last all worked or the user last answered. One where the
// rest couldn't be tested says nothing either way.
func failedRetests(f api.PhaseTest) int {
	from := 0
	if f.Retest != nil {
		from = f.Retest.From
	}
	n := 0
	for _, r := range f.Runs {
		has := func(result string) bool {
			return slices.ContainsFunc(r.Checks, func(c api.RunCheck) bool { return c.Result == result })
		}
		switch {
		case r.N <= from:
		case has(api.CheckWrong):
			n++
		case !has(api.CheckNotTested) && !has(api.CheckUnknown):
			n = 0
		}
	}
	if from == 0 {
		n-- // the first one isn't a try again
	}
	return max(n, 0)
}

// phaseName is a phase as the user knows it.
func phaseName(p api.Project, key string) string {
	if at := phaseAt(p, key); key != "" && at >= 0 && at < len(p.Phases) {
		return "phase " + strconv.Itoa(at+1) + " (" + p.Phases[at].Title + ")"
	}
	return "the project"
}

// stoppedStep is in what a step's box says when its agent stopped with
// nothing pushed.
const stoppedStep = " was asked to fix something that didn't work"

// advanceRetest moves a tested phase with problems on: its steps' agents
// that stopped without a fix, and testing it again. It says whether the
// trial changed, and runs with trialMu held.
func (s *Server) advanceRetest(p api.Project, f *api.PhaseTest, stages api.TaskStages) bool {
	if len(f.Runs) == 0 {
		return false
	}
	b := s.buildOf(p, f.Key, stages)
	open := openProblems(p.Trial, f.Key) && !b.finished && f.Live == ""
	r := f.Retest
	if r == nil {
		if !open {
			return false
		}
		r = &api.Retest{}
	}
	was, _ := json.Marshal(f.Retest)
	f.Retest = r
	stepsWait := s.stoppedSteps(p, *f, open, stages)
	s.retest(p, f, b, open, stepsWait, stages)
	now, _ := json.Marshal(r)
	return string(was) != string(now)
}

// stoppedSteps shows the user the steps whose agent was passed a problem and
// stopped without pushing anything, and takes that back once it's no longer
// so. It says whether any step waits for the user.
func (s *Server) stoppedSteps(p api.Project, f api.PhaseTest, open bool, stages api.TaskStages) bool {
	waits := false
	last := f.Runs[len(f.Runs)-1]
	for _, t := range stepsOf(p, f.Key) {
		if t.Linked || t.WorkID == "" {
			continue
		}
		st := stages.Stages[t.WorkID]
		ours := st.Needs == api.NeedsBlocked && strings.Contains(st.Reason, stoppedStep)
		pushed := slices.ContainsFunc(s.stepPRs(t), func(pr api.PR) bool { return pr.Commit != "" && last.Commits[pr.URL] != pr.Commit })
		told := f.Retest.Told[t.Key]
		stopped := open && told != 0 && told >= last.At && !pushed && !s.subtaskFinished(t, stages)
		switch {
		case ours && !stopped:
			s.needSoon(t.WorkID, api.SetNeeds{})
		case ours || st.Needs == api.NeedsBlocked:
			waits = true
			s.settling.Delete("step " + t.WorkID) // once answered, it gets the time to go on
		case stopped && st.Needs == "" && s.agentRests(t.WorkID) &&
			s.settled("step "+t.WorkID, fmt.Sprint(told), retestSettle):
			waits = true
			s.needSoon(t.WorkID, api.SetNeeds{Kind: api.NeedsBlocked, Reason: cmp.Or(memberOf(p, t.Key).Name, "Its agent") + stoppedStep + " in " + phaseName(p, f.Key) +
				" and stopped without pushing anything. Read the last message here and answer it."})
		}
	}
	return waits
}

// retest asks the verifier to test a phase again when its fixes are in, or
// the user when that can't be done or hasn't helped.
func (s *Server) retest(p api.Project, f *api.PhaseTest, b phaseBuild, open, stepsWait bool, stages api.TaskStages) {
	r, last := f.Retest, f.Runs[len(f.Runs)-1].N
	lead := stages.Stages[p.ID]
	drop := func() {
		if r.Held != "" && lead.Reason == r.Held {
			_, _ = s.NeedYou(p.ID, api.SetNeeds{})
			lead.Needs, lead.Reason = "", ""
		}
		r.Held = ""
	}
	hold := func(why string) {
		r.Held = why
		if lead.Needs == "" {
			_, _ = s.NeedYou(p.ID, api.SetNeeds{Kind: api.NeedsBlocked, Reason: why})
		}
	}
	if a, ok := s.answered.Load(p.ID); ok && r.Held != "" && a == r.Held {
		s.answered.Delete(p.ID)
		r.Held = ""
	}
	if r.Unheard != nil && (!open || b.upToDate(*f)) {
		drop()
		r.Unheard, r.Why = nil, ""
	}
	if !open {
		drop()
		return
	}
	nobody := s.nobodyOn(p, *f, b)
	if r.Nobody != 0 {
		if r.Nobody == last && nobody {
			if r.Held != "" {
				hold(r.Held)
			}
			return
		}
		drop()
		r.Nobody = 0
	}
	if r.Held != "" && r.Unheard == nil {
		if r.From == last {
			hold(r.Held) // until the user answers
			return
		}
		drop() // the user had it tested
	}
	if failedRetests(*f) >= maxRetests {
		r.From = last
		hold(fmt.Sprintf("Fixing %s was tried %d times and it still doesn't all work. Look at what doesn't on its Verify page, then tell %s how to go on. Lasagna has it tested again after that.", phaseName(p, f.Key), maxRetests, leadName(p)))
		return
	}
	if nobody {
		s.nudgeLead(p, f, lead, hold)
		return
	}
	fresh := b.built && !b.upToDate(*f)
	if fresh && r.At != 0 && maps.Equal(r.Heads, b.heads) {
		// Asked already: it's on it, unless it went away.
		if r.Unheard == nil {
			if why := s.unheard(p.Verifier, r.At); why != "" {
				r.Unheard, r.Why = b.heads, why
				hold(cantRetest(p, f.Key, why))
			}
		} else if s.unheard(p.Verifier, 0) == "" && (r.Held == "" || !strings.HasPrefix(r.Why, notReached)) {
			// Back. What waits for a pop-up or a machine still goes in;
			// otherwise it's asked again.
			if r.Why != onPopUp && !strings.HasSuffix(r.Why, isOffline) {
				r.Heads, r.At = nil, time.Now().Unix()
			}
			drop()
			r.Unheard, r.Why = nil, ""
		}
		return
	}
	if !fresh || stepsWait || !s.phaseRests(p, f.Key) {
		return
	}
	wait := retestSettle
	if b.unchecked {
		wait = retestNoCheck
	}
	if !s.settled("phase "+p.ID+"/"+f.Key, fmt.Sprint(b.heads), wait) {
		return
	}
	if v, err := s.task(p.Verifier); err == nil && v.Status == api.StatusQueued {
		return // on its way
	}
	s.askRetest(p, f, b.heads)
}

// nobodyOn says whether what the last run found was left lying: the lead
// passed nothing on and added no step since, and no PR changed.
func (s *Server) nobodyOn(p api.Project, f api.PhaseTest, b phaseBuild) bool {
	last := f.Runs[len(f.Runs)-1]
	return maps.Equal(last.Commits, b.heads) && !slices.ContainsFunc(stepsOf(p, f.Key), func(t api.Subtask) bool {
		return t.Created >= last.At || f.Retest.Told[t.Key] >= last.At
	})
}

// nudgeLead reminds a lead that sits on a phase's problems, once a run, and
// has the user told when it stops again with them still lying there.
func (s *Server) nudgeLead(p api.Project, f *api.PhaseTest, lead api.TaskStage, hold func(string)) {
	r, last := f.Retest, f.Runs[len(f.Runs)-1]
	key := "lead " + p.ID + "/" + f.Key
	var list, titles []string
	for _, c := range checksOf(p.Trial, f.Key) {
		if c.Tested == api.CheckWrong || c.Result == api.CheckWrong {
			list, titles = append(list, "- "+c.Title+" ("+c.Key+")"), append(titles, c.Title)
		}
	}
	why := "Nobody is fixing what didn't work in " + phaseName(p, f.Key) + ": " + strings.Join(titles, "; ") + ". Tell " + leadName(p) + " how to go on."
	if lead.Needs != "" && lead.Reason == why {
		// Shown already when the daemon stopped before it noted that down.
		r.Reminded, r.Nobody, r.Held = last.N, last.N, why
		return
	}
	if lead.Needs != "" || !s.agentRests(p.ID) {
		s.settling.Delete(key)
		return
	}
	if !s.settled(key, fmt.Sprint(last.N, r.Reminded), leadIdle) {
		return
	}
	if r.Reminded == last.N {
		r.Nobody = last.N
		hold(why)
		return
	}
	msg := fmt.Sprintf(retestStart+"what didn't work in run %d of %s hasn't been passed on to anyone:\n\n%s\n\nPass each on to its step with subtask_message, or add a step for it with subtask_add. If it's for the user to decide, ask them with task_needs_you.",
		last.N, phaseName(p, f.Key), strings.Join(list, "\n"))
	sent, err := s.Store.Deliveries(p.ID, 50)
	if err != nil {
		return
	}
	// Sent already when the daemon stopped before it noted that down.
	if !slices.ContainsFunc(sent, func(d api.Delivery) bool { return d.Text == msg && d.Created >= last.At }) {
		if _, err := s.deliver(p.ID, msg, api.DeliveryUnblocked); err != nil {
			debugf("project %s: its lead couldn't be reminded: %v", p.ID, err)
		}
	}
	r.Reminded = last.N
}

func cantRetest(p api.Project, phase, why string) string {
	return "The fixes for " + phaseName(p, phase) + " are in, but " + cmp.Or(memberOf(p, api.MemberVerifier).Name, "its verifier") + " can't be asked to test them: " + why + "."
}

// askRetest sends the verifier its message for one build. A verifier on
// another machine is asked in the background, since that can take a while.
func (s *Server) askRetest(p api.Project, f *api.PhaseTest, heads map[string]string) {
	msg := retestMessage(p, *f, heads)
	if !isRemote(p.Verifier) {
		s.asked(p.ID, f, heads, s.askOnce(p.Verifier, msg, f.Retest.At), p)
		return
	}
	if _, busy := s.asking.LoadOrStore(p.ID+"/"+f.Key, true); busy {
		return
	}
	key, since := f.Key, f.Retest.At
	go func() {
		defer s.asking.Delete(p.ID + "/" + key)
		err := s.askOnce(p.Verifier, msg, since)
		s.trialMu.Lock()
		defer s.trialMu.Unlock()
		now, t, terr := s.trialProject(p.ID)
		if terr != nil || now.Verifier != p.Verifier {
			return
		}
		f := phaseTest(t, key)
		if f.Retest == nil {
			f.Retest = &api.Retest{}
		}
		s.asked(p.ID, f, heads, err, now)
		_, _ = s.saveTrial(p.ID, t)
	}()
}

// asked records how asking the verifier went.
func (s *Server) asked(id string, f *api.PhaseTest, heads map[string]string, err error, p api.Project) {
	r, lead := f.Retest, s.TaskStages().Stages[id]
	if err != nil {
		if maps.Equal(r.Unheard, heads) {
			return // told already; it's tried again
		}
		r.Unheard, r.Why, r.Held = heads, err.Error(), cantRetest(p, f.Key, err.Error())
		if lead.Needs == "" {
			_, _ = s.NeedYou(id, api.SetNeeds{Kind: api.NeedsBlocked, Reason: r.Held})
		}
		return
	}
	if r.Held != "" && lead.Reason == r.Held {
		_, _ = s.NeedYou(id, api.SetNeeds{})
	}
	r.Heads, r.At, r.Unheard, r.Why, r.Held = heads, time.Now().Unix(), nil, "", ""
}

// askOnce sends the verifier a message unless it was sent already since, as
// when the daemon stopped before it noted that down.
func (s *Server) askOnce(id, msg string, since int64) error {
	if why := s.unheard(id, 0); why != "" {
		return errors.New(why)
	}
	var sent []api.Delivery
	if isRemote(id) {
		raw, err := s.askNodeAbout(id, http.MethodGet, "deliveries", nil)
		if err != nil {
			return err
		}
		var list api.DeliveryList
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		sent = list.Deliveries
	} else {
		var err error
		if sent, err = s.Store.Deliveries(id, 50); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(sent, func(d api.Delivery) bool {
		return strings.HasPrefix(d.Text, msg) && (d.State == api.DeliverySending || d.State == api.DeliveryDelivered && d.Created >= since)
	}) {
		return nil
	}
	return s.tellTask(id, msg, api.DeliveryUnblocked)
}

// unheard says why a verifier can't take a message, or didn't get the one
// sent at since; empty when it can.
func (s *Server) unheard(id string, since int64) string {
	v, err := s.task(id)
	switch {
	case id == "" || err != nil:
		return "it's gone"
	case v.Offline:
		return v.Node + isOffline
	case v.Status == api.StatusEnded || v.Status == api.StatusCompleted:
		return "it isn't running"
	case v.StatusDetail == api.StuckDetail:
		return onPopUp
	case v.StatusDetail == api.SignedOutDetail:
		return "it's signed out"
	}
	if since == 0 || isRemote(id) {
		return ""
	}
	sent, _ := s.Store.Deliveries(id, 50)
	for _, d := range sent {
		if strings.HasPrefix(d.Text, retestStart) {
			if d.State == api.DeliveryFailed && d.Created >= since-1 {
				return notReached + " (" + d.Error + ")"
			}
			break
		}
	}
	return ""
}

const (
	retestStart = "From Lasagna: "
	notReached  = "the message didn't reach it"
	onPopUp     = "it's stuck on a pop-up in its terminal"
	isOffline   = " is offline"
)

func retestMessage(p api.Project, f api.PhaseTest, heads map[string]string) string {
	var b strings.Builder
	name := f.Key
	if at := phaseAt(p, f.Key); at >= 0 {
		name = named(phasesOf(p)[at])
	}
	fmt.Fprintf(&b, retestStart+"the fixes for phase %s are pushed and green. Test it again now, with the PRs as they are:\n\n", name)
	for _, url := range slices.Sorted(maps.Keys(heads)) {
		fmt.Fprintf(&b, "- %s at %s\n", url, heads[url])
	}
	b.WriteString("\nThis didn't work before:\n\n")
	for _, c := range checksOf(p.Trial, f.Key) {
		if c.Tested == api.CheckWrong || c.Result == api.CheckWrong {
			fmt.Fprintf(&b, "- %s (%s)\n", c.Title, c.Key)
		}
	}
	fmt.Fprintf(&b, "\nUpdate the running app first. Test those, what couldn't be tested before, what the change could touch, and the main path. A check that worked and that you leave out of `phase_tested` keeps its result from run %d or earlier. Then call `phase_tested` and end your turn.", f.Runs[len(f.Runs)-1].N)
	return b.String()
}

// ---- Whether agents rest ----

// phaseRests says whether nobody is at work on a phase: its steps' agents,
// the ones inside them, and the lead, who may be passing problems on.
func (s *Server) phaseRests(p api.Project, phase string) bool {
	if w, err := s.task(p.ID); err != nil || busy(w) || s.sending(p.ID) {
		return false
	}
	for _, t := range stepsOf(p, phase) {
		if !t.Linked && t.WorkID != "" && !s.agentRests(t.WorkID) {
			return false
		}
	}
	return true
}

func busy(w api.Work) bool { return w.Status == api.StatusWorking || w.Status == api.StatusStarting }

func (s *Server) sending(id string) bool {
	if isRemote(id) {
		return false
	}
	_, ok, err := s.Store.NextDelivery(id)
	return ok || err != nil
}

// agentRests says whether a step's agent has stopped, with nothing on its
// way to it, no question open and nobody working inside it.
func (s *Server) agentRests(id string) bool {
	w, err := s.task(id)
	if err != nil {
		return true // its work is gone or completed
	}
	if busy(w) || w.Status == api.StatusNeedsInput || s.sending(id) {
		return false
	}
	works, err := s.AllWorks()
	return err == nil && !slices.ContainsFunc(works, func(w api.Work) bool { return w.ParentID == id && busy(w) })
}

// settledSince is what something looked like, and since when.
type settledSince struct {
	as string
	at time.Time
}

// settled says whether key has looked like as for d.
func (s *Server) settled(key, as string, d time.Duration) bool {
	v, ok := s.settling.Load(key)
	if !ok || v.(settledSince).as != as {
		v = settledSince{as, time.Now()}
		s.settling.Store(key, v)
	}
	return time.Since(v.(settledSince).at) >= d
}

// needSoon stops a step for the user or lets it go on: in the background for
// one elsewhere, whose machine is asked.
func (s *Server) needSoon(id string, req api.SetNeeds) {
	if !isRemote(id) {
		_, _ = s.NeedYou(id, req)
		return
	}
	go func() {
		if _, err := s.NeedYou(id, req); err != nil {
			debugf("%s: its Needs you couldn't change: %v", id, err)
		}
	}()
}

// passedOn notes that the lead passed something on to a step, for telling
// when its agent stops without a fix.
func (s *Server) passedOn(project, key string) {
	s.trialMu.Lock()
	defer s.trialMu.Unlock()
	p, t, err := s.trialProject(project)
	if err != nil {
		return
	}
	i := slices.IndexFunc(p.Subtasks, func(t api.Subtask) bool { return t.Key == key })
	if i < 0 {
		return
	}
	f := phaseTest(t, p.Subtasks[i].Phase)
	if len(p.Phases) == 0 {
		f = phaseTest(t, "")
	}
	if len(f.Runs) == 0 || !openProblems(t, f.Key) {
		return
	}
	if f.Retest == nil {
		f.Retest = &api.Retest{}
	}
	if f.Retest.Told == nil {
		f.Retest.Told = map[string]int64{}
	}
	f.Retest.Told[key] = time.Now().Unix()
	_, _ = s.saveTrial(p.ID, t)
}
