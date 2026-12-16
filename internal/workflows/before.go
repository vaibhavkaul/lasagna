package workflows

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// Before rules: the guard sees the agent go to open a PR or commit, and
// a rule waiting for that holds the call while it gets the named
// teammates' takes. This file is the pure part: telling such a call, and
// the words the agent and the PR get.

// PRCreateTool is Lasagna's own MCP tool that opens a PR.
const PRCreateTool = "mcp__lasagna__pr_create"

// Attempt is a tool call that opens a PR or commits.
type Attempt struct {
	// Kind is api.BeforePR or api.BeforeCommit; empty means neither.
	Kind string
	// Repo is the repo pr_create named.
	Repo string
	// Dir is the folder a `git -C <dir> commit` runs in.
	Dir string
	// GH says it was `gh pr create`, which the guard sends to pr_create
	// whatever happens: it never opens the PR itself.
	GH bool
	// Amend is `git commit --amend`; Adds says the commit records new
	// changes for sure (-a, paths, or a `git add` earlier in the line).
	Amend, Adds bool
}

// Detect tells whether a tool call opens a PR (gh pr create, in any of
// the wrappers the build box router unwraps, or Lasagna's pr_create) or
// commits (git commit; a dry run doesn't count).
func Detect(tool string, input map[string]any) Attempt {
	if tool == PRCreateTool {
		repo, _ := input["repo"].(string)
		return Attempt{Kind: api.BeforePR, Repo: strings.TrimSpace(repo)}
	}
	if tool != "Bash" {
		return Attempt{}
	}
	cmd, _ := input["command"].(string)
	adds := false
	for _, words := range boxsync.Commands(cmd) {
		prog := filepath.Base(strings.Trim(words[0], `"'`))
		switch prog {
		case "gh":
			if args := ghArgs(words[1:]); len(args) >= 2 && args[0] == "pr" && args[1] == "create" {
				return Attempt{Kind: api.BeforePR, GH: true}
			}
		case "git":
			sub, dir, rest := gitSub(words[1:])
			switch sub {
			case "add", "rm", "mv":
				adds = true
			case "commit":
				a := Attempt{Kind: api.BeforeCommit, Dir: dir, Adds: adds}
				for _, w := range rest {
					switch {
					case w == "--dry-run":
						return Attempt{}
					case w == "--amend":
						a.Amend = true
					case w == "--all", w == "--":
						a.Adds = true
					case strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "a"):
						a.Adds = true
					}
				}
				return a
			}
		}
	}
	return Attempt{}
}

// ghArgs is gh's words without its flags (and -R's value).
func ghArgs(words []string) []string {
	var out []string
	for i := 0; i < len(words); i++ {
		w := strings.Trim(words[i], `"'`)
		if w == "-R" || w == "--repo" {
			i++
			continue
		}
		if strings.HasPrefix(w, "-") {
			continue
		}
		out = append(out, w)
	}
	return out
}

// gitSub is git's subcommand, the -C folder if any, and the words after.
func gitSub(words []string) (string, string, []string) {
	dir := ""
	for i := 0; i < len(words); i++ {
		w := strings.Trim(words[i], `"'`)
		switch {
		case w == "-C":
			if i+1 < len(words) {
				dir = strings.Trim(words[i+1], `"'`)
			}
			i++
		case w == "-c", w == "--git-dir", w == "--work-tree", w == "--namespace":
			i++
		case strings.HasPrefix(w, "-"):
		default:
			return w, dir, words[i+1:]
		}
	}
	return "", dir, nil
}

// RecordsChanges says whether a commit attempt records anything new, so
// is worth holding: any plain commit; an amend only when it adds changes
// or some are staged already. Rewording the last commit isn't a commit.
func (a Attempt) RecordsChanges(staged bool) bool {
	if a.Kind != api.BeforeCommit || !a.Amend {
		return a.Kind != ""
	}
	return a.Adds || staged
}

// KindOf is the round kind of a Before trigger.
func KindOf(trigger string) string {
	if trigger == api.TriggerBeforeCommit {
		return api.BeforeCommit
	}
	return api.BeforePR
}

// TriggerOf is the Before trigger of a round kind.
func TriggerOf(kind string) string {
	if kind == api.BeforeCommit {
		return api.TriggerBeforeCommit
	}
	return api.TriggerBeforePR
}

