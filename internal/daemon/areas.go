package daemon

import (
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Work areas: the sidebar's named, coloured groups. The main machine keeps
// them and where each work is, its joined machines' works included, and
// tells every client with an "areas" event when they change. A work with
// no place is in Unsorted.

type areaCache struct {
	mu     sync.Mutex
	loaded bool
	areas  api.Areas
}

// Areas is the areas and every work's place, kept in memory.
func (s *Server) Areas() api.Areas {
	c := &s.areas
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded && s.Store != nil {
		if a, err := s.Store.Areas(); err == nil {
			c.areas, c.loaded = a, true
		}
	}
	return c.areas
}

// forgetAreas makes the next Areas read the store.
func (s *Server) forgetAreas() {
	c := &s.areas
	c.mu.Lock()
	c.loaded = false
	c.mu.Unlock()
}

// areasChanged reads the areas again and tells the clients.
func (s *Server) areasChanged() api.Areas {
	s.forgetAreas()
	a := s.Areas()
	s.emit(api.Event{Type: "areas", Areas: &a})
	return a
}

var errAreaName = badRequest("give the area a name")

func areaColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if !slices.Contains(api.AreaColors, c) {
		return "", badRequest("pick one of the area colours")
	}
	return c, nil
}

// NewArea adds an area, and moves req.Work into it when given.
func (s *Server) NewArea(req api.NewArea) (api.Areas, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return api.Areas{}, errAreaName
	}
	color, err := areaColor(req.Color)
	if err != nil {
		return api.Areas{}, err
	}
	a, err := s.Store.AddArea(name, color)
	if err != nil {
		return api.Areas{}, err
	}
	if req.Work != "" {
		s.forgetAreas()
		return s.PlaceWork(req.Work, api.PlaceWork{Area: a.ID})
	}
	return s.areasChanged(), nil
}

// EditArea renames, recolours, collapses or opens an area.
func (s *Server) EditArea(id string, req api.EditArea) (api.Areas, error) {
	i := slices.IndexFunc(s.Areas().Areas, func(a api.Area) bool { return a.ID == id })
	if i < 0 {
		return api.Areas{}, store.ErrNoArea
	}
	a := s.Areas().Areas[i]
	if req.Name != nil {
		if a.Name = strings.TrimSpace(*req.Name); a.Name == "" {
			return api.Areas{}, errAreaName
		}
	}
	if req.Color != nil {
		c, err := areaColor(*req.Color)
		if err != nil {
			return api.Areas{}, err
		}
		a.Color = c
	}
	if req.Collapsed != nil {
		a.Collapsed = *req.Collapsed
	}
	if err := s.Store.UpdateArea(a); err != nil {
		return api.Areas{}, err
	}
	return s.areasChanged(), nil
}

// DeleteArea removes an area; its works go to Unsorted.
func (s *Server) DeleteArea(id string) (api.Areas, error) {
	if err := s.Store.DeleteArea(id); err != nil {
		return api.Areas{}, err
	}
	return s.areasChanged(), nil
}

// OrderAreas puts the areas in the order given.
func (s *Server) OrderAreas(ids []string) (api.Areas, error) {
	if err := s.Store.OrderAreas(ids); err != nil {
		return api.Areas{}, err
	}
	return s.areasChanged(), nil
}

