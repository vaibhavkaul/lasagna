// Package store keeps a node's works in one SQLite file.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go, so the binary stays static

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/doclinks"
)

// ErrNotFound means no work has that id.
var ErrNotFound = errors.New("no such task")

// Store is the node's database.
type Store struct{ db *sql.DB }

// The first builds' spaces table is dropped: works replace spaces, and those
// builds kept no data worth moving.
const schema = offlineSchema + outboxSchema + `
DROP TABLE IF EXISTS spaces;
CREATE TABLE IF NOT EXISTS works (
	id         TEXT PRIMARY KEY,
	summary    TEXT NOT NULL,
	folder     TEXT NOT NULL,
	session    TEXT NOT NULL,
	status     TEXT NOT NULL DEFAULT 'starting',
	status_detail TEXT NOT NULL DEFAULT '',
	completed_at INTEGER NOT NULL DEFAULT 0,
	error      TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS work_tickets (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	key     TEXT NOT NULL,
	how     TEXT NOT NULL,
	title   TEXT NOT NULL DEFAULT '',
	status  TEXT NOT NULL DEFAULT '',
	url     TEXT NOT NULL DEFAULT '',
	seq     INTEGER NOT NULL,
	PRIMARY KEY (work_id, key)
);
CREATE TABLE IF NOT EXISTS work_repos (
	work_id  TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	name     TEXT NOT NULL,
	path     TEXT NOT NULL,
	worktree TEXT NOT NULL,
	branch   TEXT NOT NULL,
	prs      TEXT NOT NULL DEFAULT '[]',
	seq      INTEGER NOT NULL,
	PRIMARY KEY (work_id, name)
);
CREATE TABLE IF NOT EXISTS work_attachments (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	n       INTEGER NOT NULL,
	name    TEXT NOT NULL,
	path    TEXT NOT NULL,
	size    INTEGER NOT NULL,
	PRIMARY KEY (work_id, n)
);
CREATE TABLE IF NOT EXISTS work_presented_artifacts (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	id      TEXT NOT NULL,
	path    TEXT NOT NULL,
	url     TEXT NOT NULL,
	title   TEXT NOT NULL,
	seq     INTEGER NOT NULL,
	PRIMARY KEY (work_id, id)
);
CREATE INDEX IF NOT EXISTS work_presented_artifacts_order ON work_presented_artifacts (work_id, seq DESC);
CREATE TABLE IF NOT EXISTS work_links (
	work_id    TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	n          INTEGER NOT NULL,
	url        TEXT NOT NULL,
	norm       TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	kind       TEXT NOT NULL,
	source     TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (work_id, n),
	UNIQUE (work_id, norm)
);
CREATE TABLE IF NOT EXISTS work_prs (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	url     TEXT NOT NULL,
	repo    TEXT NOT NULL,
	number  INTEGER NOT NULL,
	title   TEXT NOT NULL DEFAULT '',
	state   TEXT NOT NULL DEFAULT '',
	draft   INTEGER NOT NULL DEFAULT 0,
	ci      TEXT NOT NULL DEFAULT '',
	review  TEXT NOT NULL DEFAULT '',
	seq     INTEGER NOT NULL,
	PRIMARY KEY (work_id, url)
);
CREATE TABLE IF NOT EXISTS work_hidden_prs (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	url     TEXT NOT NULL,
	PRIMARY KEY (work_id, url)
);
CREATE TABLE IF NOT EXISTS nodes (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL UNIQUE,
	token_hash TEXT NOT NULL UNIQUE,
	version    TEXT NOT NULL DEFAULT '',
	last_seen  INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS work_build_box (
	work_id  TEXT PRIMARY KEY REFERENCES works(id) ON DELETE CASCADE,
	provider TEXT NOT NULL,
	box_id   TEXT NOT NULL,
	box_name TEXT NOT NULL DEFAULT '',
	fallback TEXT NOT NULL DEFAULT ''
);` + artifactVersionsSchema

// Open opens (and if needed creates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// One writer at a time is plenty for a node, and avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	st := &Store{db: db}
	if err := st.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

