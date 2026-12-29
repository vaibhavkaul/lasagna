package chat

// Claude Code's dialogs as its screen shows them: the permission dialog
// (a header, the command or file in a dashed box, "Do you want to …?" and
// numbered options) and the AskUserQuestion selector. Everything that
// depends on how Claude Code draws them is in this file, so a change to
// its UI is fixed here. The fixtures in testdata/screens are captures of
// real sessions.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Dialog is a dialog read off the screen: what clients are shown, and what
// answering it needs to know.
type Dialog struct {
	Prompt api.Prompt
	// Cursor is the key of the row the highlight is on, or "" (a question's
	// Submit row).
	Cursor string
	// Last is the key of a question's last numbered row, its free-text row
	// included; Submit sits under it.
	Last string
	// TextOpen says the question's free-text row is open for typing.
	TextOpen bool
	// Typed is what the free-text row holds.
	Typed string
}

var (
	// ansi matches the escapes in a `capture-pane -e` line: colours and
	// styles, and OSC 8 hyperlinks.
	ansi = regexp.MustCompile(`\x1b\[[0-9;:?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

	rule        = regexp.MustCompile(`^\s*[─━]{8,}`)
	dashedRule  = regexp.MustCompile(`^\s*╌{8,}\s*$`)
	askQuestion = regexp.MustCompile(`^\s*(?:Do you want to|Would you like to) .+\?\s*$`)
	option      = regexp.MustCompile(`^\s*(❯\s*)?(\d+)\.\s+(.+?)\s*$`)
	firstOption = regexp.MustCompile(`^\s*(?:❯\s*)?1\.\s`)
	// The permission footer: "Esc to cancel · Tab to amend" on older
	// Claude Code, "Tab to amend · ctrl+x r to report unwanted prompt · Esc
	// to cancel" from 2.1.339.
	// 2.1.358 writes the keys in lower case: "esc to cancel".
	escFooter = regexp.MustCompile(`^\s*(?:[^·]+ · )*(?i:Esc to cancel)(?: · |\s*$)`)
	// The question footer. Older Claude Code starts it with "Enter to
	// select · " (and "-- INSERT -- · " while the free-text row is open);
	// 2.1.339 on puts the keys in another order: "↑/↓ to navigate · ←/→ to
	// switch · Enter to select", "Space to toggle" on a multi-select and
	// "Enter to submit" while the free-text row is open. 2.1.358 writes
	// them in lower case: "↑/↓ to navigate · enter to select · esc to
	// cancel".
	selectFooter = regexp.MustCompile(`^\s*(?:-- INSERT -- · )?(?:[^·]+ · )*(?i:Enter to select|Space to toggle|Enter to submit)(?: · |\s*$)`)
	// The tab bar of a dialog of several questions, which stays up on its
	// last step, "Review your answers": "←  ☐ Color  ✔ Submit  →" on older
	// Claude Code, "Ask  Color ✔   Fruit   Submit" from 2.1.339.
	tabBar = regexp.MustCompile(`^\s*(?:←.*✔ Submit\s+→|Ask\s{2,}\S.*\s{2,}Submit)\s*$`)
	// The header over a single question from 2.1.339: "Ask · Drink".
	askHeader  = regexp.MustCompile(`^\s*Ask · \S.*$`)
	checkbox   = regexp.MustCompile(`^\[([ ✔])\]\s*`)
	typeSome   = regexp.MustCompile(`^Type something(?: else)?\.?$`)
	autoDecide = regexp.MustCompile(`will automatically (block|allow) this request`)
)

// Strip removes the terminal escapes from a captured line.
func Strip(s string) string { return ansi.ReplaceAllString(s, "") }

// ReadDialog reads the dialog a captured agent pane shows, or nil when it
// shows none. Lines may hold escapes.
func ReadDialog(screen []string) *Dialog {
	lines := make([]string, len(screen))
	for i, l := range screen {
		lines[i] = strings.TrimRight(Strip(l), " ")
	}
	d := readPlan(lines)
	if d == nil {
		d = readPermission(lines)
	}
	if d == nil {
		d = readQuestion(lines)
	}
	if d != nil {
		d.Prompt.Seen = Seen(d.Prompt)
	}
	return d
}

// Seen identifies a dialog as shown: the same dialog gives the same Seen,
// whatever else on the screen changes.
func Seen(p api.Prompt) string {
	p.Seen = ""
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

type row struct {
	key      int
	label    string
	desc     []string
	selected bool
}

// readRows reads numbered options from lines[from:] up to a footer. A line
// that isn't an option continues the one before: a permission option's
// label wraps onto it, a question option's description sits on it.
func readRows(lines []string, from int, wrapped bool) []row {
	var rows []row
	for _, l := range lines[from:] {
		if selectFooter.MatchString(l) || escFooter.MatchString(l) {
			break
		}
		m := option.FindStringSubmatch(l)
		if m == nil {
			if n := len(rows); n > 0 && strings.TrimSpace(l) != "" && !rule.MatchString(l) {
				if wrapped {
					rows[n-1].label += " " + strings.TrimSpace(l)
				} else {
					rows[n-1].desc = append(rows[n-1].desc, strings.TrimSpace(l))
				}
			}
			continue
		}
		k, _ := strconv.Atoi(m[2])
		rows = append(rows, row{key: k, label: m[3], selected: m[1] != ""})
	}
	return rows
}

func lastIndex(lines []string, ok func(string) bool) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if ok(lines[i]) {
			return i
		}
	}
	return -1
}

// tools are the permission dialog's headers, by the tool they ask for.
var tools = map[string]string{
	"Bash command":   "Bash",
	"Edit file":      "Edit",
	"Create file":    "Write",
	"Write file":     "Write",
	"Overwrite file": "Write",
	"Read file":      "Read",
	"Edit notebook":  "NotebookEdit",
}

func readPermission(lines []string) *Dialog {
	qAt := lastIndex(lines, askQuestion.MatchString)
	if qAt < 0 {
		return nil
	}
	// A live dialog ends with its footer; one quoted in a reply doesn't.
	footer := -1
	for i := qAt + 1; i < len(lines); i++ {
		if escFooter.MatchString(lines[i]) {
			footer = i
			break
		}
	}
	if footer < 0 {
		return nil
	}
	rows := readRows(lines, qAt+1, true)
	if len(rows) == 0 {
		return nil
	}
	ruleAt := lastIndex(lines[:qAt], rule.MatchString)
	body := lines[ruleAt+1 : qAt]
	boxStart := -1
	for i, l := range body {
		if dashedRule.MatchString(l) {
			boxStart = i
			break
		}
	}
	boxEnd := lastIndex(body, dashedRule.MatchString)
	hasBox := boxStart >= 0 && boxEnd > boxStart
	p := api.Prompt{Kind: api.PromptPermission}
	switch {
	case (boxEnd >= 0 && boxStart == boxEnd) || (ruleAt < 0 && hasBox) || ruleAt < 0:
		// Taller than the screen: its top, and so the tool, is cut off.
		if hasBox {
			p.Input = boxText(body[boxStart+1 : boxEnd])
		} else if boxEnd >= 0 {
			p.Input = boxText(body[:boxEnd])
		}
	default:
		head := -1
		for i, l := range body {
			if strings.TrimSpace(l) != "" {
				head = i
				break
			}
		}
		if head < 0 {
			break
		}
		header := strings.TrimSpace(body[head])
		header, from, _ := strings.Cut(header, " · from the ")
		p.Subagent = strings.TrimSuffix(from, " agent")
		p.Tool = header
		if t, ok := tools[header]; ok {
			p.Tool = t
		}
		var desc []string
		end := len(body)
		if hasBox {
			end = boxStart
		}
		for _, l := range body[head+1 : end] {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "Tip:") || strings.HasPrefix(l, "This command requires approval") {
				continue
			}
			desc = append(desc, l)
		}
		switch {
		case p.Tool == "Bash" && hasBox:
			p.Input = boxText(body[boxStart+1 : boxEnd])
		case len(desc) > 0 && p.Tool != "Bash":
			// A file tool's line under the header is the file.
			p.Input = desc[0]
		case hasBox:
			p.Input = boxText(body[boxStart+1 : boxEnd])
		default:
			p.Input = strings.Join(desc, "\n")
		}
	}
	p.Prompt = strings.TrimSpace(lines[qAt])
	d := &Dialog{Prompt: p}
	for _, r := range rows {
		k := strconv.Itoa(r.key)
		d.Prompt.Options = append(d.Prompt.Options, api.PromptOption{Key: k, Label: r.label})
		if r.selected {
			d.Cursor = k
		}
	}
	return d
}

// boxText is what the dashed box holds: the command, with the bar Claude
// draws down the left of a command of several lines taken off.
func boxText(lines []string) string {
	var out []string
	barred := true
	for _, l := range lines {
		l = strings.TrimPrefix(l, " ")
		if autoDecide.MatchString(l) {
			continue
		}
		out = append(out, l)
		if l != "" && !strings.HasPrefix(l, "│") {
			barred = false
		}
	}
	for i, l := range out {
		if barred {
			l = strings.TrimPrefix(strings.TrimPrefix(l, "│"), " ")
		}
		out[i] = strings.TrimRight(l, " ")
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

func readQuestion(lines []string) *Dialog {
	footer := lastIndex(lines, selectFooter.MatchString)
	if footer < 0 && lastIndex(lines, tabBar.MatchString) >= 0 {
		footer = len(lines)
	}
	// 2.1.339's layout: a header line ("Ask · …" or the tab bar) and no
	// "Chat about this" row; the free-text row is the last numbered one.
	newer := lastIndex(lines, func(l string) bool {
		return tabBar.MatchString(l) && !strings.Contains(l, "←") || askHeader.MatchString(l)
	}) >= 0
	if footer < 0 {
		return nil
	}
	first := lastIndex(lines[:footer], firstOption.MatchString)
	if first < 0 {
		return nil
	}
	edge := func(l string) bool {
		return strings.TrimSpace(l) == "" || rule.MatchString(l) || tabBar.MatchString(l) || askHeader.MatchString(l)
	}
	qEnd := first - 1
	for qEnd >= 0 && strings.TrimSpace(lines[qEnd]) == "" {
		qEnd--
	}
	if qEnd < 0 {
		return nil
	}
	qAt := qEnd
	for qAt > 0 && !edge(lines[qAt-1]) {
		qAt--
	}
	var q []string
	for _, l := range lines[qAt : qEnd+1] {
		q = append(q, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "│")))
	}
	all := readRows(lines, first, false)
	// "Chat about this" leaves the dialog for the conversation: not an
	// answer. The free-text row sits right above it.
	chat, text := -1, -1
	for i, r := range all {
		if r.label == "Chat about this" {
			chat = i
		}
	}
	if chat > 0 && all[chat-1].key == all[chat].key-1 {
		text = chat - 1
	}
	review := len(all) > 0 && all[0].label == "Submit answers"
	if newer && chat < 0 && !review && len(all) > 1 {
		text = len(all) - 1
	}
	prompt := strings.Join(q, " ")
	if review && !strings.HasSuffix(prompt, "?") {
		// 2.1.339's review step lists the answers ("Color: Blue") with
		// no question over them.
		for i, l := range q {
			q[i] = strings.Join(strings.Fields(l), " ")
		}
		prompt = "Ready to submit your answers? " + strings.Join(q, " · ")
	}
	d := &Dialog{Prompt: api.Prompt{Kind: api.PromptQuestion, Prompt: prompt}}
	d.TextOpen = footer < len(lines) && (strings.Contains(lines[footer], "-- INSERT --") || strings.Contains(strings.ToLower(lines[footer]), "enter to submit"))
	for i, r := range all {
		if i == chat {
			continue
		}
		k := strconv.Itoa(r.key)
		if r.selected {
			d.Cursor = k
		}
		d.Last = k
		label := r.label
		checked := false
		if m := checkbox.FindStringSubmatch(label); m != nil {
			d.Prompt.Multi = true
			checked = m[1] == "✔"
			label = label[len(m[0]):]
		}
		if i == text {
			d.Prompt.Other = k
			if !typeSome.MatchString(label) {
				d.Typed = label
			}
			d.TextOpen = d.TextOpen && r.selected
			continue
		}
		d.Prompt.Options = append(d.Prompt.Options, api.PromptOption{Key: k, Label: label,
			Description: strings.Join(r.desc, " "), Checked: checked})
	}
	if text < 0 {
		d.TextOpen = false
	}
	if d.Prompt.Multi {
		// Claude takes typed answers only on a single-select question.
		d.Prompt.Other = ""
	}
	if len(d.Prompt.Options) == 0 {
		return nil
	}
	return d
}

// The plan approval ExitPlanMode shows: "Ready to code?", "Here is
// Claude's plan:", the plan between dashed rules, then "Would you like to
// proceed?" and its options. The last option takes feedback to keep
// planning ("Tell Claude what to change"; older versions say "No, keep
// planning"), and with the cursor on it, what's typed replaces its label.
var (
	planHead     = regexp.MustCompile(`^\s*Here is Claude's plan:\s*$`)
	planQuestion = regexp.MustCompile(`^\s*Would you like to proceed\?\s*$`)
	planFeedback = regexp.MustCompile(`^(Tell Claude what to change|No, keep planning)`)
	planFooter   = regexp.MustCompile(`^\s*(?i:ctrl\+g to edit|Esc to|shift\+tab to approve)`)
)

func readPlan(lines []string) *Dialog {
	qAt := lastIndex(lines, planQuestion.MatchString)
	if qAt < 0 {
		return nil
	}
	var rows []row
	for _, l := range lines[qAt+1:] {
		if planFooter.MatchString(l) || rule.MatchString(l) {
			if strings.Contains(l, "shift+tab to approve") {
				continue
			}
			break
		}
		if m := option.FindStringSubmatch(l); m != nil {
			k, _ := strconv.Atoi(m[2])
			rows = append(rows, row{key: k, label: m[3], selected: m[1] != ""})
		}
	}
	head := lastIndex(lines[:qAt], planHead.MatchString)
	feedback := -1
	for i, r := range rows {
		if planFeedback.MatchString(r.label) || (i == len(rows)-1 && r.selected && !strings.HasPrefix(r.label, "Yes")) {
			feedback = i
		}
	}
	// Without its feedback row or its head, it's another dialog that asks
	// the same.
	if len(rows) < 2 || (feedback < 0 && head < 0) {
		return nil
	}
	if feedback < 0 {
		feedback = len(rows) - 1
	}
	d := &Dialog{Prompt: api.Prompt{Kind: api.PromptPlan, Tool: "ExitPlanMode", Prompt: strings.TrimSpace(lines[qAt])}}
	// The plan: between the dashed rules under its head (or, when the
	// head scrolled off, above the question).
	from := head + 1
	body := lines[from:qAt]
	if s, e := firstIndex(body, dashedRule.MatchString), lastIndex(body, dashedRule.MatchString); s >= 0 && e > s {
		d.Prompt.Input = dedent(boxText(body[s+1 : e]))
	} else if e >= 0 {
		d.Prompt.Input = dedent(boxText(body[:e]))
	}
	for i, r := range rows {
		k := strconv.Itoa(r.key)
		if r.selected {
			d.Cursor = k
		}
		d.Last = k
		if i == feedback {
			d.Prompt.Other = k
			if !planFeedback.MatchString(r.label) {
				d.Typed = r.label
			}
			d.TextOpen = r.selected
			continue
		}
		d.Prompt.Options = append(d.Prompt.Options, api.PromptOption{Key: k, Label: r.label})
	}
	return d
}

// dedent takes off the indent every line of text shares.
func dedent(text string) string {
	lines := strings.Split(text, "\n")
	cut := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if cut < 0 || n < cut {
			cut = n
		}
	}
	for i, l := range lines {
		if len(l) >= cut && cut > 0 {
			lines[i] = l[cut:]
		}
	}
	return strings.Join(lines, "\n")
}

