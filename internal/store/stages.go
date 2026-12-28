package store

import "github.com/vaibhavkaul/lasagna/internal/api"

// stagesSchema keeps each task's place on the workshop board, keyed by
// work id like work_places (a joined machine's works included).
const stagesSchema = `
CREATE TABLE IF NOT EXISTS work_stages (
	work_id     TEXT PRIMARY KEY,
	stage       TEXT NOT NULL,
	since       INTEGER NOT NULL DEFAULT 0,
	needs       TEXT NOT NULL DEFAULT '',
	reason      TEXT NOT NULL DEFAULT '',
	needs_since INTEGER NOT NULL DEFAULT 0
);`

// SetStage moves a task to a stage at time now, clearing its Needs you.
// Setting the stage it is already at keeps its since.
func (s *Store) SetStage(id, stage string, now int64) error {
	_, err := s.db.Exec(`INSERT INTO work_stages (work_id, stage, since) VALUES (?, ?, ?)
		ON CONFLICT (work_id) DO UPDATE SET
			since = CASE WHEN work_stages.stage = excluded.stage THEN work_stages.since ELSE excluded.since END,
			stage = excluded.stage, needs = '', reason = '', needs_since = 0`, id, stage, now)
	return err
}

// SetNeeds stops a task for you (kind and reason), or unblocks it (empty
// kind), keeping its stage. It reports false when the task has no stage.
func (s *Store) SetNeeds(id, kind, reason string, now int64) (bool, error) {
	if kind == "" {
		reason, now = "", 0
	}
	res, err := s.db.Exec(`UPDATE work_stages SET needs = ?, reason = ?,
		needs_since = CASE WHEN needs = ? AND ? != 0 THEN needs_since ELSE ? END
		WHERE work_id = ?`, kind, reason, kind, now, now, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TaskStages is every task's stage.
func (s *Store) TaskStages() (api.TaskStages, error) {
	out := api.TaskStages{Stages: map[string]api.TaskStage{}}
	rows, err := s.db.Query(`SELECT work_id, stage, since, needs, reason, needs_since FROM work_stages`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t api.TaskStage
		if err := rows.Scan(&id, &t.Stage, &t.Since, &t.Needs, &t.Reason, &t.NeedsSince); err != nil {
			return out, err
		}
		out.Stages[id] = t
	}
	return out, rows.Err()
}
