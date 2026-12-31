package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/release"
)

// Updating a joined machine from the main. The main asks the node over its
// connection ("update"); the node runs its own `lasagna update`, detached
// so it outlives the daemon it restarts. An update that ends while the
// daemon still runs (nothing newer, or a failure) answers the request; one
// that restarts the daemon drops the connection instead, and the node
// comes back on the new version with what the update said.

// nodeFeatures are the requests this daemon knows beyond the first ones.
var nodeFeatures = []string{api.FeatureUpdate, api.FeatureMove, FeatureWorkflows, api.FeatureTakes, api.FeatureMoveReplace, api.FeatureAgentMove, api.FeatureCloneRepos, api.FeatureWorkshop, api.FeatureVerifier, api.FeatureAgentNames}

// Hooks for tests.
var (
	// startSelfUpdate starts `lasagna update` for a node and returns how to
	// wait for it. Its output goes to the state dir's update log.
	startSelfUpdate = func(stateDir string) (wait func() error, err error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		log, err := os.Create(updateLogPath(stateDir))
		if err != nil {
			return nil, err
		}
		defer log.Close()
		cmd := exec.Command(exe, "update")
		cmd.Stdout, cmd.Stderr = log, log
		// Its own session: the daemon it stops doesn't take it along.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd.Wait, nil
	}
	// nodeUpdateTimeout bounds an update from asking to the node's return.
	nodeUpdateTimeout = 15 * time.Minute
	// nodeBackTimeout bounds waiting for a restarted node to reconnect.
	nodeBackTimeout = 5 * time.Minute
)

func updateLogPath(stateDir string) string { return filepath.Join(stateDir, "last-update.log") }

// UseSelfUpdate swaps how a node runs its update (tests); it returns the undo.
func UseSelfUpdate(f func(stateDir string) (func() error, error)) func() {
	old := startSelfUpdate
	startSelfUpdate = f
	return func() { startSelfUpdate = old }
}

// selfUpdate is one update at a time on this machine.
var selfUpdates sync.Map // *Server -> *sync.Mutex

// updateSelf runs this machine's `lasagna update` for its main. It answers
// only when the update ends with the daemon still running.
func (s *Server) updateSelf() (any, error) {
	v, _ := selfUpdates.LoadOrStore(s, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, badRequest("an update is already running on this machine")
	}
	defer mu.Unlock()
	wait, err := startSelfUpdate(s.StateDir)
	if err != nil {
		return nil, err
	}
	err = wait()
	out := strings.TrimSpace(tail(readFile(updateLogPath(s.StateDir)), 12))
	if err != nil {
		if out == "" {
			out = err.Error()
		}
		return nil, errors.New("lasagna update: " + out)
	}
	return map[string]string{"output": out}, nil
}

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// updateNote is what this machine's last update said, when it ran in the
// last few minutes, for its hello to the main.
func (s *Server) updateNote() string {
	info, err := os.Stat(updateLogPath(s.StateDir))
	if err != nil || time.Since(info.ModTime()) > 15*time.Minute {
		return ""
	}
	return strings.TrimSpace(tail(readFile(updateLogPath(s.StateDir)), 12))
}

// The main's side: each node's update, by node id.
type nodeUpdates struct {
	mu sync.Mutex
	m  map[string]*api.NodeUpdate
}

var nodeUpdateSets sync.Map // *Server -> *nodeUpdates

func (s *Server) nodeUpdates() *nodeUpdates {
	v, _ := nodeUpdateSets.LoadOrStore(s, &nodeUpdates{m: map[string]*api.NodeUpdate{}})
	return v.(*nodeUpdates)
}

// nodeUpdate is a node's update state, copied.
func (s *Server) nodeUpdate(id string) *api.NodeUpdate {
	u := s.nodeUpdates()
	u.mu.Lock()
	defer u.mu.Unlock()
	if st := u.m[id]; st != nil {
		c := *st
		return &c
	}
	return nil
}

// setNodeUpdate changes a node's update state when it is still in one of
// the states from; none means any.
func (s *Server) setNodeUpdate(id string, f func(*api.NodeUpdate), from ...string) {
	u := s.nodeUpdates()
	u.mu.Lock()
	st := u.m[id]
	ok := st != nil
	if ok && len(from) > 0 {
		ok = false
		for _, f := range from {
			ok = ok || st.State == f
		}
	}
	if ok {
		f(st)
	}
	u.mu.Unlock()
	if ok {
		s.nodesChanged()
	}
}

// behind reports whether a node's version is older than this machine's,
// or than the latest release this machine knows of.
func (s *Server) behind(version string) bool {
	for _, v := range []string{s.Version, s.LatestVersion()} {
		if newer, ok := release.Newer(v, version); ok && newer {
			return true
		}
	}
	return false
}

// ErrUpdateThere says a node is too old to be updated from the main.
var ErrUpdateThere = badRequest("it runs an older Lasagna that can't be updated from here: run `lasagna update` on that machine")

