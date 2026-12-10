package teammates

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// maxSuggested is the most reviewers suggested from ownership.
const maxSuggested = 3

// Changed is what a work changed in one repo (owner/name).
type Changed struct {
	Repo  string
	Paths []string
}

// Suggest picks the teammates whose areas cover what a work changes: each
// changed file under one of their areas in the same repo counts that
// area's weight. A repo the work touches but hasn't changed yet counts
// their areas there. The best few are suggested, with the area that won.
func Suggest(tms []api.Teammate, changed []Changed) []api.WorkReviewer {
	type scored struct {
		t     api.Teammate
		score int
		why   string
	}
	var all []scored
	for _, t := range tms {
		best, bestN, score := "", 0, 0
		for _, c := range changed {
			for _, a := range t.Areas {
				if !strings.EqualFold(a.Repo, c.Repo) {
					continue
				}
				n := 0
				if len(c.Paths) == 0 {
					n = 1
				}
				for _, p := range c.Paths {
					if strings.HasPrefix(p, a.Path) {
						n++
					}
				}
				if n == 0 {
					continue
				}
				score += n * a.Count
				if n*a.Count > bestN {
					bestN = n * a.Count
					if len(c.Paths) == 0 {
						best = "reviews in " + repoName(c.Repo)
					} else {
						best = "owns " + a.Path
					}
				}
			}
		}
		if score > 0 {
			all = append(all, scored{t, score, best})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	out := []api.WorkReviewer{}
	for _, s := range all {
		if len(out) == maxSuggested {
			break
		}
		out = append(out, api.WorkReviewer{Login: s.t.Login, Name: s.t.Name, Avatar: s.t.Avatar,
			Source: api.ReviewerSuggested, Why: s.why})
	}
	return out
}

func repoName(r string) string {
	if i := strings.LastIndex(r, "/"); i >= 0 {
		return r[i+1:]
	}
	return r
}

// Reviewers puts a work's reviewers together: suggested ones the user
// didn't take off, those asked on its PR, and those the user added.
// how maps a login to "added" or "removed".
func Reviewers(tms []api.Teammate, suggested []api.WorkReviewer, onPR []string, how map[string]string) api.WorkReviewers {
	out := api.WorkReviewers{Reviewers: []api.WorkReviewer{}}
	have := map[string]bool{}
	add := func(r api.WorkReviewer) {
		k := strings.ToLower(r.Login)
		if have[k] || how[k] == "removed" {
			return
		}
		have[k] = true
		out.Reviewers = append(out.Reviewers, r)
	}
	for _, r := range suggested {
		add(r)
	}
	for _, login := range onPR {
		if t, ok := Find(tms, login); ok {
			add(api.WorkReviewer{Login: t.Login, Name: t.Name, Avatar: t.Avatar, Source: api.ReviewerPR, Why: "asked on the PR"})
		}
	}
	var logins []string
	for l, h := range how {
		if h == "added" {
			logins = append(logins, l)
		}
		if h == "removed" {
			out.Removed = append(out.Removed, l)
		}
	}
	sort.Strings(logins)
	sort.Strings(out.Removed)
	for _, l := range logins {
		if t, ok := Find(tms, l); ok {
			// Added by hand always shows, even after being taken off.
			k := strings.ToLower(t.Login)
			if !have[k] {
				have[k] = true
				out.Reviewers = append(out.Reviewers, api.WorkReviewer{Login: t.Login, Name: t.Name, Avatar: t.Avatar, Source: api.ReviewerAdded, Why: "you added"})
			}
		}
	}
	return out
}

// Likely orders teammates for the Pre-review menu: the work's reviewers
// first, then everyone else by name.
func Likely(tms []api.Teammate, r api.WorkReviewers) []api.Teammate {
	var out []api.Teammate
	seen := map[string]bool{}
	for _, w := range r.Reviewers {
		if t, ok := Find(tms, w.Login); ok {
			out = append(out, t)
			seen[strings.ToLower(t.Login)] = true
		}
	}
	for _, t := range tms {
		if !seen[strings.ToLower(t.Login)] {
			out = append(out, t)
		}
	}
	return out
}

// Per-person caps on the CLAUDE.md section.
const (
	mdPeople = 4
	mdAsks   = 3
	mdStyle  = 2
	mdBlocks = 2
	mdItem   = 90
)

// ClaudeSection is the "Who will review this" part of a work's CLAUDE.md:
// each reviewer's top asks, style and blocks, short. Empty when there are
// none with a profile.
func ClaudeSection(tms []api.Teammate, r api.WorkReviewers) string {
	var people []api.Teammate
	for _, w := range r.Reviewers {
		if t, ok := Find(tms, w.Login); ok && len(t.Asks)+len(t.Style)+len(t.Blocks) > 0 {
			people = append(people, t)
		}
		if len(people) == mdPeople {
			break
		}
	}
	if len(people) == 0 {
		return ""
	}
	join := func(lines []api.ProfileLine, max int) string {
		var parts []string
		for _, l := range lines {
			if len(parts) == max {
				break
			}
			parts = append(parts, strings.TrimRight(oneLine(l.Text, mdItem), "."))
		}
		return strings.Join(parts, "; ")
	}
	var b strings.Builder
	b.WriteString("## Who will review this\n\n")
	b.WriteString("These teammates will likely review this work. Plan and write it the way they'd want. Don't name them in code, commits or PRs.\n\n")
	guests := false
	for _, t := range people {
		if IsGuest(t) {
			guests = true
			fmt.Fprintf(&b, "- %s, a guest (simulated from public reviews in %s: a lens from their projects, not a reviewer of this repo)\n", Display(t), Projects(t))
		} else {
			fmt.Fprintf(&b, "- %s (@%s)\n", Display(t), t.Login)
		}
		if s := join(t.Asks, mdAsks); s != "" {
			b.WriteString("  - Asks for: " + s + ".\n")
		}
		if s := join(t.Style, mdStyle); s != "" {
			b.WriteString("  - Writes: " + s + ".\n")
		}
		if s := join(t.Blocks, mdBlocks); s != "" {
			b.WriteString("  - Has blocked PRs for: " + s + ".\n")
		}
	}
	if guests {
		b.WriteString("\nGuests never see this work: never @-mention, request or contact them.\n")
	}
	return b.String()
}