// columns are the ones added since their tables were first made, so a
// database from an older Lasagna gets them. One already there is left
// alone.
var columns = []struct{ table, name, decl string }{
	{"works", "status_detail", "TEXT NOT NULL DEFAULT ''"},
	{"works", "completed_at", "INTEGER NOT NULL DEFAULT 0"},
	{"works", "agent", "TEXT NOT NULL DEFAULT 'claude'"},
	{"works", "agent_session_id", "TEXT"},
	{"works", "agent_launch_id", "TEXT"},
	{"works", "agent_previous_session_id", "TEXT"},
	{"works", "parent_id", "TEXT NOT NULL DEFAULT ''"},
	{"works", "handoff", "TEXT NOT NULL DEFAULT ''"},
	{"works", "ticket_space", "TEXT NOT NULL DEFAULT ''"},
	// The agent's transcript, as its hooks last gave it: NULL until one says.
	{"works", "transcript", "TEXT"},
	// Whether a work's build box runs Docker, so docker commands go there.
	{"work_build_box", "docker", "INTEGER NOT NULL DEFAULT 0"},
	// Pinned works stay at the top of the app's sidebar.
	{"works", "pinned", "INTEGER NOT NULL DEFAULT 0"},
	// A work's own Approvals setting: on, off, or '' for the settings.
	{"works", "auto_approve", "TEXT NOT NULL DEFAULT ''"},
	// A work made in a plain folder, without the work dir's repos.
	{"works", "plain", "INTEGER NOT NULL DEFAULT 0"},
	// A plain work's output folder, made the first time it saves
	// something for the user to keep.
	{"works", "output", "TEXT NOT NULL DEFAULT ''"},
	{"work_tickets", "checked_at", "INTEGER NOT NULL DEFAULT 0"},
	// A linked PR's comments and reviews, counted for workflows.
	{"work_prs", "comments", "INTEGER NOT NULL DEFAULT 0"},
	{"work_prs", "failing", "TEXT NOT NULL DEFAULT ''"},
	// A linked PR's base and head branches, for showing stacks.
	{"work_prs", "base", "TEXT NOT NULL DEFAULT ''"},
	{"work_prs", "head", "TEXT NOT NULL DEFAULT ''"},
	{"work_prs", "conflict", "INTEGER NOT NULL DEFAULT 0"},
	{"work_prs", "commit_sha", "TEXT NOT NULL DEFAULT ''"},
	// A Before rule's round: the takes it held a PR or commit for.
	{"workflow_runs", "before", "TEXT NOT NULL DEFAULT ''"},
	// A plan rule's round: the takes on a plan, with it.
	{"workflow_runs", "planning", "TEXT NOT NULL DEFAULT ''"},
	// Whether a node joined over the network, which keeps the network
	// listener up; a cloud machine joins through its tunnel or relay
	// instead. Nodes from before this was kept are taken to be on the
	// network.
	{"nodes", "lan", "INTEGER NOT NULL DEFAULT 1"},
	// A node's client certificate (its serial), and the one before it
	// while a renewal settles. A node without one joined before node
	// connections were encrypted: it connects with its token alone until
	// it joins again.
	{"nodes", "cert_serial", "TEXT NOT NULL DEFAULT ''"},
	{"nodes", "prev_serial", "TEXT NOT NULL DEFAULT ''"},
	// A doc the user renamed keeps their name.
	{"work_links", "named", "INTEGER NOT NULL DEFAULT 0"},
}

// migrate makes the tables, brings an older database's up to date, and
// settles what a stopped daemon left running.
func (s *Store) migrate() error {
	db := s.db
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("creating schema: %w", err)
	}
	if _, err := db.Exec(runsSchema); err != nil {
		return fmt.Errorf("creating workflow_runs: %w", err)
	}
	for _, c := range columns {
		if err := addColumn(db, c.table, c.name, c.decl); err != nil {
			return fmt.Errorf("adding %s.%s: %w", c.table, c.name, err)
		}
	}
	// Plain works from before output folders ran in their output folder:
	// it stays both.
	if _, err := db.Exec(`UPDATE works SET output = folder WHERE plain = 1 AND output = '' AND folder NOT LIKE '%/work/' || id`); err != nil {
		return fmt.Errorf("keeping plain works' folders: %w", err)
	}
	// A round that was holding when the daemon stopped never finishes; the
	// agent's next try starts a new one.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'failed', error = 'Lasagna stopped while it ran.' WHERE state = 'running' AND before != ''`); err != nil {
		return fmt.Errorf("closing workflow rounds: %w", err)
	}
	// A plan Lasagna holds for Start, a plan being revised for the user's
	// feedback, and takes back after approval carry on after a restart: the
	// daemon picks their rounds up again. Any other round answered Claude
	// Code's dialog, which the card can't follow after a restart.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'done', planning = json_set(planning, '$.phase', 'ended', '$.note', 'Lasagna restarted while this plan waited.')
		WHERE planning != '' AND json_extract(planning, '$.phase') NOT IN ('approved', 'ended', 'starting', 'after', 'sent')
		AND COALESCE(json_extract(planning, '$.held'), 0) = 0`); err != nil {
		return fmt.Errorf("closing plan rounds: %w", err)
	}
	// Takes that ran when the daemon stopped never come back.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'done' WHERE planning != '' AND state = 'running'`); err != nil {
		return fmt.Errorf("closing plan takes: %w", err)
	}
	if err := s.openTeammates(); err != nil {
		return fmt.Errorf("creating teammates tables: %w", err)
	}
	if err := s.openPairing(); err != nil {
		return fmt.Errorf("creating pairing tables: %w", err)
	}
	if _, err := db.Exec(deliveriesSchema); err != nil {
		return fmt.Errorf("creating deliveries tables: %w", err)
	}
	if _, err := db.Exec(approvalsSchema); err != nil {
		return fmt.Errorf("creating approvals table: %w", err)
	}
	if _, err := db.Exec(areasSchema); err != nil {
		return fmt.Errorf("creating areas tables: %w", err)
	}
	if err := addColumn(db, "work_places", "priority", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("adding work priorities: %w", err)
	}
	if _, err := db.Exec(stagesSchema); err != nil {
		return fmt.Errorf("creating the stages table: %w", err)
	}
	for _, c := range []string{"decisions", "test", "setup_repo", "setup_check", "then_", "options"} {
		if err := addColumn(db, "work_stages", c, "TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("adding task hand-offs: %w", err)
		}
	}
	if _, err := db.Exec(intakesSchema); err != nil {
		return fmt.Errorf("creating the intakes table: %w", err)
	}
	if _, err := db.Exec(projectsSchema + namesSchema); err != nil {
		return fmt.Errorf("creating the project tables: %w", err)
	}
	for _, c := range []struct{ name, decl string }{
		{"proposed", "INTEGER NOT NULL DEFAULT 0"}, {"why", "TEXT NOT NULL DEFAULT ''"}, {"brief", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, "project_subtasks", c.name, c.decl); err != nil {
			return fmt.Errorf("adding proposed PRs: %w", err)
		}
	}
	// Where a project's subtasks are built, and the ones on their way there.
	if err := addColumn(db, "project_plans", "machine", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("adding a project's machine: %w", err)
	}
	if err := addColumn(db, "project_plans", "trial", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("adding a project's trial: %w", err)
	}
	for _, c := range []struct{ table, name, decl string }{
		{"project_plans", "phases", "TEXT NOT NULL DEFAULT ''"}, {"project_plans", "priority", "TEXT NOT NULL DEFAULT ''"},
		{"project_plans", "approved", "INTEGER NOT NULL DEFAULT 0"}, {"project_plans", "rev", "INTEGER NOT NULL DEFAULT 0"},
		{"project_plans", "changes", "TEXT NOT NULL DEFAULT ''"},
		{"project_plans", "verifier", "TEXT NOT NULL DEFAULT ''"},
		{"project_plans", "summary", "TEXT NOT NULL DEFAULT ''"}, {"project_plans", "out_of_scope", "TEXT NOT NULL DEFAULT ''"},
		{"project_subtasks", "short", "TEXT NOT NULL DEFAULT ''"},
		{"works", "verifies", "INTEGER NOT NULL DEFAULT 0"},
		{"project_subtasks", "phase", "TEXT NOT NULL DEFAULT ''"}, {"project_subtasks", "what", "TEXT NOT NULL DEFAULT ''"},
		{"project_subtasks", "check_", "TEXT NOT NULL DEFAULT ''"}, {"project_subtasks", "risk", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, c.table, c.name, c.decl); err != nil {
			return fmt.Errorf("adding phases: %w", err)
		}
	}
	// Plans from before approval was kept: one whose tasks were made was
	// agreed to.
	if _, err := db.Exec(`UPDATE project_plans SET approved = MAX(updated, 1) WHERE approved = 0 AND EXISTS
		(SELECT 1 FROM project_subtasks t WHERE t.project_id = project_plans.work_id AND t.proposed = 0 AND t.linked = 0 AND t.work_id != '')`); err != nil {
		return fmt.Errorf("marking approved plans: %w", err)
	}
	if err := addColumn(db, "project_subtasks", "move_to", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("adding a subtask's move: %w", err)
	}
	for _, c := range []struct{ name, decl string }{
		{"retired", "INTEGER NOT NULL DEFAULT 0"}, {"retired_by", "TEXT NOT NULL DEFAULT ''"}, {"retired_why", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, "project_subtasks", c.name, c.decl); err != nil {
			return fmt.Errorf("adding retired subtasks: %w", err)
		}
	}
	if err := s.moveLinks(); err != nil {
		return fmt.Errorf("moving PR and ticket links: %w", err)
	}
	if err := s.nameLinks(); err != nil {
		return fmt.Errorf("naming docs: %w", err)
	}
	if _, err := db.Exec(serversSchema); err != nil {
		return fmt.Errorf("creating work_servers: %w", err)
	}
	return nil
}

