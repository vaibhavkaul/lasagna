package workflows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
)

// ParseModel is the model the free-form parser asks for: small and fast.
const ParseModel = "haiku"

// parseTimeout bounds one call to Claude Code.
const parseTimeout = 90 * time.Second

// Claude runs Claude Code headless with args and returns what it printed.
// Tests swap the binary on PATH; nothing else changes.
var Claude = func(ctx context.Context, args []string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lasagna-wf")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, claudebin.Path(), args...)
	// An empty folder: no project settings, CLAUDE.md or MCP servers.
	cmd.Dir = dir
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

// reply is what the model gives back, per the schema.
type reply struct {
	Name    string `json:"name"`
	Trigger struct {
		Kind   string `json:"kind"`
		Status string `json:"status"`
	} `json:"trigger"`
	Scope struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"scope"`
	Actions   []api.WorkflowAction `json:"actions"`
	AskFirst  bool                 `json:"ask_first"`
	OncePerPR *bool                `json:"once_per_pr"`
	Parts     []api.WorkflowPart   `json:"parts"`
}

func ids(list []api.CatalogItem) []string {
	out := make([]string, 0, len(list))
	for _, it := range list {
		out = append(out, it.ID)
	}
	return out
}

// Schema is the JSON schema the model's answer must fit: only the triggers,
// scopes and actions Lasagna has, and the helpers that exist.
func Schema(h Have) map[string]any {
	str := map[string]any{"type": "string"}
	enum := func(vals []string) map[string]any { return map[string]any{"type": "string", "enum": vals} }
	helperProp := str
	if len(h.Helpers) > 0 {
		helperProp = enum(append(append([]string{}, h.Helpers...), ""))
	}
	teammateProp := map[string]any{"type": "array", "items": str}
	if len(h.Teammates) > 0 {
		teammateProp = map[string]any{"type": "array", "items": enum(append([]string{}, h.Teammates...))}
	}
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"name", "trigger", "scope", "actions", "ask_first", "once_per_pr", "parts"},
		"properties": map[string]any{
			"name": str,
			"trigger": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"kind"},
				"properties": map[string]any{"kind": enum(append(ids(Triggers), "none")), "status": str},
			},
			"scope": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"kind"},
				"properties": map[string]any{"kind": enum(ids(Scopes)), "value": str},
			},
			"actions": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object", "additionalProperties": false, "required": []string{"kind"},
					"properties": map[string]any{"kind": enum(ids(Actions)), "text": str, "helper": helperProp,
						"reviewer": str, "status": str, "box": str, "teammates": teammateProp,
						"outcome": enum([]string{api.OutcomeFix, api.OutcomeReport, api.OutcomeComment, api.OutcomeShow, api.OutcomeRevise})},
				},
			},
			"ask_first":   map[string]any{"type": "boolean"},
			"once_per_pr": map[string]any{"type": "boolean"},
			"parts": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object", "additionalProperties": false, "required": []string{"text", "role", "mapped"},
					"properties": map[string]any{
						"text":    str,
						"role":    enum([]string{"trigger", "scope", "action", "option"}),
						"mapped":  map[string]any{"type": "boolean"},
						"as":      str,
						"reason":  str,
						"closest": map[string]any{"type": "array", "items": str},
					},
				},
			},
		},
	}
}

func teammateLines(h Have) string {
	if len(h.Teammates) == 0 {
		return "none"
	}
	var out []string
	for _, t := range h.Teammates {
		if n := h.TeammateNames[t]; n != "" {
			out = append(out, t+" ("+n+")")
		} else {
			out = append(out, t)
		}
	}
	return strings.Join(out, ", ")
}

func lines(list []api.CatalogItem) string {
	var b strings.Builder
	for _, it := range list {
		b.WriteString("- " + it.ID + ": " + it.Label)
		if it.Value != "" {
			b.WriteString(" (takes a " + it.Value + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// SystemPrompt tells the model what it may map a sentence to.
func SystemPrompt(h Have) string {
	return `You turn one sentence into a Lasagna workflow rule: "when X happens to a work, do Y". A work is a piece of coding work with its own Claude agent, git branch, pull requests and Jira tickets.

Map the sentence ONLY to these. Never invent others.

Triggers (exactly one; use "none" when the sentence's trigger isn't one of these):
` + lines(Triggers) + `
Scopes (default any; value is a repo name, a ticket prefix like BIL-, or a machine name):
` + lines(Scopes) + `Repos: ` + orNone(h.Repos) + `
Machines: ` + orNone(h.Machines) + `

Actions (in order; text may use {pr} {pr_url} {repo} {branch} {ticket} {ticket_status} {work} {ci_failures}):
` + lines(Actions) + `Helpers for review_helper: ` + orNone(h.Helpers) + `
Teammates for prereview (GitHub login, then name): ` + teammateLines(h) + `
Build boxes for build_box: ` + orNone(append([]string{api.ThisMac}, h.Boxes...)) + `

Rules:
- Split the sentence into parts and list each in parts with its role. A part Lasagna can do is mapped, with as set to the trigger, scope or action label it became.
- A part Lasagna can't do (another app like Slack or email, a time of day, a person's mention, anything not listed) is mapped false, with a short reason ("Lasagna doesn't watch Slack.") and in closest one to three labels from the lists above that come nearest (for a trigger, the nearest triggers; for an action, the nearest actions). Always give closest for an unmapped part.
- Leave out actions you couldn't map; use trigger kind "none" if the trigger couldn't be mapped.
- review_helper's outcome: "fix" when the agent should apply the findings ("review and fix", or nothing said), "report" when it should only tell you what was found ("just review it", "tell me what it finds"), "comment" when the findings go on the PR as a comment ("leave a comment", "post the review on the PR").
- prereview gets a take on the work (its plan, changes or PR) from one or more of the teammates above, each by login in teammates ("have Dana pre-review it", "get Priya's take", "have Dana and Priya review it" gives two). Match people by first name, full name or login. Its outcome: "report" when the findings only show in the chat (the default), "fix" when the agent should fix them right away.
- before_pr is the moment before the agent opens a pull request ("before I make a PR", "before opening a PR", "before the PR goes up"); before_commit the moment before it commits ("before each commit", "before committing"). Lasagna holds the PR or commit while the rule runs. With a before trigger, prereview's outcome is "fix" (fix the findings, then open), unless the sentence says only to report or not to wait.
- plan_ready is the moment the agent presents its plan for approval ("when a plan is ready", "when the agent has a plan", "before I approve a plan"). With plan_ready, prereview's outcome is "show" (show the takes with the plan, so I decide; the default, also for "show it with the plan") or "revise" (the agent revises the plan with them first: "have it revise the plan", "fix the plan first").
- "ask me first", "check with me" set ask_first. once_per_pr is true unless the sentence says every time.
- name is a short title of two to four words.
- Answer with the JSON object only.`
}

// Parse turns a sentence into a draft rule with Claude Code, then checks it
// again against the real lists. The model's word that a part mapped never
// saves an invalid rule.
func Parse(ctx context.Context, sentence string, h Have) (api.WorkflowDraft, error) {
	sentence = strings.TrimSpace(sentence)
	if sentence == "" {
		return api.WorkflowDraft{}, errors.New("say what the workflow should do")
	}
	schema, _ := json.Marshal(Schema(h))
	ctx, cancel := context.WithTimeout(ctx, parseTimeout)
	defer cancel()
	out, err := Claude(ctx, []string{"-p", "--output-format", "json", "--model", ParseModel,
		"--tools", "", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands",
		"--setting-sources", "project",
		"--system-prompt", SystemPrompt(h), "--json-schema", string(schema), sentence})
	if err != nil {
		return api.WorkflowDraft{}, err
	}
	r, err := readReply(out)
	if err != nil {
		return api.WorkflowDraft{}, err
	}
	return draft(sentence, r, h), nil
}

// readReply takes the rule out of Claude Code's JSON answer: its
// structured output, or failing that a JSON object in its result text.
func readReply(out []byte) (reply, error) {
	var env struct {
		Result     string          `json:"result"`
		Structured json.RawMessage `json:"structured_output"`
		IsError    bool            `json:"is_error"`
	}
	var r reply
	if err := json.Unmarshal(out, &env); err != nil {
		return r, fmt.Errorf("reading claude's answer: %w", err)
	}
	if env.IsError {
		return r, fmt.Errorf("claude: %s", strings.TrimSpace(env.Result))
	}
	raw := []byte(env.Structured)
	if len(raw) == 0 || string(raw) == "null" {
		text := strings.TrimSpace(env.Result)
		if i, j := strings.Index(text, "{"), strings.LastIndex(text, "}"); i >= 0 && j > i {
			text = text[i : j+1]
		}
		raw = []byte(text)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("claude's answer isn't a rule: %w", err)
	}
	return r, nil
}

// labels maps every trigger, scope and action, by its id or its label
// (any case), to its label.
func labels() map[string]string {
	out := map[string]string{}
	for _, l := range [][]api.CatalogItem{Triggers, Scopes, Actions} {
		for _, it := range l {
			out[strings.ToLower(it.ID)] = it.Label
			out[strings.ToLower(it.Label)] = it.Label
		}
	}
	return out
}

// asLabel names what a part became by its label: the model may give the
// id ("review_helper (codex)").
func asLabel(as string, known map[string]string) string {
	head, rest, _ := strings.Cut(strings.TrimSpace(as), " ")
	if l, ok := known[strings.ToLower(head)]; ok {
		return strings.TrimSpace(l + " " + rest)
	}
	return as
}

// draft builds the rule and checks it.
func draft(sentence string, r reply, h Have) api.WorkflowDraft {
	w := api.Workflow{Name: r.Name, On: true, Sentence: sentence, OncePerPR: true, AskFirst: r.AskFirst}
	if r.OncePerPR != nil {
		w.OncePerPR = *r.OncePerPR
	}
	if r.Trigger.Kind != "none" {
		w.Trigger = api.WorkflowTrigger{Kind: r.Trigger.Kind, Status: r.Trigger.Status}
	}
	w.Scope = api.WorkflowScope{Kind: r.Scope.Kind, Value: r.Scope.Value}
	w.Actions = r.Actions
	if w.Name == "" {
		w.Name = TriggerLabel(w.Trigger.Kind)
	}
	w = Clean(w)

	known := labels()
	d := api.WorkflowDraft{Workflow: w, Parts: []api.WorkflowPart{}}
	unmapped := false
	for _, p := range r.Parts {
		var closest []string
		for _, c := range p.Closest {
			if l, ok := known[strings.ToLower(strings.TrimSpace(c))]; ok && len(closest) < 3 {
				closest = append(closest, l)
			}
		}
		p.Closest = closest
		p.As = asLabel(p.As, known)
		if !p.Mapped {
			unmapped = true
			if p.Reason == "" {
				p.Reason = "Lasagna can't do this."
			}
		}
		d.Parts = append(d.Parts, p)
	}
	d.Problems = Validate(w, h)
	d.Notes = Notes(w)
	if unmapped {
		d.Problems = append([]string{"part of it isn't something Lasagna can do"}, d.Problems...)
	}
	d.OK = len(d.Problems) == 0
	return d
}
