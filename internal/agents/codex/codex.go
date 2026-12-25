// Package codex integrates the native Codex CLI as a work lead.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

type Driver struct{}

var _ agents.Driver = Driver{}

func (Driver) Info() agents.Info {
	return agents.Info{
		ID:               agents.Codex,
		Name:             "Codex",
		InstructionsFile: "AGENTS.md",
	}
}

func (Driver) Discover(ctx context.Context) agents.Discovery {
	return agents.DiscoverCLI(ctx, "codex")
}

func (Driver) Launch(ctx context.Context, launch agents.LaunchContext) (agents.Command, error) {
	cmd, err := prepare(ctx, launch, nil)
	if err == nil && strings.TrimSpace(launch.Prompt) != "" {
		cmd.Args = append(cmd.Args, "--", launch.Prompt)
	}
	return cmd, err
}

func (Driver) Resume(ctx context.Context, launch agents.LaunchContext, conversationID string) (agents.Command, error) {
	if strings.TrimSpace(conversationID) == "" {
		return agents.Command{}, agents.ErrConversationIDRequired
	}
	cmd, err := prepare(ctx, launch, []string{"resume"})
	if err == nil {
		cmd.Args = append(cmd.Args, "--", conversationID)
	}
	return cmd, err
}

func prepare(ctx context.Context, launch agents.LaunchContext, args []string) (agents.Command, error) {
	if err := ctx.Err(); err != nil {
		return agents.Command{}, err
	}
	executable := launch.Executable
	if executable == "" {
		var err error
		executable, err = exec.LookPath("codex")
		if err != nil {
			return agents.Command{}, fmt.Errorf("find Codex CLI: %w", err)
		}
	}
	if launch.HookSocket != "" {
		if !filepath.IsAbs(launch.LasagnaExecutable) {
			return agents.Command{}, errors.New("Codex MCP requires an absolute Lasagna executable path")
		}
		if launch.WorkID == "" || launch.Folder == "" {
			return agents.Command{}, errors.New("Codex MCP requires a work ID and folder")
		}
		if err := writeHooks(launch.Folder, launch.LasagnaExecutable); err != nil {
			return agents.Command{}, fmt.Errorf("configure Codex hooks: %w", err)
		}
		// Codex 0.180.0 marks -c deprecated. This per-launch override keeps
		// the MCP server work-scoped even before the project is trusted.
		// A JSON-encoded path is also a TOML basic string.
		mcp := launch.MCPCommand()
		path, _ := json.Marshal(mcp.Executable)
		mcpArgs, _ := json.Marshal(mcp.Args)
		override := fmt.Sprintf(
			`mcp_servers.lasagna={command=%s,args=%s,env_vars=[%q,%q]}`,
			path, mcpArgs, agents.WorkEnv, agents.HookSocketEnv,
		)
		args = append(args, "-c", override)
	}
	return agents.Command{Executable: executable, Args: args, Env: launch.Environment()}, nil
}
