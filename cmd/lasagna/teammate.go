package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

const teammateUsage = `lasagna teammate                         how the people you work with review and write code

  lasagna teammate list                    each teammate, what their profile is built from, their top asks
  lasagna teammate show <login>            one profile: asks, how they write code, what they've blocked
  lasagna teammate add <login> [--repo r]... [--since 3m|6m|12m|24m] [--no-comments] [--no-prs] [--no-wait]
                                           build a profile from their review comments and PRs in the
                                           repos (a config repo's name or owner/name; default: the
                                           config's repos), with your gh login, kept on this Mac
  lasagna teammate add <login> --guest [--repo owner/name]... [--since 3m|6m|12m|24m]
                                           add anyone on GitHub as a guest: a profile simulated
                                           from their public reviews (default: the repos where
                                           they review most). Lasagna never posts, mentions or
                                           contacts a guest
  lasagna teammate refresh <login> [--since 3m|6m|12m|24m] [--repo r]... [--no-comments|--no-prs] [--no-wait]
                                           build a profile again; the flags change what it learns
                                           from (--repo replaces its repos), and without them it
                                           keeps what it had
  lasagna teammate rm <login>              delete a profile

  lasagna take <work> --as <login> [--helper h]
                                           get a teammate's take on a work: its plan, its changes or
                                           its PR, whichever it's at (also: lasagna prereview)

Profiles describe how someone reviews and writes code; they don't rate anyone.
`

func runTeammate(args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "-h" || sub == "--help" || sub == "help" {
		fmt.Print(teammateUsage)
		return nil
	}
	pos, flags, err := workArgs(args[min(1, len(args)):], "since", "repo")
	if err != nil {
		return err
	}
	repos, err := repeated(args, "--repo")
	if err != nil {
		return err
	}
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	login := ""
	if len(pos) > 0 {
		login = strings.TrimPrefix(pos[0], "@")
	}
	need := func() error {
		if login == "" {
			return fmt.Errorf("whose? lasagna teammate %s <login>", sub)
		}
		return nil
	}
	_, noWait := flags["no-wait"]
	switch sub {
	case "list", "ls":
		l, err := c.Teammates()
		if err != nil {
			return err
		}
		if len(l.Teammates) == 0 {
			fmt.Println("No teammates yet. Try: lasagna teammate add <github-login>")
			return nil
		}
		for _, t := range l.Teammates {
			fmt.Println(teammateLine(t))
		}
		return nil
	case "show":
		if err := need(); err != nil {
			return err
		}
		t, err := c.Teammate(login)
		if err != nil {
			return err
		}
		printTeammate(t)
		return nil
	case "add", "new":
		if err := need(); err != nil {
			return err
		}
		req := api.AddTeammate{Login: login, Repos: repos, Since: flags["since"]}
		if _, ok := flags["no-comments"]; ok {
			f := false
			req.Comments = &f
		}
		if _, ok := flags["no-prs"]; ok {
			f := false
			req.PRs = &f
		}
		if _, ok := flags["guest"]; ok {
			req.Guest = true
			if len(req.Repos) == 0 {
				l, err := c.LookUpGuest(login, req.Since, "")
				if err != nil {
					return err
				}
				if req.Repos, err = guestRepos(l); err != nil {
					return err
				}
			}
		}
		if len(req.Repos) == 0 {
			if hits, err := c.LookUpTeammate(login, req.Since); err == nil {
				for _, h := range hits.Repos {
					// The lookup lists the most active first; take the top five.
					if h.Repo != "" && h.Reviewed+h.Authored > 0 && len(req.Repos) < 5 {
						req.Repos = append(req.Repos, h.Repo)
					}
				}
			} else {
				return err
			}
			if len(req.Repos) == 0 {
				return fmt.Errorf("%s has no recent PRs or reviews in the repos Lasagna knows; name some with --repo owner/name", login)
			}
		}
		t, err := c.AddTeammate(req)
		if err != nil {
			return err
		}
		if guest(t) {
			fmt.Printf("Building %s's guest profile from their public reviews in %s.\n", teammateName(t), strings.Join(t.Repos, ", "))
		} else {
			fmt.Printf("Building %s's profile from %s.\n", teammateName(t), strings.Join(t.Repos, ", "))
		}
		return waitBuild(c, t.Login, noWait)
	case "refresh":
		if err := need(); err != nil {
			return err
		}
		req, err := refreshRequest(flags, repos)
		if err != nil {
			return err
		}
		t, err := c.RefreshTeammate(login, req)
		if err != nil {
			return err
		}
		fmt.Printf("Building %s's profile again from %s, over %s.\n", teammateName(t), strings.Join(t.Repos, ", "), teammates.SinceLabel(t.Since))
		return waitBuild(c, t.Login, noWait)
	case "rm", "remove", "delete":
		if err := need(); err != nil {
			return err
		}
		if err := c.RemoveTeammate(login); err != nil {
			return err
		}
		fmt.Printf("Removed %s.\n", login)
		return nil
	}
	fmt.Print(teammateUsage)
	return fmt.Errorf("unknown teammate command %q", sub)
}

