package teammates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Guests' tests use made-up people and repos only: Mira Kovacs (@mkovacs)
// of quill-db, Tomas Reyes (@treyes) of ripplefs, the user's org acme.

// ghFake answers gh like GitHub would, from handlers: GraphQL searches,
// users, repo stars and merged PRs by alias, and REST by endpoint.
type ghFake struct {
	mu       sync.Mutex
	queries  []string
	rest     []string
	search   func(q string, first int) (int, []map[string]any)
	user     func(login string) map[string]any
	stars    func(repo string) int
	prs      func(repo string) ([]map[string]any, error)
	restFunc func(endpoint string) ([]byte, error)
}

var (
	fakeSearchRE = regexp.MustCompile(`(\w+): search\(type: ISSUE, query: ("(?:[^"\\]|\\.)*"), first: (\d+)`)
	fakeUserRE   = regexp.MustCompile(`(\w+): repositoryOwner\(login: ("[^"]*")\)`)
	fakeStarsRE  = regexp.MustCompile(`(\w+): repository\(owner: ("[^"]*"), name: ("[^"]*")\) \{ stargazerCount`)
	fakePRsRE    = regexp.MustCompile(`repository\(owner: ("[^"]*"), name: ("[^"]*")\) \{ pullRequests`)
)

func unq(s string) string { u, _ := strconv.Unquote(s); return u }

func (f *ghFake) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(args) > 1 && args[1] == "graphql" {
		q := field(args, "query")
		f.queries = append(f.queries, q)
		data := map[string]any{}
		for _, m := range fakeSearchRE.FindAllStringSubmatch(q, -1) {
			first, _ := strconv.Atoi(m[3])
			n, nodes := f.search(unq(m[2]), first)
			if nodes == nil {
				nodes = []map[string]any{}
			}
			data[m[1]] = map[string]any{"issueCount": n, "nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}
		}
		for _, m := range fakeUserRE.FindAllStringSubmatch(q, -1) {
			data[m[1]] = f.user(unq(m[2]))
		}
		for _, m := range fakeStarsRE.FindAllStringSubmatch(q, -1) {
			data[m[1]] = map[string]any{"stargazerCount": f.stars(unq(m[2]) + "/" + unq(m[3]))}
		}
		if m := fakePRsRE.FindStringSubmatch(q); m != nil && f.prs != nil {
			nodes, err := f.prs(unq(m[1]) + "/" + unq(m[2]))
			if err != nil {
				return nil, err
			}
			data["repository"] = map[string]any{"pullRequests": map[string]any{"nodes": nodes}}
		}
		return json.Marshal(map[string]any{"data": data})
	}
	endpoint := args[3]
	f.rest = append(f.rest, endpoint)
	return f.restFunc(endpoint)
}

func useFake(t *testing.T, f *ghFake) {
	t.Helper()
	old := GH
	GH = f.run
	t.Cleanup(func() { GH = old })
}

// prNode is a PR a search found, with the reviews someone left on it.
func prNode(repo string, n int, author, lang string, reviews ...map[string]any) map[string]any {
	if reviews == nil {
		reviews = []map[string]any{}
	}
	return map[string]any{"number": n, "url": fmt.Sprintf("https://github.com/%s/pull/%d", repo, n), "title": fmt.Sprintf("Change %d", n),
		"repository": map[string]any{"nameWithOwner": repo, "primaryLanguage": map[string]any{"name": lang}},
		"author":     map[string]any{"login": author}, "labels": map[string]any{"nodes": []any{}},
		"reviews": map[string]any{"nodes": reviews}}
}

func review(state, body string, comments int) map[string]any {
	return map[string]any{"state": state, "body": body, "comments": map[string]any{"totalCount": comments}}
}

