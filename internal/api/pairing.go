package api

// Pairing: a teammate, simulated from their review profile, watches one
// work as it goes and chimes in (a concern, a question, a nice). The user
// and the agent can ask them things. It runs where the teammates are (this
// Mac); it never posts anywhere as the person.

// How much a pair says.
const (
	PairQuiet  = "quiet"  // only concerns they would hold a PR for
	PairNormal = "normal" // concerns and questions, no nits
	PairChatty = "chatty" // everything, nits and "nice" included
)

// Kinds of pair item. A chime-in is a concern, question or nice; the rest
// are questions put to the teammate and their answers.
const (
	PairConcern  = "concern"
	PairQuestion = "question"
	PairNice     = "nice"
	PairAnswer   = "answer"
)

// Who asked, on an answer.
const (
	AskTab      = "tab"      // the user, in the pair's tab
	AskComposer = "composer" // the user, with @Name in the main composer
	AskAgent    = "agent"    // the work's agent, with ask_teammate
)

// What made the pair chime in.
const (
	PairOnPlan   = "plan"
	PairOnCode   = "code"
	PairOnCommit = "commit"
	PairOnPR     = "pr"
	PairOnStuck  = "stuck"
)

// States of a pair item that waits on Claude.
const (
	PairThinking = "thinking"
	PairFailed   = "failed"
)

// WorkPair is who pairs on a work, on the work itself (the sidebar's
// avatar, the work menu).
type WorkPair struct {
	Login      string `json:"login"`
	Name       string `json:"name,omitempty"`
	Avatar     bool   `json:"avatar,omitempty"`
	Chattiness string `json:"chattiness"`
}

// Pairing is GET /works/{id}/pair: the pair, and the items the tab shows
// at its chattiness, oldest first. Login is empty when no one pairs.
type Pairing struct {
	Work       string `json:"work"`
	Login      string `json:"login,omitempty"`
	Name       string `json:"name,omitempty"`
	Avatar     bool   `json:"avatar,omitempty"`
	Chattiness string `json:"chattiness,omitempty"`
	Started    int64  `json:"started,omitempty"`
	// Watching is what the pair is reading now (a trigger), while a
	// chime-in runs.
	Watching string `json:"watching,omitempty"`
	// AutoSend says each new concern or question goes to the agent on its
	// own, batched into one checklist at the agent's next prompt.
	AutoSend bool       `json:"auto_send,omitempty"`
	Items    []PairItem `json:"items"`
	// Why is the reason the work can't have a pair (a joined machine's
	// work), when it can't.
	Why string `json:"why,omitempty"`
}

// PairItem is one thing in a pair's thread: something they chimed in with,
// or a question put to them and their answer.
type PairItem struct {
	ID    string `json:"id"`
	Work  string `json:"work"`
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind"`
	At    int64  `json:"at"`
	// Say is what they say: the chime-in, or the answer.
	Say string `json:"say,omitempty"`
	// File and Line are where in the diff a chime-in is about.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// From is the profile line it is based on, by id, and FromText its
	// words.
	From     string `json:"from,omitempty"`
	FromText string `json:"from_text,omitempty"`
	// Important marks a concern they'd hold a PR for; Nit a small thing.
	Important bool `json:"important,omitempty"`
	Nit       bool `json:"nit,omitempty"`
	// Trigger is what made them chime in (plan, code, commit, pr, stuck).
	Trigger string `json:"trigger,omitempty"`
	// Question and Via are an answer's question and who asked it.
	Question string `json:"question,omitempty"`
	Via      string `json:"via,omitempty"`
	// State is thinking while the answer is being written, failed (with
	// Error) when it couldn't be.
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
	// Why is the answer to "Ask why", with the evidence it cites (links
	// from the profile), and WhyState its thinking or failed.
	Why      string   `json:"why,omitempty"`
	WhyState string   `json:"why_state,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	// Sent says it was sent to the agent; Ignored that the user put it
	// away.
	Sent    bool `json:"sent,omitempty"`
	Ignored bool `json:"ignored,omitempty"`
	// Delivery is how sending it went: not kept with the item, read from
	// the deliveries.
	Delivery *DeliveryStatus `json:"delivery,omitempty"`
	// Queued says auto-send will send it at the agent's next prompt: not
	// kept with the item.
	Queued bool `json:"queued,omitempty"`
}

// StartPair is POST /works/{id}/pair: whom, and how chatty (normal when
// empty). Posting again with the same login changes the chattiness.
type StartPair struct {
	Login      string `json:"login"`
	Chattiness string `json:"chattiness,omitempty"`
	// AutoSend, when given, turns auto-send on or off.
	AutoSend *bool `json:"auto_send,omitempty"`
}

// PatchPair is PATCH /works/{id}/pair: a setting of the pairing to change.
type PatchPair struct {
	AutoSend *bool `json:"auto_send,omitempty"`
}

// PairSendable says whether Send all, or auto-send, takes an item: a
// concern or question with words, not put away and not sent yet. Nice
// items are only ever sent one by one.
func PairSendable(it PairItem) bool {
	return (it.Kind == PairConcern || it.Kind == PairQuestion) && it.Say != "" && !it.Ignored && !it.Sent && it.Delivery == nil
}

// AskPair is POST /works/{id}/pair/ask: a question for a teammate, the
// pair when Login is empty. Via says who asks (tab, composer or agent).
// The agent's question waits for the answer; the others answer at once
// with the item thinking, and it fills in on a "pair" event.
type AskPair struct {
	Login    string `json:"login,omitempty"`
	Question string `json:"question"`
	Via      string `json:"via,omitempty"`
}

// ChatPair is a chat item synthesized from a question asked from the
// composer or by the agent, and its answer.
const ChatPair = "pair"

// PairVisible says whether the tab shows an item at a chattiness. Answers
// always show; ignored items never do.
func PairVisible(it PairItem, chattiness string) bool {
	if it.Ignored {
		return false
	}
	switch it.Kind {
	case PairConcern, PairQuestion, PairNice:
	default:
		return true
	}
	switch chattiness {
	case PairQuiet:
		return it.Kind == PairConcern && it.Important
	case PairChatty:
		return true
	}
	return it.Kind != PairNice && !it.Nit
}

// CleanChattiness is a known chattiness, normal by default.
func CleanChattiness(c string) (string, bool) {
	switch c {
	case PairQuiet, PairChatty:
		return c, true
	case PairNormal, "":
		return PairNormal, true
	}
	return "", false
}
