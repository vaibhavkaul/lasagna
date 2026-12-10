package teammates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Caps on what one build reads.
const (
	// MaxComments is the most review comments and review bodies kept.
	MaxComments = 400
	// MaxPRs is the most of their own PRs read.
	MaxPRs = 60
	// MaxReviewedPRs is the most PRs they reviewed that are read for
	// comments.
	MaxReviewedPRs = 150
	// perPage is GitHub's page size.
	perPage = 100
	// workers read PRs side by side.
	workers = 4
)

// GH runs gh with args and returns what it printed, also when it fails
// (gh api graphql prints the data it has and exits 1 on any error). Tests
// replace it; the real one is never run by them.
var GH = func(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("gh is not installed")
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		return out.Bytes(), fmt.Errorf("gh: %s", msg)
	}
	return out.Bytes(), nil
}

// get is one GET of GitHub's REST API through gh, with query fields. A
// rate limit is waited out (see call).
func get(ctx context.Context, endpoint string, fields ...string) ([]byte, error) {
	args := []string{"api", "-X", "GET", endpoint}
	for _, f := range fields {
		args = append(args, "-f", f)
	}
	return call(ctx, args...)
}

// User is who a login is on GitHub.
type User struct {
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

// LookUp asks GitHub who a login is.
func LookUp(ctx context.Context, login string) (User, error) {
	if !ValidLogin(login) {
		return User{}, fmt.Errorf("%q isn't a GitHub username", login)
	}
	b, err := get(ctx, "users/"+login)
	if err != nil {
		if strings.Contains(err.Error(), "Not Found") || strings.Contains(err.Error(), "404") {
			return User{}, fmt.Errorf("there is no GitHub user %s", login)
		}
		return User{}, err
	}
	var u User
	if err := json.Unmarshal(b, &u); err != nil {
		return User{}, fmt.Errorf("reading gh's answer: %w", err)
	}
	if u.Login == "" {
		u.Login = login
	}
	return u, nil
}

// searchItem is one PR a search found. Author and Theirs are read only
// for a guest's searches (gqlSearch.Detail): who opened it, and the
// reviews the person left on it.
type searchItem struct {
	Number  int
	HTMLURL string
	Repo    string
	Author  string
	Title   string
	Labels  []string
	Lang    string
	Theirs  []reviewSummary
}

// reviewSummary is one review someone left on a PR: its state, its body
// and how many line comments it holds.
type reviewSummary struct {
	State    string
	Body     string
	Comments int
}

// written counts the written review comments in someone's reviews: line
// comments, and review bodies with words in them.
func written(rs []reviewSummary) int {
	n := 0
	for _, r := range rs {
		n += r.Comments
		if strings.TrimSpace(r.Body) != "" {
			n++
		}
	}
	return n
}

func (it searchItem) repo() string { return it.Repo }

func repoQualifiers(repos []string) string {
	q := make([]string, 0, len(repos))
	for _, r := range repos {
		q = append(q, "repo:"+r)
	}
	return strings.Join(q, " ")
}

func reviewedQuery(login string, repos []string, since time.Time) string {
	return fmt.Sprintf("%s is:pr reviewed-by:%s -author:%s updated:>=%s", repoQualifiers(repos), login, login, since.Format("2006-01-02"))
}

func authoredQuery(login string, repos []string, since time.Time) string {
	return fmt.Sprintf("%s is:pr author:%s created:>=%s", repoQualifiers(repos), login, since.Format("2006-01-02"))
}

// gqlSearch is one aliased search in a GraphQL request: its query, how
// many nodes to fetch (0 counts only) and where to start. Detail, a login,
// also reads each PR's author, title, labels, language and that login's
// reviews on it (for guests).
type gqlSearch struct {
	Alias  string
	Query  string
	First  int
	After  string
	Detail string
}

type gqlNode struct {
	Number     int    `json:"number"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	Repository struct {
		NameWithOwner   string `json:"nameWithOwner"`
		PrimaryLanguage *struct {
			Name string `json:"name"`
		} `json:"primaryLanguage"`
	} `json:"repository"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	Labels *struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Reviews *struct {
		Nodes []struct {
			State    string `json:"state"`
			Body     string `json:"body"`
			Comments struct {
				TotalCount int `json:"totalCount"`
			} `json:"comments"`
		} `json:"nodes"`
	} `json:"reviews"`
}

func (n gqlNode) item() searchItem {
	it := searchItem{Number: n.Number, HTMLURL: n.URL, Repo: n.Repository.NameWithOwner, Title: n.Title}
	if n.Author != nil {
		it.Author = n.Author.Login
	}
	if l := n.Repository.PrimaryLanguage; l != nil {
		it.Lang = l.Name
	}
	if n.Labels != nil {
		for _, l := range n.Labels.Nodes {
			it.Labels = append(it.Labels, l.Name)
		}
	}
	if n.Reviews != nil {
		for _, r := range n.Reviews.Nodes {
			it.Theirs = append(it.Theirs, reviewSummary{State: r.State, Body: r.Body, Comments: r.Comments.TotalCount})
		}
	}
	return it
}

type gqlResult struct {
	IssueCount int `json:"issueCount"`
	PageInfo   struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
	Nodes []gqlNode `json:"nodes"`
}

// searchField is one aliased search, as GraphQL.
func searchField(q gqlSearch) string {
	var b strings.Builder
	after := ""
	if q.After != "" {
		after = ", after: " + strconv.Quote(q.After)
	}
	fmt.Fprintf(&b, " %s: search(type: ISSUE, query: %s, first: %d%s) { issueCount", q.Alias, strconv.Quote(q.Query), q.First, after)
	if q.First > 0 && q.Detail != "" {
		fmt.Fprintf(&b, " pageInfo { hasNextPage endCursor } nodes { ... on PullRequest { number url title repository { nameWithOwner primaryLanguage { name } } author { login } labels(first: 5) { nodes { name } } reviews(first: 20, author: %s) { nodes { state body comments { totalCount } } } } }", strconv.Quote(q.Detail))
	} else if q.First > 0 {
		b.WriteString(" pageInfo { hasNextPage endCursor } nodes { ... on PullRequest { number url repository { nameWithOwner } } }")
	}
	b.WriteString(" }")
	return b.String()
}

// runner runs gh: call (which waits out rate limits), or a Pacer's GH.
type runner func(ctx context.Context, args ...string) ([]byte, error)

// gqlRaw runs one GraphQL query and returns its data by alias. Errors
// with some data (a repo that's gone) leave that alias out.
func gqlRaw(ctx context.Context, run runner, query string) (map[string]json.RawMessage, error) {
	out, runErr := run(ctx, "api", "graphql", "-f", "query="+query)
	var r struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if runErr != nil {
		// Something GitHub couldn't find (a repo that moved, a login that
		// is an app) fails gh but leaves the rest of the data: keep it.
		if json.Unmarshal(out, &r) != nil || len(r.Data) == 0 || IsRateLimit(runErr) {
			return nil, runErr
		}
		for _, e := range r.Errors {
			if e.Type != "NOT_FOUND" {
				return nil, runErr
			}
		}
		return r.Data, nil
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("reading gh's answer: %w", err)
	}
	if len(r.Errors) > 0 && len(r.Data) == 0 {
		return nil, fmt.Errorf("gh: %s %s", r.Errors[0].Type, r.Errors[0].Message)
	}
	return r.Data, nil
}

// graphQL runs several searches in ONE GraphQL request, with aliases.
// GraphQL has its own budget, apart from the 30-a-minute search API.
func graphQL(ctx context.Context, searches []gqlSearch) (map[string]gqlResult, error) {
	res, _, err := graphQLWith(ctx, call, searches, "")
	return res, err
}

// graphQLWith is graphQL through run, with extra fields in the same
// request, whose data comes back raw by alias.
func graphQLWith(ctx context.Context, run runner, searches []gqlSearch, extra string) (map[string]gqlResult, map[string]json.RawMessage, error) {
	var b strings.Builder
	b.WriteString("query {")
	for _, q := range searches {
		b.WriteString(searchField(q))
	}
	b.WriteString(extra)
	b.WriteString(" rateLimit { remaining resetAt } }")
	data, err := gqlRaw(ctx, run, b.String())
	if err != nil {
		return nil, nil, err
	}
	res := map[string]gqlResult{}
	for _, q := range searches {
		var g gqlResult
		if raw, ok := data[q.Alias]; ok {
			_ = json.Unmarshal(raw, &g)
		}
		res[q.Alias] = g
	}
	return res, data, nil
}

// countsPerRequest is how many searches (two per repo) one counting
// request holds.
const countsPerRequest = 16

// RepoActivity is how active someone was in one repo lately: PRs they
// reviewed (not theirs) and PRs they opened.
type RepoActivity struct{ Reviewed, Authored int }

// RepoCounts counts, for every repo at once, the PRs someone reviewed and
// opened since a time: one GraphQL request, whatever the number of repos.
func RepoCounts(ctx context.Context, login string, repos []string, since time.Time) (map[string]RepoActivity, error) {
	var qs []gqlSearch
	for i, r := range repos {
		qs = append(qs, gqlSearch{Alias: fmt.Sprintf("r%dr", i), Query: reviewedQuery(login, []string{r}, since)},
			gqlSearch{Alias: fmt.Sprintf("r%da", i), Query: authoredQuery(login, []string{r}, since)})
	}
	out := map[string]RepoActivity{}
	if len(qs) == 0 {
		return out, nil
	}
	// A request with too many searches makes GitHub time out (HTTP 502),
	// so they go a few repos at a time.
	res := map[string]gqlResult{}
	for start := 0; start < len(qs); start += countsPerRequest {
		part, err := graphQL(ctx, qs[start:min(start+countsPerRequest, len(qs))])
		if err != nil {
			return nil, err
		}
		for k, v := range part {
			res[k] = v
		}
	}
	for i, r := range repos {
		out[r] = RepoActivity{Reviewed: res[fmt.Sprintf("r%dr", i)].IssueCount, Authored: res[fmt.Sprintf("r%da", i)].IssueCount}
	}
	return out, nil
}

// findPRs runs the reviewed and authored searches across all the repos
// together, a page of each per GraphQL request, only as far as the caps
// need. total is what each search found in all. detail (a guest's login)
// reads each PR's author and their reviews; the reviewed PRs they opened
// themselves then go to own, apart, and don't count against the cap.
func findPRs(ctx context.Context, queries map[string]string, caps map[string]int, detail string) (map[string][]searchItem, map[string]int, error) {
	items := map[string][]searchItem{}
	total := map[string]int{}
	after := map[string]string{}
	open := map[string]bool{}
	for a := range queries {
		open[a] = true
	}
	for len(open) > 0 {
		var qs []gqlSearch
		for _, a := range []string{"reviewed", "authored"} {
			if open[a] {
				qs = append(qs, gqlSearch{Alias: a, Query: queries[a], First: min(perPage, caps[a]-len(items[a])), After: after[a], Detail: detail})
			}
		}
		res, err := graphQL(ctx, qs)
		if err != nil {
			return nil, nil, err
		}
		for _, q := range qs {
			g := res[q.Alias]
			total[q.Alias] = g.IssueCount
			for _, n := range g.Nodes {
				if n.Number <= 0 {
					continue
				}
				it := n.item()
				if q.Alias == "reviewed" && detail != "" && strings.EqualFold(it.Author, detail) {
					items["own"] = append(items["own"], it)
					continue
				}
				items[q.Alias] = append(items[q.Alias], it)
			}
			after[q.Alias] = g.PageInfo.EndCursor
			if !g.PageInfo.HasNextPage || len(items[q.Alias]) >= caps[q.Alias] || len(g.Nodes) == 0 {
				delete(open, q.Alias)
			}
		}
	}
	return items, total, nil
}

// Comment is one thing they wrote reviewing someone else's PR: a comment
// on a line, or a review's body. Kind is comment, review or
// changes_requested.
type Comment struct {
	Repo string `json:"repo"`
	PR   int    `json:"pr"`
	URL  string `json:"url"`
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	Kind string `json:"kind"`
	Body string `json:"body"`
	At   string `json:"at"`
}

// Kinds of comment.
const (
	KindComment          = "comment"
	KindReview           = "review"
	KindChangesRequested = "changes_requested"
)

// OwnPR is one of their own PRs: its words, size and files, and whether
// it touched tests.
type OwnPR struct {
	Repo         string   `json:"repo"`
	Number       int      `json:"number"`
	URL          string   `json:"url"`
	Title        string   `json:"title"`
	Body         string   `json:"body"`
	Additions    int      `json:"additions"`
	Deletions    int      `json:"deletions"`
	ChangedFiles int      `json:"changed_files"`
	Files        []string `json:"files"`
	Tests        bool     `json:"tests"`
	At           string   `json:"at"`
}

// Collected is everything one build read.
type Collected struct {
	Comments []Comment
	PRs      []OwnPR
	// Reviewed are the PRs of other people a guest reviewed, approvals
	// with no words included: what they review, apart from what they say.
	Reviewed []ReviewedPR
	// Filtered counts the comments left out as noise: their own replies
	// on their own PRs ("Rebased again on main", "Applied in a69d6ad").
	Filtered int
	// CappedComments and CappedPRs say more was there than was kept.
	CappedComments bool
	CappedPRs      bool
}

// ReviewedPR is one PR of someone else's a guest reviewed: what it was,
// and how they reviewed it.
type ReviewedPR struct {
	Repo   string   `json:"repo"`
	URL    string   `json:"url"`
	Title  string   `json:"title"`
	Labels []string `json:"labels,omitempty"`
	Lang   string   `json:"language,omitempty"`
	// Approved says they approved it; Silent that they approved it
	// without a word.
	Approved bool `json:"approved"`
	Silent   bool `json:"silent"`
	// Written counts their written comments on it.
	Written int `json:"written"`
}

func reviewedPR(it searchItem) ReviewedPR {
	r := ReviewedPR{Repo: it.Repo, URL: it.HTMLURL, Title: it.Title, Labels: it.Labels, Lang: it.Lang, Written: written(it.Theirs)}
	for _, rv := range it.Theirs {
		if rv.State == "APPROVED" {
			r.Approved = true
		}
	}
	r.Silent = r.Approved && r.Written == 0
	return r
}

// ReviewedURLs is every reviewed PR's link: what "What they review" may
// point at.
func (c Collected) ReviewedURLs() map[string]bool {
	out := map[string]bool{}
	for _, r := range c.Reviewed {
		out[normURL(r.URL)] = true
	}
	return out
}

// URLs is every link the collection holds: what evidence may point at.
func (c Collected) URLs() map[string]bool {
	out := map[string]bool{}
	for _, x := range c.Comments {
		out[normURL(x.URL)] = true
	}
	for _, p := range c.PRs {
		out[normURL(p.URL)] = true
	}
	return out
}

func normURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

// Options say what one build reads.
type Options struct {
	Login    string
	Repos    []string // owner/name
	Since    time.Time
	Comments bool
	PRs      bool
	// Guest reads a guest's public reviews: each PR's author, so their own
	// replies on their own PRs are left out (and counted), and the PRs
	// they reviewed, for what they review.
	Guest bool
	// Progress hears how far it got; nil is fine.
	Progress func(api.TeammateBuild)
}

func (o Options) progress(b api.TeammateBuild) {
	if o.Progress != nil {
		o.Progress(b)
	}
}

// Collect reads, within the repos and the time, the review comments and
// review bodies they wrote on other people's PRs and their own PRs, newest
// first, up to the caps.
func Collect(ctx context.Context, o Options) (Collected, error) {
	var c Collected
	if len(o.Repos) == 0 {
		return c, errors.New("choose at least one repo to learn from")
	}
	if !o.Comments && !o.PRs {
		return c, errors.New("learn from their review comments, their own PRs, or both")
	}
	// A wait for GitHub's rate limit shows where the build is.
	var mu sync.Mutex
	last := api.TeammateBuild{Stage: api.BuildLooking}
	report := o.Progress
	o.Progress = func(b api.TeammateBuild) {
		mu.Lock()
		last = b
		mu.Unlock()
		if report != nil {
			report(b)
		}
	}
	ctx = withWait(ctx, func(msg string) {
		mu.Lock()
		b := last
		mu.Unlock()
		b.Message = msg
		if report != nil {
			report(b)
		}
	})
	o.progress(api.TeammateBuild{Stage: api.BuildLooking, Message: "finding their PRs and reviews"})
	queries, caps := map[string]string{}, map[string]int{}
	if o.Comments {
		queries["reviewed"], caps["reviewed"] = reviewedQuery(o.Login, o.Repos, o.Since), MaxReviewedPRs
	}
	if o.PRs {
		queries["authored"], caps["authored"] = authoredQuery(o.Login, o.Repos, o.Since), MaxPRs
	}
	detail := ""
	if o.Guest {
		// Their own PRs come back too: GitHub counts their replies in a
		// review thread on their own PR as reviewing it.
		detail = o.Login
		if q, ok := queries["reviewed"]; ok {
			queries["reviewed"] = strings.Replace(q, " -author:"+o.Login, "", 1)
		}
	}
	found, total, err := findPRs(ctx, queries, caps, detail)
	if err != nil {
		return c, err
	}
	for _, it := range found["own"] {
		c.Filtered += written(it.Theirs)
	}
	for _, it := range found["reviewed"] {
		if o.Guest {
			c.Reviewed = append(c.Reviewed, reviewedPR(it))
		}
	}
	if o.Comments {
		c.CappedComments = total["reviewed"] > len(found["reviewed"])+len(found["own"])
		if err := readComments(ctx, o, found["reviewed"], &c); err != nil {
			return c, err
		}
	}
	if o.PRs {
		c.CappedPRs = total["authored"] > len(found["authored"])
		if err := readPRs(ctx, o, found["authored"], &c); err != nil {
			return c, err
		}
	}
	return c, nil
}

// pages reads every page of a list endpoint.
func pages(ctx context.Context, endpoint string, each func([]byte) (int, error)) error {
	for page := 1; ; page++ {
		b, err := get(ctx, endpoint, "per_page="+strconv.Itoa(perPage), "page="+strconv.Itoa(page))
		if err != nil {
			return err
		}
		n, err := each(b)
		if err != nil {
			return err
		}
		if n < perPage {
			return nil
		}
	}
}

type ghUser struct {
	Login string `json:"login"`
}

// prComments reads what login wrote on one PR, since a time: comments on
// lines and review bodies (a request for changes always counts, even with
// no words).
func prComments(ctx context.Context, login, repo string, number int, since time.Time) ([]Comment, error) {
	var out []Comment
	base := fmt.Sprintf("repos/%s/pulls/%d", repo, number)
	err := pages(ctx, base+"/comments", func(b []byte) (int, error) {
		var list []struct {
			User         ghUser `json:"user"`
			HTMLURL      string `json:"html_url"`
			Path         string `json:"path"`
			Line         int    `json:"line"`
			OriginalLine int    `json:"original_line"`
			Body         string `json:"body"`
			CreatedAt    string `json:"created_at"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			return 0, fmt.Errorf("reading %s comments: %w", base, err)
		}
		for _, x := range list {
			if !strings.EqualFold(x.User.Login, login) || before(x.CreatedAt, since) || strings.TrimSpace(x.Body) == "" {
				continue
			}
			line := x.Line
			if line == 0 {
				line = x.OriginalLine
			}
			out = append(out, Comment{Repo: repo, PR: number, URL: x.HTMLURL, File: x.Path, Line: line,
				Kind: KindComment, Body: x.Body, At: x.CreatedAt})
		}
		return len(list), nil
	})
	if err != nil {
		return nil, err
	}
	err = pages(ctx, base+"/reviews", func(b []byte) (int, error) {
		var list []struct {
			User        ghUser `json:"user"`
			HTMLURL     string `json:"html_url"`
			State       string `json:"state"`
			Body        string `json:"body"`
			SubmittedAt string `json:"submitted_at"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			return 0, fmt.Errorf("reading %s reviews: %w", base, err)
		}
		for _, x := range list {
			if !strings.EqualFold(x.User.Login, login) || before(x.SubmittedAt, since) {
				continue
			}
			kind := KindReview
			if x.State == "CHANGES_REQUESTED" {
				kind = KindChangesRequested
			} else if strings.TrimSpace(x.Body) == "" {
				continue
			}
			out = append(out, Comment{Repo: repo, PR: number, URL: x.HTMLURL, Kind: kind, Body: x.Body, At: x.SubmittedAt})
		}
		return len(list), nil
	})
	return out, err
}

func before(at string, since time.Time) bool {
	t, err := time.Parse(time.RFC3339, at)
	return err == nil && t.Before(since)
}

// parallel runs fn over items in order, a few at a time, and stops early
// when stop says so after a batch.
func parallel[T any](ctx context.Context, items []searchItem, fn func(searchItem) (T, error), done func(int, T) bool) error {
	for start := 0; start < len(items); start += workers {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(start+workers, len(items))
		res := make([]T, end-start)
		errs := make([]error, end-start)
		var wg sync.WaitGroup
		for i := start; i < end; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				res[i-start], errs[i-start] = fn(items[i])
			}(i)
		}
		wg.Wait()
		for i := range res {
			if errs[i] != nil {
				return errs[i]
			}
			if done(start+i, res[i]) {
				return nil
			}
		}
	}
	return nil
}

