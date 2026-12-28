package muse

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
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
			Kind       string          `json:"kind"`
			ID         string          `json:"effect_id"`
			TaskID     string          `json:"task_id"`
			CallID     string          `json:"call_id"`
			Tool       string          `json:"tool_name"`
			Input      json.RawMessage `json:"input"`
			Arguments  json.RawMessage `json:"arguments"`
			Args       json.RawMessage `json:"args"`
			Background bool            `json:"background"`
			Duration   int64           `json:"duration_ms"`
			Result     struct {
				Kind          string `json:"kind"`
				VisibleOutput string `json:"visible_output"`
				ExitCode      *int   `json:"exit_code"`
				Completion    struct {
					Kind     string          `json:"kind"`
					Value    json.RawMessage `json:"value"`
					Terminal struct {
						Kind          string `json:"kind"`
						VisibleOutput string `json:"visible_output"`
						ExitCode      *int   `json:"exit_code"`
					} `json:"terminal"`
				} `json:"task_completion"`
			} `json:"outcome"`
		} `json:"record"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil || payload.Kind != "tool_batch_effect" || !effectID.MatchString(payload.Record.ID) {
		return api.ChatItem{}
	}
	event := payload.Record
	call := api.ChatCall{ID: "effect:" + event.ID, At: item.At, Background: event.Background}
	if effectID.MatchString(event.TaskID) {
		call.ActivityAlias = "task:" + event.TaskID
	}
	if effectID.MatchString(event.CallID) {
		call.ActivityInputID = "input:" + event.CallID
	}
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
		museInput(&call, firstMuseRaw(event.Arguments, event.Args, event.Input))
	case r.PayloadType == "tool_batch.effect.terminal" && event.Kind == "terminal":
		call.Presentation = chat.ArtifactPresentation(call.Tool, firstMuseRaw(event.Arguments, event.Args, event.Input))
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
		end := event.Result.Completion.Terminal
		museResult(&call, event.Result.Completion.Value, firstMuseText(end.VisibleOutput, event.Result.VisibleOutput), end.ExitCode, event.Result.ExitCode)
		item.TookMS = max(event.Duration, 0)
	default:
		return api.ChatItem{}
	}
	item.Kind, item.Calls = api.ChatTools, []api.ChatCall{call}
	return item
}

func firstMuseRaw(values ...json.RawMessage) json.RawMessage {
	for _, value := range values {
		if len(value) != 0 && !bytes.Equal(value, []byte("null")) {
			return value
		}
	}
	return nil
}

func firstMuseText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func museInput(call *api.ChatCall, raw json.RawMessage) {
	if call.Tool == chat.ArtifactPresentationTool {
		call.Presentation = chat.ArtifactPresentation(call.Tool, raw)
		return
	}
	var encoded string
	if json.Unmarshal(raw, &encoded) == nil && json.Valid([]byte(encoded)) {
		raw = json.RawMessage(encoded)
	}
	var args struct {
		Command  json.RawMessage `json:"command"`
		Path     string          `json:"path"`
		FilePath string          `json:"file_path"`
		Content  string          `json:"content"`
		Query    string          `json:"query"`
		Pattern  string          `json:"pattern"`
		URL      string          `json:"url"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return
	}
	switch call.Tool {
	case "Bash":
		call.Detail = chat.ActivitySection("Command", chat.ActivityCommand(args.Command))
	case "Read", "Write", "Edit", "Glob", "Grep":
		call.Path = chat.ActivityPath(firstMuseText(args.Path, args.FilePath))
		call.Summary = call.Path
		if call.Tool == "Write" {
			call.Detail = chat.ActivitySection("Write", chat.ActivityFilePreview(call.Path, args.Content))
		}
		if call.Tool == "Grep" || call.Tool == "Glob" {
			call.Detail = chat.ActivitySection("Pattern", chat.ActivityText(firstMuseText(args.Pattern, args.Query)))
		}
	case "WebSearch", "WebFetch":
		call.Detail = chat.ActivitySection("Query", chat.ActivityText(args.Query))
		call.Links = chat.ActivityLinks(args.URL)
	default:
		if mcpName.MatchString(call.Tool) {
			call.Detail = chat.ActivitySection("Parameters", chat.ActivityParameters(raw))
		}
	}
}

type museInputEvent struct {
	Name   string          `json:"name"`
	CallID string          `json:"call_id"`
	Args   json.RawMessage `json:"args"`
}

func museInputs(item api.ChatItem, inputs []museInputEvent) api.ChatItem {
	for _, input := range inputs[:min(len(inputs), 64)] {
		if !effectID.MatchString(input.CallID) {
			continue
		}
		call := api.ChatCall{Tool: museTool(input.Name), ActivityInputID: "input:" + input.CallID}
		museInput(&call, input.Args)
		if call.Detail != "" || call.Path != "" || len(call.Links) > 0 || call.Presentation != nil {
			item.Calls = append(item.Calls, call)
		}
	}
	if len(item.Calls) == 0 {
		return api.ChatItem{}
	}
	item.Kind = api.ChatTools
	return item
}

