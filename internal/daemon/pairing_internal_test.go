package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
)

// pairSetup is a server with Dana and Priya's profiles, a work on a branch
// of a git repo with one change, and a fake claude: a chime-in raises one
// concern on webhook/sender.go, an answer says the job queue. calls counts
// the chime-ins.
func pairSetup(t *testing.T) (ws *wfServer, id, repo string, calls func() int) {
	t.Helper()
	ws = newWFServer(t)
	dir := teammates.Dir(ws.StateDir)
	for _, p := range []api.Teammate{
		{Login: "dortiz", Name: "Dana Ortiz", Asks: []api.ProfileLine{{ID: "a-cap", Text: "Caps every retry loop",
			Evidence: []string{"https://github.com/acme/billing-service/pull/640"}}}},
		{Login: "pshah", Name: "Priya Shah", Style: []api.ProfileLine{{ID: "s-split", Text: "Splits refactors into their own PR"}}},
	} {
		if err := teammates.Save(dir, teammates.File{Profile: p}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	n := 0
	old := teammates.Claude
	teammates.Claude = func(_ context.Context, args []string, _ []byte) ([]byte, error) {
		system := strings.Join(args, " ")
		var out any
		switch {
		case strings.Contains(system, "pairing with a coding agent"):
			mu.Lock()
			n++
			say := fmt.Sprintf("That retry loop has no cap (%d).", n)
			mu.Unlock()
			out = map[string]any{"items": []any{map[string]any{"kind": "concern", "say": say,
				"file": "webhook/sender.go", "line": 2, "from": "a-cap", "important": true, "nit": false}}}
		case strings.Contains(system, "Answer the question"):
			out = map[string]any{"answer": "The job queue. It already has backoff.", "from": []string{"a-cap"}}
		default:
			return nil, errors.New("fake claude: unexpected call")
		}
		return json.Marshal(map[string]any{"structured_output": out})
	}
	t.Cleanup(func() { teammates.Claude = old })

	repo = t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README.md"), "billing\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	gitIn(t, repo, "checkout", "-q", "-b", "retry-webhooks")
	writeFile(t, filepath.Join(repo, "webhook", "sender.go"), "package webhook\nfor { send() }\n")
	id = "w1"
	if _, err := ws.Store.Insert(api.Work{ID: id, Summary: "Retry failed invoice webhooks", Folder: t.TempDir(), Session: id,
		Status: api.StatusIdle}); err != nil {
		t.Fatal(err)
	}
	if err := ws.Store.AddRepo(id, api.WorkRepo{Name: "billing-service", Path: repo, Worktree: repo, Branch: "retry-webhooks"}); err != nil {
		t.Fatal(err)
	}
	return ws, id, repo, func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fastPairing(t *testing.T, quiet, every time.Duration) {
	oq, oe := pairQuiet, pairEvery
	pairQuiet, pairEvery = quiet, every
	t.Cleanup(func() { pairQuiet, pairEvery = oq, oe })
}

func kinds(p api.Pairing) string {
	var k []string
	for _, it := range p.Items {
		k = append(k, it.Kind)
	}
	return strings.Join(k, ",")
}

// Starting a pair puts them on the work and in its CLAUDE.md; chattiness
// picks what the tab shows; ending takes them off both. A joined
// machine's work can't have one.
func TestPairStartStopAndChattiness(t *testing.T) {
	ws, id, _, _ := pairSetup(t)
	if _, err := ws.StartPair(id, api.StartPair{Login: "nobody"}); !errors.Is(err, teammates.ErrNoTeammate) {
		t.Fatalf("unknown teammate: %v", err)
	}
	if _, err := ws.StartPair("mini:w9", api.StartPair{Login: "dortiz"}); !errors.Is(err, errPairHere) {
		t.Fatalf("a joined machine's work: %v", err)
	}
	p, err := ws.StartPair(id, api.StartPair{Login: "dortiz"})
	if err != nil || p.Login != "dortiz" || p.Name != "Dana Ortiz" || p.Chattiness != api.PairNormal {
		t.Fatalf("started: %+v %v", p, err)
	}
	w, _ := ws.Store.Get(id)
	md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	if !strings.Contains(string(md), "Dana Ortiz (@dortiz) is pairing") || !strings.Contains(string(md), "ask_teammate") {
		t.Fatalf("CLAUDE.md doesn't name the pair:\n%s", md)
	}
	if works, _ := ws.Works(); len(works) != 1 || works[0].Pair == nil || works[0].Pair.Name != "Dana Ortiz" {
		t.Fatalf("the work doesn't carry its pair: %+v", works)
	}

	for _, it := range []api.PairItem{
		{Kind: api.PairConcern, Important: true, Say: "No cap on retries."},
		{Kind: api.PairConcern, Nit: true, Say: "Name it maxTries."},
		{Kind: api.PairQuestion, Say: "Why not the job queue?"},
		{Kind: api.PairNice, Say: "Good test first."},
		{Kind: api.PairAnswer, Via: api.AskAgent, Question: "Queue or worker?", Say: "The queue."},
		{Kind: api.PairConcern, Important: true, Say: "Ignored one.", Ignored: true},
	} {
		it.Work, it.Login, it.At = id, "dortiz", time.Now().Unix()
		if _, err := ws.Store.AddPairItem(it); err != nil {
			t.Fatal(err)
		}
	}
	started := p.Started
	for _, c := range []struct{ chattiness, want string }{
		{api.PairNormal, "concern,question,answer"},
		{api.PairQuiet, "concern,answer"},
		{api.PairChatty, "concern,concern,question,nice,answer"},
	} {
		p, err := ws.StartPair(id, api.StartPair{Login: "dortiz", Chattiness: c.chattiness})
		if err != nil || kinds(p) != c.want || p.Started != started {
			t.Errorf("%s shows %s, want %s (%v)", c.chattiness, kinds(p), c.want, err)
		}
	}

	if p, err = ws.EndPair(id); err != nil || p.Login != "" || len(p.Items) != 0 {
		t.Fatalf("ended: %+v %v", p, err)
	}
	md, _ = os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	if strings.Contains(string(md), "ask_teammate") {
		t.Fatalf("CLAUDE.md still names a pair:\n%s", md)
	}
	if _, err := ws.AskPair(id, api.AskPair{Question: "Queue?", Via: api.AskAgent}); !errors.Is(err, errNoPair) {
		t.Fatalf("asking with no pair: %v", err)
	}
}

func hook(ws *wfServer, id, event, tool string, in map[string]any) {
	ws.pairHook(api.Hook{Work: id, Event: event, Payload: map[string]any{"tool_name": tool, "tool_input": in}})
}

// Edits wait for the burst to settle, then one chime-in reads the diff.
// A commit soon after waits out the rate cap; one with nothing new is
// skipped. Nothing is ever held.
func TestPairChimesInDebouncedAndCapped(t *testing.T) {
	fastPairing(t, 150*time.Millisecond, 700*time.Millisecond)
	ws, id, repo, calls := pairSetup(t)
	if _, err := ws.StartPair(id, api.StartPair{Login: "dortiz"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		hook(ws, id, "PostToolUse", "Edit", map[string]any{"new_string": "for { send() }"})
		time.Sleep(40 * time.Millisecond)
	}
	if calls() != 0 {
		t.Fatal("chimed in before the edits settled")
	}
	waitFor(t, "the chime-in on code", func() bool { return calls() == 1 })
	first := time.Now()
	p, _ := ws.Pairing(id)
	if len(p.Items) != 1 || p.Items[0].File != "webhook/sender.go" || p.Items[0].Trigger != api.PairOnCode || p.Items[0].FromText != "Caps every retry loop" {
		t.Fatalf("items = %+v", p.Items)
	}

	// More code, then a commit at once: it waits for the cap.
	writeFile(t, filepath.Join(repo, "webhook", "sender.go"), "package webhook\nfor i := 0; i < 5; i++ { send() }\n")
	hook(ws, id, "PreToolUse", "Bash", map[string]any{"command": "git commit -am 'Retry webhooks'"})
	time.Sleep(200 * time.Millisecond)
	if calls() != 1 {
		t.Fatal("a commit right after a chime-in didn't wait for the cap")
	}
	waitFor(t, "the chime-in before the commit", func() bool { return calls() == 2 })
	if since := time.Since(first); since < 500*time.Millisecond {
		t.Fatalf("second chime-in came %v after the first", since)
	}
	p, _ = ws.Pairing(id)
	if p.Items[len(p.Items)-1].Trigger != api.PairOnCommit {
		t.Fatalf("last item = %+v", p.Items[len(p.Items)-1])
	}

	// Nothing new: no call.
	time.Sleep(750 * time.Millisecond)
	hook(ws, id, "PreToolUse", "Bash", map[string]any{"command": "git commit --amend --no-edit"})
	time.Sleep(300 * time.Millisecond)
	if calls() != 2 {
		t.Fatalf("chimed in with nothing new: %d calls", calls())
	}
}

// Send to agent types the item into the agent; Ask why answers under it,
// citing the profile's evidence; Ignore takes it out of the tab.
func TestPairItemActions(t *testing.T) {
	ws, id, _, _ := pairSetup(t)
	if _, err := ws.StartPair(id, api.StartPair{Login: "dortiz"}); err != nil {
		t.Fatal(err)
	}
	it, err := ws.Store.AddPairItem(api.PairItem{Work: id, Login: "dortiz", Name: "Dana Ortiz", Kind: api.PairConcern,
		Say: "That retry loop has no cap.", File: "webhook/sender.go", Line: 2, From: "a-cap", FromText: "Caps every retry loop", At: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := ws.SendPairItem(id, it.ID)
	waitFor(t, "the agent told", func() bool { return len(ws.told()) > 0 })
	told := ws.told()
	if err != nil || !sent.Sent || len(told) != 1 || !strings.Contains(told[0], "Dana Ortiz (@dortiz, simulated from their review history)") ||
		!strings.Contains(told[0], "webhook/sender.go:2: That retry loop has no cap.") {
		t.Fatalf("sent %+v %v, told %q", sent, err, told)
	}

	if _, err := ws.WhyPairItem(id, it.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the why", func() bool {
		got, _ := ws.Store.PairItem(it.ID)
		return got.Why != ""
	})
	got, _ := ws.Store.PairItem(it.ID)
	if got.Why != "The job queue. It already has backoff." || len(got.Evidence) != 1 || !strings.HasSuffix(got.Evidence[0], "/pull/640") || !got.Sent {
		t.Fatalf("after Ask why: %+v", got)
	}

	if _, err := ws.IgnorePairItem(id, it.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := ws.Pairing(id); len(p.Items) != 0 {
		t.Fatalf("an ignored item still shows: %+v", p.Items)
	}
	if _, err := ws.SendPairItem("other", it.ID); err == nil {
		t.Fatal("sent another work's item")
	}
}

// @Priya from the composer asks Priya, not the agent: her answer is a
// card in the chat. The agent's own question waits for the pair's answer
// and shows in the chat and the pair's tab.
func TestPairMentionsGoToTheTeammate(t *testing.T) {
	ws, id, _, _ := pairSetup(t)
	it, err := ws.AskPair(id, api.AskPair{Login: "@pshah", Question: "One PR or two?", Via: api.AskComposer})
	if err != nil || it.State != api.PairThinking || it.Login != "pshah" {
		t.Fatalf("asked: %+v %v", it, err)
	}
	waitFor(t, "Priya's answer", func() bool {
		got, _ := ws.Store.PairItem(it.ID)
		return got.State == "" && got.Say != ""
	})
	if told := ws.told(); len(told) != 0 {
		t.Fatalf("the agent was told %q", told)
	}
	chat := ws.withPairItems(id, nil)
	if len(chat) != 1 || chat[0].Kind != api.ChatPair || chat[0].Pair.Login != "pshah" || chat[0].Pair.Question != "One PR or two?" {
		t.Fatalf("chat = %+v", chat)
	}

	if _, err := ws.StartPair(id, api.StartPair{Login: "dortiz"}); err != nil {
		t.Fatal(err)
	}
	ans, err := ws.AskPair(id, api.AskPair{Question: "Job queue or a new worker?", Via: api.AskAgent})
	if err != nil || ans.State != "" || ans.Say != "The job queue. It already has backoff." || ans.Login != "dortiz" {
		t.Fatalf("the agent's question: %+v %v", ans, err)
	}
	if chat = ws.withPairItems(id, nil); len(chat) != 2 || chat[1].Pair.Via != api.AskAgent {
		t.Fatalf("chat = %+v", chat)
	}
	if p, _ := ws.Pairing(id); kinds(p) != "answer" || p.Items[0].Via != api.AskAgent {
		t.Fatalf("the tab shows %+v (Priya's answer isn't hers)", p.Items)
	}
}
