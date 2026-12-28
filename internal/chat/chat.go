// Package chat reads a work's agent as a conversation: its Claude Code
// transcript (JSON lines) turned into chat items, and the dialog its screen
// shows (dialog.go).
package chat

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Parse reads a whole transcript into chat items, oldest first.
func Parse(r io.Reader) []api.ChatItem {
	p := NewParser()
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			p.Line(line)
		}
		if err != nil {
			return p.Items()
		}
	}
}

// Parser turns transcript lines into chat items as they come. An item can
// still change after it was made: a group of tool calls grows until
// something else is said, a call gets its result, a question its answer.
type Parser struct {
	items []*entry
	// open is the group of tool calls still growing, or nil.
	open *entry
	// calls finds a call's group and place by its tool_use id, and
	// questions the items a question tool call made.
	calls     map[string]callRef
	questions map[string][]*entry
	// changed are the items made or changed since the last Changed.
	changed map[*entry]bool
	// sidechain reads a subagent's own transcript, whose lines are all
	// sidechain lines.
	sidechain bool
	// model is the model the latest assistant message came from.
	model string
	// first and last are the times of the first and latest line read.
	first, last time.Time
	// agents are subagents told before the call that started them was
	// read, by that call's tool_use id.
	agents map[string]api.ChatAgent
	// helpers finds the call that started a brigade run by the run's id,
	// and waits the run a wait call waits on, by its tool_use id.
	helpers map[string]callRef
	waits   map[string]string
	// queued is Claude's queue of messages for later, oldest first, and
	// absorbed the queue commands Claude took mid-turn, whose
	// queued_command attachment is then already shown.
	queued   []queuedMsg
	absorbed map[string]bool
}

// queuedMsg is one message in Claude's queue. e is its item, nil for one
// that isn't the user's (a task notification, another session's message).
type queuedMsg struct {
	content string
	e       *entry
}

type entry struct {
	item api.ChatItem
	// first and last are a tool group's first call and latest result.
	first, last time.Time
	// msg is an assistant message's id: its text blocks come as lines of
	// their own and make one item.
	msg string
}

type callRef struct {
	e *entry
	n int
}

// NewParser returns a parser with nothing read yet.
func NewParser() *Parser {
	return &Parser{calls: map[string]callRef{}, questions: map[string][]*entry{}, changed: map[*entry]bool{},
		agents: map[string]api.ChatAgent{}, helpers: map[string]callRef{}, waits: map[string]string{},
		absorbed: map[string]bool{}}
}

// NewAgentParser returns a parser for a subagent's own transcript.
func NewAgentParser() *Parser {
	p := NewParser()
	p.sidechain = true
	return p
}

// line is the part of a transcript line the parser reads.
type line struct {
	Type             string `json:"type"`
	Subtype          string `json:"subtype"`
	UUID             string `json:"uuid"`
	Timestamp        string `json:"timestamp"`
	IsSidechain      bool   `json:"isSidechain"`
	IsMeta           bool   `json:"isMeta"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	VisibleOnly      bool   `json:"isVisibleInTranscriptOnly"`
	Message          struct {
		ID      string          `json:"id"`
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	// ToolUseResult is what Claude Code kept of a tool's result: for a file
	// edit, its patch.
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	// Operation, Content, Reason and CommandUUID are a queue-operation
	// line's: a message typed while Claude works, queued or taken.
	Operation   string `json:"operation"`
	Content     string `json:"content"`
	Reason      string `json:"reason"`
	CommandUUID string `json:"commandUuid"`
	// Attachment is an attachment line's. A queued_command one is a
	// queued message Claude took mid-turn: its only record as a message.
	Attachment struct {
		Type        string `json:"type"`
		Prompt      string `json:"prompt"`
		CommandMode string `json:"commandMode"`
		SourceUUID  string `json:"source_uuid"`
		Origin      struct {
			Kind string `json:"kind"`
		} `json:"origin"`
	} `json:"attachment"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	// Content is a tool result's: a string, or text blocks.
	Content json.RawMessage `json:"content"`
}

