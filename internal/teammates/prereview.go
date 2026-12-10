package teammates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// maxFindings is the most findings one pre-review keeps.
const maxFindings = 10

// maxDiff is about how much of a diff a pre-review reads.
const maxDiff = 120 << 10

// DiffText is a work's diff as text a reviewer reads, each added or kept
// line with its line number in the new file, and the files it changed.
func DiffText(d api.Diff) (string, map[string]bool) {
	var b strings.Builder
	files := map[string]bool{}
	for _, r := range d.Repos {
		for _, f := range r.Files {
			files[f.Path] = true
			if b.Len() > maxDiff {
				fmt.Fprintf(&b, "\n=== %s (%s, +%d -%d, left out: the diff is long)\n", f.Path, f.Status, f.Added, f.Removed)
				continue
			}
			fmt.Fprintf(&b, "\n=== %s (%s, +%d -%d)\n", f.Path, f.Status, f.Added, f.Removed)
			if f.Binary {
				b.WriteString("(binary)\n")
				continue
			}
			for _, h := range f.Hunks {
				b.WriteString(h.Header + "\n")
				n := h.NewStart
				for _, l := range h.Lines {
					switch {
					case strings.HasPrefix(l, "-"):
						fmt.Fprintf(&b, "      %s\n", l)
					default:
						fmt.Fprintf(&b, "%5d %s\n", n, l)
						n++
					}
				}
			}
		}
	}
	return b.String(), files
}

// profileText lists a profile's lines with their ids, for a reviewer to
// cite.
func profileText(t api.Teammate) string {
	var b strings.Builder
	sec := func(title string, lines []api.ProfileLine) {
		if len(lines) == 0 {
			return
		}
		b.WriteString(title + ":\n")
		for _, l := range lines {
			fmt.Fprintf(&b, "- [%s] %s\n", l.ID, l.Text)
		}
	}
	first := FirstName(t)
	sec("What "+first+" asks for in reviews", t.Asks)
	sec("How "+first+" writes code", t.Style)
	sec(first+" has blocked PRs for", t.Blocks)
	return b.String()
}

// PickStage is what a teammate's take reviews, from the work's state: a
// chat message the user picked; else with a PR open and changes, the PR;
// with changes, the diff; with none yet, the plan.
func PickStage(message string, changedFiles int, openPR *api.PR) string {
	switch {
	case strings.TrimSpace(message) != "":
		return api.TakeMessage
	case changedFiles > 0 && openPR != nil:
		return api.TakePR
	case changedFiles > 0:
		return api.TakeChanges
	}
	return api.TakePlan
}

// TakeInput is what one take reads.
type TakeInput struct {
	Stage string
	// Diff and Files are the work's changes (changes and pr).
	Diff  string
	Files map[string]bool
	// Plan is the plan or message reviewed (plan and message).
	Plan string
	// PR is the open PR's number, and Theirs what the teammate already
	// said on it (pr).
	PR     int
	Theirs []Comment
}

func codeStage(stage string) bool { return stage == api.TakeChanges || stage == api.TakePR }

// TakePrompt is a take's instructions.
func TakePrompt(t api.Teammate, in TakeInput) string {
	var what, rules string
	if codeStage(in.Stage) {
		what = "You pre-review a pull request the way " + who(t) + " would, from their review profile below. Find the places in the diff where they would likely comment, and say what they'd say, briefly and concretely, in their spirit."
		rules = `- Only comment on lines the diff adds or changes. file is the path as the diff shows it after "===", line the number at the start of the line.
- Each finding cites the profile line it comes from, by the id in brackets (from). No finding without one.
- At most 10 findings, the most likely first. None is a fine answer when nothing applies.`
		if in.Stage == api.TakePR && len(in.Theirs) > 0 {
			rules += `
- They already commented on this PR (listed after the diff). For each of those comments, add an explains entry with its url copied exactly and a short "what they mean" (one or two sentences), read with their profile.`
		}
	} else {
		what = "You read a plan for a piece of coding work the way " + who(t) + " would, from their review profile below. Say which concerns and questions they would raise before any code is written, briefly and concretely, in their spirit."
		rules = `- Each finding is one concern or question; leave file empty and line 0.
- Each finding cites the profile line it comes from, by the id in brackets (from). No finding without one.
- At most 10 findings, the most likely first. None is a fine answer when nothing applies.`
	}
	if lens := LensRule(t); lens != "" {
		what += "\n\n" + lens
		rules += "\n- Every say is phrased from their own projects, never as if they know this code or this team."
	}
	return what + "\n\n" + profileText(t) + "\nRules:\n" + rules + `
- Answer with the JSON object only: {"findings": [{"file", "line", "say", "from"}], "explains": [{"url", "means"}]}.`
}

