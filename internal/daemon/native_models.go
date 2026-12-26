package daemon

import (
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/api"
)

type nativeModels struct {
	Session  string               `json:"agent_session_id"`
	Current  string               `json:"current,omitempty"`
	Choices  []agents.ModelChoice `json:"choices"`
	Terminal bool                 `json:"terminal,omitempty"`
}

type modelSelection struct {
	Session *string `json:"agent_session_id"`
	Model   string  `json:"model"`
}

func (s *Server) nativeModelsHandler(w http.ResponseWriter, r *http.Request) {
	var change *modelSelection
	if r.Method == http.MethodPost {
		change = &modelSelection{}
		if !decode(w, r, change) {
			return
		}
		if change.Session == nil || change.Model == "" {
			http.Error(w, "model and agent_session_id are required", http.StatusBadRequest)
			return
		}
	}
	result, err := s.nativeModels(r.PathValue("id"), change)
	reply(w, http.StatusOK, result, err)
}

// Ask the machine hosting the terminal. Reading the menu never types a
// command, starts an agent, or consults another session's model settings.
func (s *Server) nativeModels(id string, change *modelSelection) (nativeModels, error) {
	var result nativeModels
	if change != nil {
		s.changing.Lock()
		defer s.changing.Unlock()
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return result, err
	}
	a, ok := nativeAdapters[w.Agent]
	if !ok || w.Status != api.StatusRunning {
		return result, conflict("This work has no running agent with a model menu.")
	}
	if change != nil && *change.Session != w.AgentSessionID {
		return result, conflict("The conversation changed. Reopen Chat before choosing a model.")
	}
	pane, err := s.agentPane(w)
	if err != nil {
		return result, err
	}
	var screen string
	if change == nil {
		screen, err = s.Tmux.Run("capture-pane", "-p", "-t", pane)
	} else {
		screen, err = s.nativePrompt(pane, a)
	}
	if err != nil {
		return result, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return result, err
	}
	result.Session = w.AgentSessionID
	result.Current, result.Choices = a.models(home, screen)
	if result.Choices == nil {
		result.Choices = []agents.ModelChoice{}
	}
	if change == nil {
		return result, nil
	}

	// Restrict input to a known ID from this CLI's current catalog. Never
	// accept a command or terminal keys from the model selection request.
	cmd := a.command(change.Model)
	if cmd == "" || !slices.ContainsFunc(result.Choices, func(m agents.ModelChoice) bool { return m.ID == change.Model }) {
		return result, badRequest("Choose a model from this agent's current list.")
	}
	if change.Model == result.Current {
		return result, nil
	}
	if w.Agent == "codex" {
		_, err = s.Tmux.Run("send-keys", "-t", pane, "-l", "--", cmd)
	} else {
		err = s.paste(pane, cmd, false)
	}
	if err != nil {
		return result, err
	}
	time.Sleep(250 * time.Millisecond)
	if _, err = s.Tmux.Run("send-keys", "-t", pane, "Enter"); err != nil {
		return result, conflict("Check the model in Terminal before trying again.")
	}
	// Only report a switch once the terminal confirms it. The CLI may
	// need an interactive follow-up. Never press Enter a second time.
	for _, delay := range []time.Duration{100, 200, 400} {
		time.Sleep(delay * time.Millisecond)
		screen, err = s.Tmux.Run("capture-pane", "-p", "-t", pane)
		if err != nil {
			break
		}
		current, _ := a.models(home, screen)
		if current == change.Model {
			result.Current = current
			return result, nil
		}
	}
	result.Terminal = true
	return result, nil
}