// And joins names: "Dana", "Dana and Priya", "Dana, Priya and Sam".
func And(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func possessive(names []string) string {
	p := make([]string, len(names))
	for i, n := range names {
		p[i] = teammates.Possessive(n)
	}
	return And(p)
}

// Profiles is "Dana's review profile", or "Dana's and Priya's review
// profiles": whose takes they are, never the people themselves.
func Profiles(names []string) string {
	if len(names) == 1 {
		return possessive(names) + " review profile"
	}
	return possessive(names) + " review profiles"
}

func moment(kind string) (before, again string) {
	if kind == api.BeforeCommit {
		return "Before this commit", "commit again"
	}
	return "Before this PR opens", "open the PR again with the lasagna pr_create tool"
}

// HoldReason is why the guard held the call: who Lasagna is getting takes
// from, and the rule's own words for the agent.
func HoldReason(kind string, names, tells []string) string {
	before, again := moment(kind)
	var b strings.Builder
	if len(names) > 0 {
		fmt.Fprintf(&b, "%s, Lasagna is getting takes from %s (simulated). Wait for the findings: they come as your next message. Don't try another way to get past this.", before, Profiles(names))
	}
	for _, t := range tells {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%s: %s", before, t)
		if len(names) == 0 {
			b.WriteString(" Then " + again + ".")
		}
	}
	return b.String()
}

// StillHolding is the answer to a try while the takes still run.
func StillHolding(kind string, names []string) string {
	before, _ := moment(kind)
	return fmt.Sprintf("%s, Lasagna is still getting takes from %s (simulated). Wait for the findings: they come as your next message.", before, Profiles(names))
}

// TakeResult is one teammate's take in a round, for the agent.
type TakeResult struct {
	Teammate api.Teammate
	Findings []api.PreReviewFinding
	// Failed says why the take didn't finish, if it didn't.
	Failed string
}

// FindingsMessage is what the agent is told when the takes are back:
// what each teammate would flag, to fix them and try again, and for a PR,
// the line to add to its description.
func FindingsMessage(kind string, results []TakeResult) string {
	before, again := moment(kind)
	var b strings.Builder
	fmt.Fprintf(&b, "%s, here is what your likely reviewers' review profiles (simulated) suggest would come up on the diff.\n", before)
	var flagged []string
	for _, r := range results {
		who := teammates.Label(r.Teammate)
		switch {
		case r.Failed != "":
			fmt.Fprintf(&b, "\n%s: the take didn't finish (%s).\n", who, r.Failed)
		case len(r.Findings) == 0:
			fmt.Fprintf(&b, "\n%s: no concerns.\n", who)
		default:
			flagged = append(flagged, teammates.FirstName(r.Teammate))
			fmt.Fprintf(&b, "\n%s:\n", who)
			b.WriteString(teammates.CheckLines(teammates.FindingChecks(r.Findings)))
		}
	}
	fmt.Fprintf(&b, "\nFix these, then %s. It goes through this time. Leave out what doesn't hold up and say why.", again)
	if kind == api.BeforePR && len(flagged) > 0 {
		note := strings.TrimSuffix(PRNote(flagged), ".")
		fmt.Fprintf(&b, " In the PR description, add one line saying what you changed for them: \"%s: <what you changed, briefly>.\"", note)
	}
	b.WriteString(" " + teammates.AgentRule)
	return b.String()
}

// ClearMessage is what the agent is told when no one would flag anything.
func ClearMessage(kind string, names []string) string {
	_, again := moment(kind)
	return fmt.Sprintf("%s (simulated) raised no concerns with this diff. Now %s: it goes through.", Profiles(names), again)
}

// GaveUpMessage is what the agent is told when the takes failed or ran
// too long: Lasagna won't hold it.
func GaveUpMessage(kind, why string) string {
	_, again := moment(kind)
	return fmt.Sprintf("Lasagna's pre-checks didn't finish (%s), so they won't hold this up. Now %s: it goes through.", why, again)
}

// notePrefix starts the line Lasagna adds to a PR it held.
const notePrefix = "Pre-reviewed against "

// PRNote is the PR description's line after a round with findings:
// "Pre-reviewed against Dana's and Priya's review profiles (simulated)."
// It names the profiles, never the people, and @mentions no one.
func PRNote(names []string) string {
	return notePrefix + Profiles(names) + " (simulated)."
}

// WithPRNote adds the note to a PR body, unless the agent wrote one.
func WithPRNote(body string, names []string) string {
	if len(names) == 0 || strings.Contains(body, notePrefix) {
		return body
	}
	body = strings.TrimRight(body, "\n ")
	if body == "" {
		return PRNote(names)
	}
	return body + "\n\n" + PRNote(names)
}
