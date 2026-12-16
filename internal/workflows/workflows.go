// Package workflows is the user's own rules, "when X happens to a work, do
// Y": the list of what they can say, their file, checking a rule against
// what this machine really has, and telling which triggers a work's change
// between two polls set off.
package workflows

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// MaxPerHour is the most a rule fires on one work in an hour.
const MaxPerHour = 5

// Menu groups.
const (
	GroupPlanning = "Planning"
	GroupBefore   = "Before"
	GroupPR       = "Pull request"
	GroupChecks   = "Checks"
	GroupTicket   = "Ticket"
	GroupAgents   = "Agents"
	GroupGitHub   = "GitHub and tickets"
	GroupLasagna  = "Lasagna"
)

// Triggers is every trigger, in menu order.
var Triggers = []api.CatalogItem{
	{ID: api.TriggerPlanReady, Label: "A plan is ready", Group: GroupPlanning},
	{ID: api.TriggerBeforePR, Label: "Before a PR is opened", Group: GroupBefore},
	{ID: api.TriggerBeforeCommit, Label: "Before a commit", Group: GroupBefore},
	{ID: api.TriggerPROpened, Label: "PR opened", Group: GroupPR},
	{ID: api.TriggerReadyForReview, Label: "Ready for review", Group: GroupPR},
	{ID: api.TriggerReviewComments, Label: "New review comments", Group: GroupPR},
	{ID: api.TriggerChangesRequested, Label: "Changes requested", Group: GroupPR},
	{ID: api.TriggerApproved, Label: "Approved", Group: GroupPR},
	{ID: api.TriggerMerged, Label: "Merged", Group: GroupPR},
	{ID: api.TriggerClosed, Label: "Closed without merging", Group: GroupPR},
	{ID: api.TriggerChecksFailed, Label: "Checks failed", Group: GroupChecks},
	{ID: api.TriggerChecksPassed, Label: "Checks passed", Group: GroupChecks},
	{ID: api.TriggerTicketStatus, Label: "Ticket status changed", Group: GroupTicket, Value: "status"},
	{ID: api.TriggerTicketLinked, Label: "Ticket linked", Group: GroupTicket},
}

// Scopes is every scope.
var Scopes = []api.CatalogItem{
	{ID: api.ScopeAny, Label: "any work"},
	{ID: api.ScopeRepo, Label: "a repo", Value: "repo"},
	{ID: api.ScopeTicketPrefix, Label: "tickets starting with", Value: "prefix"},
	{ID: api.ScopeMachine, Label: "a machine", Value: "machine"},
}

// Actions is every action, in menu order.
var Actions = []api.CatalogItem{
	{ID: api.ActionTellAgent, Label: "Tell the agent", Group: GroupAgents, Value: "text"},
	{ID: api.ActionReviewHelper, Label: "Review with another agent", Group: GroupAgents, Value: "helper"},
	{ID: api.ActionPreReview, Label: "Get a review profile's take", Group: GroupAgents, Value: "teammate"},
	{ID: api.ActionRequestReviewer, Label: "Request a reviewer", Group: GroupGitHub, Value: "reviewer"},
	{ID: api.ActionMoveTicket, Label: "Move the ticket", Group: GroupGitHub, Value: "status"},
	{ID: api.ActionNotify, Label: "Notify me", Group: GroupLasagna, Value: "text"},
	{ID: api.ActionPin, Label: "Pin the work", Group: GroupLasagna},
	{ID: api.ActionUnpin, Label: "Unpin the work", Group: GroupLasagna},
	{ID: api.ActionComplete, Label: "Mark the work complete", Group: GroupLasagna},
	{ID: api.ActionBuildBox, Label: "Switch build box", Group: GroupLasagna, Value: "box"},
}

func find(list []api.CatalogItem, id string) (api.CatalogItem, bool) {
	for _, it := range list {
		if it.ID == id {
			return it, true
		}
	}
	return api.CatalogItem{}, false
}

// TriggerLabel names a trigger.
func TriggerLabel(id string) string {
	if it, ok := find(Triggers, id); ok {
		return it.Label
	}
	return id
}

// ActionLabel names an action.
func ActionLabel(id string) string {
	if it, ok := find(Actions, id); ok {
		return it.Label
	}
	return id
}

