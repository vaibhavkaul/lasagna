package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// distance is how many letters two names differ by.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		diag := row[0]
		row[0] = i + 1
		for j := range b {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			diag, row[j+1] = row[j+1], min(diag+cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}

func TestPickName(t *testing.T) {
	all := slices.Concat(agentNames[0], agentNames[1])
	if len(agentNames[0]) != 60 || len(agentNames[1]) != 60 {
		t.Fatalf("%d and %d names", len(agentNames[0]), len(agentNames[1]))
	}
	for i, a := range all {
		for _, b := range all[:i] {
			if distance(strings.ToLower(a), strings.ToLower(b)) < 3 {
				t.Errorf("%s and %s are too alike", a, b)
			}
		}
	}
	var taken []string
	for range 130 {
		n := pickName("w-1", taken)
		if slices.Contains(taken, n) {
			t.Fatalf("%s twice", n)
		}
		taken = append(taken, n)
		women := 0
		for _, n := range taken {
			if slices.Contains(agentNames[0], n) {
				women++
			}
		}
		if men := len(taken) - women; len(taken) <= 120 && (women-men > 1 || men-women > 1) {
			t.Fatalf("%d and %d from each side: %v", women, men, taken)
		}
	}
	if pickName("w-1", nil) == pickName("w-2", nil) && pickName("w-1", nil) == pickName("w-3", nil) {
		t.Fatal("every project starts with the same name")
	}
}

// A project from before names gets them once. Its agents at work hear them
// at the end of a message they get anyway, never by one of its own, and can
// be reached and renamed by them.
func TestAgentNames(t *testing.T) {
	x := newTested(t)
	var mu sync.Mutex
	typed := map[string][]string{}
	x.TypeInto = func(w api.Work, text string) error {
		mu.Lock()
		defer mu.Unlock()
		typed[w.ID] = append(typed[w.ID], text)
		return nil
	}
	last := func(id string) string {
		x.quiet()
		mu.Lock()
		defer mu.Unlock()
		if len(typed[id]) == 0 {
			return ""
		}
		return typed[id][len(typed[id])-1]
	}
	name := func(id string) string {
		w, err := x.Get(id)
		x.must(err)
		return w.AgentName
	}
	x.NameAgents()
	lead, verifier, step := name("w-lead"), name("w-v"), name("w-s1")
	if lead == "" || verifier == "" || step == "" || lead == verifier || step == lead || step == verifier {
		t.Fatalf("named %q, %q and %q", lead, verifier, step)
	}
	x.NameAgents()
	if name("w-lead") != lead || last("w-lead")+last("w-v")+last("w-s1") != "" {
		t.Fatalf("naming again, or telling them: %s, %v", name("w-lead"), typed)
	}
	if note, _ := os.ReadFile(filepath.Join(x.folder, "team.md")); !strings.Contains(string(note), "You are "+verifier+", the verifier") || !strings.Contains(string(note), step+", on step s1 (Codes)") {
		t.Fatalf("the verifier's team: %s", note)
	}

	say := func(from, to, text string) error {
		_, err := x.MessageSubtask(from, api.MessageSubtask{Key: to, Text: text})
		return err
	}
	x.must(say("w-lead", strings.ToLower(step), "Use v2."))
	if got := last("w-s1"); !strings.HasPrefix(got, "From "+lead+", the project's lead: Use v2.") || !strings.Contains(got, "You are "+step) {
		t.Fatalf("the step got %q", got)
	}
	x.must(say("w-lead", "s1", "And v3."))
	if got := last("w-s1"); !strings.HasSuffix(got, "And v3.") {
		t.Fatalf("told the names again: %q", got)
	}
	x.must(say("w-v", lead, "Which flag?"))
	if got := last("w-lead"); !strings.HasPrefix(got, "From "+verifier+", the verifier: Which flag?") {
		t.Fatalf("the lead got %q", got)
	}
	if err := say("w-lead", "Nobody", "Hi"); err == nil || !strings.Contains(err.Error(), step) {
		t.Fatalf("a name nobody has: %v", err)
	}

	if _, err := x.RenameAgent("w-v", strings.ToUpper(step)); err == nil {
		t.Fatal("two agents with one name")
	}
	w, err := x.RenameAgent("w-v", "Marigold")
	x.must(err)
	x.quiet()
	if w.AgentName != "Marigold" || len(typed["w-s1"]) != 2 {
		t.Fatalf("renamed to %q, the step got %v", w.AgentName, typed["w-s1"])
	}
	x.must(say("w-lead", "s1", "Last."))
	if got := last("w-s1"); !strings.Contains(got, fmt.Sprintf("%s is now called Marigold (the verifier)", verifier)) {
		t.Fatalf("the step heard %q", got)
	}
}