func museTaskOutput(item api.ChatItem, id, chunk string, final bool) api.ChatItem {
	if !effectID.MatchString(id) || len(chunk) > 32<<10 || !json.Valid([]byte(chunk)) {
		return api.ChatItem{}
	}
	var shell struct {
		Command    json.RawMessage `json:"command"`
		Status     string          `json:"terminal_status"`
		Execution  string          `json:"execution_state"`
		TerminalID int64           `json:"session_id"`
		ExitCode   *int            `json:"exit_code"`
		Output     string          `json:"output"`
	}
	if json.Unmarshal([]byte(chunk), &shell) != nil {
		return api.ChatItem{}
	}
	call := api.ChatCall{ID: "task:" + id, At: item.At, Running: true}
	switch {
	case len(shell.Command) > 0 && shell.Status != "":
		if !museShellStatus(&call, shell.Status) {
			return api.ChatItem{}
		}
		call.ExitCode = shell.ExitCode
		if shell.ExitCode != nil {
			if call.Summary != "" {
				call.Summary += " · "
			}
			call.Summary += "Exit code " + strconv.Itoa(*shell.ExitCode)
			call.OK = call.OK && *shell.ExitCode == 0
		}
		if chat.ActivityCommand(shell.Command) != "" {
			call.Detail = chat.ActivitySection("Output", chat.ActivityText(shell.Output))
		}
	case final && len(shell.Command) > 0 && shell.Execution == "background_running" && shell.TerminalID > 0:
		call.Background = true
		if chat.ActivityCommand(shell.Command) != "" {
			call.Detail = chat.ActivitySection("Output", chat.ActivityText(shell.Output))
		}
	case final:
		// Muse can send the result on a task stream separate from its
		// named tool. The daemon checks the joined call before using this.
		call.PresentedVersion = chat.ArtifactVersionText(chunk)
		result, links := chat.ActivityResultText(chunk)
		call.Detail, call.Links = chat.ActivitySection("Result", result), links
	default:
		return api.ChatItem{}
	}
	if call.Running && !call.Background && call.Summary == "" && call.Detail == "" && len(call.Links) == 0 && call.PresentedVersion == nil {
		return api.ChatItem{}
	}
	item.Kind = api.ChatTools
	item.Calls = []api.ChatCall{call}
	return item
}

func museShellStatus(call *api.ChatCall, status string) bool {
	call.Running = false
	switch status {
	case "completed":
		call.OK = true
	case "cancelled":
		call.Summary = "Command stopped"
	case "failed":
		call.Summary = "Command failed"
	case "timed_out":
		call.Summary = "Command timed out"
	default:
		return false
	}
	return true
}

func museTaskTerminal(item api.ChatItem, id, status string) api.ChatItem {
	call := api.ChatCall{ID: "task:" + id, At: item.At, Background: true}
	if !effectID.MatchString(id) || !museShellStatus(&call, status) {
		return api.ChatItem{}
	}
	if call.OK {
		call.Summary = "Command completed"
	}
	item.Kind, item.Calls = api.ChatTools, []api.ChatCall{call}
	return item
}

func museResult(call *api.ChatCall, raw json.RawMessage, output string, exitCodes ...*int) {
	var value struct {
		MCPError bool   `json:"isError"`
		ExitCode *int   `json:"exit_code"`
		Output   string `json:"visible_output"`
		Added    int    `json:"added"`
		Removed  int    `json:"removed"`
		Path     string `json:"path"`
		Diff     string `json:"unified_diff"`
		Results  []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &value)
	if call.Tool == chat.ArtifactPresentationTool && call.OK && value.MCPError {
		call.OK = false
		call.Summary = "Tool failed"
	}
	if call.Tool == chat.ArtifactPresentationTool && call.OK {
		call.PresentedVersion = chat.ArtifactPresentedVersion(call.Tool, raw)
	}
	for _, code := range append(exitCodes, value.ExitCode) {
		if code != nil {
			call.ExitCode = code
			if call.Summary != "" {
				call.Summary += " · "
			}
			call.Summary += "Exit code " + strconv.Itoa(*code)
			// An explicit exit code identifies a shell result even when the
			// batch terminal record omits the tool name.
			call.Detail = chat.ActivitySection("Output", chat.ActivityText(firstMuseText(output, value.Output)))
			return
		}
	}
	if call.Tool == "Bash" || output != "" {
		call.Detail = chat.ActivitySection("Output", chat.ActivityText(firstMuseText(output, value.Output)))
	}
	if call.OK && (value.Added > 0 || value.Removed > 0 || value.Diff != "") {
		call.Path = chat.ActivityPath(value.Path)
		call.Added, call.Removed = max(value.Added, 0), max(value.Removed, 0)
		call.Detail = chat.ActivitySection("Changes", chat.ActivityDiff(value.Diff))
	}
	if call.Tool != chat.ArtifactPresentationTool && (mcpName.MatchString(call.Tool) || call.Tool == "") {
		detail, links := chat.ActivityMCPResult(raw)
		call.Detail = chat.MergeActivityDetail(call.Detail, chat.ActivitySection("Result", detail))
		call.Links = links
	}
	var urls, titles []string
	for _, result := range value.Results[:min(len(value.Results), 8)] {
		if len(chat.ActivityLinks(result.URL)) > 0 {
			urls = append(urls, result.URL)
			titles = append(titles, chat.ActivityText(result.Title))
		}
	}
	call.Links = chat.ActivityLinks(append(call.Links, urls...)...)
	call.Detail = chat.MergeActivityDetail(call.Detail, strings.Join(titles, "\n"))
}

