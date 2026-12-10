package teammates

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Pairing: a teammate, simulated from their profile, watching a work. Each
// chime-in and each answer is one small headless Claude call: the profile,
// the diff since they last spoke and the last few chat items, never the
// whole work.

// maxChimeIns is the most items one chime-in keeps: a pair speaks up
// briefly, not a full review.
const maxChimeIns = 3

// maxPairDiff is about how much diff a chime-in reads.
const maxPairDiff = 24 << 10

// PairInput is what one chime-in reads.
type PairInput struct {
	// Trigger is what made them look (api.PairOn*), and What its detail:
	// the plan, the commit or PR command, the call that keeps failing.
	Trigger string
	What    string
	// Diff is the work's diff since they last chimed in, and Files the
	// files in it.
	Diff  string
	Files map[string]bool
	// Chat is the last few chat items, as text.
	Chat string
	// Said is what they said lately, so they don't say it again.
	Said []string
}

func triggerLine(trigger string) string {
	switch trigger {
	case api.PairOnPlan:
		return "The agent has just written its plan, before any code."
	case api.PairOnCommit:
		return "The agent is about to commit."
	case api.PairOnPR:
		return "The agent is about to open a pull request."
	case api.PairOnStuck:
		return "The agent looks stuck: the same call failed again."
	}
	return "The agent has just written some code."
}

// ChimePrompt is a chime-in's instructions.
func ChimePrompt(t api.Teammate, trigger string) string {
	lens := ""
	if l := LensRule(t); l != "" {
		lens = l + " In the first person: \"In " + projectName(t) + " I'd...\"\n\n"
	}
	return "You are simulating " + who(t) + " pairing with a coding agent, from their review profile below. " +
		triggerLine(trigger) + " Say what " + FirstName(t) + " would say right now, if anything: briefly, concretely, in the first person, in their spirit. " +
		"Silence is the usual answer; speak only when the profile gives a reason.\n\n" + lens + profileText(t) + `
Rules:
- 0 to 3 items. kind is "concern" (something they'd want changed), "question" (something they'd ask) or "nice" (something they'd call out as good).
- important is true only for a concern they would block a PR for. nit is true for a small or style point.
- On code, file is the path as the diff shows it after "===" and line the number at the start of the line; leave file empty and line 0 otherwise.
- Each item cites the profile line it comes from, by the id in brackets (from). No item without one.
- Don't repeat what they already said (listed after the chat). One or two sentences each.
- Answer with the JSON object only: {"items": [{"kind", "say", "file", "line", "from", "important", "nit"}]}.`
}

// ChimeText is what a chime-in reads after its instructions.
func ChimeText(in PairInput) string {
	var b strings.Builder
	if in.What != "" {
		fmt.Fprintf(&b, "What happened:\n%s\n\n", clip(in.What, 4000))
	}
	if in.Diff != "" {
		b.WriteString("The diff since they last looked:\n" + in.Diff + "\n\n")
	}
	if in.Chat != "" {
		b.WriteString("The latest chat:\n" + in.Chat + "\n\n")
	}
	if len(in.Said) > 0 {
		b.WriteString("What they said lately:\n")
		for _, s := range in.Said {
			b.WriteString("- " + s + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// ChimeSchema is what a chime-in must answer with.
func ChimeSchema() map[string]any {
	str := map[string]any{"type": "string"}
	boolean := map[string]any{"type": "boolean"}
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"items"},
		"properties": map[string]any{
			"items": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "additionalProperties": false,
				"required":   []string{"kind", "say", "file", "line", "from", "important", "nit"},
				"properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{api.PairConcern, api.PairQuestion, api.PairNice}}, "say": str, "file": str, "line": map[string]any{"type": "integer"}, "from": str, "important": boolean, "nit": boolean},
			}},
		},
	}
}

func profileLines(t api.Teammate) map[string]api.ProfileLine {
	lines := map[string]api.ProfileLine{}
	for _, sec := range [][]api.ProfileLine{t.Asks, t.Style, t.Blocks} {
		for _, l := range sec {
			lines[l.ID] = l
		}
	}
	return lines
}

