package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

// Native chat follows the terminal's exact session. The terminal remains
// the sole owner of the agent, including trust and permission dialogs.
type nativeAdapter struct {
	path    func(string, string) (string, error)
	line    func([]byte) ([]api.ChatItem, *bool)
	ready   func(string) bool
	models  func(string, string) (string, []agents.ModelChoice)
	command func(string) string
}

var nativeAdapters = map[string]nativeAdapter{
	"codex": {
		path: codex.TranscriptPath, line: codex.ChatRecord,
		ready:  codex.ChatReadyANSI,
		models: codex.Models, command: codex.ModelCommand,
	},
	"muse": {
		path: muse.TranscriptPath, line: muse.ChatRecord, ready: muse.ChatReadyANSI,
		models: muse.Models, command: muse.ModelCommand,
	},
}

func hasNativeChat(agent string) bool {
	_, ok := nativeAdapters[agent]
	return ok
}

// Protected by chatLog.mu. The offset advances only through complete
// records. IDs are stable across daemon restarts and unique across sessions.
type nativeLog struct {
	session, path string
	contextStatus string
	retry         time.Time
	file          os.FileInfo
	offset        int64
	anchor        nativeLogAnchor
	replaced      bool
	items         []api.ChatItem
	turn          api.NativeTurn
	calls         map[string]int // transcript call ID -> stable position
	inputs        map[string]api.ChatCall
	background    map[int]bool // yielded Codex commands in the active turn
}

const exitStatusUnavailable = "Exit status unavailable"

type nativeLogAnchor [256]byte

// Sample the start and end of the consumed bytes. A writer can truncate
// and replace a log in place before the next poll, leaving its inode and
// size indistinguishable from a normal append.
func sampleNativeLog(file *os.File, offset int64) (nativeLogAnchor, error) {
	var sample nativeLogAnchor
	head := min(offset, int64(len(sample)/2))
	tail := min(offset-head, int64(len(sample)/2))
	if head > 0 {
		if _, err := file.ReadAt(sample[:head], 0); err != nil {
			return sample, err
		}
	}
	if tail > 0 {
		if _, err := file.ReadAt(sample[head:head+tail], offset-tail); err != nil {
			return sample, err
		}
	}
	return sample, nil
}

func (l *nativeLog) read(a nativeAdapter, session string) ([]api.ChatItem, error) {
	if l.session != session {
		*l = nativeLog{session: session}
	}
	if session == "" || time.Now().Before(l.retry) {
		return nil, nil
	}
	if l.path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		p, err := a.path(home, session)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// The first hook can arrive before the first logged turn.
				l.retry = time.Now().Add(2 * time.Second)
				return nil, nil
			}
			return nil, err
		}
		l.path = p
	}
	f, err := os.Open(l.path)
	if err != nil {
		l.path = ""
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("invalid transcript")
	}
	replaced := l.file != nil && (!os.SameFile(st, l.file) || st.Size() < l.offset)
	if l.file != nil && !replaced && (st.Size() != l.file.Size() || !st.ModTime().Equal(l.file.ModTime())) {
		anchor, err := sampleNativeLog(f, l.offset)
		if err != nil {
			return nil, err
		}
		replaced = anchor != l.anchor
	}
	if replaced {
		l.offset, l.items, l.turn, l.calls = 0, nil, api.NativeTurn{}, nil
		l.contextStatus = ""
		l.inputs = nil
		l.background = nil
		l.anchor = nativeLogAnchor{}
		l.replaced = true
	}
	if st.Size() == l.offset {
		l.file = st
		return nil, nil
	}
	before := len(l.items)
	offset := l.offset
	var updated []int
	seen := make(map[int]bool)
	r := bufio.NewReaderSize(io.NewSectionReader(f, l.offset, st.Size()-l.offset), 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		items, working := a.line(line)
		if bytes.Contains(line, []byte(`"token_count"`)) || bytes.Contains(line, []byte(`"context.usage"`)) {
			l.recordUsage(line)
		}
		for _, item := range items {
			if item.Kind == api.ChatNote && item.Text == "Context compacted" {
				l.contextStatus = ""
			}
		}
		if working != nil {
			l.turn = api.NativeTurn{Session: session, Working: *working}
			if !*working {
				for _, pos := range l.settleBackground() {
					if pos < before && !seen[pos] {
						updated = append(updated, pos)
						seen[pos] = true
					}
				}
			}
		}
		for i, item := range items {
			item.ID = fmt.Sprintf("%s:%d:%d", session, l.offset, i)
			pos := l.record(item)
			if pos >= 0 && pos < before && !seen[pos] {
				updated = append(updated, pos)
				seen[pos] = true
			}
		}
		l.offset += int64(len(line))
	}
	if l.offset != offset {
		anchor, err := sampleNativeLog(f, l.offset)
		if err != nil {
			return nil, err
		}
		l.anchor = anchor
	}
	l.file = st
	// Events and HTTP pages outlive this lock. Never mutate a previously
	// published call or expose the backing array that receives completions.
	changed := make([]api.ChatItem, 0, len(updated)+len(l.items)-before)
	for _, pos := range updated {
		changed = append(changed, l.items[pos])
	}
	return append(changed, l.items[before:]...), nil
}

