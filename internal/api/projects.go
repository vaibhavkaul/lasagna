package api

// A workshop task can be a project: its agent plans it, splits it into
// subtasks (each a workshop task of its own, with a fresh agent) and links
// work already under way to the subtask it covers. GET /projects, and the
// "projects" event, carry every project's plan and subtasks.

// Subtask is one piece of a project. A built one has WorkID, the workshop
// task Lasagna made for it; a linked one points at work that was already
// under way (a task of the user's, a PR, or both) and gets no agent.
type Subtask struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	WorkID    string   `json:"work_id,omitempty"`
	Linked    bool     `json:"linked,omitempty"`
	PR        string   `json:"pr,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	// Heavy subtasks build on a cloud build box Lasagna makes for them.
	Heavy bool     `json:"heavy,omitempty"`
	Repos []string `json:"repos,omitempty"`
	// BoxID is the build box Lasagna made for it, while it has one.
	BoxID string `json:"box_id,omitempty"`
	// Note says why it waits, or why it builds on this Mac.
	Note    string `json:"note,omitempty"`
	Created int64  `json:"created"`
	// Stage and Status are its task's, as served (not stored).
	Stage  string `json:"stage,omitempty"`
	Status string `json:"status,omitempty"`
}

// Project is a workshop task's plan and its subtasks, in the order added.
type Project struct {
	ID       string    `json:"id"`
	Plan     string    `json:"plan,omitempty"`
	Updated  int64     `json:"updated"`
	Subtasks []Subtask `json:"subtasks"`
}

// Projects is GET /projects, keyed by the project task's id.
type Projects struct {
	Projects map[string]Project `json:"projects"`
}

// SetPlan is PUT /works/{id}/plan: the project's plan, in markdown.
type SetPlan struct {
	Plan string `json:"plan"`
}

// AddSubtask is POST /works/{id}/subtasks. With Link set (an existing task
// id in WorkID, or a PR), the subtask records that work instead of
// starting an agent.
type AddSubtask struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Brief     string   `json:"brief,omitempty"`
	Repos     []string `json:"repos,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Heavy     bool     `json:"heavy,omitempty"`
	Link      bool     `json:"link,omitempty"`
	WorkID    string   `json:"work_id,omitempty"`
	PR        string   `json:"pr,omitempty"`
}

// FoundTask is one of GET /tasks/find: a task here that may already cover
// part of a project, with what it has done so far.
type FoundTask struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Status   string   `json:"status"`
	Tickets  []string `json:"tickets,omitempty"`
	Repos    []string `json:"repos,omitempty"`
	Branches []string `json:"branches,omitempty"`
	PRs      []string `json:"prs,omitempty"`
	Stage    string   `json:"stage,omitempty"`
}
