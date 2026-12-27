package daemon

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/commands"
)

// State belongs to the work's chat log and disappears when the work closes.
// The main forwards these calls to the daemon that owns the actual pane.
type interactionState struct {
	mu                      sync.Mutex
	origin, signature, seen string
	command                 *commandCapture
	dismissed               string
	answers                 []string
	questionID              string
}
type commandCapture struct {
	name   string
	before [][32]byte
	at     time.Time
	result string
}
type interactionReply struct {
	Seen   string `json:"seen"`
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
}
type liveFrame struct {
	pane, owner, screen           string
	ready, canSend, interruptible bool
}

func (s *Server) liveFrame(w api.Work) (liveFrame, error) {
	pane, err := s.agentPane(w)
	if err != nil || !strings.HasPrefix(pane, "%") {
		return liveFrame{}, conflict("The agent pane is no longer available.")
	}
	capture, err := s.Tmux.Run("-u", "display-message", "-p", "-t", pane, "#{session_name} #{pane_id} #{pane_pid} #{pane_in_mode} #{cursor_x} #{cursor_y}", ";", "capture-pane", "-p", "-e", "-t", pane)
	header, raw, ok := strings.Cut(capture, "\n")
	f := strings.Fields(header)
	if err != nil || !ok || len(f) != 6 || f[0] != w.Session || f[1] != pane || f[3] != "0" {
		return liveFrame{}, conflict("The terminal changed. Check the agent before continuing.")
	}
	fr := liveFrame{pane: pane, owner: strings.Join(f[:3], " ") + "/" + w.AgentSessionID, screen: chat.Strip(raw)}
	fr.ready = f[4] == "2" && nativeAdapters[w.Agent].ready(raw)
	fr.canSend = fr.ready
	if w.Agent == "muse" && f[4] == "2" {
		fr.interruptible = muse.InterruptReadyANSI(raw)
	}
	if w.Agent == "codex" && f[4] == "2" {
		var row int
		if _, err := fmt.Sscan(f[5], &row); err == nil {
			fr.canSend = codex.MessageReadyANSI(raw, row)
			fr.interruptible = codex.InterruptReadyANSI(raw, row)
		}
	}
	return fr, nil
}

func (s *Server) interactionHandler(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Cache-Control", "no-store")
	var answer *interactionReply
	if r.Method == http.MethodPost {
		answer = &interactionReply{}
		if !decode(rw, r, answer) {
			return
		}
		s.changing.Lock()
		defer s.changing.Unlock()
	}
	id := r.PathValue("id")
	w, err := s.Store.Get(id)
	if err != nil {
		reply(rw, 0, nil, err)
		return
	}
	if !hasNativeChat(w.Agent) || w.Status != api.StatusRunning {
		if answer != nil {
			reply(rw, 0, nil, stalePanel())
			return
		}
		state := "done"
		if w.Status == api.StatusEnded {
			state = "failed"
		}
		reply(rw, 200, livePanel{State: state}, nil)
		return
	}
	log := s.chatLog(id)
	st := &log.panel
	st.mu.Lock()
	defer st.mu.Unlock()
	p, fr, err := s.currentPanel(w, log)
	if err == nil && answer != nil {
		if answer.Seen == "" || answer.Seen != p.Seen {
			err = stalePanel()
		} else {
			err = s.performInteraction(w, st, fr, p, *answer)
			if err == nil {
				st.signature, st.seen = "", ""
				time.Sleep(100 * time.Millisecond)
				p, _, err = s.currentPanel(w, log)
			}
		}
	}
	// Observing a call is evidence that the guard ran. Silence may also
	// mean no guarded operation has happened, especially after restart.
	if w.OfflineQueueKey != "" && !w.Plain {
		p.GuardStatus = "unverified"
		if launch, ok := s.guardSeen.Load(w.ID); ok && launch == w.OfflineQueueKey {
			p.GuardStatus = "observed"
		}
	}
	reply(rw, http.StatusOK, p, err)
}

func stalePanel() error {
	return conflict("The prompt changed. Review the current choices before responding.")
}

func (st *interactionState) stamp(p livePanel) livePanel {
	if len(p.Actions) == 0 && p.Input == "" {
		st.signature, st.seen = "", ""
		return p
	}
	// Live telemetry can change between drawing a prompt and clicking it.
	// Keep the action bound to the same prompt and turn across readings.
	prompt := p
	prompt.Status = ""
	encoded, _ := json.Marshal(prompt)
	sig := fmt.Sprintf("%x", sha256.Sum256(append(encoded, p.identity...)))
	if sig != st.signature {
		st.signature = sig
		st.seen = randomHex(16)
	}
	p.Seen = st.seen
	return p
}