// errInOrg means a login asked for as a guest already reviews in the
// user's org.
var errInOrg = errors.New("already in your org")

// guestRepos are the public repos a guest's profile reads by default: the
// ones the lookup ticks, or else the three where they review most. Someone
// who reviews in the user's org is a teammate, not a guest.
func guestRepos(l api.TeammateLookup) ([]string, error) {
	if l.InOrg != "" {
		fmt.Printf("%s reviews in %s, your org: add them as a teammate instead: lasagna teammate add %s\n", l.Login, l.InOrg, l.Login)
		return nil, fmt.Errorf("%s is %w (%s); add them without --guest", l.Login, errInOrg, l.InOrg)
	}
	var out []string
	for _, h := range l.Repos {
		if h.Picked && h.Repo != "" {
			out = append(out, h.Repo)
		}
	}
	if len(out) == 0 {
		hits := append([]api.TeammateRepoHit{}, l.Repos...)
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].Reviewed > hits[j].Reviewed })
		for _, h := range hits {
			if h.Repo != "" && h.Reviewed > 0 && len(out) < 3 {
				out = append(out, h.Repo)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no public reviews on GitHub to learn from; name repos with --repo owner/name", l.Login)
	}
	return out, nil
}

func guest(t api.Teammate) bool { return t.Source == api.SourceGuest }

// refreshRequest is what lasagna teammate refresh's flags change in what a
// profile learns from; no flags keep what it has.
func refreshRequest(flags map[string]string, repos []string) (api.RefreshTeammate, error) {
	req := api.RefreshTeammate{Repos: repos}
	if v, ok := flags["since"]; ok {
		since, known := teammates.ParseSince(v)
		if !known {
			return req, fmt.Errorf("--since takes 3m, 6m, 12m or 24m, not %q", v)
		}
		req.Since = since
	}
	_, noComments := flags["no-comments"]
	_, noPRs := flags["no-prs"]
	if noComments && noPRs {
		return req, errors.New("--no-comments and --no-prs leave nothing to learn from; give one")
	}
	if noComments || noPRs {
		// Turning one off turns the other back on.
		comments, prs := !noComments, !noPRs
		req.Comments, req.PRs = &comments, &prs
	}
	return req, nil
}

// repeated collects every value of a flag given more than once.
func repeated(args []string, name string) ([]string, error) {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			out = append(out, v)
			continue
		}
		if a == name {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s needs a value", name)
			}
			i++
			out = append(out, args[i])
		}
	}
	return out, nil
}