// Line reads one transcript line. Lines it doesn't know, or can't read,
// are skipped.
func (p *Parser) Line(b []byte) {
	var l line
	if json.Unmarshal(b, &l) != nil {
		return
	}
	// Queue lines have no uuid, and Claude writes them for the main
	// conversation only.
	if l.Type == "queue-operation" {
		if !p.sidechain {
			at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
			p.queue(l, at)
		}
		return
	}
	if l.UUID == "" {
		return
	}
	// A subagent's own lines belong to the call that started it, which is
	// already one call of its group. Its own transcript is read apart.
	if l.IsSidechain != p.sidechain {
		return
	}
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	if !at.IsZero() {
		if p.first.IsZero() {
			p.first = at
		}
		if at.After(p.last) {
			p.last = at
		}
	}
	switch l.Type {
	case "system":
		if l.Subtype == "compact_boundary" {
			p.note(l.UUID, at, "Context compacted")
		}
	case "assistant":
		p.assistant(l, at)
	case "user":
		p.user(l, at)
	case "attachment":
		p.taken(l, at)
	}
}

// queue follows Claude's queue of messages typed while it works. A queued
// message shows as a user message marked queued, where it was typed. Taken
// mid-turn it stays there as an ordinary message. Taken back, or sent as a
// turn of its own (whose user line comes next), it is withdrawn.
func (p *Parser) queue(l line, at time.Time) {
	switch l.Operation {
	case "enqueue":
		m := queuedMsg{content: l.Content}
		text := strings.TrimSpace(pastedTag.ReplaceAllString(l.Content, ""))
		// Task notifications and messages from other sessions are queued
		// too, as tags: not the user's words.
		if text != "" && !strings.HasPrefix(text, "<") {
			sum := sha256.Sum256([]byte(l.Timestamp + "\x00" + l.Content))
			p.open = nil
			m.e = p.add(&entry{item: api.ChatItem{ID: "queued-" + hex.EncodeToString(sum[:8]), Kind: api.ChatUser, At: stamp(at),
				Text: text, Queue: api.ChatQueued}})
		}
		p.queued = append(p.queued, m)
	case "dequeue":
		// The oldest goes in as a turn of its own, with a user line.
		if len(p.queued) > 0 {
			p.settle(p.queued[0].e, api.ChatWithdrawn)
			p.queued = p.queued[1:]
		}
	case "popAll", "clear":
		for _, m := range p.queued {
			p.settle(m.e, api.ChatWithdrawn)
		}
		p.queued = nil
	default:
		for i, m := range p.queued {
			if m.content != l.Content {
				continue
			}
			p.queued = slices.Delete(p.queued, i, i+1)
			if l.Reason == "absorbed_mid_turn" {
				p.settle(m.e, "")
				if l.CommandUUID != "" {
					p.absorbed[l.CommandUUID] = true
				}
			} else {
				p.settle(m.e, api.ChatWithdrawn)
			}
			return
		}
	}
}

func (p *Parser) settle(e *entry, queue string) {
	if e == nil {
		return
	}
	if queue == api.ChatWithdrawn {
		e.item.Kind, queue = api.ChatWithdrawn, ""
	}
	e.item.Queue = queue
	p.changed[e] = true
}

// taken shows a message Claude took mid-turn that no queue line showed
// already, such as one from before Claude wrote queue lines.
func (p *Parser) taken(l line, at time.Time) {
	a := l.Attachment
	if a.Type != "queued_command" || a.CommandMode != "prompt" || (a.Origin.Kind != "" && a.Origin.Kind != "human") ||
		p.absorbed[a.SourceUUID] {
		return
	}
	text := strings.TrimSpace(pastedTag.ReplaceAllString(a.Prompt, ""))
	if text == "" || strings.HasPrefix(text, "<") {
		return
	}
	p.open = nil
	p.add(&entry{item: api.ChatItem{ID: l.UUID, Kind: api.ChatUser, At: stamp(at), Text: text}})
}

func (p *Parser) add(e *entry) *entry {
	p.items = append(p.items, e)
	p.changed[e] = true
	return e
}

func (p *Parser) note(id string, at time.Time, text string) {
	p.open = nil
	p.add(&entry{item: api.ChatItem{ID: id, Kind: api.ChatNote, At: stamp(at), Text: text}})
}

