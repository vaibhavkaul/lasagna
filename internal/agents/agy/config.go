package agy

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"github.com/vaibhavkaul/lasagna/internal/shell"
)

func writeMCPConfig(path string, mcp agents.Command) error {
	cfg, err := readConfig(path)
	if err != nil {
		return err
	}
	servers := map[string]json.RawMessage{}
	if data, ok := cfg["mcpServers"]; ok {
		if err := json.Unmarshal(data, &servers); err != nil {
			return err
		}
		if servers == nil {
			servers = map[string]json.RawMessage{}
		}
	}
	env := make(map[string]string, len(mcp.Env))
	for _, entry := range mcp.Env {
		key, value, _ := strings.Cut(entry, "=")
		env[key] = value
	}
	server := map[string]any{
		"command": mcp.Executable,
		"args":    mcp.Args,
		"env":     env,
		"tools": map[string]any{
			"work_get": map[string]bool{"eager": true},
			"repo_add": map[string]bool{"eager": true},
		},
	}
	if err := setConfig(servers, "lasagna", server); err != nil {
		return err
	}
	if err := setConfig(cfg, "mcpServers", servers); err != nil {
		return err
	}
	return writeConfig(path, cfg)
}

func writeHooks(path string, launch agents.LaunchContext) error {
	cfg, err := readConfig(path)
	if err != nil {
		return err
	}
	// The shared AGY server may have started in another work. Supply this
	// launch's correlation values explicitly in each shell command.
	command := []string{"env"}
	for _, entry := range launch.Environment() {
		command = append(command, shell.Quote(entry))
	}
	command = append(command, shell.Quote(launch.LasagnaExecutable), "hook", "agent-agy")
	hook := []map[string]any{{"type": "command", "command": strings.Join(command, " "), "timeout": 5}}
	if err := setConfig(cfg, "lasagna-conversation", map[string]any{
		"SessionStart":  hook,
		"PreInvocation": hook,
	}); err != nil {
		return err
	}
	return writeConfig(path, cfg)
}

func readConfig(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg == nil {
		cfg = map[string]json.RawMessage{}
	}
	return cfg, nil
}

func setConfig(cfg map[string]json.RawMessage, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	cfg[name] = data
	return nil
}

func writeConfig(path string, cfg map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFile(path, append(data, '\n'), 0o600)
}
