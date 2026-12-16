package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// Pairing: one teammate, simulated from their profile, watches a work and
// chimes in at natural moments: when a plan forms, as code lands (once a
// burst of edits settles, or after enough lines), before a commit or PR
// (only a comment: nothing is held), and when the agent looks stuck (the
// same call failing twice). Each chime-in is one small headless Claude
// call, at most one per pairEvery per work, skipped when nothing new
// happened. The user, and the agent through ask_teammate, can ask them
// things too.
//
// v1 runs only for this machine's works, where the teammates are: a
// joined machine's work can't have a pair yet.

// Timings, which tests shorten.
var (
	// pairQuiet is how long edits must settle before a chime-in on code.
	pairQuiet = 60 * time.Second
	// pairEvery is the least time between two chime-ins on one work.
	pairEvery = 3 * time.Minute
	// pairAskTimeout bounds one answer.
	pairAskTimeout = 2 * time.Minute
	// pairAutoWait gathers what auto-send takes into one message: what
	// comes within it of the last item goes together.
	pairAutoWait = 3 * time.Second
)

// pairLines is how many edited lines bring a chime-in on code without
// waiting for the edits to settle.
const pairLines = 120

// pairWatch is what the daemon keeps in memory about one paired work.
type pairWatch struct {
	timer *time.Timer
	// pending is the trigger waiting to run, and what its detail; gen
	// counts the pokes, so one that comes while a chime-in runs is kept.
	pending, what string
	gen           int
	// lines are the lines edited since the last chime-in.
	lines int
	// coded says the agent has edited code since pairing began.
	coded bool
	// last is when the last chime-in ran; running says one runs now.
	last    time.Time
	running bool
	// diff is each file's diff text when the pair last looked; chat the
	// id of the last chat item they read; plan the last plan reviewed.
	diff map[string]string
	chat string
	plan string
	// fails counts each failing call (tool and input) and seen the calls
	// counted, by id.
	fails map[string]int
	seen  map[string]bool
}

type pairState struct {
	mu sync.Mutex
	// paired is each paired work's login, read from the store once, and
	// auto when auto-send was turned on for the works it is on for.
	paired map[string]string
	auto   map[string]int64
	loaded bool
	works  map[string]*pairWatch
	// autoTimers are the works' auto-send waits.
	autoTimers map[string]*time.Timer
	// sending keeps two batches of one work from taking the same items.
	sending sync.Mutex
}

var pairStates sync.Map // *Server -> *pairState

func (s *Server) pair() *pairState {
	v, _ := pairStates.LoadOrStore(s, &pairState{paired: map[string]string{}, auto: map[string]int64{},
		works: map[string]*pairWatch{}, autoTimers: map[string]*time.Timer{}})
	p := v.(*pairState)
	p.mu.Lock()
	if !p.loaded {
		p.loaded = true
		if m, err := s.Store.Pairings(); err == nil {
			p.paired = m
		}
		if m, err := s.Store.PairAutoSends(); err == nil {
			p.auto = m
		}
	}
	p.mu.Unlock()
	return p
}

// pairOf is the login pairing on a work, or "".
func (s *Server) pairOf(id string) string {
	p := s.pair()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paired[id]
}

func (p *pairState) watchLocked(id string) *pairWatch {
	w := p.works[id]
	if w == nil {
		w = &pairWatch{diff: map[string]string{}, fails: map[string]int{}, seen: map[string]bool{}}
		p.works[id] = w
	}
	return w
}

// Errors pairing answers with.
var (
	errPairHere = errors.New("pairing runs on this Mac only for now: a joined machine's works can't have a pair yet")
	errNoPair   = errors.New("no review profile is pairing on this work, so there's none to ask; the user can pick one with Pair with in the work's menu")
)

// pairDecorate puts the work's pair on it, for the sidebar and the menus.
func (s *Server) pairDecorate(w *api.Work) {
	if isRemote(w.ID) || w.Status == api.StatusCompleted {
		return
	}
	login := s.pairOf(w.ID)
	if login == "" {
		return
	}
	_, c, _, _, _ := s.Store.Pairing(w.ID)
	wp := &api.WorkPair{Login: login, Chattiness: c}
	if f, err := teammates.Load(s.tmDir(), login); err == nil {
		wp.Login, wp.Name = f.Profile.Login, f.Profile.Name
	}
	_, err := os.Stat(teammates.AvatarPath(s.tmDir(), login))
	wp.Avatar = err == nil
	w.Pair = wp
}

