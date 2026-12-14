// Package store keeps a node's works in one SQLite file.
package store

import (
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
var ErrNotFound = errors.New("no such work")

// Store is the node's database.
type Store struct{ db *sql.DB }

// The first builds' spaces table is dropped: works replace spaces, and those
// builds kept no data worth moving.
const schema = `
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
);`

// Open opens (and if needed creates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// One writer at a time is plenty for a node, and avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating schema: %w", err)
	}
	for _, c := range []struct{ name, decl string }{
		{"status_detail", "TEXT NOT NULL DEFAULT ''"},
		{"completed_at", "INTEGER NOT NULL DEFAULT 0"},
		{"parent_id", "TEXT NOT NULL DEFAULT ''"},
		{"handoff", "TEXT NOT NULL DEFAULT ''"},
		{"ticket_space", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, "works", c.name, c.decl); err != nil {
			db.Close()
			return nil, fmt.Errorf("adding works.%s: %w", c.name, err)
		}
	}
	// The agent's transcript, as its hooks last gave it: NULL until one says.
	if err := addColumn(db, "works", "transcript", "TEXT"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding works.transcript: %w", err)
	}
	// Whether a work's build box runs Docker, so docker commands go there.
	if err := addColumn(db, "work_build_box", "docker", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding work_build_box.docker: %w", err)
	}
	// Pinned works stay at the top of the rail and the app's sidebar.
	if err := addColumn(db, "works", "pinned", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding works.pinned: %w", err)
	}
	// A work's own Approvals setting: on, off, or '' for the settings.
	if err := addColumn(db, "works", "auto_approve", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding works.auto_approve: %w", err)
	}
	if err := addColumn(db, "work_tickets", "checked_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding work_tickets.checked_at: %w", err)
	}
	// A linked PR's comments and reviews, counted for workflows.
	if err := addColumn(db, "work_prs", "comments", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding work_prs.comments: %w", err)
	}
	if err := addColumn(db, "work_prs", "failing", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding work_prs.failing: %w", err)
	}
	if _, err := db.Exec(runsSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating workflow_runs: %w", err)
	}
	// A Before rule's round: the takes it held a PR or commit for.
	if err := addColumn(db, "workflow_runs", "before", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding workflow_runs.before: %w", err)
	}
	// A plan rule's round: the takes on a plan, with it.
	if err := addColumn(db, "workflow_runs", "planning", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("adding workflow_runs.planning: %w", err)
	}
	// A round that was holding when the daemon stopped never finishes; the
	// agent's next try starts a new one.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'failed', error = 'Lasagna stopped while it ran.' WHERE state = 'running' AND before != ''`); err != nil {
		db.Close()
		return nil, fmt.Errorf("closing workflow rounds: %w", err)
	}
	// A plan Lasagna holds for Start, a plan being revised for the user's
	// feedback, and takes back after approval carry on after a restart: the
	// daemon picks their rounds up again. Any other round answered Claude
	// Code's dialog, which the card can't follow after a restart.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'done', planning = json_set(planning, '$.phase', 'ended', '$.note', 'Lasagna restarted while this plan waited.')
		WHERE planning != '' AND json_extract(planning, '$.phase') NOT IN ('approved', 'ended', 'starting', 'after', 'sent')
		AND COALESCE(json_extract(planning, '$.held'), 0) = 0`); err != nil {
		db.Close()
		return nil, fmt.Errorf("closing plan rounds: %w", err)
	}
	// Takes that ran when the daemon stopped never come back.
	if _, err := db.Exec(`UPDATE workflow_runs SET state = 'done' WHERE planning != '' AND state = 'running'`); err != nil {
		db.Close()
		return nil, fmt.Errorf("closing plan takes: %w", err)
	}
	st := &Store{db: db}
	if err := st.openTeammates(); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating teammates tables: %w", err)
	}
	if err := st.openPairing(); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating pairing tables: %w", err)
	}
	if _, err := db.Exec(deliveriesSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating deliveries tables: %w", err)
	}
	if _, err := db.Exec(approvalsSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating approvals table: %w", err)
	}
	if err := st.moveLinks(); err != nil {
		db.Close()
		return nil, fmt.Errorf("moving PR and ticket links: %w", err)
	}
	return st, nil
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
		(title != ? OR state != ? OR draft != ? OR ci != ? OR review != ? OR comments != ? OR failing != ?)`, p.URL, p.Title, p.State, p.Draft, p.CI, p.Review, p.Comments, strings.Join(p.Failing, "\n"))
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
	_, err = s.db.Exec(`UPDATE work_prs SET title = ?, state = ?, draft = ?, ci = ?, review = ?, comments = ?, failing = ? WHERE url = ?`,
		p.Title, p.State, p.Draft, p.CI, p.Review, p.Comments, strings.Join(p.Failing, "\n"), p.URL)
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
	_, err := s.db.Exec(`INSERT INTO works (id, summary, folder, session, status, created_at, parent_id, handoff, ticket_space) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Summary, w.Folder, w.Session, w.Status, w.Created, w.ParentID, w.Handoff, w.TicketSpace)
	if err != nil {
		return api.Work{}, err
	}
	return s.Get(w.ID)
}

// Get returns one work with its tickets and repos.
func (s *Store) Get(id string) (api.Work, error) {
	var w api.Work
	err := s.db.QueryRow(`SELECT id, summary, folder, session, status, status_detail, error, created_at, completed_at, parent_id, handoff, ticket_space, pinned, auto_approve FROM works WHERE id = ?`, id).
		Scan(&w.ID, &w.Summary, &w.Folder, &w.Session, &w.Status, &w.StatusDetail, &w.Error, &w.Created, &w.Completed, &w.ParentID, &w.Handoff, &w.TicketSpace, &w.Pinned, &w.AutoApprove)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Work{}, ErrNotFound
	}
	if err != nil {
		return api.Work{}, err
	}
	return w, s.fill(&w)
}

func (s *Store) fill(w *api.Work) error {
	w.Tickets, w.Repos, w.Attachments, w.Links, w.LinkedPRs = []api.Ticket{}, []api.WorkRepo{}, []api.Attachment{}, []api.Link{}, []api.PR{}
	hidden, err := s.hiddenPRs(w.ID)
	if err != nil {
		return err
	}
	prs, err := s.db.Query(`SELECT url, repo, number, title, state, draft, ci, review, comments, failing FROM work_prs WHERE work_id = ? ORDER BY seq`, w.ID)
	if err != nil {
		return err
	}
	for prs.Next() {
		var p api.PR
		var failing string
		if err := prs.Scan(&p.URL, &p.Repo, &p.Number, &p.Title, &p.State, &p.Draft, &p.CI, &p.Review, &p.Comments, &failing); err != nil {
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
	if err == nil {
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
		return s.exec(`DELETE FROM work_build_box WHERE work_id = ?`, id)
	}
	return s.exec(`INSERT INTO work_build_box (work_id, provider, box_id, box_name, fallback, docker) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(work_id) DO UPDATE SET provider = excluded.provider, box_id = excluded.box_id, box_name = excluded.box_name, fallback = excluded.fallback, docker = excluded.docker`,
		id, b.Provider, b.ID, b.Name, b.Fallback, b.Docker)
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
	var title string
	err := s.db.QueryRow(`SELECT title FROM work_links WHERE work_id = ? AND norm = ?`, id, norm).Scan(&title)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = s.db.Exec(`INSERT INTO work_links (work_id, n, url, norm, title, kind, source, created_at, updated_at)
			VALUES (?, (SELECT COALESCE(MAX(n), 0) + 1 FROM work_links WHERE work_id = ?), ?, ?, ?, ?, ?, ?, ?)`,
			id, id, l.URL, norm, l.Title, l.Kind, l.Source, now, now)
		return err == nil, err
	case err != nil:
		return false, err
	}
	if l.Title == "" || l.Title == title {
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
	res, err := s.db.Exec(`UPDATE works SET status = ?, status_detail = ? WHERE id = ? AND status != ? AND (status != ? OR status_detail != ?)`,
		status, detail, id, api.StatusCompleted, status, detail)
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

// AddNode keeps a joined node with its token's hash (never the token). A
// node of the same name is replaced: it is the same machine joining again.
func (s *Store) AddNode(n api.Node, tokenHash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM nodes WHERE name = ?`, n.Name); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO nodes (id, name, token_hash, version, last_seen, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		n.ID, n.Name, tokenHash, n.Version, n.LastSeen, n.Created); err != nil {
		return err
	}
	return tx.Commit()
}

const nodeCols = `id, name, version, last_seen, created_at`

func scanNode(row interface{ Scan(...any) error }) (api.Node, error) {
	var n api.Node
	err := row.Scan(&n.ID, &n.Name, &n.Version, &n.LastSeen, &n.Created)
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

// NodeByToken finds the node whose token hashes to tokenHash.
func (s *Store) NodeByToken(tokenHash string) (api.Node, error) {
	return scanNode(s.db.QueryRow(`SELECT `+nodeCols+` FROM nodes WHERE token_hash = ?`, tokenHash))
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