// serversSchema holds what each work's agent said it runs at a web
// address, by the address's normalized form.
const serversSchema = `CREATE TABLE IF NOT EXISTS work_servers (
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	norm    TEXT NOT NULL,
	name    TEXT NOT NULL,
	url     TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (work_id, norm)
)`

// AddServer records a server of the work, or renames it: one per address.
func (s *Store) AddServer(id, norm, name, url string) error {
	_, err := s.db.Exec(`INSERT INTO work_servers (work_id, norm, name, url, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (work_id, norm) DO UPDATE SET name = excluded.name, url = excluded.url`, id, norm, name, url, time.Now().Unix())
	return err
}

// RemoveServer forgets the work's server with this address or name, and
// says whether there was one.
func (s *Store) RemoveServer(id, norm, name string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM work_servers WHERE work_id = ? AND (norm = ? OR lower(name) = lower(?))`, id, norm, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Servers lists the work's servers, oldest first.
func (s *Store) Servers(id string) ([]api.WorkServer, error) {
	rows, err := s.db.Query(`SELECT name, url FROM work_servers WHERE work_id = ? ORDER BY created_at, norm`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.WorkServer
	for rows.Next() {
		var v api.WorkServer
		if err := rows.Scan(&v.Name, &v.URL); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// nameLinks gives a doc stored under a generic name ("Claude artifact")
// the real name another work has for it.
func (s *Store) nameLinks() error {
	rows, err := s.db.Query(`SELECT DISTINCT norm, url, title FROM work_links WHERE named = 0`)
	if err != nil {
		return err
	}
	var generic []string
	for rows.Next() {
		var norm, u, title string
		if err := rows.Scan(&norm, &u, &title); err != nil {
			rows.Close()
			return err
		}
		if doclinks.Generic(u, title) {
			generic = append(generic, norm)
		}
	}
	rows.Close()
	for _, norm := range generic {
		if t := s.realTitle(norm); t != "" {
			if _, err := s.NameLinks(norm, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// realTitle is a real name some work has for the doc, if any.
func (s *Store) realTitle(norm string) string {
	rows, err := s.db.Query(`SELECT url, title FROM work_links WHERE norm = ? ORDER BY named DESC, updated_at DESC`, norm)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var u, t string
		if rows.Scan(&u, &t) == nil && !doclinks.Generic(u, t) {
			return t
		}
	}
	return ""
}

// NameLinks gives every work's copy of the doc that still has a generic
// name this title, and says which works changed. A name the user gave
// stays.
func (s *Store) NameLinks(norm, title string) ([]string, error) {
	rows, err := s.db.Query(`SELECT work_id, url, title FROM work_links WHERE norm = ? AND named = 0`, norm)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id, u, t string
		if err := rows.Scan(&id, &u, &t); err != nil {
			rows.Close()
			return nil, err
		}
		if doclinks.Generic(u, t) && t != title {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if _, err := s.db.Exec(`UPDATE work_links SET title = ?, updated_at = ? WHERE work_id = ? AND norm = ?`, title, time.Now().Unix(), id, norm); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// RenameLink names link n of the work as the user wants; capture never
// changes it again. An empty title goes back to the doc's own.
func (s *Store) RenameLink(id string, n int, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		var u, norm string
		if err := s.db.QueryRow(`SELECT url, norm FROM work_links WHERE work_id = ? AND n = ?`, id, n).Scan(&u, &norm); err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE work_links SET named = 0 WHERE work_id = ? AND n = ?`, id, n); err != nil {
			return err
		}
		title = s.realTitle(norm)
		if title == "" {
			title = doclinks.Title(u)
		}
		return s.exec(`UPDATE work_links SET title = ?, updated_at = ? WHERE work_id = ? AND n = ?`, title, time.Now().Unix(), id, n)
	}
	return s.exec(`UPDATE work_links SET title = ?, named = 1, updated_at = ? WHERE work_id = ? AND n = ?`, title, time.Now().Unix(), id, n)
}

