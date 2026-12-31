package daemon

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

// A work's chat is its agent's transcript read as chat items. The daemon
// reads each transcript as it grows, from where it left off, and tells the
// clients what is new on /events.

// chatLog is how far a work's transcript has been read.
type chatLog struct {
	panel  interactionState
	native *nativeLog
	mu     sync.Mutex
	path   string
	off    int64
	// rest is a line not yet ended when the file was last read.
	rest []byte
	p    *chat.Parser
	// agents reads the transcript's subagents.
	agents *chat.Agents
	// model is the model the agent last answered with.
	model string
}

// chatState is a server's chat logs by work id, and the dialogs last told
// to the clients.
type chatState struct {
	mu   sync.Mutex
	logs map[string]*chatLog
	// shown is the Seen of the prompt last broadcast for each work, and gen
	// counts each work's status changes, so a look for a prompt that was
	// overtaken stops.
	shown map[string]string
	gen   map[string]int
	// answering serializes answers to one work's dialogs.
	answering map[string]*sync.Mutex
	// working are the works whose transcript is read every chatPoll while
	// their agent works.
	working map[string]bool
}

var chatStates sync.Map // *Server -> *chatState

func (s *Server) chats() *chatState {
	v, _ := chatStates.LoadOrStore(s, &chatState{logs: map[string]*chatLog{}, shown: map[string]string{},
		gen: map[string]int{}, answering: map[string]*sync.Mutex{}, working: map[string]bool{}})
	return v.(*chatState)
}

func (s *Server) chatLog(id string) *chatLog {
	cs := s.chats()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	l := cs.logs[id]
	if l == nil {
		l = &chatLog{}
		cs.logs[id] = l
	}
	return l
}

// forgetChat drops what is kept about a work's chat, once it is completed
// or removed.
func (s *Server) forgetChat(id string) {
	cs := s.chats()
	cs.mu.Lock()
	delete(cs.logs, id)
	delete(cs.shown, id)
	delete(cs.gen, id)
	delete(cs.working, id)
	cs.mu.Unlock()
}

// transcriptOf is where a work's agent keeps its transcript: the path its
// hooks last gave, or for a work that hasn't said yet, the newest
// transcript Claude keeps for its folder.
func (s *Server) transcriptOf(w api.Work) string {
	if path, err := s.Store.Transcript(w.ID); err == nil && path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || w.Folder == "" {
		return ""
	}
	folders := []string{w.Folder}
	if real, err := filepath.EvalSymlinks(w.Folder); err == nil && real != w.Folder {
		folders = append(folders, real)
	}
	newest, at := "", time.Time{}
	for _, f := range folders {
		found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", nonWord.ReplaceAllString(f, "-"), "*.jsonl"))
		for _, path := range found {
			if info, err := os.Stat(path); err == nil && info.ModTime().After(at) {
				newest, at = path, info.ModTime()
			}
		}
	}
	return newest
}