// TakeText is what a take reads after its instructions.
func TakeText(in TakeInput) string {
	if !codeStage(in.Stage) {
		return "The plan:\n" + in.Plan
	}
	var b strings.Builder
	b.WriteString("The diff:\n" + in.Diff)
	if in.Stage == api.TakePR && len(in.Theirs) > 0 {
		fmt.Fprintf(&b, "\n\nWhat they already said on PR #%d:\n", in.PR)
		for _, c := range in.Theirs {
			where := ""
			if c.File != "" {
				where = " on " + c.File
			}
			fmt.Fprintf(&b, "- url: %s%s\n  %s\n", c.URL, where, clip(c.Body, 600))
		}
	}
	return b.String()
}

// TakeSchema is what a take must answer with.
func TakeSchema() map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"findings", "explains"},
		"properties": map[string]any{
			"findings": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"file", "line", "say", "from"},
				"properties": map[string]any{"file": str, "line": map[string]any{"type": "integer"}, "say": str, "from": str},
			}},
			"explains": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"url", "means"},
				"properties": map[string]any{"url": str, "means": str},
			}},
		},
	}
}

// ParseTake reads a take's answer and keeps what holds up: findings that
// cite a profile line that exists and (on code) a file the diff changed,
// and explanations of comments they really left.
func ParseTake(raw []byte, t api.Teammate, in TakeInput) ([]api.PreReviewFinding, []api.TakeExplain, error) {
	var r struct {
		Findings []struct {
			File string `json:"file"`
			Line int    `json:"line"`
			Say  string `json:"say"`
			From string `json:"from"`
		} `json:"findings"`
		Explains []struct {
			URL   string `json:"url"`
			Means string `json:"means"`
		} `json:"explains"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, nil, fmt.Errorf("the answer isn't a list of findings: %w", err)
	}
	lines := map[string]string{}
	for _, sec := range [][]api.ProfileLine{t.Asks, t.Style, t.Blocks} {
		for _, l := range sec {
			lines[l.ID] = l.Text
		}
	}
	code := codeStage(in.Stage)
	out := []api.PreReviewFinding{}
	for _, f := range r.Findings {
		file := strings.TrimPrefix(strings.TrimSpace(f.File), "./")
		from := strings.Trim(strings.TrimSpace(f.From), "[]")
		say := oneLine(f.Say, 400)
		text, ok := lines[from]
		if !ok || say == "" || (code && !in.Files[file]) {
			continue
		}
		line := f.Line
		if !code {
			file, line = "", 0
		}
		if line < 0 {
			line = 0
		}
		out = append(out, api.PreReviewFinding{ID: fmt.Sprintf("f%d", len(out)+1), File: file, Line: line, Say: say, From: from, FromText: text})
		if len(out) == maxFindings {
			break
		}
	}
	var explains []api.TakeExplain
	if in.Stage == api.TakePR {
		theirs := map[string]Comment{}
		for _, c := range in.Theirs {
			theirs[normURL(c.URL)] = c
		}
		done := map[string]bool{}
		for _, e := range r.Explains {
			u := normURL(e.URL)
			c, ok := theirs[u]
			means := oneLine(e.Means, 300)
			if !ok || done[u] || means == "" {
				continue
			}
			done[u] = true
			explains = append(explains, api.TakeExplain{URL: c.URL, File: c.File, Comment: oneLine(c.Body, 300), Means: means})
		}
	}
	return out, explains, nil
}

// Take runs a teammate's take as a headless Claude call.
func Take(ctx context.Context, t api.Teammate, in TakeInput) ([]api.PreReviewFinding, []api.TakeExplain, error) {
	raw, err := headless(ctx, TakePrompt(t, in), TakeSchema(), []byte(TakeText(in)))
	if err != nil {
		return nil, nil, err
	}
	return ParseTake(raw, t, in)
}

// Brigade runs brigade with args and stdin. Tests replace it.
var Brigade = func(ctx context.Context, args []string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "brigade", args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("brigade is not installed")
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("brigade: %v: %s", err, msg)
	}
	return out.Bytes(), nil
}

var provenance = regexp.MustCompile(`(?m)^\[brigade\].*$\n?`)

// TakeWith runs a teammate's take on a brigade helper, read-only in dir.
func TakeWith(ctx context.Context, helper, dir string, t api.Teammate, in TakeInput) ([]api.PreReviewFinding, []api.TakeExplain, error) {
	ctx, cancel := context.WithTimeout(ctx, claudeTimeout)
	defer cancel()
	task := TakePrompt(t, in) + "\n\n" + TakeText(in)
	out, err := Brigade(ctx, []string{"run", helper, "--json", "--cwd", dir, "-"}, []byte(task))
	if err != nil {
		return nil, nil, err
	}
	text := string(out)
	var view struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(out, &view) == nil && (view.Status != "" || view.Message != "" || view.Error != "") {
		if view.Error != "" && view.Message == "" {
			return nil, nil, fmt.Errorf("%s: %s", helper, view.Error)
		}
		text = view.Message
	}
	raw, err := jsonObject(provenance.ReplaceAllString(text, ""))
	if err != nil {
		return nil, nil, fmt.Errorf("%s's answer: %w", helper, err)
	}
	return ParseTake(raw, t, in)
}

// FixMessage is what the work's agent is told for the card's primary
// button: on code, "Fix the checked ones"; on a plan or message, "Send to
// the agent".
func FixMessage(t api.Teammate, stage string, findings []api.PreReviewFinding) string {
	var b strings.Builder
	if IsGuest(t) {
		fmt.Fprintf(&b, "%s, a guest simulated from their public reviews in %s, would likely raise these, from their own projects; they don't know this code. Weigh them, act on the ones that hold up here, and tell me briefly what you changed and what you left and why.\n", Display(t), Projects(t))
	} else if codeStage(stage) {
		fmt.Fprintf(&b, "%s (@%s) would likely say these about this work's changes. Fix the ones that hold up, then tell me briefly what you changed and what you left and why.\n", Display(t), t.Login)
	} else {
		fmt.Fprintf(&b, "%s (@%s) would likely raise these about the plan. Answer the questions and change the plan where they hold up, before writing code, and tell me what changed.\n", Display(t), t.Login)
	}
	for i, f := range findings {
		where := ""
		switch {
		case f.File != "" && f.Line > 0:
			where = fmt.Sprintf("%s:%d: ", f.File, f.Line)
		case f.File != "":
			where = f.File + ": "
		}
		fmt.Fprintf(&b, "%d. %s%s (from their profile: %q)\n", i+1, where, f.Say, f.FromText)
	}
	return strings.TrimRight(b.String(), "\n")
}

var (
	planWord = regexp.MustCompile(`(?i)\bplan\b`)
	planStep = regexp.MustCompile(`(?m)^\s*(?:\d+[.)]|[-*])\s+\S`)
)

// PlanFrom is the agent's latest plan: the last assistant message that
// reads as one (it says "plan", or lists three or more steps).
func PlanFrom(items []api.ChatItem) string {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind != api.ChatAssistant || strings.TrimSpace(it.Markdown) == "" {
			continue
		}
		md := it.Markdown
		if planWord.MatchString(md) || len(planStep.FindAllString(md, -1)) >= 3 {
			return md
		}
	}
	return ""
}

// PlanFallback is what stands for the plan when the agent wrote none: the
// work's summary, its hand-off and its tickets.
func PlanFallback(w api.Work) string {
	var b strings.Builder
	b.WriteString("Summary: " + w.Summary + "\n")
	if w.Handoff != "" {
		b.WriteString("Hand-off: " + w.Handoff + "\n")
	}
	for _, t := range w.Tickets {
		fmt.Fprintf(&b, "Ticket %s: %s\n", t.Key, t.Title)
	}
	return b.String()
}

// Excerpt is the start of a plan, for the card.
func Excerpt(s string) string { return oneLine(s, 140) }

// TheirComments is what login wrote on one PR, ever.
func TheirComments(ctx context.Context, login, repo string, number int) ([]Comment, error) {
	return prComments(ctx, login, repo, number, time.Time{})
}

// Picked are the findings with the given ids, in the review's order.
func Picked(all []api.PreReviewFinding, ids []string) []api.PreReviewFinding {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []api.PreReviewFinding
	for _, f := range all {
		if want[f.ID] {
			out = append(out, f)
		}
	}
	return out
}