func (s *Server) currentPanel(w api.Work, l *chatLog) (livePanel, liveFrame, error) {
	f, err := s.liveFrame(w)
	if err != nil {
		return livePanel{}, f, err
	}
	st := &l.panel
	if st.origin != f.owner {
		if st.origin != "" {
			st.command = nil
		}
		st.origin = f.owner
		st.signature, st.seen, st.dismissed, st.questionID = "", "", "", ""
		st.answers = nil
	}
	p := livePanel{State: "idle"}
	if w.AgentSessionID == "" {
		p.State = "connecting"
	}
	var inquiry api.ChatItem
	var turnID string
	if w.AgentSessionID != "" {
		l.mu.Lock()
		if l.native == nil {
			l.native = &nativeLog{}
		}
		if s.readNative(w, l) == nil && l.native.session == w.AgentSessionID {
			items := l.native.items
			p.Status = l.native.usage.Status()
			if l.native.turn.Working {
				p.State = "working"
				if f.interruptible {
					for i := len(items) - 1; i >= 0; i-- {
						if items[i].Kind == api.ChatUser {
							turnID = items[i].ID
							break
						}
					}
				}
			} else if len(items) > 0 {
				it := items[len(items)-1]
				if it.Kind == api.ChatAssistant {
					p.State = "done"
				} else if it.Kind == api.ChatNote && (it.Text == "Turn interrupted" || strings.HasPrefix(it.Text, "Turn failed.")) {
					p.State = "failed"
				}
			}
			for i := len(items) - 1; i >= 0; i-- {
				if items[i].Kind == api.ChatUser || (items[i].Kind == api.ChatNote && (items[i].Text == "Turn interrupted" || strings.HasPrefix(items[i].Text, "Turn failed."))) {
					break
				}
				if len(items[i].Inquiries) > 0 {
					inquiry = items[i]
					break
				}
			}
		}
		l.mu.Unlock()
	}
	if dialog, ok := parseLiveDialog(w.Agent, f.screen); ok && !f.canSend {
		st.command = nil
		return st.stamp(dialog), f, nil
	}
	lines := cleanLines(f.screen)
	tail := strings.Join(lines[max(0, len(lines)-6):], "\n")
	if strings.Contains(tail, "esc to interrupt") {
		p.State = "working"
	}
	if strings.Contains(tail, "? for shortcuts") && strings.Contains(tail, "Plan mode") {
		p.Status = strings.Trim(p.Status+" · Plan mode", " ·")
	}
	if strings.Contains(tail, "warning") && strings.Contains(tail, "f2 to view") {
		p.Status = strings.Trim(p.Status+" · Warnings available", " ·")
	}
	if w.Agent == "muse" {
		if task, selected := muse.TaskDock(f.screen); task != "" {
			p.identity = task
			p.Background = "Background task"
			if name := publicPanelText([]string{task}); name != "" {
				p.Background = name + " · Running"
				if selected {
					p.Kind, p.Title, p.State = "background", "Background task", "waiting"
					p.add("stop", "Stop this task", "x")
					p.add("back", "Back to chat", "Up")
					return st.stamp(p), f, nil
				}
				if f.ready {
					p.add("select-task", "Select task", "Down")
				}
			}
		}
	}
	if bg := bgLine.FindString(tail); w.Agent == "codex" && bg != "" {
		p.Background = bg
		if f.canSend && strings.Contains(tail, "/ps to view") && strings.Contains(tail, "/stop to close") {
			p.add("jobs", "View background terminals", "/ps")
			p.add("stop-jobs", "Stop all background terminals", "/stop")
		}
	}
	if turnID != "" && p.State == "working" {
		p.identity = turnID
		p.add("interrupt", "Stop turn", "Escape")
	}
	if st.command != nil {
		if time.Since(st.command.at) > 3*time.Minute {
			st.command = nil
		} else if !f.canSend && st.command.result == "" && time.Since(st.command.at) > time.Second && p.State != "working" {
			p.Kind, p.State, p.Title, p.Body = "notice", "waiting", st.command.name, "Review this command in Terminal."
			return st.stamp(p), f, nil
		} else if f.ready || f.canSend && (st.command.name == "/ps" || st.command.name == "/stop") {
			st.command.update(f.screen)
			if st.command.result != "" {
				p.Kind, p.Title, p.Body = "command", st.command.name, st.command.result
				p.add("dismiss", "Dismiss", "")
				return st.stamp(p), f, nil
			}
		}
	}
	if inquiry.ID != "" && inquiry.ID != st.dismissed && f.ready && p.State != "working" && safeQuestions(inquiry.Inquiries) {
		if st.questionID != inquiry.ID {
			st.questionID = inquiry.ID
			st.answers = nil
		}
		if n := len(st.answers); n < len(inquiry.Inquiries) {
			q := inquiry.Inquiries[n]
			p = livePanel{Kind: "question", Title: "Question", Body: q.Title, State: "waiting", identity: inquiry.ID + fmt.Sprint(n), Input: "Type your answer", questions: len(inquiry.Inquiries)}
			if len(inquiry.Inquiries) > 1 {
				p.Title = fmt.Sprintf("Question %d of %d", n+1, len(inquiry.Inquiries))
			}
			for i, opt := range q.Options {
				p.add(fmt.Sprintf("answer-%d", i), opt, "")
			}
			if n > 0 {
				p.add("previous", "Previous answer", "")
			}
			p.add("dismiss", "Dismiss", "")
		}
	}
	return st.stamp(p), f, nil
}

