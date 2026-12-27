// Package agents defines the native terminal integrations for work leads.
package agents

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ID identifies an agent in persisted works and machine settings.
type ID string

const (
	Claude ID = "claude"
	Codex  ID = "codex"
	Muse   ID = "muse"
	AGY    ID = "agy"
)

// Valid reports whether id is a known agent identity. A known agent may have
// no registered driver or no CLI installed on this machine.
func (id ID) Valid() bool {
	switch id {
	case Claude, Codex, Muse, AGY:
		return true
	default:
		return false
	}
}

// Capabilities describe integrations in addition to the native terminal.
type Capabilities struct {
	Chat                bool
	StructuredApprovals bool
	ActivityHooks       bool
	AutomaticTyping     bool
	Workflows           bool
	BuildBox            bool
	Brigade             bool
	WorktreeGuard       bool
}

// Info is a driver's stable metadata. InstructionsFile is the name of the
// instructions file in each work folder.
type Info struct {
	ID               ID
	Name             string
	InstructionsFile string
	Capabilities     Capabilities
}

type SignInState string

const (
	SignInUnknown   SignInState = "unknown"
	SignInSignedIn  SignInState = "signed_in"
	SignInSignedOut SignInState = "signed_out"
)

// Discovery describes what the driver can verify on the execution machine.
// An empty Executable means the CLI is unavailable. Version may be empty
// when it cannot be read. Report SignInUnknown when sign-in cannot be verified.
type Discovery struct {
	Executable string
	Version    string
	SignIn     SignInState
}

// Installed reports whether discovery found an executable.
func (d Discovery) Installed() bool { return d.Executable != "" }

const (
	WorkEnv       = "LASAGNA_WORK"
	HookSocketEnv = "LASAGNA_HOOK_SOCKET"
	LaunchEnv     = "LASAGNA_LAUNCH_ID"
)

// LaunchContext carries the work-scoped values for either launch operation.
// LasagnaExecutable is the absolute path to the running Lasagna executable.
// LaunchID is a fresh correlation ID assigned by the daemon for each attempt.
// Executable is the native CLI path if the caller already discovered it.
type LaunchContext struct {
	TerminalMode string // Resolved terminal appearance at launch (light or dark).
	// TrustedFolder is the canonical path of this work's own Lasagna-created
	// directory. It is empty for legacy user-selected workspaces.
	TrustedFolder     string
	WorkID            string
	Folder            string
	Prompt            string // The optional first message for a fresh conversation.
	Executable        string
	LasagnaExecutable string
	HookSocket        string
	LaunchID          string
}

// Command describes an interactive process for the daemon to run in the work
// folder. Args are individual arguments. Env contains KEY=value overrides.
type Command struct {
	Executable string
	Args       []string
	Env        []string
}

// Environment returns the work-scoped variables for the terminal process.
func (l LaunchContext) Environment() []string {
	env := []string{WorkEnv + "=" + l.WorkID}
	if l.HookSocket != "" {
		env = append(env, HookSocketEnv+"="+l.HookSocket)
	}
	if l.LaunchID != "" {
		env = append(env, LaunchEnv+"="+l.LaunchID)
	}
	switch l.TerminalMode {
	case "light":
		env = append(env, "COLORTERM=truecolor", "COLORFGBG=0;15")
	case "dark":
		env = append(env, "COLORTERM=truecolor", "COLORFGBG=15;0")
	}
	return env
}

// MCPCommand describes how the native CLI can invoke the work's MCP server.
func (l LaunchContext) MCPCommand() Command {
	return Command{Executable: l.LasagnaExecutable, Args: []string{"mcp"}, Env: l.Environment()}
}

// IDReport is a native lead conversation ID observed by a driver. The
// daemon is responsible for transport, matching the current lead launch and
// persisting the report.
type IDReport struct {
	WorkID         string
	Agent          ID
	LaunchID       string
	ConversationID string
}

// Matches checks the correlation fields for an observed report. Drivers
// must identify lead events before reporting them.
func (r IDReport) Matches(agent ID, launch LaunchContext) bool {
	return agent.Valid() && r.Agent == agent &&
		launch.WorkID != "" && r.WorkID == launch.WorkID &&
		launch.LaunchID != "" && r.LaunchID == launch.LaunchID &&
		strings.TrimSpace(r.ConversationID) != ""
}

// ErrConversationIDRequired signals that exact resume has no ID to use.
var ErrConversationIDRequired = errors.New("a native conversation ID is required to resume")

// Driver prepares agent-specific configuration and describes native process
// launches. It leaves terminal management and recovery choices to the daemon.
type Driver interface {
	Info() Info
	Discover(context.Context) Discovery
	Launch(context.Context, LaunchContext) (Command, error)
	// Resume must use the given conversation ID as-is and reject a missing
	// ID with ErrConversationIDRequired. Folder-based recovery, when available,
	// is a separate path.
	Resume(context.Context, LaunchContext, string) (Command, error)
}

// Registry contains the drivers registered with the daemon. Its entries are
// fixed at construction, independently of current CLI availability.
type Registry struct {
	drivers []Driver
	byID    map[ID]Driver
}

func NewRegistry(drivers ...Driver) (*Registry, error) {
	r := &Registry{byID: make(map[ID]Driver, len(drivers))}
	for _, d := range drivers {
		if d == nil {
			return nil, errors.New("cannot register a nil agent driver")
		}
		id := d.Info().ID
		if !id.Valid() {
			return nil, fmt.Errorf("unknown agent ID %q", id)
		}
		if _, ok := r.byID[id]; ok {
			return nil, fmt.Errorf("agent %q is already registered", id)
		}
		r.byID[id] = d
		r.drivers = append(r.drivers, d)
	}
	return r, nil
}

func (r *Registry) Get(id ID) (Driver, bool) {
	driver, ok := r.byID[id]
	return driver, ok
}

// Drivers lists the registered integrations in registration order.
func (r *Registry) Drivers() []Driver {
	return append([]Driver(nil), r.drivers...)
}

// ModelChoice is a model identified by the agent's local catalog.
type ModelChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
