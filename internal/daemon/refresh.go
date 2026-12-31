package daemon

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/links"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// PollEvery is how often tickets and PRs are fetched when nothing changes.
const PollEvery = 60 * time.Second

func (s *Server) kickCh() chan struct{} {
	s.kickInit.Do(func() { s.kick = make(chan struct{}, 1) })
	return s.kick
}

// Refresh asks for the works' tickets and PRs to be fetched again now.
func (s *Server) Refresh() {
	select {
	case s.kickCh() <- struct{}{}:
	default: // a refresh is already due
	}
}

// Poll keeps every work's tickets and PRs up to date: every PollEvery, and
// right after a change. It runs until ctx ends.
func (s *Server) Poll(ctx context.Context) {
	t := time.NewTicker(PollEvery)
	defer t.Stop()
	for {
		s.refresh()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kickCh():
		}
	}
}

// refresh fetches tickets (one search for all works) and each repo's PRs,
// stores what changed and tells the clients. A missing tool or login is
// noted on the works it affects instead of stopping anything.
func (s *Server) refresh() {
	works, err := s.Store.List()
	if err != nil || len(works) == 0 {
		return
	}
	changed := map[string]bool{}
	problems := map[string][]string{}

	var keys []string
	seen := map[string]bool{}
	for _, w := range works {
		for _, t := range w.Tickets {
			if !seen[t.Key] {
				seen[t.Key] = true
				keys = append(keys, t.Key)
			}
		}
	}
	sort.Strings(keys)
	// Only acli can read tickets for the daemon; otherwise the agents report
	// them through ticket_link.
	if len(keys) > 0 && s.config().JiraVia() == setup.JiraACLI {
		found, err := links.Tickets(keys)
		if err != nil && !errors.Is(err, links.ErrNotFound) {
			for _, w := range works {
				if len(w.Tickets) > 0 {
					problems[w.ID] = append(problems[w.ID], "tickets: "+err.Error())
				}
			}
		}
		for _, t := range found {
			ids, _ := s.Store.UpdateTicket(t)
			for _, id := range ids {
				changed[id] = true
			}
		}
	}

	repoName := map[string]string{} // main checkout -> owner/name
	for _, w := range works {
		for _, r := range w.Repos {
			name, ok := repoName[r.Path]
			if !ok {
				n, err := links.Repo(r.Path)
				if err != nil {
					problems[w.ID] = append(problems[w.ID], r.Name+": "+err.Error())
					repoName[r.Path] = ""
					continue
				}
				name, repoName[r.Path] = n, n
			}
			if name == "" {
				continue
			}
			prs, err := links.PRs(name, r.Branch)
			if err != nil {
				problems[w.ID] = append(problems[w.ID], r.Name+" PRs: "+err.Error())
				continue
			}
			if c, _ := s.Store.SetPRs(w.ID, r.Name, prs); c {
				changed[w.ID] = true
			}
		}
	}

	// Pull requests linked by address, looked up once each.
	linkedBy := map[string][]string{} // url -> works that link it
	for _, w := range works {
		for _, p := range w.LinkedPRs {
			linkedBy[p.URL] = append(linkedBy[p.URL], w.ID)
		}
	}
	urls := make([]string, 0, len(linkedBy))
	for u := range linkedBy {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	for _, u := range urls {
		pr, err := links.PR(u)
		if err != nil {
			for _, id := range linkedBy[u] {
				problems[id] = append(problems[id], "PR "+u+": "+err.Error())
			}
			continue
		}
		pr.URL = u
		ids, _ := s.Store.UpdateLinkedPR(pr)
		for _, id := range ids {
			changed[id] = true
		}
	}

	s.refreshPlanPRs(works)

	for _, w := range works {
		if p := s.startProblem(w.ID); p != "" {
			problems[w.ID] = append([]string{p}, problems[w.ID]...)
		}
		if c, _ := s.Store.SetError(w.ID, strings.Join(problems[w.ID], "; ")); c {
			changed[w.ID] = true
		}
	}
	for id := range changed {
		// A work completed while the poll ran is gone: no update for it.
		if w, err := s.Store.Get(id); err == nil && w.Status != api.StatusCompleted {
			s.publish("updated", w)
		}
	}
	// A new PR may be what a waiting subtask can stack on, and an agent that
	// stopped since what a phase waited for.
	go s.advanceProjects()
	// The workflows see each work as the poll left it.
	if now, err := s.Store.List(); err == nil {
		s.evalWorkflows(now)
	}
	s.maybeReviewerNotes()
}