// moveLinks turns docs that are really pull requests or Jira issues into
// the work's linked PRs and tickets. Earlier builds kept every link as a
// doc.
func (s *Store) moveLinks() error {
	rows, err := s.db.Query(`SELECT work_id, n, url FROM work_links`)
	if err != nil {
		return err
	}
	type row struct {
		work, url string
		n         int
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.work, &r.n, &r.url); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	for _, r := range all {
		if repo, number, url, ok := doclinks.PullRequest(r.url); ok {
			if _, err := s.LinkPR(r.work, api.PR{Repo: repo, Number: number, URL: url}); err != nil {
				return err
			}
		} else if key, ok := doclinks.JiraKey(r.url); ok {
			if err := s.AddTicket(r.work, api.Ticket{Key: key, How: api.TicketLinked}); err != nil {
				return err
			}
		} else {
			continue
		}
		if err := s.DeleteLink(r.work, r.n); err != nil {
			return err
		}
	}
	return nil
}

// LinkPR adds an existing pull request to a work and reports whether it
// was new to it.
func (s *Store) LinkPR(id string, p api.PR) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO work_prs (work_id, url, repo, number, title, state, draft, ci, review, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM work_prs WHERE work_id = ?))`,
		id, p.URL, p.Repo, p.Number, p.Title, p.State, p.Draft, p.CI, p.Review, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// UnlinkPR removes a pull request from a work: a linked one is forgotten,
// and any PR, linked or found from the work's branches, is hidden from it
// so a refresh or the agent touching it again doesn't bring it back.
func (s *Store) UnlinkPR(id, url string) error {
	if _, err := s.db.Exec(`DELETE FROM work_prs WHERE work_id = ? AND url = ?`, id, url); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO work_hidden_prs (work_id, url) SELECT id, ? FROM works WHERE id = ?`, url, id); err != nil {
		return err
	}
	var one int
	if err := s.db.QueryRow(`SELECT 1 FROM works WHERE id = ?`, id).Scan(&one); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

// UnhidePR shows a pull request the user removed from a work again, as
// when they link it by hand.
func (s *Store) UnhidePR(id, url string) error {
	_, err := s.db.Exec(`DELETE FROM work_hidden_prs WHERE work_id = ? AND url = ?`, id, url)
	return err
}

// UpdateLinkedPR records what GitHub says about a linked pull request, in
// every work that links it, and returns the ids of the works that changed.
func (s *Store) UpdateLinkedPR(p api.PR) ([]string, error) {
	rows, err := s.db.Query(`SELECT work_id FROM work_prs WHERE url = ? AND
		(title != ? OR state != ? OR draft != ? OR ci != ? OR review != ? OR comments != ? OR failing != ? OR base != ? OR head != ? OR conflict != ? OR commit_sha != ?)`,
		p.URL, p.Title, p.State, p.Draft, p.CI, p.Review, p.Comments, strings.Join(p.Failing, "\n"), p.Base, p.Head, p.Conflict, p.Commit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	_, err = s.db.Exec(`UPDATE work_prs SET title = ?, state = ?, draft = ?, ci = ?, review = ?, comments = ?, failing = ?, base = ?, head = ?, conflict = ?, commit_sha = ? WHERE url = ?`,
		p.Title, p.State, p.Draft, p.CI, p.Review, p.Comments, strings.Join(p.Failing, "\n"), p.Base, p.Head, p.Conflict, p.Commit, p.URL)
	return ids, err
}

// hiddenPRs are the pull requests the user removed from a work, by their
// canonical address.
func (s *Store) hiddenPRs(id string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT url FROM work_hidden_prs WHERE work_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out[canonicalPR(u)] = true
	}
	return out, rows.Err()
}

// canonicalPR is a pull request's address as doclinks writes it, so one
// gh gives and one the user pasted compare equal.
func canonicalPR(u string) string {
	if _, _, c, ok := doclinks.PullRequest(u); ok {
		return c
	}
	return u
}