// readChat reads what was added to a work's transcript since it was last
// read, and returns the items it made or changed, and every item. fresh says
// the transcript was read from its start (the first read, or a new file).
func (s *Server) readChat(w api.Work) (changed, all []api.ChatItem, fresh bool, err error) {
	l := s.chatLog(w.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	path := s.transcriptOf(w)
	if path == "" {
		return nil, nil, false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, false, err
	}
	if path != l.path || info.Size() < l.off || l.p == nil {
		// A new transcript (/clear, a resume), or one rewritten: from the top.
		l.path, l.off, l.rest, l.p, l.agents, fresh = path, 0, nil, chat.NewParser(), chat.NewAgents(), true
	}
	if info.Size() > l.off {
		// Line by line, so a long transcript read for the first time is
		// never all in memory at once. Only a line not yet ended is kept.
		if _, err := f.Seek(l.off, io.SeekStart); err != nil {
			return nil, nil, fresh, err
		}
		r := bufio.NewReaderSize(io.LimitReader(f, info.Size()-l.off), 64<<10)
		for {
			line, err := r.ReadBytes('\n')
			l.off += int64(len(line))
			if err != nil {
				l.rest = append(l.rest, line...)
				if errors.Is(err, io.EOF) {
					break
				}
				return nil, nil, fresh, err
			}
			if len(l.rest) > 0 {
				line = append(l.rest, line...)
				l.rest = nil
			}
			l.p.Line(line)
		}
	}
	for call, run := range l.agents.Read(path) {
		l.p.SetAgent(call, run)
	}
	l.model = l.p.Model()
	changed = l.p.Changed()
	// A delivery counts once its user turn is read, by whichever read.
	s.sawTurns(w.ID, changed)
	return changed, l.p.Items(), fresh, nil
}

// freshTail is how many of a transcript's last items a first read tells the
// clients about. Clients load the rest with GET /works/{id}/chat.
const freshTail = 20

// chatNews reads a work's transcript and tells the clients what is new.
func (s *Server) chatNews(id string) {
	w, err := s.Store.Get(id)
	if err != nil {
		return
	}
	changed, _, fresh, err := s.readChat(w)
	if err != nil || len(changed) == 0 {
		return
	}
	s.pairChat(id, changed)
	if fresh && len(changed) > freshTail {
		changed = changed[len(changed)-freshTail:]
	}
	s.emit(api.Event{Type: "chat", ID: id, Items: s.chatArtifacts(w, s.markRoutes(id, changed))})
}

// chatLate is how long after a hook the transcript is read again: Claude
// can write a line just after the hook that announced it.
var chatLate = 750 * time.Millisecond

// hookChat records the transcript a hook names and, for the hooks that
// follow new lines, reads them.
func (s *Server) hookChat(h api.Hook) {
	if path, _ := h.Payload["transcript_path"].(string); path != "" && h.Work != "" {
		_, _ = s.Store.SetTranscript(h.Work, path)
	}
	switch h.Event {
	case "UserPromptSubmit":
		s.chatNewsSoon(h.Work)
		time.AfterFunc(chatLate, func() { s.chatNews(h.Work) })
	case "Stop", "StopFailure", "PreToolUse", "PostToolUse", "Notification":
		go s.chatNews(h.Work)
		time.AfterFunc(chatLate, func() { s.chatNews(h.Work) })
	}
}

// chatSoon are when, after the user's message goes in (its
// UserPromptSubmit hook, or a /send), the transcript is read again: Claude
// writes the message's line a moment after, and the clients show the
// message once it is read.
var chatSoon = []time.Duration{100 * time.Millisecond, 300 * time.Millisecond}

// chatNewsSoon reads a work's transcript now and at chatSoon.
func (s *Server) chatNewsSoon(id string) {
	go s.chatNews(id)
	for _, d := range chatSoon {
		time.AfterFunc(d, func() { s.chatNews(id) })
	}
}

// chatPoll is how often a working agent's transcript is read: text and a
// long tool call show as they are written, not only when a hook comes.
var chatPoll = time.Second

// followChat reads a work's transcript every chatPoll while its status is
// working, from the status change that starts it to the one that ends it.
func (s *Server) followChat(id, status string) {
	cs := s.chats()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if status != api.StatusWorking {
		delete(cs.working, id)
		return
	}
	if cs.working[id] {
		return
	}
	cs.working[id] = true
	go func() {
		t := time.NewTicker(chatPoll)
		defer t.Stop()
		for range t.C {
			cs.mu.Lock()
			on := cs.working[id]
			cs.mu.Unlock()
			if !on {
				return
			}
			if _, err := s.Store.Get(id); err != nil {
				// Gone, or the daemon is closing.
				s.followChat(id, "")
				return
			}
			s.chatNews(id)
		}
	}()
}

// chatHandler is GET /works/{id}/chat?after=<id>&limit=200: the newest
// items, or with after, the ones before that item, and the cursor for the
// page before those.
func (s *Server) chatHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	limit := 200
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 1000)
	}
	if hasNativeChat(wk.Agent) {
		after := r.URL.Query().Get("after")
		page, err := s.nativePage(wk, after, limit)
		if err == nil && after == "" && wk.AgentSessionID != "" {
			w.Header().Set("Cache-Control", "no-store")
			page.Outbox, err = s.Store.NativePending(wk)
		}
		reply(w, http.StatusOK, page, err)
		return
	}
	if terminalAgent(wk.Agent) {
		http.Error(w, "use the native terminal", http.StatusConflict)
		return
	}
	changed, all, fresh, err := s.readChat(wk)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(changed) > 0 && !fresh {
		// Read here first: the other clients hear of it too.
		s.emit(api.Event{Type: "chat", ID: wk.ID, Items: s.chatArtifacts(wk, s.markRoutes(wk.ID, changed))})
	}
	page := chat.Page(s.withApprovals(wk.ID, s.withPairItems(wk.ID, s.withPreReviews(wk.ID, s.withRuns(wk.ID, s.markRoutes(wk.ID, all))))), r.URL.Query().Get("after"), limit)
	page.Items = s.chatArtifacts(wk, page.Items)
	writeJSON(w, http.StatusOK, page)
}