// pairable is why a work can't have a pair, or nil.
func (s *Server) pairable(id string) (api.Work, error) {
	if isRemote(id) || s.config().Remote.Main != "" {
		return api.Work{}, errPairHere
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return w, err
	}
	if w.Status == api.StatusCompleted {
		return w, errors.New("that work is completed")
	}
	return w, nil
}

// pairMate is a teammate who can pair: one with a built profile.
func (s *Server) pairMate(login string) (api.Teammate, error) {
	t, err := s.teammate(teammates.CleanLogin(login))
	if err != nil {
		return t, err
	}
	if len(t.Asks)+len(t.Style)+len(t.Blocks) == 0 {
		return t, errNoProfile
	}
	return t, nil
}

// Pairing is a work's pair and the items its tab shows.
func (s *Server) Pairing(id string) (api.Pairing, error) {
	out := api.Pairing{Work: id, Items: []api.PairItem{}}
	if isRemote(id) || s.config().Remote.Main != "" {
		out.Why = errPairHere.Error()
		return out, nil
	}
	login, c, started, ok, err := s.Store.Pairing(id)
	if err != nil || !ok {
		return out, err
	}
	out.Login, out.Chattiness, out.Started = login, c, started
	if f, err := teammates.Load(s.tmDir(), login); err == nil {
		out.Login, out.Name = f.Profile.Login, f.Profile.Name
	}
	_, statErr := os.Stat(teammates.AvatarPath(s.tmDir(), login))
	out.Avatar = statErr == nil
	p := s.pair()
	p.mu.Lock()
	since := p.auto[id]
	p.mu.Unlock()
	out.AutoSend = since > 0
	items, err := s.Store.PairItems(id)
	if err != nil {
		return out, err
	}
	for _, it := range items {
		if strings.EqualFold(it.Login, login) && api.PairVisible(it, c) {
			it.Delivery = s.deliveryOf(it.ID)
			it.Queued = since > 0 && it.At >= since && api.PairSendable(it)
			out.Items = append(out.Items, it)
		}
	}
	p.mu.Lock()
	if pw := p.works[id]; pw != nil && pw.running {
		out.Watching = pw.pending
		if out.Watching == "" {
			out.Watching = "work"
		}
	}
	p.mu.Unlock()
	return out, nil
}

// pairChanged tells the clients a work's pairing as it is now.
func (s *Server) pairChanged(id string) {
	pr, err := s.Pairing(id)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.broadcast(api.Event{Type: "pair", ID: id, Pair: &pr})
	s.mu.Unlock()
}

// StartPair starts a teammate pairing on a work, or changes how chatty the
// pair is.
func (s *Server) StartPair(id string, req api.StartPair) (api.Pairing, error) {
	w, err := s.pairable(id)
	if err != nil {
		return api.Pairing{}, err
	}
	c, ok := api.CleanChattiness(req.Chattiness)
	if !ok {
		return api.Pairing{}, fmt.Errorf("%q isn't a chattiness: quiet, normal or chatty", req.Chattiness)
	}
	t, err := s.pairMate(req.Login)
	if err != nil {
		return api.Pairing{}, err
	}
	if err := s.setPair(w, t, c); err != nil {
		return api.Pairing{}, err
	}
	if req.AutoSend != nil {
		if err := s.setAutoSend(id, *req.AutoSend); err != nil {
			return api.Pairing{}, err
		}
	}
	s.publish("updated", w)
	s.pairChanged(id)
	return s.Pairing(id)
}

