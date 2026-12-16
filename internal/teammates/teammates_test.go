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

// fakeGH serves canned GitHub answers by endpoint and page, and records
// the searches it was asked and every call.
type fakeGH struct {
	mu       sync.Mutex
	searches []string
	calls    [][]string
	// reviewed and authored are how many PRs each search finds.
	reviewed, authored int
	// perPR is how many comments by the person each reviewed PR has.
	perPR int
	// limitOnce makes the first call to an endpoint ending so answer with
	// a rate limit.
	limitOnce string
	limited   bool
}

func field(args []string, key string) string {
	for i, a := range args {
		if a == "-f" && i+1 < len(args) && strings.HasPrefix(args[i+1], key+"=") {
			return strings.TrimPrefix(args[i+1], key+"=")
		}
	}
	return ""
}

var gqlSearchRE = regexp.MustCompile(`(\w+): search\(type: ISSUE, query: ("(?:[^"\\]|\\.)*"), first: (\d+)(?:, after: ("[^"]*"))?\)`)

func (f *fakeGH) graphql(query string) ([]byte, error) {
	data := map[string]any{"rateLimit": map[string]any{"remaining": 4000, "resetAt": "2026-12-04T20:00:00Z"}}
	for _, m := range gqlSearchRE.FindAllStringSubmatch(query, -1) {
		q, _ := strconv.Unquote(m[2])
		first, _ := strconv.Atoi(m[3])
		offset := 0
		if m[4] != "" {
			c, _ := strconv.Unquote(m[4])
			offset, _ = strconv.Atoi(c)
		}
		f.searches = append(f.searches, q)
		n := f.reviewed
		if strings.Contains(q, "author:dortiz created") {
			n = f.authored
		}
		var nodes []map[string]any
		for i := offset; i < min(offset+first, n); i++ {
			nodes = append(nodes, map[string]any{"number": i + 1, "url": fmt.Sprintf("https://github.com/acme/api/pull/%d", i+1),
				"repository": map[string]any{"nameWithOwner": "acme/api"}})
		}
		end := offset + len(nodes)
		data[m[1]] = map[string]any{"issueCount": n, "nodes": nodes,
			"pageInfo": map[string]any{"hasNextPage": end < n, "endCursor": strconv.Itoa(end)}}
	}
	return json.Marshal(map[string]any{"data": data})
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	if f.limitOnce != "" && !f.limited && strings.HasSuffix(args[len(args)-1], "page=1") && strings.Contains(strings.Join(args, " "), f.limitOnce) {
		f.limited = true
		f.mu.Unlock()
		return nil, errors.New("gh: gh: API rate limit exceeded for user ID 1234. (HTTP 403) request ID AB12:CD34 timestamp 2026-12-04 19:00:00 UTC")
	}
	f.mu.Unlock()
	if len(args) > 1 && args[1] == "rate_limit" {
		reset := now().Add(30 * time.Second).Unix()
		return []byte(fmt.Sprintf(`{"resources":{"core":{"remaining":0,"reset":%d},"search":{"remaining":30,"reset":%d}}}`, reset, reset)), nil
	}
	if len(args) > 1 && args[1] == "graphql" {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.graphql(field(args, "query"))
	}
	endpoint := args[3]
	page := 1
	fmt.Sscanf(field(args, "page"), "%d", &page)
	switch {
	case endpoint == "users/dortiz":
		return []byte(`{"login":"dortiz","name":"Dana Ortiz","avatar_url":"https://avatars.example/u/1"}`), nil
	case strings.HasSuffix(endpoint, "/comments"):
		var pr int
		fmt.Sscanf(endpoint, "repos/acme/api/pulls/%d/comments", &pr)
		var list []map[string]any
		if page == 1 {
			// A full page: 100 by someone else, so a second page is read.
			for i := 0; i < 100; i++ {
				list = append(list, map[string]any{"user": map[string]any{"login": "pshah"}, "body": "nit", "created_at": "2026-11-01T00:00:00Z"})
			}
		} else {
			for i := 0; i < f.perPR; i++ {
				list = append(list, map[string]any{"user": map[string]any{"login": "dortiz"}, "path": "billing/webhooks/send.go", "line": 10 + i,
					"body": "Log this error path.", "created_at": "2026-11-02T00:00:00Z",
					"html_url": fmt.Sprintf("https://github.com/acme/api/pull/%d#discussion_r%d", pr, i)})
			}
			// Too old for the range: left out.
			list = append(list, map[string]any{"user": map[string]any{"login": "dortiz"}, "body": "old", "created_at": "2020-01-01T00:00:00Z",
				"html_url": "https://github.com/acme/api/pull/1#old"})
		}
		b, _ := json.Marshal(list)
		return b, nil
	case strings.HasSuffix(endpoint, "/reviews"):
		var pr int
		fmt.Sscanf(endpoint, "repos/acme/api/pulls/%d/reviews", &pr)
		b, _ := json.Marshal([]map[string]any{{"user": map[string]any{"login": "dortiz"}, "state": "CHANGES_REQUESTED", "body": "",
			"submitted_at": "2026-11-02T00:00:00Z", "html_url": fmt.Sprintf("https://github.com/acme/api/pull/%d#pullrequestreview-1", pr)}})
		return b, nil
	case strings.HasSuffix(endpoint, "/files"):
		return []byte(`[{"filename":"billing/invoice.go"},{"filename":"billing/invoice_test.go"}]`), nil
	case strings.HasPrefix(endpoint, "repos/acme/api/pulls/"):
		return []byte(`{"title":"Retry webhooks","body":"What changed, how it was tested.","additions":120,"deletions":30,"changed_files":2,"created_at":"2026-11-03T00:00:00Z"}`), nil
	}
	return nil, fmt.Errorf("fake gh: no answer for %v", args)
}