// A guest's build keeps only what they wrote on other people's PRs: their
// replies on their own PRs are left out, unread, and counted; a silent
// approval says what they review without adding to what they say.
func TestGuestCollectFiltersOwnReplies(t *testing.T) {
	f := &ghFake{
		search: func(q string, first int) (int, []map[string]any) {
			if !strings.Contains(q, "reviewed-by:mkovacs") {
				return 0, nil
			}
			return 3, []map[string]any{
				prNode("quill-db/quill", 1, "treyes", "Go", review("COMMENTED", "", 1)),
				prNode("quill-db/quill", 2, "mkovacs", "Go", review("COMMENTED", "Rebased again on main", 3)),
				prNode("quill-db/quill", 3, "lvogel", "Go", review("APPROVED", "", 0)),
			}
		},
		restFunc: func(endpoint string) ([]byte, error) {
			switch endpoint {
			case "repos/quill-db/quill/pulls/1/comments":
				return []byte(`[{"user":{"login":"mkovacs"},"html_url":"https://github.com/quill-db/quill/pull/1#r1","path":"wal/write.go","line":64,"body":"No allocations in this loop, please.","created_at":"2026-11-02T00:00:00Z"}]`), nil
			case "repos/quill-db/quill/pulls/3/reviews":
				return []byte(`[{"user":{"login":"mkovacs"},"state":"APPROVED","body":"","submitted_at":"2026-11-02T00:00:00Z"}]`), nil
			}
			return []byte(`[]`), nil
		},
	}
	useFake(t, f)
	c, err := Collect(context.Background(), Options{Login: "mkovacs", Repos: []string{"quill-db/quill"},
		Since: time.Date(2025, 12, 9, 0, 0, 0, 0, time.UTC), Comments: true, Guest: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Comments) != 1 || c.Comments[0].PR != 1 {
		t.Fatalf("comments = %+v, want only the one on PR 1", c.Comments)
	}
	if c.Filtered != 4 {
		t.Fatalf("filtered = %d, want 4 (3 line replies and a review body on their own PR)", c.Filtered)
	}
	for _, e := range f.rest {
		if strings.Contains(e, "pulls/2/") {
			t.Fatalf("read their own PR: %s", e)
		}
	}
	if strings.Contains(f.queries[0], "-author:mkovacs") {
		t.Fatalf("a guest's search leaves out their own PRs, so the filter never sees them: %s", f.queries[0])
	}
	if len(c.Reviewed) != 2 || !c.Reviewed[1].Silent || c.Reviewed[0].Silent {
		t.Fatalf("reviewed = %+v", c.Reviewed)
	}
}

func TestStrengthThresholds(t *testing.T) {
	cases := map[int]string{0: api.StrengthThin, 39: api.StrengthThin, 40: api.StrengthMedium, 149: api.StrengthMedium, 150: api.StrengthStrong, 400: api.StrengthStrong}
	for n, want := range cases {
		if got := Strength(n); got != want {
			t.Errorf("Strength(%d) = %s, want %s", n, got, want)
		}
	}
	// 38 written in 10 sampled PRs, 200 PRs in range: about 760, but a
	// build reads at most 400.
	if got := EstimateWritten(38, 10, 200); got != MaxComments {
		t.Errorf("estimate = %d, want %d", got, MaxComments)
	}
	if got := EstimateWritten(6, 30, 40); got != 8 {
		t.Errorf("estimate = %d, want 8", got)
	}
}

// A guest's lookup counts PRs reviewed per calendar year (here busy in
// 2018-19, quiet, then busy again), groups what it sampled by repo, ticks
// the suggestion's repo and the most active, and finds anyone already in
// the user's org: by a repo they review in, or by membership.
func TestLookUpGuestYearsPicksAndOrg(t *testing.T) {
	years := map[int]int{2018: 300, 2019: 280, 2020: 10, 2025: 90, 2026: 120}
	yearRE := regexp.MustCompile(`created:(\d{4})-01-01`)
	member := false
	f := &ghFake{
		search: func(q string, first int) (int, []map[string]any) {
			switch {
			case yearRE.MatchString(q):
				y, _ := strconv.Atoi(yearRE.FindStringSubmatch(q)[1])
				return years[y], nil
			case strings.HasPrefix(q, "is:pr reviewed-by:mkovacs") && first > 0:
				var nodes []map[string]any
				for i := 1; i <= 6; i++ {
					nodes = append(nodes, prNode("quill-db/quill", i, "treyes", "Go", review("COMMENTED", "Benchmarks?", 4)))
				}
				for i := 7; i <= 10; i++ {
					nodes = append(nodes, prNode("quill-db/quill-go", i, "lvogel", "Go", review("CHANGES_REQUESTED", "", 2)))
				}
				return 200, nodes
			case strings.HasPrefix(q, "is:pr commenter:mkovacs") && first > 0:
				return 1, []map[string]any{prNode("acme/api", 5, "dortiz", "Kotlin")}
			case strings.Contains(q, "repo:quill-db/quill ") && strings.Contains(q, "reviewed-by"):
				return 140, nil
			case strings.Contains(q, "repo:quill-db/quill-go ") && strings.Contains(q, "reviewed-by"):
				return 45, nil
			case strings.Contains(q, "repo:acme/api ") && strings.Contains(q, "reviewed-by"):
				return 1, nil
			case strings.Contains(q, "repo:quill-db/bench ") && strings.Contains(q, "author:mkovacs created"):
				return 12, nil
			}
			return 0, nil
		},
		restFunc: func(endpoint string) ([]byte, error) {
			switch {
			case endpoint == "users/mkovacs":
				return []byte(`{"login":"mkovacs","name":"Mira Kovacs","avatar_url":"https://avatars.example/mk"}`), nil
			case strings.HasPrefix(endpoint, "orgs/initech/members/") && member:
				return nil, nil
			}
			return nil, errors.New("gh: Not Found (HTTP 404)")
		},
	}
	useFake(t, f)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	l, err := LookUpGuest(context.Background(), GuestLookupOptions{Login: "mkovacs", Since: Since1y, Now: now,
		OwnerOrgs: []string{"acme"}, Prefer: "quill-db/bench"})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Years) != 9 || l.Years[0] != (api.YearCount{Year: 2018, Reviewed: 300}) || l.Years[3].Reviewed != 0 || l.Years[8] != (api.YearCount{Year: 2026, Reviewed: 120}) {
		t.Fatalf("years = %+v", l.Years)
	}
	if l.Written != MaxComments || l.Strength != api.StrengthStrong {
		t.Fatalf("written %d strength %s", l.Written, l.Strength)
	}
	if l.InOrg != "acme" {
		t.Fatalf("in org = %q, want acme (they comment in acme/api)", l.InOrg)
	}
	picked := map[string]string{}
	for _, h := range l.Repos {
		if h.Picked {
			picked[h.Repo] = h.Why
		}
	}
	if len(picked) != 3 || picked["quill-db/bench"] != "where the suggestion came from" || picked["quill-db/quill"] != "most reviews in the last year" {
		t.Fatalf("picked = %v (repos %+v)", picked, l.Repos)
	}
	if l.Repos[0].Repo != "quill-db/quill" || l.Repos[0].Written != 30 {
		t.Fatalf("first repo = %+v", l.Repos[0])
	}
	// No repo in the org, but a member of it.
	member = true
	l, err = LookUpGuest(context.Background(), GuestLookupOptions{Login: "mkovacs", Since: Since1y, Now: now, OwnerOrgs: []string{"initech"}})
	if err != nil {
		t.Fatal(err)
	}
	if l.InOrg != "initech" {
		t.Fatalf("in org = %q, want initech (a member)", l.InOrg)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Each ecosystem's manifest is read on disk and each dependency resolves
// to its GitHub repo through its registry (stubbed here).
func TestDepsParseAndResolve(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":              `{"dependencies":{"@petal/query":"^5","pad-it":"1"},"devDependencies":{"testkit":"1"}}`,
		"pyproject.toml":            "[project]\nname = \"svc\"\ndependencies = [\n  \"quillpy>=2\",\n  \"httpish[http2]; python_version>'3.9'\",\n]\n",
		"requirements-dev.txt":      "# tools\npytestish==8\n-r requirements.txt\n",
		"gradle/libs.versions.toml": "[versions]\nq = \"1\"\n[libraries]\nquill-client = { module = \"dev.quill:quill-client\", version.ref = \"q\" }\n",
		"app/build.gradle.kts":      "dependencies {\n  implementation(\"dev.quill:quill-server:1.0\")\n  testImplementation(\"dev.mockit:mockit:2\")\n}\n",
		"go.mod":                    "module acme/api\n\nrequire (\n\tgithub.com/quill-db/quill-go v1.2.0\n\tgithub.com/ripplefs/ripple/v2 v2.0.0 // indirect\n)\n",
		"Cargo.toml":                "[package]\nname = \"x\"\n[dependencies]\nripple-fs = \"0.3\"\n[dev-dependencies]\nfakeit = \"1\"\n",
		"infra/main.tf":             "terraform {\n  required_providers {\n    quill = { source = \"quillcorp/quill\" }\n  }\n}\n",
		"web/app.tsx":               "export {}", "web/list.tsx": "export {}", "cmd/main.go": "package main",
	})
	langs, deps := ScanRepo(dir)
	if strings.Join(langs, ",") != "TypeScript,Go,Terraform" {
		t.Fatalf("langs = %v", langs)
	}
	got := map[string]bool{}
	for _, d := range deps {
		got[d.Key()] = d.Direct
	}
	want := map[string]bool{"npm:@petal/query": true, "npm:pad-it": true, "npm:testkit": false, "pypi:quillpy": true, "pypi:httpish": true,
		"pypi:pytestish": false, "maven:dev.quill:quill-client": true, "maven:dev.quill:quill-server": true, "maven:dev.mockit:mockit": false,
		"go:github.com/quill-db/quill-go": true, "go:github.com/ripplefs/ripple/v2": false, "cargo:ripple-fs": true, "cargo:fakeit": false,
		"terraform:quillcorp/quill": true, "terraform:terraform": true}
	for k, direct := range want {
		if d, ok := got[k]; !ok || d != direct {
			t.Errorf("%s: found %v direct %v, want direct %v", k, ok, d, direct)
		}
	}
	old := Fetch
	Fetch = func(_ context.Context, u string) ([]byte, error) {
		switch u {
		case "https://registry.npmjs.org/@petal%2Fquery/latest":
			return []byte(`{"repository":{"type":"git","url":"git+https://github.com/petal-ui/query.git"}}`), nil
		case "https://registry.npmjs.org/pad-it/latest":
			return []byte(`{"repository":"github:padco/pad-it"}`), nil
		case "https://pypi.org/pypi/quillpy/json":
			return []byte(`{"info":{"project_urls":{"Funding":"https://github.com/sponsors/quill-db","Source":"https://github.com/quill-db/quillpy/tree/main"},"home_page":""}}`), nil
		case "https://pypi.org/pypi/httpish/json":
			return []byte(`{"info":{"project_urls":null,"home_page":"https://httpish.example.org"}}`), nil
		case "https://crates.io/api/v1/crates/ripple-fs":
			return []byte(`{"crate":{"repository":"https://github.com/ripplefs/ripple"}}`), nil
		}
		return nil, ErrNotFound
	}
	t.Cleanup(func() { Fetch = old })
	jvmRepos["dev.quill"] = "quill-db/quill-jvm"
	jvmRepos["dev.quill:quill-server"] = "quill-db/quill-server"
	t.Cleanup(func() { delete(jvmRepos, "dev.quill"); delete(jvmRepos, "dev.quill:quill-server") })
	resolves := map[Dep]string{
		{Eco: EcoNPM, Name: "@petal/query"}:                "petal-ui/query",
		{Eco: EcoNPM, Name: "pad-it"}:                      "padco/pad-it",
		{Eco: EcoPyPI, Name: "quillpy"}:                    "quill-db/quillpy",
		{Eco: EcoPyPI, Name: "httpish"}:                    "",
		{Eco: EcoMaven, Name: "dev.quill:quill-client"}:    "quill-db/quill-jvm",
		{Eco: EcoMaven, Name: "dev.quill:quill-server"}:    "quill-db/quill-server",
		{Eco: EcoGo, Name: "github.com/quill-db/quill-go"}: "quill-db/quill-go",
		{Eco: EcoCargo, Name: "ripple-fs"}:                 "ripplefs/ripple",
		{Eco: EcoTerraform, Name: "quillcorp/quill"}:       "quillcorp/terraform-provider-quill",
	}
	for d, want := range resolves {
		got, err := Resolve(context.Background(), d)
		if err != nil || got != want {
			t.Errorf("Resolve(%s) = %q, %v; want %q", d.Key(), got, err, want)
		}
	}
}

