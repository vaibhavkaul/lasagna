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
)

var sessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TranscriptPath resolves Muse's durable log for an exact, canonical session ID.
func TranscriptPath(home, id string) (string, error) {
	if !sessionID.MatchString(id) {
		return "", fmt.Errorf("invalid Muse session UUID %q", id)
	}
	root := os.Getenv("MUSE_SESSIONS_DIR")
	if !filepath.IsAbs(root) || filepath.Base(root) != "sessions" {
		data := os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(data) {
			if !filepath.IsAbs(home) {
				return "", fmt.Errorf("Muse transcript requires an absolute home directory")
			}
			data = filepath.Join(home, ".local", "share")
		}
		root = filepath.Join(data, "muse", "sessions")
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

// ChatLine reads one complete physical line from Muse's session log. The same
// prompt and response also appear in other records, including model input and
// output traces. Only the session's visible run events are surfaced here.
func ChatLine(line []byte) []api.ChatItem {
	var entry struct {
		logRecord
		RetainedFrame string `json:"retained_frame"`
		FrameVersion  int    `json:"frame_schema_version"`
		Children      []struct {
			Record string `json:"record_json"`
		} `json:"children"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return nil
	}
	if entry.RetainedFrame == "" {
		if item, ok := entry.chatItem(); ok {
			return []api.ChatItem{item}
		}
		return nil
	}
	if entry.FrameVersion != 1 {
		return nil
	}
	// A retained transaction stores its ordered records as JSON strings on
	// a single line. Apply the same allowlist to each child.
	var items []api.ChatItem
	for _, child := range entry.Children {
		var record logRecord
		if json.Unmarshal([]byte(child.Record), &record) == nil {
			if item, ok := record.chatItem(); ok {
				items = append(items, item)
			}
		}
	}
	return items
}

func (r logRecord) chatItem() (api.ChatItem, bool) {
	if r.SchemaVersion != 1 || r.RecordType != "event" || r.Durability != "durable" || r.Stream.Kind != "session" || r.PayloadType != "runtime.session" || r.PayloadVersion != 1 {
		return api.ChatItem{}, false
	}
	var payload struct {
		Kind  string `json:"kind"`
		Event struct {
			Kind   string `json:"kind"`
			Prompt string `json:"prompt"`
			Text   string `json:"text"`
			Phase  string `json:"phase"`
		} `json:"event"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil || payload.Kind != "run" {
		return api.ChatItem{}, false
	}
	item := api.ChatItem{}
	event := payload.Event
	switch event.Kind {
	case "started":
		if strings.TrimSpace(event.Prompt) == "" {
			return api.ChatItem{}, false
		}
		item.Kind, item.Text = api.ChatUser, event.Prompt
	case "assistant_message_committed":
		if strings.TrimSpace(event.Text) == "" || (event.Phase != "" && event.Phase != "commentary" && event.Phase != "final_answer") {
			return api.ChatItem{}, false
		}
		item.Kind, item.Markdown = api.ChatAssistant, event.Text
	default:
		return api.ChatItem{}, false
	}
	if r.RecordedAt > 0 {
		item.At = time.UnixMicro(r.RecordedAt).UTC().Format(time.RFC3339Nano)
	}
	return item, true
}

// ChatReady recognizes the bottom of an idle Muse pane from plain tmux
// capture-pane output. An unrecognized layout leaves input in the terminal.
func ChatReady(screen string) bool {
	lines := strings.Split(strings.TrimRight(screen, " \t\r\n"), "\n")
	if len(lines) < 4 {
		return false
	}
	bottom := len(lines) - 4
	header, prompt, rule, footer := lines[bottom], lines[bottom+1], lines[bottom+2], lines[bottom+3]
	if !composerHeader(strings.TrimSpace(header)) || strings.TrimSpace(prompt) != "❯" || !composerRule(strings.TrimSpace(rule)) {
		return false
	}
	parts := strings.Split(strings.TrimSpace(footer), " · ")
	if len(parts) < 3 || parts[0] == "" || parts[len(parts)-1] == "" {
		return false
	}
	workspace := parts[len(parts)-2]
	if !strings.HasPrefix(workspace, "/") && !strings.HasPrefix(workspace, "~/") && workspace != "~" {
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

func composerHeader(line string) bool {
	if composerRule(line) {
		return true
	}
	if !strings.HasPrefix(line, "── Voice input (") {
		return false
	}
	_, rest, found := strings.Cut(line, " to start) ")
	return found && composerRule(rest)
}

func composerRule(line string) bool {
	return strings.HasPrefix(line, "──") && strings.Trim(line, "─") == ""
}