// waitBuild prints a build's progress until it finishes.
func waitBuild(c *client.Client, login string, noWait bool) error {
	if noWait {
		fmt.Printf("It builds in the background. See it with: lasagna teammate show %s\n", login)
		return nil
	}
	last := ""
	for {
		time.Sleep(time.Second)
		t, err := c.Teammate(login)
		if err != nil {
			return err
		}
		if t.Build != nil {
			if t.Build.Message != last {
				last = t.Build.Message
				fmt.Println("  " + last)
			}
			continue
		}
		if t.Error != "" {
			return errors.New(t.Error)
		}
		fmt.Printf("✓ Built from %s.\n", teammateCounts(t))
		printTeammate(t)
		return nil
	}
}

func teammateName(t api.Teammate) string {
	if t.Name != "" {
		return t.Name
	}
	return t.Login
}

func teammateCounts(t api.Teammate) string {
	return fmt.Sprintf("%d review comments and %d PRs", t.ReadComments, t.ReadPRs)
}

// teammateLine is one teammate on a line or two.
func teammateLine(t api.Teammate) string {
	head := fmt.Sprintf("%s (@%s) · %s", teammateName(t), t.Login, strings.Join(t.Repos, ", "))
	if guest(t) {
		head = fmt.Sprintf("%s (@%s) GUEST · simulated from public reviews in %s", teammateName(t), t.Login, strings.Join(t.Repos, ", "))
		if t.Strength != "" {
			head += " · " + t.Strength + " profile"
		}
	}
	switch {
	case t.Build != nil:
		head += "\n    building: " + t.Build.Message
	case t.Error != "":
		head += "\n    " + t.Error
	case t.Updated > 0:
		head += fmt.Sprintf("\n    from %s · updated %s", teammateCounts(t), ago(time.Unix(t.Updated, 0)))
	}
	var asks []string
	for i, l := range t.Asks {
		if i == 3 {
			break
		}
		asks = append(asks, l.Text)
	}
	if len(asks) > 0 {
		head += "\n    asks: " + strings.Join(asks, "; ")
	}
	return head
}

func printTeammate(t api.Teammate) {
	first := teammateName(t)
	if f := strings.Fields(first); len(f) > 0 {
		first = f[0]
	}
	fmt.Printf("%s (@%s)\n", teammateName(t), t.Login)
	if guest(t) {
		fmt.Println("GUEST · simulated from public reviews. Lasagna never posts, mentions or contacts them.")
		if t.Strength != "" {
			fmt.Printf("Profile strength: %s.\n", t.Strength)
		}
		if t.Suggested != "" {
			fmt.Println("Suggested: " + t.Suggested + ".")
		}
	}
	if t.Filtered > 0 {
		fmt.Printf("%d replies on their own PRs filtered out.\n", t.Filtered)
	}
	if t.Updated > 0 {
		fmt.Printf("From %s in %s, updated %s.\n", teammateCounts(t), strings.Join(t.Repos, ", "), ago(time.Unix(t.Updated, 0)))
	}
	if t.Capped != "" {
		fmt.Printf("Read only %s.\n", t.Capped)
	}
	section := func(title string, lines []api.ProfileLine) {
		fmt.Println("\n" + title)
		if len(lines) == 0 {
			fmt.Println("  nothing yet")
		}
		for _, l := range lines {
			line := "  - "
			if l.Count > 0 {
				line += fmt.Sprintf("(%d) ", l.Count)
			}
			line += l.Text
			if l.Mine {
				line += " [your edit]"
			}
			fmt.Println(line)
			for _, e := range l.Evidence {
				fmt.Println("      " + e)
			}
		}
	}
	section("What "+first+" asks for in reviews", t.Asks)
	section("How "+first+" writes code", t.Style)
	section("Has blocked a PR for", t.Blocks)
	if !guest(t) {
		return
	}
	if len(t.Reviews) > 0 {
		section("What "+first+" reviews", t.Reviews)
	}
	if len(t.Expertise) > 0 {
		var names []string
		for _, e := range t.Expertise {
			names = append(names, e.Name)
		}
		fmt.Println("\nExpertise\n  " + strings.Join(names, ", "))
	}
	if len(t.Fits) > 0 {
		fmt.Println("\nWhere " + first + " fits your code")
		for _, f := range t.Fits {
			mark := "good fit"
			if !f.Fit {
				mark = "outside their expertise"
			}
			fmt.Printf("  - %s: %s (%s)\n", f.Repo, f.Why, mark)
		}
	}
}