// UpdateNode starts updating a joined machine. It returns once the node
// has been asked; Nodes shows how it goes.
func (s *Server) UpdateNode(idOrName string) (api.Node, error) {
	n, err := s.Store.FindNode(idOrName)
	if err != nil {
		return api.Node{}, err
	}
	n = s.withLive(n)
	if !n.Connected {
		return n, badRequestf("%s is offline", n.Name)
	}
	if !n.HasFeature(api.FeatureUpdate) {
		return n, fmt.Errorf("%s %w", n.Name, ErrUpdateThere)
	}
	u := s.nodeUpdates()
	u.mu.Lock()
	if st := u.m[n.ID]; st != nil && (st.State == api.NodeUpdating || st.State == api.NodeRestarting) {
		u.mu.Unlock()
		return n, badRequestf("%s is already updating", n.Name)
	}
	u.m[n.ID] = &api.NodeUpdate{State: api.NodeUpdating, From: n.Version, Started: time.Now().Unix()}
	u.mu.Unlock()
	s.nodesChanged()
	go s.runNodeUpdate(n)
	n.Update = s.nodeUpdate(n.ID)
	return n, nil
}

func (s *Server) runNodeUpdate(n api.Node) {
	ctx, cancel := context.WithTimeout(context.Background(), nodeUpdateTimeout)
	body, err := s.Call(ctx, n.ID, "update", nil)
	cancel()
	switch {
	case errors.Is(err, ErrNodeOffline):
		// Its daemon restarted on the new version: it says so when it's
		// back (nodeEvent's hello).
		s.setNodeUpdate(n.ID, func(st *api.NodeUpdate) { st.State = api.NodeRestarting }, api.NodeUpdating)
		time.AfterFunc(nodeBackTimeout, func() {
			s.setNodeUpdate(n.ID, func(st *api.NodeUpdate) {
				st.State, st.Error = api.NodeUpdateFail, "it restarted but hasn't reconnected; check that machine"
			}, api.NodeRestarting)
		})
	case err != nil && strings.Contains(err.Error(), "unknown method"):
		s.setNodeUpdate(n.ID, func(st *api.NodeUpdate) { st.State, st.Error = api.NodeUnsupported, ErrUpdateThere.Error() })
	case err != nil:
		s.setNodeUpdate(n.ID, func(st *api.NodeUpdate) { st.State, st.Error = api.NodeUpdateFail, err.Error() })
	default:
		var res struct {
			Output string `json:"output"`
		}
		_ = json.Unmarshal(body, &res)
		s.setNodeUpdate(n.ID, func(st *api.NodeUpdate) { st.State, st.To, st.Note = api.NodeUpdated, st.From, res.Output })
	}
}

// nodeBack is a node saying hello: an update that restarted it is done.
func (s *Server) nodeBack(id string, info api.NodeInfo) {
	s.setNodeUpdate(id, func(st *api.NodeUpdate) {
		st.State, st.To, st.Note, st.Error = api.NodeUpdated, info.Version, info.UpdateNote, ""
	}, api.NodeUpdating, api.NodeRestarting)
}

// UpdateNodes starts updating every connected node that is behind and can
// be updated from here; the ones that can't are left as they are.
func (s *Server) UpdateNodes() ([]api.Node, error) {
	nodes, err := s.Nodes()
	if err != nil {
		return nil, err
	}
	var started []api.Node
	for _, n := range nodes {
		if !n.Connected || !n.Behind || !n.HasFeature(api.FeatureUpdate) {
			continue
		}
		if n.Update != nil && (n.Update.State == api.NodeUpdating || n.Update.State == api.NodeRestarting) {
			continue
		}
		if got, err := s.UpdateNode(n.ID); err == nil {
			started = append(started, got)
		}
	}
	if started == nil {
		started = []api.Node{}
	}
	return started, nil
}

// withLive fills in what this daemon knows of a node beyond its row: its
// connection, version, logins and features, whether it's behind, and its
// update.
func (s *Server) withLive(n api.Node) api.Node {
	h := s.hub()
	h.mu.Lock()
	if nc := h.conns[n.ID]; nc != nil {
		n.Connected = true
		nc.mu.Lock()
		if nc.version != "" {
			n.Version = nc.version
		}
		n.Logins, n.Features = nc.logins, nc.features
		nc.mu.Unlock()
	}
	h.mu.Unlock()
	n.Warning = s.versionWarning(n.Version)
	if n.Legacy {
		n.Warning = strings.TrimPrefix(n.Warning+"; "+fmt.Sprintf(legacyWarning, n.Name), "; ")
	}
	n.Behind = s.behind(n.Version)
	n.Update = s.nodeUpdate(n.ID)
	return n
}

func (s *Server) updateNodeHandler(w http.ResponseWriter, r *http.Request) {
	n, err := s.UpdateNode(r.PathValue("id"))
	switch {
	case errors.Is(err, ErrUpdateThere):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		reply(w, http.StatusOK, n, err)
	}
}

func (s *Server) updateNodesHandler(w http.ResponseWriter, _ *http.Request) {
	nodes, err := s.UpdateNodes()
	reply(w, http.StatusOK, nodes, err)
}