// setPair records a work's pair and tells its agent through CLAUDE.md. A
// new pair starts watching afresh.
func (s *Server) setPair(w api.Work, t api.Teammate, chattiness string) error {
	was := s.pairOf(w.ID)
	if chattiness == "" {
		chattiness = api.PairNormal
	}
	if err := s.Store.SetPairing(w.ID, strings.ToLower(t.Login), chattiness, time.Now().Unix()); err != nil {
		return err
	}
	p := s.pair()
	p.mu.Lock()
	p.paired[w.ID] = strings.ToLower(t.Login)
	if !strings.EqualFold(was, t.Login) {
		if pw := p.works[w.ID]; pw != nil && pw.timer != nil {
			pw.timer.Stop()
		}
		delete(p.works, w.ID)
	}
	p.mu.Unlock()
	putNote(w, work.PairNote, teammates.PairNote(t))
	return nil
}

// EndPair takes the pair off a work. Their thread stays.
func (s *Server) EndPair(id string) (api.Pairing, error) {
	w, err := s.pairable(id)
	if err != nil {
		return api.Pairing{}, err
	}
	if err := s.Store.EndPairing(id); err != nil {
		return api.Pairing{}, err
	}
	p := s.pair()
	p.mu.Lock()
	delete(p.paired, id)
	delete(p.auto, id)
	if pw := p.works[id]; pw != nil && pw.timer != nil {
		pw.timer.Stop()
	}
	delete(p.works, id)
	if t := p.autoTimers[id]; t != nil {
		t.Stop()
		delete(p.autoTimers, id)
	}
	p.mu.Unlock()
	putNote(w, work.PairNote, "")
	s.publish("updated", w)
	s.pairChanged(id)
	return s.Pairing(id)
}

// putNote writes one of a work's CLAUDE.md notes into its folder, and
// CLAUDE.md, when it changed; empty removes it.
func putNote(w api.Work, name, md string) {
	if w.Status == api.StatusCompleted || w.Folder == "" {
		return
	}
	path := filepath.Join(w.Folder, name)
	old, _ := os.ReadFile(path)
	if md == string(old) {
		return
	}
	if md == "" {
		_ = os.Remove(path)
	} else if err := os.WriteFile(path, []byte(md), 0o644); err != nil {
		return
	}
	_ = work.WriteClaudeMD(w)
}

// ---- watching ----

// triggerRank orders triggers: a waiting one gives way to a stronger.
func triggerRank(t string) int {
	switch t {
	case api.PairOnPR:
		return 5
	case api.PairOnCommit:
		return 4
	case api.PairOnStuck:
		return 3
	case api.PairOnPlan:
		return 2
	case api.PairOnCode:
		return 1
	}
	return 0
}

// pairPoke tells a paired work's pair that something happened. Code waits
// for the edits to settle (or enough lines); the rest goes at once. Either
// way at most one chime-in runs per pairEvery.
func (s *Server) pairPoke(id, trigger, what string, lines int) {
	p := s.pair()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paired[id] == "" {
		return
	}
	pw := p.watchLocked(id)
	pw.gen++
	if triggerRank(trigger) >= triggerRank(pw.pending) {
		pw.pending, pw.what = trigger, what
	}
	if trigger == api.PairOnCode {
		pw.lines += lines
		pw.coded = true
	}
	at := time.Now()
	if pw.pending == api.PairOnCode && pw.lines < pairLines {
		at = at.Add(pairQuiet)
	}
	if earliest := pw.last.Add(pairEvery); !pw.last.IsZero() && at.Before(earliest) {
		at = earliest
	}
	s.pairScheduleLocked(id, pw, at)
}

func (s *Server) pairScheduleLocked(id string, pw *pairWatch, at time.Time) {
	if pw.timer != nil {
		pw.timer.Stop()
	}
	pw.timer = time.AfterFunc(time.Until(at), func() { s.pairRun(id) })
}

