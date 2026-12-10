package teammates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
)

// Model is the model the profile and pre-review passes ask for.
const Model = "sonnet"

// claudeTimeout bounds one headless Claude call.
const claudeTimeout = 6 * time.Minute

// Caps on a profile.
const (
	maxAsks     = 8
	maxStyle    = 6
	maxBlocks   = 5
	maxAreas    = 8
	maxReviews  = 6
	maxTopics   = 6
	maxEvidence = 3
	// maxInput is about how much collected text goes to Claude.
	maxInput = 180 << 10
)

// Claude runs Claude Code headless with args and stdin and returns what it
// printed, in an empty folder (no project settings, CLAUDE.md or MCP
// servers). Tests put a fake claude on PATH; nothing else changes.
var Claude = func(ctx context.Context, args []string, stdin []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lasagna-tm")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, claudebin.Path(), args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("claude is not installed")
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("claude: %v: %s", err, msg)
	}
	return out.Bytes(), nil
}

// headless asks Claude once, with a system prompt and a strict schema, and
// returns its structured answer.
func headless(ctx context.Context, system string, schema map[string]any, input []byte) (json.RawMessage, error) {
	s, _ := json.Marshal(schema)
	ctx, cancel := context.WithTimeout(ctx, claudeTimeout)
	defer cancel()
	out, err := Claude(ctx, []string{"-p", "--output-format", "json", "--model", Model,
		"--tools", "", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands",
		"--setting-sources", "project",
		"--system-prompt", system, "--json-schema", string(s)}, input)
	if err != nil {
		return nil, err
	}
	return structured(out)
}

