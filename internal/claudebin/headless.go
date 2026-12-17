package claudebin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Run runs Claude Code headless with args and stdin (nil for none) and
// returns what it printed, in an empty folder: no project settings, CLAUDE.md or MCP
// servers.
func Run(ctx context.Context, args []string, stdin []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lasagna-claude")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, Path(), args...)
	cmd.Dir = dir
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("claude is not installed")
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("claude: %v: %s", err, msg)
	}
	return out.Bytes(), nil
}

// HeadlessArgs are Run's arguments for one answer from model in the shape
// schema gives, with no tools, MCP servers, slash commands or saved
// session.
func HeadlessArgs(model, system string, schema map[string]any) []string {
	s, _ := json.Marshal(schema)
	return []string{"-p", "--output-format", "json", "--model", model,
		"--tools", "", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands",
		"--setting-sources", "project",
		"--system-prompt", system, "--json-schema", string(s)}
}

// Structured takes the answer out of Claude Code's JSON output: its
// structured output, or failing that a JSON object in its result text.
func Structured(out []byte) (json.RawMessage, error) {
	var env struct {
		Result     string          `json:"result"`
		Structured json.RawMessage `json:"structured_output"`
		IsError    bool            `json:"is_error"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("reading claude's answer: %w", err)
	}
	if env.IsError {
		return nil, fmt.Errorf("claude: %s", strings.TrimSpace(env.Result))
	}
	if len(env.Structured) > 0 && string(env.Structured) != "null" {
		return env.Structured, nil
	}
	return JSONObject(env.Result)
}

// JSONObject is the outermost {...} in text.
func JSONObject(text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return nil, errors.New("the answer has no JSON in it")
	}
	return json.RawMessage(text[i : j+1]), nil
}
