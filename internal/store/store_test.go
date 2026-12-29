package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Fix login", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicket("w-1", api.Ticket{Key: "B2B-1", How: api.TicketLinked}); err != nil {
		t.Fatal(err)
	}
	_ = s.AddTicket("w-1", api.Ticket{Key: "B2B-1", How: api.TicketLinked}) // twice is fine
	if err := s.AddRepo("w-1", api.WorkRepo{Name: "tb", Path: "/tb", Worktree: "/f/tb", Branch: "B2B-1-fix"}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.UpdateTicket(api.Ticket{Key: "B2B-1", Title: "Login", Status: "To Do"}); len(ids) != 1 {
		t.Fatalf("UpdateTicket changed %v", ids)
	}
	if changed, _ := s.SetPRs("w-1", "tb", []api.PR{{Number: 7, State: "OPEN", CI: "passing"}}); !changed {
		t.Fatal("SetPRs reported no change")
	}
	if changed, _ := s.SetPRs("w-1", "tb", []api.PR{{Number: 7, State: "OPEN", CI: "passing"}}); changed {
		t.Fatal("SetPRs with the same PRs reported a change")
	}
	_ = s.SetSummary("w-1", "Fix the login")
	w, err := s.Get("w-1")
	if err != nil {
		t.Fatal(err)
	}
	if w.Summary != "Fix the login" || len(w.Tickets) != 1 || w.Tickets[0].Status != "To Do" ||
		len(w.Repos) != 1 || len(w.Repos[0].PRs) != 1 || w.Repos[0].PRs[0].Number != 7 {
		t.Fatalf("work = %+v", w)
	}
	if err := s.Delete("w-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("w-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

// Opening a database made by v0.1.0 adds the missing columns and keeps
// the works' data.
func TestOpenMigratesOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE works (id TEXT PRIMARY KEY, summary TEXT NOT NULL, folder TEXT NOT NULL,
		session TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'starting', error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL);
		INSERT INTO works VALUES ('w-1', 'Fix login', '/f', 'w-1', 'idle', '', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SetStatus("w-1", api.StatusNeedsInput, "has a question for you"); err != nil {
		t.Fatal(err)
	}
	w, err := s.Get("w-1")
	if err != nil {
		t.Fatal(err)
	}
	if w.Summary != "Fix login" || w.StatusDetail != "has a question for you" {
		t.Fatalf("work after the upgrade = %+v", w)
	}
	if w.Agent != "claude" || w.AgentSessionID != "" || w.Session != "w-1" {
		t.Fatalf("migrated work agent = %q, conversation = %q, tmux session = %q", w.Agent, w.AgentSessionID, w.Session)
	}
}

func TestWorkAgentSelectionPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := s.Insert(api.Work{ID: "implicit"}); err != nil || w.Agent != "claude" {
		t.Fatalf("default lead agent = %q, %v", w.Agent, err)
	}
	if _, err := s.Insert(api.Work{ID: "codex", Agent: "codex", Status: api.StatusQueued}); err != nil {
		t.Fatal(err)
	}
	// New works can use a different resolved machine default.
	if _, err := s.Insert(api.Work{ID: "muse", Agent: "muse"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, agent := range map[string]string{"implicit": "claude", "codex": "codex", "muse": "muse"} {
		if w, err := s.Get(id); err != nil || w.Agent != agent {
			t.Errorf("Get(%q) lead agent = %q, %v, want %q", id, w.Agent, err, agent)
		}
	}
}

func TestWorkAgentSessionIDPersistsSeparatelyFromTmux(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.Insert(api.Work{ID: "w-1", Session: "tmux-w-1", Agent: "codex", AgentSessionID: "native-1"})
	if err != nil || w.AgentSessionID != "native-1" || w.Session != "tmux-w-1" {
		t.Fatalf("Insert: conversation = %q, tmux session = %q, err %v", w.AgentSessionID, w.Session, err)
	}
	if err := s.SetAgentSessionID("w-1", "native-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err = s.Get("w-1")
	if err != nil || w.AgentSessionID != "native-2" || w.Session != "tmux-w-1" || w.Agent != "codex" {
		t.Fatalf("after reopen: agent = %q, conversation = %q, tmux session = %q, err %v", w.Agent, w.AgentSessionID, w.Session, err)
	}
	if err := s.SetAgentSessionID("w-1", ""); err != nil {
		t.Fatal(err)
	}
	var sessionID sql.NullString
	if err := s.db.QueryRow(`SELECT agent_session_id FROM works WHERE id = 'w-1'`).Scan(&sessionID); err != nil || sessionID.Valid {
		t.Fatalf("cleared conversation = %v, %v, want NULL", sessionID, err)
	}
	if err := s.SetAgentSessionID("missing", "native-3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetAgentSessionID for missing work = %v, want %v", err, ErrNotFound)
	}
}

// Links an earlier build kept as docs move on open: a PR's address to the
// work's linked PRs, a Jira issue's page to its tickets. Other docs stay.
func TestOpenMovesPRAndTicketLinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Lock down", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	for i, u := range []string{"https://github.com/acme/infra/pull/6948", "https://example.atlassian.net/browse/PLAT-5882", "https://claude.ai/artifact/abc"} {
		if _, err := s.db.Exec(`INSERT INTO work_links (work_id, n, url, norm, title, kind, source, created_at, updated_at)
			VALUES ('w-1', ?, ?, ?, 'x', 'link', 'agent', 1, 1)`, i+1, u, u); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err := s.Get("w-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.LinkedPRs) != 1 || w.LinkedPRs[0].Number != 6948 || w.LinkedPRs[0].Repo != "acme/infra" {
		t.Fatalf("linked PRs = %+v", w.LinkedPRs)
	}
	if len(w.Tickets) != 1 || w.Tickets[0].Key != "PLAT-5882" {
		t.Fatalf("tickets = %+v", w.Tickets)
	}
	if len(w.Links) != 1 || w.Links[0].URL != "https://claude.ai/artifact/abc" {
		t.Fatalf("docs left = %+v", w.Links)
	}
}

// An agent stopped by completing can still report a status on its way out;
// that must not bring the work back.
func TestCompletedWorkKeepsItsStatus(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Sweep", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkCompleted("w-1", 1); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.SetStatus("w-1", api.StatusWorking, ""); err != nil || changed {
		t.Fatalf("SetStatus on a completed work: changed %v, err %v", changed, err)
	}
	if w, _ := s.Get("w-1"); w.Status != api.StatusCompleted {
		t.Fatalf("status = %q, want completed", w.Status)
	}
}

// A database from before transcripts gets the column, empty, and keeps the
// latest path a hook gives.
func TestTranscriptOnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE works (id TEXT PRIMARY KEY, summary TEXT NOT NULL, folder TEXT NOT NULL,
		session TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'starting', error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL);
		INSERT INTO works VALUES ('w-1', 'Fix login', '/f', 'w-1', 'idle', '', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.Transcript("w-1"); err != nil || got != "" {
		t.Fatalf("transcript before any hook = %q, %v", got, err)
	}
	for _, c := range []struct {
		path    string
		changed bool
	}{{"/p/a.jsonl", true}, {"/p/a.jsonl", false}, {"/p/b.jsonl", true}} {
		if changed, err := s.SetTranscript("w-1", c.path); err != nil || changed != c.changed {
			t.Fatalf("SetTranscript(%s) = %v, %v", c.path, changed, err)
		}
	}
	if got, _ := s.Transcript("w-1"); got != "/p/b.jsonl" {
		t.Fatalf("transcript = %q, want the latest", got)
	}
	if _, err := s.Transcript("w-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown work: %v", err)
	}
	// Reopening keeps it.
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Transcript("w-1"); got != "/p/b.jsonl" {
		t.Fatalf("transcript after reopening = %q", got)
	}
}

