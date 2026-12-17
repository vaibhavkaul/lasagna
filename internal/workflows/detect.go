package workflows

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// PRState is what a poll knows of one pull request.
type PRState struct {
	URL      string
	Repo     string // the repo's short name, e.g. api
	Branch   string
	Number   int
	State    string
	Draft    bool
	CI       string
	Review   string
	Comments int
	Failing  []string
}

// Snapshot is a work's PRs and tickets as one poll saw them.
type Snapshot struct {
	PRs     map[string]PRState // by URL
	Tickets map[string]string  // key -> status
}

// Take reads a work's snapshot.
func Take(w api.Work) Snapshot {
	s := Snapshot{PRs: map[string]PRState{}, Tickets: map[string]string{}}
	for _, r := range w.Repos {
		for _, p := range r.PRs {
			s.PRs[p.URL] = PRState{URL: p.URL, Repo: r.Name, Branch: r.Branch, Number: p.Number, State: p.State,
				Draft: p.Draft, CI: p.CI, Review: p.Review, Comments: p.Comments, Failing: p.Failing}
		}
	}
	for _, p := range w.LinkedPRs {
		if _, ok := s.PRs[p.URL]; ok {
			continue
		}
		repo := p.Repo
		if i := strings.LastIndex(repo, "/"); i >= 0 {
			repo = repo[i+1:]
		}
		s.PRs[p.URL] = PRState{URL: p.URL, Repo: repo, Number: p.Number, State: p.State, Draft: p.Draft,
			CI: p.CI, Review: p.Review, Comments: p.Comments, Failing: p.Failing}
	}
	for _, t := range w.Tickets {
		s.Tickets[t.Key] = t.Status
	}
	return s
}

// Event is one trigger a work's change set off.
type Event struct {
	Trigger string
	// PR is the pull request it's about, if any.
	PR *PRState
	// Ticket and Status are the ticket it's about and its status now.
	Ticket string
	Status string
	// Why is "a PR was opened (#815)".
	Why string
	// Key is what once-per-PR counts: the PR's address, or the ticket and
	// the status it reached.
	Key string
}

// Ref is "api #815".
func (p PRState) Ref() string {
	if p.Repo == "" {
		return fmt.Sprintf("#%d", p.Number)
	}
	return fmt.Sprintf("%s #%d", p.Repo, p.Number)
}

// Diff is the triggers set off between two polls of one work.
func Diff(prev, cur Snapshot) []Event {
	var out []Event
	urls := make([]string, 0, len(cur.PRs))
	for u := range cur.PRs {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	for _, u := range urls {
		p := cur.PRs[u]
		pr := p
		ev := func(trigger, why string) {
			out = append(out, Event{Trigger: trigger, PR: &pr, Why: fmt.Sprintf("%s (#%d)", why, p.Number), Key: p.URL})
		}
		old, seen := prev.PRs[u]
		if !seen {
			if p.State == "OPEN" {
				if p.Draft {
					ev(api.TriggerPROpened, "a draft PR was opened")
				} else {
					ev(api.TriggerPROpened, "a PR was opened")
				}
			}
			continue
		}
		if old.Draft && !p.Draft && p.State == "OPEN" {
			ev(api.TriggerReadyForReview, "the PR is ready for review")
		}
		if p.Comments > old.Comments {
			n := p.Comments - old.Comments
			word := "comments"
			if n == 1 {
				word = "comment"
			}
			ev(api.TriggerReviewComments, fmt.Sprintf("%d new review %s", n, word))
		}
		if p.Review != old.Review {
			switch p.Review {
			case "CHANGES_REQUESTED":
				ev(api.TriggerChangesRequested, "changes were requested")
			case "APPROVED":
				ev(api.TriggerApproved, "the PR was approved")
			}
		}
		if p.State != old.State {
			switch p.State {
			case "MERGED":
				ev(api.TriggerMerged, "the PR was merged")
			case "CLOSED":
				ev(api.TriggerClosed, "the PR was closed without merging")
			}
		}
		if p.CI != old.CI {
			switch p.CI {
			case "failing":
				ev(api.TriggerChecksFailed, "checks failed")
			case "passing":
				ev(api.TriggerChecksPassed, "checks passed")
			}
		}
	}
	keys := make([]string, 0, len(cur.Tickets))
	for k := range cur.Tickets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		status := cur.Tickets[k]
		old, seen := prev.Tickets[k]
		switch {
		case !seen:
			out = append(out, Event{Trigger: api.TriggerTicketLinked, Ticket: k, Status: status,
				Why: fmt.Sprintf("%s was linked", k), Key: k})
		case old != "" && status != "" && !strings.EqualFold(old, status):
			out = append(out, Event{Trigger: api.TriggerTicketStatus, Ticket: k, Status: status,
				Why: fmt.Sprintf("%s moved from %s to %s", k, old, status), Key: k + "@" + strings.ToLower(status)})
		}
	}
	return out
}