// resolveWork finds a work by id, or by a word of its summary that matches
// one work only.
func resolveWork(c *client.Client, arg string) (api.Work, error) {
	if arg == "" {
		id, err := workID("")
		if err != nil {
			return api.Work{}, err
		}
		arg = id
	}
	works, err := c.List()
	if err != nil {
		return api.Work{}, err
	}
	for _, w := range works {
		if w.ID == arg {
			return w, nil
		}
	}
	var hits []api.Work
	for _, w := range works {
		if strings.Contains(strings.ToLower(w.Summary), strings.ToLower(arg)) {
			hits = append(hits, w)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return api.Work{}, fmt.Errorf("no work matches %q", arg)
	}
	var ids []string
	for _, w := range hits {
		ids = append(ids, w.ID+" ("+w.Summary+")")
	}
	return api.Work{}, fmt.Errorf("%q matches more than one work: %s", arg, strings.Join(ids, ", "))
}

// takeStage is "on the plan", "on the changes", "on PR #815".
func takeStage(p api.PreReview) string {
	switch p.Stage {
	case api.TakePlan:
		return "on the plan"
	case api.TakeMessage:
		return "on a message"
	case api.TakePR:
		return fmt.Sprintf("on PR #%d", p.PR)
	case api.TakeChanges:
		return "on the changes"
	}
	return ""
}

func runTake(args []string) error {
	pos, flags, err := workArgs(args, "as", "helper")
	if err != nil {
		return err
	}
	if _, ok := flags["help"]; ok || len(args) > 0 && (args[0] == "-h" || args[0] == "help") {
		fmt.Print(teammateUsage)
		return nil
	}
	login := strings.TrimPrefix(flags["as"], "@")
	if login == "" {
		return errors.New("whose take? lasagna take <work> --as <login>")
	}
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	arg := ""
	if len(pos) > 0 {
		arg = strings.Join(pos, " ")
	}
	w, err := resolveWork(c, arg)
	if err != nil {
		return err
	}
	p, err := c.StartPreReview(w.ID, api.StartPreReview{Login: login, Helper: flags["helper"]})
	if err != nil {
		return err
	}
	fmt.Printf("Getting %s's take on %q...\n", login, w.Summary)
	for p.State == api.PreReviewRunning {
		time.Sleep(2 * time.Second)
		list, err := c.PreReviews(w.ID)
		if err != nil {
			return err
		}
		for _, q := range list {
			if q.ID == p.ID {
				p = q
			}
		}
	}
	printTake(p)
	if p.State == api.PreReviewFailed {
		return errors.New(p.Error)
	}
	return nil
}

func printTake(p api.PreReview) {
	name := p.Name
	if name == "" {
		name = p.Login
	}
	fmt.Printf("%s would likely say %s: %d findings\n", name, takeStage(p), len(p.Findings))
	for _, f := range p.Findings {
		where := f.File
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if where != "" {
			where += "  "
		}
		fmt.Printf("  - %s%s  (from: %q)\n", where, f.Say, f.FromText)
	}
	if len(p.Explains) > 0 {
		fmt.Println("What they meant on the PR:")
		for _, e := range p.Explains {
			fmt.Printf("  - %q\n    %s\n    %s\n", e.Comment, e.Means, e.URL)
		}
	}
	if len(p.Findings) > 0 {
		fmt.Println("Send them to the agent from the work's chat in the app or the web UI.")
	}
}