// Have is what this machine has for the values rules name.
type Have struct {
	Helpers  []string
	Repos    []string
	Machines []string
	Boxes    []string
	// Teammates are the logins with a built profile, and TeammateNames
	// their names by login.
	Teammates     []string
	TeammateNames map[string]string
	// Here is this machine's name, and Joined says it joined a main:
	// Before rules run only for works on the machine with the teammates.
	Here   string
	Joined bool
}

// Catalog is the full list for the UIs' menus.
func Catalog(h Have) api.WorkflowCatalog {
	nz := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	return api.WorkflowCatalog{Triggers: Triggers, Scopes: Scopes, Actions: Actions,
		Helpers: nz(h.Helpers), Repos: nz(h.Repos), Machines: nz(h.Machines), Boxes: append([]string{api.ThisMac}, h.Boxes...), Outcomes: Outcomes,
		PlanOutcomes: PlanOutcomes, Teammates: nz(h.Teammates), TeammateNames: h.TeammateNames}
}

func has(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// Validate checks a rule against the real lists: known triggers, scopes and
// actions, and values this machine has (helpers, repos, machines, boxes).
// It never trusts what a model said. An empty answer means it can be saved.
func Validate(w api.Workflow, h Have) []string {
	var out []string
	if strings.TrimSpace(w.Name) == "" {
		out = append(out, "give the workflow a name")
	}
	if w.Trigger.Kind == "" {
		out = append(out, "choose a trigger")
	} else if _, ok := find(Triggers, w.Trigger.Kind); !ok {
		out = append(out, fmt.Sprintf("%q isn't a trigger Lasagna watches", w.Trigger.Kind))
	}
	switch w.Scope.Kind {
	case "", api.ScopeAny:
	case api.ScopeRepo:
		if !has(h.Repos, w.Scope.Value) {
			out = append(out, fmt.Sprintf("there is no repo %q (repos: %s)", w.Scope.Value, orNone(h.Repos)))
		}
	case api.ScopeTicketPrefix:
		if strings.TrimSpace(w.Scope.Value) == "" {
			out = append(out, "say which ticket prefix, like BIL-")
		}
	case api.ScopeMachine:
		if !has(h.Machines, w.Scope.Value) {
			out = append(out, fmt.Sprintf("there is no machine %q (machines: %s)", w.Scope.Value, orNone(h.Machines)))
		}
	default:
		out = append(out, fmt.Sprintf("%q isn't a place Lasagna can watch", w.Scope.Kind))
	}
	if len(w.Actions) == 0 {
		out = append(out, "add at least one action")
	}
	if api.Guarded(w.Trigger.Kind) {
		out = append(out, validateBefore(w, h)...)
	}
	for i, a := range w.Actions {
		n := fmt.Sprintf("action %d", i+1)
		if _, ok := find(Actions, a.Kind); !ok {
			out = append(out, fmt.Sprintf("%s: %q isn't something Lasagna can do", n, a.Kind))
			continue
		}
		switch a.Kind {
		case api.ActionTellAgent, api.ActionNotify:
			if strings.TrimSpace(a.Text) == "" {
				out = append(out, n+": say what the message is")
			}
		case api.ActionReviewHelper:
			if !has(h.Helpers, a.Helper) {
				out = append(out, fmt.Sprintf("%s: there is no helper %q (helpers: %s)", n, a.Helper, orNone(h.Helpers)))
			}
			switch a.Outcome {
			case "", api.OutcomeFix, api.OutcomeReport, api.OutcomeComment:
			default:
				out = append(out, fmt.Sprintf("%s: %q isn't an outcome (fix, report or comment)", n, a.Outcome))
			}
		case api.ActionPreReview:
			if len(TeammatesOf(a)) == 0 {
				out = append(out, n+": name at least one teammate")
			}
			for _, t := range TeammatesOf(a) {
				if !has(h.Teammates, t) {
					out = append(out, fmt.Sprintf("%s: there is no teammate %q with a built profile (teammates: %s)", n, t, orNone(h.Teammates)))
				}
			}
			switch {
			case api.IsPlan(w.Trigger.Kind):
				if a.Outcome != "" && a.Outcome != api.OutcomeShow && a.Outcome != api.OutcomeRevise {
					out = append(out, fmt.Sprintf("%s: %q isn't an outcome for a plan (show or revise)", n, a.Outcome))
				}
			case a.Outcome != "" && a.Outcome != api.OutcomeFix && a.Outcome != api.OutcomeReport:
				out = append(out, fmt.Sprintf("%s: %q isn't an outcome (fix or report)", n, a.Outcome))
			}
		case api.ActionRequestReviewer:
			if strings.TrimSpace(a.Reviewer) == "" || strings.ContainsAny(a.Reviewer, " \t,") {
				out = append(out, n+": name one GitHub user or team (org/team)")
			}
		case api.ActionMoveTicket:
			if strings.TrimSpace(a.Status) == "" {
				out = append(out, n+": say which status to move the ticket to")
			}
		case api.ActionBuildBox:
			if !strings.EqualFold(a.Box, api.ThisMac) && !has(h.Boxes, a.Box) {
				out = append(out, fmt.Sprintf("%s: there is no build box %q (boxes: %s)", n, a.Box, orNone(append([]string{api.ThisMac}, h.Boxes...))))
			}
		}
	}
	return out
}

// needsPR are the actions a Before rule can't run: it runs before there
// is a PR to review, request a reviewer on, or a work to complete.
var needsPR = map[string]bool{api.ActionReviewHelper: true, api.ActionRequestReviewer: true, api.ActionComplete: true}

// validateBefore is what a rule the guard runs (a Before rule, or a plan
// rule) can't do: ask first (it holds the agent or its plan while it
// runs), run an action that needs the PR, or watch works on another
// machine (v1: the guard of a joined machine has no teammates). A plan
// rule can't tell the agent either: it waits on the plan's approval.
func validateBefore(w api.Workflow, h Have) []string {
	var out []string
	kind := "Before rules"
	if api.IsPlan(w.Trigger.Kind) {
		kind = "Plan rules"
	}
	if w.AskFirst {
		what := "they hold the agent until their takes are back"
		if api.IsPlan(w.Trigger.Kind) {
			what = "they run as the plan is presented"
		}
		out = append(out, kind+" can't ask first: "+what)
	}
	for i, a := range w.Actions {
		switch {
		case needsPR[a.Kind] && api.IsPlan(w.Trigger.Kind):
			out = append(out, fmt.Sprintf("action %d: %s needs a PR, and a plan comes before any code", i+1, ActionLabel(a.Kind)))
		case needsPR[a.Kind]:
			out = append(out, fmt.Sprintf("action %d: %s needs a PR, and a Before rule runs ahead of it", i+1, ActionLabel(a.Kind)))
		case a.Kind == api.ActionTellAgent && api.IsPlan(w.Trigger.Kind):
			out = append(out, fmt.Sprintf("action %d: the agent waits on its plan's approval; get a take and send it back instead", i+1))
		}
	}
	if w.Scope.Kind == api.ScopeMachine && h.Here != "" && !strings.EqualFold(w.Scope.Value, h.Here) {
		out = append(out, fmt.Sprintf("%s run only for works on %s, where the teammates are", kind, h.Here))
	}
	if h.Joined {
		out = append(out, kind+" run on the main machine, where the teammates are: add this one there")
	}
	return out
}

// Notes are what to know about a rule that can be saved.
func Notes(w api.Workflow) []string {
	switch w.Trigger.Kind {
	case api.TriggerBeforePR:
		return []string{"Before-PR rules run for works on this Mac."}
	case api.TriggerBeforeCommit:
		return []string{"Before-commit rules run for works on this Mac. After a round, the next one waits for a new batch of changes."}
	case api.TriggerPlanReady:
		return []string{"Plan rules run for works on this Mac, when the agent presents a plan in plan mode (turn on Plan mode when you start a work)."}
	}
	return nil
}

// TeammatesOf is the logins a prereview action names: Teammates, or the
// one Teammate of a rule saved before it could name several.
func TeammatesOf(a api.WorkflowAction) []string {
	if len(a.Teammates) > 0 {
		return a.Teammates
	}
	if a.Teammate != "" {
		return []string{a.Teammate}
	}
	return nil
}

// profilesOrNone is "dortiz's profile", "dortiz's and pk's profiles" or
// "none".
func profilesOrNone(l []string) string {
	switch len(l) {
	case 0:
		return "none"
	case 1:
		return possessive(l) + " profile"
	}
	return possessive(l) + " profiles"
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// Clean trims a rule's values and fills the defaults it lacks.
func Clean(w api.Workflow) api.Workflow {
	w.Name = strings.TrimSpace(w.Name)
	w.Sentence = strings.TrimSpace(w.Sentence)
	if w.Scope.Kind == "" {
		w.Scope.Kind = api.ScopeAny
	}
	w.Scope.Value = strings.TrimSpace(w.Scope.Value)
	if w.Scope.Kind == api.ScopeAny {
		w.Scope.Value = ""
	}
	if w.Scope.Kind == api.ScopeTicketPrefix {
		w.Scope.Value = strings.ToUpper(w.Scope.Value)
	}
	w.Trigger.Status = strings.TrimSpace(w.Trigger.Status)
	if w.Trigger.Kind != api.TriggerTicketStatus {
		w.Trigger.Status = ""
	}
	for i, a := range w.Actions {
		a.Text, a.Helper, a.Reviewer = strings.TrimSpace(a.Text), strings.TrimSpace(a.Helper), strings.TrimSpace(a.Reviewer)
		a.Status, a.Box = strings.TrimSpace(a.Status), strings.TrimSpace(a.Box)
		a.Reviewer = strings.TrimPrefix(a.Reviewer, "@")
		var logins []string
		for _, t := range TeammatesOf(a) {
			t = strings.TrimPrefix(strings.TrimSpace(t), "@")
			if t != "" && !has(logins, t) {
				logins = append(logins, t)
			}
		}
		a.Teammates, a.Teammate = logins, ""
		if len(logins) > 0 {
			a.Teammate = logins[0]
		}
		a.Outcome = strings.ToLower(strings.TrimSpace(a.Outcome))
		if a.Kind == api.ActionReviewHelper && a.Outcome == "" {
			a.Outcome = api.OutcomeFix
		}
		// On a plan, the takes show with it by default; nothing else is
		// an outcome there.
		if a.Kind == api.ActionPreReview && api.IsPlan(w.Trigger.Kind) && a.Outcome != api.OutcomeRevise {
			a.Outcome = api.OutcomeShow
		}
		if a.Kind == api.ActionPreReview && !api.IsPlan(w.Trigger.Kind) && (a.Outcome == api.OutcomeShow || a.Outcome == api.OutcomeRevise) {
			a.Outcome = ""
		}
		// A teammate's take reports by default: its card lets you pick.
		// Before a PR or commit, the point is to fix first.
		if a.Kind == api.ActionPreReview && a.Outcome == "" {
			a.Outcome = api.OutcomeReport
			if api.IsBefore(w.Trigger.Kind) {
				a.Outcome = api.OutcomeFix
			}
		}
		if a.Kind != api.ActionReviewHelper && a.Kind != api.ActionPreReview {
			a.Outcome = ""
		}
		if a.Kind != api.ActionPreReview {
			a.Teammate, a.Teammates = "", nil
		}
		w.Actions[i] = a
	}
	if w.Actions == nil {
		w.Actions = []api.WorkflowAction{}
	}
	w.LastRun = nil
	return w
}

// NewID is a new rule's id.
func NewID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "wf-" + hex.EncodeToString(b)
}

// ---- the file ----

// File is ~/.lasagna/workflows.yaml.
func File(home string) string { return filepath.Join(home, "workflows.yaml") }

type fileShape struct {
	Workflows []api.Workflow `yaml:"workflows"`
}

var fileMu sync.Mutex

// Load reads the rules; a missing file is none.
func Load(path string) ([]api.Workflow, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []api.Workflow{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f fileShape
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if f.Workflows == nil {
		f.Workflows = []api.Workflow{}
	}
	return f.Workflows, nil
}

// Save writes the rules.
func Save(path string, rules []api.Workflow) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	if rules == nil {
		rules = []api.Workflow{}
	}
	b, err := yaml.Marshal(fileShape{Workflows: rules})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append([]byte("# Lasagna workflows: \"when X happens to a work, do Y\". Edit in the app, the web UI or `lasagna workflow`.\n"), b...), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Find returns the rule with an id, or else a name (case ignored).
func Find(rules []api.Workflow, idOrName string) (int, bool) {
	for i, r := range rules {
		if r.ID == idOrName {
			return i, true
		}
	}
	for i, r := range rules {
		if strings.EqualFold(r.Name, idOrName) {
			return i, true
		}
	}
	return -1, false
}

// Outcomes are review_helper's outcomes, for the menus.
var Outcomes = []api.CatalogItem{
	{ID: api.OutcomeFix, Label: "fix findings"},
	{ID: api.OutcomeReport, Label: "report"},
	{ID: api.OutcomeComment, Label: "comment on PR"},
}

// PlanOutcomes are what a plan rule's take does, for the menus.
var PlanOutcomes = []api.CatalogItem{
	{ID: api.OutcomeShow, Label: "show with the plan"},
	{ID: api.OutcomeRevise, Label: "revise the plan first"},
}

// OutcomeLabel names an outcome: "fix findings", "report", "comment on PR".
func OutcomeLabel(id string) string {
	if id == "" {
		id = api.OutcomeFix
	}
	if it, ok := find(Outcomes, id); ok {
		return it.Label
	}
	return id
}

// ReviewMessage is what the work's agent is told for review_helper: have
// the helper review target, then what to do with its findings.
func ReviewMessage(helper, target, outcome string) string {
	ask := fmt.Sprintf("Have the %s helper review %s: hand it the review with the brigade `run` tool (model %s) and `wait` for its reply. ", helper, target, helper)
	switch outcome {
	case api.OutcomeReport:
		return ask + "Then post its findings here in the chat, as a short list. Change nothing: no edits, commits or PR comments."
	case api.OutcomeComment:
		return ask + "Then post its findings as one comment on the PR (gh pr comment). Change no code and push nothing."
	}
	return ask + "Then fix what it found that holds up, and reply on the PR with what you changed."
}

// TakeOutcomeLabel names a prereview's outcome: in a Before rule, "fix,
// then open" (or commit) holds the call for the fixes; "report, don't
// hold" lets it through and leaves the takes in the chat.
func TakeOutcomeLabel(trigger, outcome string) string {
	fix := outcome == api.OutcomeFix
	switch trigger {
	case api.TriggerPlanReady:
		if outcome == api.OutcomeRevise {
			return "revise the plan first"
		}
		return "show with the plan"
	case api.TriggerBeforePR:
		if fix {
			return "fix, then open"
		}
		return "report, don't hold"
	case api.TriggerBeforeCommit:
		if fix {
			return "fix, then commit"
		}
		return "report, don't hold"
	}
	if fix {
		return "fix findings"
	}
	return "report"
}

// RuleLine is a rule as one line: When … in … → … → ….
func RuleLine(w api.Workflow) string {
	trigger := "(choose a trigger)"
	if w.Trigger.Kind != "" {
		trigger = TriggerLabel(w.Trigger.Kind)
		if w.Trigger.Status != "" {
			trigger += " to " + w.Trigger.Status
		}
	}
	scope := "any work"
	switch w.Scope.Kind {
	case api.ScopeRepo:
		scope = w.Scope.Value
	case api.ScopeTicketPrefix:
		scope = "tickets " + w.Scope.Value
	case api.ScopeMachine:
		scope = "works on " + w.Scope.Value
	}
	parts := []string{"When " + trigger + " in " + scope}
	for _, a := range w.Actions {
		label := ActionLabel(a.Kind)
		switch {
		case a.Kind == api.ActionPreReview:
			label = "Get a take from " + profilesOrNone(TeammatesOf(a)) + " → " + TakeOutcomeLabel(w.Trigger.Kind, a.Outcome)
		case a.Text != "":
			label += fmt.Sprintf(": %q", a.Text)
		case a.Helper != "":
			label += ": " + a.Helper + " → " + OutcomeLabel(a.Outcome)
		case a.Reviewer != "":
			label += ": " + a.Reviewer
		case a.Status != "":
			label += " to " + a.Status
		case a.Box != "":
			label += " to " + a.Box
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " → ")
}

// TriggerMenu is the triggers by group, in menu order: "Before: Before a
// PR is opened, Before a commit", one group a line.
func TriggerMenu() []string {
	var out []string
	group := ""
	for _, t := range Triggers {
		if t.Group != group {
			group = t.Group
			out = append(out, group+": "+t.Label)
			continue
		}
		out[len(out)-1] += ", " + t.Label
	}
	return out
}
