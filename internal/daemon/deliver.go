package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Messages Lasagna sends an agent on its own (a Before round's findings, a
// pair's note, a workflow's words) are deliveries: kept in the store, typed
// in by one sender per work once the agent is at its prompt, and counted
// as delivered only when its transcript shows a user turn with the text.
// Typing from inside a hook handler loses the text: Claude Code takes no
// input until the hook returns.

// dlState is what the senders share: each work's sender, the last hook
// heard from each work, and the turn each sender waits to see.
type dlState struct {
	mu      sync.Mutex
	senders map[string]chan struct{}
	hooks   map[string]hookMark
	watch   map[string]*turnWatch
}

// hookMark is a work's last hook event and when its handler finished.
type hookMark struct {
	event string
	at    time.Time
}

// turnWatch is a sent text a sender waits to see as a user turn.
type turnWatch struct {
	key  string
	seen chan struct{}
	once sync.Once
}

var dlStates sync.Map // *Server -> *dlState

func (s *Server) dls() *dlState {
	v, _ := dlStates.LoadOrStore(s, &dlState{senders: map[string]chan struct{}{},
		hooks: map[string]hookMark{}, watch: map[string]*turnWatch{}})
	return v.(*dlState)
}

// How a delivery goes in: deliverSettle after the agent's Stop (its hook
// has returned and Claude Code is back at its prompt), up to deliverPrompt
// for the screen to show the empty prompt, up to deliverConfirm for the
// transcript to show the turn (read every deliverRead), and deliverBackoff
// between tries. A sender with nothing new to go on looks again every
// deliverRecheck.
var (
	deliverSettle  = 1500 * time.Millisecond
	deliverPrompt  = 10 * time.Second
	deliverConfirm = 15 * time.Second
	deliverRead    = time.Second
	deliverPoll    = 250 * time.Millisecond
	deliverRecheck = 2 * time.Second
	deliverHeld    = 2 * time.Minute
	deliverBackoff = []time.Duration{5 * time.Second, 15 * time.Second}
)

// deliverTries is how many times a delivery is typed in before it fails.
// One that can't be typed in yet, because the agent isn't at its prompt,
// waits instead; after deliverHeld its sender is told.
const deliverTries = 3

// The person's message to a work whose machine woke for it: its agent has
// up to messagePrompt to get back to its prompt (a resumed agent at
// Claude's login never does) before the message fails with Send again,
// and the answer to the send waits up to messageWait for how it went.
var (
	messagePrompt = 2 * time.Minute
	messageWait   = 150 * time.Second
	projectWait   = 5 * time.Second
)

// sendAsDelivery sends the person's message as a delivery and answers once
// it is delivered (204) or failed (409, with why), or 202 if it is still
// on its way after messageWait. A project's agent only waits projectWait:
// its message stays on its way until the task's agent can take it.
func (s *Server) sendAsDelivery(w http.ResponseWriter, id, text, source string) {
	wait := projectWait
	if source != api.DeliveryProject && source != api.DeliveryUnblocked {
		source, wait = api.DeliveryMessage, messageWait
	}
	d, err := s.deliver(id, text, source)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		cur, err := s.Store.Delivery(d.ID)
		if err == nil {
			switch cur.State {
			case api.DeliveryDelivered:
				s.chatNewsSoon(id)
				w.WriteHeader(http.StatusNoContent)
				return
			case api.DeliveryFailed:
				http.Error(w, "It didn't reach the agent: "+cur.Error, http.StatusConflict)
				return
			}
		}
		time.Sleep(deliverPoll)
	}
	writeJSON(w, http.StatusAccepted, d)
}

// tell sends a work's agent a message as a delivery, for the cards refs
// (runs, takes, pair items), and returns it.
func (s *Server) tell(id, msg, source string, refs ...string) api.Delivery {
	d, _ := s.deliver(id, msg, source, refs...)
	return d
}

// deliver records a delivery and wakes the work's sender.
func (s *Server) deliver(id, text, source string, refs ...string) (api.Delivery, error) {
	if strings.TrimSpace(text) == "" {
		return api.Delivery{}, badRequest("there's nothing to send")
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return api.Delivery{}, err
	}
	if terminalAgent(w.Agent) {
		return api.Delivery{}, badRequest("send messages directly in the native terminal")
	}
	now := time.Now().Unix()
	d, err := s.Store.AddDelivery(api.Delivery{Work: id, Text: text, Source: source, Refs: refs,
		State: api.DeliverySending, Created: now, Updated: now})
	if err != nil {
		return d, err
	}
	s.deliveryChanged(d)
	s.kickSender(id, true)
	return d, nil
}

