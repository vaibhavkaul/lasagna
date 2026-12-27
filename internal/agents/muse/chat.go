package muse

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

var sessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TranscriptPath resolves Muse's durable log for an exact, canonical session ID.
func TranscriptPath(home, id string) (string, error) {
	if !sessionID.MatchString(id) {
		return "", fmt.Errorf("invalid Muse session UUID %q", id)
	}
	root := os.Getenv("MUSE_SESSIONS_DIR")
	if !filepath.IsAbs(root) || filepath.Base(root) != "sessions" {
		data := museDataDirectory(home)
		if data == "" {
			return "", fmt.Errorf("Muse transcript requires an absolute home directory")
		}
		root = filepath.Join(data, "sessions")
	}

	var matches []string
	if id[14] == '7' {
		// Muse dates directories by the local creation date. The adjacent UTC
		// dates also cover sessions created under a different time zone.
		millis, _ := strconv.ParseInt(id[:8]+id[9:13], 16, 64)
		created := time.UnixMilli(millis).UTC()
		for _, delta := range []int{0, -1, 1} {
			day := created.AddDate(0, 0, delta).Format("2006/01/02")
			matches = append(matches, filepath.Join(root, day, id, "session.jsonl"))
		}
	} else {
		// Older UUIDs carry no creation timestamp. Match their exact IDs at
		// the expected depth. Callers can keep the path once it resolves.
		digit := "[0-9]"
		pattern := strings.Repeat(digit, 4) + "/" + digit + digit + "/" + digit + digit + "/" + id + "/session.jsonl"
		found, err := fs.Glob(os.DirFS(root), pattern)
		if err != nil {
			return "", err
		}
		for _, path := range found {
			matches = append(matches, filepath.Join(root, path))
		}
	}

	var found string
	for _, path := range matches {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || found != "" {
			return "", fmt.Errorf("ambiguous or non-regular Muse transcript for %s", id)
		}
		found = path
	}
	if found == "" {
		return "", fmt.Errorf("Muse transcript for %s: %w", id, fs.ErrNotExist)
	}
	return found, nil
}

type logRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RecordType    string `json:"record_type"`
	Durability    string `json:"durability"`
	RecordedAt    int64  `json:"recorded_at"`
	Stream        struct {
		Kind string `json:"kind"`
	} `json:"stream"`
	PayloadType    string          `json:"payload_type"`
	PayloadVersion int             `json:"payload_schema_version"`
	Payload        json.RawMessage `json:"payload"`
}

// ChatLine returns the visible chat items from one complete Muse log line.
func ChatLine(line []byte) []api.ChatItem {
	items, _ := ChatRecord(line)
	return items
}

// ChatRecord reads the visible items and the last explicit turn status from
// one complete physical line. Other records, such as model input and output
// traces, can repeat the prompt and response.
func ChatRecord(line []byte) ([]api.ChatItem, *bool) {
	return ChatRecordWithContext(line, &chat.ContextUsage{})
}

