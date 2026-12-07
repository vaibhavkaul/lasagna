package workflows

import (
	"fmt"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// Plan rules: the guard sees the agent call ExitPlanMode with its plan,
// and a rule waiting for "A plan is ready" gets the named teammates' takes
// on it. This file is the pure part: telling such a call, and the words
// the agent is given.

// ExitPlanTool is Claude Code's tool that ends planning with a plan.
const ExitPlanTool = "ExitPlanMode"

// PlanOf is the plan an ExitPlanMode call presents: the input's plan, or
// read (by read) from its plan file, which holds the plan as revised when
// the input is stale.
func PlanOf(input map[string]any, read func(path string) (string, error)) string {
	plan, _ := input["plan"].(string)
	if p, _ := input["planFilePath"].(string); p != "" && read != nil {
		if text, err := read(p); err == nil && strings.TrimSpace(text) != "" {
			plan = text
		}
	}
	return strings.TrimSpace(plan)
}

// PlanMode is a plan rule's mode: revise when a take of it says so, else
// show.
func PlanMode(r api.Workflow) string {
	for _, a := range r.Actions {
		if a.Kind == api.ActionPreReview && a.Outcome == api.OutcomeRevise {
			return api.OutcomeRevise
		}
	}
	return api.OutcomeShow
}

// PlanHoldReason is why the guard held a plan: whose takes Lasagna is
// getting, and to present it again once they're back.
func PlanHoldReason(names []string) string {
	return fmt.Sprintf("Lasagna is getting teammates' takes on this plan (from %s); wait for them, then present it again. They come as your next message. Don't try another way past this.", And(names))
}

// PlanStillHolding is the answer to presenting the plan again while the
// takes still run.
func PlanStillHolding(names []string) string {
	return fmt.Sprintf("Lasagna is still getting takes on this plan from %s. Wait for them: they come as your next message.", And(names))
}

// PlanConcern is one concern of a take, with whose it is.
type PlanConcern struct {
	Teammate api.Teammate
	Finding  api.PreReviewFinding
}

func who(t api.Teammate) string {
	return fmt.Sprintf("%s (@%s)", teammates.Display(t), t.Login)
}

// PlanReviseMessage is what the agent is told when a revise round's
// takes are back: what each teammate would raise, to address it in the
// plan and present it again.
func PlanReviseMessage(results []TakeResult) string {
	var b strings.Builder
	b.WriteString("Before you present your plan, here is what your teammates would likely raise about it.\n")
	for _, r := range results {
		switch {
		case r.Failed != "":
			fmt.Fprintf(&b, "\n%s: their take didn't finish (%s).\n", who(r.Teammate), r.Failed)
		case len(r.Findings) == 0:
			fmt.Fprintf(&b, "\n%s: no concerns.\n", who(r.Teammate))
		default:
			fmt.Fprintf(&b, "\n%s:\n", who(r.Teammate))
			for i, f := range r.Findings {
				fmt.Fprintf(&b, "%d. %s", i+1, f.Say)
				if f.FromText != "" {
					fmt.Fprintf(&b, " (from their profile: %q)", f.FromText)
				}
				b.WriteString("\n")
			}
		}
	}
	b.WriteString("\nAddress these, then present your plan again with ExitPlanMode: it goes through this time. Leave out what doesn't hold up and say why.")
	return b.String()
}

// PlanClearMessage is what the agent is told when no one raised anything.
func PlanClearMessage(names []string) string {
	verb := "has"
	if len(names) > 1 {
		verb = "have"
	}
	return fmt.Sprintf("%s %s no concerns with this plan. Present it again with ExitPlanMode: it goes through.", And(names), verb)
}

// PlanGaveUpMessage is what the agent is told when a revise round's takes
// failed or ran too long: they won't hold the plan up.
func PlanGaveUpMessage(why string) string {
	return fmt.Sprintf("Lasagna's takes on this plan didn't finish (%s), so they won't hold it up. Present your plan again with ExitPlanMode: it goes through.", why)
}

// SendBackFeedback is the plan dialog's feedback for "Send back with
// these": one line, since the dialog's feedback row takes one.
func SendBackFeedback(concerns []PlanConcern) string {
	var b strings.Builder
	b.WriteString("Revise the plan for these concerns from your teammates, then present it again.")
	last := ""
	n := 0
	for _, c := range concerns {
		if c.Teammate.Login != last {
			last = c.Teammate.Login
			fmt.Fprintf(&b, " %s:", teammates.Display(c.Teammate))
		}
		n++
		fmt.Fprintf(&b, " (%d) %s", n, strings.TrimSpace(strings.ReplaceAll(c.Finding.Say, "\n", " ")))
	}
	return b.String()
}

// AddressMessage is what the agent is told after "Approve and address":
// the plan is approved, and the checked concerns go into the work.
func AddressMessage(concerns []PlanConcern) string {
	var b strings.Builder
	b.WriteString("Your plan is approved. As you implement it, work in these concerns from your teammates:\n")
	for i, c := range concerns {
		fmt.Fprintf(&b, "%d. %s: %s", i+1, teammates.Display(c.Teammate), c.Finding.Say)
		if c.Finding.FromText != "" {
			fmt.Fprintf(&b, " (from their profile: %q)", c.Finding.FromText)
		}
		b.WriteString("\n")
	}
	b.WriteString("When you're done, say briefly how you handled each.")
	return b.String()
}