// ResumeDeliveries starts a sender for each work with a delivery still
// sending when the daemon last stopped.
func (s *Server) ResumeDeliveries() {
	works, err := s.Store.SendingWorks()
	if err != nil {
		return
	}
	for _, id := range works {
		s.kickSender(id, true)
	}
}

// kickSender wakes a work's sender, or with start, starts one if none runs.
func (s *Server) kickSender(id string, start bool) {
	st := s.dls()
	st.mu.Lock()
	defer st.mu.Unlock()
	if ch := st.senders[id]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
		return
	}
	if !start {
		return
	}
	ch := make(chan struct{}, 1)
	st.senders[id] = ch
	go s.sendLoop(id, ch)
}

// heardHook records a work's hook once its handler is done, and wakes its
// sender: a Stop may have put the agent back at its prompt.
func (s *Server) heardHook(h api.Hook) {
	if h.Work == "" {
		return
	}
	st := s.dls()
	// Claude saying it still sits at its prompt leaves the Stop before it
	// standing.
	idle := false
	if h.Event == "Notification" {
		status, _ := StatusOf(h)
		idle = status == ""
	}
	if !idle {
		st.mu.Lock()
		st.hooks[h.Work] = hookMark{event: h.Event, at: time.Now()}
		st.mu.Unlock()
	}
	s.kickSender(h.Work, false)
	if h.Event == "Stop" {
		s.pairAutoKick(h.Work)
	}
}

// sendLoop sends a work's deliveries one at a time, oldest first, so two
// never interleave, and ends when none is left.
func (s *Server) sendLoop(id string, kick chan struct{}) {
	st := s.dls()
	for {
		d, ok, err := s.Store.NextDelivery(id)
		if err == nil && !ok {
			// Checked again under the lock, so a delivery added just now
			// either is seen here or starts a new sender.
			st.mu.Lock()
			d, ok, err = s.Store.NextDelivery(id)
			if err == nil && !ok {
				delete(st.senders, id)
				st.mu.Unlock()
				return
			}
			st.mu.Unlock()
		}
		if err != nil || !s.sendOne(d, kick) {
			st.mu.Lock()
			delete(st.senders, id)
			st.mu.Unlock()
			return
		}
	}
}

// sendOne takes one delivery to delivered or failed. It is false when the
// store can't be written, and the sender stops.
func (s *Server) sendOne(d api.Delivery, kick chan struct{}) bool {
	var until time.Time
	if d.Source == api.DeliveryMessage {
		until = time.Now().Add(messagePrompt)
	}
	var since time.Time // when it was first held back
	told := false
	for {
		w, why, err := s.waitTurn(d.Work, kick, until)
		if err != nil {
			return false
		}
		if why != "" {
			d.State, d.Error = api.DeliveryFailed, why
			return s.failed(d)
		}
		d.Attempts++
		d.Updated = time.Now().Unix()
		if !s.saveDelivery(d) {
			return false
		}
		err = s.tryDelivery(w, d)
		if held := (*notReady)(nil); errors.As(err, &held) && d.Source != api.DeliveryMessage {
			if since.IsZero() {
				since = time.Now()
			}
			d.Attempts--
			d.Error = err.Error()
			if !s.saveDelivery(d) {
				return false
			}
			if held.state == chat.ScreenDialog {
				s.stuck(w)
			} else if !told && held.state != chat.ScreenBusy && time.Since(since) > deliverHeld {
				told = true
				s.tellSender(d, "is waiting: "+d.Error)
			}
			time.Sleep(deliverRecheck)
			continue
		}
		d.Updated = time.Now().Unix()
		if err == nil {
			d.State, d.Error, d.Delivered = api.DeliveryDelivered, "", d.Updated
			return s.saveDelivery(d)
		}
		d.Error = err.Error()
		if d.Attempts >= deliverTries {
			d.State = api.DeliveryFailed
			return s.failed(d)
		}
		if !s.saveDelivery(d) {
			return false
		}
		time.Sleep(deliverBackoff[min(d.Attempts-1, len(deliverBackoff)-1)])
	}
}

// notReady is a delivery that wasn't typed in: the agent wasn't at its
// prompt. state is where its screen was.
type notReady struct{ state string }

func (e *notReady) Error() string { return notAtPrompt(e.state) }

