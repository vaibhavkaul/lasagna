package api

// Work areas: named, coloured groups of works in the app's sidebar. The
// main machine keeps them, and where each work is, for its own works and
// its joined machines' alike, so every client shows the same.

// AreaColors are the colours an area can have.
var AreaColors = []string{"#f0883e", "#4c8dff", "#3fb950", "#b083f0", "#f778ba", "#e3b341", "#39c5cf", "#8b8b90"}

// Area is one of the sidebar's areas.
type Area struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	Position  int    `json:"position"`
	Collapsed bool   `json:"collapsed,omitempty"`
}

// Place is where a work is: its area (empty is Unsorted), its position
// in it, and its priority (empty when it has none).
type Place struct {
	Area     string `json:"area,omitempty"`
	Position int    `json:"position,omitempty"`
	Priority string `json:"priority,omitempty"`
}

// Priorities a work can have, most urgent first.
const (
	PriorityNow   = "now"
	PriorityNext  = "next"
	PriorityLater = "later"
)

// Priorities is every priority, most urgent first.
var Priorities = []string{PriorityNow, PriorityNext, PriorityLater}

// SetPriority is PUT /works/{id}/priority: now, next, later, or empty to
// clear it.
type SetPriority struct {
	Priority string `json:"priority"`
}

// Areas is GET /areas, and an "areas" event: the areas in order, and the
// place of every work that has one.
type Areas struct {
	Areas  []Area           `json:"areas"`
	Places map[string]Place `json:"places"`
}

// NewArea is POST /areas. Work, when set, moves that work into the new
// area.
type NewArea struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Work  string `json:"work,omitempty"`
}

// EditArea is PATCH /areas/{id}: what's set changes.
type EditArea struct {
	Name      *string `json:"name,omitempty"`
	Color     *string `json:"color,omitempty"`
	Collapsed *bool   `json:"collapsed,omitempty"`
}

// AreaOrder is PUT /areas/order: every area's id, in the new order.
type AreaOrder struct {
	IDs []string `json:"ids"`
}

// PlaceWork is PUT /works/{id}/area: the area to put the work in (empty
// is Unsorted), before the work Before there, or last when it's empty.
type PlaceWork struct {
	Area   string `json:"area"`
	Before string `json:"before,omitempty"`
}