// PlaceWork puts a work in an area (empty is Unsorted), before another
// work there, or last. The area's works are numbered again in their new
// order.
func (s *Server) PlaceWork(id string, req api.PlaceWork) (api.Areas, error) {
	cur := s.Areas()
	if req.Area != "" && !slices.ContainsFunc(cur.Areas, func(a api.Area) bool { return a.ID == req.Area }) {
		return api.Areas{}, store.ErrNoArea
	}
	works, err := s.AllWorks()
	if err != nil {
		return api.Areas{}, err
	}
	if !slices.ContainsFunc(works, func(w api.Work) bool { return w.ID == id }) {
		return api.Areas{}, store.ErrNotFound
	}
	// A project's subtasks go where it goes.
	moving := []string{id}
	for _, t := range s.Projects().Projects[id].Subtasks {
		if !t.Linked && slices.ContainsFunc(works, func(w api.Work) bool { return w.ID == t.WorkID }) {
			moving = append(moving, t.WorkID)
		}
	}
	// The area's other open works, in their order.
	var in []api.Work
	for _, w := range works {
		if !slices.Contains(moving, w.ID) && cur.Places[w.ID].Area == req.Area {
			in = append(in, w)
		}
	}
	slices.SortStableFunc(in, func(a, b api.Work) int { return cur.Places[a.ID].Position - cur.Places[b.ID].Position })
	ids := make([]string, 0, len(in)+1)
	for _, w := range in {
		ids = append(ids, w.ID)
	}
	at := len(ids)
	if i := slices.Index(ids, req.Before); req.Before != "" && i >= 0 {
		at = i
	}
	ids = slices.Insert(ids, at, moving...)
	places := map[string]api.Place{}
	for i, wid := range ids {
		places[wid] = api.Place{Area: req.Area, Position: i + 1}
	}
	if err := s.Store.SetPlaces(places); err != nil {
		return api.Areas{}, err
	}
	return s.areasChanged(), nil
}

// PrioritizeWork sets a work's priority: now, next, later, or empty to
// clear it.
func (s *Server) PrioritizeWork(id, priority string) (api.Areas, error) {
	priority = strings.ToLower(strings.TrimSpace(priority))
	if priority != "" && !slices.Contains(api.Priorities, priority) {
		return api.Areas{}, badRequest("pick now, next or later")
	}
	works, err := s.AllWorks()
	if err != nil {
		return api.Areas{}, err
	}
	if !slices.ContainsFunc(works, func(w api.Work) bool { return w.ID == id }) {
		return api.Areas{}, store.ErrNotFound
	}
	if err := s.Store.PrioritizeWork(id, priority); err != nil {
		return api.Areas{}, err
	}
	return s.areasChanged(), nil
}

// placeNew puts a work just made last in the area it was made in, if that
// area is still there, and gives it the priority it was made with.
func (s *Server) placeNew(id string, req api.CreateWork) {
	if id == "" {
		return
	}
	if req.Area != "" {
		_, _ = s.PlaceWork(id, api.PlaceWork{Area: req.Area})
	}
	if req.Priority != "" {
		_, _ = s.PrioritizeWork(id, req.Priority)
	}
}

// placeLike starts a task made from another in that one's area and at its
// priority.
func (s *Server) placeLike(id, parent string) {
	p := s.Areas().Places[parent]
	s.placeNew(id, api.CreateWork{Area: p.Area, Priority: p.Priority})
}

func (s *Server) areaRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /areas", guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.Areas())
	}))
	mux.HandleFunc("POST /areas", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.NewArea
		if !decode(w, r, &req) {
			return
		}
		out, err := s.NewArea(req)
		reply(w, http.StatusCreated, out, err)
	}))
	mux.HandleFunc("PATCH /areas/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.EditArea
		if !decode(w, r, &req) {
			return
		}
		out, err := s.EditArea(r.PathValue("id"), req)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("DELETE /areas/{id}", guard(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.DeleteArea(r.PathValue("id"))
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /areas/order", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.AreaOrder
		if !decode(w, r, &req) {
			return
		}
		out, err := s.OrderAreas(req.IDs)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /works/{id}/area", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.PlaceWork
		if !decode(w, r, &req) {
			return
		}
		out, err := s.PlaceWork(r.PathValue("id"), req)
		reply(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("PUT /works/{id}/priority", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetPriority
		if !decode(w, r, &req) {
			return
		}
		out, err := s.PrioritizeWork(r.PathValue("id"), req.Priority)
		reply(w, http.StatusOK, out, err)
	}))
}
