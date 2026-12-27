package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

var sessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var composerFooter = regexp.MustCompile(`^(← for agents · )?\? for shortcuts( {2,}⚠ [0-9]+ warnings? · f2 to view)?$`)

func codexStateDir(home string) string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

// TranscriptPath finds the rollout for the given Codex thread. A thread that
// has yet to write its first rollout returns an error matching fs.ErrNotExist.
func TranscriptPath(home, id string) (string, error) {
	if !sessionID.MatchString(id) {
		return "", errors.New("invalid Codex conversation ID")
	}
	id = strings.ToLower(id)
	codexHome := codexStateDir(home)
	if codexHome == "" {
		return "", errors.New("missing home directory for Codex transcripts")
	}
	sessions := filepath.Join(codexHome, "sessions")

	var found string
	checkDay := func(dir, date string) error {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		prefix, suffix := "rollout-"+date+"T", "-"+id+".jsonl"
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || len(name) != len(prefix)+len("00-00-00")+len(suffix) ||
				!strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
				continue
			}
			path := filepath.Join(dir, name)
			if err := verifyRolloutID(path, id); err != nil {
				return err
			}
			if found != "" {
				return errors.New("multiple rollouts for the Codex conversation")
			}
			found = path
		}
		return nil
	}
	if id[14] == '7' {
		// UUIDv7 carries UTC creation time. Rollouts use the creating
		// process's local date, which can be one day off UTC.
		ms, _ := strconv.ParseInt(id[:8]+id[9:13], 16, 64)
		created := time.UnixMilli(ms).UTC()
		for _, offset := range []int{0, -1, 1} {
			day := created.AddDate(0, 0, offset)
			if err := checkDay(filepath.Join(sessions, day.Format("2006/01/02")), day.Format("2006-01-02")); err != nil {
				return "", err
			}
		}
	} else {
		// Older UUIDs have no timestamp. Walk only the YYYY/MM/DD hierarchy
		// and open a rollout only when its complete filename suffix matches.
		err := filepath.WalkDir(sessions, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || path == sessions || !entry.IsDir() {
				return err
			}
			rel, err := filepath.Rel(sessions, path)
			if err != nil {
				return err
			}
			switch parts := strings.Split(rel, string(os.PathSeparator)); len(parts) {
			case 1:
				if _, err := time.Parse("2006", parts[0]); err == nil {
					return nil
				}
			case 2:
				if _, err := time.Parse("2006/01", strings.Join(parts, "/")); err == nil {
					return nil
				}
			case 3:
				if day, err := time.Parse("2006/01/02", strings.Join(parts, "/")); err == nil {
					if err := checkDay(path, day.Format("2006-01-02")); err != nil {
						return err
					}
				}
			}
			return filepath.SkipDir
		})
		if err != nil {
			return "", err
		}
	}
	if found == "" {
		return "", fmt.Errorf("Codex rollout for %s: %w", id, fs.ErrNotExist)
	}
	return found, nil
}

type rolloutHeader struct {
	Type    string `json:"type"`
	Payload struct {
		ID         string `json:"id"`
		SessionID  string `json:"session_id"`
		Source     any    `json:"source"` // CLI string or structured subagent provenance
		Originator string `json:"originator"`
		CWD        string `json:"cwd"`
		Parent     string `json:"parent_thread_id"`
	} `json:"payload"`
}

func readHeader(path string) (rolloutHeader, error) {
	var head rolloutHeader
	file, err := os.Open(path)
	if err != nil {
		return head, err
	}
	defer file.Close()
	line, err := bufio.NewReader(io.LimitReader(file, 8<<20)).ReadBytes('\n')
	if err != nil {
		return head, fmt.Errorf("read Codex session metadata: %w", err)
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return head, fmt.Errorf("decode Codex session metadata: %w", err)
	}
	return head, nil
}

func verifyRolloutID(path, id string) error {
	head, err := readHeader(path)
	if err != nil {
		return err
	}
	if head.Type != "session_meta" || (head.Payload.ID == "" && head.Payload.SessionID == "") ||
		(head.Payload.ID != "" && !strings.EqualFold(head.Payload.ID, id)) ||
		(head.Payload.SessionID != "" && !strings.EqualFold(head.Payload.SessionID, id)) {
		return errors.New("Codex rollout metadata does not match the conversation")
	}
	return nil
}