func (p *Parser) assistant(l line, at time.Time) {
	if m := l.Message.Model; m != "" && !strings.HasPrefix(m, "<") {
		p.model = m
	}
	var blocks []block
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return
	}
	for i, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			p.open = nil
			// Another block of the message just said: the same item.
			if n := len(p.items); n > 0 && l.Message.ID != "" {
				if last := p.items[n-1]; last.item.Kind == api.ChatAssistant && last.msg == l.Message.ID {
					last.item.Markdown += "\n\n" + b.Text
					p.changed[last] = true
					continue
				}
			}
			p.add(&entry{item: api.ChatItem{ID: blockID(l.UUID, i, blocks), Kind: api.ChatAssistant, At: stamp(at), Markdown: b.Text},
				msg: l.Message.ID})
		case "tool_use":
			if b.Name == "AskUserQuestion" {
				p.question(l, i, blocks, b, at)
				continue
			}
			if p.open == nil {
				p.open = p.add(&entry{item: api.ChatItem{ID: blockID(l.UUID, i, blocks), Kind: api.ChatTools, At: stamp(at)},
					first: at, last: at})
			}
			g := p.open
			call := api.ChatCall{ID: b.ID, Tool: b.Name, Summary: Summary(b.Name, b.Input), Running: true, At: stamp(at), Path: editPath(b.Name, b.Input)}
			call.Presentation = ArtifactPresentation(b.Name, b.Input)
			if a, ok := p.agents[b.ID]; ok {
				call.Agent = &a
				delete(p.agents, b.ID)
			}
			if h := helperStart(b.Name, b.Input); h != nil {
				call.Helper = h
			}
			if run := helperWait(b.Name, b.Input); run != "" {
				p.waits[b.ID] = run
			}
			g.item.Calls = append(g.item.Calls, call)
			p.calls[b.ID] = callRef{e: g, n: len(g.item.Calls) - 1}
			p.changed[g] = true
		}
	}
}

// blockID is the id of the item block i of a line starts: the line's uuid,
// with the block's place added when the line holds more than one block
// that makes an item.
func blockID(uuid string, i int, blocks []block) string {
	n := 0
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "tool_use" {
			n++
		}
	}
	if n <= 1 || i == 0 {
		return uuid
	}
	return uuid + "-" + strconv.Itoa(i)
}

// question turns an AskUserQuestion call into one item per question.
func (p *Parser) question(l line, i int, blocks []block, b block, at time.Time) {
	p.open = nil
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(b.Input, &in)
	id := blockID(l.UUID, i, blocks)
	for n, q := range in.Questions {
		item := api.ChatItem{ID: id, Kind: api.ChatQuestion, At: stamp(at), Prompt: q.Question, Multi: q.MultiSelect, Options: []string{}}
		if n > 0 {
			item.ID = id + "-q" + strconv.Itoa(n+1)
		}
		for _, o := range q.Options {
			item.Options = append(item.Options, o.Label)
		}
		p.questions[b.ID] = append(p.questions[b.ID], p.add(&entry{item: item}))
	}
}

// commandTag reads a slash command the user typed, as Claude Code writes
// it: <command-name>/x</command-name> and its <command-args>.
// pastedTag is the wrapper Claude Code puts around a long paste.
var pastedTag = regexp.MustCompile(`</?pasted_content(?:\s+id="[^"]*")?>`)