func safeQuestions(qs []api.NativeInquiry) bool {
	if len(qs) == 0 || len(qs) > 12 {
		return false
	}
	for _, q := range qs {
		if len(q.Options) > 20 || !validReply(q.Title) || publicPanelText([]string{q.Title}) != q.Title {
			return false
		}
		for _, opt := range q.Options {
			if len(opt) > 512 || !validReply(opt) || publicPanelText([]string{opt}) != opt {
				return false
			}
		}
	}
	return true
}

func validReply(text string) bool {
	return strings.TrimSpace(text) != "" && len(text) <= 4096 && strings.IndexFunc(text, unicode.IsControl) < 0
}

func (s *Server) performInteraction(w api.Work, st *interactionState, f liveFrame, p livePanel, r interactionReply) error {
	if r.Action == "text" {
		if p.Input == "" || !validReply(r.Text) {
			return badRequest("Enter a single line of text.")
		}
	} else if r.Text != "" {
		return badRequest("Choose an option or type an answer.")
	}
	i := slices.IndexFunc(p.Actions, func(a liveChoice) bool { return a.Key == r.Action })
	if i < 0 && r.Action != "text" {
		return stalePanel()
	}
	var choice liveChoice
	if i >= 0 {
		choice = p.Actions[i]
	}
	if r.Action == "interrupt" {
		// Re-read both transcript and terminal after processing the click.
		// The same pane can already be running the next turn.
		latest, frame, err := s.currentPanel(w, s.chatLog(w.ID))
		if err != nil || !frame.interruptible || frame.owner != f.owner || p.identity == "" || latest.Seen != r.Seen || latest.identity != p.identity {
			return stalePanel()
		}
		_, err = s.Tmux.Run("send-keys", "-t", f.pane, "Escape")
		return err
	}
	if r.Action == "dismiss" {
		if p.Kind == "question" {
			st.dismissed = st.questionID
			st.answers = nil
		} else {
			st.command = nil
		}
		return nil
	}
	if p.Kind == "question" && p.questions > 0 {
		if !f.ready {
			return stalePanel()
		}
		if r.Action == "previous" && len(st.answers) > 0 {
			st.answers = st.answers[:len(st.answers)-1]
			return nil
		}
		text := r.Text
		if i >= 0 {
			text = choice.Label
		}
		answers := append(slices.Clone(st.answers), fmt.Sprintf("%d. %s", len(st.answers)+1, text))
		if len(answers) < p.questions {
			st.answers = answers
			return nil
		}
		// An option can contain a slash command. Send an ordinary answer only.
		if len(answers) > 1 {
			text = strings.Join(answers, "\n")
		}
		if strings.HasPrefix(strings.TrimSpace(text), "/") {
			text = "Answer: " + text
		}
		if waiting, err := s.Store.NativeWaiting(w.ID); err != nil || waiting {
			return conflict("Finish or cancel queued messages first.")
		}
		latest, err := s.liveFrame(w)
		if err != nil || !latest.ready || latest.owner != f.owner || latest.screen != f.screen {
			return stalePanel()
		}
		if err := s.submitNative(f.pane, text); err != nil {
			return err
		}
		st.dismissed = st.questionID
		st.answers = nil
		return nil
	}
	if r.Action == "text" {
		if err := s.paste(f.pane, r.Text, false); err != nil {
			return err
		}
		time.Sleep(125 * time.Millisecond)
		after, err := s.liveFrame(w)
		if err != nil || f.owner != after.owner || !sameAnswerField(w.Agent, p, after.screen, r.Text) {
			return conflict("Could not verify the answer field. Check Terminal before retrying.")
		}
		_, err = s.Tmux.Run("send-keys", "-t", f.pane, "Enter")
		return err
	}
	if strings.HasPrefix(r.Action, "row-") {
		// Selecting a different row only moves the cursor. Confirmation is
		// separate so a redraw cannot approve the wrong choice.
		if choice.move == 0 {
			return nil
		}
		key := "Down"
		n := choice.move
		if n < 0 {
			key = "Up"
			n = -n
		}
		_, err := s.Tmux.Run("send-keys", "-t", f.pane, "-N", fmt.Sprint(n), key)
		return err
	}
	if choice.keypress == "/ps" || choice.keypress == "/stop" {
		if waiting, err := s.Store.NativeWaiting(w.ID); !f.canSend || err != nil || waiting {
			return stalePanel()
		}
		return s.submitCommandLocked(st, f.pane, choice.keypress, f.screen)
	}
	// Recheck immediately before sending Enter. Replaying a large transcript
	// or moving the selection in Terminal may have changed the active prompt.
	if choice.keypress == "x" && w.Agent == "muse" && p.Kind == "background" && p.Title == "Background task" {
		latest, err := s.liveFrame(w)
		task, selected := muse.TaskDock(latest.screen)
		if err != nil || latest.owner != f.owner || !selected || task != p.identity {
			return stalePanel()
		}
	}
	if choice.keypress == "Enter" {
		latest, err := s.liveFrame(w)
		if err != nil || latest.owner != f.owner || latest.canSend {
			return stalePanel()
		}
		dialog, ok := parseLiveDialog(w.Agent, latest.screen)
		if !ok || dialog.Kind != p.Kind || dialog.identity != p.identity {
			return stalePanel()
		}
	}
	_, err := s.Tmux.Run("send-keys", "-t", f.pane, choice.keypress)
	return err
}