func readComments(ctx context.Context, o Options, items []searchItem, c *Collected) error {
	total := len(items)
	report := func(n int) {
		o.progress(api.TeammateBuild{Stage: api.BuildComments, Done: n, Total: total,
			Message: fmt.Sprintf("read %d review comments in %d of %d PRs", len(c.Comments), n, total)})
	}
	report(0)
	return parallel(ctx, items, func(it searchItem) ([]Comment, error) {
		if it.Author != "" && strings.EqualFold(it.Author, o.Login) {
			return nil, nil
		}
		return prComments(ctx, o.Login, it.repo(), it.Number, o.Since)
	}, func(i int, got []Comment) bool {
		c.Comments = append(c.Comments, got...)
		report(i + 1)
		if len(c.Comments) >= MaxComments {
			if len(c.Comments) > MaxComments || i+1 < len(items) {
				c.CappedComments = true
			}
			c.Comments = c.Comments[:MaxComments]
			return true
		}
		return false
	})
}

// testFile reports whether a path looks like a test.
func testFile(p string) bool {
	l := strings.ToLower(p)
	base := path.Base(l)
	return strings.Contains(l, "/test/") || strings.Contains(l, "/tests/") || strings.Contains(l, "__tests__/") ||
		strings.HasPrefix(l, "test/") || strings.HasPrefix(l, "tests/") || strings.Contains(l, "/spec/") ||
		strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") || strings.HasSuffix(strings.TrimSuffix(base, path.Ext(base)), "test") ||
		strings.HasSuffix(strings.TrimSuffix(base, path.Ext(base)), "tests")
}