// fakeClock moves time on only when slept.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	slept []time.Duration
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept = append(c.slept, d)
	c.now = c.now.Add(d)
	return nil
}

// Suggestions from the user's dependencies: the top reviewers of each
// dependency's repo, never a bot, the PR's author, someone in the user's
// org or a repo of the org's own, plus featured picks; thin ones are set
// apart. GitHub's secondary limit makes the run back off, stop, and carry
// on next time where it left off.
func TestSuggestRankPacingAndResume(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	merged := clock.now.AddDate(0, -2, 0).Format(time.RFC3339)
	limited := 0
	pr := func(author string, reviewers ...string) map[string]any {
		var rs []map[string]any
		for _, r := range reviewers {
			typ := "User"
			if r == "reviewbuddy" {
				typ = "Bot" // an app with no [bot] in its login
			}
			rs = append(rs, map[string]any{"author": map[string]any{"__typename": typ, "login": r}})
		}
		return map[string]any{"mergedAt": merged, "author": map[string]any{"login": author}, "reviews": map[string]any{"nodes": rs}}
	}
	f := &ghFake{
		stars: func(repo string) int { return map[string]int{"petal-ui/query": 40000, "quill-db/quill-jvm": 900}[repo] },
		prs: func(repo string) ([]map[string]any, error) {
			if repo == "petal-ui/query" && limited < 4 {
				limited++
				return nil, errors.New("gh: You have exceeded a secondary rate limit. Please wait a few minutes before you try again. (HTTP 403)")
			}
			if repo == "petal-ui/query" {
				var nodes []map[string]any
				for i := 0; i < 5; i++ {
					nodes = append(nodes, pr("ana", "mkovacs", "dependabot[bot]", "reviewbuddy", "dortiz", "ana"))
				}
				nodes = append(nodes, pr("ana", "lvogel"), pr("ana", "lvogel"))
				return nodes, nil
			}
			return []map[string]any{pr("bo", "treyes"), pr("bo", "treyes"), pr("bo", "treyes")}, nil
		},
		user: func(login string) map[string]any {
			return map[string]any{"__typename": "User", "name": map[string]string{"mkovacs": "Mira Kovacs", "treyes": "Tomas Reyes", "dortiz": "Dana Ortiz", "hsato": "Hana Sato"}[login], "avatarUrl": "https://avatars.example/" + login}
		},
		search: func(q string, first int) (int, []map[string]any) {
			login := strings.TrimPrefix(strings.Fields(q)[1], "reviewed-by:")
			if strings.HasPrefix(q, "is:issue") {
				return map[string]int{"treyes": 60}[strings.TrimPrefix(strings.Fields(q)[1], "commenter:")], nil
			}
			if first == 0 {
				return 900, nil
			}
			if login == "treyes" {
				return 4, []map[string]any{prNode("ripplefs/ripple", 1, "bo", "Rust", review("APPROVED", "", 0))}
			}
			var nodes []map[string]any
			for i := 0; i < 10; i++ {
				nodes = append(nodes, prNode("petal-ui/query", i, "ana", "TypeScript", review("COMMENTED", "Why not a selector?", 3)))
			}
			return 300, nodes
		},
		restFunc: func(endpoint string) ([]byte, error) {
			if endpoint == "orgs/acme/members/dortiz" {
				return nil, nil
			}
			return nil, errors.New("gh: Not Found (HTTP 404)")
		},
	}
	useFake(t, f)
	oldFetch := Fetch
	Fetch = func(_ context.Context, u string) ([]byte, error) {
		switch u {
		case "https://registry.npmjs.org/@petal%2Fquery/latest":
			return []byte(`{"repository":{"url":"git+https://github.com/petal-ui/query.git"}}`), nil
		case "https://registry.npmjs.org/acme-ui/latest":
			return []byte(`{"repository":{"url":"https://github.com/acme/acme-ui"}}`), nil
		}
		return nil, ErrNotFound
	}
	t.Cleanup(func() { Fetch = oldFetch })
	jvmRepos["dev.quill"] = "quill-db/quill-jvm"
	t.Cleanup(func() { delete(jvmRepos, "dev.quill") })

	var disk SuggestState
	env := SuggestEnv{
		Repos: []OwnerRepo{
			{Name: "web", Full: "acme/web", Languages: []string{"TypeScript"}, Deps: []Dep{
				{Eco: EcoNPM, Name: "@petal/query", Direct: true}, {Eco: EcoNPM, Name: "acme-ui", Direct: true}, {Eco: EcoNPM, Name: "testkit"}}},
			{Name: "api", Full: "acme/api", Languages: []string{"Kotlin"}, Deps: []Dep{{Eco: EcoMaven, Name: "dev.quill:quill-client", Direct: true}}},
		},
		Me: "owner1", Orgs: []string{"acme"}, Clock: clock,
		Featured: []Featured{{Login: "hsato", Group: api.GuestGroupSecurity, Blurb: "supply chain", Reason: "Featured pick for security reviews", Languages: []string{"Rust"},
			Repos: []string{"quill-db/quill-jvm"}}},
		Save: func(change func(*SuggestState)) error { change(&disk); return nil },
	}
	_, err := RunSuggest(context.Background(), env, disk)
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("first run: %v, want it paused", err)
	}
	// About 2 s between requests, then 1, 2 and 4 minutes of backing off.
	var backoffs []time.Duration
	for _, d := range clock.slept {
		if d >= time.Minute {
			backoffs = append(backoffs, d)
		} else if d > 2*time.Second {
			t.Fatalf("a gap of %v", d)
		}
	}
	if fmt.Sprint(backoffs) != fmt.Sprint([]time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute}) {
		t.Fatalf("backoffs = %v", backoffs)
	}
	if disk.Run == nil || disk.Run.Done != 0 || !strings.Contains(disk.Note, "slow down") || len(disk.Suggestions) != 0 {
		t.Fatalf("saved after the pause: run %+v note %q", disk.Run, disk.Note)
	}
	if len(disk.Run.Targets) != 2 || disk.Run.Targets[0].Repo != "petal-ui/query" {
		t.Fatalf("targets = %+v (acme's own repo and dev dependencies are left out)", disk.Run.Targets)
	}
	planned := len(f.queries)

	// The next run carries on: no new plan, the rest of the repos.
	if _, err := RunSuggest(context.Background(), env, disk); err != nil {
		t.Fatal(err)
	}
	for _, q := range f.queries[planned:] {
		if strings.Contains(q, "stargazerCount") {
			t.Fatal("the next run planned again instead of carrying on")
		}
	}
	got := map[string]api.GuestSuggestion{}
	for _, s := range disk.Suggestions {
		got[s.Login] = s
	}
	if len(got) != 2 || got["mkovacs"].Reason != "Because web uses @petal/query" || got["mkovacs"].Group != api.GuestGroupFrontEnd ||
		got["mkovacs"].Strength != api.StrengthStrong || got["hsato"].Group != api.GuestGroupSecurity || !got["hsato"].Featured ||
		got["hsato"].Reason != "Because api uses quill-client" {
		t.Fatalf("suggestions = %+v", disk.Suggestions)
	}
	if len(disk.Thin) != 1 || disk.Thin[0].Login != "treyes" || disk.Thin[0].Thin != "reviews in issues" {
		t.Fatalf("thin = %+v", disk.Thin)
	}
	if disk.Run != nil || disk.Note != "" || disk.Updated != clock.Now().Unix() {
		t.Fatalf("run %+v note %q updated %d", disk.Run, disk.Note, disk.Updated)
	}
	// Once one is added (or dismissed), they leave the suggestions.
	v := disk.View([]api.Teammate{{Login: "mkovacs", Source: api.SourceGuest}}, false)
	if len(v.Suggestions) != 1 || v.Suggestions[0].Login != "hsato" || !v.New {
		t.Fatalf("view = %+v", v)
	}
}