// Check the entire dialog after a paste. A new question, changed selection,
// draft, or a wrapped field is never submitted speculatively.
func sameAnswerField(agent string, before livePanel, screen, text string) bool {
	after, ok := parseLiveDialog(agent, screen)
	if !ok || before.Kind != "question" || before.Input == "" || after.Kind != "question" {
		return false
	}
	fields := map[string]string{"› Add notes": "› " + text, "› Type your answer": "› " + text}
	if agent == "muse" {
		fields = map[string]string{"Note (optional): ▌": "Note (optional): " + text + "▌", "Clarify: ▌": "Clarify: " + text + "▌"}
	}
	for empty, filled := range fields {
		needle := "\n" + empty + "\n"
		if strings.Count(before.identity, needle) == 1 && strings.Replace(before.identity, needle, "\n"+filled+"\n", 1) == after.identity {
			return true
		}
	}
	return false
}

// Only display new output produced after a command sent from Chat. Do not
// mirror terminal scrollback, prior prompts or account information.
func commandLines(screen string) []string {
	lines := strings.Split(screen, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "› ") || strings.HasPrefix(l, "❯") || l == "›" {
			if i > 0 && strings.HasPrefix(lines[i-1], "── Voice input (") {
				i--
			}
			return cleanLines(strings.Join(lines[:i], "\n"))
		}
	}
	return nil
}

func (s *Server) submitCommand(w api.Work, pane, text, screen string) error {
	st := &s.chatLog(w.ID).panel
	st.mu.Lock()
	defer st.mu.Unlock()
	name := strings.Fields(text)[0]
	if !slices.ContainsFunc(commands.Native(w.Agent), func(c api.Command) bool { return "/"+c.Name == name }) {
		st.command = nil
		return s.submitNative(pane, text)
	}
	return s.submitCommandLocked(st, pane, text, screen)
}

func (s *Server) submitCommandLocked(st *interactionState, pane, text, screen string) error {
	c := &commandCapture{name: strings.Fields(text)[0], at: time.Now()}
	for _, line := range commandLines(screen) {
		c.before = append(c.before, sha256.Sum256([]byte(line)))
	}
	if err := s.submitNative(pane, text); err != nil {
		return err
	}
	st.command = c
	return nil
}