// modeHandler is GET /works/{id}/mode: the model the agent last answered
// with and the permission mode its screen shows.
func (s *Server) modeHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if terminalAgent(wk.Agent) {
		http.Error(w, "use the native terminal", http.StatusConflict)
		return
	}
	var st api.AgentState
	if _, _, _, err := s.readChat(wk); err == nil {
		l := s.chatLog(wk.ID)
		l.mu.Lock()
		st.Model = l.model
		l.mu.Unlock()
	}
	if pane, err := s.agentPane(wk); err == nil {
		if f, err := s.capture(pane); err == nil {
			st.Mode = chat.ReadMode(f.Text)
		}
	}
	writeJSON(w, http.StatusOK, st)
}

// ---- dialogs ----

// readPrompt reads the dialog a work's agent pane shows, or nil.
func (s *Server) readPrompt(w api.Work) (*chat.Dialog, string, error) {
	if terminalAgent(w.Agent) {
		return nil, "", badRequest("use the native terminal")
	}
	pane, err := s.agentPane(w)
	if err != nil {
		return nil, "", err
	}
	f, err := s.capture(pane)
	if err != nil {
		return nil, pane, err
	}
	return chat.ReadDialog(f.Text), pane, nil
}

func (s *Server) promptHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	d, _, err := s.readPrompt(wk)
	if err != nil || d == nil {
		writeJSON(w, http.StatusOK, api.Prompt{})
		return
	}
	s.followPrompt(wk.ID, d.Prompt)
	writeJSON(w, http.StatusOK, d.Prompt)
}

// followPrompt watches a dialog a client read for itself, so that client is
// told when it goes. The daemon hasn't shown it when it started, or
// restarted, with the dialog already up.
func (s *Server) followPrompt(id string, p api.Prompt) {
	cs := s.chats()
	cs.mu.Lock()
	gen, known := cs.gen[id], cs.shown[id] == p.Seen
	cs.mu.Unlock()
	if known {
		return
	}
	s.showPrompt(id, &p)
	go s.watchPrompt(id, gen, p.Seen)
}

// errStale means the dialog answered is no longer the one on screen.
var errStale = errors.New("that dialog is no longer on screen")

// answerHandler is POST /works/{id}/prompt: it answers the dialog on the
// agent's screen, if it is still the one the client saw. Otherwise it
// presses nothing and answers 409 with the dialog shown now.
func (s *Server) answerHandler(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var a api.Answer
	if !decode(w, r, &a) {
		return
	}
	if (a.Choose == "") == (a.Text == "") {
		http.Error(w, "give choose or text", http.StatusBadRequest)
		return
	}
	cs := s.chats()
	cs.mu.Lock()
	lock := cs.answering[wk.ID]
	if lock == nil {
		lock = &sync.Mutex{}
		cs.answering[wk.ID] = lock
	}
	cs.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()

	err = s.Answer(wk, a)
	var bad *badAnswer
	switch {
	case errors.Is(err, errStale):
		now := api.Prompt{}
		if d, _, _ := s.readPrompt(wk); d != nil {
			now = d.Prompt
		}
		writeJSON(w, http.StatusConflict, now)
	case errors.As(err, &bad):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		w.WriteHeader(http.StatusNoContent)
		go s.afterAnswer(wk.ID, a.Seen)
	}
}

// badAnswer is an answer the dialog can't take.
type badAnswer struct{ msg string }

func (e *badAnswer) Error() string { return e.msg }

// screenWait is how long answering waits for the dialog to show a key's
// effect, and screenPoll how often it looks.
var (
	screenWait = 3 * time.Second
	screenPoll = 100 * time.Millisecond
)

