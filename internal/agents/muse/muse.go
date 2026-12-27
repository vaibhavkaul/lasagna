// Package muse implements the native Muse Code terminal driver.
package muse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

// Driver launches Muse with a work-scoped Lasagna MCP server.
type Driver struct{}

func (Driver) Info() agents.Info {
	return agents.Info{
		ID: agents.Muse, Name: "Muse", InstructionsFile: "AGENTS.md",
		Capabilities: agents.Capabilities{Chat: true},
	}
}

func (Driver) Discover(ctx context.Context) agents.Discovery {
	return agents.DiscoverCLI(ctx, "muse")
}

type mcpServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

func executable(launch agents.LaunchContext) (string, error) {
	if launch.Executable != "" {
		return launch.Executable, nil
	}
	path, err := exec.LookPath("muse")
	if err != nil {
		return "", fmt.Errorf("find Muse CLI: %w", err)
	}
	return path, nil
}

func mcpConfig(launch agents.LaunchContext) (string, error) {
	if launch.LasagnaExecutable == "" {
		return "", errors.New("Lasagna executable is required for Muse MCP")
	}
	server := mcpServer{
		Command: launch.LasagnaExecutable,
		Args:    []string{"mcp"},
		// Muse expands these references in the launched terminal environment.
		Env: map[string]string{
			agents.WorkEnv:       "${" + agents.WorkEnv + "}",
			agents.HookSocketEnv: "${" + agents.HookSocketEnv + "}",
			agents.LaunchEnv:     "${" + agents.LaunchEnv + "}",
		},
	}
	b, err := json.Marshal(server)
	if err != nil {
		return "", fmt.Errorf("encode Muse MCP config: %w", err)
	}
	return string(b), nil
}

func (Driver) Launch(_ context.Context, launch agents.LaunchContext) (agents.Command, error) {
	path, err := executable(launch)
	if err != nil {
		return agents.Command{}, err
	}
	config, err := mcpConfig(launch)
	if err != nil {
		return agents.Command{}, err
	}
	if err := configureRepoGuard(launch); err != nil {
		return agents.Command{}, fmt.Errorf("configure Muse repository guard: %w", err)
	}
	args := []string{"-c", "mcpServers.lasagna=" + config}
	args = withTerminalTheme(args, launch.TerminalMode)
	if launch.TrustedFolder != "" {
		args = append(args, "--trust-workspace")
	}
	if launch.Prompt != "" {
		prompt := launch.Prompt
		if strings.HasPrefix(prompt, "-") {
			prompt = " " + prompt
		}
		args = append(args, prompt)
	}
	return agents.Command{Executable: path, Args: args, Env: launch.Environment()}, nil
}

func (Driver) Resume(_ context.Context, launch agents.LaunchContext, conversationID string) (agents.Command, error) {
	if strings.TrimSpace(conversationID) == "" {
		return agents.Command{}, agents.ErrConversationIDRequired
	}
	path, err := executable(launch)
	if err != nil {
		return agents.Command{}, err
	}
	config, err := mcpConfig(launch)
	if err != nil {
		return agents.Command{}, err
	}
	if err := configureRepoGuard(launch); err != nil {
		return agents.Command{}, fmt.Errorf("configure Muse repository guard: %w", err)
	}
	args := []string{"resume", conversationID, "-c", "mcpServers.lasagna=" + config}
	args = withTerminalTheme(args, launch.TerminalMode)
	if launch.TrustedFolder != "" {
		args = append(args, "--trust-workspace")
	}
	return agents.Command{Executable: path, Args: args, Env: launch.Environment()}, nil
}

func withTerminalTheme(args []string, mode string) []string {
	if mode == "light" || mode == "dark" {
		return append(args, "-c", `tui.terminal_background="`+mode+`"`)
	}
	return args
}