var commandTag = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>`)
var argsTag = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)

func (p *Parser) user(l line, at time.Time) {
	if l.IsMeta || l.IsCompactSummary || l.VisibleOnly {
		return
	}
	var text []string
	images := 0
	var s string
	if json.Unmarshal(l.Message.Content, &s) == nil {
		text = append(text, s)
	} else {
		var blocks []block
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return
		}
		results := 0
		for _, b := range blocks {
			if b.Type == "tool_result" {
				results++
			}
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				text = append(text, b.Text)
			case "image":
				images++
			case "tool_result":
				// The line's toolUseResult is its one result's.
				var kept json.RawMessage
				if results == 1 {
					kept = l.ToolUseResult
				}
				p.result(b, kept, at)
			}
		}
	}
	var said []string
	for _, t := range text {
		// Claude Code 2.1.346 on keeps a long paste as
		// <pasted_content id="N">…</pasted_content>: the user's own words.
		t = strings.TrimSpace(pastedTag.ReplaceAllString(t, ""))
		switch {
		case t == "":
		case strings.HasPrefix(t, "[Request interrupted by user"):
			p.note(l.UUID, at, "Interrupted")
			return
		case strings.HasPrefix(t, "<command-name>") || strings.HasPrefix(t, "<command-message>"):
			if m := commandTag.FindStringSubmatch(t); m != nil {
				cmd := strings.TrimSpace(m[1])
				if a := argsTag.FindStringSubmatch(t); a != nil && strings.TrimSpace(a[1]) != "" {
					cmd += " " + strings.TrimSpace(a[1])
				}
				said = append(said, cmd)
			}
		case strings.HasPrefix(t, "<"):
			// Command output, reminders and hook output, not the user's words.
		default:
			said = append(said, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), oldReminder)))
		}
	}
	if len(said) == 0 && images == 0 {
		return
	}
	p.open = nil
	p.add(&entry{item: api.ChatItem{ID: l.UUID, Kind: api.ChatUser, At: stamp(at), Text: strings.Join(said, "\n\n"), Images: images}})
}

// result records a tool call's result on its call, or a question's answer.
// kept is what Claude Code kept of the result, if known.
func (p *Parser) result(b block, kept json.RawMessage, at time.Time) {
	if qs, ok := p.questions[b.ToolUseID]; ok {
		for _, q := range qs {
			q.item.Answered = true
			p.changed[q] = true
		}
		return
	}
	ref, ok := p.calls[b.ToolUseID]
	if !ok {
		return
	}
	c := &ref.e.item.Calls[ref.n]
	c.OK, c.Running = !b.IsError, false
	if c.OK {
		c.PresentedVersion = claudeArtifactPresentedVersion(c.Tool, b.Content)
	}
	if c.Helper != nil || p.waits[b.ToolUseID] != "" {
		p.helperResult(ref, b, at)
	}
	if c.Path != "" && c.OK {
		c.Added, c.Removed = editLines(kept)
	}
	if at.After(ref.e.last) {
		ref.e.last = at
	}
	ref.e.item.TookMS = ref.e.last.Sub(ref.e.first).Milliseconds()
	p.changed[ref.e] = true
}

// Items is every item read so far, oldest first.
func (p *Parser) Items() []api.ChatItem {
	out := make([]api.ChatItem, 0, len(p.items))
	for _, e := range p.items {
		out = append(out, Capped(e.item))
	}
	return out
}

// Changed is the items made or changed since it was last called, oldest
// first.
func (p *Parser) Changed() []api.ChatItem {
	var out []api.ChatItem
	for _, e := range p.items {
		if p.changed[e] {
			out = append(out, Capped(e.item))
		}
	}
	p.changed = map[*entry]bool{}
	return out
}

// Len is how many items were read.
func (p *Parser) Len() int { return len(p.items) }

// Model is the model the latest assistant message came from, or "".
func (p *Parser) Model() string { return p.model }

// SetAgent puts a subagent's run on the Task or Agent call that started
// it, by that call's tool_use id. A call not read yet gets it when it is.
func (p *Parser) SetAgent(toolUseID string, a api.ChatAgent) {
	ref, ok := p.calls[toolUseID]
	if !ok {
		p.agents[toolUseID] = a
		return
	}
	c := &ref.e.item.Calls[ref.n]
	if c.Agent != nil && agentEqual(*c.Agent, a) {
		return
	}
	c.Agent = &a
	p.changed[ref.e] = true
}

func agentEqual(a, b api.ChatAgent) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Agent is a subagent's run as its own transcript tells it so far: every
// tool call it made (the latest api.MaxAgentCalls), and from its first line
// to its latest. Running is set while one of its calls has no result.
func (p *Parser) Agent() api.ChatAgent {
	a := api.ChatAgent{Calls: []api.ChatCall{}}
	for _, e := range p.items {
		for _, c := range e.item.Calls {
			c.Agent = nil
			a.Calls = append(a.Calls, c)
			if c.Running {
				a.Running = true
			}
		}
	}
	if n := len(a.Calls); n > api.MaxAgentCalls {
		a.More = n - api.MaxAgentCalls
		a.Calls = a.Calls[a.More:]
	}
	if !p.first.IsZero() {
		a.TookMS = p.last.Sub(p.first).Milliseconds()
	}
	return a
}

// editPath is the file a tool call edits, or "" for a call that edits
// none.
func editPath(tool string, input json.RawMessage) string {
	switch tool {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
	default:
		return ""
	}
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	}
	_ = json.Unmarshal(input, &in)
	if in.FilePath != "" {
		return in.FilePath
	}
	return in.NotebookPath
}

// editLines counts the lines a file edit added and removed, from the patch
// Claude Code kept of it, or for a new file, its content.
func editLines(kept json.RawMessage) (added, removed int) {
	var r struct {
		Type    string `json:"type"`
		Content string `json:"content"`
		Patch   []struct {
			Lines []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	if json.Unmarshal(kept, &r) != nil {
		return 0, 0
	}
	for _, h := range r.Patch {
		for _, l := range h.Lines {
			switch {
			case strings.HasPrefix(l, "+"):
				added++
			case strings.HasPrefix(l, "-"):
				removed++
			}
		}
	}
	if len(r.Patch) == 0 && r.Type == "create" && r.Content != "" {
		added = strings.Count(strings.TrimSuffix(r.Content, "\n"), "\n") + 1
	}
	return added, removed
}

// Page is the limit items before the one with id after (the newest limit
// when after is empty), oldest first, and the cursor for the page before
// it: its oldest item's id, or "" when nothing is older.
func Page(items []api.ChatItem, after string, limit int) api.ChatPage {
	if limit <= 0 {
		limit = 200
	}
	end := len(items)
	if after != "" {
		end = 0
		for i, it := range items {
			if it.ID == after {
				end = i
				break
			}
		}
	}
	start := max(end-limit, 0)
	page := api.ChatPage{Items: append([]api.ChatItem{}, items[start:end]...)}
	if start > 0 {
		page.Cursor = items[start].ID
	}
	return page
}

// stamp is a time as the chat gives it: RFC 3339, in UTC, to the second.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// summaryLen is the most of a tool's input a call shows.
const summaryLen = 120

// Summary is a tool call's main input on one line, cut to 120 characters:
// a command, a path, a pattern or a query.
func Summary(tool string, input json.RawMessage) string {
	if tool == ArtifactPresentationTool {
		return ""
	}
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	var s string
	switch tool {
	case "Bash":
		s = str("command")
	case "Edit", "MultiEdit", "Write", "Read", "NotebookEdit":
		s = str("file_path")
		if s == "" {
			s = str("notebook_path")
		}
	case "Grep", "Glob":
		s = str("pattern")
		if s == "" {
			s = str("path")
		}
	case "Agent", "Task":
		s = str("description")
	case "WebFetch":
		s = str("url")
	case "Skill":
		s = str("skill")
	}
	if s == "" {
		for _, k := range []string{"description", "query", "url", "path", "file_path", "command", "pattern", "name", "title", "prompt"} {
			if s = str(k); s != "" {
				break
			}
		}
	}
	if s == "" {
		// Anything else: its first string input, by name.
		keys := make([]string, 0, len(in))
		for k := range in {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s = str(k); s != "" {
				break
			}
		}
	}
	return cut(strings.Join(strings.Fields(s), " "), summaryLen)
}

// cut shortens s to n characters, ending with … when cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// Capped is it cut to fit api.MaxChatItem: its longest text is shortened,
// and a group of more calls than fit keeps its first ones.
func Capped(it api.ChatItem) api.ChatItem {
	for {
		b, _ := json.Marshal(it)
		if len(b) <= api.MaxChatItem {
			return it
		}
		it.Truncated = true
		var longest *string
		for _, f := range []*string{&it.Markdown, &it.Text, &it.Prompt} {
			if longest == nil || len(*f) > len(*longest) {
				longest = f
			}
		}
		over := len(b) - api.MaxChatItem + 64
		switch {
		case len(*longest) > 0:
			keep := max(len(*longest)-over, 0)
			for keep > 0 && !utf8.RuneStart((*longest)[keep]) {
				keep--
			}
			*longest = (*longest)[:keep]
		case len(it.Calls) > 1:
			it.Calls = it.Calls[:len(it.Calls)*9/10]
		default:
			return it
		}
	}
}

// oldReminder is the tail Lasagna added to a work's first message before
// v0.3.2. It's instructions
// for the agent, not the user's words, so the chat leaves it out.
const oldReminder = "Use the lasagna tools (work_get) to see this work's tickets and repos. Keep the work's links complete without being asked: pr_link a PR you push to, sync, fix or merge for it, ticket_link a ticket you work from or change, link_add a doc you read or write for it."