// Matches reports whether a rule that is on fires for an event on a work,
// on the machine called machine.
func Matches(r api.Workflow, ev Event, w api.Work, machine string) bool {
	if !r.On || r.Trigger.Kind != ev.Trigger {
		return false
	}
	if ev.Trigger == api.TriggerTicketStatus && r.Trigger.Status != "" && !strings.EqualFold(r.Trigger.Status, ev.Status) {
		return false
	}
	return InScope(r.Scope, w, machine)
}

// InScope reports whether a work is in a rule's scope.
func InScope(sc api.WorkflowScope, w api.Work, machine string) bool {
	switch sc.Kind {
	case "", api.ScopeAny:
		return true
	case api.ScopeRepo:
		for _, r := range w.Repos {
			if strings.EqualFold(r.Name, sc.Value) {
				return true
			}
		}
		for _, p := range w.LinkedPRs {
			repo := p.Repo
			if i := strings.LastIndex(repo, "/"); i >= 0 {
				repo = repo[i+1:]
			}
			if strings.EqualFold(repo, sc.Value) {
				return true
			}
		}
		return false
	case api.ScopeTicketPrefix:
		prefix := strings.ToUpper(sc.Value)
		if prefix != "" && !strings.HasSuffix(prefix, "-") {
			prefix += "-"
		}
		for _, t := range w.Tickets {
			if strings.HasPrefix(strings.ToUpper(t.Key), prefix) {
				return true
			}
		}
		return false
	case api.ScopeMachine:
		return strings.EqualFold(sc.Value, machine)
	}
	return false
}

// OnceKey is what a once-per-PR rule counts for an event.
func OnceKey(r api.Workflow, ev Event) string {
	return r.ID + "|" + ev.Trigger + "|" + ev.Key
}

// Values are what placeholders in a message stand for.
type Values struct {
	PR, PRURL, Repo, Branch, Ticket, TicketStatus, Work, CIFailures string
}

// ValuesFor fills the placeholders' values from a work and an event.
func ValuesFor(w api.Work, ev Event) Values {
	v := Values{Work: w.Summary}
	if ev.PR != nil {
		v.PR = fmt.Sprintf("#%d", ev.PR.Number)
		v.PRURL, v.Repo, v.Branch = ev.PR.URL, ev.PR.Repo, ev.PR.Branch
		v.CIFailures = strings.Join(ev.PR.Failing, ", ")
	}
	if v.Repo == "" && len(w.Repos) > 0 {
		v.Repo, v.Branch = w.Repos[0].Name, w.Repos[0].Branch
	}
	v.Ticket, v.TicketStatus = ev.Ticket, ev.Status
	if v.Ticket == "" && len(w.Tickets) > 0 {
		v.Ticket, v.TicketStatus = w.Tickets[0].Key, w.Tickets[0].Status
	}
	if v.PR == "" {
		// A ticket's rule can still name the work's PR, if it has one open.
		for _, r := range w.Repos {
			for _, p := range r.PRs {
				if v.PR == "" && p.State == "OPEN" {
					v.PR, v.PRURL, v.Repo, v.Branch = fmt.Sprintf("#%d", p.Number), p.URL, r.Name, r.Branch
				}
			}
		}
	}
	return v
}

// Fill puts values in for a message's placeholders.
func Fill(text string, v Values) string {
	ci := v.CIFailures
	if ci == "" {
		ci = "the failing checks"
	}
	return strings.NewReplacer(
		"{pr_url}", v.PRURL, "{pr}", v.PR, "{repo}", v.Repo, "{branch}", v.Branch,
		"{ticket_status}", v.TicketStatus, "{ticket}", v.Ticket, "{work}", v.Work, "{ci_failures}", ci,
	).Replace(text)
}
