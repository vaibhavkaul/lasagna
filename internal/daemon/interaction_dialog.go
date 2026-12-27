package daemon

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/chat"
)

// Only the labels and opaque action IDs cross the wire. The terminal key
// for an action belongs to this capture, never to the HTTP request.
type liveChoice struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Selected bool   `json:"selected,omitempty"`
	keypress string
	move     int
}
type livePanel struct {
	GuardStatus string       `json:"guard_status,omitempty"`
	State       string       `json:"state"`
	Kind        string       `json:"kind,omitempty"`
	Title       string       `json:"title,omitempty"`
	Body        string       `json:"body,omitempty"`
	Seen        string       `json:"seen,omitempty"`
	Actions     []liveChoice `json:"actions,omitempty"`
	Input       string       `json:"input,omitempty"`
	Background  string       `json:"background,omitempty"`
	Status      string       `json:"status,omitempty"`
	identity    string
	questions   int
}

func (p *livePanel) add(key, label, press string) {
	p.Actions = append(p.Actions, liveChoice{Key: key, Label: label, keypress: press})
}

var (
	toggleHint      = regexp.MustCompile(`(?i)\bspace (?:to )?(?:toggle|select|check)\b`)
	optionRow       = regexp.MustCompile(`^([›⟩❯►▶→>]?)[ \t]*([0-9]{1,2})[.)]\s+(.+)$`)
	questionTitle   = regexp.MustCompile(`(?i)^(?:question [0-9]+(?:/| of )[0-9]+|(?:◆\s*)?request user input\b)`)
	permissionTitle = regexp.MustCompile(`(?i)^(?:(?:◆|●)\s*)?(?:would you like to (?:run|make|allow|apply|approve|grant|proceed)|allow (?:this |the |muse |codex )|approve (?:this |the |command|changes|execution)|permission (?:request|required)|do you want to (?:allow|run|make|proceed|apply)|do you trust this (?:folder|workspace)|hooks need review|grant (?:additional )?permissions|confirm (?:full access|unrestricted))`)
	menuTitle       = regexp.MustCompile(`(?i)^(?:choose (?:a |an )?(?:model|effort|permission|theme|mode)|select (?:a |an )?(?:model|reasoning|effort|permission|syntax theme|theme|mode|review|preset|skill)|update model permissions|permissions$|effort\s*\||model\s*\||reasoning effort|change (?:model|permissions)|manage (?:mcp|skills)|review hooks|implement this plan\??$)`)
	progressTimer   = regexp.MustCompile(`(— running|running|working) \((?:\d+[hms] ?)+\)`)
	colorAccount    = regexp.MustCompile(`(?i)(?:\b(?:account|email|login|auth token|session id|organization)\b|\S+@\S+\.\S+)`)
	bgLine          = regexp.MustCompile(`(?i)\b[0-9]+ background terminal[s]? running\b`)
)

func cleanLines(raw string) []string {
	var out []string
	for l := range strings.SplitSeq(raw, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && strings.Trim(l, "─│ ╭╮╰╯┌┐└┘") != "" {
			out = append(out, l)
		}
	}
	return out
}

func publicPanelText(lines []string) string {
	var safe []string
	for _, line := range lines {
		if colorAccount.MatchString(line) {
			continue
		}
		safe = append(safe, line)
	}
	return chat.ActivityText(strings.Join(safe, "\n"))
}

func hookTable(lines []string) bool {
	for _, line := range lines[:min(len(lines), 3)] {
		if strings.Join(strings.Fields(line), " ") == "Event Installed Active Review Description" {
			return true
		}
	}
	return false
}