// ParseChime reads a chime-in's answer and keeps what holds up: items of a
// known kind that cite a profile line that exists and, with a file, one
// the diff changed. They aren't saved yet: no id, work or time.
func ParseChime(raw []byte, t api.Teammate, in PairInput) ([]api.PairItem, error) {
	var r struct {
		Items []struct {
			Kind      string `json:"kind"`
			Say       string `json:"say"`
			File      string `json:"file"`
			Line      int    `json:"line"`
			From      string `json:"from"`
			Important bool   `json:"important"`
			Nit       bool   `json:"nit"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("the answer isn't a list of items: %w", err)
	}
	lines := profileLines(t)
	said := map[string]bool{}
	for _, s := range in.Said {
		said[strings.ToLower(s)] = true
	}
	out := []api.PairItem{}
	for _, it := range r.Items {
		say := oneLine(it.Say, 400)
		from := strings.Trim(strings.TrimSpace(it.From), "[]")
		l, ok := lines[from]
		if !ok || say == "" || said[strings.ToLower(say)] {
			continue
		}
		switch it.Kind {
		case api.PairConcern, api.PairQuestion, api.PairNice:
		default:
			continue
		}
		file := strings.TrimPrefix(strings.TrimSpace(it.File), "./")
		line := it.Line
		if file != "" && !in.Files[file] {
			file = ""
		}
		if file == "" || line < 0 {
			line = 0
		}
		out = append(out, api.PairItem{Login: t.Login, Name: t.Name, Kind: it.Kind, Say: say, File: file, Line: line,
			From: from, FromText: l.Text, Important: it.Important && it.Kind == api.PairConcern, Nit: it.Nit,
			Trigger: in.Trigger})
		if len(out) == maxChimeIns {
			break
		}
	}
	return out, nil
}

// ChimeIn runs one chime-in as a headless Claude call.
func ChimeIn(ctx context.Context, t api.Teammate, in PairInput) ([]api.PairItem, error) {
	raw, err := headless(ctx, ChimePrompt(t, in.Trigger), ChimeSchema(), []byte(ChimeText(in)))
	if err != nil {
		return nil, err
	}
	return ParseChime(raw, t, in)
}

// AskInput is what an answer reads.
type AskInput struct {
	Question string
	// About is the work, in a line or two: its summary and tickets.
	About string
	// Diff is the work's diff, cut short.
	Diff string
	// Chat is the last few chat items, as text.
	Chat string
	// Earlier are the last questions and answers in this thread.
	Earlier []api.PairItem
	// Item is the chime-in "Ask why" is about, when it is one.
	Item *api.PairItem
}

// AskPrompt is an answer's instructions.
func AskPrompt(t api.Teammate) string {
	role := "a teammate"
	lens := ""
	if l := LensRule(t); l != "" {
		role = "a guest"
		lens = l + "\n\n"
	}
	return "You are simulating " + who(t) + ", " + role + " pairing on a piece of coding work, from their review profile below. " +
		"Answer the question the way " + FirstName(t) + " would: in the first person, briefly (one to four sentences), concretely, in their spirit. " +
		"If the profile says nothing about it, say what they'd most likely think and that you're less sure.\n\n" + lens + profileText(t) + `
Rules:
- from lists the ids (in brackets) of the profile lines the answer leans on; empty when none does.
- Don't claim to be the real person, and don't invent PR numbers or links.
- Answer with the JSON object only: {"answer", "from": []}.`
}

// AskText is what an answer reads after its instructions.
func AskText(in AskInput) string {
	var b strings.Builder
	if in.About != "" {
		b.WriteString("The work:\n" + in.About + "\n\n")
	}
	if in.Diff != "" {
		b.WriteString("Its diff so far:\n" + in.Diff + "\n\n")
	}
	if in.Chat != "" {
		b.WriteString("The latest chat:\n" + in.Chat + "\n\n")
	}
	if len(in.Earlier) > 0 {
		b.WriteString("Earlier in this thread:\n")
		for _, e := range in.Earlier {
			fmt.Fprintf(&b, "Q: %s\nA: %s\n", clip(e.Question, 400), clip(e.Say, 600))
		}
		b.WriteString("\n")
	}
	if it := in.Item; it != nil {
		where := ""
		if it.File != "" {
			where = fmt.Sprintf(" (on %s:%d)", it.File, it.Line)
		}
		fmt.Fprintf(&b, "They said earlier%s: %q, from the profile line %q.\n", where, it.Say, it.FromText)
	}
	b.WriteString("The question: " + in.Question)
	return b.String()
}

// AskSchema is what an answer must answer with.
func AskSchema() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"answer", "from"},
		"properties": map[string]any{
			"answer": map[string]any{"type": "string"},
			"from":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}
}

// ParseAnswer reads an answer: its words, and the evidence links of the
// profile lines it cites (and of the item's own line, for "Ask why"), at
// most three.
func ParseAnswer(raw []byte, t api.Teammate, in AskInput) (string, []string, error) {
	var r struct {
		Answer string   `json:"answer"`
		From   []string `json:"from"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", nil, fmt.Errorf("the answer isn't readable: %w", err)
	}
	answer := strings.TrimSpace(r.Answer)
	if r := []rune(answer); len(r) > 1200 {
		answer = strings.TrimSpace(string(r[:1199])) + "…"
	}
	if answer == "" {
		return "", nil, fmt.Errorf("%s had nothing to say", FirstName(t))
	}
	lines := profileLines(t)
	from := r.From
	if in.Item != nil && in.Item.From != "" {
		from = append([]string{in.Item.From}, from...)
	}
	var evidence []string
	seen := map[string]bool{}
	for _, id := range from {
		for _, e := range lines[strings.Trim(strings.TrimSpace(id), "[]")].Evidence {
			if !seen[e] && len(evidence) < 3 {
				seen[e] = true
				evidence = append(evidence, e)
			}
		}
	}
	return answer, evidence, nil
}

// Answer asks a teammate's simulation a question, as one headless call.
func Answer(ctx context.Context, t api.Teammate, in AskInput) (string, []string, error) {
	raw, err := headless(ctx, AskPrompt(t), AskSchema(), []byte(AskText(in)))
	if err != nil {
		return "", nil, err
	}
	return ParseAnswer(raw, t, in)
}

// PairDiff is the part of a diff that changed since the last chime-in,
// and each file's text now, to compare with next time. last maps a file to
// its text then.
func PairDiff(d api.Diff, last map[string]string) (string, map[string]bool, map[string]string) {
	now := map[string]string{}
	files := map[string]bool{}
	var b strings.Builder
	for _, r := range d.Repos {
		for _, f := range r.Files {
			text, _ := DiffText(api.Diff{Repos: []api.RepoDiff{{Files: []api.FileDiff{f}}}})
			now[f.Path] = text
			if last[f.Path] == text {
				continue
			}
			files[f.Path] = true
			if b.Len() > maxPairDiff {
				fmt.Fprintf(&b, "\n=== %s (+%d -%d, left out: the diff is long)\n", f.Path, f.Added, f.Removed)
				continue
			}
			b.WriteString(text)
		}
	}
	return b.String(), files, now
}

// ChatText is the last n chat items the user and the agent wrote, as text
// a teammate reads, each cut short.
func ChatText(items []api.ChatItem, n int) string {
	var picked []string
	for i := len(items) - 1; i >= 0 && len(picked) < n; i-- {
		it := items[i]
		switch it.Kind {
		case api.ChatUser:
			if strings.TrimSpace(it.Text) != "" {
				picked = append(picked, "User: "+clip(it.Text, 600))
			}
		case api.ChatAssistant:
			if strings.TrimSpace(it.Markdown) != "" {
				picked = append(picked, "Agent: "+clip(it.Markdown, 600))
			}
		}
	}
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}
	return strings.Join(picked, "\n")
}

