package teammates

import (
	"fmt"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// A checklist is how Lasagna hands the agent several points at once: a
// line saying who raised them and what to do, then one numbered line per
// point with where it is in the code and the profile line behind it. The
// Before round, the plan round, a take's fixes and the pair's Send all
// all write theirs with it, so they read alike.

// CheckItem is one point on a checklist.
type CheckItem struct {
	// Who, when set, starts the line ("Dana Ortiz: ...").
	Who string
	// Ask marks a question ("Asks: ...").
	Ask  bool
	File string
	Line int
	Say  string
	// From is the profile line it comes from, in their words.
	From string
	// Why is what they said when asked why.
	Why string
}

// Where is "file:line: ", "file: " or "".
func Where(file string, line int) string {
	switch {
	case file != "" && line > 0:
		return fmt.Sprintf("%s:%d: ", file, line)
	case file != "":
		return file + ": "
	}
	return ""
}

// CheckLine is one numbered line, without its line break.
func CheckLine(n int, c CheckItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d. ", n)
	if c.Who != "" {
		b.WriteString(c.Who + ": ")
	}
	b.WriteString(Where(c.File, c.Line))
	if c.Ask {
		b.WriteString("Asks: ")
	}
	b.WriteString(c.Say)
	if c.From != "" {
		fmt.Fprintf(&b, " (from their profile: %q)", c.From)
	}
	if c.Why != "" {
		b.WriteString(" Why: " + c.Why)
	}
	return b.String()
}

// CheckLines are the numbered lines, each ending in a line break.
func CheckLines(items []CheckItem) string {
	var b strings.Builder
	for i, c := range items {
		b.WriteString(CheckLine(i+1, c) + "\n")
	}
	return b.String()
}

// Checklist is the intro line, the numbered lines and, when given, the
// closing line.
func Checklist(intro string, items []CheckItem, outro string) string {
	msg := intro + "\n" + CheckLines(items)
	if outro != "" {
		msg += outro
	}
	return strings.TrimRight(msg, "\n")
}

// PairChecklist is what the agent is told when the pair's concerns and
// questions go to it together, by Send all or auto-send.
func PairChecklist(t api.Teammate, items []api.PairItem) string {
	checks := make([]CheckItem, 0, len(items))
	for _, it := range items {
		checks = append(checks, CheckItem{Ask: it.Kind == api.PairQuestion, File: it.File, Line: it.Line, Say: it.Say,
			From: it.FromText, Why: it.Why})
	}
	intro := fmt.Sprintf("%s (@%s, simulated from their reviews) raised these; work through each and say what you changed or why not:",
		Display(t), t.Login)
	return Checklist(intro, checks, "")
}
