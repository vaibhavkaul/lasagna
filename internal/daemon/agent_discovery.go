package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

type agentChoice struct {
	ID        agents.ID          `json:"id"`
	Name      string             `json:"name"`
	Installed bool               `json:"installed"`
	Version   string             `json:"version,omitempty"`
	SignIn    agents.SignInState `json:"sign_in"`
	Chat      bool               `json:"chat"`
}
type agentList struct {
	Default string        `json:"default"`
	Agents  []agentChoice `json:"agents"`
}

func (s *Server) localAgentsHandler(w http.ResponseWriter, r *http.Request) {
	drivers := s.leadDrivers().Drivers()
	out := agentList{Default: s.config().DefaultAgent, Agents: make([]agentChoice, len(drivers))}
	if out.Default == "" {
		out.Default = "claude"
	}
	var wg sync.WaitGroup
	for i, d := range drivers {
		wg.Go(func() {
			info, found := d.Info(), d.Discover(r.Context())
			out.Agents[i] = agentChoice{ID: info.ID, Name: info.Name, Installed: found.Installed(), Version: found.Version, SignIn: found.SignIn, Chat: info.Capabilities.Chat}
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) agentsHandler(w http.ResponseWriter, r *http.Request) {
	if name := r.URL.Query().Get("node"); name != "" {
		n, on, err := s.nodeNamed(name)
		if err != nil || !on {
			http.Error(w, "machine unavailable", http.StatusServiceUnavailable)
			return
		}
		s.forward(w, r.Context(), n, api.NodeHTTP{Method: "GET", Path: "/agents"}, answerRaw)
		return
	}
	s.localAgentsHandler(w, r)
}

func (s *Server) checkNodeAgent(ctx context.Context, n api.Node, id string) error {
	res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: "GET", Path: "/agents"})
	if err != nil {
		return err
	}
	var list agentList
	if res.Status != 200 || json.Unmarshal(res.Body, &list) != nil {
		return errOldNode
	}
	for _, a := range list.Agents {
		if string(a.ID) == id && a.Installed {
			return nil
		}
	}
	return badRequestf("%s is unavailable on %s", id, n.Name)
}

func (s *Server) setAgentHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Default string `json:"default"`
	}
	if !decode(w, r, &req) {
		return
	}
	if _, ok := s.leadDrivers().Get(agents.ID(req.Default)); !ok {
		http.Error(w, "unknown lead agent", 400)
		return
	}
	if _, err := agentPath(req.Default); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err := s.updateConfig(true, func(cfg *setup.Config) error { cfg.DefaultAgent = req.Default; return nil }); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.localAgentsHandler(w, r)
}
