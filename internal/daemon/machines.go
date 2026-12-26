package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/machine"
)

// How busy each machine is, for GET /machine and GET /machines. Reading
// the stats runs a few commands, so they are cached and never read on a
// hook's path.

const (
	machineTTL  = 5 * time.Second
	machinesTTL = 10 * time.Second
	nodeTimeout = 3 * time.Second
)

type machineCache struct {
	mu       sync.Mutex
	stats    api.MachineStats
	at       time.Time
	list     []api.Machine
	listAt   time.Time
	building sync.Mutex
	// gen counts forgetMachines calls: a list built while one happened is
	// out of date, so it isn't kept.
	gen int
}

var machineCaches sync.Map // *Server -> *machineCache

func (s *Server) machineCache() *machineCache {
	v, _ := machineCaches.LoadOrStore(s, &machineCache{})
	return v.(*machineCache)
}

// MachineName is how this machine is named: its host name without .local.
func MachineName() string {
	host, _ := os.Hostname()
	return strings.TrimSuffix(host, ".local")
}

// Machine is this machine's stats, read at most every machineTTL.
func (s *Server) Machine() api.MachineStats {
	c := s.machineCache()
	c.mu.Lock()
	if time.Since(c.at) < machineTTL {
		st := c.stats
		c.mu.Unlock()
		return st
	}
	c.mu.Unlock()
	st := machine.Read(s.StateDir)
	st.Name = MachineName()
	st.Version = s.Version
	if works, err := s.Works(); err == nil {
		for _, w := range works {
			if w.Node != "" {
				continue
			}
			st.Works++
			switch {
			case w.Status == api.StatusWorking || w.Status == api.StatusStarting:
				st.Working++
			case w.Status == api.StatusNeedsInput || len(w.Approvals) > 0:
				st.Waiting++
			}
		}
	}
	st = machine.WithRoom(st)
	// Missing Claude is only a setup issue when it is the default agent.
	// Keep diagnostics for an installed copy regardless of the default.
	if ci := s.claudeInstall(); ci != nil && (ci.Path != "" || !terminalAgent(s.config().DefaultAgent)) {
		st.Claude = ci
	}
	c.mu.Lock()
	c.stats, c.at = st, time.Now()
	c.mu.Unlock()
	return st
}

// Machines is this machine first, then each joined one: a connected one
// with its stats, asked over its connection; an offline one, or one too old
// to answer, with what is known of it. Cached for machinesTTL.
func (s *Server) Machines(ctx context.Context) []api.Machine {
	c := s.machineCache()
	c.building.Lock()
	defer c.building.Unlock()
	c.mu.Lock()
	if time.Since(c.listAt) < machinesTTL && c.list != nil {
		list := c.list
		c.mu.Unlock()
		return list
	}
	gen := c.gen
	c.mu.Unlock()

	this := s.Machine()
	list := []api.Machine{{Name: this.Name, Kind: api.KindLasagna, Version: s.Version, This: true, Online: true, Stats: &this}}
	nodes, _ := s.Nodes()
	out := make([]api.Machine, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		out[i] = api.Machine{Name: n.Name, Kind: api.KindLasagna, Version: n.Version, Online: n.Connected, LastSeen: n.LastSeen}
		if !n.Connected {
			continue
		}
		wg.Add(1)
		go func(i int, n api.Node) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, nodeTimeout)
			defer cancel()
			body, err := s.Call(cctx, n.ID, "machine.info", nil)
			if err != nil {
				return // older, or slow: what is known is enough
			}
			var st api.MachineStats
			if json.Unmarshal(body, &st) == nil {
				st.Name = n.Name
				out[i].Stats = &st
			}
		}(i, n)
	}
	wg.Wait()
	list = append(list, out...)
	list = mergeMachines(append(list, s.cloudMachines(ctx)...))
	c.mu.Lock()
	if c.gen == gen {
		c.list, c.listAt = list, time.Now()
	}
	c.mu.Unlock()
	return list
}

// forgetMachines drops the cached machines list, when a machine joins,
// connects, drops or is removed.
func (s *Server) forgetMachines() {
	c := s.machineCache()
	c.mu.Lock()
	c.list = nil
	c.gen++
	c.mu.Unlock()
}

func (s *Server) machineHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Machine())
}

func (s *Server) machinesHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Machines(r.Context()))
}
