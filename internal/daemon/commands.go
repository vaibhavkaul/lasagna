package daemon

import (
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/commands"
)

// A work's slash commands, for the Mac app's "/" menu. Reading them walks a
// few folders, so each work's list is kept for a short while.

const commandsTTL = 30 * time.Second

type commandsCached struct {
	at   time.Time
	list []api.Command
}

var (
	commandsMu    sync.Mutex
	commandsCache = map[*Server]map[string]commandsCached{}
)

// Commands lists the slash commands a work's agent has.
func (s *Server) Commands(id string) ([]api.Command, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	commandsMu.Lock()
	byWork := commandsCache[s]
	if byWork == nil {
		byWork = map[string]commandsCached{}
		commandsCache[s] = byWork
	}
	if c, ok := byWork[id]; ok && time.Since(c.at) < commandsTTL {
		commandsMu.Unlock()
		return c.list, nil
	}
	commandsMu.Unlock()

	home, _ := os.UserHomeDir()
	var list []api.Command
	if terminalAgent(w.Agent) {
		list = commands.NativeForWork(w.Agent, home, w.Folder)
	} else {
		var repos []string
		for _, r := range w.Repos {
			repos = append(repos, r.Worktree, r.Path)
		}
		list = commands.List(home, w.Folder, repos)
	}

	commandsMu.Lock()
	byWork[id] = commandsCached{at: time.Now(), list: list}
	commandsMu.Unlock()
	return list, nil
}

// commandsHandler is GET /works/{id}/commands.
func (s *Server) commandsHandler(w http.ResponseWriter, r *http.Request) {
	list, err := s.Commands(r.PathValue("id"))
	if list == nil {
		list = []api.Command{}
	}
	reply(w, http.StatusOK, list, err)
}