func firstIndex(lines []string, ok func(string) bool) int {
	for i, l := range lines {
		if ok(l) {
			return i
		}
	}
	return -1
}

// inputLine is the first line of Claude Code's input box: its prompt
// mark, then a space (often a no-break space) or nothing.
var inputLine = regexp.MustCompile(`^\s*[❯>]([\s\x{a0}]|$)`)

// modes are the footer texts of Claude Code's permission modes, as the
// line under its input box shows them. Older versions say "auto-accept
// edits on".
var modes = []struct{ text, mode string }{
	{"plan mode on", api.ModePlan},
	{"accept edits on", api.ModeAcceptEdits},
	{"bypass permissions on", api.ModeBypass},
	{"auto mode on", api.ModeAuto},
}

// ReadMode reads Claude Code's permission mode from a captured agent pane:
// the footer under its input box names every mode but the default. It is
// "" when the pane shows no input box (a dialog is up, or the agent isn't
// Claude Code), so the mode can't be told. Lines may hold escapes.
func ReadMode(screen []string) string {
	lines := make([]string, len(screen))
	for i, l := range screen {
		lines[i] = strings.TrimRight(Strip(l), " ")
	}
	end := lastIndex(lines, rule.MatchString)
	if end < 1 {
		return ""
	}
	start := lastIndex(lines[:end], rule.MatchString)
	if start < 0 || start+1 >= end {
		return ""
	}
	// The input box's first line is its prompt, not a dialog's option.
	if first := lines[start+1]; !inputLine.MatchString(first) || option.MatchString(first) {
		return ""
	}
	footer := strings.Join(lines[end+1:], "\n")
	for _, m := range modes {
		if strings.Contains(footer, m.text) {
			return m.mode
		}
	}
	return api.ModeDefault
}