// A native dialog must have a known heading and its own interaction footer.
// Do not treat a numbered list in an assistant reply as an approval.
func parseLiveDialog(agent, screen string) (livePanel, bool) {
	lines := cleanLines(screen)
	if len(lines) == 0 {
		return livePanel{}, false
	}
	last := len(lines) - 1
	// Muse renders its user-input dialog above a (disabled) composer.
	aboveComposer := agent == "muse" && last >= 2 && lines[last-1] == "❯"
	if aboveComposer {
		last -= 2
		if strings.HasPrefix(lines[last], "── Voice input (") && last > 0 {
			last--
		}
	} else if agent == "muse" && last >= 1 && lines[last-1] == "Change approval defaults in /permissions" {
		last--
	}
	lines = lines[:last+1]
	footer := strings.ToLower(lines[last])
	if strings.Contains(footer, "? for shortcuts") || strings.Contains(footer, "/ for commands") {
		return livePanel{}, false
	}
	hasFooter := strings.Contains(footer, "esc") && (strings.Contains(footer, "enter") || strings.Contains(footer, "close") || strings.Contains(footer, "cancel") || strings.Contains(footer, "select"))
	var p livePanel
	start := -1
	for i := last; i >= 0; i-- {
		l := lines[i]
		switch {
		case agent == "codex" && l == "Hooks" && i < last && hookTable(lines[i+1:last]) && footer == "t trust all · enter review · esc close":
			// This is a read-only view. Trust changes need the full review in Terminal.
			p.Kind = "command"
		case agent == "muse" && footer == "esc to close" && last > 0 && lines[last-1] == "For CLI options: muse --help" &&
			(l == "[General]  Commands  Custom commands" || l == "General  [Commands]  Custom commands" || l == "General  Commands  [Custom commands]"):
			p.Kind = "command"
			p.add("left", "Previous tab", "Left")
			p.add("right", "Next tab", "Right")
		case questionTitle.MatchString(l):
			p.Kind = "question"
		case permissionTitle.MatchString(l):
			p.Kind = "permission"
		case menuTitle.MatchString(l):
			p.Kind = "picker"
		case agent == "codex" && strings.HasPrefix(l, "Warnings · ") && strings.Contains(footer, "esc dismiss & close"):
			p.Kind = "command"
		case strings.HasPrefix(l, ">_ Session status") || strings.HasPrefix(l, "Session status") || strings.HasPrefix(l, "Usage limits"):
			p.Kind = "command"
		case strings.HasPrefix(l, "Tasks ·") && strings.Contains(l, "Esc"):
			p.Kind = "background"
		default:
			continue
		}
		start = i
		break
	}
	if start < 0 || (aboveComposer && p.Kind != "question") {
		return livePanel{}, false
	}
	lines = lines[start:]
	p.Title = progressTimer.ReplaceAllString(lines[0], "$1")
	review := agent == "muse" && p.Kind == "question" && len(lines) >= 3 && strings.HasPrefix(lines[1], "Review answers before submit · Enter to edit or submit")
	if !hasFooter && !review && !(agent == "muse" && p.Kind == "permission" && footer == "change approval defaults in /permissions") && p.Kind != "background" && !(agent == "muse" && p.Title == "Permissions" && optionRow.MatchString(lines[len(lines)-1])) {
		return livePanel{}, false
	}
	p.State = "waiting"
	p.identity = progressTimer.ReplaceAllString(strings.Join(lines, "\n"), "$1")
	p.Body = publicPanelText(lines[1:])
	// These are native UI headings, not the model's reasoning content.
	if strings.HasPrefix(p.Title, "Select Reasoning Level") {
		p.Title = "Select effort"
	} else if strings.HasPrefix(p.Title, "Effort  |") {
		p.Title = "Effort"
	} else {
		p.Title = publicPanelText([]string{p.Title})
		if strings.HasPrefix(p.Title, ">_ Session status") {
			p.Title = "Session status"
		}
	}
	if p.Title == "" {
		return livePanel{}, false
	}
	if p.Kind == "command" {
		if p.Title == "Hooks" {
			p.add("up", "Previous event", "Up")
			p.add("down", "Next event", "Down")
		} else if agent == "muse" && footer == "esc to close" && strings.Contains(p.Title, "Custom commands") {
			p.Body = publicPanelText(lines)
			p.Title = "Muse help"
		}
		p.State = "idle"
		if strings.Contains(footer, "k keep & next") {
			p.add("next", "Keep and continue", "k")
		}
		if strings.Contains(footer, "tabs") {
			p.add("left", "Previous tab", "Left")
			p.add("right", "Next tab", "Right")
		}
		if strings.Contains(footer, "esc dismiss & close") {
			p.add("close", "Dismiss and close", "Escape")
		} else {
			p.add("close", "Close", "Escape")
		}
		return p, true
	}
	if p.Kind == "background" {
		if !strings.Contains(p.identity, "no running or recent work") {
			p.add("up", "Previous task", "Up")
			p.add("down", "Next task", "Down")
			p.add("open", "Open task", "Enter")
			if strings.Contains(strings.ToLower(lines[0]), "x stop") {
				p.add("stop", "Stop task", "x")
			}
		}
		p.add("close", "Close", "Escape")
		return p, true
	}
	if review {
		p.add("up", "Previous", "Up")
		p.add("down", "Next", "Down")
		for _, row := range lines[2:] {
			if strings.HasPrefix(row, "⟩ ") {
				action := "Edit answer"
				switch row {
				case "⟩ Submit answers":
					action = "Submit answers"
				case "⟩ Interrupt turn":
					action = "Interrupt turn"
				}
				p.add("confirm", action, "Enter")
			}
		}
		p.add("back", "Back", "Escape")
		return p, true
	}
	selected := -1
	var choices []string

	validRows, markers := true, 0
	inputOpen := false
	for _, l := range lines[1:] {
		if p.Kind == "question" && ((agent == "muse" && (strings.HasPrefix(l, "Note (optional): ") || strings.HasPrefix(l, "Clarify: ")) && strings.HasSuffix(l, "▌")) ||
			(agent == "codex" && strings.Contains(footer, "clear notes") && (l == "› Add notes" || l == "› Type your answer"))) {
			inputOpen = true
			if strings.HasSuffix(l, ": ▌") || l == "› Add notes" || l == "› Type your answer" {
				p.Input = "Type your answer"
			}
			continue
		}
		if match := optionRow.FindStringSubmatch(l); match != nil {
			if match[2] != strconv.Itoa(len(choices)+1) {
				validRows = false
			}
			if match[1] != "" {
				markers++
				if agent == "codex" && match[1] != "›" || agent == "muse" && match[1] != "⟩" {
					validRows = false
				}
				selected = len(choices)
			}
			choices = append(choices, match[3])
		}
	}
	if p.Kind == "question" && strings.Contains(footer, "clear notes") {
		inputOpen = true
	}
	if p.Kind == "question" && inputOpen {
		if p.Input == "" {
			p.add("confirm", "Submit current answer", "Enter")
		}
		p.add("back", "Back to options", "Tab")
		p.add("cancel", "Cancel", "Escape")
		return p, true
	}
	if selected < 0 && p.Kind == "picker" && agent == "muse" && len(choices) == 0 && len(lines) > 2 {
		// The model and effort menus use plain rows with a single selection caret.
		for _, l := range lines[1 : len(lines)-1] {
			if strings.HasPrefix(l, "$") || strings.HasPrefix(l, "cached /") || l == "filter" || l == "↑" || l == "↓" {
				continue
			}
			if strings.HasPrefix(l, "⟩ ") {
				selected = len(choices)
				l = strings.TrimPrefix(l, "⟩ ")
			}
			choices = append(choices, l)
		}
	}
	if selected < 0 || len(choices) == 0 || len(choices) > 32 {
		if p.Kind == "question" && strings.Contains(footer, "submit answer") {
			p.add("cancel", "Cancel", "Escape")
			return p, true
		}
		return livePanel{}, false
	}
	// Never approve from an incomplete preview. Keep the original text for
	// review in Terminal if a command or diff could not be represented safely.
	if p.Kind == "permission" {
		knownFooter := agent == "codex" && footer == "press enter to confirm or esc to cancel" ||
			agent == "muse" && footer == "change approval defaults in /permissions"
		if !knownFooter || markers != 1 || !validRows || len(choices) < 2 ||
			strings.Contains(choices[selected], " ... (p)") ||
			(strings.Contains(p.Title, "run the following command") && !strings.Contains(p.Body, "$ ")) ||
			p.Title != lines[0] || p.Body != strings.Join(lines[1:], "\n") ||
			strings.Contains(p.identity, "…") || strings.Contains(strings.ReplaceAll(p.identity, " ... (p)", ""), "...") ||
			len(p.identity) > chat.MaxActivityDetail || len(lines) > 24 {
			return livePanel{State: "waiting", Kind: "notice", Title: "Review in Terminal", Body: "Review the complete permission request in Terminal."}, true
		}
	}
	for i, c := range choices {
		label := chat.ActivityText(strings.SplitN(c, "  ", 2)[0])
		if label == "" || p.Kind == "permission" && strings.Contains(c, " ... (p)") {
			continue
		}
		p.Actions = append(p.Actions, liveChoice{Key: fmt.Sprintf("row-%d", i), Label: label, Selected: i == selected, move: i - selected})
	}
	if strings.Contains(footer, "move") || strings.Contains(p.identity, "\n↓") || strings.Contains(p.identity, "\n↑") {
		p.add("up", "Previous", "Up")
		p.add("down", "Next", "Down")
	}
	if strings.Contains(footer, "navigate questions") {
		p.add("left", "Previous question", "Left")
		p.add("right", "Next question", "Right")
	}
	if p.Kind == "question" && strings.Contains(footer, "tab") {
		p.add("notes", "Add a note", "Tab")
	}
	if p.Kind != "permission" && toggleHint.MatchString(footer) {
		p.add("toggle", "Toggle choice", "Space")
	}
	confirm := "Confirm"
	if p.Kind == "permission" {
		confirm = "Confirm " + strings.SplitN(choices[selected], "  ", 2)[0]
	}
	if p.Kind == "question" {
		confirm = "Submit answer"
	}
	p.add("confirm", confirm, "Enter")
	p.add("cancel", "Cancel", "Escape")
	return p, true
}