func readPRs(ctx context.Context, o Options, items []searchItem, c *Collected) error {
	total := len(items)
	report := func(n int) {
		o.progress(api.TeammateBuild{Stage: api.BuildPRs, Done: n, Total: total,
			Message: fmt.Sprintf("read %d of %d of their PRs", n, total)})
	}
	report(0)
	return parallel(ctx, items, func(it searchItem) (OwnPR, error) {
		repo := it.repo()
		base := fmt.Sprintf("repos/%s/pulls/%d", repo, it.Number)
		b, err := get(ctx, base)
		if err != nil {
			return OwnPR{}, err
		}
		var pr struct {
			HTMLURL      string `json:"html_url"`
			Title        string `json:"title"`
			Body         string `json:"body"`
			Additions    int    `json:"additions"`
			Deletions    int    `json:"deletions"`
			ChangedFiles int    `json:"changed_files"`
			CreatedAt    string `json:"created_at"`
		}
		if err := json.Unmarshal(b, &pr); err != nil {
			return OwnPR{}, fmt.Errorf("reading %s: %w", base, err)
		}
		p := OwnPR{Repo: repo, Number: it.Number, URL: pr.HTMLURL, Title: pr.Title, Body: pr.Body,
			Additions: pr.Additions, Deletions: pr.Deletions, ChangedFiles: pr.ChangedFiles, At: pr.CreatedAt}
		if p.URL == "" {
			p.URL = it.HTMLURL
		}
		// One page of files is plenty to tell where they work and whether
		// tests changed.
		fb, err := get(ctx, base+"/files", "per_page="+strconv.Itoa(perPage), "page=1")
		if err != nil {
			return OwnPR{}, err
		}
		var files []struct {
			Filename string `json:"filename"`
		}
		if err := json.Unmarshal(fb, &files); err != nil {
			return OwnPR{}, fmt.Errorf("reading %s files: %w", base, err)
		}
		for _, f := range files {
			p.Files = append(p.Files, f.Filename)
			if testFile(f.Filename) {
				p.Tests = true
			}
		}
		return p, nil
	}, func(i int, p OwnPR) bool {
		c.PRs = append(c.PRs, p)
		report(i + 1)
		return false
	})
}