// pastedText is Claude Code's placeholder for a long paste in its input
// box: "[Pasted text #1 +10 lines]".
var pastedText = regexp.MustCompile(`\[Pasted text #\d+`)

// InputBox is what Claude Code's input box holds on a captured agent pane,
// its lines joined, without the prompt mark; "" when it's empty or the
// pane shows no input box (a dialog is up, or the agent isn't Claude
// Code). Lines may hold escapes.
func InputBox(screen []string) string {
	lines := make([]string, len(screen))
	for i, l := range screen {
		// Dim text in the box is Claude Code's suggested next prompt (ghost
		// text), not anything typed: it counts as empty.
		lines[i] = strings.TrimRight(Strip(dimText.ReplaceAllString(l, "")), " ")
	}
	end := lastIndex(lines, rule.MatchString)
	if end < 1 {
		return ""
	}
	start := lastIndex(lines[:end], rule.MatchString)
	if start < 0 || start+1 >= end {
		return ""
	}
	first := lines[start+1]
	m := inputLine.FindStringIndex(first)
	if m == nil || option.MatchString(first) {
		return ""
	}
	box := []string{strings.TrimSpace(first[m[1]:])}
	for _, l := range lines[start+2 : end] {
		box = append(box, strings.TrimSpace(l))
	}
	return strings.TrimSpace(strings.Join(box, "\n"))
}

