package daemon

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Where a work's heavy commands ran. The transcript keeps a command as
// Claude wrote it, not as the guard rewrote it for the box, so the chat
// can't tell from the transcript alone which calls ran there: the daemon
// records each routed call (and each heavy one kept here, with why) by its
// tool_use id, and marks the chat's calls from that.

// routeNote is one call's routing: the box it ran on, or why it stayed.
type routeNote struct {
	Box   string `json:"box,omitempty"`
	Local string `json:"local,omitempty"`
}

// maxRouteNotes bounds a work's record; older calls lose their marks.
const maxRouteNotes = 500

type routeBook struct {
	mu    sync.Mutex
	works map[string]map[string]routeNote
	order map[string][]string
}

var routeBooks sync.Map // *Server -> *routeBook

func (s *Server) routeBook() *routeBook {
	v, _ := routeBooks.LoadOrStore(s, &routeBook{works: map[string]map[string]routeNote{}, order: map[string][]string{}})
	return v.(*routeBook)
}

func (s *Server) routesPath(work string) string {
	return filepath.Join(s.StateDir, "routes", filepath.Base(work)+".json")
}

// workRoutes is a work's notes, read from disk the first time.
func (s *Server) workRoutesLocked(rb *routeBook, work string) map[string]routeNote {
	if m, ok := rb.works[work]; ok {
		return m
	}
	var disk struct {
		Notes map[string]routeNote `json:"notes"`
		Order []string             `json:"order"`
	}
	if b, err := os.ReadFile(s.routesPath(work)); err == nil {
		_ = json.Unmarshal(b, &disk)
	}
	if disk.Notes == nil {
		disk.Notes = map[string]routeNote{}
	}
	rb.works[work], rb.order[work] = disk.Notes, disk.Order
	return disk.Notes
}

// noteRoute records where a call ran. A call without an id can't be
// marked, so it isn't kept.
func (s *Server) noteRoute(work, toolUseID string, n routeNote) {
	if work == "" || toolUseID == "" {
		return
	}
	rb := s.routeBook()
	rb.mu.Lock()
	defer rb.mu.Unlock()
	m := s.workRoutesLocked(rb, work)
	if _, seen := m[toolUseID]; !seen {
		rb.order[work] = append(rb.order[work], toolUseID)
	}
	m[toolUseID] = n
	for len(rb.order[work]) > maxRouteNotes {
		delete(m, rb.order[work][0])
		rb.order[work] = rb.order[work][1:]
	}
	_ = os.MkdirAll(filepath.Dir(s.routesPath(work)), 0o700)
	_ = writeJSONFile(s.routesPath(work), map[string]any{"notes": m, "order": rb.order[work]})
}

// markRoutes returns items with each call that ran on a box (or stayed
// here) marked. The items are copied where marked, never changed in place.
func (s *Server) markRoutes(work string, items []api.ChatItem) []api.ChatItem {
	rb := s.routeBook()
	rb.mu.Lock()
	m := s.workRoutesLocked(rb, work)
	if len(m) == 0 {
		rb.mu.Unlock()
		return items
	}
	notes := make(map[string]routeNote, len(m))
	for k, v := range m {
		notes[k] = v
	}
	rb.mu.Unlock()
	out := items
	copied := false
	for i, it := range items {
		var calls []api.ChatCall
		for j, c := range it.Calls {
			n, ok := notes[c.ID]
			if !ok || c.ID == "" {
				continue
			}
			if calls == nil {
				calls = append([]api.ChatCall(nil), it.Calls...)
			}
			calls[j].Box, calls[j].Local = n.Box, n.Local
		}
		if calls == nil {
			continue
		}
		if !copied {
			out = append([]api.ChatItem(nil), items...)
			copied = true
		}
		out[i].Calls = calls
	}
	return out
}

// boxActivity is what a work's box does for it now.
func (s *Server) boxActivity(w api.Work) api.BoxActivity {
	if w.BuildBox == nil {
		return api.BoxActivity{}
	}
	a := api.BoxActivity{Box: cmp.Or(w.BuildBox.Name, w.BuildBox.ID)}
	b := s.box(w.BuildBox.ID)
	b.mu.Lock()
	for _, work := range b.runs {
		if work == w.ID {
			a.Running++
		}
	}
	a.Waking = b.wake != nil
	b.mu.Unlock()
	return a
}

// announceBox tells the clients what a work's box does for it now.
func (s *Server) announceBox(workID string) {
	w, err := s.Store.Get(workID)
	if err != nil || w.BuildBox == nil {
		return
	}
	a := s.boxActivity(w)
	s.mu.Lock()
	s.broadcast(api.Event{Type: "box", ID: workID, BoxActivity: &a})
	s.mu.Unlock()
}
