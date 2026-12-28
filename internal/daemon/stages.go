package daemon

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// TaskStages is every task's place on the workshop board. A read that
// fails serves an empty board rather than failing the snapshot.
func (s *Server) TaskStages() api.TaskStages {
	if s.Store == nil {
		return api.TaskStages{Stages: map[string]api.TaskStage{}}
	}
	t, err := s.Store.TaskStages()
	if err != nil {
		return api.TaskStages{Stages: map[string]api.TaskStage{}}
	}
	return t
}

func (s *Server) stagesChanged() api.TaskStages {
	t := s.TaskStages()
	s.emit(api.Event{Type: "stages", Stages: &t})
	return t
}

// knownWork reports store.ErrNotFound unless id is a work here or on a
// joined machine.
func (s *Server) knownWork(id string) error {
	works, err := s.AllWorks()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(works, func(w api.Work) bool { return w.ID == id }) {
		return store.ErrNotFound
	}
	return nil
}

// StageTask moves a task to a stage, clearing any Needs you.
func (s *Server) StageTask(id, stage string) (api.TaskStages, error) {
	stage = strings.ToLower(strings.TrimSpace(stage))
	if !slices.Contains(api.TaskStageOrder, stage) {
		return api.TaskStages{}, badRequest("pick planning, queued, building, verified, testing or done")
	}
	if err := s.knownWork(id); err != nil {
		return api.TaskStages{}, err
	}
	if err := s.Store.SetStage(id, stage, time.Now().Unix()); err != nil {
		return api.TaskStages{}, err
	}
	return s.stagesChanged(), nil
}

// NeedYou stops a task for you, keeping its stage, or unblocks it when
// kind is empty. A task needs a stage before it can stop.
func (s *Server) NeedYou(id string, req api.SetNeeds) (api.TaskStages, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	reason := strings.TrimSpace(req.Reason)
	if kind != "" {
		if !slices.Contains(api.NeedsKinds, kind) {
			return api.TaskStages{}, badRequest("pick setup, plan or blocked")
		}
		if reason == "" {
			return api.TaskStages{}, badRequest("say what the task needs")
		}
	}
	if err := s.knownWork(id); err != nil {
		return api.TaskStages{}, err
	}
	ok, err := s.Store.SetNeeds(id, kind, reason, time.Now().Unix())
	if err != nil {
		return api.TaskStages{}, err
	}
	if !ok {
		return api.TaskStages{}, badRequest("the task isn't on the board yet; give it a stage first")
	}
	return s.stagesChanged(), nil
}

func (s *Server) stageRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /stages", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.TaskStages())
	}))
	mux.HandleFunc("PUT /works/{id}/stage", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetStage
		if !decode(w, r, &req) {
			return
		}
		out, err := s.StageTask(r.PathValue("id"), req.Stage)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /works/{id}/needs", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetNeeds
		if !decode(w, r, &req) {
			return
		}
		out, err := s.NeedYou(r.PathValue("id"), req)
		reply(w, http.StatusOK, out, err)
	}))
}