func (l *nativeLog) settleBackground() []int {
	var updated []int
	for pos := range l.background {
		item := l.items[pos]
		call := item.Calls[0]
		call.Running, call.OK, call.ExitCode = false, false, nil
		call.Summary = exitStatusUnavailable
		item.Calls = []api.ChatCall{call}
		l.items[pos] = item
		updated = append(updated, pos)
	}
	l.background = nil
	sort.Ints(updated)
	return updated
}

// record folds a terminal event into its start, including when both arrive
// in one read. Unpaired completions are common in recent Codex rollouts.
func (l *nativeLog) record(item api.ChatItem) int {
	pos := len(l.items)
	if item.Kind == api.ChatTools && len(item.Calls) != 0 && item.Calls[0].ID == "" && item.Calls[0].ActivityInputID != "" {
		if l.inputs == nil || len(l.inputs) > 64 {
			l.inputs = make(map[string]api.ChatCall)
		}
		for _, input := range item.Calls {
			if input.ActivityInputID != "" {
				l.inputs[input.ActivityInputID] = input
			}
		}
		return -1
	}
	if item.Kind == api.ChatTools && len(item.Calls) == 1 && item.Calls[0].ID != "" {
		call := item.Calls[0]
		if input, found := l.inputs[call.ActivityInputID]; found {
			delete(l.inputs, call.ActivityInputID)
			if call.Tool == "" || call.Tool == input.Tool {
				call.Tool = input.Tool
				if call.Presentation == nil {
					call.Presentation = input.Presentation
				}
				if call.Path == "" {
					call.Path = input.Path
				}
				if call.Summary == "" {
					call.Summary = input.Summary
				}
				call.Detail = chat.MergeActivityDetail(input.Detail, call.Detail)
				call.Links = chat.ActivityLinks(append(input.Links, call.Links...)...)
			}
		}
		if l.calls == nil {
			l.calls = make(map[string]int)
		}
		index, found := l.calls[call.ID]
		if !found && strings.HasPrefix(call.ActivityAlias, "codex-process:") {
			if alias, ok := l.calls[call.ActivityAlias]; ok {
				previous := l.items[alias].Calls[0]
				if previous.Background && (previous.Running || previous.Summary == exitStatusUnavailable) {
					index, found = alias, true
				}
			}
		}
		if found {
			first := l.items[index]
			start := first.Calls[0]
			if call.Background && !call.Running && strings.HasPrefix(call.ID, "task:") && !start.Background {
				return -1 // A task terminal mirror can settle a background call.
			}
			reopening := !start.Running && !start.Background && call.Running && call.Background &&
				start.Tool == "Bash" && call.ID == start.ActivityAlias && strings.HasPrefix(call.ID, "codex-process:")
			if !start.Running && call.Running && !reopening {
				// Muse can publish the task's final output just after
				// the batch has already settled the corresponding call.
				if call.ID != start.ActivityAlias || (call.Detail == "" && call.Summary == "" && len(call.Links) == 0) {
					return -1
				}
				call.Running = false
			}
			pos = index
			item.ID = first.ID
			call.ID = start.ID
			if call.ActivityAlias == "" {
				call.ActivityAlias = start.ActivityAlias
			}
			if call.ActivityInputID == "" {
				call.ActivityInputID = start.ActivityInputID
			}
			finishing := !call.Running && (start.Running || start.Summary == exitStatusUnavailable && call.ExitCode != nil)
			if finishing && item.TookMS == 0 {
				a, e1 := time.Parse(time.RFC3339Nano, first.At)
				b, e2 := time.Parse(time.RFC3339Nano, item.At)
				if e1 == nil && e2 == nil && b.After(a) {
					item.TookMS = b.Sub(a).Milliseconds()
				}
			}
			if !finishing {
				item.TookMS = first.TookMS
			}
			item.At, call.At = first.At, start.At
			if call.Tool == "" || (call.Tool == "Bash" && (start.Tool == "Read" || start.Tool == "Grep" || start.Tool == "Glob")) {
				call.Tool = start.Tool
			}
			if call.Tool == start.Tool && call.Presentation == nil {
				call.Presentation = start.Presentation
			}
			if !(call.Tool == "Bash" || strings.HasPrefix(call.Tool, "mcp__") || call.Tool == "WebSearch" || call.Tool == "WebFetch") {
				var details []string
				for part := range strings.SplitSeq(call.Detail, "\n\n") {
					if !strings.HasPrefix(part, "Output\n") && !strings.HasPrefix(part, "Result\n") {
						details = append(details, part)
					}
				}
				call.Detail = chat.MergeActivityDetail(details...)
			}
			call.Detail = chat.MergeActivityDetail(start.Detail, call.Detail)
			call.Links = chat.ActivityLinks(append(append([]string(nil), start.Links...), call.Links...)...)
			call.Background = start.Background || call.Background
			if call.ExitCode == nil && !reopening {
				call.ExitCode = start.ExitCode
			}
			if call.Summary == "" && !reopening {
				call.Summary = start.Summary
			} else if !reopening && strings.HasPrefix(start.Summary, "Exit code ") && !strings.Contains(call.Summary, start.Summary) {
				call.Summary += " · " + start.Summary
			}
			if call.Path == "" {
				call.Path = start.Path
			}
			if call.ArtifactPath == "" {
				call.ArtifactPath = start.ArtifactPath
			}
			if !start.Running && !reopening && !finishing {
				call.Tool, call.Path = start.Tool, start.Path
				if start.Summary != "" {
					if strings.HasPrefix(call.Summary, "Exit code ") && !strings.Contains(start.Summary, call.Summary) {
						call.Summary = start.Summary + " · " + call.Summary
					} else {
						call.Summary = start.Summary
					}
				}
				call.OK, call.Added, call.Removed = start.OK, start.Added, start.Removed
			}
			if call.Agent != nil {
				sub := *call.Agent
				if start.Agent != nil && sub.Type == "" {
					sub.Type = start.Agent.Type
				}
				if start.Agent != nil && sub.Description == "" {
					sub.Description = start.Agent.Description
				}
				sub.TookMS = item.TookMS
				call.Agent = &sub
			}
			if !finishing && reflect.DeepEqual(start, call) {
				return -1
			}
		}
		if call.Tool == "" {
			return -1 // An unnamed Muse result without a visible start.
		}
		item.Calls = []api.ChatCall{call}
		l.calls[call.ID] = pos
		if call.ActivityAlias != "" {
			l.calls[call.ActivityAlias] = pos
		}
		if !call.Running {
			delete(l.background, pos)
		} else if call.Background && strings.HasPrefix(call.ActivityAlias, "codex-process:") {
			if l.background == nil {
				l.background = make(map[int]bool)
			}
			l.background[pos] = true
		}
	}
	item = chat.Capped(item)
	if pos == len(l.items) {
		l.items = append(l.items, item)
	} else {
		l.items[pos] = item
	}
	return pos
}