// PairMessage is what the work's agent is told when the user sends it a
// pair item: a chime-in, or an answer.
func PairMessage(t api.Teammate, it api.PairItem) string {
	who := fmt.Sprintf("%s (@%s, simulated from their review history)", Display(t), t.Login)
	if IsGuest(t) {
		who = fmt.Sprintf("%s (a guest, simulated from their public reviews in %s; a lens from their projects, not this code)", Display(t), Projects(t))
	}
	if it.Kind == api.PairAnswer {
		return fmt.Sprintf("%s was asked: %q. Their answer: %s Take it into account where it holds up, and tell me briefly what you changed.", who, it.Question, it.Say)
	}
	where := ""
	if it.File != "" && it.Line > 0 {
		where = fmt.Sprintf(" about %s:%d", it.File, it.Line)
	} else if it.File != "" {
		where = " about " + it.File
	}
	what := "raises a concern"
	switch it.Kind {
	case api.PairQuestion:
		what = "asks"
	case api.PairNice:
		what = "points out"
	}
	msg := fmt.Sprintf("%s, pairing on this work, %s%s: %s", who, what, where, it.Say)
	if it.FromText != "" {
		msg += fmt.Sprintf(" (from their profile: %q)", it.FromText)
	}
	if it.Why != "" {
		msg += " Why: " + it.Why
	}
	return msg + " Consider it, act where it holds up, and tell me briefly what you did."
}

// PairNote is the work's CLAUDE.md section while a teammate pairs on it.
func PairNote(t api.Teammate) string {
	first := FirstName(t)
	if IsGuest(t) {
		return fmt.Sprintf(`## Pairing

%s is pairing on this work as a guest: a simulation from their public reviews in %s that Lasagna runs, not the person, and not someone who knows this code. Their points are a lens from their own projects. %s may chime in as you go; the user decides what reaches you.

When you're unsure about a choice %s would have a view on, call the lasagna `+"`ask_teammate`"+` tool with a short question and weigh the answer. Never name, @-mention or contact %s (@%s) in code, commits, PRs or comments.
`, Display(t), Projects(t), first, first, first, t.Login)
	}
	return fmt.Sprintf(`## Pairing

%s (@%s) is pairing on this work: a simulation from their review history that Lasagna runs, not the person. %s may chime in with concerns as you go; the user decides what reaches you.

When you're unsure about a choice %s would have a view on (design, naming, tests, how to split the PR), call the lasagna `+"`ask_teammate`"+` tool with a short question and weigh the answer; it takes a few seconds. Don't quote it as %s's words outside this work.
`, Display(t), t.Login, first, first, first)
}
