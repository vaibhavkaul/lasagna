package daemon

import (
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Works are placed in areas and ordered there, and keep their priority
// when moved; a deleted area's works go to Unsorted; and the areas
// outlive the daemon.
func TestWorkAreas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lasagna.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: db, StateDir: t.TempDir()}
	for _, id := range []string{"w-1", "w-2", "w-3"} {
		if _, err := db.Insert(api.Work{ID: id, Summary: "Sample " + id, Status: api.StatusIdle}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.NewArea(api.NewArea{Name: "Billing release", Color: "#ff0000"}); err == nil {
		t.Fatal("a colour not on the list was taken")
	}
	got, err := s.NewArea(api.NewArea{Name: "Billing release", Color: "#f0883e", Work: "w-1"})
	if err != nil {
		t.Fatal(err)
	}
	area := got.Areas[0].ID
	if _, err := s.PlaceWork("w-2", api.PlaceWork{Area: area}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlaceWork("w-3", api.PlaceWork{Area: area, Before: "w-1"}); err != nil {
		t.Fatal(err)
	}
	order := func() []string {
		out := make([]string, 4)
		for id, p := range s.Areas().Places {
			if p.Area == area {
				out[p.Position] = id
			}
		}
		return out[1:]
	}
	if o := order(); o[0] != "w-3" || o[1] != "w-1" || o[2] != "w-2" {
		t.Fatalf("order = %v", o)
	}
	if _, err := s.PrioritizeWork("w-2", "soon"); err == nil {
		t.Fatal("a priority not on the list was taken")
	}
	if _, err := s.PrioritizeWork("w-2", "now"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlaceWork("w-2", api.PlaceWork{Area: area, Before: "w-3"}); err != nil {
		t.Fatal(err)
	}
	if p := s.Areas().Places["w-2"]; p.Priority != "now" || p.Position != 1 {
		t.Fatalf("w-2 after moving = %+v", p)
	}

	db.Close()
	if db, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = &Server{Store: db, StateDir: t.TempDir()}
	if o := order(); o[0] != "w-2" || o[1] != "w-3" || s.Areas().Places["w-2"].Priority != "now" {
		t.Fatalf("after a restart, order = %v, places = %+v", o, s.Areas().Places)
	}
	// A new work starts where it was asked to, else in Unsorted with no
	// priority.
	s.placeNew("w-1", api.CreateWork{Priority: "now"})
	s.placeNew("w-3", api.CreateWork{})
	s.placeLike("w-3", "w-1")
	if p := s.Areas().Places; p["w-1"].Priority != "now" || p["w-3"].Priority != "now" {
		t.Fatalf("new works at %+v", p)
	}
	if _, err := s.DeleteArea(area); err != nil {
		t.Fatal(err)
	}
	for id, p := range s.Areas().Places {
		if p.Area != "" {
			t.Fatalf("%s stayed in a deleted area", id)
		}
	}
	if a := s.Areas(); len(a.Areas) != 0 {
		t.Fatalf("areas = %+v", a.Areas)
	}
}