func (r logRecord) subagentActivity(item api.ChatItem) api.ChatItem {
	var payload struct {
		Kind   string `json:"kind"`
		Record struct {
			Kind      string          `json:"kind"`
			ID        string          `json:"subagent_id"`
			Role      string          `json:"role"`
			Model     string          `json:"model"`
			Objective string          `json:"objective"`
			Task      string          `json:"task"`
			Summary   string          `json:"summary"`
			FinalText string          `json:"final_text"`
			Result    json.RawMessage `json:"result"`
			Outcome   string          `json:"result_report_outcome"`
			Error     json.RawMessage `json:"error_kind"`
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
		if subagentRole.MatchString(event.Role) && chat.ActivityText(event.Role) == event.Role {
			call.Summary, call.Agent.Type = event.Role, event.Role
		}
		if subagentRole.MatchString(event.Model) && chat.ActivityText(event.Model) == event.Model {
			call.Agent.Description = "Model " + event.Model
		}
		call.Detail = chat.ActivitySection("Task", chat.ActivityText(firstMuseText(event.Objective, event.Task)))
	case r.PayloadType == "subagent.control.result_ready" && event.Kind == "result_ready":
		switch {
		case len(event.Error) > 0 && !bytes.Equal(event.Error, []byte("null")):
			call.Agent.Description = "Failed"
		case event.Outcome == "reported":
			call.OK = true
			var result struct {
				Summary string `json:"summary"`
				Final   string `json:"final_answer"`
				Text    string `json:"final_text"`
			}
			_ = json.Unmarshal(event.Result, &result)
			call.Detail = chat.ActivitySection("Final summary", chat.ActivityText(firstMuseText(event.Summary, result.Summary, event.FinalText, result.Final, result.Text)))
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
	if mcpName.MatchString(name) && chat.ActivityText(name) == name {
		return name
	}
	return "Muse tool"
}

type museTodo struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

func musePlan(todos []museTodo) string {
	var steps []string
	for _, todo := range todos[:min(len(todos), 12)] {
		var status string
		switch todo.Status {
		case "pending":
			status = "Pending"
		case "in_progress", "inProgress":
			status = "In progress"
		case "completed":
			status = "Done"
		case "cancelled":
			status = "Cancelled"
		default:
			continue
		}
		if text := chat.ActivityText(todo.Text); text != "" {
			steps = append(steps, status+" · "+text)
		}
	}
	if len(steps) == 0 {
		return ""
	}
	return "Plan updated\n" + chat.MergeActivityDetail(strings.Join(steps, "\n"))
}

func (r logRecord) sessionActivity(item api.ChatItem, usage *chat.ContextUsage) api.ChatItem {
	var payload struct {
		Kind   string `json:"kind"`
		Record struct {
			Items []museTodo `json:"items"`
			Used  int64      `json:"used_tokens"`
			Limit int64      `json:"window_tokens"`
			Mode  string     `json:"mode"`
		} `json:"record"`
	}
	if json.Unmarshal(r.Payload, &payload) != nil {
		return api.ChatItem{}
	}
	switch {
	case r.PayloadType == "context.compaction.installed":
		*usage = chat.ContextUsage{}
		item.Text = "Context compacted"
	case r.PayloadType == "context.usage" && payload.Kind == "context_usage":
		usage.Update(payload.Record.Used, payload.Record.Limit)
		return api.ChatItem{}
	case r.PayloadType == "session.todo_list.changed" && payload.Kind == "todo_snapshot":
		item.Text = musePlan(payload.Record.Items)
		if item.Text == "" {
			return api.ChatItem{}
		}
	case r.PayloadType == "session.approval_mode.changed" && payload.Kind == "approval_mode":
		switch payload.Record.Mode {
		case "plan":
			item.Text = "Plan mode"
		case "default", "ask", "manual":
			item.Text = "Interactive approval mode"
		case "auto":
			item.Text = "Automatic approval mode"
		default:
			return api.ChatItem{}
		}
	case r.PayloadType == "session.warning" && payload.Kind == "system_notice":
		item.Text = "Muse reported a warning. Open Terminal for details."
	default:
		return api.ChatItem{}
	}
	item.Kind = api.ChatNote
	return item
}
