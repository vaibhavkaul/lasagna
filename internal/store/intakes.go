package store

import (
	"encoding/json"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const intakesSchema = `
CREATE TABLE IF NOT EXISTS work_intakes (
	work_id     TEXT PRIMARY KEY,
	state       TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	title       TEXT NOT NULL DEFAULT '',
	brief       TEXT NOT NULL DEFAULT '',
	missing     TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	workshop_id TEXT NOT NULL DEFAULT '',
	review_plan INTEGER NOT NULL DEFAULT 0,
	submitted   INTEGER NOT NULL DEFAULT 0,
	updated     INTEGER NOT NULL DEFAULT 0
);`

// SetIntake keeps a task's trip through intake, replacing what was there.
func (s *Store) SetIntake(id string, in api.Intake) error {
	missing := ""
	if len(in.Missing) > 0 {
		b, err := json.Marshal(in.Missing)
		if err != nil {
			return err
		}
		missing = string(b)
	}
	_, err := s.db.Exec(`INSERT OR REPLACE INTO work_intakes
		(work_id, state, note, title, brief, missing, error, workshop_id, review_plan, submitted, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, in.State, in.Note, in.Title, in.Brief, missing, in.Error, in.WorkshopID, in.ReviewPlan, in.Submitted, in.Updated)
	return err
}

// ForgetIntake drops a task's intake.
func (s *Store) ForgetIntake(id string) error {
	_, err := s.db.Exec(`DELETE FROM work_intakes WHERE work_id = ?`, id)
	return err
}

// Intakes is every task sent to intake.
func (s *Store) Intakes() (api.Intakes, error) {
	out := api.Intakes{Intakes: map[string]api.Intake{}}
	rows, err := s.db.Query(`SELECT work_id, state, note, title, brief, missing, error, workshop_id, review_plan, submitted, updated FROM work_intakes`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, missing string
		var in api.Intake
		if err := rows.Scan(&id, &in.State, &in.Note, &in.Title, &in.Brief, &missing, &in.Error, &in.WorkshopID, &in.ReviewPlan, &in.Submitted, &in.Updated); err != nil {
			return out, err
		}
		if missing != "" {
			_ = json.Unmarshal([]byte(missing), &in.Missing)
		}
		out.Intakes[id] = in
	}
	return out, rows.Err()
}