// PastePending reports whether Claude Code's input box still holds a long
// paste's placeholder: the message wasn't sent.
func PastePending(screen []string) bool {
	return pastedText.MatchString(InputBox(screen))
}

// Where a captured agent pane is, for typing a message into it.
const (
	ScreenPrompt = "prompt" // Claude Code's input box, empty, and no spinner: it waits for a message
	ScreenDialog = "dialog" // one of its dialogs is up
	ScreenBusy   = "busy"   // its spinner shows: it is working
	ScreenTyped  = "typed"  // the input box holds text
	ScreenNone   = "none"   // no input box: still drawing, or not Claude Code
)

// spinner is the line Claude Code shows above its input box while it
// works: "* Caramelizing… (5s · thinking)". Once done it says "Cogitated
// for 17s", with no ellipsis.
var spinner = regexp.MustCompile(`^\s*\S\s+\S+…\s*\(`)

// placeholder is the hint Claude Code shows in an empty input box.
var placeholder = regexp.MustCompile(`^Try "`)

// dimText is a run of dim (faint) text in a captured line, up to the
// escape that ends it: how Claude Code draws a suggested prompt.
var dimText = regexp.MustCompile(`\x1b\[2m[^\x1b]*(?:\x1b\[(?:0|22)?m)?`)

