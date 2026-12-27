// Package agy starts Antigravity CLI with work-scoped Lasagna integrations.
package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

const mcpInstructions = "Start by calling Lasagna's work_get tool to confirm the work context. Before editing a repository, use this work's existing worktree or call Lasagna's repo_add tool to obtain one. If work_get fails or repo_add is unavailable, pause repository edits and tell the user to check the Lasagna server in Antigravity's /mcp panel."

// Driver runs Antigravity in its native interactive terminal.
type Driver struct{}

var _ agents.Driver = Driver{}

func (Driver) Info() agents.Info {
	return agents.Info{ID: agents.AGY, Name: "Antigravity (experimental)", InstructionsFile: "AGENTS.md"}
}

func (Driver) Discover(ctx context.Context) agents.Discovery {
	return agents.DiscoverCLI(ctx, "agy")
}

func (d Driver) Launch(ctx context.Context, launch agents.LaunchContext) (agents.Command, error) {
	var args []string
	if launch.Prompt != "" {
		args = []string{"--prompt-interactive", mcpInstructions + "\n\n" + launch.Prompt}
	}
	return d.prepare(ctx, launch, args)
}

func (d Driver) Resume(ctx context.Context, launch agents.LaunchContext, id string) (agents.Command, error) {
	if strings.TrimSpace(id) == "" {
		return agents.Command{}, agents.ErrConversationIDRequired
	}
	return d.prepare(ctx, launch, []string{"--conversation", id})
}

func (d Driver) prepare(ctx context.Context, launch agents.LaunchContext, args []string) (agents.Command, error) {
	if err := ctx.Err(); err != nil {
		return agents.Command{}, err
	}
	exe := launch.Executable
	if exe == "" {
		exe = d.Discover(ctx).Executable
	}
	if exe == "" {
		return agents.Command{}, errors.New("Antigravity CLI (agy) is not installed")
	}
	if !filepath.IsAbs(launch.LasagnaExecutable) {
		return agents.Command{}, errors.New("Antigravity requires an absolute Lasagna executable path")
	}
	if launch.Folder == "" {
		return agents.Command{}, errors.New("Antigravity requires a work folder")
	}
	dir := filepath.Join(launch.Folder, ".agents")
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o700); err != nil {
		return agents.Command{}, fmt.Errorf("creating Antigravity workspace configuration: %w", err)
	}
	if err := writeMCPConfig(filepath.Join(dir, "mcp_config.json"), launch.MCPCommand()); err != nil {
		return agents.Command{}, fmt.Errorf("writing Antigravity MCP configuration: %w", err)
	}
	if err := writeHooks(filepath.Join(dir, "hooks.json"), launch); err != nil {
		return agents.Command{}, fmt.Errorf("writing Antigravity hooks: %w", err)
	}
	// Keep the MCP instructions active for blank starts and later turns on resume.
	rule := "---\ntrigger: always_on\n---\n\n" + mcpInstructions + "\n"
	if err := fsutil.WriteFile(filepath.Join(dir, "rules", "lasagna-mcp.md"), []byte(rule), 0o600); err != nil {
		return agents.Command{}, fmt.Errorf("writing Antigravity MCP instructions: %w", err)
	}
	settings := struct {
		TrustedWorkspaces []string `json:"trustedWorkspaces,omitempty"`
		ColorScheme       string   `json:"colorScheme,omitempty"`
	}{}
	if launch.TrustedFolder != "" {
		settings.TrustedWorkspaces = []string{launch.TrustedFolder}
	}
	if launch.TerminalMode == "light" || launch.TerminalMode == "dark" {
		settings.ColorScheme = launch.TerminalMode
	}
	if len(settings.TrustedWorkspaces) > 0 || settings.ColorScheme != "" {
		encoded, err := json.Marshal(settings)
		if err != nil {
			return agents.Command{}, fmt.Errorf("encoding Antigravity session settings: %w", err)
		}
		args = append(args, "--settings", string(encoded))
	}
	return agents.Command{Executable: exe, Args: args, Env: launch.Environment()}, nil
}