func useGH(t *testing.T, f *fakeGH) {
	t.Helper()
	old := GH
	GH = f.run
	t.Cleanup(func() { GH = old })
}

func TestCollectPagesFiltersAndCaps(t *testing.T) {
	f := &fakeGH{reviewed: 150, authored: 2, perPR: 2}
	useGH(t, f)
	since := time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC)
	c, err := Collect(context.Background(), Options{Login: "dortiz", Repos: []string{"acme/api", "acme/billing-service"},
		Since: since, Comments: true, PRs: true})
	if err != nil {
		t.Fatal(err)
	}
	// Each reviewed PR: 2 comments from page 2 of its comments (page 1 is
	// someone else's) and its request for changes, never the old one.
	if len(c.Comments) != MaxComments || !c.CappedComments {
		t.Fatalf("comments = %d capped %v, want %d capped", len(c.Comments), c.CappedComments, MaxComments)
	}
	for _, x := range c.Comments {
		if x.Body == "old" {
			t.Fatal("a comment from before the range was kept")
		}
	}
	if len(c.PRs) != 2 || c.CappedPRs || !c.PRs[0].Tests || c.PRs[0].Additions != 120 {
		t.Fatalf("PRs = %+v", c.PRs)
	}
	want := "repo:acme/api repo:acme/billing-service is:pr reviewed-by:dortiz -author:dortiz updated:>=2026-06-04"
	if f.searches[0] != want {
		t.Fatalf("search = %q, want %q", f.searches[0], want)
	}
	authored := 0
	for _, q := range f.searches {
		if strings.Contains(q, "author:dortiz created:>=2026-06-04") {
			authored++
		}
	}
	// Two pages of reviewed PRs, and the authored ones only once.
	if len(f.searches) != 3 || authored != 1 {
		t.Fatalf("searches = %q", f.searches)
	}
	// The reviewed PRs came in two GraphQL pages, together with the
	// authored search: no REST search at all.
	for _, call := range f.calls {
		if strings.Contains(strings.Join(call, " "), "search/issues") {
			t.Fatal("used the REST search API")
		}
	}
	if got := CappedText(c); got != "the 400 most recent review comments" {
		t.Fatalf("capped = %q", got)
	}
	areas := Areas(c, 8)
	if len(areas) == 0 || areas[0].Path != "billing/webhooks/" || areas[0].Repo != "acme/api" {
		t.Fatalf("areas = %+v", areas)
	}
}