// Only tail a transcript after a client has opened Chat. Use the existing
// daemon watch tick, so idle works need no additional timers or processes.
func (s *Server) nativeNews(w api.Work) {
	s.mu.Lock()
	watching := len(s.chatSubs) > 0
	s.mu.Unlock()
	if !watching {
		return
	}
	cs := s.chats()
	cs.mu.Lock()
	l := cs.logs[w.ID]
	cs.mu.Unlock()
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.native == nil {
		return
	}
	s.readNative(w, l)
}

func (s *Server) readNative(w api.Work, l *chatLog) error {
	before := l.native.turn
	initial := l.native.file == nil || l.native.session != w.AgentSessionID
	changed, err := l.native.read(nativeAdapters[w.Agent], w.AgentSessionID)
	if err != nil {
		return err
	}
	turn := l.native.turn
	var status *api.NativeTurn
	if turn.Session != "" {
		status = &turn
	} else if before.Working && before.Session == w.AgentSessionID {
		// A replaced transcript can lose the start of an active turn.
		// Clear the live indicator for this session.
		status = &api.NativeTurn{Session: before.Session}
	}
	if l.native.replaced || (!initial && len(changed) > 200) {
		page := chat.Page(l.native.items, "", freshTail)
		s.emit(api.Event{
			Type: "chat", ID: w.ID, Items: chatArtifacts(w, page.Items), NativeTurn: status,
			NativeReset: &api.NativeReset{Session: w.AgentSessionID, Cursor: page.Cursor},
		})
		l.native.replaced = false
		return nil
	}
	if len(changed) > 0 || (status != nil && turn != before) {
		// Bound initial replay, but never trim the beginning of a live
		// burst. It can contain the user echo or a tool completion.
		if initial && len(changed) > freshTail {
			changed = changed[len(changed)-freshTail:]
		}
		for len(changed) > freshTail {
			s.emit(api.Event{Type: "chat", ID: w.ID, Items: chatArtifacts(w, changed[:freshTail]), NativeTurn: status})
			changed = changed[freshTail:]
		}
		s.emit(api.Event{Type: "chat", ID: w.ID, Items: chatArtifacts(w, changed), NativeTurn: status})
	}
	return nil
}