// structured takes the answer out of Claude Code's JSON: its structured
// output, or failing that a JSON object in its result text.
func structured(out []byte) (json.RawMessage, error) {
	var env struct {
		Result     string          `json:"result"`
		Structured json.RawMessage `json:"structured_output"`
		IsError    bool            `json:"is_error"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("reading claude's answer: %w", err)
	}
	if env.IsError {
		return nil, fmt.Errorf("claude: %s", strings.TrimSpace(env.Result))
	}
	if len(env.Structured) > 0 && string(env.Structured) != "null" {
		return env.Structured, nil
	}
	return jsonObject(env.Result)
}

// jsonObject is the outermost {...} in text.
func jsonObject(text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return nil, errors.New("the answer has no JSON in it")
	}
	return json.RawMessage(text[i : j+1]), nil
}

type modelLine struct {
	Text     string   `json:"text"`
	Count    int      `json:"count"`
	Evidence []string `json:"evidence"`
}

type profileReply struct {
	Asks   []modelLine `json:"asks"`
	Style  []modelLine `json:"style"`
	Blocks []modelLine `json:"blocks"`
	// A guest's: what they review, and their topics.
	Reviews []modelLine `json:"reviews"`
	Topics  []string    `json:"topics"`
}

// ProfileSchema is what the profile pass must answer with.
func ProfileSchema() map[string]any {
	str := map[string]any{"type": "string"}
	line := func(evidence bool) map[string]any {
		props := map[string]any{"text": str}
		req := []string{"text"}
		if evidence {
			props["count"] = map[string]any{"type": "integer"}
			props["evidence"] = map[string]any{"type": "array", "items": str}
			req = append(req, "count", "evidence")
		}
		return map[string]any{"type": "object", "additionalProperties": false, "required": req, "properties": props}
	}
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"asks", "style", "blocks"},
		"properties": map[string]any{
			"asks":   map[string]any{"type": "array", "items": line(true)},
			"style":  map[string]any{"type": "array", "items": line(false)},
			"blocks": map[string]any{"type": "array", "items": line(true)},
		},
	}
}

// GuestProfileSchema is what a guest's profile pass must answer with: the
// same lists, plus what they review and their topics.
func GuestProfileSchema() map[string]any {
	s := ProfileSchema()
	props := s["properties"].(map[string]any)
	props["reviews"] = props["asks"]
	props["topics"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	s["required"] = []string{"asks", "style", "blocks", "reviews", "topics"}
	return s
}

// GuestProfilePrompt is a guest's profile pass's system prompt: their
// public reviews, with what they review kept apart from what they say.
func GuestProfilePrompt(name string) string {
	return `You read what one open source engineer, ` + name + `, wrote in public on GitHub: review comments and review bodies they left on other people's pull requests, the pull requests of other people they reviewed (approvals with no words included), and their own pull requests. You sum up how they review, so another engineer's coding agent can see their work through this person's eyes. They are a guest: none of this is about the reader's code.

Answer with five lists:
- asks: what their written comments ask for, most frequent first, at most 8. Each: a short imperative line under 12 words, count (how many collected comments make that ask), and 2 or 3 evidence URLs of comments that make it. Only from review_comments.
- style: how they write code themselves, from their own PRs, at most 6 short lines. No evidence.
- blocks: things they requested changes for, at most 5, each with a count and 2 or 3 evidence URLs.
- reviews: what they review, from reviewed_prs: the topics and areas of the PRs they approve or review, silent approvals included, at most 6, e.g. "Approves moderation and permission changes". Each with count (how many reviewed PRs) and 2 or 3 evidence URLs copied from reviewed_prs. Keep this apart from asks: a person may approve one kind of PR silently and comment mostly on another.
- topics: their expertise as 3 to 6 short topic names from what they review and say ("Storage engines", "Crash safety", "TypeScript lint rules"). No languages.

Rules:
- Evidence URLs must be copied exactly from the "url" fields in the input. Never make one up or edit one.
- Only say what the input shows. Leave a list empty rather than guess.
- Describe habits, never judge or rate the person.
- Answer with the JSON object only.`
}

// ProfilePrompt is the profile pass's system prompt.
func ProfilePrompt(name string) string {
	return `You read what one software engineer, ` + name + `, wrote on GitHub: review comments and review bodies they left on other people's pull requests, and their own pull requests. You sum up how they review and how they write code, so another engineer's coding agent can write code they'd approve.

Answer with three lists:
- asks: what they ask for in reviews, most frequent first, at most 8. Each: a short imperative line under 12 words ("Log every new error path"), count (how many collected comments make that ask), and 2 or 3 evidence URLs of comments that make it.
- style: how they write code themselves, from their own PRs, at most 6 short lines: PR size, naming, comments, tests, PR descriptions. No evidence.
- blocks: things they requested changes for (kind changes_requested, or a comment that clearly blocks), at most 5, each with a count and 2 or 3 evidence URLs.

Rules:
- Evidence URLs must be copied exactly from the "url" fields in the input. Never make one up or edit one.
- Only say what the input shows. Leave a list empty rather than guess.
- Describe habits, never judge or rate the person.
- Answer with the JSON object only.`
}

// input is what the profile pass reads: the collection, cut to fit.
func input(c Collected) []byte {
	type cIn struct {
		URL  string `json:"url"`
		Repo string `json:"repo"`
		PR   int    `json:"pr"`
		File string `json:"file,omitempty"`
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	type pIn struct {
		URL          string   `json:"url"`
		Repo         string   `json:"repo"`
		Title        string   `json:"title"`
		Body         string   `json:"body"`
		Additions    int      `json:"additions"`
		Deletions    int      `json:"deletions"`
		ChangedFiles int      `json:"changed_files"`
		TestsChanged bool     `json:"tests_changed"`
		Files        []string `json:"files"`
	}
	build := func(textMax int) []byte {
		doc := struct {
			Comments []cIn        `json:"review_comments"`
			PRs      []pIn        `json:"their_prs"`
			Reviewed []ReviewedPR `json:"reviewed_prs,omitempty"`
		}{Comments: []cIn{}, PRs: []pIn{}, Reviewed: c.Reviewed}
		for _, x := range c.Comments {
			doc.Comments = append(doc.Comments, cIn{URL: x.URL, Repo: x.Repo, PR: x.PR, File: x.File, Kind: x.Kind, Text: clip(x.Body, textMax)})
		}
		for _, p := range c.PRs {
			files := p.Files
			if len(files) > 15 {
				files = files[:15]
			}
			doc.PRs = append(doc.PRs, pIn{URL: p.URL, Repo: p.Repo, Title: p.Title, Body: clip(p.Body, textMax),
				Additions: p.Additions, Deletions: p.Deletions, ChangedFiles: p.ChangedFiles, TestsChanged: p.Tests, Files: files})
		}
		b, _ := json.Marshal(doc)
		return b
	}
	for _, n := range []int{600, 350, 200, 120} {
		if b := build(n); len(b) <= maxInput {
			return b
		}
	}
	return build(80)
}

func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// GuestSummary is what a guest's profile pass makes of their public
// reviews.
type GuestSummary struct {
	Asks, Style, Blocks, Reviews []api.ProfileLine
	Topics                       []string
}

// SummarizeGuest is Summarize for a guest: the same lines, checked the
// same way, plus what they review (evidence only from the PRs they
// reviewed) and their topics.
func SummarizeGuest(ctx context.Context, name string, c Collected) (GuestSummary, error) {
	out := GuestSummary{Asks: []api.ProfileLine{}, Style: []api.ProfileLine{}, Blocks: []api.ProfileLine{}, Reviews: []api.ProfileLine{}}
	if len(c.Comments) == 0 && len(c.PRs) == 0 && len(c.Reviewed) == 0 {
		return out, nil
	}
	raw, err := headless(ctx, GuestProfilePrompt(name), GuestProfileSchema(), input(c))
	if err != nil {
		return out, err
	}
	var r profileReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return out, fmt.Errorf("claude's answer isn't a profile: %w", err)
	}
	known := c.URLs()
	out.Asks = checked(api.SectionAsks, r.Asks, known, true, maxAsks)
	out.Style = checked(api.SectionStyle, r.Style, known, false, maxStyle)
	out.Blocks = checked(api.SectionBlocks, r.Blocks, known, true, maxBlocks)
	out.Reviews = checked(api.SectionReviews, r.Reviews, c.ReviewedURLs(), true, maxReviews)
	seen := map[string]bool{}
	for _, t := range r.Topics {
		t = oneLine(t, 40)
		if t != "" && !seen[strings.ToLower(t)] && len(out.Topics) < maxTopics {
			seen[strings.ToLower(t)] = true
			out.Topics = append(out.Topics, t)
		}
	}
	return out, nil
}

// Summarize turns a collection into a profile's lines with one Claude
// pass, then checks them: evidence must be links that were collected, and
// an ask or block left with none is dropped.
func Summarize(ctx context.Context, name string, c Collected) (asks, style, blocks []api.ProfileLine, err error) {
	if len(c.Comments) == 0 && len(c.PRs) == 0 {
		return []api.ProfileLine{}, []api.ProfileLine{}, []api.ProfileLine{}, nil
	}
	raw, err := headless(ctx, ProfilePrompt(name), ProfileSchema(), input(c))
	if err != nil {
		return nil, nil, nil, err
	}
	var r profileReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, nil, nil, fmt.Errorf("claude's answer isn't a profile: %w", err)
	}
	known := c.URLs()
	asks = checked(api.SectionAsks, r.Asks, known, true, maxAsks)
	style = checked(api.SectionStyle, r.Style, known, false, maxStyle)
	blocks = checked(api.SectionBlocks, r.Blocks, known, true, maxBlocks)
	return asks, style, blocks, nil
}

// checked keeps a section's lines that hold up: evidence only from known,
// at most maxEvidence, and (when evidence is needed) at least one.
func checked(section string, lines []modelLine, known map[string]bool, needEvidence bool, max int) []api.ProfileLine {
	out := []api.ProfileLine{}
	seen := map[string]bool{}
	for _, l := range lines {
		text := oneLine(l.Text, 160)
		if text == "" {
			continue
		}
		id := LineID(section, text)
		if seen[id] {
			continue
		}
		pl := api.ProfileLine{ID: id, Text: text}
		if needEvidence {
			got := map[string]bool{}
			for _, u := range l.Evidence {
				n := normURL(u)
				if known[n] && !got[n] && len(pl.Evidence) < maxEvidence {
					got[n] = true
					pl.Evidence = append(pl.Evidence, n)
				}
			}
			if len(pl.Evidence) == 0 {
				continue
			}
			pl.Count = max0(l.Count, len(pl.Evidence))
		}
		seen[id] = true
		out = append(out, pl)
	}
	if needEvidence {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func max0(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Built is a profile after a build: the person, what was read and what
// Claude made of it.
func Built(prev api.Teammate, u User, c Collected, asks, style, blocks []api.ProfileLine, now time.Time) api.Teammate {
	t := prev
	if u.Name != "" {
		t.Name = u.Name
	}
	if u.AvatarURL != "" {
		t.AvatarURL = u.AvatarURL
	}
	t.ReadComments, t.ReadPRs = len(c.Comments), len(c.PRs)
	t.Capped = CappedText(c)
	t.Asks, t.Style, t.Blocks = asks, style, blocks
	t.Areas = Areas(c, maxAreas)
	t.Filtered = c.Filtered
	t.Updated = now.Unix()
	t.Error = ""
	t.Build = nil
	return t
}

// BuiltGuest is a guest's profile after a build: Built, then what only a
// guest has. A guest has no Areas in the user's repos: Expertise (their
// languages, counted from the PRs they reviewed, and the pass's topics)
// takes their place, and Strength says how much written review it rests
// on.
func BuiltGuest(prev api.Teammate, u User, c Collected, g GuestSummary, now time.Time) api.Teammate {
	t := Built(prev, u, c, g.Asks, g.Style, g.Blocks, now)
	t.Source = api.SourceGuest
	t.Areas = []api.ProfileArea{}
	t.Reviews = g.Reviews
	t.Expertise = Languages(c.Reviewed, 4)
	for _, topic := range g.Topics {
		t.Expertise = append(t.Expertise, api.Expertise{Name: topic, Kind: api.ExpertiseTopic})
	}
	t.Strength = Strength(WrittenComments(c))
	return t
}

// WrittenComments counts the comments with words in them: line comments
// and review bodies on other people's PRs (a request for changes with no
// words doesn't count).
func WrittenComments(c Collected) int {
	n := 0
	for _, x := range c.Comments {
		if strings.TrimSpace(x.Body) != "" {
			n++
		}
	}
	return n
}

// Languages are the languages of the repos someone reviewed in, most PRs
// first, at most max.
func Languages(reviewed []ReviewedPR, max int) []api.Expertise {
	n := map[string]int{}
	for _, r := range reviewed {
		if r.Lang != "" {
			n[r.Lang]++
		}
	}
	out := make([]api.Expertise, 0, len(n))
	for l, c := range n {
		out = append(out, api.Expertise{Name: l, Kind: api.ExpertiseLanguage, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > max {
		out = out[:max]
	}
	return out
}