// failed keeps a failed delivery, and tells who sent it.
func (s *Server) failed(d api.Delivery) bool {
	if w, err := s.Store.Get(d.Work); err == nil && w.StatusDetail == api.StuckDetail {
		_ = s.setStatus(d.Work, api.StatusIdle, "")
	}
	ok := s.saveDelivery(d)
	s.tellSender(d, "didn't reach it: "+d.Error+". Send it again once that's sorted out, or tell the user")
	return ok
}

// tellSender tells a project's agent how its message to a subtask goes, so
// it doesn't count on it.
func (s *Server) tellSender(d api.Delivery, how string) {
	if d.Source != api.DeliveryProject {
		return
	}
	if p, key, ok := s.projectOf(d.Work); ok {
		start := []rune(strings.TrimPrefix(d.Text, fromLead(p)))
		s.tell(p.ID, fmt.Sprintf("Your message to %s (\"%s…\") %s.", stepName(p, key), string(start[:min(len(start), 80)]), how), api.DeliveryUnblocked)
	}
}

// stuck marks a work whose agent sits at a pop-up while a message waits
// for it, and tells its project's agent once.
func (s *Server) stuck(w api.Work) {
	if w.StatusDetail == api.StuckDetail || s.setStatus(w.ID, api.StatusNeedsInput, api.StuckDetail) != nil {
		return
	}
	s.tellStuck(w.ID)
}

func (s *Server) tellStuck(id string) {
	if p, key, ok := s.projectOf(id); ok {
		who := "The agent of " + key
		if memberOf(p, key).Name != "" {
			who = stepName(p, key)
		}
		s.tell(p.ID, fmt.Sprintf("%s is stuck on a pop-up in its terminal, so messages to it wait until the user closes it. Tell the user.", who), api.DeliveryUnblocked)
	}
}

func (s *Server) saveDelivery(d api.Delivery) bool {
	if err := s.Store.UpdateDelivery(d); err != nil {
		return false
	}
	s.deliveryChanged(d)
	return true
}

// waitTurn waits until a work's agent has ended its turn, by its hooks,
// and returns the work; or says why the delivery can't go at all. A
// non-zero until is how long it waits for the turn. err is the store
// failing: the sender stops.
func (s *Server) waitTurn(id string, kick chan struct{}, until time.Time) (api.Work, string, error) {
	for {
		w, err := s.Store.Get(id)
		if errors.Is(err, store.ErrNotFound) {
			return w, "the task is gone", nil
		}
		if err != nil {
			return w, "", err
		}
		if w.Status == api.StatusEnded || w.Status == api.StatusCompleted {
			return w, "the agent isn't running", nil
		}
		open, left := s.turnOpen(w)
		if open {
			return w, "", nil
		}
		if !until.IsZero() && time.Now().After(until) {
			if w.Status == api.StatusStarting {
				return w, "the agent never got to its prompt (is Claude signed in there?)", nil
			}
			return w, "the agent never got back to its prompt", nil
		}
		wait := deliverRecheck
		if left > 0 && left < wait {
			wait = left
		}
		select {
		case <-kick:
		case <-time.After(wait):
		}
	}
}

// turnOpen says whether a work's agent has ended its turn: its last hook
// was a Stop (or left it idle) at least deliverSettle ago. With no hook
// heard since the daemon started, the status it kept says. left is how
// long until the settle is over.
func (s *Server) turnOpen(w api.Work) (open bool, left time.Duration) {
	st := s.dls()
	st.mu.Lock()
	m, heard := st.hooks[w.ID]
	st.mu.Unlock()
	if !heard {
		switch w.Status {
		case api.StatusIdle, api.StatusRunning, api.StatusNeedsInput:
			return true, 0
		}
		return false, 0
	}
	if left := deliverSettle - time.Since(m.at); left > 0 {
		return false, left
	}
	return m.event == "Stop" || m.event == "StopFailure" || w.StatusDetail == api.StuckDetail || w.Status == api.StatusIdle || w.Status == api.StatusRunning, 0
}