func (c *commandCapture) update(screen string) {
	if c.result != "" {
		return
	}
	if time.Since(c.at) > 5*time.Second {
		c.result = "Command sent. No additional output was visible."
		return
	}
	lines := commandLines(screen)
	// Match the end of the previous capture against the new one. Either
	// edge of the scrollback can move or partially wrap during a redraw.
	hashes := make([][32]byte, len(lines))
	for i, l := range lines {
		hashes[i] = sha256.Sum256([]byte(l))
	}
	if slices.Equal(hashes, c.before) {
		return
	}
	n, best := 0, 0
	for i, h := range hashes {
		if len(c.before) == 0 || h != c.before[len(c.before)-1] {
			continue
		}
		match := 1
		for match <= i && match < len(c.before) && hashes[i-match] == c.before[len(c.before)-1-match] {
			match++
		}
		if match > best && match >= min(3, len(c.before)) {
			n, best = i+1, match
		}
	}
	// These commands have a fixed output heading. A ticking time or a
	// new status box can change every preceding line of a small pane.
	if c.name == "/mcp" {
		if n > 0 || len(c.before) == 0 {
			c.result = mcpSummary(lines[n:])
		} else {
			// An unmatched full redraw may be prior history. Do not display
			// anything unless the command output heading is new.
			for i, l := range lines {
				if (l == "🔌  MCP Tools" || strings.Trim(l, "│ ") == "MCP TOOLS") && !slices.Contains(c.before, hashes[i]) {
					c.result = mcpSummary(lines[i:])
					break
				}
			}
		}
		return
	}
	if c.name == "/ps" {
		for i := len(lines) - 2; i >= 0; i-- {
			if lines[i] != "/ps" || lines[i+1] != "Background terminals" {
				continue
			}
			out := []string{lines[i+1]}
			for _, line := range lines[i+2:] {
				if !strings.HasPrefix(line, "• ") || strings.Contains(line, "esc to interrupt") {
					break
				}
				out = append(out, line)
			}
			if len(out) > 1 && len(out)+i+1 >= len(lines)-2 {
				c.result = publicPanelText(out)
			}
			return
		}
		return
	}
	if c.name == "/stop" && len(lines) > 0 && lines[len(lines)-1] == "• Stopping all background terminals." {
		c.result = "Stopping all background terminals."
		return
	}
	if c.name == "/pwd" && len(lines) > 0 && strings.HasPrefix(lines[len(lines)-1], "• Current working directory: ") {
		// Show the specific work folder without exposing the home directory.
		folder := filepath.Base(strings.TrimPrefix(lines[len(lines)-1], "• Current working directory: "))
		if name := publicPanelText([]string{folder}); name != "" {
			c.result = "Current folder: " + name
		}
		return
	}
	if c.name == "/status" {
		// Muse inserts a boxed status panel, displacing older history on short panes.
		for i := len(lines) - 1; i >= 0; i-- {
			if !strings.HasPrefix(lines[i], "│") {
				break
			}
			if strings.HasPrefix(lines[i], "│  MUSE CODE ") {
				var fields []string
				for _, row := range lines[i+1:] {
					if !strings.HasPrefix(row, "│") {
						break
					}
					row = strings.Trim(row, "│ ")
					for _, key := range []string{"MODEL ", "USAGE ", "CONTEXT ", "ACTIVITY ", "MCP ", "BILLING "} {
						if strings.HasPrefix(row, key) {
							fields = append(fields, row)
						}
					}
				}
				if len(fields) > 0 {
					c.result = publicPanelText(fields)
					return
				}
			}
		}
	}
	if n == 0 && len(c.before) > 0 && !slices.Contains(c.before, sha256.Sum256([]byte(c.name))) {
		// A freshly echoed command can also delimit output after a full redraw.
		for i := len(lines) - 1; i >= 0; i-- {
			if lines[i] == c.name {
				n = i + 1
				break
			}
		}
	}
	if c.name == "/status" || n == 0 && len(c.before) > 0 {
		// Without overlap, attribution is uncertain. Never include a raw status box.
		n = len(lines)
	}
	out := lines[n:]
	if len(out) > 0 && out[0] == c.name {
		out = out[1:]
	}
	if len(out) > 0 {
		for _, l := range out {
			if strings.HasPrefix(l, "› ") || strings.HasPrefix(l, "❯ ") || strings.HasPrefix(l, "│  MUSE CODE ") {
				return
			}
		}
		c.result = publicPanelText(out)
	}
	if c.result == "" && time.Since(c.at) > 2*time.Second {
		c.result = "Command sent. No additional output was visible."
	}
}