// A guest's take, chime-in and answer are a lens from their own projects;
// a teammate's aren't.
func TestGuestPromptsAreALens(t *testing.T) {
	mira := api.Teammate{Login: "mkovacs", Name: "Mira Kovacs", Source: api.SourceGuest, Repos: []string{"quill-db/quill", "quill-db/quill-go"},
		Asks: []api.ProfileLine{{ID: "a-1", Text: "A benchmark with every perf claim"}}}
	plan := TakePrompt(mira, TakeInput{Stage: api.TakePlan})
	for _, want := range []string{"a guest simulated from their public reviews", "In quill-db, Mira has blocked", "Never claim to know", "quill-db/quill and quill-db/quill-go", "never as if they know this code"} {
		if !strings.Contains(plan, want) {
			t.Errorf("guest take prompt lacks %q:\n%s", want, plan)
		}
	}
	if !strings.Contains(ChimePrompt(mira, api.PairOnPlan), "In quill-db I'd") || !strings.Contains(AskPrompt(mira), "Never claim to know") {
		t.Error("guest chime-in or answer isn't framed as a lens")
	}
	if strings.Contains(TakePrompt(dana(), TakeInput{Stage: api.TakePlan}), "guest") {
		t.Error("a teammate's take is framed as a guest's")
	}
	if !strings.Contains(PairNote(mira), "Never name, @-mention or contact") {
		t.Error("the pairing note doesn't say never to contact a guest")
	}
}

// gh fails a GraphQL request when GitHub can't find one thing in it (a
// dependency's repo that moved); the rest of the answer is kept. Other
// errors still fail it.
func TestGraphQLKeepsDataBesideNotFound(t *testing.T) {
	answer := func(typ string) runner {
		return func(context.Context, ...string) ([]byte, error) {
			return []byte(`{"data":{"s0":{"stargazerCount":900},"s1":null},"errors":[{"type":"` + typ + `","message":"Could not resolve to a Repository with the name 'quill-db/gone'."}]}`),
				errors.New("gh: Could not resolve to a Repository with the name 'quill-db/gone'.")
		}
	}
	data, err := gqlRaw(context.Background(), answer("NOT_FOUND"), "query { }")
	if err != nil || string(data["s0"]) != `{"stargazerCount":900}` {
		t.Fatalf("data %s, err %v", data, err)
	}
	if _, err := gqlRaw(context.Background(), answer("FORBIDDEN"), "query { }"); err == nil {
		t.Fatal("a FORBIDDEN error was ignored")
	}
}
