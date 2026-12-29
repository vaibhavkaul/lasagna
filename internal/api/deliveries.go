package api

// Delivery is one message Lasagna sends a work's agent on its own: a
// Before round's findings, a plan round's concerns, a pair's note, a
// workflow's words, an attachment's note. It goes in when the agent is at
// its prompt, and counts as delivered only once the agent's transcript
// shows a user turn with it. The user's own composer sends are not
// deliveries, except one to a machine that woke for it (DeliveryMessage).
type Delivery struct {
	ID   string `json:"id"`
	Work string `json:"work"`
	Text string `json:"text"`
	// Source is what sent it (DeliveryBefore, DeliveryPair, ...), and Refs
	// the cards it was sent for: workflow runs (wr-), takes (pr-) and pair
	// items (pi-).
	Source string   `json:"source"`
	Refs   []string `json:"refs,omitempty"`
	State  string   `json:"state"`
	// Attempts counts the times it was typed in (or tried to be); Error is
	// why the last one didn't take.
	Attempts  int    `json:"attempts"`
	Error     string `json:"error,omitempty"`
	Created   int64  `json:"created"`
	Updated   int64  `json:"updated,omitempty"`
	Delivered int64  `json:"delivered,omitempty"`
}

// States of a delivery.
const (
	DeliverySending   = "sending"   // waiting for the agent's prompt, or typed and waiting for its turn
	DeliveryDelivered = "delivered" // the agent's transcript shows it
	DeliveryFailed    = "failed"    // it didn't reach the agent; Error says why
)

// What sent a delivery.
const (
	DeliveryBefore     = "before"     // a Before round's findings, or its all-clear
	DeliveryPlan       = "plan"       // a plan round's concerns
	DeliveryTake       = "take"       // a take's findings, to fix
	DeliveryPair       = "pair"       // what a pair said
	DeliveryWorkflow   = "workflow"   // a workflow rule's words
	DeliveryAttachment = "attachment" // a new screenshot's note
	DeliveryApproval   = "approval"   // how an approval the agent stopped waiting on went
	DeliveryUnblocked  = "unblocked"  // the user unblocked a workshop task
	DeliveryProject    = "project"    // a project's agent, to one of its subtasks
	// DeliveryMessage is the person's own message, sent to a work on a
	// Lasagna machine that had to wake for it: it goes in once the agent
	// is back at its prompt, not onto whatever the screen shows first.
	DeliveryMessage = "message"
)

// DeliveryStatus is how a card's latest delivery went: on workflow runs
// (Before and plan rounds, tell cards), takes and pair items.
type DeliveryStatus struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
	Updated  int64  `json:"updated,omitempty"`
}

// Status is the delivery as a card carries it.
func (d Delivery) Status() *DeliveryStatus {
	return &DeliveryStatus{ID: d.ID, State: d.State, Error: d.Error, Attempts: d.Attempts, Updated: d.Updated}
}

// DeliveryList is GET /works/{id}/deliveries: the newest first.
type DeliveryList struct {
	Deliveries []Delivery `json:"deliveries"`
}