// pairRun runs the chime-in waiting on a work.
func (s *Server) pairRun(id string) {
	p := s.pair()
	p.mu.Lock()
	login := p.paired[id]
	pw := p.works[id]
	if login == "" || pw == nil || pw.running || pw.pending == "" {
		p.mu.Unlock()
		return
	}
	trigger, what, gen := pw.pending, pw.what, pw.gen
	pw.running = true
	prevDiff, prevChat, prevPlan := pw.diff, pw.chat, pw.plan
	p.mu.Unlock()
	s.pairChanged(id)

	ran, diff, chat, plan := s.chimeIn(id, login, trigger, what, prevDiff, prevChat, prevPlan)

	p.mu.Lock()
	pw.running = false
	if ran {
		pw.last = time.Now()
		pw.diff, pw.chat, pw.plan = diff, chat, plan
	}
	if pw.gen == gen {
		pw.pending, pw.what, pw.lines = "", "", 0
	}
	if pw.pending != "" && p.paired[id] != "" {
		at := time.Now()
		if !pw.last.IsZero() && at.Before(pw.last.Add(pairEvery)) {
			at = pw.last.Add(pairEvery)
		}
		s.pairScheduleLocked(id, pw, at)
	}
	p.mu.Unlock()
	s.pairChanged(id)
}

// chimeIn reads what changed since the pair last looked and, when
// anything did, asks them about it. ran says Claude was asked; the rest is
// what they have now seen.
func (s *Server) chimeIn(id, login, trigger, what string, prevDiff map[string]string, prevChat, prevPlan string) (ran bool, diff map[string]string, chat, plan string) {
	diff, chat, plan = prevDiff, prevChat, prevPlan
	w, err := s.Store.Get(id)
	if err != nil || w.Status == api.StatusCompleted {
		return
	}
	t, err := s.pairMate(login)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pairAskTimeout)
	defer cancel()
	in := teammates.PairInput{Trigger: trigger, What: what}
	if d, err := s.workDiff(ctx, w); err == nil {
		in.Diff, in.Files, diff = teammates.PairDiff(d, prevDiff)
	}
	newChat := false
	if _, all, _, err := s.readChat(w); err == nil && len(all) > 0 {
		in.Chat = teammates.ChatText(all, 6)
		chat = all[len(all)-1].ID
		newChat = chat != prevChat
		if trigger == api.PairOnPlan && in.What == "" {
			in.What = teammates.PlanFrom(all)
		}
	}
	switch trigger {
	case api.PairOnPlan:
		plan = strings.TrimSpace(in.What)
		if plan == "" || plan == prevPlan {
			return false, prevDiff, prevChat, prevPlan
		}
		in.What = "The plan:\n" + plan
	case api.PairOnStuck:
	default:
		if in.Diff == "" && !newChat {
			return false, prevDiff, prevChat, prevPlan
		}
	}
	if items, err := s.Store.PairItems(id); err == nil {
		for i := len(items) - 1; i >= 0 && len(in.Said) < 6; i-- {
			if items[i].Kind != api.PairAnswer && strings.EqualFold(items[i].Login, login) {
				in.Said = append(in.Said, items[i].Say)
			}
		}
	}
	found, err := teammates.ChimeIn(ctx, t, in)
	if err != nil {
		log.Printf("pairing: %s on %s: %v", login, id, err)
		return true, diff, chat, plan
	}
	now := time.Now().Unix()
	for _, it := range found {
		it.Work, it.At = id, now
		if _, err := s.Store.AddPairItem(it); err != nil {
			log.Printf("pairing: saving: %v", err)
		}
	}
	if len(found) > 0 {
		s.pairAutoKick(id)
	}
	return true, diff, chat, plan
}

// editedLines is about how many lines an edit call writes.
func editedLines(in map[string]any) int {
	count := func(v any) int {
		s, _ := v.(string)
		if s == "" {
			return 0
		}
		return strings.Count(s, "\n") + 1
	}
	n := count(in["new_string"]) + count(in["content"]) + count(in["new_source"])
	if edits, ok := in["edits"].([]any); ok {
		for _, e := range edits {
			if m, ok := e.(map[string]any); ok {
				n += count(m["new_string"])
			}
		}
	}
	return max(n, 1)
}

