package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

const hookStatus = "Connecting Codex conversation to Lasagna"

type commandHook struct {
	Type          string `json:"type"`
	Command       string `json:"command"`
	Timeout       int    `json:"timeout"`
	StatusMessage string `json:"statusMessage"`
}

type hookGroup struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []commandHook `json:"hooks"`
}

func writeHooks(folder, executable string, managed bool) error {
	dir := filepath.Join(folder, ".codex")
	if err := os.Mkdir(dir, 0o700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a directory inside the work folder", dir)
		}
	}

	path := filepath.Join(dir, "hooks.json")
	doc := make(map[string]json.RawMessage)
	mode := os.FileMode(0o600)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", path)
		}
		mode = info.Mode().Perm()
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return err
		}
		if doc == nil {
			return errors.New("Codex hooks file must contain a JSON object")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	hooks := make(map[string][]json.RawMessage)
	if raw := doc["hooks"]; raw != nil {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return err
		}
		if hooks == nil {
			return errors.New("Codex hooks field must contain a JSON object")
		}
	}
	// Codex reviews the hash of each hook. Keep the command and matchers
	// stable across launches and take correlation values from the pane env.
	handler := commandHook{
		Type:          "command",
		Command:       shell.Quote(executable) + " hook agent-codex",
		Timeout:       5,
		StatusMessage: hookStatus,
	}
	startChanged := setHook(hooks, "SessionStart", hookGroup{Matcher: "^(startup|resume)$", Hooks: []commandHook{handler}})
	promptChanged := setHook(hooks, "UserPromptSubmit", hookGroup{Hooks: []commandHook{handler}})
	guardChanged := false
	if managed {
		guard := commandHook{Type: "command", Command: shell.Quote(executable) + " hook native-repo-guard", Timeout: 5, StatusMessage: "Checking Lasagna worktree"}
		guardChanged = setHook(hooks, "PreToolUse", hookGroup{Matcher: "^(Bash|apply_patch)$", Hooks: []commandHook{guard}})
	}
	if !startChanged && !promptChanged && !guardChanged {
		return nil
	}
	doc["hooks"], _ = json.Marshal(hooks)
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFile(path, append(data, '\n'), mode)
}

func setHook(hooks map[string][]json.RawMessage, event string, group hookGroup) bool {
	encoded, _ := json.Marshal(group)
	for i, raw := range hooks[event] {
		var existing hookGroup
		if err := json.Unmarshal(raw, &existing); err != nil || len(existing.Hooks) != 1 ||
			existing.Hooks[0].Type != "command" || existing.Hooks[0].StatusMessage != group.Hooks[0].StatusMessage {
			continue
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err == nil && bytes.Equal(compact.Bytes(), encoded) {
			return false
		}
		hooks[event][i] = encoded
		return true
	}
	hooks[event] = append(hooks[event], encoded)
	return true
}
