package store

import (
	"encoding/json"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// The names of a project's agents are kept by what each is in the project
// (its lead, its verifier or a step's key), so a name stays when the task
// moves to another machine and gets another id.
const namesSchema = `
CREATE TABLE IF NOT EXISTS agent_names (
	project_id TEXT NOT NULL,
	member     TEXT NOT NULL,
	name       TEXT NOT NULL COLLATE NOCASE,
	told       TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (project_id, member),
	UNIQUE (project_id, name)
);`

// AgentName is what an agent of a project is called.
type AgentName struct {
	Member, Name string
	// Told is the project's names as this agent last heard them, by member;
	// nil when it hasn't heard any.
	Told map[string]string
}

// AgentNames is every project's names, by project.
func (s *Store) AgentNames() (map[string][]AgentName, error) {
	rows, err := s.db.Query(`SELECT project_id, member, name, told FROM agent_names ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]AgentName{}
	for rows.Next() {
		var project, told string
		var n AgentName
		if err := rows.Scan(&project, &n.Member, &n.Name, &told); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(told), &n.Told)
		out[project] = append(out[project], n)
	}
	return out, rows.Err()
}

// SetAgentName names an agent of a project, or names it anew.
func (s *Store) SetAgentName(project, member, name string) error {
	_, err := s.db.Exec(`INSERT INTO agent_names (project_id, member, name) VALUES (?, ?, ?)
		ON CONFLICT (project_id, member) DO UPDATE SET name = excluded.name`, project, member, name)
	return err
}

// SetNamesTold records the names an agent has heard; nil for none.
func (s *Store) SetNamesTold(project, member string, told map[string]string) error {
	b := []byte{}
	if told != nil {
		b, _ = json.Marshal(told)
	}
	_, err := s.db.Exec(`UPDATE agent_names SET told = ? WHERE project_id = ? AND member = ?`, string(b), project, member)
	return err
}

// WorkNames is what the agent of each task in a project is called, by the
// task's id.
func (s *Store) WorkNames() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT n.project_id, n.name FROM agent_names n WHERE n.member = ?
		UNION ALL SELECT p.verifier, n.name FROM agent_names n JOIN project_plans p ON p.work_id = n.project_id WHERE n.member = ? AND p.verifier != ''
		UNION ALL SELECT t.work_id, n.name FROM agent_names n JOIN project_subtasks t ON t.project_id = n.project_id AND t.key = n.member
			WHERE t.work_id != '' AND t.linked = 0`, api.MemberLead, api.MemberVerifier)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}