// Areas are the directories, two levels deep, their comments and PR files
// fall in most, per repo: computed here, not by the model.
func Areas(c Collected, max int) []api.ProfileArea {
	type key struct{ repo, dir string }
	n := map[key]int{}
	add := func(repo, file string) {
		if d := areaDir(file); d != "" {
			n[key{repo, d}]++
		}
	}
	for _, x := range c.Comments {
		if x.File != "" {
			add(x.Repo, x.File)
		}
	}
	for _, p := range c.PRs {
		for _, f := range p.Files {
			add(p.Repo, f)
		}
	}
	out := make([]api.ProfileArea, 0, len(n))
	for k, v := range n {
		out = append(out, api.ProfileArea{Repo: k.repo, Path: k.dir, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Repo+out[i].Path < out[j].Repo+out[j].Path
	})
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// areaDir is a file's directory, at most two levels deep, with a slash:
// "billing/webhooks/" for billing/webhooks/retry/send.go. A file at the
// top has none.
func areaDir(file string) string {
	dir := path.Dir(strings.TrimPrefix(file, "/"))
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	parts := strings.Split(dir, "/")
	if len(parts) > 2 {
		parts = parts[:2]
	}
	return strings.Join(parts, "/") + "/"
}

// CappedText says what was capped, for the profile: "the 400 most recent
// review comments and 60 most recent PRs".
func CappedText(c Collected) string {
	var parts []string
	if c.CappedComments {
		parts = append(parts, fmt.Sprintf("the %d most recent review comments", len(c.Comments)))
	}
	if c.CappedPRs {
		parts = append(parts, fmt.Sprintf("the %d most recent PRs", len(c.PRs)))
	}
	return strings.Join(parts, " and ")
}

// maxAvatar is the most an avatar image may take.
const maxAvatar = 2 << 20

// FetchAvatar downloads someone's GitHub avatar. Tests replace it.
var FetchAvatar = func(ctx context.Context, url string) ([]byte, error) {
	if !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("not an https avatar: %q", url)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatar+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxAvatar {
		return nil, errors.New("avatar is too big")
	}
	return b, nil
}
