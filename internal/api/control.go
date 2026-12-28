package api

// ControlLaunchHeader binds a Unix-socket step to the current agent launch.
const ControlLaunchHeader = "X-Lasagna-Agent-Launch"

// ControlOpen identifies the local Mac app's selected browser preview.
type ControlOpen struct {
	Target string `json:"target"`
	Kind   string `json:"kind"` // Must be "browser".
}

type ControlGrant struct {
	Grant string `json:"grant"`
}

// ControlAction is one requested action in the Mac app's selected browser preview.
type ControlAction struct {
	Action string  `json:"action" jsonschema:"observe, click, type, or scroll"`
	X      *int    `json:"x,omitempty" jsonschema:"horizontal viewport coordinate for click or type, or optional scroll anchor"`
	Y      *int    `json:"y,omitempty" jsonschema:"vertical viewport coordinate for click or type, or optional scroll anchor"`
	Text   *string `json:"text,omitempty" jsonschema:"with type, the plain replacement text for the field at x and y"`
	Delta  *int    `json:"delta,omitempty" jsonschema:"with scroll, vertical pixels to scroll (positive down, negative up)"`
}

type ControlStep struct {
	ID string `json:"id"`
	ControlAction
}

type ControlPoll struct {
	Step *ControlStep `json:"step,omitempty"`
}

type ControlTarget struct {
	Label string `json:"label"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
}

// ControlView is the text and coordinates of a result, separate from its image.
type ControlView struct {
	Message string          `json:"message"`
	Width   int             `json:"width,omitempty"`
	Height  int             `json:"height,omitempty"`
	Targets []ControlTarget `json:"targets,omitempty"`
}

type ControlObservation struct {
	ControlView
	Screenshot []byte `json:"screenshot,omitempty"`
}

type ControlResult struct {
	ControlGrant
	ID string `json:"id"`
	ControlObservation
}