func (s *Server) nativePage(w api.Work, after string, limit int) (api.ChatPage, error) {
	l := s.chatLog(w.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.native == nil {
		l.native = &nativeLog{}
	}
	if err := s.readNative(w, l); err != nil {
		return api.ChatPage{}, conflict("Could not read this conversation. Open Terminal to continue.")
	}
	page := chat.Page(l.native.items, after, limit)
	page.Items = chatArtifacts(w, page.Items)
	if l.native.turn.Session != "" {
		page.NativeTurn = new(l.native.turn)
	}
	return page, nil
}

var nativeSlash = regexp.MustCompile(`^/[a-zA-Z][a-zA-Z0-9_:-]*(\s|$)`)

func isNativeCommand(text string) bool { return nativeSlash.MatchString(strings.TrimSpace(text)) }

func hasInputControl(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' || r == 127 }) >= 0
}

// Don't send text to an approval, login, or a draft already in the terminal.
// Native TUIs get just one submit, never the Claude paste retry sequence.
func (s *Server) nativeSend(w api.Work, req Send) (string, error) {
	a, ok := nativeAdapters[w.Agent]
	if !ok || !req.Enter || strings.TrimSpace(req.Text) == "" {
		return "", badRequest("a native chat message needs a supported agent and text")
	}
	if hasInputControl(req.Text) {
		return "", badRequest("unsupported control character in message")
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	current, err := s.Store.Get(w.ID)
	if err != nil {
		return "", err
	}
	if current.Status != api.StatusRunning || current.Agent != w.Agent || current.AgentSessionID != w.AgentSessionID ||
		(req.AgentSessionID != nil && *req.AgentSessionID != current.AgentSessionID) {
		return "", conflict("The conversation changed. Open Terminal to check it before sending.")
	}
	pane, err := s.agentPane(w)
	if err != nil {
		return "", err
	}
	command := isNativeCommand(req.Text)
	if command {
		switch strings.ToLower(strings.Fields(req.Text)[0]) {
		case "/new", "/resume", "/fork", "/clear", "/quit", "/exit":
			return "", badRequest("Start a new work or resume the conversation in Lasagna to keep Chat linked.")
		}
	}
	if command && strings.Contains(strings.TrimSpace(req.Text), "\n") {
		return "", badRequest("Send a slash command on one line.")
	}
	waiting, err := s.Store.NativeWaiting(w.ID)
	if err != nil {
		return "", err
	}
	// Commands affect the live terminal and must never run later.
	if command {
		if waiting {
			return "", conflict("Finish or cancel queued messages before running a command.")
		}
		screen, err := s.nativePrompt(pane, a)
		if err != nil {
			return "", conflict("Run this command when the agent is idle, or use Terminal.")
		}
		return "", s.submitCommand(w, pane, strings.TrimSpace(req.Text), screen)
	}
	panel := &s.chatLog(w.ID).panel
	panel.mu.Lock()
	panel.command = nil
	panel.mu.Unlock()
	if !waiting && s.messageReady(pane, w.Agent) {
		return "", s.submitNative(pane, req.Text)
	}
	if !req.QueueIfBusy || req.AgentSessionID == nil || w.AgentSessionID == "" || !strings.HasPrefix(pane, "%") {
		return "", conflict("Open Terminal to finish setup, answer a prompt, or clear the input before sending.")
	}
	id := randomHex(16)
	if err := s.Store.QueueNative(w, id, pane, req.Text); err != nil {
		return "", err
	}
	return id, nil
}

func (s *Server) submitNative(pane, text string) error {
	if err := s.paste(pane, text, false); err != nil {
		return err
	}
	time.Sleep(125 * time.Millisecond)
	if _, err := s.Tmux.Run("send-keys", "-t", pane, "Enter"); err != nil {
		return conflict("Could not confirm submission. Check Terminal before retrying.")
	}
	return nil
}

// Capture cursor and contents in one tmux command, preserving ANSI for Muse.
func (s *Server) composerScreen(pane string) (string, int, bool) {
	capture, err := s.Tmux.Run("-u", "display-message", "-p", "-t", pane, "#{cursor_x} #{pane_in_mode} #{cursor_y}", ";", "capture-pane", "-p", "-e", "-t", pane)
	cursor, screen, ok := strings.Cut(capture, "\n")
	y, positioned := strings.CutPrefix(cursor, "2 0 ")
	row, parseErr := strconv.Atoi(y)
	return screen, row, err == nil && ok && positioned && parseErr == nil
}

func (s *Server) messageReady(pane, agent string) bool {
	screen, row, ok := s.composerScreen(pane)
	if !ok {
		return false
	}
	if agent == "codex" {
		return codex.MessageReadyANSI(screen, row)
	}
	a, ok := nativeAdapters[agent]
	return ok && a.ready(screen)
}

// Slash commands and model switches require the idle prompt.
func (s *Server) nativePrompt(pane string, a nativeAdapter) (string, error) {
	screen, _, ok := s.composerScreen(pane)
	if !ok || !a.ready(screen) {
		return "", conflict("Open Terminal to finish setup, answer a prompt, or clear the input before sending.")
	}
	return chat.Strip(screen), nil
}

// Keep the current context gauge separate from transcript warnings. A token
// count can arrive with every request, even well below the warning threshold.
func (l *nativeLog) recordUsage(line []byte) {
	var r struct {
		Type        string
		Record      string `json:"record_type"`
		PayloadType string `json:"payload_type"`
		Stream      struct{ Kind string }
		Payload     struct {
			Type, Kind string
			Info       struct {
				Limit int64 `json:"model_context_window"`
				Last  struct {
					Used int64 `json:"input_tokens"`
				} `json:"last_token_usage"`
			}
			Record struct {
				Used  int64 `json:"used_tokens"`
				Limit int64 `json:"window_tokens"`
			}
		}
	}
	if json.Unmarshal(line, &r) != nil {
		return
	}
	var used, limit int64
	switch {
	case r.Type == "event_msg" && r.Payload.Type == "token_count":
		used, limit = r.Payload.Info.Last.Used, r.Payload.Info.Limit
	case r.Record == "event" && r.Stream.Kind == "session" && r.PayloadType == "context.usage" && r.Payload.Kind == "context_usage":
		used, limit = r.Payload.Record.Used, r.Payload.Record.Limit
	}
	if used > 0 && used <= limit && limit <= 1_000_000_000 {
		l.contextStatus = fmt.Sprintf("Context · %d%% used", used*100/limit)
	}
}