// addColumn adds a column a database made by an earlier build lacks.
func addColumn(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl)
	return err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Insert records a new work (without tickets or repos).
func (s *Store) Insert(w api.Work) (api.Work, error) {
	if w.Created == 0 {
		w.Created = time.Now().Unix()
	}
	if w.Status == "" {
		w.Status = api.StatusStarting
	}
	if w.Agent == "" {
		w.Agent = "claude"
	}
	_, err := s.db.Exec(`INSERT INTO works (id, summary, folder, session, status, created_at,
		parent_id, handoff, ticket_space, plain, agent, agent_session_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''))`,
		w.ID, w.Summary, w.Folder, w.Session, w.Status, w.Created,
		w.ParentID, w.Handoff, w.TicketSpace, w.Plain, w.Agent, w.AgentSessionID)
	if err != nil {
		return api.Work{}, err
	}
	return s.Get(w.ID)
}

// Get returns one work with its tickets and repos.
func (s *Store) Get(id string) (api.Work, error) {
	var w api.Work
	var sessionID, launch sql.NullString
	err := s.db.QueryRow(`SELECT id, summary, folder, session, status, status_detail, error, created_at,
		completed_at, parent_id, handoff, ticket_space, pinned, plain, output, agent, agent_session_id, agent_launch_id
		FROM works WHERE id = ?`, id).
		Scan(&w.ID, &w.Summary, &w.Folder, &w.Session, &w.Status, &w.StatusDetail, &w.Error, &w.Created,
			&w.Completed, &w.ParentID, &w.Handoff, &w.TicketSpace, &w.Pinned, &w.Plain, &w.Output, &w.Agent, &sessionID, &launch)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Work{}, ErrNotFound
	}
	if err != nil {
		return api.Work{}, err
	}
	w.AgentSessionID = sessionID.String
	if launch.String != "" && sessionID.String != "" && (w.Agent == "codex" || w.Agent == "muse") && w.Status == api.StatusRunning {
		w.OfflineQueueKey = fmt.Sprintf("%x", sha256.Sum256([]byte(launch.String)))
	}
	return w, s.fill(&w)
}