// pairHook follows a paired work's hooks for the moments its pair chimes
// in at. It never holds anything.
func (s *Server) pairHook(h api.Hook) {
	if h.Work == "" || s.pairOf(h.Work) == "" {
		return
	}
	tool, _ := h.Payload["tool_name"].(string)
	in, _ := h.Payload["tool_input"].(map[string]any)
	switch h.Event {
	case "PreToolUse":
		if tool == workflows.ExitPlanTool {
			plan, _ := in["plan"].(string)
			s.pairPoke(h.Work, api.PairOnPlan, plan, 0)
			return
		}
		at := workflows.Detect(tool, in)
		cmd, _ := in["command"].(string)
		switch at.Kind {
		case api.BeforeCommit:
			s.pairPoke(h.Work, api.PairOnCommit, "The agent runs: "+cmd, 0)
		case api.BeforePR:
			title, _ := in["title"].(string)
			if title != "" {
				cmd = "a PR titled " + title
			}
			s.pairPoke(h.Work, api.PairOnPR, "The agent opens "+cmd, 0)
		}
	case "PostToolUse":
		switch tool {
		case "Edit", "Write", "MultiEdit", "NotebookEdit":
			s.pairPoke(h.Work, api.PairOnCode, "", editedLines(in))
		}
	case "Stop":
		// A plan written in the chat, before any code.
		p := s.pair()
		p.mu.Lock()
		pw := p.watchLocked(h.Work)
		coded := pw.coded
		p.mu.Unlock()
		if !coded {
			s.pairPoke(h.Work, api.PairOnPlan, "", 0)
		}
	}
}

// pairChat looks at a paired work's new chat items for a call that failed
// the same way twice: the agent looks stuck.
func (s *Server) pairChat(id string, changed []api.ChatItem) {
	if s.pairOf(id) == "" {
		return
	}
	_, _, started, _, _ := s.Store.Pairing(id)
	p := s.pair()
	p.mu.Lock()
	pw := p.watchLocked(id)
	var stuck string
	for _, it := range changed {
		for _, c := range it.Calls {
			if c.OK || c.Running || c.ID == "" || pw.seen[c.ID] {
				continue
			}
			if at, err := time.Parse(time.RFC3339, c.At); err == nil && at.Unix() < started {
				continue
			}
			pw.seen[c.ID] = true
			key := c.Tool + "\x00" + c.Summary
			pw.fails[key]++
			if pw.fails[key] == 2 {
				stuck = fmt.Sprintf("%s failed twice the same way: %s", c.Tool, c.Summary)
			}
		}
	}
	p.mu.Unlock()
	if stuck != "" {
		s.pairPoke(id, api.PairOnStuck, stuck, 0)
	}
}

// ---- asking ----

func pairChatItem(it api.PairItem) api.ChatItem {
	q := it
	return api.ChatItem{ID: "pair-" + it.ID, Kind: api.ChatPair, At: time.Unix(it.At, 0).UTC().Format(time.RFC3339), Pair: &q}
}

// inChat says whether an item shows in the work's chat: a question from
// the composer or the agent.
func inChat(it api.PairItem) bool {
	return it.Kind == api.PairAnswer && (it.Via == api.AskComposer || it.Via == api.AskAgent)
}

// pairItemChanged tells the clients an item changed: in the tab, and in
// the chat when it shows there.
func (s *Server) pairItemChanged(it api.PairItem) {
	it.Delivery = s.deliveryOf(it.ID)
	if inChat(it) {
		s.mu.Lock()
		s.broadcast(api.Event{Type: "chat", ID: it.Work, Items: []api.ChatItem{pairChatItem(it)}})
		s.mu.Unlock()
	}
	if strings.EqualFold(s.pairOf(it.Work), it.Login) {
		s.pairChanged(it.Work)
	}
}

// withPairItems merges a work's questions from the composer and the agent
// into its chat, by time.
func (s *Server) withPairItems(id string, items []api.ChatItem) []api.ChatItem {
	all, err := s.Store.PairItems(id)
	if err != nil {
		return items
	}
	var extra []api.ChatItem
	for _, it := range all {
		if inChat(it) {
			it.Delivery = s.deliveryOf(it.ID)
			extra = append(extra, pairChatItem(it))
		}
	}
	if len(extra) == 0 {
		return items
	}
	out := make([]api.ChatItem, 0, len(items)+len(extra))
	k := 0
	for _, it := range items {
		for k < len(extra) && it.At != "" && extra[k].At < it.At {
			out = append(out, extra[k])
			k++
		}
		out = append(out, it)
	}
	return append(out, extra[k:]...)
}