// Answer answers the dialog on a work's agent screen, after checking it is
// the one with a.Seen.
func (s *Server) Answer(wk api.Work, a api.Answer) error {
	d, pane, err := s.readPrompt(wk)
	if err != nil {
		return err
	}
	if d == nil || d.Prompt.Seen != a.Seen {
		return errStale
	}
	s.leaveMode(pane)
	keys := func(k ...string) error {
		_, err := s.Tmux.Run(append([]string{"send-keys", "-t", pane}, k...)...)
		return err
	}
	wait := func(ok func(*chat.Dialog) bool) *chat.Dialog {
		deadline := time.Now().Add(screenWait)
		for {
			now, _, _ := s.readPrompt(wk)
			if ok(now) || time.Now().After(deadline) {
				return now
			}
			time.Sleep(screenPoll)
		}
	}
	has := func(key string) bool {
		for _, o := range d.Prompt.Options {
			if o.Key == key {
				return true
			}
		}
		return false
	}
	p := d.Prompt
	switch {
	case p.Kind == api.PromptPlan:
		return s.answerPlan(d, a, keys, wait)

	case p.Kind == api.PromptPermission && a.Choose != "":
		if !has(a.Choose) {
			return &badAnswer{fmt.Sprintf("the dialog has no option %s", a.Choose)}
		}
		// Claude Code takes an option's digit at once.
		return keys(a.Choose)

	case p.Kind == api.PromptPermission:
		// Telling Claude what to do instead: decline, then say it at its
		// prompt.
		no := ""
		for _, o := range p.Options {
			if strings.HasPrefix(o.Label, "No") {
				no = o.Key
			}
		}
		if no == "" {
			return &badAnswer{"the dialog has no option to decline"}
		}
		if err := keys(no); err != nil {
			return err
		}
		if wait(func(d *chat.Dialog) bool { return d == nil }) != nil {
			return errors.New("the dialog stayed up after declining")
		}
		return s.paste(pane, a.Text, true)

	case a.Text != "":
		if p.Other == "" {
			return &badAnswer{"this question takes no typed answer"}
		}
		if strings.ContainsAny(a.Text, "\r\n") {
			return &badAnswer{"a typed answer is one line"}
		}
		if d.Typed != "" {
			return &badAnswer{"the question's free-text row already holds text: answer in the terminal"}
		}
		if !d.TextOpen {
			if err := keys(p.Other); err != nil {
				return err
			}
			if now := wait(func(d *chat.Dialog) bool { return d != nil && d.TextOpen }); now == nil || !now.TextOpen {
				return errors.New("the free-text row didn't open")
			}
		}
		if err := keys("-l", a.Text); err != nil {
			return err
		}
		return keys("Enter")

	case !p.Multi:
		if !has(a.Choose) {
			return &badAnswer{fmt.Sprintf("the question has no option %s", a.Choose)}
		}
		if d.TextOpen {
			// The open free-text row takes digits as text.
			if err := keys("Up"); err != nil {
				return err
			}
		}
		// A digit picks a single-select option and moves on.
		return keys(a.Choose)

	default:
		want := map[string]bool{}
		for _, k := range strings.Split(a.Choose, ",") {
			k = strings.TrimSpace(k)
			if !has(k) {
				return &badAnswer{fmt.Sprintf("the question has no option %s", k)}
			}
			want[k] = true
		}
		var toggles []string
		for _, o := range p.Options {
			if want[o.Key] != o.Checked {
				toggles = append(toggles, o.Key)
			}
		}
		if d.TextOpen {
			if err := keys("Up"); err != nil {
				return err
			}
		}
		var keysWanted []string
		for k := range want {
			keysWanted = append(keysWanted, k)
		}
		sort.Strings(keysWanted)
		target := strings.Join(keysWanted, ",")
		now := d
		if len(toggles) > 0 {
			if err := keys(toggles...); err != nil {
				return err
			}
			now = wait(func(d *chat.Dialog) bool { return d != nil && ticked(d) == target })
			if now == nil || ticked(now) != target {
				return errors.New("the options didn't tick as asked: answer in the terminal")
			}
		}
		// Submit (or Next) sits under the last numbered row.
		cur, _ := strconv.Atoi(now.Cursor)
		last, _ := strconv.Atoi(now.Last)
		var k []string
		for range max(last-cur+1, 0) {
			k = append(k, "Down")
		}
		if now.Cursor == "" {
			k = nil // already on Submit
		}
		return keys(append(k, "Enter")...)
	}
}

