package daemon

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// The works of joined machines, as the main shows them: each node sends
// its works when it connects and again whenever they change, and the main
// keeps the last list it heard. The main changes them only by asking the
// node to (nodedrive.go).

// nodeWorks is what the main last heard from one node, under nodeWorksMu.
type nodeWorks struct {
	name    string
	offline bool
	works   []api.Work // ids already "<node>:<id>"
}

var (
	nodeWorksMu sync.Mutex
	nodeWorksBy = map[*Server]map[string]*nodeWorks{} // by node id
)

func (s *Server) nodeWorksLocked() map[string]*nodeWorks {
	m := nodeWorksBy[s]
	if m == nil {
		m = map[string]*nodeWorks{}
		nodeWorksBy[s] = m
	}
	return m
}

// RemoteID is the id the main knows a node's work by.
func RemoteID(node, id string) string { return node + api.RemoteSep + id }

// isRemote reports whether id names a joined machine's work.
func isRemote(id string) bool { return strings.Contains(id, api.RemoteSep) }

// asRemote tags a node's work for the main: its node, and ids that can't
// collide with this machine's or another node's.
func asRemote(node string, w api.Work) api.Work {
	w.Node = node
	w.ID = RemoteID(node, w.ID)
	// Its session is on the node, not here.
	w.Session = ""
	if w.ParentID != "" {
		w.ParentID = RemoteID(node, w.ParentID)
	}
	// A move is only ever asked about by the main itself: one a node
	// says it holds is dropped.
	held := make([]api.Approval, 0, len(w.Approvals))
	for _, a := range w.Approvals {
		if a.Kind == api.ApprovalMove {
			continue
		}
		a.Work = w.ID
		a.ID = RemoteID(node, a.ID)
		held = append(held, a)
	}
	w.Approvals = nil
	if len(held) > 0 {
		w.Approvals = held
	}
	w.MovingTo, w.Workshop = "", nil
	return cleanRemote(w)
}

// cleanRemote keeps what a node says about a work to what this machine
// would store itself: web addresses only, and attachment names without
// paths or control characters. The rest is the node's to say.
func cleanRemote(w api.Work) api.Work {
	links := make([]api.Link, 0, len(w.Links))
	for _, l := range w.Links {
		if isWebURL(l.URL) {
			links = append(links, l)
		}
	}
	w.Links = links
	w.Tickets = slices.Clone(w.Tickets)
	for i := range w.Tickets {
		w.Tickets[i].URL = webOnly(w.Tickets[i].URL)
	}
	w.LinkedPRs = slices.Clone(w.LinkedPRs)
	for i := range w.LinkedPRs {
		w.LinkedPRs[i].URL = webOnly(w.LinkedPRs[i].URL)
	}
	w.Repos = slices.Clone(w.Repos)
	for i := range w.Repos {
		w.Repos[i].PRs = slices.Clone(w.Repos[i].PRs)
		for j := range w.Repos[i].PRs {
			w.Repos[i].PRs[j].URL = webOnly(w.Repos[i].PRs[j].URL)
		}
	}
	w.Attachments = slices.Clone(w.Attachments)
	for i := range w.Attachments {
		w.Attachments[i].Name = attach.CleanName(w.Attachments[i].Name)
	}
	return w
}

// fetchNodeWorks asks a node that just connected for its works.
func (s *Server) fetchNodeWorks(n api.Node) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body, err := s.Call(ctx, n.ID, "works.list", nil)
	if err != nil {
		return
	}
	var works []api.Work
	if json.Unmarshal(body, &works) == nil {
		s.setNodeWorks(n, works)
	}
}

// setNodeWorks keeps a connected node's works and tells the clients what
// changed.
func (s *Server) setNodeWorks(n api.Node, works []api.Work) {
	h := s.hub()
	h.mu.Lock()
	_, connected := h.conns[n.ID]
	h.mu.Unlock()
	if !connected {
		// Removed meanwhile: what it said no longer counts.
		return
	}
	s.mirrorStages(n, works)
	tagged := make([]api.Work, 0, len(works))
	for _, w := range works {
		if w.Status == api.StatusCompleted {
			// Not listed by any node today; an older one might.
			continue
		}
		tagged = append(tagged, asRemote(n.Name, w))
	}
	nodeWorksMu.Lock()
	m := s.nodeWorksLocked()
	var old []api.Work
	if cur := m[n.ID]; cur != nil {
		old = cur.works
	}
	m[n.ID] = &nodeWorks{name: n.Name, works: tagged}
	nodeWorksMu.Unlock()
	logWorksChange(n.Name, old, tagged)
	s.publishDiff(old, tagged)
	s.nodeSubtasks(n, tagged)
}