// AskPair puts a question to a teammate: the pair, or (from the composer)
// anyone with a profile. The agent's question waits for the answer; the
// others come back thinking and fill in on events.
func (s *Server) AskPair(id string, req api.AskPair) (api.PairItem, error) {
	w, err := s.pairable(id)
	if err != nil {
		return api.PairItem{}, err
	}
	q := strings.TrimSpace(req.Question)
	if q == "" {
		return api.PairItem{}, errors.New("ask a question")
	}
	via := req.Via
	switch via {
	case api.AskTab, api.AskComposer, api.AskAgent:
	case "":
		via = api.AskTab
	default:
		return api.PairItem{}, fmt.Errorf("%q isn't who asks: tab, composer or agent", via)
	}
	login := teammates.CleanLogin(req.Login)
	if login == "" || via != api.AskComposer {
		if login = s.pairOf(id); login == "" {
			return api.PairItem{}, errNoPair
		}
	}
	t, err := s.pairMate(login)
	if err != nil {
		return api.PairItem{}, err
	}
	it, err := s.Store.AddPairItem(api.PairItem{Work: id, Login: t.Login, Name: t.Name, Kind: api.PairAnswer,
		At: time.Now().Unix(), Question: q, Via: via, State: api.PairThinking})
	if err != nil {
		return it, err
	}
	s.pairItemChanged(it)
	if via == api.AskAgent {
		return s.answer(w, t, it), nil
	}
	go s.answer(w, t, it)
	return it, nil
}

// askInput is the work as an answer reads it: its summary, diff and chat,
// and the thread's last answers.
func (s *Server) askInput(ctx context.Context, w api.Work, login string) teammates.AskInput {
	in := teammates.AskInput{About: "Summary: " + w.Summary}
	for _, t := range w.Tickets {
		in.About += fmt.Sprintf("\nTicket %s: %s", t.Key, t.Title)
	}
	if d, err := s.workDiff(ctx, w); err == nil {
		text, _ := teammates.DiffText(d)
		if r := []rune(text); len(r) > 12000 {
			text = string(r[:12000]) + "\n(the rest of the diff is left out)"
		}
		in.Diff = text
	}
	if _, all, _, err := s.readChat(w); err == nil {
		in.Chat = teammates.ChatText(all, 6)
	}
	if items, err := s.Store.PairItems(w.ID); err == nil {
		for i := len(items) - 1; i >= 0 && len(in.Earlier) < 3; i-- {
			it := items[i]
			if it.Kind == api.PairAnswer && it.State == "" && strings.EqualFold(it.Login, login) {
				in.Earlier = append([]api.PairItem{it}, in.Earlier...)
			}
		}
	}
	return in
}

// answer writes an answer into its item and tells the clients.
func (s *Server) answer(w api.Work, t api.Teammate, it api.PairItem) api.PairItem {
	ctx, cancel := context.WithTimeout(context.Background(), pairAskTimeout)
	defer cancel()
	in := s.askInput(ctx, w, t.Login)
	in.Question = it.Question
	say, evidence, err := teammates.Answer(ctx, t, in)
	if err != nil {
		it.State, it.Error = api.PairFailed, teammates.Friendly(err)
	} else {
		it.State, it.Say, it.Evidence = "", say, evidence
	}
	_ = s.Store.UpdatePairItem(it)
	s.pairItemChanged(it)
	return it
}

// pairItem is one of a work's items.
func (s *Server) pairItem(id, iid string) (api.PairItem, error) {
	it, err := s.Store.PairItem(iid)
	if err != nil || it.Work != id {
		return it, store.ErrNoPairItem
	}
	return it, nil
}

// SendPairItem tells the work's agent what the pair said.
func (s *Server) SendPairItem(id, iid string) (api.PairItem, error) {
	it, err := s.pairItem(id, iid)
	if err != nil {
		return it, err
	}
	if it.Say == "" {
		return it, errors.New("there's nothing to send yet")
	}
	if err := s.tellWork(id, teammates.PairMessage(s.teammateOr(it.Login), it), api.DeliveryPair, it.ID); err != nil {
		return it, err
	}
	it.Sent = true
	if err := s.Store.UpdatePairItem(it); err != nil {
		return it, err
	}
	s.pairItemChanged(it)
	return it, nil
}

