package store

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// approvalsSchema keeps Lasagna's approvals: the ones waiting for the user,
// so they survive a restart, and the answered ones, whose outcome shows in
// the work's chat. Request is what to do on Approve, as the daemon wrote
// it (JSON).
const approvalsSchema = `
CREATE TABLE IF NOT EXISTS approvals (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	work_id    TEXT NOT NULL,
	kind       TEXT NOT NULL,
	summary    TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	repo       TEXT NOT NULL DEFAULT '',
	space      TEXT NOT NULL DEFAULT '',
	title      TEXT NOT NULL DEFAULT '',
	draft      INTEGER NOT NULL DEFAULT 0,
	request    TEXT NOT NULL DEFAULT '{}',
	state      TEXT NOT NULL,
	outcome    TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	decided_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS approvals_state ON approvals (state);
CREATE INDEX IF NOT EXISTS approvals_work ON approvals (work_id);`

// ErrNoApproval means no approval has that id.
var ErrNoApproval = errors.New("no such approval")

// StoredApproval is an approval and what to do when it is approved.
type StoredApproval struct {
	api.Approval
	Request string
}

const approvalCols = `id, work_id, kind, summary, detail, repo, space, title, draft, request, state, outcome, url, created_at, decided_at`

func scanApproval(row interface{ Scan(...any) error }) (StoredApproval, error) {
	var a StoredApproval
	var id int64
	err := row.Scan(&id, &a.Work, &a.Kind, &a.Summary, &a.Detail, &a.Repo, &a.Space, &a.Title, &a.Draft,
		&a.Request, &a.State, &a.Outcome, &a.URL, &a.Created, &a.Decided)
	a.ID = fmt.Sprintf("a-%d", id)
	return a, err
}

func approvalNumber(id string) (int64, error) {
	var n int64
	if _, err := fmt.Sscanf(id, "a-%d", &n); err != nil {
		return 0, ErrNoApproval
	}
	return n, nil
}

// AddApproval records an approval and returns it with its id.
func (s *Store) AddApproval(a api.Approval, request string) (api.Approval, error) {
	if request == "" {
		request = "{}"
	}
	res, err := s.db.Exec(`INSERT INTO approvals (work_id, kind, summary, detail, repo, space, title, draft, request, state, outcome, url, created_at, decided_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.Work, a.Kind, a.Summary, a.Detail, a.Repo, a.Space, a.Title, a.Draft,
		request, a.State, a.Outcome, a.URL, a.Created, a.Decided)
	if err != nil {
		return a, err
	}
	n, _ := res.LastInsertId()
	a.ID = fmt.Sprintf("a-%d", n)
	return a, nil
}

// FinishApproval records an approval's answer and what came of it.
func (s *Store) FinishApproval(id, state, outcome, url string, at int64) error {
	n, err := approvalNumber(id)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE approvals SET state = ?, outcome = ?, url = ?, decided_at = ? WHERE id = ?`, state, outcome, url, at, n)
	return err
}

// Approval returns one approval.
func (s *Store) Approval(id string) (StoredApproval, error) {
	n, err := approvalNumber(id)
	if err != nil {
		return StoredApproval{}, err
	}
	a, err := scanApproval(s.db.QueryRow(`SELECT `+approvalCols+` FROM approvals WHERE id = ?`, n))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNoApproval
	}
	return a, err
}

// PendingApprovals lists every approval still waiting, oldest first.
func (s *Store) PendingApprovals() ([]StoredApproval, error) {
	return s.approvals(`SELECT `+approvalCols+` FROM approvals WHERE state = ? ORDER BY id`, api.ApprovalPending)
}

// ApprovalCards lists a work's answered approvals that have an outcome to
// show in its chat, oldest first.
func (s *Store) ApprovalCards(work string) ([]StoredApproval, error) {
	return s.approvals(`SELECT `+approvalCols+` FROM approvals WHERE work_id = ? AND state != ? AND outcome != '' ORDER BY id`, work, api.ApprovalPending)
}

func (s *Store) approvals(q string, args ...any) ([]StoredApproval, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredApproval
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAutoApprove sets a work's own Approvals setting: api.AutoOn, AutoOff
// or "" for the settings.
func (s *Store) SetAutoApprove(id, v string) error {
	res, err := s.db.Exec(`UPDATE works SET auto_approve = ? WHERE id = ?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
