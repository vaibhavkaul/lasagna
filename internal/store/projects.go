package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const projectsSchema = `
CREATE TABLE IF NOT EXISTS project_plans (
	work_id TEXT PRIMARY KEY,
	plan    TEXT NOT NULL DEFAULT '',
	updated INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS project_subtasks (
	project_id TEXT NOT NULL,
	key        TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	work_id    TEXT NOT NULL DEFAULT '',
	linked     INTEGER NOT NULL DEFAULT 0,
	pr         TEXT NOT NULL DEFAULT '',
	depends_on TEXT NOT NULL DEFAULT '',
	heavy      INTEGER NOT NULL DEFAULT 0,
	repos      TEXT NOT NULL DEFAULT '',
	box_id     TEXT NOT NULL DEFAULT '',
	note       TEXT NOT NULL DEFAULT '',
	created    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (project_id, key)
);
CREATE TABLE IF NOT EXISTS project_boxes (
	box_id   TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	work_id  TEXT NOT NULL,
	per_hour REAL NOT NULL DEFAULT 0,
	created  INTEGER NOT NULL,
	deleted  INTEGER NOT NULL DEFAULT 0
);`

// SetPlan keeps a project's plan, making the project if it's new.
func (s *Store) SetPlan(id, plan string, now int64) error {
	_, err := s.db.Exec(`INSERT INTO project_plans (work_id, plan, updated) VALUES (?, ?, ?)
		ON CONFLICT (work_id) DO UPDATE SET plan = excluded.plan, updated = excluded.updated`, id, plan, now)
	return err
}

// SetProjectSummary keeps what a project is and leaves out, in short. An empty one
// leaves what is there.
func (s *Store) SetProjectSummary(projectID, summary, outOfScope string) error {
	return s.exec(`UPDATE project_plans SET summary = COALESCE(NULLIF(?, ''), summary), out_of_scope = COALESCE(NULLIF(?, ''), out_of_scope)
		WHERE work_id = ?`, summary, outOfScope, projectID)
}