// offer is the title of an optional setup Claude Code puts up by itself
// after a turn. Esc turns it down and changes nothing.
var offer = regexp.MustCompile(`^\s*Teach auto mode about your environment\?$`)

// ShowsOffer reports whether the pane shows such an offer instead of
// Claude Code's input box.
func ShowsOffer(screen []string) bool {
	if PromptState(screen) != ScreenDialog || ReadDialog(screen) != nil {
		return false
	}
	return lastIndex(screen, func(l string) bool { return offer.MatchString(strings.TrimRight(Strip(l), " ")) }) >= 0
}

// PromptState says where a captured agent pane is (ScreenPrompt and the
// others): only at ScreenPrompt does a message typed in start a turn.
// Lines may hold escapes.
func PromptState(screen []string) string {
	if ReadDialog(screen) != nil {
		return ScreenDialog
	}
	lines := make([]string, len(screen))
	for i, l := range screen {
		lines[i] = strings.TrimRight(Strip(l), " ")
	}
	// A dialog of a kind Lasagna doesn't read still ends in the keys that
	// close it, where the input box would be.
	if i := lastIndex(lines, func(l string) bool { return l != "" }); i >= 0 && escFooter.MatchString(lines[i]) {
		return ScreenDialog
	}
	end := lastIndex(lines, rule.MatchString)
	if end < 1 {
		return ScreenNone
	}
	start := lastIndex(lines[:end], rule.MatchString)
	if start < 0 || start+1 >= end {
		return ScreenNone
	}
	if first := lines[start+1]; !inputLine.MatchString(first) || option.MatchString(first) {
		return ScreenNone
	}
	if box := InputBox(screen); box != "" && !placeholder.MatchString(box) {
		return ScreenTyped
	}
	for _, l := range lines[max(start-4, 0):start] {
		if spinner.MatchString(l) {
			return ScreenBusy
		}
	}
	return ScreenPrompt
}