// logWorksChange notes, at debug level, the works a node's new list adds
// and drops, with their status.
func logWorksChange(node string, old, next []api.Work) {
	if !debugOn {
		return
	}
	was := map[string]api.Work{}
	for _, w := range old {
		was[w.ID] = w
	}
	var added, removed []string
	for _, w := range next {
		if _, ok := was[w.ID]; !ok {
			added = append(added, w.ID+" ("+w.Status+")")
		}
		delete(was, w.ID)
	}
	for id, w := range was {
		removed = append(removed, id+" ("+w.Status+")")
	}
	sort.Strings(removed)
	if len(added) > 0 || len(removed) > 0 {
		debugf("node %s works: %d listed, added [%s], removed [%s]", node, len(next),
			strings.Join(added, ", "), strings.Join(removed, ", "))
	}
}

// nodeOffline marks a node's works offline when its connection drops; they
// stay listed as it last described them.
func (s *Server) nodeOffline(nodeID string) {
	nodeWorksMu.Lock()
	cur := s.nodeWorksLocked()[nodeID]
	if cur == nil || cur.offline {
		nodeWorksMu.Unlock()
		return
	}
	old := cur.works
	next := make([]api.Work, len(old))
	for i, w := range old {
		w.Offline = true
		next[i] = w
	}
	cur.works, cur.offline = next, true
	nodeWorksMu.Unlock()
	s.publishDiff(old, next)
}

// forgetNodeWorks drops a removed node's works.
func (s *Server) forgetNodeWorks(nodeID string) {
	nodeWorksMu.Lock()
	m := s.nodeWorksLocked()
	var old []api.Work
	if cur := m[nodeID]; cur != nil {
		old = cur.works
	}
	delete(m, nodeID)
	nodeWorksMu.Unlock()
	s.publishDiff(old, nil)
}

// publishDiff sends clients the works that are new or changed, and the ones
// gone.
func (s *Server) publishDiff(old, next []api.Work) {
	was := map[string]api.Work{}
	for _, w := range old {
		was[w.ID] = w
	}
	var evs []api.Event
	for i := range next {
		w := next[i]
		if w.Status == api.StatusCompleted {
			// Gone: if it was listed, the loop below says removed.
			continue
		}
		if o, ok := was[w.ID]; !ok || !reflect.DeepEqual(o, w) {
			w = s.overlayRemote(w)
			evs = append(evs, api.Event{Type: "updated", Work: &w})
		}
		delete(was, w.ID)
	}
	for id := range was {
		evs = append(evs, api.Event{Type: "removed", ID: id})
	}
	if len(evs) == 0 {
		return
	}
	s.emit(evs...)
}

// RemoteWorks lists the joined machines' works, by node name then as each
// node listed them.
func (s *Server) RemoteWorks() []api.Work {
	nodeWorksMu.Lock()
	m := s.nodeWorksLocked()
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return m[ids[i]].name < m[ids[j]].name })
	var out []api.Work
	for _, id := range ids {
		out = append(out, m[id].works...)
	}
	nodeWorksMu.Unlock()
	for i := range out {
		out[i] = s.overlayRemote(out[i])
	}
	return out
}

// AllWorks is this machine's works, then the joined machines'.
func (s *Server) AllWorks() ([]api.Work, error) {
	works, err := s.Works()
	if err != nil {
		return nil, err
	}
	return append(works, s.RemoteWorks()...), nil
}

// remoteWork finds a joined machine's open work by the main's id for it,
// asking the node for it fresh when it is connected. A work the node says
// is completed or gone is dropped from what the main knows, not served
// from it.
func (s *Server) remoteWork(ctx context.Context, id string) (api.Work, bool) {
	w, ok := s.remoteWorkRaw(ctx, id)
	if ok {
		w = s.overlayRemote(w)
	}
	return w, ok
}

// remoteWorkRaw is remoteWork as the node says it, without what the main
// itself holds for it.
func (s *Server) remoteWorkRaw(ctx context.Context, id string) (api.Work, bool) {
	nodeWorksMu.Lock()
	var (
		found  api.Work
		ok     bool
		nodeID string
	)
	for nid, nw := range s.nodeWorksLocked() {
		for _, w := range nw.works {
			if w.ID == id {
				found, ok, nodeID = w, true, nid
			}
		}
	}
	nodeWorksMu.Unlock()
	if !ok {
		// Just made there, say, and the node's list of its works hasn't
		// come yet: ask it.
		return s.fetchRemoteWork(ctx, id)
	}
	if found.Offline {
		return found, ok
	}
	local := strings.TrimPrefix(id, found.Node+api.RemoteSep)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, err := s.Call(ctx, nodeID, "work.get", map[string]string{"id": local})
	if err != nil {
		if err.Error() == store.ErrNotFound.Error() {
			s.dropNodeWork(nodeID, id)
			return api.Work{}, false
		}
		return found, true
	}
	var w api.Work
	if json.Unmarshal(body, &w) != nil {
		return found, true
	}
	if w.Status == api.StatusCompleted {
		s.dropNodeWork(nodeID, id)
		return api.Work{}, false
	}
	return asRemote(found.Node, w), true
}