func (s *Store) fill(w *api.Work) error {
	w.Tickets, w.Repos, w.Attachments, w.Links, w.LinkedPRs = []api.Ticket{}, []api.WorkRepo{}, []api.Attachment{}, []api.Link{}, []api.PR{}
	hidden, err := s.hiddenPRs(w.ID)
	if err != nil {
		return err
	}
	prs, err := s.db.Query(`SELECT url, repo, number, title, state, draft, ci, review, comments, failing, base, head, conflict, commit_sha FROM work_prs WHERE work_id = ? ORDER BY seq`, w.ID)
	if err != nil {
		return err
	}
	for prs.Next() {
		var p api.PR
		var failing string
		if err := prs.Scan(&p.URL, &p.Repo, &p.Number, &p.Title, &p.State, &p.Draft, &p.CI, &p.Review, &p.Comments, &failing, &p.Base, &p.Head, &p.Conflict, &p.Commit); err != nil {
			prs.Close()
			return err
		}
		if failing != "" {
			p.Failing = strings.Split(failing, "\n")
		}
		if !hidden[canonicalPR(p.URL)] {
			w.LinkedPRs = append(w.LinkedPRs, p)
		}
	}
	prs.Close()
	rows, err := s.db.Query(`SELECT key, how, title, status, url, checked_at FROM work_tickets WHERE work_id = ? ORDER BY seq`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t api.Ticket
		if err := rows.Scan(&t.Key, &t.How, &t.Title, &t.Status, &t.URL, &t.Checked); err != nil {
			rows.Close()
			return err
		}
		w.Tickets = append(w.Tickets, t)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT name, path, worktree, branch, prs FROM work_repos WHERE work_id = ? ORDER BY seq`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r api.WorkRepo
		var prs string
		if err := rows.Scan(&r.Name, &r.Path, &r.Worktree, &r.Branch, &prs); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(prs), &r.PRs)
		if len(hidden) > 0 {
			shown := r.PRs[:0]
			for _, p := range r.PRs {
				if !hidden[canonicalPR(p.URL)] {
					shown = append(shown, p)
				}
			}
			r.PRs = shown
		}
		w.Repos = append(w.Repos, r)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT n, name, path, size FROM work_attachments WHERE work_id = ? ORDER BY n`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a api.Attachment
		if err := rows.Scan(&a.N, &a.Name, &a.Path, &a.Size); err != nil {
			rows.Close()
			return err
		}
		w.Attachments = append(w.Attachments, a)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT n, url, title, kind, source, created_at, updated_at FROM work_links WHERE work_id = ? ORDER BY n`, w.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l api.Link
		if err := rows.Scan(&l.N, &l.URL, &l.Title, &l.Kind, &l.Source, &l.Created, &l.Updated); err != nil {
			return err
		}
		w.Links = append(w.Links, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var b api.BuildBox
	err = s.db.QueryRow(`SELECT provider, box_id, box_name, fallback, docker FROM work_build_box WHERE work_id = ?`, w.ID).
		Scan(&b.Provider, &b.ID, &b.Name, &b.Fallback, &b.Docker)
	if err == nil && b.ID == "" {
		w.BuildsHere = true
	} else if err == nil {
		w.BuildBox = &b
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// SetBuildBox sends a work's heavy commands to a build box, or (nil) back
// to this Mac.
func (s *Store) SetBuildBox(id string, b *api.BuildBox) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	if b == nil || b.ID == "" {
		// None to delete is fine.
		_, err := s.db.Exec(`DELETE FROM work_build_box WHERE work_id = ?`, id)
		return err
	}
	return s.exec(`INSERT INTO work_build_box (work_id, provider, box_id, box_name, fallback, docker) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(work_id) DO UPDATE SET provider = excluded.provider, box_id = excluded.box_id, box_name = excluded.box_name, fallback = excluded.fallback, docker = excluded.docker`,
		id, b.Provider, b.ID, b.Name, b.Fallback, b.Docker)
}

// SetBuildsHere keeps the user's pick of this Mac for a work's heavy
// commands: a build box row without a box.
func (s *Store) SetBuildsHere(id string) error {
	return s.exec(`INSERT INTO work_build_box (work_id, provider, box_id) VALUES (?, '', '')
		ON CONFLICT(work_id) DO UPDATE SET provider = '', box_id = '', box_name = '', fallback = '', docker = 0`, id)
}

// BuildBoxWorks lists the works building on a box.
func (s *Store) BuildBoxWorks(boxID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT b.work_id FROM work_build_box b JOIN works w ON w.id = b.work_id WHERE b.box_id = ? AND w.status != ? ORDER BY b.work_id`, boxID, api.StatusCompleted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// UpsertLink records a doc of the work. norm is the URL's normalized form:
// the same doc again (republished, or added by hand after it was seen)
// updates its title, and not its source, rather than adding a second row.
// It reports whether anything changed.
func (s *Store) UpsertLink(id, norm string, l api.Link) (bool, error) {
	now := time.Now().Unix()
	if doclinks.Generic(l.URL, l.Title) {
		// Another work may know the doc's real name.
		if t := s.realTitle(norm); t != "" {
			l.Title = t
		}
	}
	var title string
	var named bool
	err := s.db.QueryRow(`SELECT title, named FROM work_links WHERE work_id = ? AND norm = ?`, id, norm).Scan(&title, &named)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = s.db.Exec(`INSERT INTO work_links (work_id, n, url, norm, title, kind, source, created_at, updated_at)
			VALUES (?, (SELECT COALESCE(MAX(n), 0) + 1 FROM work_links WHERE work_id = ?), ?, ?, ?, ?, ?, ?, ?)`,
			id, id, l.URL, norm, l.Title, l.Kind, l.Source, now, now)
		return err == nil, err
	case err != nil:
		return false, err
	}
	// The user's name stays, and a generic one never replaces a real one.
	if named || l.Title == title || doclinks.Generic(l.URL, l.Title) {
		return false, nil
	}
	_, err = s.db.Exec(`UPDATE work_links SET title = ?, updated_at = ? WHERE work_id = ? AND norm = ?`, l.Title, now, id, norm)
	return err == nil, err
}

// DeleteLink forgets link n of the work.
func (s *Store) DeleteLink(id string, n int) error {
	return s.exec(`DELETE FROM work_links WHERE work_id = ? AND n = ?`, id, n)
}

// NextAttachment is the number the work's next attachment gets.
func (s *Store) NextAttachment(id string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COALESCE(MAX(n), 0) + 1 FROM work_attachments WHERE work_id = ?`, id).Scan(&n)
	return n, err
}

// AddAttachment records an image saved in the work's folder.
func (s *Store) AddAttachment(id string, a api.Attachment) error {
	_, err := s.db.Exec(`INSERT INTO work_attachments (work_id, n, name, path, size) VALUES (?, ?, ?, ?, ?)`,
		id, a.N, a.Name, a.Path, a.Size)
	return err
}

// List returns every work, oldest first.
func (s *Store) List() ([]api.Work, error) {
	return s.query(`SELECT id FROM works WHERE status != ? ORDER BY created_at, id`, api.StatusCompleted)
}

// Completed returns the record of every completed work, most recent first.
func (s *Store) Completed() ([]api.Work, error) {
	return s.query(`SELECT id FROM works WHERE status = ? ORDER BY completed_at DESC, id`, api.StatusCompleted)
}

// MarkCompleted turns a work into its record: completed at at, with no
// folder, worktrees or attachments left. Its summary, tickets, repos'
// branches and PRs, and docs stay.
func (s *Store) MarkCompleted(id string, at int64) error {
	if _, err := s.db.Exec(`UPDATE work_repos SET worktree = '' WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_attachments WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_servers WHERE work_id = ?`, id); err != nil {
		return err
	}
	return s.exec(`UPDATE works SET status = ?, status_detail = '', completed_at = ?, folder = '' WHERE id = ?`,
		api.StatusCompleted, at, id)
}

// MarkMoved completes a work that moved to another machine: unlike
// MarkCompleted, its folder and worktrees stay, and detail says where it
// went.
func (s *Store) MarkMoved(id string, at int64, detail string) error {
	return s.exec(`UPDATE works SET status = ?, status_detail = ?, completed_at = ? WHERE id = ?`,
		api.StatusCompleted, detail, at, id)
}

// query returns the works whose ids q selects, in its order.
func (s *Store) query(q string, args ...any) ([]api.Work, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	works := []api.Work{}
	for _, id := range ids {
		w, err := s.Get(id)
		if err != nil {
			return nil, err
		}
		works = append(works, w)
	}
	return works, nil
}

func (s *Store) exec(q string, args ...any) error {
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetStatus changes a work's status and what it is waiting on, and reports
// whether either changed.
func (s *Store) SetStatus(id, status, detail string) (bool, error) {
	// A completed work stays completed: an agent stopped by completing
	// still sends a status or two on its way out.
	// If a fresh agent ended before binding a conversation, restore the previous
	// one and discard its launch token in the same update.
	res, err := s.db.Exec(`UPDATE works SET status = ?1, status_detail = ?2,
		agent_session_id = CASE WHEN ?1 = 'ended' THEN COALESCE(agent_session_id, agent_previous_session_id) ELSE agent_session_id END,
		agent_launch_id = CASE WHEN ?1 = 'ended' AND agent_previous_session_id IS NOT NULL THEN NULL ELSE agent_launch_id END,
		agent_previous_session_id = CASE WHEN ?1 = 'ended' THEN NULL ELSE agent_previous_session_id END
		WHERE id = ?3 AND status != 'completed' AND (status != ?1 OR status_detail != ?2)`, status, detail, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetPinned pins or unpins a work.
func (s *Store) SetPinned(id string, pinned bool) error {
	res, err := s.db.Exec(`UPDATE works SET pinned = ? WHERE id = ?`, pinned, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAgentSessionID records the lead agent's native conversation ID. An empty
// ID clears it.
func (s *Store) SetAgentSessionID(id, sessionID string) error {
	return s.exec(`UPDATE works SET agent_session_id = NULLIF(?, ''), agent_previous_session_id = NULL WHERE id = ?`, sessionID, id)
}

// SetTranscript records the path of a work's agent's transcript and reports
// whether it changed. A /clear or a resume moves it to a new file.
func (s *Store) SetTranscript(id, path string) (bool, error) {
	res, err := s.db.Exec(`UPDATE works SET transcript = ? WHERE id = ? AND transcript IS NOT ?`, path, id, path)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Transcript is the path of a work's agent's transcript, or "" when no hook
// has said yet.
func (s *Store) Transcript(id string) (string, error) {
	var path sql.NullString
	err := s.db.QueryRow(`SELECT transcript FROM works WHERE id = ?`, id).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return path.String, err
}

// SetSummary changes a work's summary.
func (s *Store) SetSummary(id, summary string) error {
	return s.exec(`UPDATE works SET summary = ? WHERE id = ?`, summary, id)
}

// SetOutput records a plain work's output folder.
func (s *Store) SetOutput(id, dir string) error {
	return s.exec(`UPDATE works SET output = ? WHERE id = ?`, dir, id)
}

// SetError records the last refresh problem ("" clears it) and reports
// whether it changed.
func (s *Store) SetError(id, msg string) (bool, error) {
	res, err := s.db.Exec(`UPDATE works SET error = ? WHERE id = ? AND error != ?`, msg, id, msg)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AddTicket links a ticket; linking one twice is a no-op.
func (s *Store) AddTicket(id string, t api.Ticket) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO work_tickets (work_id, key, how, title, status, url, seq, checked_at)
		VALUES (?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM work_tickets WHERE work_id = ?), ?)`,
		id, t.Key, t.How, t.Title, t.Status, t.URL, id, t.Checked)
	return err
}