// MCP status rows sit next to arbitrary startup errors, URLs and environment
// details. Copy only a server identifier and an enumerated connection state.
var (
	codexMCP      = regexp.MustCompile(`^• ([A-Za-z0-9_.-]{1,80})(?: \(environment [^()]+\))?: (connected|disabled|failed|starting|disconnected)(?: \([0-9]+ tools?\))?$`)
	museMCPName   = regexp.MustCompile(`^SERVER\s+"([A-Za-z0-9_.-]{1,80})"$`)
	museMCPStatus = regexp.MustCompile(`^STATUS\s+(connected|disabled|failed|starting|disconnected)$`)
)

func mcpSummary(lines []string) string {
	var out []string
	var name, kind string
	for _, line := range lines {
		row := strings.Trim(line, "│ ")
		switch row {
		case "🔌  MCP Tools":
			out, kind, name = nil, "codex", ""
		case "MCP TOOLS":
			out, kind, name = nil, "muse", ""
		default:
			if kind == "codex" {
				if m := codexMCP.FindStringSubmatch(row); m != nil {
					out = append(out, m[1]+" · "+m[2])
				}
			} else if kind == "muse" && strings.HasPrefix(line, "│") {
				if strings.HasPrefix(row, "SERVER ") {
					name = ""
					if m := museMCPName.FindStringSubmatch(row); m != nil {
						name = m[1]
					}
				} else if m := museMCPStatus.FindStringSubmatch(row); m != nil && name != "" {
					out = append(out, name+" · "+m[1])
					name = ""
				}
			}
		}
	}
	return publicPanelText(out)
}
