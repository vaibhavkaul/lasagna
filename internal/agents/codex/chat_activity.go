package codex

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Tool activity comes from explicit runtime events. The visible fields below
// are intentionally narrower than the records, which may contain shell input
// and output, MCP arguments and results, or complete patch bodies.
func chatActivity(kind, at string, payload json.RawMessage) []api.ChatItem {
	var call api.ChatCall
	var tookMS int64
	switch kind {
	case "exec_command_begin", "exec_command_end":
		call, tookMS = execActivity(kind == "exec_command_begin", payload)
	case "patch_apply_begin", "patch_apply_end":
		call = patchActivity(kind == "patch_apply_begin", payload)
	case "mcp_tool_call_begin", "mcp_tool_call_end":
		call, tookMS = mcpActivity(kind == "mcp_tool_call_begin", payload)
	case "web_search_begin", "web_search_end":
		call = webActivity(kind == "web_search_begin", payload)
	default:
		return nil
	}
	return activityItem(at, call, tookMS)
}

func chatItemActivity(kind string, running bool, at string, tookMS int64, payload json.RawMessage) []api.ChatItem {
	var call api.ChatCall
	switch kind {
	case "CommandExecution":
		var observed int64
		call, observed = execActivity(running, payload)
		if observed > 0 {
			tookMS = observed
		}
	case "FileChange":
		call = patchActivity(running, payload)
	case "SubAgentActivity":
		// Each completed item records one transition in the child's life.
		// Its item ID changes, but the child thread ID stays the same.
		if running {
			return nil
		}
		call = subagentActivity(payload)
	case "McpToolCall":
		var observed int64
		call, observed = mcpActivity(running, payload)
		if observed > 0 {
			tookMS = observed
		}
	case "WebSearch":
		call = webActivity(running, payload)
	default:
		return nil
	}
	return activityItem(at, call, tookMS)
}

func activityItem(at string, call api.ChatCall, tookMS int64) []api.ChatItem {
	if call.ID == "" {
		return nil
	}
	call.At = at
	return []api.ChatItem{{Kind: api.ChatTools, At: at, TookMS: tookMS, Calls: []api.ChatCall{call}}}
}

var activityID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,160}$`)
var activityName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)

func newActivity(tool, family, id string, running bool) api.ChatCall {
	if !activityID.MatchString(id) {
		return api.ChatCall{}
	}
	return api.ChatCall{ID: family + ":" + id, Tool: tool, Running: running}
}

type eventDuration struct {
	Seconds int64 `json:"secs"`
	Nanos   int64 `json:"nanos"`
}

func (d eventDuration) milliseconds() int64 {
	if d.Seconds < 0 || d.Seconds > 1<<53/1000 || d.Nanos < 0 || d.Nanos >= 1_000_000_000 {
		return 0
	}
	return d.Seconds*1000 + d.Nanos/1_000_000
}

func execActivity(running bool, payload json.RawMessage) (api.ChatCall, int64) {
	var event struct {
		ID       string `json:"id"`
		CallID   string `json:"call_id"`
		ExitCode *int   `json:"exit_code"`
		Status   string `json:"status"`
		Parsed   []struct {
			Type string `json:"type"`
			Path string `json:"path"`
		} `json:"parsed_cmd"`
		Duration eventDuration `json:"duration"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}, 0
	}
	if event.ID == "" {
		event.ID = event.CallID
	}
	call := newActivity("Bash", "exec", event.ID, running)
	if len(event.Parsed) == 1 {
		action := event.Parsed[0]
		switch action.Type {
		case "read":
			call.Tool, call.Path = "Read", activityPath(action.Path)
		case "search":
			call.Tool, call.Path = "Grep", activityPath(action.Path)
		case "list_files":
			call.Tool, call.Path = "Glob", activityPath(action.Path)
		}
	}
	call.Summary = call.Path
	if running {
		return call, 0
	}
	switch event.Status {
	case "declined":
		call.Summary = appendActivityDetail(call.Summary, "Declined")
	case "failed":
	case "", "completed":
		call.OK = event.Status == "completed" && event.ExitCode == nil || event.ExitCode != nil && *event.ExitCode == 0
	default:
		return api.ChatCall{}, 0
	}
	if event.ExitCode != nil && event.Status != "declined" {
		call.Summary = appendActivityDetail(call.Summary, "Exit code "+strconv.Itoa(*event.ExitCode))
	}
	return call, event.Duration.milliseconds()
}