// A work's build box keeps whether it runs Docker: routing and the work's
// CLAUDE.md read it back.
func TestBuildBoxKeepsDocker(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Fix login", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBuildBox("w-1", &api.BuildBox{Provider: "daytona", ID: "sb-1", Name: "crispy-rigatoni", Docker: true}); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Get("w-1"); err != nil || w.BuildBox == nil || !w.BuildBox.Docker {
		t.Fatalf("box: %+v %v", w.BuildBox, err)
	}
}

// What GitHub says about a linked PR is kept whole.
func TestUpdateLinkedPR(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Ship it", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	pr := api.PR{Repo: "acme/api", Number: 9, URL: "https://github.com/acme/api/pull/9", State: "OPEN"}
	if _, err := s.LinkPR("w-1", pr); err != nil {
		t.Fatal(err)
	}
	pr.Title, pr.CI, pr.Base, pr.Head, pr.Conflict = "Login", "passing", "main", "login", true
	if ids, err := s.UpdateLinkedPR(pr); err != nil || len(ids) != 1 {
		t.Fatalf("changed %v, %v", ids, err)
	}
	if w, err := s.Get("w-1"); err != nil || !reflect.DeepEqual(w.LinkedPRs, []api.PR{pr}) {
		t.Fatalf("linked PRs = %+v, %v", w.LinkedPRs, err)
	}
}