// ticked lists a multi-select's ticked options.
func ticked(d *chat.Dialog) string {
	var on []string
	for _, o := range d.Prompt.Options {
		if o.Checked {
			on = append(on, o.Key)
		}
	}
	sort.Strings(on)
	return strings.Join(on, ",")
}

// paste types text into a pane as one paste, then Enter when asked.
//
// Claude Code (2.1.339 at least) folds a long paste into "[Pasted text #1
// +10 lines]", and an Enter that lands while it does can be lost, leaving
// the message unsent. So Enter waits for the paste to show in the input
// box, and is pressed again while the box still holds the placeholder.
// It's never pressed again otherwise: on an empty box or a dialog, Enter
// would answer something.
func (s *Server) paste(pane, text string, enter bool) error {
	s.leaveMode(pane)
	if text != "" {
		buf := "lasagna-web-" + randomHex(4)
		if _, err := s.Tmux.Run("set-buffer", "-b", buf, "--", text); err != nil {
			return err
		}
		// -p pastes as a bracketed paste when the program asked for one,
		// as Claude Code does, so newlines don't send the message early.
		if _, err := s.Tmux.Run("paste-buffer", "-p", "-d", "-b", buf, "-t", pane); err != nil {
			return err
		}
	}
	if !enter {
		return nil
	}
	if text != "" {
		// Settled once the input box shows something.
		deadline := time.Now().Add(pasteSettle)
		for time.Now().Before(deadline) {
			if f, err := s.capture(pane); err != nil || chat.InputBox(f.Text) != "" {
				break
			}
			time.Sleep(pastePoll)
		}
	}
	if _, err := s.Tmux.Run("send-keys", "-t", pane, "Enter"); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	for i := 0; i < pasteRetries; i++ {
		time.Sleep(pasteCheck)
		f, err := s.capture(pane)
		if err != nil || !chat.PastePending(f.Text) {
			return nil
		}
		if _, err := s.Tmux.Run("send-keys", "-t", pane, "Enter"); err != nil {
			return err
		}
	}
	return nil
}

// How paste waits for a paste to show (up to pasteSettle, looking every
// pastePoll), and how often it looks again (pasteCheck apart) for a
// message left unsent.
var (
	pasteSettle  = time.Second
	pastePoll    = 50 * time.Millisecond
	pasteCheck   = 400 * time.Millisecond
	pasteRetries = 3
)

// promptWait is how long after a work starts waiting the daemon looks for
// its dialog: AskUserQuestion's hook comes before the dialog is drawn.
var promptWait = 5 * time.Second

// asksDialog reports whether a status means the agent shows one of Claude
// Code's dialogs.
func asksDialog(status, detail string) bool {
	return status == api.StatusNeedsInput && (strings.HasPrefix(detail, "asks permission") || detail == "has a question for you" || detail == NeedsAnswer || detail == api.PlanReadyDetail)
}

// promptStatus follows a work's status for its dialogs: one that starts
// asking is looked for and told to the clients, and one that stops is
// cleared.
func (s *Server) promptStatus(id, status, detail string) {
	cs := s.chats()
	cs.mu.Lock()
	cs.gen[id]++
	gen := cs.gen[id]
	cs.mu.Unlock()
	if asksDialog(status, detail) {
		go s.lookForPrompt(id, gen, "", promptWait)
		return
	}
	s.showPrompt(id, nil)
}