// tryDelivery types a delivery in once the screen shows the empty prompt,
// and waits for its turn in the transcript.
func (s *Server) tryDelivery(w api.Work, d api.Delivery) error {
	text, told := d.Text, func() {}
	if d.Source != api.DeliveryMessage && !strings.HasPrefix(d.Text, "/") {
		var news string
		news, told = s.teamNews(w.ID)
		text += news
	}
	plain := w.Status == api.StatusRunning // not Claude Code: no prompt to see, no transcript to read
	deadline := time.Now().Add(deliverPrompt)
	for {
		state := s.promptState(w)
		if state == chat.ScreenPrompt || (plain && state == chat.ScreenNone) {
			break
		}
		if time.Now().After(deadline) {
			return &notReady{state}
		}
		time.Sleep(deliverPoll)
	}
	if plain {
		err := s.sendText(w, text)
		if err == nil {
			told()
		}
		return err
	}
	// Read what the transcript has now, so only a turn after this counts.
	s.chatNews(w.ID)
	watch := s.watchTurn(w.ID, d.Text)
	defer s.unwatchTurn(w.ID, watch)
	if err := s.sendText(w, text); err != nil {
		return fmt.Errorf("it couldn't be typed in: %v", err)
	}
	deadline = time.Now().Add(deliverConfirm)
	for {
		select {
		case <-watch.seen:
			told()
			return nil
		case <-time.After(deliverRead):
		}
		s.chatNews(w.ID)
		if time.Now().After(deadline) {
			select {
			case <-watch.seen:
				told()
				return nil
			default:
			}
			return errors.New("it was typed in, but no turn with it appeared")
		}
	}
}

// notAtPrompt says why a delivery didn't go in, from where the screen was.
func notAtPrompt(state string) string {
	switch state {
	case chat.ScreenDialog:
		return "the agent showed a dialog, not its prompt"
	case chat.ScreenTyped:
		return "the agent's input box held other text"
	case chat.ScreenBusy:
		return "the agent was still working"
	}
	return "the agent never showed its prompt"
}

// promptState reads where a work's agent pane is (chat.ScreenPrompt and
// the others).
//
// An optional offer in the way is turned down: a message waits for it.
func (s *Server) promptState(w api.Work) string {
	if s.Screen != nil {
		lines, err := s.Screen(w)
		if err != nil {
			return chat.ScreenNone
		}
		if chat.ShowsOffer(lines) && s.Dismiss != nil {
			s.Dismiss(w)
		}
		return chat.PromptState(lines)
	}
	pane, err := s.agentPane(w)
	if err != nil {
		return chat.ScreenNone
	}
	f, err := s.capture(pane)
	if err != nil {
		return chat.ScreenNone
	}
	if chat.ShowsOffer(f.Text) {
		s.leaveMode(pane)
		_, _ = s.Tmux.Run("send-keys", "-t", pane, "Escape")
		// Time to close: a second Esc would mean something at the prompt.
		time.Sleep(time.Second)
		return chat.ScreenDialog
	}
	return chat.PromptState(f.Text)
}

// sendText types text into a work's agent as one paste and submits it:
// copy mode left first, a long paste's Enter pressed again if it was lost.
func (s *Server) sendText(w api.Work, text string) error {
	if s.TypeInto != nil {
		return s.TypeInto(w, text)
	}
	pane, err := s.agentPane(w)
	if err != nil {
		return err
	}
	return s.paste(pane, text, true)
}

// turnKey is what a user turn must hold to be a delivery's: the start of
// its text, in lower case with its spaces and line breaks evened out.
func turnKey(text string) string {
	k := []rune(normalText(text))
	return string(k[:min(len(k), 60)])
}

func normalText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func (s *Server) watchTurn(id, text string) *turnWatch {
	wt := &turnWatch{key: turnKey(text), seen: make(chan struct{})}
	st := s.dls()
	st.mu.Lock()
	st.watch[id] = wt
	st.mu.Unlock()
	return wt
}

func (s *Server) unwatchTurn(id string, wt *turnWatch) {
	st := s.dls()
	st.mu.Lock()
	if st.watch[id] == wt {
		delete(st.watch, id)
	}
	st.mu.Unlock()
}

// sawTurns checks a work's newly read chat items for the turn its sender
// waits for. readChat calls it with every item it made or changed.
func (s *Server) sawTurns(id string, items []api.ChatItem) {
	st := s.dls()
	st.mu.Lock()
	wt := st.watch[id]
	st.mu.Unlock()
	if wt == nil {
		return
	}
	for _, it := range items {
		if it.Kind == api.ChatUser && wt.key != "" && strings.Contains(normalText(it.Text), wt.key) {
			wt.once.Do(func() { close(wt.seen) })
			return
		}
	}
}

