package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

var tmAliasRE = regexp.MustCompile(`(\w+): search\(type: ISSUE, query: "((?:[^"\\]|\\.)*)"`)

// refreshSetup is Dana's built profile with one line of the user's own,
// a gh that finds nothing and records the searches, and a claude that
// fails if it is ever run.
func refreshSetup(t *testing.T) (*wfServer, func() []string) {
	t.Helper()
	ws := newWFServer(t)
	bin := filepath.Join(ws.dir, "bin")
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := teammates.Dir(ws.StateDir)
	p := api.Teammate{Login: "dortiz", Name: "Dana Ortiz", Repos: []string{"acme/api"}, Since: teammates.Since6m,
		Comments: true, PRs: true, Updated: time.Now().Add(-time.Hour).Unix(),
		Asks: []api.ProfileLine{{ID: teammates.LineID(api.SectionAsks, "Log errors"), Text: "Log errors"}}}
	if err := teammates.Save(dir, teammates.File{Profile: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := teammates.Update(dir, "dortiz", func(f *teammates.File) error {
		_, err := teammates.ApplyEdit(f, api.ProfileEdit{Section: api.SectionAsks, Text: "Say what support will notice"}, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var searches []string
	old := teammates.GH
	teammates.GH = func(_ context.Context, args ...string) ([]byte, error) {
		all := strings.Join(args, " ")
		switch {
		case strings.Contains(all, "users/dortiz"):
			return []byte(`{"login":"dortiz","name":"Dana Ortiz"}`), nil
		case len(args) > 1 && args[1] == "graphql":
			data := map[string]any{"rateLimit": map[string]any{"remaining": 4000, "resetAt": "2026-12-04T20:00:00Z"}}
			for _, m := range tmAliasRE.FindAllStringSubmatch(all, -1) {
				mu.Lock()
				searches = append(searches, m[2])
				mu.Unlock()
				data[m[1]] = map[string]any{"issueCount": 0, "nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}
			}
			return json.Marshal(map[string]any{"data": data})
		}
		return nil, errors.New("fake gh: no answer for " + all)
	}
	t.Cleanup(func() { teammates.GH = old })
	return ws, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, searches...)
	}
}

func (ws *wfServer) builtAgain(t *testing.T, before int64) api.Teammate {
	t.Helper()
	var got api.Teammate
	waitFor(t, "the build", func() bool {
		got, _ = ws.teammate("dortiz")
		return got.Build == nil && got.Updated > before
	})
	return got
}

// A refresh that goes back two years over new repos saves both, reads with
// them, and keeps the user's own line. A later plain refresh (and the
// fortnightly one) keeps the new settings.
func TestRefreshChangesWhatItLearnsFrom(t *testing.T) {
	ws, searches := refreshSetup(t)
	before, _ := ws.teammate("dortiz")
	got, err := ws.RefreshTeammate("dortiz", api.RefreshTeammate{Since: "24m", Repos: []string{"acme/web", "acme/api"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Since != teammates.Since2y || strings.Join(got.Repos, ",") != "acme/web,acme/api" || got.Build == nil {
		t.Fatalf("after refresh: since %q repos %v build %v", got.Since, got.Repos, got.Build)
	}
	// It ran straight away, so another refresh is turned down until it ends.
	if _, err := ws.RefreshTeammate("dortiz", api.RefreshTeammate{}); !errors.Is(err, errBuilding) {
		t.Fatalf("second refresh: %v", err)
	}
	got = ws.builtAgain(t, before.Updated)
	from := time.Now().AddDate(-2, 0, 0).Format("2006-01-02")
	s := searches()
	if len(s) != 2 || !strings.HasPrefix(s[0], "repo:acme/web repo:acme/api ") || !strings.Contains(strings.Join(s, " "), ">="+from) {
		t.Fatalf("searches = %q, want both repos from %s", s, from)
	}
	if len(got.Asks) != 1 || got.Asks[0].Text != "Say what support will notice" || !got.Asks[0].Mine {
		t.Fatalf("asks = %+v, want only the user's line", got.Asks)
	}
	if _, err := ws.RefreshTeammate("dortiz", api.RefreshTeammate{}); err != nil {
		t.Fatal(err)
	}
	got = ws.builtAgain(t, got.Updated-1)
	if got.Since != teammates.Since2y || len(got.Repos) != 2 || !got.Comments || !got.PRs {
		t.Fatalf("a plain refresh changed the settings: %+v", got)
	}
}

// A refresh is checked like an add, and a bad one changes nothing.
func TestRefreshValidates(t *testing.T) {
	ws, _ := refreshSetup(t)
	no := false
	for _, c := range []struct {
		req  api.RefreshTeammate
		want string
	}{
		{api.RefreshTeammate{Since: "5y"}, "isn't a range"},
		{api.RefreshTeammate{Repos: []string{}}, "at least one repo"},
		{api.RefreshTeammate{Repos: []string{"nowhere"}}, "doesn't know a repo"},
		{api.RefreshTeammate{Comments: &no, PRs: &no}, "or both"},
	} {
		if _, err := ws.RefreshTeammate("dortiz", c.req); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want %q", c.req, err, c.want)
		}
	}
	if _, err := ws.RefreshTeammate("nobody", api.RefreshTeammate{}); !errors.Is(err, teammates.ErrNoTeammate) {
		t.Errorf("unknown login: %v", err)
	}
	got, _ := ws.teammate("dortiz")
	if got.Since != teammates.Since6m || strings.Join(got.Repos, ",") != "acme/api" || got.Build != nil {
		t.Fatalf("a refused refresh changed the profile: %+v", got)
	}
}

// A guest is added from public GitHub and built like a teammate, from
// review comments on other people's PRs only: their replies on their own
// PR are counted, not read; what they review, their expertise and the
// profile's strength come with it.
func TestAddGuestBuildsFromPublicReviews(t *testing.T) {
	ws := newWFServer(t)
	answer := `{"result":"","structured_output":{"asks":[{"text":"A benchmark with every perf claim","count":1,"evidence":["https://github.com/quill-db/quill/pull/1#r1"]}],` +
		`"style":[],"blocks":[],"reviews":[{"text":"Approves write-path changes","count":1,"evidence":["https://github.com/quill-db/quill/pull/3"]}],"topics":["Storage engines"]}}`
	if err := os.WriteFile(filepath.Join(ws.dir, "bin", "claude"), []byte("#!/bin/sh\ncat >/dev/null\necho '"+answer+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	node := func(n int, author, state, body string, comments int) map[string]any {
		return map[string]any{"number": n, "url": "https://github.com/quill-db/quill/pull/" + string(rune('0'+n)), "title": "Change",
			"repository": map[string]any{"nameWithOwner": "quill-db/quill", "primaryLanguage": map[string]any{"name": "Go"}},
			"author":     map[string]any{"login": author},
			"reviews":    map[string]any{"nodes": []any{map[string]any{"state": state, "body": body, "comments": map[string]any{"totalCount": comments}}}}}
	}
	old := teammates.GH
	teammates.GH = func(_ context.Context, args ...string) ([]byte, error) {
		all := strings.Join(args, " ")
		switch {
		case strings.Contains(all, "users/mkovacs"):
			return []byte(`{"login":"mkovacs","name":"Mira Kovacs"}`), nil
		case len(args) > 1 && args[1] == "graphql":
			data := map[string]any{}
			for _, m := range tmAliasRE.FindAllStringSubmatch(all, -1) {
				nodes := []any{}
				if strings.Contains(m[2], "reviewed-by:mkovacs") {
					nodes = []any{node(1, "treyes", "COMMENTED", "", 1), node(2, "mkovacs", "COMMENTED", "Applied as written", 2), node(3, "lvogel", "APPROVED", "", 0)}
				}
				data[m[1]] = map[string]any{"issueCount": len(nodes), "nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false}}
			}
			return json.Marshal(map[string]any{"data": data})
		case strings.Contains(all, "pulls/1/comments"):
			return []byte(`[{"user":{"login":"mkovacs"},"html_url":"https://github.com/quill-db/quill/pull/1#r1","path":"wal/write.go","line":3,"body":"Numbers, please.","created_at":"2026-11-02T00:00:00Z"}]`), nil
		case strings.Contains(all, "/comments"), strings.Contains(all, "/reviews"):
			return []byte(`[]`), nil
		}
		return nil, errors.New("fake gh: no answer for " + all)
	}
	t.Cleanup(func() { teammates.GH = old })
	if _, err := ws.AddTeammate(context.Background(), api.AddTeammate{Login: "mkovacs", Repos: []string{"quill-db/quill"}, Guest: true,
		Suggested: "Because web uses quill"}); err != nil {
		t.Fatal(err)
	}
	var got api.Teammate
	waitFor(t, "the guest's build", func() bool {
		got, _ = ws.teammate("mkovacs")
		return got.Build == nil && (got.Updated > 0 || got.Error != "")
	})
	if got.Error != "" {
		t.Fatal(got.Error)
	}
	if got.Source != api.SourceGuest || got.Suggested != "Because web uses quill" || got.ReadComments != 1 || got.Filtered != 3 {
		t.Fatalf("guest = source %q suggested %q read %d filtered %d", got.Source, got.Suggested, got.ReadComments, got.Filtered)
	}
	if len(got.Reviews) != 1 || len(got.Asks) != 1 || got.Strength != api.StrengthThin || len(got.Areas) != 0 {
		t.Fatalf("reviews %+v asks %+v strength %q areas %+v", got.Reviews, got.Asks, got.Strength, got.Areas)
	}
	if len(got.Expertise) != 2 || got.Expertise[0] != (api.Expertise{Name: "Go", Kind: api.ExpertiseLanguage, Count: 2}) || got.Expertise[1].Name != "Storage engines" {
		t.Fatalf("expertise = %+v", got.Expertise)
	}
}
