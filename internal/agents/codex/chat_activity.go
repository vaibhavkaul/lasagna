package codex

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

// Tool activity comes from explicit runtime events and selected result fields.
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
	case "image_generation_begin", "image_generation_end":
		call = artifactActivity(kind == "image_generation_begin", payload)
	case "context_compacted", "token_count", "warning", "plan_update":
		return chatSessionActivity(kind, at, payload)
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
	case "ImageGeneration":
		call = artifactActivity(running, payload)
	case "CollabAgentToolCall":
		if running {
			return nil
		}
		return collabActivity(at, payload)
	case "Plan", "ContextCompaction", "EnteredReviewMode", "ExitedReviewMode":
		if running {
			return nil
		}
		return chatSessionActivity(kind, at, payload)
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
		ID         string          `json:"id"`
		CallID     string          `json:"call_id"`
		Command    json.RawMessage `json:"command"`
		ExitCode   *int            `json:"exit_code"`
		Status     string          `json:"status"`
		Background bool            `json:"background"`
		Source     string          `json:"source"`
		ProcessID  string          `json:"process_id"`
		Output     string          `json:"aggregated_output"`
		Stdout     string          `json:"stdout"`
		Stderr     string          `json:"stderr"`
		Parsed     []struct {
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
	call := newActivity("Bash", "exec", event.ID, running || event.Status == "in_progress" || event.Status == "backgrounded")
	call.Background = event.Background || event.Status == "backgrounded"
	if event.Source == "unified_exec_startup" || event.Source == "unified_exec_interaction" {
		if id, err := strconv.ParseInt(event.ProcessID, 10, 32); err == nil && id > 0 {
			call.ActivityAlias = "codex-process:" + strconv.FormatInt(id, 10)
		}
	}
	if len(event.Parsed) == 1 {
		action := event.Parsed[0]
		switch action.Type {
		case "read":
			call.Tool, call.Path = "Read", chat.ActivityPath(action.Path)
		case "search":
			call.Tool, call.Path = "Grep", chat.ActivityPath(action.Path)
		case "list_files":
			call.Tool, call.Path = "Glob", chat.ActivityPath(action.Path)
		}
	}
	call.Summary = call.Path
	call.Detail = chat.ActivitySection("Command", chat.ActivityCommand(event.Command))
	if call.Running {
		return call, 0
	}
	switch event.Status {
	case "declined":
		call.Summary = appendActivityDetail(call.Summary, "Declined")
	case "failed":
	case "cancelled", "interrupted":
		call.Summary = appendActivityDetail(call.Summary, "Interrupted")
	case "timed_out":
		call.Summary = appendActivityDetail(call.Summary, "Timed out")
	case "", "completed":
		call.OK = event.Status == "completed" && event.ExitCode == nil || event.ExitCode != nil && *event.ExitCode == 0
	default:
		return api.ChatCall{}, 0
	}
	if event.ExitCode != nil && event.Status != "declined" {
		call.ExitCode = event.ExitCode
		call.Summary = appendActivityDetail(call.Summary, "Exit code "+strconv.Itoa(*event.ExitCode))
	}
	if call.Tool == "Bash" && event.Status != "declined" && (len(event.Command) == 0 || call.Detail != "") {
		output := event.Output
		if output == "" {
			output = strings.Join([]string{event.Stdout, event.Stderr}, "\n")
		}
		call.Detail = chat.MergeActivityDetail(call.Detail, chat.ActivitySection("Output", chat.ActivityText(output)))
	}
	return call, event.Duration.milliseconds()
}

