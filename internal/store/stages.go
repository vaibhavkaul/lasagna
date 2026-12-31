package store

import (
	"encoding/json"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// stagesSchema keeps each task's place on the workshop board, keyed by
// work id like work_places (a joined machine's works included).
const stagesSchema = `
CREATE TABLE IF NOT EXISTS work_stages (
	work_id     TEXT PRIMARY KEY,
	stage       TEXT NOT NULL,
	since       INTEGER NOT NULL DEFAULT 0,
	needs       TEXT NOT NULL DEFAULT '',
	reason      TEXT NOT NULL DEFAULT '',
	needs_since INTEGER NOT NULL DEFAULT 0,
	decisions   TEXT NOT NULL DEFAULT '',
	test        TEXT NOT NULL DEFAULT '',
	setup_repo  TEXT NOT NULL DEFAULT '',
	setup_check TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS repo_setups (
	repo    TEXT NOT NULL,
	check_  TEXT NOT NULL,
	state   TEXT NOT NULL,
	note    TEXT NOT NULL DEFAULT '',
	updated INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (repo, check_)
);`

// SetStage moves a task to a stage at time now, clearing its Needs you.
// Setting the stage it is already at keeps its since.
func (s *Store) SetStage(id, stage string, now int64) error {
	_, err := s.db.Exec(`INSERT INTO work_stages (work_id, stage, since) VALUES (?, ?, ?)
		ON CONFLICT (work_id) DO UPDATE SET
			since = CASE WHEN work_stages.stage = excluded.stage THEN work_stages.since ELSE excluded.since END,
			stage = excluded.stage, needs = '', reason = '', needs_since = 0,
			setup_repo = '', setup_check = '', then_ = '', options = ''`, id, stage, now)
	return err
}

// PutStage keeps a task's whole place on the board as another machine
// has it.
func (s *Store) PutStage(id string, t api.TaskStage) error {
	raw := ""
	if len(t.Decisions) > 0 {
		b, err := json.Marshal(t.Decisions)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	_, err := s.db.Exec(`INSERT OR REPLACE INTO work_stages
		(work_id, stage, since, needs, reason, needs_since, decisions, test, setup_repo, setup_check, then_, options)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, t.Stage, t.Since, t.Needs, t.Reason, t.NeedsSince, raw, t.Test, t.SetupRepo, t.SetupCheck, t.Then, strings.Join(t.Options, "\n"))
	return err
}

// SetNeeds stops a task for you (kind and reason, and for a setup the
// repo and check it waits on), or unblocks it (empty kind), keeping its
// stage. It reports false when the task has no stage.
func (s *Store) SetNeeds(id string, req api.SetNeeds, now int64) (bool, error) {
	kind, reason, repo, check := req.Kind, req.Reason, req.Repo, req.Check
	if kind == "" {
		reason, now, req.Then, req.Options = "", 0, "", nil
	}
	if kind != api.NeedsSetup {
		repo, check = "", ""
	}
	res, err := s.db.Exec(`UPDATE work_stages SET needs = ?, reason = ?,
		needs_since = CASE WHEN needs = ? AND ? != 0 THEN needs_since ELSE ? END,
		setup_repo = ?, setup_check = ?, then_ = ?, options = ?
		WHERE work_id = ?`, kind, reason, kind, now, now, repo, check, req.Then, strings.Join(req.Options, "\n"), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetHandoff keeps what a task's agent decided and how to test it. It
// reports false when the task has no stage.
func (s *Store) SetHandoff(id string, decisions []api.TaskDecision, test string) (bool, error) {
	raw := ""
	if len(decisions) > 0 {
		b, err := json.Marshal(decisions)
		if err != nil {
			return false, err
		}
		raw = string(b)
	}
	res, err := s.db.Exec(`UPDATE work_stages SET decisions = ?, test = ? WHERE work_id = ?`, raw, test, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TaskStages is every task's stage.
func (s *Store) TaskStages() (api.TaskStages, error) {
	out := api.TaskStages{Stages: map[string]api.TaskStage{}}
	rows, err := s.db.Query(`SELECT work_id, stage, since, needs, reason, needs_since, decisions, test, setup_repo, setup_check, then_, options FROM work_stages`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t api.TaskStage
		var decisions, options string
		if err := rows.Scan(&id, &t.Stage, &t.Since, &t.Needs, &t.Reason, &t.NeedsSince, &decisions, &t.Test, &t.SetupRepo, &t.SetupCheck, &t.Then, &options); err != nil {
			return out, err
		}
		if decisions != "" {
			// A row this build can't read keeps its stage.
			_ = json.Unmarshal([]byte(decisions), &t.Decisions)
		}
		if options != "" {
			t.Options = strings.Split(options, "\n")
		}
		out.Stages[id] = t
	}
	return out, rows.Err()
}

// SetRepoSetup keeps one repo's check.
func (s *Store) SetRepoSetup(r api.RepoSetup) error {
	_, err := s.db.Exec(`INSERT INTO repo_setups (repo, check_, state, note, updated) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (repo, check_) DO UPDATE SET state = excluded.state, note = excluded.note, updated = excluded.updated`,
		r.Repo, r.Check, r.State, r.Note, r.Updated)
	return err
}

// RepoSetups is every repo's checks, by repo then check.
func (s *Store) RepoSetups() ([]api.RepoSetup, error) {
	rows, err := s.db.Query(`SELECT repo, check_, state, note, updated FROM repo_setups ORDER BY repo, check_`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.RepoSetup{}
	for rows.Next() {
		var r api.RepoSetup
		if err := rows.Scan(&r.Repo, &r.Check, &r.State, &r.Note, &r.Updated); err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForgetStage takes a task off the board.
func (s *Store) ForgetStage(id string) error {
	_, err := s.db.Exec(`DELETE FROM work_stages WHERE work_id = ?`, id)
	return err
}