// ChatLine returns the visible chat items from one complete Codex rollout line.
func ChatLine(line []byte) []api.ChatItem {
	items, _ := ChatRecord(line)
	return items
}

// ChatRecord reads the visible items and any explicit turn status from one
// complete rollout line. The caller assigns item IDs from the line's offset.
// Public events carry the transcript; response_items also include model
// inputs from the harness and repeat the public messages.
func ChatRecord(line []byte) ([]api.ChatItem, *bool) {
	var record struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "event_msg" {
		return nil, nil
	}
	var event struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Item    struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	}
	if json.Unmarshal(record.Payload, &event) != nil {
		return nil, nil
	}

	item := api.ChatItem{At: record.Timestamp}
	switch event.Type {
	case "task_started":
		return nil, new(true)
	case "task_complete", "turn_aborted":
		return nil, new(false)
	case "user_message":
		item.Kind, item.Text = api.ChatUser, event.Message
	case "agent_message":
		item.Kind, item.Markdown = api.ChatAssistant, event.Message
	case "item_completed":
		var text strings.Builder
		for _, part := range event.Item.Content {
			if event.Item.Type == "UserMessage" && part.Type == "text" ||
				event.Item.Type == "AgentMessage" && part.Type == "Text" {
				text.WriteString(part.Text)
			}
		}
		switch event.Item.Type {
		case "UserMessage":
			item.Kind, item.Text = api.ChatUser, text.String()
		case "AgentMessage":
			item.Kind, item.Markdown = api.ChatAssistant, text.String()
		}
	}
	if strings.TrimSpace(item.Text) == "" && strings.TrimSpace(item.Markdown) == "" {
		return nil, nil
	}
	return []api.ChatItem{item}, nil
}

// A running Codex TUI accepts ordinary follow-ups via Enter, queuing them
// at its next tool boundary. Never use this exception for model commands.
var workingLine = regexp.MustCompile(`^• Working \([0-9hms ]+ • esc to interrupt\)(?: · [0-9]+ background terminals? running · /ps to view · /stop to close)?$`)

// ChatReady recognizes the idle Codex composer in a plain tmux capture. An
// unknown prompt layout, a draft or a modal keeps native sending disabled.
func ChatReady(screen string) bool {
	return composerReady(screen, false)
}

// MessageReady requires the cursor on the empty composer itself.
func MessageReady(screen string, cursorY int) bool {
	lines := strings.Split(screen, "\n")
	return cursorY >= 0 && cursorY < len(lines) && strings.TrimSpace(lines[cursorY]) == "› Ask Codex to do anything" && composerReady(screen, true)
}

func composerReady(screen string, followUp bool) bool {
	lines := strings.Split(strings.TrimRight(screen, "\r\n \t"), "\n")
	if len(lines) < 4 {
		return false
	}
	last := len(lines) - 1
	if !composerFooter.MatchString(strings.TrimSpace(lines[last])) {
		return false
	}
	bottom := last - 1
	if strings.Contains(lines[bottom], " · /") || strings.Contains(lines[bottom], " · ~/") {
		bottom--
	}
	if bottom < 2 || !composerRule(lines[bottom]) || !composerRule(lines[bottom-2]) ||
		strings.TrimSpace(lines[bottom-1]) != "› Ask Codex to do anything" {
		return false
	}
	for _, line := range lines[:bottom-2] {
		if followUp && workingLine.MatchString(strings.TrimSpace(line)) {
			continue
		}
		line = strings.ToLower(strings.TrimSpace(line))
		if strings.Contains(line, "esc to interrupt") ||
			strings.HasPrefix(line, "do you trust ") ||
			strings.HasPrefix(line, "would you like to run ") ||
			strings.HasPrefix(line, "allow this ") {
			return false
		}
	}
	return true
}

func composerRule(line string) bool {
	line = strings.TrimSpace(line)
	return len(line) >= 30 && strings.Trim(line, "─") == ""
}