// dropNodeWork takes one work out of what the main knows of a node's, as
// its list will once the node sends it again, and tells the clients.
func (s *Server) dropNodeWork(nodeID, id string) {
	nodeWorksMu.Lock()
	cur := s.nodeWorksLocked()[nodeID]
	if cur == nil {
		nodeWorksMu.Unlock()
		return
	}
	old := cur.works
	next := make([]api.Work, 0, len(old))
	for _, w := range old {
		if w.ID != id {
			next = append(next, w)
		}
	}
	cur.works = next
	nodeWorksMu.Unlock()
	if len(next) != len(old) {
		debugf("node %s work %s dropped: completed or gone there", cur.name, id)
	}
	s.publishDiff(old, next)
}

// fetchRemoteWork asks a connected node for one of its works the main
// hasn't heard of yet, and keeps it.
func (s *Server) fetchRemoteWork(ctx context.Context, id string) (api.Work, bool) {
	name, local := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil || !on || local == "" {
		return api.Work{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, err := s.Call(ctx, n.ID, "work.get", map[string]string{"id": local})
	if err != nil {
		return api.Work{}, false
	}
	var w api.Work
	if json.Unmarshal(body, &w) != nil || w.ID == "" || w.Status == api.StatusCompleted {
		// A completed work's record isn't one to open or keep.
		return api.Work{}, false
	}
	tagged := asRemote(n.Name, w)
	s.keepNodeWork(n, tagged)
	return tagged, true
}

// keepNodeWork puts one of a node's works, already tagged, into what the
// main knows of it, so it can be opened before the node's next list comes.
// A completed one (the answer to completing it, or to reading it after) is
// dropped instead: the node won't list it again, and may have nothing else
// change that would make it send a list without it.
func (s *Server) keepNodeWork(n api.Node, w api.Work) {
	if w.Status == api.StatusCompleted {
		s.dropNodeWork(n.ID, w.ID)
		return
	}
	nodeWorksMu.Lock()
	m := s.nodeWorksLocked()
	cur := m[n.ID]
	if cur == nil {
		cur = &nodeWorks{name: n.Name}
		m[n.ID] = cur
	}
	old := cur.works
	next := make([]api.Work, 0, len(old)+1)
	replaced := false
	for _, o := range old {
		if o.ID == w.ID {
			o, replaced = w, true
		}
		next = append(next, o)
	}
	if !replaced {
		next = append(next, w)
	}
	cur.works = next
	nodeWorksMu.Unlock()
	s.publishDiff(old, next)
}

// ---- the node side ----

// worksChangedDelay gathers a burst of changes into one message to the
// main.
const worksChangedDelay = 200 * time.Millisecond

// pushWorks sends the main this machine's works whenever they change,
// until ctx ends. Once chatOn closes (the main asked), it also sends its
// works' chat and prompt events as they come.
func (s *Server) pushWorks(ctx context.Context, c *websocket.Conn, chatOn <-chan struct{}) {
	ch, _, cancel := s.subscribe(false)
	defer cancel()
	var chats chan api.Event
	var fire <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			switch ev.Type {
			case "created", "updated", "removed", "status", "stages":
				if fire == nil {
					fire = time.After(worksChangedDelay)
				}
			case "notify", "workflow":
				// What its workflows did, for the main's UIs.
				body, _ := json.Marshal(ev)
				if err := wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "work.event", Body: body}); err != nil {
					return
				}
			}
		case <-chatOn:
			chatOn = nil
			var stop func()
			chats, stop = s.subscribeChat()
			defer stop()
		case ev := <-chats:
			// A work's chat and dialogs go to the main as they come.
			body, _ := json.Marshal(ev)
			if err := wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "work.event", Body: body}); err != nil {
				return
			}
		case <-fire:
			fire = nil
			works, err := s.worksForMain()
			if err != nil {
				continue
			}
			body, _ := json.Marshal(works)
			if err := wsjson.Write(ctx, c, api.NodeMsg{Type: "event", Method: "works.changed", Body: body}); err != nil {
				return
			}
		}
	}
}
