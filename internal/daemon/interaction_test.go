package daemon

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const codexQuestion = `Question 1/2 (2 unanswered)
Which fruit?
› 1. Apple  Crisp
2. Pear  Sweet
tab to add notes | enter to submit answer | ←/→ to navigate questions | esc to interrupt`
const museQuestion = `◆ Request user input Color — running (16s)
Which color?
⟩ 1. Red
2. Blue
Enter to select · ↑/↓ to move · Tab for an optional note · Esc to interrupt
── Voice input (⌥ + v to start) ──
❯
muse-wonder-1.0 · high · /tmp/test · Auto-review`

func TestLiveDialogQuestions(t *testing.T) {
	var st interactionState
	for agent, raw := range map[string]string{"codex": codexQuestion, "muse": museQuestion} {
		p, ok := parseLiveDialog(agent, raw)
		if !ok || p.State != "waiting" || p.Kind != "question" || p.Input != "" || len(p.Actions) < 5 || p.Actions[1].move != 1 {
			t.Fatalf("%s %#v", agent, p)
		}
		first := st.stamp(p)
		changed, _ := parseLiveDialog(agent, strings.ReplaceAll(raw, "16s", "18s"))
		if first.Seen == "" || st.stamp(changed).Seen != first.Seen {
			t.Fatal("timer changed the token")
		}
		changed.identity += "new question"
		if st.stamp(changed).Seen == first.Seen || st.stamp(p).Seen == first.Seen {
			t.Fatal("reused a stale token")
		}
		if _, ok := parseLiveDialog(agent, raw+"\n? for shortcuts"); ok {
			t.Fatal("accepted a historical question")
		}
	}
	review := `◆ Request user input Color — running (1m 12s)
Review answers before submit · Enter to edit or submit · ↑/↓ to move · Esc to go back
Color: blue
⟩ Submit answers
Interrupt turn`
	p, ok := parseLiveDialog("muse", review)
	if !ok || len(p.Actions) != 4 || p.Actions[2].Label != "Submit answers" {
		t.Fatal(p)
	}
}

func TestLiveDialogEditableFields(t *testing.T) {
	for _, tc := range []struct{ agent, raw, empty, filled string }{
		{"codex", strings.Split(codexQuestion, "tab to add")[0] + "› Add notes\ntab or esc to clear notes | enter to submit answer", "› Add notes", "› navy blue"},
		{"muse", strings.Replace(museQuestion, "2. Blue", "Note (optional): ▌\n2. Blue", 1), "Note (optional): ▌", "Note (optional): navy blue▌"},
	} {
		p, ok := parseLiveDialog(tc.agent, tc.raw)
		after := strings.Replace(tc.raw, tc.empty, tc.filled, 1)
		if !ok || p.Input == "" || !sameAnswerField(tc.agent, p, after, "navy blue") {
			t.Fatal(tc.agent, p)
		}
		for _, screen := range []string{tc.raw, strings.Replace(after, "Which", "Pick", 1), after + "\nnew prompt", strings.Replace(after, "navy", "light", 1)} {
			if sameAnswerField(tc.agent, p, screen, "navy blue") {
				t.Fatal("submitted changed field", screen)
			}
		}
	}
	if !safeQuestions([]api.NativeInquiry{{Title: "Pick one", Options: []string{"A", "B"}}}) {
		t.Fatal("missing choices")
	}
	for _, bad := range []string{"", "\n", "bad\x1b", "password: abc", "/Users/user/.ssh/test", strings.Repeat("a ", 900)} {
		if safeQuestions([]api.NativeInquiry{{Title: bad}}) || safeQuestions([]api.NativeInquiry{{Title: "Pick", Options: []string{bad}}}) {
			t.Fatal("unsafe question")
		}
	}
}

func TestLiveDialogPermissionReview(t *testing.T) {
	const request = `Would you like to run the following command?
$ printf QA
› 1. Yes, proceed (y)
2. No, and tell Codex what to do differently (esc)
Press enter to confirm or esc to cancel`
	p, ok := parseLiveDialog("codex", request)
	if !ok || p.Kind != "permission" || len(p.Actions) != 4 || p.Actions[2].keypress != "Enter" {
		t.Fatal(p)
	}
	muse := strings.NewReplacer("›", "⟩", "Codex", "Muse Code", "Press enter to confirm or esc to cancel", "Change approval defaults in /permissions\nmuse-wonder-1.0 · high").Replace(request)
	if m, ok := parseLiveDialog("muse", muse); !ok || m.Kind != "permission" {
		t.Fatal(m)
	}
	for _, bad := range []string{
		strings.Replace(request, "printf QA", "echo password=unsafe", 1),
		strings.Replace(request, "printf QA", strings.Repeat("line\n", 26), 1),
		strings.Replace(request, "printf QA", "echo '…'", 1),
		strings.Replace(request, "2.", "3.", 1), strings.Replace(request, "2.", "› 2.", 1),
		strings.Replace(request, "Press enter to confirm or esc to cancel", "enter accept · esc cancel", 1),
		request + "\n› Ask Codex to do anything\n? for shortcuts",
	} {
		got, _ := parseLiveDialog("codex", bad)
		if len(got.Actions) > 0 || got.Input != "" || strings.Contains(got.Body, "unsafe") {
			t.Fatal(got)
		}
	}
}