// Unified exec records an initially yielded command as a completed tool item.
// Its typed tool envelope distinguishes a live terminal from an exit. Only
// that lifecycle signal is read from the envelope.
func backgroundActivity(at string, payload json.RawMessage) []api.ChatItem {
	var record struct {
		Type   string `json:"type"`
		Output []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"output"`
	}
	if json.Unmarshal(payload, &record) != nil || record.Type != "custom_tool_call_output" {
		return nil
	}
	for _, part := range record.Output[:min(len(record.Output), 8)] {
		if part.Type != "input_text" || len(part.Text) > 32<<10 {
			continue
		}
		var envelope struct {
			ChunkID   string   `json:"chunk_id"`
			ProcessID int32    `json:"session_id"`
			Elapsed   *float64 `json:"wall_time_seconds"`
			Tokens    *int     `json:"original_token_count"`
			ExitCode  *int     `json:"exit_code"`
		}
		if json.Unmarshal([]byte(part.Text), &envelope) != nil || !activityID.MatchString(envelope.ChunkID) ||
			envelope.ProcessID <= 0 || envelope.Elapsed == nil || envelope.Tokens == nil || envelope.ExitCode != nil {
			continue
		}
		call := api.ChatCall{ID: "codex-process:" + strconv.FormatInt(int64(envelope.ProcessID), 10), Running: true, Background: true}
		return activityItem(at, call, 0)
	}
	return nil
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
	paths := make([]string, 0, len(event.Changes))
	for path := range event.Changes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var details []string
	for _, path := range paths {
		change := event.Changes[path]
		name := chat.ActivityPath(path)
		if len(event.Changes) == 1 {
			call.Path = name
		}
		switch change.Type {
		case "add":
			call.Added += patchLineCount(change.Content)
			if len(details) < 8 {
				if added := chat.ActivityFilePreview(name, change.Content); added != "" {
					details = append(details, chat.ActivitySection(name, added))
				}
			}
		case "delete":
			call.Removed += patchLineCount(change.Content)
		case "update":
			added, removed := diffLineCounts(change.Diff)
			call.Added, call.Removed = call.Added+added, call.Removed+removed
			if name != "" && len(details) < 8 {
				details = append(details, chat.ActivitySection(name, chat.ActivityDiff(change.Diff)))
			}
		}
	}
	call.Summary = call.Path
	if len(event.Changes) > 1 {
		call.Summary = strconv.Itoa(len(event.Changes)) + " files"
		var names []string
		for _, path := range paths[:min(len(paths), 12)] {
			if name := chat.ActivityPath(path); name != "" {
				names = append(names, name)
			}
		}
		details = append([]string{strings.Join(names, "\n")}, details...)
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
			details = nil
		}
	}
	call.Detail = chat.MergeActivityDetail(details...)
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
		ID         string          `json:"id"`
		CallID     string          `json:"call_id"`
		Server     string          `json:"server"`
		Tool       string          `json:"tool"`
		Status     string          `json:"status"`
		Arguments  json.RawMessage `json:"arguments"`
		Invocation struct {
			Server    string          `json:"server"`
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"invocation"`
		Duration eventDuration   `json:"duration"`
		Result   json.RawMessage `json:"result"`
	}
	var result struct {
		IsError bool            `json:"isError"`
		Success json.RawMessage `json:"Ok"`
		Error   json.RawMessage `json:"Err"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}, 0
	}
	if len(event.Result) != 0 && json.Unmarshal(event.Result, &result) != nil {
		return api.ChatCall{}, 0
	}
	if event.ID == "" {
		event.ID = event.CallID
		event.Server, event.Tool = event.Invocation.Server, event.Invocation.Tool
		event.Arguments = event.Invocation.Arguments
	}
	tool := "MCP tool"
	if activityName.MatchString(event.Server) && activityName.MatchString(event.Tool) &&
		chat.ActivityText(event.Server) == event.Server && chat.ActivityText(event.Tool) == event.Tool {
		tool = "mcp__" + event.Server + "__" + event.Tool
	}
	call := newActivity(tool, "mcp", event.ID, running)
	if tool == chat.ArtifactPresentationTool {
		call.Presentation = chat.ArtifactPresentation(tool, event.Arguments)
	} else {
		call.Detail = chat.ActivitySection("Parameters", chat.ActivityParameters(event.Arguments))
	}
	if running {
		return call, 0
	}
	switch event.Status {
	case "completed":
		call.OK = !result.IsError
	case "failed":
	case "":
		if len(result.Success) == 0 && len(result.Error) == 0 {
			return api.ChatCall{}, 0
		}
		var success struct {
			IsError bool `json:"isError"`
		}
		call.OK = len(result.Error) == 0 && json.Unmarshal(result.Success, &success) == nil && !success.IsError
	default:
		return api.ChatCall{}, 0
	}
	if !call.OK {
		call.Summary = "MCP tool failed"
	}
	rawResult := event.Result
	if len(result.Success) > 0 {
		rawResult = result.Success
	}
	if len(result.Error) == 0 {
		detail, links := chat.ActivityMCPResult(rawResult)
		label := "Result"
		if !call.OK {
			label = "Error"
		}
		call.Detail = chat.MergeActivityDetail(call.Detail, chat.ActivitySection(label, detail))
		call.Links = links
	}
	return call, event.Duration.milliseconds()
}

func webActivity(running bool, payload json.RawMessage) api.ChatCall {
	var event struct {
		ID     string `json:"id"`
		CallID string `json:"call_id"`
		Query  string `json:"query"`
		Action struct {
			Type    string   `json:"type"`
			URL     string   `json:"url"`
			Query   string   `json:"query"`
			Queries []string `json:"queries"`
			Pattern string   `json:"pattern"`
		} `json:"action"`
		Results []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"results"`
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
	var details []string
	for _, query := range append(event.Action.Queries[:min(len(event.Action.Queries), 6)], event.Action.Query, event.Query, event.Action.Pattern) {
		details = append(details, chat.ActivityText(query))
	}
	urls := []string{event.Action.URL}
	for _, result := range event.Results[:min(len(event.Results), 8)] {
		if len(chat.ActivityLinks(result.URL)) > 0 {
			urls = append(urls, result.URL)
			details = append(details, chat.ActivityText(result.Title))
		}
	}
	call.Detail = chat.MergeActivityDetail(details...)
	call.Links = chat.ActivityLinks(urls...)
	call.OK = !running
	return call
}

func subagentActivity(payload json.RawMessage) api.ChatCall {
	var event struct {
		ID      string `json:"agent_thread_id"`
		Path    string `json:"agent_path"`
		Kind    string `json:"kind"`
		Model   string `json:"model"`
		Prompt  string `json:"prompt"`
		Task    string `json:"task"`
		Message string `json:"message"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}
	}
	call := newActivity("Agent", "agent", event.ID, event.Kind == "started")
	label := filepath.Base(event.Path)
	if !activityName.MatchString(label) || label == "." || label == ".." || chat.ActivityText(label) != label {
		label = ""
	}
	agent := &api.ChatAgent{Type: label, Calls: []api.ChatCall{}, Running: call.Running}
	switch event.Kind {
	case "started":
		if activityName.MatchString(event.Model) && chat.ActivityText(event.Model) == event.Model {
			agent.Description = "Model " + event.Model
		}
		call.Detail = chat.ActivitySection("Task", chat.ActivityText(firstActivityText(event.Task, event.Prompt)))
	case "completed":
		call.OK = true
		call.Detail = chat.ActivitySection("Final summary", chat.ActivityText(firstActivityText(event.Summary, event.Message)))
	case "interrupted":
		agent.Description = "Interrupted"
	default:
		return api.ChatCall{}
	}
	call.Agent, call.Summary = agent, label
	return call
}

func firstActivityText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func collabActivity(at string, payload json.RawMessage) []api.ChatItem {
	var event struct {
		Tool   string `json:"tool"`
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
		Agents map[string]struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"agents_states"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return nil
	}
	ids := make([]string, 0, len(event.Agents))
	for id := range event.Agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var items []api.ChatItem
	for _, id := range ids[:min(len(ids), 32)] {
		state := event.Agents[id]
		call := newActivity("Agent", "agent", id, false)
		call.Agent = &api.ChatAgent{Calls: []api.ChatCall{}}
		switch state.Status {
		case "completed":
			call.OK = true
			call.Detail = chat.ActivitySection("Final summary", chat.ActivityText(state.Message))
		case "errored":
			call.Agent.Description = "Failed"
		case "interrupted", "shutdown":
			call.Agent.Description = "Interrupted"
		case "pending_init", "pendingInit", "running":
			if event.Tool != "spawn_agent" && event.Tool != "spawnAgent" {
				continue
			}
			call.Running, call.Agent.Running = true, true
			call.Detail = chat.ActivitySection("Task", chat.ActivityText(event.Prompt))
			if activityName.MatchString(event.Model) && chat.ActivityText(event.Model) == event.Model {
				call.Agent.Description = "Model " + event.Model
			}
		default:
			continue
		}
		items = append(items, activityItem(at, call, 0)...)
	}
	return items
}

func artifactActivity(running bool, payload json.RawMessage) api.ChatCall {
	var event struct {
		ID     string `json:"id"`
		CallID string `json:"call_id"`
		Status string `json:"status"`
		Path   string `json:"saved_path"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return api.ChatCall{}
	}
	if event.ID == "" {
		event.ID = event.CallID
	}
	call := newActivity("Image generation", "artifact", event.ID, running)
	call.Path = chat.ActivityPath(event.Path)
	call.Summary = call.Path
	call.OK = !running && (event.Status == "completed" || event.Status == "succeeded")
	if call.OK && len(event.Path) <= 4096 {
		call.ArtifactPath = event.Path
	}
	return call
}

func chatSessionActivity(kind, at string, payload json.RawMessage) []api.ChatItem {
	item := api.ChatItem{Kind: api.ChatNote, At: at}
	switch kind {
	case "context_compacted", "ContextCompaction":
		item.Text = "Context compacted"
	case "warning":
		item.Text = "Codex reported a warning. Open Terminal for details."
	case "EnteredReviewMode":
		item.Text = "Review mode enabled"
	case "ExitedReviewMode":
		item.Text = "Review mode ended"
	case "token_count":
		var event struct {
			Info struct {
				Limit int64 `json:"model_context_window"`
				Last  struct {
					Used int64 `json:"input_tokens"`
				} `json:"last_token_usage"`
			} `json:"info"`
		}
		if json.Unmarshal(payload, &event) != nil || event.Info.Limit <= 0 || event.Info.Limit > 1_000_000_000 || event.Info.Last.Used < event.Info.Limit*4/5 {
			return nil
		}
		item.Text = "Context usage: " + strconv.FormatInt(event.Info.Last.Used, 10) + " of " + strconv.FormatInt(event.Info.Limit, 10) + " tokens"
	case "Plan", "plan_update":
		var event struct {
			Text string `json:"text"`
			Plan []struct {
				Step   string `json:"step"`
				Status string `json:"status"`
			} `json:"plan"`
		}
		if json.Unmarshal(payload, &event) != nil {
			return nil
		}
		var lines []string
		for _, step := range event.Plan[:min(len(event.Plan), 12)] {
			status := "Pending"
			switch step.Status {
			case "in_progress", "inProgress":
				status = "In progress"
			case "completed":
				status = "Done"
			case "pending":
			default:
				continue
			}
			if text := chat.ActivityText(step.Step); text != "" {
				lines = append(lines, status+" · "+text)
			}
		}
		detail := chat.MergeActivityDetail(strings.Join(lines, "\n"), chat.ActivityText(event.Text))
		if detail == "" {
			return nil
		}
		item.Text = "Plan updated\n" + detail
	default:
		return nil
	}
	return []api.ChatItem{item}
}
