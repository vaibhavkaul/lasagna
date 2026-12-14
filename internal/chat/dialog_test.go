package chat_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
)

func screen(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/screens/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func labels(p api.Prompt) string {
	var s []string
	for _, o := range p.Options {
		l := o.Key + "." + o.Label
		if o.Checked {
			l += "[x]"
		}
		s = append(s, l)
	}
	return strings.Join(s, " | ")
}

// Each captured screen reads as the dialog it shows.
func TestReadDialog(t *testing.T) {
	for _, c := range []struct {
		screen   string
		kind     string
		tool     string
		subagent string
		input    string
		prompt   string
		options  string
		multi    bool
		other    string
		cursor   string
	}{
		{screen: "permission-bash", kind: api.PromptPermission, tool: "Bash", input: "cksum greet.js", prompt: "Do you want to proceed?",
			options: "1.Yes | 2.Yes, and don’t ask again for: cksum * | 3.Yes, and switch to auto mode · auto mode handles these prompts for you | 4.No", cursor: "1"},
		{screen: "permission-edit", kind: api.PromptPermission, tool: "Edit", input: "greet.js", prompt: "Do you want to make this edit to greet.js?",
			options: "1.Yes | 2.Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab) | 3.No", cursor: "1"},
		{screen: "permission-write", kind: api.PromptPermission, tool: "Write", input: "farewell.js", prompt: "Do you want to create farewell.js?",
			options: "1.Yes | 2.Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab) | 3.No", cursor: "1"},
		{screen: "permission-multiline", kind: api.PromptPermission, tool: "Bash", input: "SP=/tmp/q-sasrepro2/scratch\nrm -rf \"$SP/old\"\necho done",
			prompt: "Do you want to proceed?", options: "1.Yes | 2.Yes, and switch to auto mode · auto mode handles these prompts for you | 3.No", cursor: "1"},
		{screen: "permission-subagent", kind: api.PromptPermission, tool: "Bash", subagent: "general-purpose", input: "cksum greet.js", prompt: "Do you want to proceed?",
			options: "1.Yes | 2.Yes, and don’t ask again for: cksum * | 3.Yes, and switch to auto mode · auto mode handles these prompts for you | 4.No", cursor: "1"},
		{screen: "question-one", kind: api.PromptQuestion, prompt: "What is your favorite color?", options: "1.Red | 2.Blue | 3.Green", other: "4", cursor: "1"},
		{screen: "question-two", kind: api.PromptQuestion, prompt: "What is your favorite color?", options: "1.Red | 2.Blue | 3.Green", other: "4", cursor: "1"},
		{screen: "question-wrapped", kind: api.PromptQuestion,
			prompt:  "Which caching strategy should the image proxy use for thumbnails generated on demand, given that the origin is slow and the CDN bills per request?",
			options: "1.Aggressive CDN caching (Recommended) | 2.Proxy-local disk cache | 3.Short TTL with revalidation | 4.Pre-generate on upload", other: "5", cursor: "1"},
		{screen: "q-multi", kind: api.PromptQuestion, prompt: "Which pizza toppings do you want?", options: "1.Cheese | 2.Olives | 3.Peppers | 4.Onions", multi: true, cursor: "1"},
		{screen: "q-text-typed", kind: api.PromptQuestion, prompt: "Which drink do you want?", options: "1.Water | 2.Juice | 3.Soda", other: "4", cursor: "4"},
		{screen: "q-multi-confirm", kind: api.PromptQuestion,
			prompt: "Ready to submit your answers?", options: "1.Submit answers | 2.Cancel", cursor: "1"},
		// Claude Code 2.1.339 lays questions out differently.
		{screen: "question-one-v2", kind: api.PromptQuestion, prompt: "Which drink do you prefer?", options: "1.Water | 2.Juice | 3.Soda", other: "4", cursor: "1"},
		{screen: "question-two-v2", kind: api.PromptQuestion, prompt: "What is your favorite color?", options: "1.Red | 2.Blue | 3.Green", other: "4", cursor: "1"},
		{screen: "question-two-v2-second", kind: api.PromptQuestion, prompt: "What is your favorite fruit?", options: "1.Apple | 2.Pear | 3.Plum", other: "4", cursor: "1"},
		{screen: "q-two-v2-review", kind: api.PromptQuestion,
			prompt: "Ready to submit your answers? Color: Blue · Fruit: Plum", options: "1.Submit answers | 2.Cancel", cursor: "1"},
		{screen: "q-multi-v2", kind: api.PromptQuestion, prompt: "Which pizza toppings do you want?", options: "1.Cheese | 2.Olives | 3.Peppers | 4.Onions", multi: true, cursor: "1"},
		{screen: "q-text-typed-v2", kind: api.PromptQuestion, prompt: "Which drink do you prefer?", options: "1.Water | 2.Juice | 3.Soda", other: "4", cursor: "4"},
	} {
		t.Run(c.screen, func(t *testing.T) {
			d := chat.ReadDialog(screen(t, c.screen))
			if d == nil {
				t.Fatal("no dialog read")
			}
			p := d.Prompt
			if p.Kind != c.kind || p.Tool != c.tool || p.Subagent != c.subagent || p.Input != c.input || p.Prompt != c.prompt ||
				labels(p) != c.options || p.Multi != c.multi || p.Other != c.other || d.Cursor != c.cursor || p.Seen == "" {
				b, _ := json.MarshalIndent(d, "", "  ")
				t.Fatalf("dialog:\n%s", b)
			}
		})
	}
}

func TestReadDialogCutOff(t *testing.T) {
	d := chat.ReadDialog(screen(t, "permission-cut-off"))
	if d == nil || d.Prompt.Kind != api.PromptPermission || d.Prompt.Tool != "" || labels(d.Prompt) != "1.Yes | 2.No" {
		t.Fatalf("dialog = %+v", d)
	}
	if !strings.HasSuffix(d.Prompt.Input, "EOF") || strings.Contains(d.Prompt.Input, "automatically") {
		t.Fatalf("input:\n%s", d.Prompt.Input)
	}
}

func TestReadDialogTyped(t *testing.T) {
	d := chat.ReadDialog(screen(t, "q-text-typed"))
	if !d.TextOpen || d.Typed != "hello there" || d.Last != "4" {
		t.Fatalf("free-text row: open %v, typed %q, last %q", d.TextOpen, d.Typed, d.Last)
	}
	d = chat.ReadDialog(screen(t, "q-text-typed-v2"))
	if !d.TextOpen || d.Typed != "tea" || d.Last != "4" {
		t.Fatalf("2.1.339 free-text row: open %v, typed %q, last %q", d.TextOpen, d.Typed, d.Last)
	}
	d = chat.ReadDialog(screen(t, "q-multi"))
	if d.TextOpen || d.Last != "5" {
		t.Fatalf("multi: open %v, last %q", d.TextOpen, d.Last)
	}
}

// A screen with no dialog, or one that only quotes a dialog's words, has
// no prompt.
func TestReadDialogNone(t *testing.T) {
	for _, name := range []string{"idle", "working"} {
		if d := chat.ReadDialog(screen(t, name)); d != nil {
			t.Fatalf("%s: read %+v", name, d.Prompt)
		}
	}
	quoted := []string{"● I'll ask before running it.", "  Do you want to proceed?", "  1. Yes", "  2. No", "", "❯ "}
	if d := chat.ReadDialog(quoted); d != nil {
		t.Fatalf("read a dialog from a reply: %+v", d.Prompt)
	}
}

// Seen stays the same while only the rest of the screen, or a dialog's
// countdown, changes, and differs once the dialog does.
func TestSeen(t *testing.T) {
	lines := screen(t, "permission-bash")
	a := chat.ReadDialog(lines).Prompt.Seen
	more := append([]string{"✻ Cogitated for 17s · done"}, lines...)
	if b := chat.ReadDialog(more).Prompt.Seen; a != b {
		t.Fatal("Seen changed with the screen above the dialog")
	}
	cut := screen(t, "permission-cut-off")
	tick := strings.Join(cut, "\n")
	tick = strings.Replace(tick, "in 1:16", "in 1:15", 1)
	if chat.ReadDialog(cut).Prompt.Seen != chat.ReadDialog(strings.Split(tick, "\n")).Prompt.Seen {
		t.Fatal("Seen changed with the countdown")
	}
	if a == chat.ReadDialog(screen(t, "permission-subagent")).Prompt.Seen {
		t.Fatal("two dialogs have the same Seen")
	}
}

func TestPromptJSON(t *testing.T) {
	b, _ := json.Marshal(api.Prompt{})
	if string(b) != "{}" {
		t.Fatalf("no prompt = %s", b)
	}
	b, _ = json.Marshal(api.Prompt{Kind: api.PromptQuestion, Prompt: "Which repo?", Options: []api.PromptOption{{Key: "1", Label: "a"}}, Seen: "x"})
	if string(b) != `{"kind":"question","prompt":"Which repo?","options":[{"key":"1","label":"a"}],"seen":"x","multi":false}` {
		t.Fatalf("question = %s", b)
	}
}

// Each screen's prompt as GET /works/{id}/prompt gives it, kept beside the
// screen as <name>.prompt.json: the Mac app's tests decode the same files.
func TestDialogGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/screens/*.txt")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		p := api.Prompt{}
		if d := chat.ReadDialog(screen(t, name)); d != nil {
			p = d.Prompt
		}
		got, _ := json.MarshalIndent(p, "", "  ")
		got = append(got, '\n')
		golden := strings.TrimSuffix(f, ".txt") + ".prompt.json"
		if *update {
			if err := os.WriteFile(golden, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s differs (go test ./internal/chat -update rewrites it):\n%s", golden, got)
		}
	}
}

// The permission mode is read from the footer under the input box, and
// not at all while a dialog covers it.
func TestReadMode(t *testing.T) {
	read := func(name string) []string {
		b, err := os.ReadFile(filepath.Join("testdata", "screens", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	}
	if got := chat.ReadMode(read("idle.txt")); got != api.ModePlan {
		t.Errorf("idle.txt: mode %q, want plan", got)
	}
	if got := chat.ReadMode(read("working.txt")); got != api.ModePlan {
		t.Errorf("working.txt: mode %q, want plan", got)
	}
	files, _ := filepath.Glob("testdata/screens/*.txt")
	for _, f := range files {
		name := filepath.Base(f)
		if name == "idle.txt" || name == "working.txt" {
			continue
		}
		if got := chat.ReadMode(read(name)); got != "" {
			t.Errorf("%s shows a dialog, but read mode %q", name, got)
		}
	}
	// The same screen with each footer.
	idle := read("idle.txt")
	for footer, want := range map[string]string{
		"  -- INSERT --":    api.ModeDefault,
		"  ? for shortcuts": api.ModeDefault,
		"  ⏵⏵ accept edits on (shift+tab to cycle)":       api.ModeAcceptEdits,
		"  ⏵⏵ auto-accept edits on (shift+tab to cycle)":  api.ModeAcceptEdits,
		"  ⏵⏵ auto mode on (shift+tab to cycle)":          api.ModeAuto,
		"  ⏵⏵ bypass permissions on (shift+tab to cycle)": api.ModeBypass,
	} {
		screen := append(append([]string{}, idle[:len(idle)-1]...), footer)
		if got := chat.ReadMode(screen); got != want {
			t.Errorf("footer %q: mode %q, want %q", footer, got, want)
		}
	}
}

// A message goes in only at the empty prompt: not while the spinner
// shows, a dialog is up, or the box holds text.
func TestPromptState(t *testing.T) {
	read := func(name string) []string {
		b, err := os.ReadFile(filepath.Join("testdata", "screens", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	}
	idle := read("idle.txt")
	if got := chat.PromptState(idle); got != chat.ScreenPrompt {
		t.Errorf("idle.txt: %q, want prompt", got)
	}
	if got := chat.PromptState(read("working.txt")); got != chat.ScreenBusy {
		t.Errorf("working.txt: %q, want busy", got)
	}
	if got := chat.PromptState(read("permission-bash.txt")); got != chat.ScreenDialog {
		t.Errorf("permission-bash.txt: %q, want dialog", got)
	}
	typed := append([]string{}, idle...)
	for i := len(typed) - 1; i >= 0; i-- {
		if strings.HasPrefix(typed[i], "❯") {
			typed[i] = "❯ half a thought"
			break
		}
	}
	if got := chat.PromptState(typed); got != chat.ScreenTyped {
		t.Errorf("text in the box: %q, want typed", got)
	}
	if got := chat.PromptState([]string{"$ ls", "README.md"}); got != chat.ScreenNone {
		t.Errorf("a shell: %q, want none", got)
	}
}

// Claude Code's plan approval reads as a plan prompt: the plan, the ways
// to approve, and the row that takes feedback, with what's typed in it.
func TestReadPlanDialog(t *testing.T) {
	d := chat.ReadDialog(screen(t, "plan"))
	if d == nil || d.Prompt.Kind != api.PromptPlan || labels(d.Prompt) != "1.Yes, and use auto mode | 2.Yes, manually approve edits" ||
		d.Prompt.Other != "3" || d.Cursor != "1" || d.Typed != "" ||
		d.Prompt.Input != "1. Create hello.txt in /tmp/repo containing the text hi.\n2. Verify by reading the file back." {
		b, _ := json.MarshalIndent(d, "", "  ")
		t.Fatalf("dialog:\n%s", b)
	}
	typed := chat.ReadDialog(screen(t, "plan-typed"))
	if typed == nil || typed.Typed != "Add a step that checks the file is not empty" || !typed.TextOpen || typed.Cursor != "3" || typed.Prompt.Seen != d.Prompt.Seen {
		b, _ := json.MarshalIndent(typed, "", "  ")
		t.Fatalf("typed:\n%s", b)
	}
	if r := chat.ReadDialog(screen(t, "plan-revised")); r == nil || !strings.Contains(r.Prompt.Input, "test -s hello.txt") || r.Prompt.Seen == d.Prompt.Seen {
		t.Fatalf("revised: %+v", r)
	}
}

// Claude Code's suggested next prompt is dim ghost text in an empty box:
// the box counts as empty. Typed text isn't dim.
func TestInputBoxIgnoresSuggestedPrompt(t *testing.T) {
	rule := strings.Repeat("─", 40)
	ghost := []string{rule, "\x1b[39m❯ \x1b[2mcheck on the step 2 and step 3 PRs\x1b[0m", rule}
	if got := chat.InputBox(ghost); got != "" {
		t.Fatalf("a suggestion read as typed text: %q", got)
	}
	typed := []string{rule, "\x1b[39m❯ check on the step 2 PRs", rule}
	if got := chat.InputBox(typed); got != "check on the step 2 PRs" {
		t.Fatalf("typed text = %q", got)
	}
}