// ChatRecordWithContext also tracks the latest reading in transcript order.
func ChatRecordWithContext(line []byte, usage *chat.ContextUsage) ([]api.ChatItem, *bool) {
	var entry struct {
		logRecord
		RetainedFrame string `json:"retained_frame"`
		FrameVersion  int    `json:"frame_schema_version"`
		Children      []struct {
			Record string `json:"record_json"`
		} `json:"children"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return nil, nil
	}
	if entry.RetainedFrame == "" {
		item, working := entry.chatEvent(usage)
		if item.Kind != "" {
			return []api.ChatItem{item}, working
		}
		return nil, working
	}
	if entry.FrameVersion != 1 {
		return nil, nil
	}
	// A retained transaction stores its ordered records as JSON strings on
	// a single line. Apply the same allowlist to each child.
	var items []api.ChatItem
	var working *bool
	for _, child := range entry.Children {
		var record logRecord
		if json.Unmarshal([]byte(child.Record), &record) == nil {
			item, status := record.chatEvent(usage)
			if item.Kind != "" {
				items = append(items, item)
			}
			if status != nil {
				working = status
			}
		}
	}
	return items, working
}

func (r logRecord) chatEvent(usage *chat.ContextUsage) (api.ChatItem, *bool) {
	if r.SchemaVersion != 1 || r.RecordType != "event" || r.Durability != "durable" || r.Stream.Kind != "session" {
		return api.ChatItem{}, nil
	}
	item := api.ChatItem{}
	if r.RecordedAt > 0 {
		item.At = time.UnixMicro(r.RecordedAt).UTC().Format(time.RFC3339Nano)
	}
	switch {
	case r.PayloadVersion == 1 && (r.PayloadType == "user_shell.command" || r.PayloadType == "user_shell.result"):
		return r.userShell(item), nil
	case r.PayloadVersion == 1 && (r.PayloadType == "tool_batch.effect.started" || r.PayloadType == "tool_batch.effect.terminal"):
		return r.toolEffect(item), nil
	case r.PayloadVersion == 4 && r.PayloadType == "subagent.control.spawn_accepted",
		r.PayloadVersion == 2 && r.PayloadType == "subagent.control.result_ready":
		return r.subagentActivity(item), nil
	case r.PayloadVersion == 1 && (r.PayloadType == "runtime.session" || r.PayloadType == "runtime.session.task"):
	case r.PayloadVersion == 1:
		return r.sessionActivity(item, usage), nil
	default:
		return api.ChatItem{}, nil
	}
	var payload struct {
		Kind   string `json:"kind"`
		TaskID string `json:"task_id"`
		Event  struct {
			Kind        string           `json:"kind"`
			TaskID      string           `json:"task_id"`
			Terminal    string           `json:"terminal"`
			Prompt      string           `json:"prompt"`
			Text        string           `json:"text"`
			Phase       string           `json:"phase"`
			Mode        string           `json:"mode"`
			Items       []museTodo       `json:"items"`
			Inputs      []museInputEvent `json:"tool_calls"`
			Chunk       string           `json:"chunk"`
			FinalResult bool             `json:"final_result"`
		} `json:"event"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil {
		return api.ChatItem{}, nil
	}
	event := payload.Event
	if payload.Kind == "task" {
		id := firstMuseText(event.TaskID, payload.TaskID)
		switch event.Kind {
		case "output":
			return museTaskOutput(item, id, event.Chunk, event.FinalResult), nil
		case "completed", "cancelled", "failed", "timed_out":
			return museTaskTerminal(item, id, event.Kind), nil
		}
	}
	if payload.Kind == "task_backgrounded" || (payload.Kind == "task" || payload.Kind == "run") && event.Kind == "task_backgrounded" {
		id := firstMuseText(event.TaskID, payload.TaskID)
		if effectID.MatchString(id) {
			item.Kind = api.ChatTools
			item.Calls = []api.ChatCall{{ID: "task:" + id, At: item.At, Running: true, Background: true}}
			return item, nil
		}
	}
	if payload.Kind != "run" {
		return api.ChatItem{}, nil
	}
	var working *bool
	switch event.Kind {
	case "started":
		working = new(true)
		if strings.TrimSpace(event.Prompt) == "" {
			if event.Mode == "plan" {
				item.Kind, item.Text = api.ChatNote, "Plan mode"
				return item, working
			}
			return api.ChatItem{}, working
		}
		item.Kind, item.Text = api.ChatUser, event.Prompt
	case "terminal":
		switch event.Terminal {
		case "cancelled":
			item.Kind, item.Text = api.ChatNote, "Turn interrupted"
		case "failed":
			item.Kind, item.Text = api.ChatNote, chat.TurnFailure(string(r.Payload))
		}
		return item, new(false)
	case "assistant_message_committed":
		if strings.TrimSpace(event.Text) == "" || (event.Phase != "" && event.Phase != "commentary" && event.Phase != "final_answer") {
			return api.ChatItem{}, nil
		}
		item.Kind, item.Markdown = api.ChatAssistant, event.Text
	case "todo_snapshot_updated":
		if plan := musePlan(event.Items); plan != "" {
			item.Kind, item.Text = api.ChatNote, plan
		}
	case "assistant_tool_calls_committed":
		return museInputs(item, event.Inputs), nil
	default:
		return api.ChatItem{}, nil
	}
	return item, working
}

// Muse mirrors the shell's task lifecycle in run records. These dedicated
// events have enough metadata to identify the action and its result.
func (r logRecord) userShell(item api.ChatItem) api.ChatItem {
	var payload struct {
		Kind   string `json:"kind"`
		Record struct {
			ID         string          `json:"command_id"`
			Status     string          `json:"terminal_state"`
			ExitCode   *int            `json:"exit_code"`
			TookMS     int64           `json:"duration_ms"`
			Command    json.RawMessage `json:"command_text"`
			Output     string          `json:"visible_output"`
			Background bool            `json:"background"`
		} `json:"record"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil || !sessionID.MatchString(payload.Record.ID) {
		return api.ChatItem{}
	}
	event := payload.Record
	call := api.ChatCall{ID: "user-shell:" + event.ID, Tool: "Bash", At: item.At, Background: event.Background}
	switch {
	case r.PayloadType == "user_shell.command" && payload.Kind == "user_shell_command":
		call.Summary, call.Running = "Terminal command", true
		call.Detail = chat.ActivitySection("Command", chat.ActivityCommand(event.Command))
	case r.PayloadType == "user_shell.result" && payload.Kind == "user_shell_result":
		switch event.Status {
		case "completed":
			call.OK, call.Summary = true, "Terminal command"
		case "failed":
			call.Summary = "Terminal command failed"
		case "cancelled":
			call.Summary = "Terminal command cancelled"
		case "timed_out":
			call.Summary = "Terminal command timed out"
		case "rejected":
			call.Summary = "Terminal command rejected"
		default:
			return api.ChatItem{}
		}
		if event.ExitCode != nil {
			call.ExitCode = event.ExitCode
			call.Summary += " · exit code " + strconv.Itoa(*event.ExitCode)
		}
		item.TookMS = max(event.TookMS, 0)
		call.Detail = chat.ActivitySection("Output", chat.ActivityText(event.Output))
	default:
		return api.ChatItem{}
	}
	item.Kind, item.Calls = api.ChatTools, []api.ChatCall{call}
	return item
}

// ChatReady recognizes the bottom of an idle Muse pane from plain tmux
// capture-pane output. An unrecognized layout leaves input in the terminal.
func ChatReady(screen string) bool {
	screen = withoutTaskDock(screen, screen)
	lines := strings.Split(strings.TrimRight(screen, " \t\r\n"), "\n")
	if len(lines) < 4 {
		return false
	}
	bottom := len(lines) - 4
	header, prompt, rule, footer := lines[bottom], lines[bottom+1], lines[bottom+2], lines[bottom+3]
	if !composerHeader(strings.TrimSpace(header)) || !emptyComposer(strings.TrimSpace(prompt)) || !composerRule(strings.TrimSpace(rule)) {
		return false
	}
	if footerModel(footer) == "" {
		return false
	}
	for _, line := range lines[max(0, bottom-12):bottom] {
		text := strings.ToLower(strings.TrimSpace(line))
		switch {
		case strings.Contains(text, "esc to interrupt"),
			strings.Contains(text, "checking that the task is finished"),
			strings.Contains(text, "do you trust this workspace"),
			strings.Contains(text, "press enter to confirm"),
			strings.Contains(text, "returning to the main chat"),
			strings.HasPrefix(text, "── side chat"):
			return false
		}
	}
	return true
}

var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// ChatReadyANSI also verifies the text of a rotating composer hint is painted
// in Muse's placeholder foreground. The daemon still checks cursor position.
func ChatReadyANSI(screen string) bool {
	plain := chat.Strip(screen)
	screen = withoutTaskDock(screen, plain)
	if !ChatReady(plain) {
		return false
	}
	lines := strings.Split(screen, "\n")
	for len(lines) > 0 && strings.TrimSpace(chat.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 4 {
		return false
	}
	prompt := lines[len(lines)-3]
	if strings.TrimSpace(chat.Strip(prompt)) == "❯" {
		return true
	}
	_, styled, _ := strings.Cut(prompt, "❯")
	for _, loc := range sgr.FindAllStringIndex(styled, -1) {
		if strings.TrimSpace(chat.Strip(styled[:loc[0]])) != "" {
			return false
		}
		params := strings.TrimSuffix(styled[loc[0]+2:loc[1]], "m")
		if params != "2" && params != "0;2" && params != "38;5;242" && params != "38;2;103;108;116" && !strings.HasSuffix(params, ";38;2;103;108;116") {
			continue
		}
		text := styled[loc[1]:]
		painted, _, _ := strings.Cut(text, "\x1b")
		return builtInHint(strings.TrimSpace(painted)) && strings.TrimSpace(chat.Strip(text)) == strings.TrimSpace(painted)
	}
	return false
}

func emptyComposer(prompt string) bool {
	if prompt == "❯" {
		return true
	}
	hint, ok := strings.CutPrefix(prompt, "❯ ")
	return ok && builtInHint(hint)
}

func builtInHint(text string) bool {
	switch text {
	case "Ask to monitor a running build or log and get pinged on changes",
		"/goal pins a session objective with a progress bar",
		"/fork branches the conversation from the latest point",
		"/side asks a quick question without touching this thread",
		"/resume reopens a past session (--last for the latest)",
		"Press ? on an empty composer to see keyboard shortcuts",
		"Press Ctrl+O to expand collapsed tool output",
		"Start a message with ! to run a shell command yourself",
		"Ask to 'use a workflow' to fan out parallel agents on big tasks",
		"Say 'use a workflow' to fan out agents on big tasks":
		return true
	default:
		return false
	}
}

func composerHeader(line string) bool {
	if composerRule(line) {
		return true
	}
	// Muse shows this shortcut above an idle composer after tool use.
	if rest, ok := strings.CutPrefix(line, "── ctrl+o to expand "); ok {
		return composerRule(rest)
	}
	if !strings.HasPrefix(line, "── Voice input (") {
		return false
	}
	_, rest, found := strings.Cut(line, " to start) ")
	rest = strings.TrimPrefix(rest, "· ctrl+o to expand ")
	return found && composerRule(rest)
}

func composerRule(line string) bool {
	return strings.HasPrefix(line, "──") && strings.Trim(line, "─") == ""
}

// InterruptReadyANSI requires a live progress footer and an empty composer.
// Escape also dismisses menus and drafts, so a transcript flag alone is
// insufficient to offer interruption.
func InterruptReadyANSI(screen string) bool {
	lines := strings.Split(strings.TrimRight(screen, "\r\n \t"), "\n")
	if len(lines) < 5 {
		return false
	}
	start := len(lines) - 4
	for i := start - 1; i >= max(0, start-6); i-- {
		line := strings.TrimSpace(chat.Strip(lines[i]))
		if line == "" || strings.HasPrefix(line, "└") {
			continue
		}
		if !strings.HasPrefix(line, "◆ ") || !strings.HasSuffix(line, "esc to interrupt)") {
			return false
		}
		return ChatReadyANSI(strings.Join(lines[start:], "\n"))
	}
	return false
}
