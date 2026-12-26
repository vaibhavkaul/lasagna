package daemon

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

func validateMachineOptions(req api.MakeMachine) error {
	if req.Agents != nil && !slices.Contains(req.Agents, req.Agent) {
		return badRequest("select the default agent for installation")
	}
	for i, a := range req.Agents {
		if a == "" || api.MachineAgentName(a) == "" || slices.Contains(req.Agents[:i], a) {
			return badRequest("choose each of Claude Code, Muse or Codex at most once")
		}
	}
	for _, t := range req.DeveloperTools {
		if t != "mise" && t != "git-crypt" {
			return badRequest("unknown developer tool")
		}
	}
	return nil
}

func configuredMachine(name string, sleep int, req api.MakeMachine) *machineRecord {
	m := newMachineRecord(name, sleep, req.Agent)
	m.Agents, m.DeveloperTools = req.Agents, req.DeveloperTools
	return m
}

func (m machineRecord) selectedAgents() []string {
	if len(m.Agents) > 0 {
		return m.Agents
	}
	return []string{m.agent()}
}

func (m machineRecord) hasAgent(agent string) bool {
	return agent == m.agent() || slices.Contains(m.InstalledAgents, agent)
}

func (s *Server) machineAgentHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agent  string `json:"agent"`
		Action string `json:"action"`
	}
	if !decode(w, r, &req) {
		return
	}
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if err := s.manageMachineAgent(r.Context(), provider, id, req.Action, req.Agent); err != nil {
		reply(w, http.StatusOK, nil, err)
		return
	}
	writeJSON(w, http.StatusOK, s.machineSetup(provider, id))
}

func (s *Server) manageMachineAgent(ctx context.Context, provider, id, action, agent string) error {
	if action != "refresh" && (agent == "" || api.MachineAgentName(agent) == "") {
		return badRequest("choose Claude Code, Muse or Codex")
	}
	p, rec, err := s.findMachine(provider, id)
	if err != nil {
		return err
	}
	if err = s.needConnected(id); err != nil {
		return err
	}
	if _, on := s.machineNode(rec.Machine.Name); !on || rec.Machine.Asleep {
		return badRequest("connect the machine first")
	}
	switch action {
	case "install":
		if _, err = s.boxSSH(ctx, p, id, cloud.MachineAgentInstall("", agent).Script, nil); err != nil {
			return err
		}
		if agent == "claude" {
			if err = s.skipClaudeOnboarding(ctx, p, id); err != nil {
				return err
			}
		}
		s.updateMachine(id, func(m *machineRecord) {
			if selected := m.selectedAgents(); !slices.Contains(selected, agent) {
				m.Agents = append(selected, agent)
			}
		})
	case "default":
		if !rec.Machine.hasAgent(agent) || rec.Machine.SignIn.Agent(agent).State != api.SignInDone {
			return badRequest("install and sign in to the agent first")
		}
		// Use the remote daemon's own settings API, including on existing hosts.
		// The agent identifier was checked against the fixed allowlist above.
		cmd := `curl -fsS --unix-socket "$HOME/.lasagna/daemon.sock" -X PUT -H 'Content-Type: application/json' -d '{"default":"` + agent + `"}' http://localhost/agents >/dev/null`
		if _, err = s.boxSSH(ctx, p, id, cmd, nil); err != nil {
			return err
		}
		s.updateMachine(id, func(m *machineRecord) {
			selected := m.selectedAgents()
			if !slices.Contains(selected, agent) {
				selected = append(selected, agent)
			}
			m.Agents, m.Agent = selected, agent
		})
		return nil
	case "refresh":
	default:
		return badRequest("unknown machine agent action")
	}
	return s.refreshMachineAgents(ctx, p, id)
}

// Probe just the three supported CLIs. A lost SSH connection must never
// turn a previously known inventory into three missing installations.
func (s *Server) refreshMachineAgents(ctx context.Context, p cloud.Provider, id string) error {
	const probe = `for tool in claude muse codex; do
 if command -v "$tool" >/dev/null 2>&1; then echo "installed:$tool"; fi
done`
	out, err := s.boxSSH(ctx, p, id, probe, nil)
	if err != nil {
		return err
	}
	installed := []string{}
	for _, agent := range []string{"claude", "muse", "codex"} {
		if slices.Contains(strings.Fields(out), "installed:"+agent) {
			installed = append(installed, agent)
		}
	}
	s.updateMachine(id, func(m *machineRecord) { m.InstalledAgents = installed })
	s.probeSignIn(ctx, p, id)
	return nil
}