// deliveryChanged tells the clients a delivery and the cards it was sent
// for, as they are now.
func (s *Server) deliveryChanged(d api.Delivery) {
	s.emit(api.Event{Type: "delivery", ID: d.Work, Delivery: &d})
	for _, ref := range d.Refs {
		switch {
		case strings.HasPrefix(ref, "wr-"):
			if run, err := s.Store.Run(ref); err == nil {
				s.runChanged(run)
			}
		case strings.HasPrefix(ref, "pr-"):
			if p, err := s.Store.PreReview(ref); err == nil {
				s.preChanged(p)
			}
		case strings.HasPrefix(ref, "pi-"):
			if it, err := s.Store.PairItem(ref); err == nil {
				s.pairItemChanged(it)
			}
		}
	}
}

// deliveryOf is the latest delivery sent for a card, or nil.
func (s *Server) deliveryOf(ref string) *api.DeliveryStatus {
	if s.Store == nil || ref == "" {
		return nil
	}
	d, ok, err := s.Store.LatestDelivery(ref)
	if err != nil || !ok {
		return nil
	}
	return d.Status()
}

// ---- Send again ----

// errNoResend means a card has nothing Lasagna can send again.
var errNoResend = badRequest("Lasagna can't tell what this sent, so it can't send it again")

// Resend sends again what a delivery, or a card (wr-, pr-, pi-), sent: the
// same text, as a new delivery for the same cards. A card from before
// deliveries were kept has its message made again from what it holds.
func (s *Server) Resend(workID, ref string) (api.Delivery, error) {
	if !strings.HasPrefix(ref, "dl-") {
		if d, ok, err := s.Store.LatestDelivery(ref); err != nil {
			return api.Delivery{}, err
		} else if ok {
			ref = d.ID
		}
	}
	if strings.HasPrefix(ref, "dl-") {
		d, err := s.Store.Delivery(ref)
		if err != nil || d.Work != workID {
			return d, store.ErrNoDelivery
		}
		if d.State == api.DeliverySending {
			return d, nil // on its way already
		}
		return s.deliver(workID, d.Text, d.Source, d.Refs...)
	}
	text, source, refs, err := s.rebuild(workID, ref)
	if err != nil {
		return api.Delivery{}, err
	}
	return s.deliver(workID, text, source, refs...)
}

// rebuild makes again the message a card sent before deliveries were kept.
func (s *Server) rebuild(workID, ref string) (text, source string, refs []string, err error) {
	switch {
	case strings.HasPrefix(ref, "wr-"):
		run, err := s.Store.Run(ref)
		if err != nil || run.Work != workID {
			return "", "", nil, store.ErrNoRun
		}
		switch {
		case run.Before != nil:
			return s.rebuildBefore(run)
		case run.Planning != nil:
			text, err := s.rebuildPlan(run)
			return text, api.DeliveryPlan, []string{run.ID}, err
		}
		if text := toldText(run.Did); text != "" {
			return text, api.DeliveryWorkflow, []string{run.ID}, nil
		}
		return "", "", nil, errNoResend
	case strings.HasPrefix(ref, "pr-"):
		p, err := s.Store.PreReview(ref)
		if err != nil || p.Work != workID {
			return "", "", nil, store.ErrNoPreReview
		}
		picked := teammates.Picked(p.Findings, p.Fixed)
		if len(picked) == 0 {
			return "", "", nil, errNoResend
		}
		return teammates.FixMessage(s.teammateOr(p.Login), p.Stage, picked), api.DeliveryTake, []string{p.ID}, nil
	case strings.HasPrefix(ref, "pi-"):
		it, err := s.Store.PairItem(ref)
		if err != nil || it.Work != workID {
			return "", "", nil, store.ErrNoPairItem
		}
		if it.Say == "" {
			return "", "", nil, errNoResend
		}
		return teammates.PairMessage(s.teammateOr(it.Login), it), api.DeliveryPair, []string{it.ID}, nil
	}
	return "", "", nil, store.ErrNoDelivery
}

