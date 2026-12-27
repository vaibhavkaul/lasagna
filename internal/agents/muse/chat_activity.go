package muse

import (
	"bytes"
	"encoding/json"
	"regexp"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

var effectID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,160}$`)
var mcpName = regexp.MustCompile(`^mcp__[A-Za-z0-9_.-]{1,80}__[A-Za-z0-9_.-]{1,80}$`)
var subagentRole = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)

// The batch effect records identify each model tool separately. The related
// task stream also carries output and can repeat the execution lifecycle.
func (r logRecord) toolEffect(item api.ChatItem) api.ChatItem {
	var payload struct {
		Kind   string `json:"kind"`
		Record struct {
			Kind   string `json:"kind"`
			ID     string `json:"effect_id"`
			Tool   string `json:"tool_name"`
			Result struct {
				Kind       string `json:"kind"`
				Completion struct {
					Kind     string `json:"kind"`
					Terminal struct {
						Kind string `json:"kind"`
					} `json:"terminal"`
				} `json:"task_completion"`
			} `json:"outcome"`
		} `json:"record"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil || payload.Kind != "tool_batch_effect" || !effectID.MatchString(payload.Record.ID) {
		return api.ChatItem{}
	}
	event := payload.Record
	call := api.ChatCall{ID: "effect:" + event.ID, At: item.At}
	if event.Tool != "" {
		call.Tool = museTool(event.Tool)
	}
	if event.Tool == "subagent_spawn" || event.Tool == "subagent_wait" {
		// The dedicated control events describe the child's own lifecycle.
		return api.ChatItem{}
	}
	switch {
	case r.PayloadType == "tool_batch.effect.started" && event.Kind == "started" && call.Tool != "":
		call.Running = true
	case r.PayloadType == "tool_batch.effect.terminal" && event.Kind == "terminal":
		status := event.Result.Kind
		if status == "completed" {
			switch event.Result.Completion.Kind {
			case "complete":
			case "terminal":
				status = event.Result.Completion.Terminal.Kind
			default:
				return api.ChatItem{}
			}
		}
		switch status {
		case "completed":
			call.OK = true
		case "failed":
			call.Summary = "Tool failed"
		case "rejected":
			call.Summary = "Tool rejected"
		case "cancelled":
			call.Summary = "Tool cancelled"
		case "timed_out":
			call.Summary = "Tool timed out"
		default:
			return api.ChatItem{}
		}
	default:
		return api.ChatItem{}
	}
	item.Kind, item.Calls = api.ChatTools, []api.ChatCall{call}
	return item
}

func (r logRecord) subagentActivity(item api.ChatItem) api.ChatItem {
	var payload struct {
		Kind   string `json:"kind"`
		Record struct {
			Kind    string          `json:"kind"`
			ID      string          `json:"subagent_id"`
			Role    string          `json:"role"`
			Outcome string          `json:"result_report_outcome"`
			Error   json.RawMessage `json:"error_kind"`
		} `json:"record"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil || payload.Kind != "subagent_control" || !sessionID.MatchString(payload.Record.ID) {
		return api.ChatItem{}
	}
	event := payload.Record
	call := api.ChatCall{ID: "agent:" + event.ID, Tool: "Agent", At: item.At, Agent: &api.ChatAgent{Calls: []api.ChatCall{}}}
	switch {
	case r.PayloadType == "subagent.control.spawn_accepted" && event.Kind == "spawn_accepted":
		call.Running, call.Agent.Running = true, true
		if subagentRole.MatchString(event.Role) {
			call.Summary, call.Agent.Type = event.Role, event.Role
		}
	case r.PayloadType == "subagent.control.result_ready" && event.Kind == "result_ready":
		switch {
		case len(event.Error) > 0 && !bytes.Equal(event.Error, []byte("null")):
			call.Agent.Description = "Failed"
		case event.Outcome == "reported":
			call.OK = true
		default:
			call.Agent.Description = "Result unavailable"
		}
	default:
		return api.ChatItem{}
	}
	item.Kind, item.Calls = api.ChatTools, []api.ChatCall{call}
	return item
}

func museTool(name string) string {
	switch name {
	case "bash", "shell":
		return "Bash"
	case "read", "read_file":
		return "Read"
	case "write", "write_file":
		return "Write"
	case "edit", "edit_file", "apply_patch":
		return "Edit"
	case "grep", "search", "search_files":
		return "Grep"
	case "glob", "list_files":
		return "Glob"
	case "web_search":
		return "WebSearch"
	case "web_fetch":
		return "WebFetch"
	case "read_skill":
		return "Skill"
	}
	if mcpName.MatchString(name) {
		return name
	}
	return "Muse tool"
}
