// Package hook is `lasagna hook <event>`, which Claude Code runs for each
// hook event of a work's lead agent. It tells the daemon and gets out of the
// way: a short timeout, and it never fails, so it can't slow Claude down or
// stop it.
package hook

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
)

// Timeout bounds the whole hook.
const Timeout = 300 * time.Millisecond

// Send posts one event to the daemon on socket. Errors are returned for
// tests; the command ignores them.
func Send(ctx context.Context, socket, workID, event string, stdin io.Reader) error {
	var payload map[string]any
	if stdin != nil {
		b, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
		_ = json.Unmarshal(b, &payload)
	}
	return client.Socket(socket).WithContext(ctx).Hook(api.Hook{Work: workID, LaunchID: os.Getenv("LASAGNA_LAUNCH_ID"), Event: event, Payload: payload})
}

// Run is the command. It always exits 0.
func Run(args []string) {
	socket, workID := os.Getenv("LASAGNA_HOOK_SOCKET"), os.Getenv("LASAGNA_WORK")
	// Muse filters environment variables when spawning project hooks.
	// Only the generated guard can supply the work and Unix socket directly.
	if len(args) == 3 && args[0] == "native-repo-guard" {
		workID, socket = args[1], args[2]
	}
	if len(args) < 1 || socket == "" || workID == "" {
		return
	}
	if args[0] == "native-repo-guard" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		Guard(client.Socket(socket).WithContext(ctx), workID, os.Stdin, os.Stdout)
		return
	}
	if args[0] == "guard" {
		ctx, cancel := context.WithTimeout(context.Background(), GuardTimeout)
		defer cancel()
		Guard(client.Socket(socket).WithContext(ctx), workID, os.Stdin, os.Stdout)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	var in io.Reader = os.Stdin
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		in = nil // run by hand from a terminal: no event JSON to read
	}
	_ = Send(ctx, socket, workID, args[0], in)
}

// GuardTimeout bounds `lasagna hook guard`. Making a worktree fetches the
// repo first, so it gets longer than a status hook, but still less than the
// 60 s Claude Code is told to wait.
const GuardTimeout = 50 * time.Second

// Asker is the daemon call the guard makes.
type Asker interface {
	Guard(api.Guard) (api.GuardDecision, error)
}

// Guard reads one PreToolUse event and writes what Claude Code should do
// with the call: nothing (Claude decides as usual), or a refusal with the
// path to use instead. Any failure says nothing, so Lasagna can't block the
// agent by being down.
func Guard(a Asker, workID string, stdin io.Reader, stdout io.Writer) {
	var ev struct {
		Tool      string         `json:"tool_name"`
		Input     map[string]any `json:"tool_input"`
		Cwd       string         `json:"cwd"`
		ToolUseID string         `json:"tool_use_id"`
	}
	if err := json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&ev); err != nil || ev.Tool == "" {
		return
	}
	d, err := a.Guard(api.Guard{Work: workID, Tool: ev.Tool, Input: ev.Input, Cwd: ev.Cwd, ToolUseID: ev.ToolUseID})
	if err != nil {
		return
	}
	out := map[string]any{"hookEventName": "PreToolUse"}
	switch {
	case d.Decision == "deny":
		out["permissionDecision"] = "deny"
		out["permissionDecisionReason"] = d.Reason
	case d.UpdatedInput != nil:
		// No permissionDecision: Claude Code's own permissions decide the
		// changed call, so rewriting a command never approves it.
		out["updatedInput"] = d.UpdatedInput
	}
	if d.Context != "" && d.Decision != "deny" {
		out["additionalContext"] = d.Context
	}
	if len(out) == 1 {
		return
	}
	_ = json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": out})
}