// rebuildBefore is a Before round's message: the takes' findings, the
// all-clear, or that the takes didn't finish.
func (s *Server) rebuildBefore(run api.WorkflowRun) (string, string, []string, error) {
	b := run.Before
	refs := []string{run.ID}
	var results []workflows.TakeResult
	var clear []string
	for _, t := range b.Takes {
		tm := s.teammateOr(t.Login)
		res := workflows.TakeResult{Teammate: tm, Failed: t.Error}
		if t.Error == "" && t.PreReview != "" {
			if p, err := s.Store.PreReview(t.PreReview); err == nil {
				res.Findings = p.Findings
				if len(p.Findings) > 0 {
					refs = append(refs, p.ID)
				}
			}
		}
		if res.Failed == "" && len(res.Findings) == 0 {
			clear = append(clear, teammates.FirstName(tm))
		}
		results = append(results, res)
	}
	switch b.Phase {
	case api.BeforeSent, api.BeforeFixed:
		return workflows.FindingsMessage(b.Kind, results), api.DeliveryBefore, refs, nil
	case api.BeforeClear, api.BeforeDone:
		return workflows.ClearMessage(b.Kind, clear), api.DeliveryBefore, refs, nil
	case api.BeforeTimedOut:
		why := "the takes failed"
		if m := gaveUpWhy.FindStringSubmatch(run.Error); m != nil {
			why = m[1]
		}
		return workflows.GaveUpMessage(b.Kind, why), api.DeliveryBefore, refs, nil
	}
	return "", "", nil, badRequest("the round hasn't sent the agent anything yet")
}

// gaveUpWhy reads why the takes didn't finish from a round's error.
var gaveUpWhy = regexp.MustCompile(`^The takes didn't finish \((.+)\), so`)

// rebuildPlan is a plan round's message: a revise round's concerns, or the
// concerns sent after the plan was approved.
func (s *Server) rebuildPlan(run api.WorkflowRun) (string, error) {
	pr := run.Planning
	var results []workflows.TakeResult
	var clear []string
	var sent []workflows.PlanConcern
	flagged := false
	for _, t := range pr.Takes {
		tm := s.teammateOr(t.Login)
		results = append(results, workflows.TakeResult{Teammate: tm, Findings: t.Concerns, Failed: t.Error})
		switch {
		case t.State == api.PreReviewFailed:
		case len(t.Concerns) > 0:
			flagged = true
		default:
			clear = append(clear, teammates.FirstName(tm))
		}
		for _, id := range t.Sent {
			for _, c := range t.Concerns {
				if c.ID == id {
					sent = append(sent, workflows.PlanConcern{Teammate: tm, Finding: c})
				}
			}
		}
	}
	if pr.Mode == api.OutcomeRevise {
		switch {
		case flagged:
			return workflows.PlanReviseMessage(results), nil
		case len(clear) > 0:
			return workflows.PlanClearMessage(clear), nil
		}
		return workflows.PlanGaveUpMessage("the takes failed"), nil
	}
	if len(sent) == 0 {
		return "", errNoResend
	}
	return workflows.AddressMessage(sent), nil
}

// toldText is what a workflow's "Told the agent" line said.
func toldText(did []string) string {
	for i := len(did) - 1; i >= 0; i-- {
		if m := toldLine.FindStringSubmatch(did[i]); m != nil {
			if t, err := strconv.Unquote(m[1]); err == nil {
				return t
			}
		}
		if m := movedLine.FindStringSubmatch(did[i]); m != nil {
			return fmt.Sprintf("Move %s to %s with your Jira tools.", m[1], m[2])
		}
	}
	return ""
}

var (
	toldLine  = regexp.MustCompile(`^Told the agent: (".*")(?: \(once it's free\))?$`)
	movedLine = regexp.MustCompile(`^Asked the agent to move (\S+) to (.+?)(?: \(once it's free\))?$`)
)

// ---- HTTP ----

func (s *Server) deliveryRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /works/{id}/deliveries", guard(s.remoteOr(answerRaw, s.deliveriesHandler)))
	mux.HandleFunc("POST /works/{id}/deliveries/{did}/resend", guard(s.remoteOr(answerRaw, s.resendHandler)))
}

// deliveriesHandler is GET /works/{id}/deliveries?limit=50: the work's
// latest deliveries, newest first.
func (s *Server) deliveriesHandler(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.Get(id); err != nil {
		reply(w, 0, nil, err)
		return
	}
	limit := 50
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 500)
	}
	list, err := s.Store.Deliveries(id, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, api.DeliveryList{Deliveries: list})
}

// resendHandler is POST /works/{id}/deliveries/{did}/resend: did is a
// delivery's id, or a card's (wr-, pr-, pi-) whose message is sent again.
func (s *Server) resendHandler(w http.ResponseWriter, r *http.Request) {
	d, err := s.Resend(r.PathValue("id"), r.PathValue("did"))
	switch {
	case errors.Is(err, store.ErrNoDelivery), errors.Is(err, store.ErrNoRun), errors.Is(err, store.ErrNoPreReview),
		errors.Is(err, store.ErrNoPairItem), errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		writeJSON(w, http.StatusOK, d)
	}
}