// SetTrial keeps what a project has running to try.
func (s *Store) SetTrial(id string, t *api.Trial, now int64) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO project_plans (work_id, trial, updated) VALUES (?, ?, ?)
		ON CONFLICT (work_id) DO UPDATE SET trial = excluded.trial, updated = excluded.updated`, id, string(b), now)
	return err
}

// SetVerifier records the task that verifies a project.
func (s *Store) SetVerifier(projectID, workID string) error {
	return s.exec(`UPDATE project_plans SET verifier = ? WHERE work_id = ?`, workID, projectID)
}

// MarkVerifier records that a workshop task verifies a project, which may be
// on this machine's main.
func (s *Store) MarkVerifier(workID string) error {
	return s.exec(`UPDATE works SET verifies = 1 WHERE id = ?`, workID)
}

// IsVerifier says whether MarkVerifier recorded a task.
func (s *Store) IsVerifier(workID string) bool {
	var on bool
	_ = s.db.QueryRow(`SELECT verifies FROM works WHERE id = ?`, workID).Scan(&on)
	return on
}

// ErrSubtaskExists is AddSubtask's error for a key the project already has.
var ErrSubtaskExists = errors.New("the project already has a subtask with that key")

// AddSubtask adds a subtask to a project, making the project if it's new.
func (s *Store) AddSubtask(projectID string, t api.Subtask) error {
	return addSubtask(s.db, projectID, t)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func addSubtask(db execer, projectID string, t api.Subtask) error {
	deps, _ := json.Marshal(t.DependsOn)
	repos, _ := json.Marshal(t.Repos)
	if _, err := db.Exec(`INSERT OR IGNORE INTO project_plans (work_id, updated) VALUES (?, ?)`, projectID, t.Created); err != nil {
		return err
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO project_subtasks
		(project_id, key, title, work_id, linked, pr, depends_on, heavy, repos, box_id, note, created, proposed, why, brief, phase, what, check_, risk, short)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		projectID, t.Key, t.Title, t.WorkID, t.Linked, t.PR, string(deps), t.Heavy, string(repos), t.BoxID, t.Note, t.Created, t.Proposed, t.Why, t.Brief, t.Phase, t.What, t.Check, t.Risk, t.Short)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSubtaskExists
	}
	return nil
}

// ProposeSubtasks replaces a project's proposed subtasks. The ones already
// started stay.
func (s *Store) ProposeSubtasks(projectID string, ts []api.Subtask) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM project_subtasks WHERE project_id = ? AND proposed = 1`, projectID); err != nil {
		return err
	}
	for _, t := range ts {
		if err := addSubtask(tx, projectID, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateSubtask changes what the plan says about a subtask.
func (s *Store) UpdateSubtask(projectID string, t api.Subtask) error {
	deps, _ := json.Marshal(t.DependsOn)
	repos, _ := json.Marshal(t.Repos)
	return s.exec(`UPDATE project_subtasks SET title = ?, depends_on = ?, heavy = ?, repos = ?, why = ?, brief = ?, phase = ?, what = ?, check_ = ?, risk = ?, short = ?
		WHERE project_id = ? AND key = ?`, t.Title, string(deps), t.Heavy, string(repos), t.Why, t.Brief, t.Phase, t.What, t.Check, t.Risk, t.Short, projectID, t.Key)
}

// SetPhases keeps a project's phases and what it puts first.
func (s *Store) SetPhases(projectID string, phases []api.Phase, priority string) error {
	b, _ := json.Marshal(phases)
	return s.exec(`UPDATE project_plans SET phases = ?, priority = ? WHERE work_id = ?`, string(b), priority, projectID)
}

// ApprovePlan records the user's approval of a project's plan, the first
// time.
func (s *Store) ApprovePlan(projectID string, now int64) error {
	_, err := s.db.Exec(`UPDATE project_plans SET approved = ? WHERE work_id = ? AND approved = 0`, now, projectID)
	return err
}

// PlanChanged counts a change to a project's plan, with the list of changes
// to show from now on.
func (s *Store) PlanChanged(projectID string, changes []api.PlanChange) error {
	b, _ := json.Marshal(changes)
	return s.exec(`UPDATE project_plans SET rev = rev + 1, changes = ? WHERE work_id = ?`, string(b), projectID)
}

// SetProposed marks a subtask agreed (or proposed again, when it couldn't
// start) and says whether it changed.
func (s *Store) SetProposed(projectID, key string, proposed bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE project_subtasks SET proposed = ? WHERE project_id = ? AND key = ? AND proposed != ?`,
		proposed, projectID, key, proposed)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetSubtaskWork records the workshop task made for a subtask.
func (s *Store) SetSubtaskWork(projectID, key, workID string) error {
	return s.exec(`UPDATE project_subtasks SET work_id = ? WHERE project_id = ? AND key = ?`, workID, projectID, key)
}

// SetProjectMachine records the joined machine a project's subtasks are
// built on ("" for this one).
func (s *Store) SetProjectMachine(projectID, machine string) error {
	return s.exec(`UPDATE project_plans SET machine = ? WHERE work_id = ?`, machine, projectID)
}

// SetSubtaskMove records where a subtask's task is to move ("" for
// nowhere), and what its note says about it.
func (s *Store) SetSubtaskMove(projectID, key, machine, note string) error {
	_, err := s.db.Exec(`UPDATE project_subtasks SET move_to = ?, note = ? WHERE project_id = ? AND key = ?`, machine, note, projectID, key)
	return err
}

// RetireSubtask takes a subtask off its project's plan (at 0 puts it back).
func (s *Store) RetireSubtask(projectID, key string, at int64, by, why string) error {
	return s.exec(`UPDATE project_subtasks SET retired = ?, retired_by = ?, retired_why = ?, move_to = '' WHERE project_id = ? AND key = ?`,
		at, by, why, projectID, key)
}

// SetSubtaskDeps changes what a subtask builds on.
func (s *Store) SetSubtaskDeps(projectID, key string, deps []string) error {
	b, _ := json.Marshal(deps)
	return s.exec(`UPDATE project_subtasks SET depends_on = ? WHERE project_id = ? AND key = ?`, string(b), projectID, key)
}

// FollowWork points the subtasks made as task from at task to, which it
// became when it moved to another machine.
func (s *Store) FollowWork(from, to string) error {
	if _, err := s.db.Exec(`UPDATE project_subtasks SET work_id = ? WHERE work_id = ?`, to, from); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE project_plans SET verifier = ? WHERE verifier = ?`, to, from)
	return err
}

// SetSubtaskBox records a subtask's build box ("" once it's gone) and why
// it builds where it does.
func (s *Store) SetSubtaskBox(projectID, key, boxID, note string) error {
	_, err := s.db.Exec(`UPDATE project_subtasks SET box_id = ?, note = ? WHERE project_id = ? AND key = ?`, boxID, note, projectID, key)
	return err
}

// SetSubtaskNote says why a subtask waits.
func (s *Store) SetSubtaskNote(projectID, key, note string) error {
	_, err := s.db.Exec(`UPDATE project_subtasks SET note = ? WHERE project_id = ? AND key = ?`, note, projectID, key)
	return err
}

// Projects is every project with its subtasks, in the order they were added.
func (s *Store) Projects() (api.Projects, error) {
	out := api.Projects{Projects: map[string]api.Project{}}
	rows, err := s.db.Query(`SELECT work_id, plan, updated, machine, trial, phases, priority, approved, rev, changes, verifier, summary, out_of_scope FROM project_plans`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p api.Project
		var trial, phases, changes string
		if err := rows.Scan(&p.ID, &p.Plan, &p.Updated, &p.Machine, &trial, &phases, &p.Priority, &p.Approved, &p.Rev, &changes, &p.Verifier, &p.Summary, &p.OutOfScope); err != nil {
			rows.Close()
			return out, err
		}
		_ = json.Unmarshal([]byte(trial), &p.Trial)
		_ = json.Unmarshal([]byte(phases), &p.Phases)
		// An early build kept phases of another shape, with no key a step
		// could name.
		p.Phases = slices.DeleteFunc(p.Phases, func(f api.Phase) bool { return f.Key == "" })
		_ = json.Unmarshal([]byte(changes), &p.Changes)
		p.Subtasks = []api.Subtask{}
		out.Projects[p.ID] = p
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT project_id, key, title, work_id, linked, pr, depends_on, heavy, repos, box_id, note, created, proposed, why, brief, move_to, retired, retired_by, retired_why, phase, what, check_, risk, short
		FROM project_subtasks ORDER BY created, rowid`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid, deps, repos string
		var t api.Subtask
		if err := rows.Scan(&pid, &t.Key, &t.Title, &t.WorkID, &t.Linked, &t.PR, &deps, &t.Heavy, &repos, &t.BoxID, &t.Note, &t.Created, &t.Proposed, &t.Why, &t.Brief, &t.MoveTo, &t.Retired, &t.RetiredBy, &t.RetiredWhy, &t.Phase, &t.What, &t.Check, &t.Risk, &t.Short); err != nil {
			return out, err
		}
		_ = json.Unmarshal([]byte(deps), &t.DependsOn)
		_ = json.Unmarshal([]byte(repos), &t.Repos)
		p, ok := out.Projects[pid]
		if !ok {
			p = api.Project{ID: pid, Subtasks: []api.Subtask{}}
		}
		if t.Retired != 0 {
			p.Retired = append(p.Retired, t)
		} else {
			p.Subtasks = append(p.Subtasks, t)
		}
		out.Projects[pid] = p
	}
	return out, rows.Err()
}

// ForgetProject drops a project's plan and subtasks (not their tasks).
func (s *Store) ForgetProject(id string) error {
	if _, err := s.db.Exec(`DELETE FROM project_subtasks WHERE project_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM agent_names WHERE project_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM project_plans WHERE work_id = ?`, id)
	return err
}

// ProjectBox is a build box Lasagna made for a subtask, for the daily
// spend cap.
type ProjectBox struct {
	BoxID, Provider, WorkID string
	PerHour                 float64
	Created, Deleted        int64
}

// AddProjectBox records a box made for a subtask.
func (s *Store) AddProjectBox(b ProjectBox) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO project_boxes (box_id, provider, work_id, per_hour, created, deleted)
		VALUES (?, ?, ?, ?, ?, ?)`, b.BoxID, b.Provider, b.WorkID, b.PerHour, b.Created, b.Deleted)
	return err
}

// EndProjectBox marks a subtask's box deleted at now.
func (s *Store) EndProjectBox(boxID string, now int64) error {
	_, err := s.db.Exec(`UPDATE project_boxes SET deleted = ? WHERE box_id = ? AND deleted = 0`, now, boxID)
	return err
}

// ProjectBoxes is every box made for subtasks that was alive at or after since.
func (s *Store) ProjectBoxes(since int64) ([]ProjectBox, error) {
	rows, err := s.db.Query(`SELECT box_id, provider, work_id, per_hour, created, deleted FROM project_boxes
		WHERE deleted = 0 OR deleted >= ?`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectBox
	for rows.Next() {
		var b ProjectBox
		if err := rows.Scan(&b.BoxID, &b.Provider, &b.WorkID, &b.PerHour, &b.Created, &b.Deleted); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
