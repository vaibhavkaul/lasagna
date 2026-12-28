package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cost"
)

// WorkCost is what one work's agents have cost so far.
type WorkCost struct {
	Work string `json:"work"`
	cost.Summary
}

// Costs is what every work has cost, and the total by day and model.
type Costs struct {
	Works []WorkCost   `json:"works"`
	Total cost.Summary `json:"total"`
}

// transcriptsOf lists every Claude transcript a work's agents wrote: each
// session in its folder and the subagents each session ran.
func (s *Server) transcriptsOf(w api.Work) []string {
	var out []string
	if path := s.transcriptOf(w); path != "" {
		out = append(out, path)
	}
	home, err := os.UserHomeDir()
	if err != nil || w.Folder == "" {
		return out
	}
	folders := []string{w.Folder}
	if real, err := filepath.EvalSymlinks(w.Folder); err == nil && real != w.Folder {
		folders = append(folders, real)
	}
	for _, f := range folders {
		dir := filepath.Join(home, ".claude", "projects", nonWord.ReplaceAllString(f, "-"))
		sessions, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		subagents, _ := filepath.Glob(filepath.Join(dir, "*", "subagents", "*.jsonl"))
		out = append(out, sessions...)
		out = append(out, subagents...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// WorkCost is what one work's agents have cost.
func (s *Server) WorkCost(w api.Work) WorkCost {
	return WorkCost{Work: w.ID, Summary: cost.Sum(s.costs.Calls(s.transcriptsOf(w)))}
}

// Costs is what every work has cost.
func (s *Server) Costs() Costs {
	out := Costs{Works: []WorkCost{}}
	works, err := s.Works()
	if err != nil {
		return out
	}
	var all []cost.Call
	for _, w := range works {
		calls := s.costs.Calls(s.transcriptsOf(w))
		all = append(all, calls...)
		if sum := cost.Sum(calls); sum.Calls > 0 {
			out.Works = append(out.Works, WorkCost{Work: w.ID, Summary: sum})
		}
	}
	slices.SortFunc(out.Works, func(a, b WorkCost) int {
		switch {
		case a.USD > b.USD:
			return -1
		case a.USD < b.USD:
			return 1
		}
		return 0
	})
	out.Total = cost.Sum(all)
	return out
}

func (s *Server) costRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /costs", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Costs())
	}))
	mux.HandleFunc("GET /works/{id}/cost", guard(func(w http.ResponseWriter, r *http.Request) {
		work, err := s.Store.Get(r.PathValue("id"))
		if err != nil {
			reply(w, http.StatusOK, WorkCost{}, err)
			return
		}
		writeJSON(w, http.StatusOK, s.WorkCost(work))
	}))
}