// lookForPrompt watches a work's screen for a dialog other than the one
// with Seen not, until wait passes or its status changes again, and tells
// the clients. With not set, a screen with no dialog clears it.
func (s *Server) lookForPrompt(id string, gen int, not string, wait time.Duration) {
	w, err := s.Store.Get(id)
	if err != nil {
		return
	}
	deadline := time.Now().Add(wait)
	for {
		cs := s.chats()
		cs.mu.Lock()
		current := cs.gen[id] == gen
		cs.mu.Unlock()
		if !current {
			return
		}
		d, _, err := s.readPrompt(w)
		if err != nil {
			return
		}
		if d != nil && d.Prompt.Seen != not {
			s.showPrompt(id, &d.Prompt)
			go s.watchPrompt(id, gen, d.Prompt.Seen)
			return
		}
		if d == nil && not != "" {
			s.showPrompt(id, nil)
			return
		}
		if time.Now().After(deadline) {
			if d == nil {
				s.showPrompt(id, nil)
			}
			return
		}
		time.Sleep(4 * screenPoll)
	}
}

// promptWatch is how often a shown dialog's screen is looked at again.
var promptWatch = time.Second

// watchPrompt keeps looking at a work's screen while its dialog is shown,
// and clears it (or shows the next) once the screen no longer has it: an
// answer typed in the terminal, or one whose screen changed after
// afterAnswer stopped looking, would otherwise leave the card up until the
// work's status changes.
func (s *Server) watchPrompt(id string, gen int, seen string) {
	for {
		time.Sleep(promptWatch)
		w, err := s.Store.Get(id)
		if err != nil {
			return
		}
		cs := s.chats()
		cs.mu.Lock()
		current := cs.gen[id] == gen && cs.shown[id] == seen
		cs.mu.Unlock()
		if !current {
			return
		}
		d, _, err := s.readPrompt(w)
		if err != nil {
			// A screen that can't be read now may be the next time.
			continue
		}
		if d == nil {
			s.showPrompt(id, nil)
			return
		}
		if d.Prompt.Seen != seen {
			s.showPrompt(id, &d.Prompt)
			seen = d.Prompt.Seen
		}
	}
}

// afterAnswer tells the clients what the screen shows once an answer took:
// the next question of the dialog, or none.
func (s *Server) afterAnswer(id, seen string) {
	cs := s.chats()
	cs.mu.Lock()
	gen := cs.gen[id]
	cs.mu.Unlock()
	s.lookForPrompt(id, gen, seen, screenWait)
}

// showPrompt tells the clients the dialog a work shows, or that it shows
// none (p nil), when that changed.
func (s *Server) showPrompt(id string, p *api.Prompt) {
	cs := s.chats()
	cs.mu.Lock()
	seen := ""
	if p != nil {
		seen = p.Seen
	}
	was, ok := cs.shown[id]
	if (ok && was == seen) || (!ok && p == nil) {
		cs.mu.Unlock()
		return
	}
	if p == nil {
		delete(cs.shown, id)
	} else {
		cs.shown[id] = seen
	}
	cs.mu.Unlock()
	s.emit(api.Event{Type: "prompt", ID: id, Prompt: p})
}

// sendNowHint is Claude Code's line under a queued message, from 2.1.358:
// "Queued · ctrl+x ctrl+s to send now".
var sendNowHint = regexp.MustCompile(`(?i)queued\s*·\s*ctrl\+x ctrl\+s to send now`)

// sendNowHandler is POST /works/{id}/send-now: Claude takes the messages
// it has queued now, as its terminal's ctrl+x ctrl+s does, instead of
// after its current step. Claude moves a long-running command to the
// background to take them. It answers 409 when nothing shows as queued.
func (s *Server) sendNowHandler(rw http.ResponseWriter, r *http.Request) {
	w, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(rw, "no such task", http.StatusNotFound)
		return
	}
	if w.Agent != "" && w.Agent != "claude" {
		reply(rw, 0, nil, badRequest("Only Claude can take a queued message now."))
		return
	}
	pane, err := s.agentPane(w)
	if err != nil {
		reply(rw, 0, nil, err)
		return
	}
	f, err := s.capture(pane)
	if err != nil {
		reply(rw, 0, nil, err)
		return
	}
	if !sendNowHint.MatchString(strings.Join(f.Text, "\n")) {
		reply(rw, 0, nil, conflict("Claude has nothing queued to send now."))
		return
	}
	if _, err := s.Tmux.Run("send-keys", "-t", pane, "C-x", "C-s"); err != nil {
		reply(rw, 0, nil, err)
		return
	}
	s.chatNewsSoon(w.ID)
	reply(rw, http.StatusOK, map[string]bool{"ok": true}, nil)
}