func TestLiveDialogPickers(t *testing.T) {
	for _, tc := range []struct{ agent, title, raw string }{
		{"muse", "Effort", "Effort  |  Select Meta reasoning effort\nfilter\nlow\n⟩ high  current\n↑↓ move · type to filter · enter confirm · esc go back"},
		{"codex", "Select effort", "Select Reasoning Level\n› 1. Low\n2. High\nenter confirm · esc go back"},
		{"codex", "Implement this plan?", "Implement this plan?\n› 1. Yes\n2. Stay in Plan mode\nenter select · esc back"},
	} {
		p, ok := parseLiveDialog(tc.agent, tc.raw)
		if !ok || p.Title != tc.title || p.Kind != "picker" || len(p.Actions) < 4 {
			t.Fatal(tc, p)
		}
	}
}
func TestInteractionCommandCapture(t *testing.T) {
	c := commandCapture{name: "/status", at: time.Now(), before: [][32]byte{sha256.Sum256([]byte("old"))}}
	c.update("old\n│  MUSE CODE 1.5\n│ ACCOUNT   person@example.com │\n│ CONTEXT   72% remaining │\n│ SESSION   hidden │\n❯")
	if c.result != "CONTEXT   72% remaining" {
		t.Fatal(c.result)
	}
	c = commandCapture{name: "/ps", at: time.Now(), before: [][32]byte{sha256.Sum256([]byte("old"))}}
	c.update("old\n/ps\nBackground terminals\n• sleep 45\n› Ask Codex to do anything")
	if c.result != "Background terminals\n• sleep 45" {
		t.Fatal(c.result)
	}
	c = commandCapture{name: "/ps", at: time.Now().Add(-6 * time.Second)}
	c.update("/ps\nlate reply\n› Ask Codex to do anything")
	if strings.Contains(c.result, "late reply") {
		t.Fatal("misattributed late text")
	}
}

func TestInteractionRefreshAfterRedraw(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"/pwd", "• Current working directory: /private/tmp/a-very-long-test-work-folder/work/w-1234", "Current folder: w-1234"},
		{"/ps", "/ps\nBackground terminals\n• sleep 90\n• Working (4s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close", "Background terminals\n• sleep 90"},
		{"/stop", "• Stopping all background terminals.", "Stopping all background terminals."},
		{"/status", "│  MUSE CODE 1.5\n│ ACCOUNT   person@example.com │\n│ MODEL   test │\n│ SESSION   hidden │", "MODEL   test"},
	} {
		c := commandCapture{name: tc.name, at: time.Now(), before: [][32]byte{sha256.Sum256([]byte("first line")), sha256.Sum256([]byte("prior screen"))}}
		c.update("first line\nprior screen\n❯")
		if c.result != "" {
			t.Fatal("old output accepted")
		}
		c.update("clipped history\n" + tc.output + "\n❯")
		if c.result != tc.want {
			t.Fatalf("%s = %q", tc.name, c.result)
		}
	}
}

func TestHelpHooksAndMultiSelect(t *testing.T) {
	for _, tc := range []struct{ agent, screen, keys string }{
		{"codex", "old history\nHooks\nLifecycle hooks from config and enabled plugins.\n⚠ 3 hooks need review before they can run.\nEvent    Installed   Active   Review  Description\nUserPromptSubmit    1  0  1   Prompt\n↓\nt trust all · enter review · esc close", "up down close"},
		{"muse", "old history\n[General]  Commands  Custom commands\nFor CLI options: muse --help\nEsc to close", "left right close"},
	} {
		p, ok := parseLiveDialog(tc.agent, tc.screen)
		var keys []string
		for _, a := range p.Actions {
			keys = append(keys, a.Key)
		}
		if !ok || p.Kind != "command" || strings.Contains(p.Body, "old history") || strings.Join(keys, " ") != tc.keys {
			t.Fatal(p)
		}
	}
	for hint, allowed := range map[string]bool{"Space to toggle": true, "Workspace settings": false} {
		p, ok := parseLiveDialog("codex", strings.Replace(codexQuestion, "tab to add notes", hint, 1))
		got := false
		for _, a := range p.Actions {
			got = got || a.Key == "toggle"
		}
		if !ok || got != allowed {
			t.Fatal(hint, p)
		}
	}
}
func TestOnlyMCPStatusIsVisible(t *testing.T) {
	for screen, want := range map[string]string{
		"/mcp\n🔌  MCP Tools\n• lasagna: connected (16 tools)\n• unknown: secret output\n› Ask anything":           "lasagna · connected",
		"│  MCP TOOLS  │\n│  SERVER     \"lasagna\"   │\n│  STATUS    failed │\n│ ERROR private credentials │\n❯": "lasagna · failed",
	} {
		c := commandCapture{name: "/mcp", at: time.Now()}
		c.update(screen)
		if c.result != want {
			t.Fatalf("got %q, want %q", c.result, want)
		}
	}
}

func TestUsageUpdateKeepsStopBoundToCurrentTurn(t *testing.T) {
	var st interactionState
	p := livePanel{State: "working", identity: "first", Status: "Context · 90% used"}
	p.add("interrupt", "Stop turn", "Escape")
	seen := st.stamp(p).Seen
	p.Status = "Context · 91% used"
	if seen == "" || st.stamp(p).Seen != seen {
		t.Fatal("usage update invalidated the stop button")
	}
	p.identity = "second"
	if st.stamp(p).Seen == seen {
		t.Fatal("stop button crossed turns")
	}
}