// fakeClaude puts a claude on PATH that prints answer as Claude Code's
// JSON envelope, and returns where it keeps its stdin.
func fakeClaude(t *testing.T, answer any) string {
	t.Helper()
	dir := t.TempDir()
	b, _ := json.Marshal(answer)
	env, _ := json.Marshal(map[string]any{"result": "", "structured_output": json.RawMessage(b)})
	if err := os.WriteFile(filepath.Join(dir, "answer.json"), env, 0o600); err != nil {
		t.Fatal(err)
	}
	stdin := filepath.Join(dir, "stdin.txt")
	script := fmt.Sprintf("#!/bin/sh\ncat > %q\ncat %q\n", stdin, filepath.Join(dir, "answer.json"))
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return stdin
}

func TestSummarizeDropsInventedEvidence(t *testing.T) {
	c := Collected{Comments: []Comment{
		{Repo: "acme/api", PR: 1, URL: "https://github.com/acme/api/pull/1#r1", Kind: KindComment, Body: "Log this."},
		{Repo: "acme/api", PR: 2, URL: "https://github.com/acme/api/pull/2#r2", Kind: KindChangesRequested, Body: "Cap the retries."},
	}}
	fakeClaude(t, map[string]any{
		"asks": []map[string]any{
			{"text": "Log every new error path", "count": 5, "evidence": []string{"https://github.com/acme/api/pull/1#r1", "https://github.com/acme/api/pull/9#made-up"}},
			{"text": "Invented ask", "count": 3, "evidence": []string{"https://github.com/acme/api/pull/7#nope"}},
		},
		"style":  []map[string]any{{"text": "Small, single-purpose PRs"}},
		"blocks": []map[string]any{{"text": "Retries without a cap", "count": 1, "evidence": []string{"https://github.com/acme/api/pull/2#r2"}}},
	})
	asks, style, blocks, err := Summarize(context.Background(), "Dana Ortiz", c)
	if err != nil {
		t.Fatal(err)
	}
	if len(asks) != 1 || asks[0].Text != "Log every new error path" || len(asks[0].Evidence) != 1 || asks[0].Count != 5 {
		t.Fatalf("asks = %+v", asks)
	}
	if len(style) != 1 || len(blocks) != 1 || blocks[0].Evidence[0] != "https://github.com/acme/api/pull/2#r2" {
		t.Fatalf("style = %+v blocks = %+v", style, blocks)
	}
}

func TestEditsSurviveRefresh(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	built := func(lines ...string) api.Teammate {
		p := api.Teammate{Login: "dortiz", Name: "Dana Ortiz", Repos: []string{"acme/api"}, Since: Since6m, Updated: now.Unix()}
		for _, l := range lines {
			p.Asks = append(p.Asks, api.ProfileLine{ID: LineID(api.SectionAsks, l), Text: l, Count: 2})
		}
		return p
	}
	if err := Save(dir, File{Profile: built("Log every new error path", "Name things for what they do", "Tests for the unhappy path")}); err != nil {
		t.Fatal(err)
	}
	edit := func(e api.ProfileEdit) {
		t.Helper()
		if _, err := Update(dir, "dortiz", func(f *File) error { _, err := ApplyEdit(f, e, now); return err }); err != nil {
			t.Fatal(err)
		}
	}
	edit(api.ProfileEdit{Section: api.SectionAsks, ID: LineID(api.SectionAsks, "Log every new error path"), Text: "Log every new error path, with the invoice id"})
	edit(api.ProfileEdit{Section: api.SectionAsks, ID: LineID(api.SectionAsks, "Tests for the unhappy path"), Delete: true})
	edit(api.ProfileEdit{Section: api.SectionAsks, Text: "Say what support will notice"})

	// A refresh rewrites what was built: one line kept, one gone, one back.
	if _, err := Update(dir, "dortiz", func(f *File) error {
		f.Profile = built("Name things for what they do", "Tests for the unhappy path")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir, "dortiz")
	var got []string
	for _, l := range Merged(f).Asks {
		got = append(got, fmt.Sprintf("%s|%v", l.Text, l.Mine))
	}
	want := []string{"Name things for what they do|false", "Log every new error path, with the invoice id|true", "Say what support will notice|true"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("asks = %v, want %v", got, want)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "dortiz.md"))
	if !strings.HasPrefix(string(md), "---\nlogin: dortiz\n") || !strings.Contains(string(md), "Say what support will notice (your edit)") {
		t.Fatalf("markdown:\n%s", md)
	}
}