// ReportTicket links a ticket to a work, or updates it there, with the
// title, status and URL an agent read with its own Jira tools; fields it
// left empty keep what was there. Checked records when.
func (s *Store) ReportTicket(id string, t api.Ticket) error {
	if err := s.AddTicket(id, t); err != nil {
		return err
	}
	return s.exec(`UPDATE work_tickets SET
		title = CASE WHEN ? != '' THEN ? ELSE title END,
		status = CASE WHEN ? != '' THEN ? ELSE status END,
		url = CASE WHEN ? != '' THEN ? ELSE url END,
		checked_at = ?
		WHERE work_id = ? AND key = ?`,
		t.Title, t.Title, t.Status, t.Status, t.URL, t.URL, t.Checked, id, t.Key)
}

// UpdateTicket sets a ticket's title, status and URL in every work that has
// it, and returns the ids of the works that changed.
func (s *Store) UpdateTicket(t api.Ticket) ([]string, error) {
	rows, err := s.db.Query(`SELECT work_id FROM work_tickets WHERE key = ? AND (title != ? OR status != ? OR url != ?)`,
		t.Key, t.Title, t.Status, t.URL)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	_, err = s.db.Exec(`UPDATE work_tickets SET title = ?, status = ?, url = ? WHERE key = ?`, t.Title, t.Status, t.URL, t.Key)
	return ids, err
}

// AddRepo records a repo the work touches.
func (s *Store) AddRepo(id string, r api.WorkRepo) error {
	_, err := s.db.Exec(`INSERT INTO work_repos (work_id, name, path, worktree, branch, seq)
		VALUES (?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM work_repos WHERE work_id = ?))`,
		id, r.Name, r.Path, r.Worktree, r.Branch, id)
	return err
}

// SetWorkHandoff replaces what a work not yet started is handed.
func (s *Store) SetWorkHandoff(id, handoff string) error {
	_, err := s.db.Exec(`UPDATE works SET handoff = ? WHERE id = ?`, handoff, id)
	return err
}

