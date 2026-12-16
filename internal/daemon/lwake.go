package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// What wakes a sleeping Lasagna machine besides the person: a change to
// one of its works' pull requests that a workflow would act on, which the
// Mac watches while the machine can't. Once awake, the agents that were
// alive when it went to sleep start again.

// resumeSettle is how long after a woken node connects its works are
// looked at: its daemon marks agents whose sessions died ended by then.
var resumeSettle = 10 * time.Second

// markAsleep records a machine as asleep, with the works whose agents were
// alive and its works' PR states, as the Mac last heard them.
func (s *Server) markAsleep(id, name string) {
	var resume []string
	seen := map[string]workflows.Snapshot{}
	for _, w := range s.lastNodeWorks(name) {
		_, local := splitRemote(w.ID)
		switch w.Status {
		case api.StatusCompleted, api.StatusEnded, api.StatusQueued:
		default:
			resume = append(resume, local)
		}
		if w.Status != api.StatusCompleted {
			seen[local] = workflows.Take(w)
		}
	}
	s.updateBox(id, func(r *boxRecord) {
		r.Machine.Asleep, r.Machine.Resume, r.Machine.Seen = true, resume, seen
	})
	s.forgetMachines()
}

// lastNodeWorks is a node's works as the main last heard them, by name.
func (s *Server) lastNodeWorks(name string) []api.Work {
	nodeWorksMu.Lock()
	defer nodeWorksMu.Unlock()
	for _, nw := range s.nodeWorksLocked() {
		if nw.name == name {
			return slices.Clone(nw.works)
		}
	}
	return nil
}

// prState looks a pull request up (a var for tests).
var prState = links.PR

// changedWhileAsleep looks at a sleeping machine's works' pull requests and
// says why it should wake: a change a workflow on that machine would fire
// on. Tickets aren't watched (only the machine can read them).
func (s *Server) changedWhileAsleep(mr *machineRecord) string {
	rules := s.activeRules()
	if len(rules) == 0 || len(mr.Seen) == 0 {
		return ""
	}
	for _, w := range s.lastNodeWorks(mr.Name) {
		_, local := splitRemote(w.ID)
		before, ok := mr.Seen[local]
		if !ok || len(before.PRs) == 0 {
			continue
		}
		now := workflows.Snapshot{PRs: map[string]workflows.PRState{}, Tickets: before.Tickets}
		for u, p := range before.PRs {
			pr, err := prState(u)
			if err != nil {
				now.PRs[u] = p
				continue
			}
			now.PRs[u] = workflows.PRState{URL: u, Repo: p.Repo, Branch: p.Branch, Number: pr.Number, State: pr.State,
				Draft: pr.Draft, CI: pr.CI, Review: pr.Review, Comments: pr.Comments, Failing: pr.Failing}
		}
		for _, ev := range workflows.Diff(before, now) {
			for _, r := range rules {
				if workflows.Matches(r, ev, w, mr.Name) {
					return r.Name + ": " + ev.Why
				}
			}
		}
	}
	return ""
}

// resumeAfterWake starts again, on a machine just woken, the agents of the
// works that were alive when it went to sleep: one the node reports ended
// (its daemon notices a lost session within seconds of starting) is
// resumed as Enter on it would be.
func (s *Server) resumeAfterWake(id string) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() || len(rec.Machine.Resume) == 0 {
		return
	}
	name := rec.Machine.Name
	n, on, err := s.nodeNamed(name)
	if err != nil || !on {
		return
	}
	// The node marks an agent whose session died ended within seconds of
	// starting; until then it still reads as it was.
	ended := func(local string) (api.Work, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: http.MethodGet, Path: "/works/" + local})
		var w api.Work
		ok := err == nil && res.Status == http.StatusOK && json.Unmarshal(res.Body, &w) == nil
		return w, ok && w.Status == api.StatusEnded
	}
	for deadline := time.Now().Add(resumeSettle); time.Now().Before(deadline); time.Sleep(time.Second) {
		if _, done := ended(rec.Machine.Resume[0]); done {
			break
		}
	}
	for _, local := range rec.Machine.Resume {
		if _, done := ended(local); done {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: http.MethodPost, Path: "/works/" + local + "/resume"})
			if err != nil || res.Status >= 300 {
				debugf("machine %s: resuming %s after waking: %v %s", name, local, err, res.Body)
			}
			cancel()
		}
	}
	s.updateBox(id, func(r *boxRecord) { r.Machine.Resume = nil })
}
