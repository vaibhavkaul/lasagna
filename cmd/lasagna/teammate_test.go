package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// lasagna teammate refresh's flags: none keep the saved settings; --since
// takes 12m and 24m; --repo can repeat; one --no-* turns the other on.
func TestRefreshFlags(t *testing.T) {
	parse := func(args ...string) (string, string, []string, string, error) {
		t.Helper()
		all := append([]string{"refresh"}, args...)
		pos, flags, err := workArgs(all[1:], "since", "repo")
		if err != nil {
			t.Fatal(err)
		}
		repos, err := repeated(all, "--repo")
		if err != nil {
			t.Fatal(err)
		}
		req, err := refreshRequest(flags, repos)
		sources := ""
		if req.Comments != nil {
			sources = map[bool]string{true: "comments", false: "prs"}[*req.Comments && !*req.PRs]
		}
		return pos[0], req.Since, req.Repos, sources, err
	}
	login, since, repos, sources, err := parse("dortiz")
	if login != "dortiz" || since != "" || repos != nil || sources != "" || err != nil {
		t.Fatalf("no flags: %q %q %v %q %v", login, since, repos, sources, err)
	}
	login, since, repos, sources, err = parse("--since", "24m", "--repo", "api", "dortiz", "--repo=acme/web", "--no-prs")
	if login != "dortiz" || since != "2y" || strings.Join(repos, ",") != "api,acme/web" || sources != "comments" || err != nil {
		t.Fatalf("flags: %q %q %v %q %v", login, since, repos, sources, err)
	}
	if _, since, _, _, _ = parse("dortiz", "--since=12m"); since != "1y" {
		t.Fatalf("12m = %q", since)
	}
	if _, _, _, _, err = parse("dortiz", "--since", "5y"); err == nil {
		t.Fatal("--since 5y was taken")
	}
	if _, _, _, _, err = parse("dortiz", "--no-prs", "--no-comments"); err == nil {
		t.Fatal("both --no-* were taken")
	}
}

// --guest without --repo reads the lookup's ticked repos, else the three
// where they review most; someone in the user's org isn't added as a guest.
func TestGuestRepos(t *testing.T) {
	l := api.TeammateLookup{Login: "mkovacs", Guest: true, Repos: []api.TeammateRepoHit{
		{Repo: "quill-db/quill", Reviewed: 41}, {Repo: "quill-db/quill-go", Reviewed: 9, Picked: true},
		{Repo: "mkovacs/bench-notes"}, {Repo: "ripple/ripplefs", Reviewed: 3}, {Repo: "a/b", Reviewed: 1}}}
	if got, err := guestRepos(l); err != nil || strings.Join(got, ",") != "quill-db/quill-go" {
		t.Fatalf("picked: %v %v", got, err)
	}
	l.Repos[1].Picked = false
	if got, err := guestRepos(l); err != nil || strings.Join(got, ",") != "quill-db/quill,quill-db/quill-go,ripple/ripplefs" {
		t.Fatalf("top three: %v %v", got, err)
	}
	l.InOrg = "acme"
	if _, err := guestRepos(l); !errors.Is(err, errInOrg) {
		t.Fatalf("in org: %v", err)
	}
}
