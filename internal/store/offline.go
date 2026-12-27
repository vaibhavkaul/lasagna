package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// The main holds these until a joined machine can accept them into its
// native outbox. Removing or replacing that machine drops its held text.
const offlineSchema = `
CREATE TABLE IF NOT EXISTS offline_outbox (
 id TEXT PRIMARY KEY, node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
 work TEXT NOT NULL, session TEXT NOT NULL, launch TEXT NOT NULL, agent TEXT NOT NULL,
 body TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued', error TEXT NOT NULL DEFAULT '',
 created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS offline_waiting ON offline_outbox(work,state);
`

type OfflineMessage struct {
	api.QueuedMessage
	Node, Work, Launch, Agent, State string
	Created                          int64
}

func (s *Store) HoldOffline(node string, w api.Work, id, text string) error {
	now := time.Now().Unix()
	_, _ = s.db.Exec("DELETE FROM offline_outbox WHERE state IN ('failed','cancelled') AND created < ?", now-86400)
	return s.exec("INSERT INTO offline_outbox(id,node,work,session,launch,agent,body,created) VALUES(?,?,?,?,?,?,?,?)", id, node, w.ID, w.AgentSessionID, w.OfflineQueueKey, w.Agent, text, now)
}

func (s *Store) OfflineMessages(work string) ([]OfflineMessage, error) {
	// An empty filter is used by the dispatcher, which takes one head per work.
	q := `SELECT id,node,work,session,launch,agent,body,state,created FROM offline_outbox WHERE `
	var args []any
	if work == "" {
		q += `rowid IN (SELECT min(rowid) FROM offline_outbox WHERE state IN ('queued','sending') GROUP BY work)`
	} else {
		q += `work=? AND state IN ('queued','sending') ORDER BY rowid`
		args = append(args, work)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ms []OfflineMessage
	for rows.Next() {
		var m OfflineMessage
		if err := rows.Scan(&m.ID, &m.Node, &m.Work, &m.Session, &m.Launch, &m.Agent, &m.Text, &m.State, &m.Created); err != nil {
			return nil, err
		}
		ms = append(ms, m)
	}
	return ms, rows.Err()
}

func (s *Store) OfflineStatus(work, id string) (NativeStatus, error) {
	var st NativeStatus
	err := s.db.QueryRow("SELECT state,error FROM offline_outbox WHERE work=? AND id=?", work, id).Scan(&st.State, &st.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// Only the winner of the cancellation/transfer race can proceed.
func (s *Store) ClaimOffline(id string) error {
	return s.exec("UPDATE offline_outbox SET state='sending' WHERE id=? AND state='queued'", id)
}
func (s *Store) CancelOffline(work, id string) error {
	return s.exec("UPDATE offline_outbox SET state='cancelled',body='' WHERE work=? AND id=? AND state='queued'", work, id)
}
func (s *Store) FinishOffline(id, reason string) error {
	if reason == "" {
		return s.exec("DELETE FROM offline_outbox WHERE id=? AND state='sending'", id)
	}
	return s.exec("UPDATE offline_outbox SET state='failed',body='',error=? WHERE id=? AND state IN ('queued','sending')", reason, id)
}
