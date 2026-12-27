package commands

import "github.com/vaibhavkaul/lasagna/internal/api"

// Native is a curated set of commands from Codex 0.180 and Muse 1.5.5.
// Their menus and command output live in the TUI, outside the chat log.
// Omit commands that replace the thread under a running work.
func Native(agent string) []api.Command {
	var list []api.Command
	add := func(name, description string) {
		list = append(list, api.Command{Name: name, Description: description, Source: SourceBuiltin, Interactive: true})
	}
	if agent != "codex" && agent != "muse" {
		return list
	}
	add("model", "Choose a model")
	add("status", "Show session status")
	add("permissions", "Review agent permissions")
	add("compact", "Summarize the conversation to free up context")
	add("mcp", "Manage MCP connections")
	add("skills", "Browse available skills")
	add("plan", "Switch to planning mode")
	add("copy", "Copy the latest response")
	add("export", "Export the conversation")
	add("theme", "Choose a terminal theme")
	if agent == "codex" {
		add("diff", "Inspect changes")
		add("review", "Review code changes")
		add("hooks", "Review configured hooks")
		add("warnings", "Show warnings")
		add("presets", "Browse saved prompts and commands")
		add("config", "Inspect configuration")
		add("ps", "Show background terminals")
		add("stop", "Stop background terminals")
		add("pwd", "Show the working directory")
	} else {
		add("help", "Show Muse commands and shortcuts")
		add("usage", "Check usage")
		add("effort", "Choose the model effort level")
		add("tasks", "View tasks")
		add("settings", "Manage Muse settings")
		add("doctor", "Check the Muse setup")
	}
	return list
}
