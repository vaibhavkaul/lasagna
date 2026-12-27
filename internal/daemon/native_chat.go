package daemon

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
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
	retry         time.Time
	file          os.FileInfo
	offset        int64
	anchor        nativeLogAnchor
	replaced      bool
	items         []api.ChatItem
	turn          api.NativeTurn
	calls         map[string]int // transcript call ID -> stable position
}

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
		if working != nil {
			l.turn = api.NativeTurn{Session: session, Working: *working}
		}
		for i, item := range items {
			item.ID = fmt.Sprintf("%s:%d:%d", session, l.offset, i)
			pos := l.record(item)
			if pos >= 0 && pos < before {
				updated = append(updated, pos)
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

// record folds a terminal event into its start, including when both arrive
// in one read. Unpaired completions are common in recent Codex rollouts.
func (l *nativeLog) record(item api.ChatItem) int {
	pos := len(l.items)
	if item.Kind == api.ChatTools && len(item.Calls) == 1 && item.Calls[0].ID != "" {
		call := item.Calls[0]
		if l.calls == nil {
			l.calls = make(map[string]int)
		}
		if index, found := l.calls[call.ID]; found {
			first := l.items[index]
			start := first.Calls[0]
			if !start.Running || call.Running {
				return -1
			}
			pos = index
			item.ID = first.ID
			if item.TookMS == 0 {
				a, e1 := time.Parse(time.RFC3339Nano, first.At)
				b, e2 := time.Parse(time.RFC3339Nano, item.At)
				if e1 == nil && e2 == nil && b.After(a) {
					item.TookMS = b.Sub(a).Milliseconds()
				}
			}
			item.At, call.At = first.At, start.At
			if call.Tool == "" {
				call.Tool = start.Tool
			}
			if call.Summary == "" {
				call.Summary = start.Summary
			}
			if call.Path == "" {
				call.Path = start.Path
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
		}
		if call.Tool == "" {
			return -1 // An unnamed Muse result without a visible start.
		}
		item.Calls = []api.ChatCall{call}
		l.calls[call.ID] = pos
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
			Type: "chat", ID: w.ID, Items: page.Items, NativeTurn: status,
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
			s.emit(api.Event{Type: "chat", ID: w.ID, Items: changed[:freshTail], NativeTurn: status})
			changed = changed[freshTail:]
		}
		s.emit(api.Event{Type: "chat", ID: w.ID, Items: changed, NativeTurn: status})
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
	if l.native.turn.Session != "" {
		page.NativeTurn = new(l.native.turn)
	}
	return page, nil
}

var nativeSlash = regexp.MustCompile(`^/[a-zA-Z][a-zA-Z0-9_:-]*(\s|$)`)

func isNativeCommand(text string) bool { return nativeSlash.MatchString(strings.TrimSpace(text)) }

// Don't send text to an approval, login, or a draft already in the terminal.
// Native TUIs get just one submit, never the Claude paste retry sequence.
func (s *Server) nativeSend(w api.Work, req Send) (string, error) {
	a, ok := nativeAdapters[w.Agent]
	if !ok || !req.Enter || strings.TrimSpace(req.Text) == "" {
		return "", badRequest("a native chat message needs a supported agent and text")
	}
	if strings.IndexFunc(req.Text, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' || r == 127 }) >= 0 {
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
		if _, err := s.nativePrompt(pane, a); err != nil {
			return "", conflict("Run this command when the agent is idle, or use Terminal.")
		}
		return "", s.submitNative(pane, strings.TrimSpace(req.Text))
	}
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
