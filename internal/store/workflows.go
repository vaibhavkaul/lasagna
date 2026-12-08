package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// runsSchema is the workflows' firing log: one row per firing of a rule on
// a work. once is the (rule, PR, trigger) a once-per-PR rule fired for, or
// empty.
const runsSchema = `
CREATE TABLE IF NOT EXISTS workflow_runs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	rule       TEXT NOT NULL,
	rule_name  TEXT NOT NULL DEFAULT '',
	work_id    TEXT NOT NULL,
	work_summary TEXT NOT NULL DEFAULT '',
	trigger    TEXT NOT NULL,
	why        TEXT NOT NULL DEFAULT '',
	pr         TEXT NOT NULL DEFAULT '',
	ref        TEXT NOT NULL DEFAULT '',
	once_key   TEXT NOT NULL DEFAULT '',
	event      TEXT NOT NULL DEFAULT '',
	state      TEXT NOT NULL,
	plan       TEXT NOT NULL DEFAULT '[]',
	did        TEXT NOT NULL DEFAULT '[]',
	error      TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0,
	before     TEXT NOT NULL DEFAULT '',
	planning   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS workflow_runs_work ON workflow_runs (work_id);
CREATE INDEX IF NOT EXISTS workflow_runs_once ON workflow_runs (once_key);`

// ErrNoRun means no firing has that id.
var ErrNoRun = errors.New("no such workflow run")

const runCols = `id, rule, rule_name, work_id, work_summary, trigger, why, pr, ref, state, plan, did, error, created_at, updated_at, before, planning`

func scanRun(row interface{ Scan(...any) error }) (api.WorkflowRun, error) {
	var r api.WorkflowRun
	var id int64
	var plan, did, before, planning string
	err := row.Scan(&id, &r.Rule, &r.RuleName, &r.Work, &r.WorkSummary, &r.Trigger, &r.Why, &r.PR, &r.Ref,
		&r.State, &plan, &did, &r.Error, &r.Created, &r.Updated, &before, &planning)
	if err != nil {
		return r, err
	}
	if before != "" {
		r.Before = &api.BeforeRound{}
		_ = json.Unmarshal([]byte(before), r.Before)
	}
	if planning != "" {
		r.Planning = &api.PlanRound{}
		_ = json.Unmarshal([]byte(planning), r.Planning)
	}
	r.ID = fmt.Sprintf("wr-%d", id)
	_ = json.Unmarshal([]byte(plan), &r.Plan)
	_ = json.Unmarshal([]byte(did), &r.Did)
	return r, nil
}

func runNumber(id string) (int64, error) {
	var n int64
	if _, err := fmt.Sscanf(id, "wr-%d", &n); err != nil {
		return 0, ErrNoRun
	}
	return n, nil
}

func jsonList(l []string) string {
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l)
	return string(b)
}

// AddRun records a firing and returns it with its id. onceKey, when not
// empty, is what a once-per-PR rule fired for; event is what set it off,
// kept for running it later (ask first).
func (s *Store) AddRun(r api.WorkflowRun, onceKey, event string) (api.WorkflowRun, error) {
	res, err := s.db.Exec(`INSERT INTO workflow_runs (rule, rule_name, work_id, work_summary, trigger, why, pr, ref, once_key, event, state, plan, did, error, created_at, updated_at, before, planning)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Rule, r.RuleName, r.Work, r.WorkSummary, r.Trigger, r.Why, r.PR, r.Ref, onceKey, event, r.State,
		jsonList(r.Plan), jsonList(r.Did), r.Error, r.Created, r.Updated, beforeJSON(r.Before), planningJSON(r.Planning))
	if err != nil {
		return r, err
	}
	n, _ := res.LastInsertId()
	r.ID = fmt.Sprintf("wr-%d", n)
	return r, nil
}

// UpdateRun sets a firing's state, what it did and its error.
func (s *Store) UpdateRun(r api.WorkflowRun) error {
	n, err := runNumber(r.ID)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE workflow_runs SET state = ?, did = ?, error = ?, updated_at = ?, before = ?, planning = ? WHERE id = ?`,
		r.State, jsonList(r.Did), r.Error, r.Updated, beforeJSON(r.Before), planningJSON(r.Planning), n)
	return err
}

func beforeJSON(b *api.BeforeRound) string {
	if b == nil {
		return ""
	}
	out, _ := json.Marshal(b)
	return string(out)
}

func planningJSON(p *api.PlanRound) string {
	if p == nil {
		return ""
	}
	out, _ := json.Marshal(p)
	return string(out)
}

// Run returns one firing.
func (s *Store) Run(id string) (api.WorkflowRun, error) {
	n, err := runNumber(id)
	if err != nil {
		return api.WorkflowRun{}, err
	}
	r, err := scanRun(s.db.QueryRow(`SELECT `+runCols+` FROM workflow_runs WHERE id = ?`, n))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNoRun
	}
	return r, err
}

// RunEvent is what set a firing off, as AddRun kept it.
func (s *Store) RunEvent(id string) (string, error) {
	n, err := runNumber(id)
	if err != nil {
		return "", err
	}
	var ev string
	err = s.db.QueryRow(`SELECT event FROM workflow_runs WHERE id = ?`, n).Scan(&ev)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoRun
	}
	return ev, err
}

// Fired reports whether a once-per-PR key was fired already.
func (s *Store) Fired(onceKey string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM workflow_runs WHERE once_key = ? LIMIT 1`, onceKey).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// RunsSince counts a rule's firings on a work since a time (unix seconds).
func (s *Store) RunsSince(rule, work string, since int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM workflow_runs WHERE rule = ? AND work_id = ? AND created_at >= ?`,
		rule, work, since).Scan(&n)
	return n, err
}

// Runs lists a work's firings, oldest first.
func (s *Store) Runs(work string) ([]api.WorkflowRun, error) {
	return s.runs(`SELECT `+runCols+` FROM workflow_runs WHERE work_id = ? ORDER BY id`, work)
}

// OpenPlanRuns lists the plan rounds still open, oldest first: a plan
// held for Start, one being revised, one starting, or takes back after
// approval.
func (s *Store) OpenPlanRuns() ([]api.WorkflowRun, error) {
	return s.runs(`SELECT ` + runCols + ` FROM workflow_runs WHERE planning != '' AND json_extract(planning, '$.phase') NOT IN ('approved', 'ended') ORDER BY id`)
}

// PendingRuns lists a work's ask-first firings that wait for the user.
func (s *Store) PendingRuns(work string) ([]api.WorkflowRun, error) {
	return s.runs(`SELECT `+runCols+` FROM workflow_runs WHERE work_id = ? AND state = ? ORDER BY id`, work, api.RunPending)
}

// LastRuns is each rule's latest firing that ran or waits, by rule id.
func (s *Store) LastRuns() (map[string]api.WorkflowRun, error) {
	runs, err := s.runs(`SELECT ` + runCols + ` FROM workflow_runs WHERE id IN (SELECT MAX(id) FROM workflow_runs GROUP BY rule)`)
	if err != nil {
		return nil, err
	}
	out := map[string]api.WorkflowRun{}
	for _, r := range runs {
		out[r.Rule] = r
	}
	return out, nil
}

func (s *Store) runs(q string, args ...any) ([]api.WorkflowRun, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.WorkflowRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