// A PR removed from a work stays gone: one found from its branch is hidden
// across refreshes, a linked one is forgotten and not brought back when the
// agent touches it again, and linking one by hand shows it again.
func TestUnlinkHidesBranchAndLinkedPRs(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(api.Work{ID: "w-1", Summary: "Ship it", Folder: "/f", Session: "w-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRepo("w-1", api.WorkRepo{Name: "web", Path: "/r/web", Worktree: "/f/web", Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	branch := []api.PR{{Number: 1, URL: "https://github.com/acme/web/pull/1"}, {Number: 2, URL: "https://github.com/acme/web/pull/2"}}
	if _, err := s.SetPRs("w-1", "web", branch); err != nil {
		t.Fatal(err)
	}
	linked := api.PR{Repo: "acme/api", Number: 9, URL: "https://github.com/acme/api/pull/9"}
	if _, err := s.LinkPR("w-1", linked); err != nil {
		t.Fatal(err)
	}

	for _, u := range []string{branch[0].URL, linked.URL} {
		if err := s.UnlinkPR("w-1", u); err != nil {
			t.Fatal(err)
		}
	}
	// The next refresh finds the same branch PRs; the agent links #9 again.
	if _, err := s.SetPRs("w-1", "web", append([]api.PR{}, branch...)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPR("w-1", linked); err != nil {
		t.Fatal(err)
	}
	w, err := s.Get("w-1")
	if err != nil {
		t.Fatal(err)
	}
	if prs := w.Repos[0].PRs; len(prs) != 1 || prs[0].Number != 2 {
		t.Fatalf("branch PRs = %+v", prs)
	}
	if len(w.LinkedPRs) != 0 {
		t.Fatalf("linked PRs = %+v", w.LinkedPRs)
	}

	if err := s.UnhidePR("w-1", branch[0].URL); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Get("w-1"); len(w.Repos[0].PRs) != 2 {
		t.Fatalf("after unhiding, branch PRs = %+v", w.Repos[0].PRs)
	}
	if err := s.UnlinkPR("w-nope", branch[0].URL); err != ErrNotFound {
		t.Fatalf("unlinking from a missing work: %v", err)
	}
}

func TestFreshLaunchCannotRecoverPreviousConversation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err := s.Insert(api.Work{ID: "w-1", Session: "w-1", Agent: "codex", Status: api.StatusEnded, AgentSessionID: "previous"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartFreshAgent(w.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginAgentLaunch(w.ID, "new"); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.RecordLead(w.ID, "codex", "new", "previous", false); err != nil || changed {
		t.Fatal("fresh launch reused previous conversation", changed, err)
	}
	if changed, err := s.RecordLead(w.ID, "codex", "new", "current", false); err != nil || !changed {
		t.Fatal("fresh launch lost new conversation", changed, err)
	}
}