// IgnorePairItem puts an item away.
func (s *Server) IgnorePairItem(id, iid string) (api.PairItem, error) {
	it, err := s.pairItem(id, iid)
	if err != nil {
		return it, err
	}
	it.Ignored = true
	if err := s.Store.UpdatePairItem(it); err != nil {
		return it, err
	}
	s.pairItemChanged(it)
	return it, nil
}

// WhyPairItem asks the pair why they said a chime-in; the answer, with
// the evidence from their profile, fills in under it.
func (s *Server) WhyPairItem(id, iid string) (api.PairItem, error) {
	it, err := s.pairItem(id, iid)
	if err != nil {
		return it, err
	}
	if it.Kind == api.PairAnswer {
		return it, errors.New("ask a follow-up instead")
	}
	if it.WhyState == api.PairThinking {
		return it, nil
	}
	w, err := s.pairable(id)
	if err != nil {
		return it, err
	}
	t, err := s.pairMate(it.Login)
	if err != nil {
		return it, err
	}
	it.WhyState = api.PairThinking
	if err := s.Store.UpdatePairItem(it); err != nil {
		return it, err
	}
	s.pairItemChanged(it)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pairAskTimeout)
		defer cancel()
		in := s.askInput(ctx, w, t.Login)
		in.Earlier = nil
		in.Question = "Why does the profile point to that? Say what's behind it, briefly."
		item := it
		in.Item = &item
		why, evidence, err := teammates.Answer(ctx, t, in)
		if latest, e := s.Store.PairItem(it.ID); e == nil {
			it = latest
		}
		if err != nil {
			it.WhyState = api.PairFailed
		} else {
			it.WhyState, it.Why, it.Evidence = "", why, evidence
		}
		_ = s.Store.UpdatePairItem(it)
		s.pairItemChanged(it)
	}()
	return it, nil
}

// ---- Send all and auto-send ----

// errNothingWaits means Send all found nothing to send.
var errNothingWaits = errors.New("no concern or question waits to be sent")

// SendAllPair sends the agent every concern and question of the pair's
// that isn't ignored or sent yet, as one checklist: one delivery, whose
// state each item shows.
func (s *Server) SendAllPair(id string) (api.Pairing, error) {
	if _, err := s.pairable(id); err != nil {
		return api.Pairing{}, err
	}
	n, err := s.sendPairBatch(id, 0)
	if err != nil {
		return api.Pairing{}, err
	}
	if n == 0 {
		return api.Pairing{}, errNothingWaits
	}
	return s.Pairing(id)
}

// sendPairBatch sends what Send all takes as one delivery, and marks it
// sent: everything, or with since, what was raised since then (auto-send's
// share). n is how many items went.
func (s *Server) sendPairBatch(id string, since int64) (n int, err error) {
	p := s.pair()
	p.sending.Lock()
	defer p.sending.Unlock()
	login, c, _, ok, err := s.Store.Pairing(id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errNoPair
	}
	items, err := s.Store.PairItems(id)
	if err != nil {
		return 0, err
	}
	var picked []api.PairItem
	var refs []string
	for _, it := range items {
		if !strings.EqualFold(it.Login, login) || !api.PairVisible(it, c) || it.At < since {
			continue
		}
		if api.PairSendable(it) && s.deliveryOf(it.ID) == nil {
			picked = append(picked, it)
			refs = append(refs, it.ID)
		}
	}
	if len(picked) == 0 {
		return 0, nil
	}
	if err := s.tellWork(id, teammates.PairChecklist(s.teammateOr(login), picked), api.DeliveryPair, refs...); err != nil {
		return 0, err
	}
	for _, it := range picked {
		it.Sent = true
		if err := s.Store.UpdatePairItem(it); err != nil {
			return 0, err
		}
	}
	s.pairChanged(id)
	return len(picked), nil
}

// SetPairAutoSend turns a pairing's auto-send on or off. Turned on, it
// takes what is raised from now on; what already waits goes by Send all.
func (s *Server) SetPairAutoSend(id string, on bool) (api.Pairing, error) {
	if _, err := s.pairable(id); err != nil {
		return api.Pairing{}, err
	}
	if s.pairOf(id) == "" {
		return api.Pairing{}, errNoPair
	}
	if err := s.setAutoSend(id, on); err != nil {
		return api.Pairing{}, err
	}
	s.pairChanged(id)
	return s.Pairing(id)
}

