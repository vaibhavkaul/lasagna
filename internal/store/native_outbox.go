package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Native messages never use the Claude delivery retry path. Once a paste
// might have happened the only safe recovery is to check the transcript.
const outboxSchema = `
CREATE TABLE IF NOT EXISTS native_outbox (
 id TEXT PRIMARY KEY,
 work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
 launch TEXT NOT NULL, session TEXT NOT NULL, pane TEXT NOT NULL,
 body TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued',
 error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS native_waiting ON native_outbox(work_id) WHERE state='queued';`

type NativeMessage struct {
	ID, Work, Session, Pane, Text string
	Current                       bool
}

type NativeStatus struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func (s *Store) QueueNative(w api.Work, id, pane, text string) error {
	now := time.Now().Unix()
	_, _ = s.db.Exec("DELETE FROM native_outbox WHERE state!='queued' AND created < ?", now-86400)
	return s.exec(`INSERT INTO native_outbox(id, work_id, launch, session, pane, body, created)
 SELECT ?, id, agent_launch_id, agent_session_id, ?, ?, ? FROM works
 WHERE id=? AND status='running' AND agent=? AND agent_session_id=? AND agent_launch_id!=''`,
		id, pane, text, now, w.ID, w.Agent, w.AgentSessionID)
}

func (s *Store) NativeWaiting(work string) (bool, error) {
	var waiting bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM native_outbox WHERE work_id=? AND state='queued')", work).Scan(&waiting)
	return waiting, err
}

// One head per work per tick. Never let a newer send jump a held draft.
func (s *Store) NativeHeads() ([]NativeMessage, error) {
	rows, err := s.db.Query(`SELECT q.id,q.work_id,q.session,q.pane,q.body,
 COALESCE(w.status='running' AND w.agent_launch_id=q.launch AND w.agent_session_id=q.session,0)
 FROM native_outbox q JOIN works w ON w.id=q.work_id
 WHERE q.rowid IN (SELECT min(rowid) FROM native_outbox WHERE state='queued' GROUP BY work_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []NativeMessage
	for rows.Next() {
		var m NativeMessage
		if err := rows.Scan(&m.ID, &m.Work, &m.Session, &m.Pane, &m.Text, &m.Current); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// ResolveNative removes the text as soon as it leaves the queue. A
// compare-and-set protects a cancellation racing a delivery.
func (s *Store) ResolveNative(work, id, state, reason string) error {
	return s.exec(`UPDATE native_outbox SET state=?,error=?,body='' WHERE work_id=? AND id=? AND state='queued'`, state, reason, work, id)
}

func (s *Store) MarkNativeSent(work, id string) error {
	return s.exec("UPDATE native_outbox SET state='sent',error='' WHERE work_id=? AND id=? AND state='failed'", work, id)
}

func (s *Store) NativeMessageStatus(work, id string) (NativeStatus, error) {
	var st NativeStatus
	err := s.db.QueryRow("SELECT state,error FROM native_outbox WHERE work_id=? AND id=?", work, id).Scan(&st.State, &st.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// NativePending restores cancellation receipts when a client reopens Chat.
// Never expose a pending message from a different launch or conversation.
func (s *Store) NativePending(w api.Work) ([]api.QueuedMessage, error) {
	rows, err := s.db.Query(`SELECT q.id,q.session,q.body FROM native_outbox q
 JOIN works w ON w.id=q.work_id AND w.agent_launch_id=q.launch AND w.agent_session_id=q.session
 WHERE q.work_id=? AND q.session=? AND q.state='queued' AND w.status='running' ORDER BY q.rowid`, w.ID, w.AgentSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var messages []api.QueuedMessage
	for rows.Next() {
		var m api.QueuedMessage
		if err := rows.Scan(&m.ID, &m.Session, &m.Text); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}