func activityPath(raw string) string {
	if raw == "" || len(raw) > 4096 || strings.IndexFunc(raw, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	// Absolute paths can expose machine-specific directory names. Keep
	// project-relative paths and use the basename for everything else.
	path := filepath.Clean(raw)
	if filepath.IsAbs(path) || path == ".." || strings.HasPrefix(path, ".."+string(filepath.Separator)) || strings.HasPrefix(path, "~/") {
		path = filepath.Base(path)
	}
	if len(path) > 160 || path == "." || path == ".." || path == string(filepath.Separator) {
		return ""
	}
	return path
}

func appendActivityDetail(summary, detail string) string {
	if summary == "" {
		return detail
	}
	return summary + " · " + detail
}

func patchActivity(running bool, payload json.RawMessage) api.ChatCall {
	var event struct {
		ID      string `json:"id"`
		CallID  string `json:"call_id"`
		Success *bool  `json:"success"`
		Status  string `json:"status"`
		Changes map[string]struct {
			Type    string `json:"type"`
			Diff    string `json:"unified_diff"`
			Content string `json:"content"`
		} `json:"changes"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}
	}
	if event.ID == "" {
		event.ID = event.CallID
	}
	call := newActivity("Edit", "patch", event.ID, running)
	for path, change := range event.Changes {
		if len(event.Changes) == 1 {
			call.Path = activityPath(path)
		}
		switch change.Type {
		case "add":
			call.Added += patchLineCount(change.Content)
		case "delete":
			call.Removed += patchLineCount(change.Content)
		case "update":
			added, removed := diffLineCounts(change.Diff)
			call.Added, call.Removed = call.Added+added, call.Removed+removed
		}
	}
	call.Summary = call.Path
	if len(event.Changes) > 1 {
		call.Summary = strconv.Itoa(len(event.Changes)) + " files"
	}
	if !running {
		switch event.Status {
		case "declined":
			call.Summary = appendActivityDetail(call.Summary, "Declined")
		case "failed":
			call.Summary = appendActivityDetail(call.Summary, "Patch failed")
		case "", "completed":
			call.OK = event.Status == "completed"
			if event.Success != nil {
				call.OK = *event.Success
			}
		default:
			return api.ChatCall{}
		}
		if !call.OK {
			call.Added, call.Removed = 0, 0
		}
	}
	return call
}

func patchLineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

func diffLineCounts(diff string) (added, removed int) {
	inHunk := false
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
		case inHunk && strings.HasPrefix(line, "+"):
			added++
		case inHunk && strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

func mcpActivity(running bool, payload json.RawMessage) (api.ChatCall, int64) {
	var event struct {
		ID         string `json:"id"`
		CallID     string `json:"call_id"`
		Server     string `json:"server"`
		Tool       string `json:"tool"`
		Status     string `json:"status"`
		Invocation struct {
			Server string `json:"server"`
			Tool   string `json:"tool"`
		} `json:"invocation"`
		Duration eventDuration `json:"duration"`
		Result   struct {
			IsError bool `json:"isError"`
			Success *struct {
				IsError bool `json:"isError"`
			} `json:"Ok"`
			Error json.RawMessage `json:"Err"`
		} `json:"result"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}, 0
	}
	if event.ID == "" {
		event.ID = event.CallID
		event.Server, event.Tool = event.Invocation.Server, event.Invocation.Tool
	}
	tool := "MCP tool"
	if activityName.MatchString(event.Server) && activityName.MatchString(event.Tool) {
		tool = "mcp__" + event.Server + "__" + event.Tool
	}
	call := newActivity(tool, "mcp", event.ID, running)
	if running {
		return call, 0
	}
	switch event.Status {
	case "completed":
		call.OK = !event.Result.IsError
	case "failed":
	case "":
		if event.Result.Success == nil && len(event.Result.Error) == 0 {
			return api.ChatCall{}, 0
		}
		call.OK = event.Result.Success != nil && !event.Result.Success.IsError && len(event.Result.Error) == 0
	default:
		return api.ChatCall{}, 0
	}
	if !call.OK {
		call.Summary = "MCP tool failed"
	}
	return call, event.Duration.milliseconds()
}

func webActivity(running bool, payload json.RawMessage) api.ChatCall {
	var event struct {
		ID     string `json:"id"`
		CallID string `json:"call_id"`
		Action struct {
			Type string `json:"type"`
		} `json:"action"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}
	}
	if event.ID == "" {
		event.ID = event.CallID
	}
	call := newActivity("WebSearch", "web", event.ID, running)
	switch event.Action.Type {
	case "open_page":
		call.Tool, call.Summary = "WebFetch", "Open page"
	case "find_in_page":
		call.Tool, call.Summary = "WebFetch", "Find in page"
	}
	call.OK = !running
	return call
}

func subagentActivity(payload json.RawMessage) api.ChatCall {
	var event struct {
		ID    string `json:"agent_thread_id"`
		Path  string `json:"agent_path"`
		Kind  string `json:"kind"`
		Model string `json:"model"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}
	}
	call := newActivity("Agent", "agent", event.ID, event.Kind == "started")
	label := filepath.Base(event.Path)
	if !activityName.MatchString(label) || label == "." || label == ".." {
		label = ""
	}
	agent := &api.ChatAgent{Type: label, Calls: []api.ChatCall{}, Running: call.Running}
	switch event.Kind {
	case "started":
		if activityName.MatchString(event.Model) {
			agent.Description = "Model " + event.Model
		}
	case "completed":
		call.OK = true
	case "interrupted":
		agent.Description = "Interrupted"
	default:
		return api.ChatCall{}
	}
	call.Agent, call.Summary = agent, label
	return call
}