func (s *Server) setAutoSend(id string, on bool) error {
	p := s.pair()
	p.mu.Lock()
	since := p.auto[id]
	p.mu.Unlock()
	if on == (since > 0) {
		return nil
	}
	since = 0
	if on {
		since = time.Now().Unix()
	}
	if err := s.Store.SetPairAutoSend(id, since); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if on {
		p.auto[id] = since
		return nil
	}
	delete(p.auto, id)
	if t := p.autoTimers[id]; t != nil {
		t.Stop()
		delete(p.autoTimers, id)
	}
	return nil
}

// pairAutoKick tells a work's auto-send that there may be something to
// send: a new item, or the agent ending its turn. It waits pairAutoWait,
// so items that come together go together.
func (s *Server) pairAutoKick(id string) {
	p := s.pair()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.auto[id] == 0 || p.paired[id] == "" {
		return
	}
	s.pairAutoAfterLocked(p, id, pairAutoWait)
}

func (s *Server) pairAutoAfterLocked(p *pairState, id string, d time.Duration) {
	if t := p.autoTimers[id]; t != nil {
		t.Stop()
	}
	p.autoTimers[id] = time.AfterFunc(d, func() { s.pairAutoSend(id) })
}

// pairAutoSend sends what auto-send holds once the agent is at its prompt.
// While it works, the items wait, and its next Stop sends them together
// as one checklist.
func (s *Server) pairAutoSend(id string) {
	p := s.pair()
	p.mu.Lock()
	since := p.auto[id]
	p.mu.Unlock()
	if since == 0 {
		return
	}
	w, err := s.Store.Get(id)
	if err != nil || w.Status == api.StatusEnded || w.Status == api.StatusCompleted {
		return
	}
	if open, left := s.turnOpen(w); !open {
		if left > 0 {
			p.mu.Lock()
			s.pairAutoAfterLocked(p, id, left)
			p.mu.Unlock()
		}
		return
	}
	if _, err := s.sendPairBatch(id, since); err != nil {
		log.Printf("pairing: auto-send on %s: %v", id, err)
	}
}

// ---- HTTP ----

func (s *Server) pairRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	pairReply := func(w http.ResponseWriter, v any, err error) {
		if errors.Is(err, store.ErrNoPairItem) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if errors.Is(err, errNothingWaits) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		tmReply(w, http.StatusOK, v, err)
	}
	mux.HandleFunc("GET /works/{id}/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.Pairing(r.PathValue("id"))
		pairReply(w, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.StartPair
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := s.StartPair(r.PathValue("id"), req)
		pairReply(w, p, err)
	}))
	mux.HandleFunc("PATCH /works/{id}/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.PatchPair
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		id := r.PathValue("id")
		if req.AutoSend == nil {
			p, err := s.Pairing(id)
			pairReply(w, p, err)
			return
		}
		p, err := s.SetPairAutoSend(id, *req.AutoSend)
		pairReply(w, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/pair/send-all", guard(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.SendAllPair(r.PathValue("id"))
		pairReply(w, p, err)
	}))
	mux.HandleFunc("DELETE /works/{id}/pair", guard(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.EndPair(r.PathValue("id"))
		pairReply(w, p, err)
	}))
	mux.HandleFunc("POST /works/{id}/pair/ask", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.AskPair
		if err := decode(r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		it, err := s.AskPair(r.PathValue("id"), req)
		pairReply(w, it, err)
	}))
	for action, do := range map[string]func(string, string) (api.PairItem, error){
		"send": s.SendPairItem, "why": s.WhyPairItem, "ignore": s.IgnorePairItem,
	} {
		mux.HandleFunc("POST /works/{id}/pair/items/{iid}/"+action, guard(func(w http.ResponseWriter, r *http.Request) {
			it, err := do(r.PathValue("id"), r.PathValue("iid"))
			pairReply(w, it, err)
		}))
	}
}