func dana() api.Teammate {
	return api.Teammate{Login: "dortiz", Name: "Dana Ortiz",
		Asks:   []api.ProfileLine{{ID: "a-1", Text: "Log every new error path"}, {ID: "a-2", Text: "Small, single-purpose PRs"}},
		Style:  []api.ProfileLine{{ID: "s-1", Text: "A test per branch"}},
		Blocks: []api.ProfileLine{{ID: "b-1", Text: "Retries without a cap or backoff"}},
		Areas:  []api.ProfileArea{{Repo: "acme/billing-service", Path: "billing/", Count: 12}}}
}

func TestTakeParsingAndFixMessage(t *testing.T) {
	in := TakeInput{Stage: api.TakePR, Files: map[string]bool{"billing/retry.go": true}, PR: 815,
		Theirs: []Comment{{URL: "https://github.com/acme/billing-service/pull/815#r9", File: "billing/retry.go", Body: "Cap this?"}}}
	raw := []byte(`{"findings":[
		{"file":"billing/retry.go","line":42,"say":"Log the failure before retrying.","from":"a-1"},
		{"file":"billing/other.go","line":3,"say":"Not in the diff.","from":"a-1"},
		{"file":"billing/retry.go","line":50,"say":"No such profile line.","from":"a-9"},
		{"file":"billing/retry.go","line":60,"say":"Cap the retries.","from":"[b-1]"}],
		"explains":[{"url":"https://github.com/acme/billing-service/pull/815#r9","means":"She wants a max attempts and backoff."},
		{"url":"https://github.com/acme/billing-service/pull/815#invented","means":"x"}]}`)
	got, explains, err := ParseTake(raw, dana(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "f1" || got[1].From != "b-1" || got[1].FromText != "Retries without a cap or backoff" {
		t.Fatalf("findings = %+v", got)
	}
	if len(explains) != 1 || explains[0].Comment != "Cap this?" {
		t.Fatalf("explains = %+v", explains)
	}
	msg := FixMessage(dana(), api.TakePR, Picked(got, []string{"f2"}))
	want := "From Dana Ortiz's review profile (simulated): the profile suggests these would come up about this work's changes. Fix the ones that hold up, then tell me briefly what you changed and what you left and why.\n" +
		"1. billing/retry.go:60: Cap the retries. (profile line: \"Retries without a cap or backoff\")\n" + AgentRule
	if msg != want {
		t.Fatalf("message:\n%s\nwant:\n%s", msg, want)
	}
	// On a plan, findings have no place and the agent is asked to plan.
	plan, _, _ := ParseTake([]byte(`{"findings":[{"file":"x.go","line":3,"say":"What happens when the provider is down?","from":"b-1"}],"explains":[]}`), dana(), TakeInput{Stage: api.TakePlan})
	if len(plan) != 1 || plan[0].File != "" || plan[0].Line != 0 {
		t.Fatalf("plan findings = %+v", plan)
	}
	if m := FixMessage(dana(), api.TakePlan, plan); !strings.Contains(m, "about the plan") || !strings.Contains(m, "1. What happens when the provider is down?") {
		t.Fatalf("plan message: %s", m)
	}
}

func TestPickStageAndMessage(t *testing.T) {
	pr := &api.PR{Number: 815}
	cases := []struct {
		msg   string
		files int
		pr    *api.PR
		want  string
	}{
		{"", 0, nil, api.TakePlan},
		{"", 0, pr, api.TakePlan},
		{"", 3, nil, api.TakeChanges},
		{"", 3, pr, api.TakePR},
		{"Plan: 1. add a retry table", 3, pr, api.TakeMessage},
	}
	for _, c := range cases {
		if got := PickStage(c.msg, c.files, c.pr); got != c.want {
			t.Errorf("PickStage(%q, %d, %v) = %s, want %s", c.msg, c.files, c.pr != nil, got, c.want)
		}
	}
	// A message from the chat's menu is what the take reads, as the plan.
	in := TakeInput{Stage: api.TakeMessage, Plan: "Plan: 1. add a retry table"}
	if TakeText(in) != "The plan:\nPlan: 1. add a retry table" || !strings.Contains(TakePrompt(dana(), in), "concerns and questions") {
		t.Fatalf("message take: %q", TakeText(in))
	}
	items := []api.ChatItem{
		{Kind: api.ChatAssistant, Markdown: "Here's the plan:\n1. a\n2. b"},
		{Kind: api.ChatUser, Text: "ok"},
		{Kind: api.ChatAssistant, Markdown: "Done, tests pass."},
	}
	if PlanFrom(items) != "Here's the plan:\n1. a\n2. b" {
		t.Fatalf("plan = %q", PlanFrom(items))
	}
}

func TestSuggestAndClaudeSection(t *testing.T) {
	priya := api.Teammate{Login: "pshah", Name: "Priya Shah", Asks: []api.ProfileLine{{ID: "a-1", Text: "Names over comments"}},
		Areas: []api.ProfileArea{{Repo: "acme/api", Path: "export/", Count: 30}}}
	tms := []api.Teammate{dana(), priya}
	got := Suggest(tms, []Changed{{Repo: "acme/billing-service", Paths: []string{"billing/retry.go", "README.md"}}})
	if len(got) != 1 || got[0].Login != "dortiz" || got[0].Why != "owns billing/" {
		t.Fatalf("suggested = %+v", got)
	}
	r := Reviewers(tms, got, nil, map[string]string{"pshah": "added"})
	if len(r.Reviewers) != 2 || r.Reviewers[1].Why != "you added" {
		t.Fatalf("reviewers = %+v", r)
	}
	if off := Reviewers(tms, got, nil, map[string]string{"dortiz": "removed"}); len(off.Reviewers) != 0 {
		t.Fatalf("removed reviewer still shown: %+v", off)
	}
	md := ClaudeSection(tms, r)
	want := "## Who will review this\n\n" +
		"These people will likely review this work. Below is what their review profiles (simulated by Lasagna from their past GitHub reviews, not the people) suggest they look for; plan and write it the way they'd want. Don't name or @mention them in code, commits, PRs, tickets or comments, never attribute these points to them, and never post anything as them.\n\n" +
		"- Dana Ortiz's review profile\n" +
		"  - Usually asks for: Log every new error path; Small, single-purpose PRs.\n" +
		"  - Usually writes: A test per branch.\n" +
		"  - Has blocked PRs for: Retries without a cap or backoff.\n" +
		"- Priya Shah's review profile\n" +
		"  - Usually asks for: Names over comments.\n"
	if md != want {
		t.Fatalf("section:\n%s\nwant:\n%s", md, want)
	}
}

func TestLookupIsOneGraphQLCall(t *testing.T) {
	f := &fakeGH{reviewed: 3, authored: 1}
	useGH(t, f)
	repos := []string{"acme/api", "acme/billing-service", "acme/web", "acme/analytics", "acme/data-eng", "acme/terraform"}
	got, err := RepoCounts(context.Background(), "dortiz", repos, time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0][1] != "graphql" {
		t.Fatalf("calls = %d (%v), want one GraphQL call", len(f.calls), f.calls)
	}
	if len(got) != len(repos) || got["acme/web"] != (RepoActivity{Reviewed: 3, Authored: 1}) {
		t.Fatalf("counts = %+v", got)
	}
}

func TestRateLimitWaitsAndResumes(t *testing.T) {
	f := &fakeGH{reviewed: 3, authored: 0, perPR: 2, limitOnce: "pulls/2/comments"}
	useGH(t, f)
	var slept []time.Duration
	oldSleep := Sleep
	Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	t.Cleanup(func() { Sleep = oldSleep })
	var mu sync.Mutex
	var msgs []string
	c, err := Collect(context.Background(), Options{Login: "dortiz", Repos: []string{"acme/api"},
		Since: time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC), Comments: true,
		Progress: func(b api.TeammateBuild) { mu.Lock(); msgs = append(msgs, b.Message); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing was lost: every PR's two comments and its review.
	if len(c.Comments) != 9 {
		t.Fatalf("comments = %d, want 9", len(c.Comments))
	}
	if len(slept) != 1 || slept[0] < 25*time.Second || slept[0] > 35*time.Second {
		t.Fatalf("slept %v", slept)
	}
	waited := false
	for _, m := range msgs {
		if strings.HasPrefix(m, "Waiting for GitHub's rate limit, continuing in ") {
			waited = true
		}
	}
	if !waited {
		t.Fatalf("no wait reported in %q", msgs)
	}
}

func TestFriendlyErrors(t *testing.T) {
	cases := map[string]string{
		"gh: gh: API rate limit exceeded for user ID 1234. request ID AB12:CD34 timestamp 2026-12-04 19:00:00 UTC": "GitHub asked Lasagna to slow down. Try again in a few minutes.",
		"there is no GitHub user zz":                                     "Couldn't find that GitHub user.",
		"gh: To get started with GitHub CLI, please run:  gh auth login": "gh isn't signed in: run gh auth login.",
		"gh: gh: Something broke (HTTP 502) request ID 9F:01":            "Couldn't read from GitHub: Something broke (HTTP 502).",
	}
	for raw, want := range cases {
		if got := Friendly(errors.New(raw)); got != want {
			t.Errorf("Friendly(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := Friendly(fmt.Errorf("%w: x", ErrRateLimited)); !strings.Contains(got, "slow down") {
		t.Errorf("rate limited = %q", got)
	}
}

// GitHub's passing 502s are tried again, and counting many repos is split
// into requests small enough not to time out.
func TestTransientRetryAndSplitCounts(t *testing.T) {
	oldBackoff := transientBackoff
	transientBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { transientBackoff = oldBackoff })
	calls := 0
	old := GH
	GH = func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("gh: HTTP 502")
		}
		return []byte(`{"data":{}}`), nil
	}
	t.Cleanup(func() { GH = old })
	repos := make([]string, 20)
	for i := range repos {
		repos[i] = fmt.Sprintf("acme/repo%d", i)
	}
	if _, err := RepoCounts(context.Background(), "dortiz", repos, time.Now().AddDate(0, -6, 0)); err != nil {
		t.Fatal(err)
	}
	// 40 searches in requests of 16: 3 requests, plus the one retried 502.
	if calls != 4 {
		t.Fatalf("gh ran %d times, want 4", calls)
	}
}

// Everything a profile produces reads as a report about the profile, never
// the person speaking, and what reaches the agent is labelled as simulated.
func TestProfilesSpeakInThirdPerson(t *testing.T) {
	d := dana()
	for name, p := range map[string]string{
		"chime": ChimePrompt(d, api.PairOnCode), "ask": AskPrompt(d),
		"take": TakePrompt(d, TakeInput{Stage: api.TakeChanges}), "plan": TakePrompt(d, TakeInput{Stage: api.TakePlan}),
	} {
		if !strings.Contains(p, "in the third person") || !strings.Contains(p, "Dana Ortiz's review profile") ||
			strings.Contains(p, "first person") || strings.Contains(p, "@dortiz") {
			t.Errorf("%s prompt:\n%s", name, p)
		}
	}
	msg := PairMessage(d, api.PairItem{Kind: api.PairAnswer, Question: "Queue?", Say: "Dana usually prefers the job queue."})
	if !strings.HasPrefix(msg, "From Dana Ortiz's review profile (simulated)") || !strings.Contains(msg, "never @mention") || strings.Contains(msg, "@dortiz") {
		t.Fatalf("message = %q", msg)
	}
}
