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
	return fmt.Sprintf("Lasagna is getting takes on this plan from %s (simulated); wait for them, then present it again. They come as your next message. Don't try another way past this.", Profiles(names))
}

// PlanStillHolding is the answer to presenting the plan again while the
// takes still run.
func PlanStillHolding(names []string) string {
	return fmt.Sprintf("Lasagna is still getting takes on this plan from %s (simulated). Wait for them: they come as your next message.", Profiles(names))
}

// PlanConcern is one concern of a take, with whose it is.
type PlanConcern struct {
	Teammate api.Teammate
	Finding  api.PreReviewFinding
}

func who(t api.Teammate) string { return teammates.Label(t) }

// PlanReviseMessage is what the agent is told when a revise round's
// takes are back: what each teammate would raise, to address it in the
// plan and present it again.
func PlanReviseMessage(results []TakeResult) string {
	var b strings.Builder
	b.WriteString("Before you present your plan, here is what your likely reviewers' review profiles (simulated) suggest would come up.\n")
	for _, r := range results {
		switch {
		case r.Failed != "":
			fmt.Fprintf(&b, "\n%s: the take didn't finish (%s).\n", who(r.Teammate), r.Failed)
		case len(r.Findings) == 0:
			fmt.Fprintf(&b, "\n%s: no concerns.\n", who(r.Teammate))
		default:
			fmt.Fprintf(&b, "\n%s:\n", who(r.Teammate))
			for i, f := range r.Findings {
				b.WriteString(teammates.CheckLine(i+1, teammates.CheckItem{Say: f.Say, From: f.FromText}) + "\n")
			}
		}
	}
	b.WriteString("\nAddress these, then present your plan again with ExitPlanMode: this time it goes to the user. Leave out what doesn't hold up and say why. " + teammates.AgentRule)
	return b.String()
}

// PlanClearMessage is what the agent is told when no one raised anything.
func PlanClearMessage(names []string) string {
	return fmt.Sprintf("%s (simulated) raised no concerns with this plan. Present it again with ExitPlanMode: it goes to the user.", Profiles(names))
}

// PlanGaveUpMessage is what the agent is told when a revise round's takes
// failed or ran too long: they won't hold the plan up.
func PlanGaveUpMessage(why string) string {
	return fmt.Sprintf("Lasagna's takes on this plan didn't finish (%s), so they won't hold it up. Present your plan again with ExitPlanMode: it goes to the user.", why)
}

// SendBackFeedback is the plan dialog's feedback for "Send back with
// these": one line, since the dialog's feedback row takes one.
func SendBackFeedback(concerns []PlanConcern) string {
	var b strings.Builder
	b.WriteString("Revise the plan for these concerns from review profiles (simulated, not the people; don't @mention or quote them), then present it again.")
	last := ""
	n := 0
	for _, c := range concerns {
		if c.Teammate.Login != last {
			last = c.Teammate.Login
			fmt.Fprintf(&b, " %s:", teammates.Label(c.Teammate))
		}
		n++
		fmt.Fprintf(&b, " (%d) %s", n, strings.TrimSpace(strings.ReplaceAll(c.Finding.Say, "\n", " ")))
	}
	return b.String()
}

// AddressMessage is what the agent is told after "Approve and address":
// the plan is approved, and the checked concerns go into the work.
func AddressMessage(concerns []PlanConcern) string {
	return teammates.Checklist("Your plan is approved. As you implement it, work in these concerns from review profiles:",
		concernChecks(concerns), "When you're done, say briefly how you handled each. "+teammates.AgentRule)
}

// concernChecks are concerns as checklist points, each with who raised it.
func concernChecks(concerns []PlanConcern) []teammates.CheckItem {
	out := make([]teammates.CheckItem, 0, len(concerns))
	for _, c := range concerns {
		out = append(out, teammates.CheckItem{Who: teammates.Label(c.Teammate), Say: c.Finding.Say, From: c.Finding.FromText})
	}
	return out
}

// PlanHeldReason is the guard's answer to a plan it holds for the user:
// nothing starts until they press Start.
const PlanHeldReason = "Your plan is with the user now, in Lasagna. Stop here and wait: don't start the work and don't try another way past this until they answer. Their answer comes as your next message: feedback to revise the plan, or word to present it again so it can start. If they answer you in the terminal instead (say, telling you to go ahead), call ExitPlanMode again with the plan, revised if they asked for changes: it goes through to them there."

// PlanStartMessage is what the agent is told when the user presses Start
// on a held plan: present it again, and it goes through.
const PlanStartMessage = "The user approved your plan in Lasagna. Call ExitPlanMode now with the same plan to present it again: it goes through this time, and Lasagna approves it. Then carry on with the work."

// FeedbackMessage is what the agent is told when the user sends feedback
// on a held plan: what they said, and the concerns they checked.
func FeedbackMessage(text string, concerns []PlanConcern) string {
	var b strings.Builder
	b.WriteString("Feedback on your plan from the user:\n")
	if t := strings.TrimSpace(text); t != "" {
		b.WriteString(t)
		b.WriteString("\n")
	}
	if len(concerns) > 0 {
		if strings.TrimSpace(text) != "" {
			b.WriteString("\n")
		}
		b.WriteString("Concerns from review profiles to work in:\n")
		b.WriteString(teammates.CheckLines(concernChecks(concerns)))
		b.WriteString(teammates.AgentRule + "\n")
	}
	b.WriteString("\nRevise the plan for this, then present it again with ExitPlanMode. You're still planning: don't start the work.")
	return b.String()
}
