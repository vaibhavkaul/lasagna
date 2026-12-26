package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestMakeMachineAgentCompatibility(t *testing.T) {
	for _, agent := range []string{"", "claude", "muse", "codex"} {
		for _, legacy := range []bool{false, true} {
			managed := agent == "codex" || agent == "muse"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/machines/lasagna/agent" && legacy {
					http.NotFound(w, r)
					return
				}
				if r.Method != "POST" || (r.URL.Path == "/machines/lasagna/agent") != managed {
					t.Errorf("unexpected request for %q: %s %s", agent, r.Method, r.URL.Path)
				}
				var req api.MakeMachine
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Agent != agent {
					t.Errorf("agent = %q, %v", req.Agent, err)
				}
				json.NewEncoder(w).Encode(api.MachineSetup{Agent: req.Agent})
			}))
			c := &Client{Base: srv.URL}
			ms, err := c.MakeMachine(api.MakeMachine{Provider: "ssh", Alias: "box", Agent: agent})
			srv.Close()
			if (err != nil) != (legacy && managed) || (err == nil && ms.Agent != agent) {
				t.Fatalf("legacy=%v agent=%s: got %q, %v", legacy, agent, ms.Agent, err)
			}
		}
	}
}