// SetPRs records a repo's PRs and reports whether they changed.
func (s *Store) SetPRs(id, repo string, prs []api.PR) (bool, error) {
	if prs == nil {
		prs = []api.PR{}
	}
	b, _ := json.Marshal(prs)
	res, err := s.db.Exec(`UPDATE work_repos SET prs = ? WHERE work_id = ? AND name = ? AND prs != ?`, string(b), id, repo, string(b))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Delete forgets a work, its tickets and its repos.
func (s *Store) Delete(id string) error {
	if _, err := s.db.Exec(`DELETE FROM work_tickets WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_repos WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_attachments WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_links WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_prs WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_hidden_prs WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_stages WHERE work_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM work_intakes WHERE work_id = ?`, id); err != nil {
		return err
	}
	if err := s.ForgetProject(id); err != nil {
		return err
	}
	return s.exec(`DELETE FROM works WHERE id = ?`, id)
}

// RewritePrefix changes every stored path that starts with from to start
// with to instead: work folders and repo worktrees, after the state
// directory moves.
func (s *Store) RewritePrefix(from, to string) error {
	n := len(from) + 1
	for _, q := range []string{
		`UPDATE works SET folder = ? || substr(folder, ?) WHERE substr(folder, 1, ?) = ?`,
		`UPDATE work_repos SET worktree = ? || substr(worktree, ?) WHERE substr(worktree, 1, ?) = ?`,
	} {
		if _, err := s.db.Exec(q, to, n, len(from), from); err != nil {
			return err
		}
	}
	return nil
}

// ErrNoNode means no node has that id, name or token.
var ErrNoNode = errors.New("no such node")

// AddNode keeps a joined node with its token's hash (never the token) and
// its certificate's serial. A node of the same name is replaced: it is the
// same machine joining again, and its old token and certificate stop
// working. lan says it joined over the network.
func (s *Store) AddNode(n api.Node, tokenHash string, lan bool, serial string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM nodes WHERE name = ?`, n.Name); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO nodes (id, name, token_hash, version, last_seen, created_at, lan, cert_serial) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.Name, tokenHash, n.Version, n.LastSeen, n.Created, lan, serial); err != nil {
		return err
	}
	return tx.Commit()
}

const nodeCols = `id, name, version, last_seen, created_at, cert_serial = ''`

func scanNode(row interface{ Scan(...any) error }) (api.Node, error) {
	var n api.Node
	err := row.Scan(&n.ID, &n.Name, &n.Version, &n.LastSeen, &n.Created, &n.Legacy)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNoNode
	}
	return n, err
}

// Nodes lists the joined nodes by name.
func (s *Store) Nodes() ([]api.Node, error) {
	rows, err := s.db.Query(`SELECT ` + nodeCols + ` FROM nodes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AnyLANNode reports whether some node joined over the network.
func (s *Store) AnyLANNode() (bool, error) {
	var any bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM nodes WHERE lan = 1)`).Scan(&any)
	return any, err
}

// NodeByToken finds the node whose token hashes to tokenHash.
func (s *Store) NodeByToken(tokenHash string) (api.Node, error) {
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE token_hash = ?`, tokenHash))
}

// NodeByCert finds the node a client certificate names: its id, with a
// serial that is its current certificate's or the one just renewed away.
// A forgotten node, or one that joined again since, isn't found.
func (s *Store) NodeByCert(id, serial string) (api.Node, error) {
	if serial == "" {
		return api.Node{}, ErrNoNode
	}
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE id = ? AND (cert_serial = ? OR prev_serial = ?)`, id, serial, serial))
}

// RenewNodeCert records a node's new certificate; the old one keeps
// working until the node uses the new one, so a renewal the node never
// got doesn't lock it out.
func (s *Store) RenewNodeCert(id, serial string) error {
	res, err := s.db.Exec(`UPDATE nodes SET prev_serial = cert_serial, cert_serial = ? WHERE id = ? AND cert_serial != ''`, serial, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoNode
	}
	return nil
}

// FindNode finds a node by id or name.
func (s *Store) FindNode(idOrName string) (api.Node, error) {
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE id = ? OR name = ?`, idOrName, idOrName))
}

// SeenNode records a node's version and when it was last connected.
func (s *Store) SeenNode(id, version string, at int64) error {
	_, err := s.db.Exec(`UPDATE nodes SET version = CASE WHEN ? = '' THEN version ELSE ? END, last_seen = ? WHERE id = ?`, version, version, at, id)
	return err
}

// DeleteNode forgets a node, which revokes its token.
func (s *Store) DeleteNode(id string) error {
	res, err := s.db.Exec(`DELETE FROM nodes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoNode
	}
	return nil
}

// StartFreshAgent makes a native work ready to bind a fresh conversation.
// Keep the previous ID across daemon restarts until the new agent binds one.
func (s *Store) StartFreshAgent(id string) error {
	return s.exec(`UPDATE works SET status = 'running', status_detail = '',
		agent_previous_session_id = agent_session_id, agent_session_id = NULL, agent_launch_id = NULL
		WHERE id = ? AND status = 'ended'`, id)
}

// BeginAgentLaunch keeps the correlation token across daemon restarts so a
// late hook from an old pane cannot take over a work's conversation.
func (s *Store) BeginAgentLaunch(id, launch string) error {
	return s.exec("UPDATE works SET agent_launch_id=? WHERE id=?", launch, id)
}

// RecordLead binds the first matching ID atomically. A helper or stale launch
// cannot overwrite a binding. Claude's /clear starts a new native session.
func (s *Store) RecordLead(id, agent, launch, session string, clear bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE works SET agent_session_id=?, agent_previous_session_id=NULL WHERE id=? AND agent=? AND agent_launch_id=?
 AND status NOT IN ('completed','ended','queued') AND (agent_session_id IS NULL OR ?)
 AND (agent_previous_session_id IS NULL OR agent_previous_session_id != ?)`, session, id, agent, launch, clear, session)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}
