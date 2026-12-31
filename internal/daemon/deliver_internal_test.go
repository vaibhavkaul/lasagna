package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/teammates"
	"github.com/vaibhavkaul/lasagna/internal/workflows"
)

// The daemon's tests send at test speed.
func init() {
	deliverSettle = 30 * time.Millisecond
	deliverPrompt = 300 * time.Millisecond
	deliverConfirm = 300 * time.Millisecond
	deliverRead = 20 * time.Millisecond
	deliverPoll = 10 * time.Millisecond
	deliverRecheck = 50 * time.Millisecond
	deliverHeld = 100 * time.Millisecond
	deliverBackoff = []time.Duration{20 * time.Millisecond}
}

// idleScreen is Claude Code at its empty prompt, and workingScreen the
// same while it works.
var idleScreen, workingScreen = screen("idle.txt"), screen("working.txt")

func screen(name string) []string {
	b, err := os.ReadFile("../chat/testdata/screens/" + name)
	if err != nil {
		panic(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// dlServer is a daemon whose agent is a fake: Screen shows what screen
// says, TypeInto records what is typed, and with take set the agent takes
// it, writing its turn to a real transcript.
type dlServer struct {
	*Server
	mu     sync.Mutex
	typed  []string
	screen []string
	take   bool
	path   string
	dir    string
}

func newDLServer(t *testing.T, status string) (*dlServer, api.Work) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ds := &dlServer{screen: idleScreen, take: true, path: filepath.Join(dir, "t.jsonl"), dir: dir}
	ds.Server = &Server{Store: db, StateDir: dir}
	ds.wire()
	w, err := db.Insert(api.Work{ID: "w-77", Summary: "BIL-77 rate limit the export", Folder: dir, Session: "w-77", Status: status})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetTranscript(w.ID, ds.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ds.path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return ds, w
}

func (ds *dlServer) wire() {
	ds.Screen = func(api.Work) ([]string, error) {
		ds.mu.Lock()
		defer ds.mu.Unlock()
		return ds.screen, nil
	}
	ds.TypeInto = func(_ api.Work, text string) error {
		ds.mu.Lock()
		ds.typed = append(ds.typed, text)
		take := ds.take
		ds.mu.Unlock()
		if take {
			return ds.turn(text)
		}
		return nil
	}
}

// turn writes a user turn to the transcript, as Claude Code does when a
// message is submitted.
func (ds *dlServer) turn(text string) error {
	f, err := os.OpenFile(ds.path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line, _ := json.Marshal(map[string]any{"type": "user", "uuid": fmt.Sprintf("u-%d", time.Now().UnixNano()),
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": text}})
	_, err = f.Write(append(line, '\n'))
	return err
}

func (ds *dlServer) set(f func()) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	f()
}

func (ds *dlServer) told() []string {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	return append([]string{}, ds.typed...)
}

func (ds *dlServer) state(t *testing.T, id string) api.Delivery {
	t.Helper()
	d, err := ds.Store.Delivery(id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The incident: findings come back while the agent works, and its Stop
// hook runs a moment later. Nothing is typed inside the hook; it goes in
// once Claude Code shows its empty prompt, and is delivered only when the
// transcript shows the turn.
func TestDeliveryWaitsForThePromptAfterStop(t *testing.T) {
	ds, w := newDLServer(t, api.StatusWorking)
	ds.set(func() { ds.screen, ds.take = workingScreen, false })
	d := ds.tell(w.ID, "Dana (@dortiz) would flag: cap the retries.", api.DeliveryBefore, "wr-1")
	if err := ds.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if got := ds.told(); len(got) != 0 {
		t.Fatalf("typed during the Stop hook: %q", got)
	}
	time.Sleep(3 * deliverSettle)
	if got := ds.told(); len(got) != 0 {
		t.Fatalf("typed while the screen showed the agent working: %q", got)
	}
	ds.set(func() { ds.screen = idleScreen })
	waitFor(t, "the message typed", func() bool { return len(ds.told()) == 1 })
	if got := ds.state(t, d.ID); got.State != api.DeliverySending {
		t.Fatalf("delivered before a turn showed it: %+v", got)
	}
	if err := ds.turn("Dana (@dortiz) would flag:\n  cap the retries."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "delivered", func() bool { return ds.state(t, d.ID).State == api.DeliveryDelivered })
	if got := ds.told(); len(got) != 1 {
		t.Fatalf("typed %d times", len(got))
	}
}

// Claude saying it still waits at its prompt, after a turn that ended with a
// question, doesn't hold up a message.
func TestDeliveryAfterIdleNotice(t *testing.T) {
	ds, w := newDLServer(t, api.StatusWorking)
	for _, h := range []api.Hook{
		{Work: w.ID, Event: "Stop", Payload: map[string]any{"last_assistant_message": "Which one?"}},
		{Work: w.ID, Event: "Notification", Payload: map[string]any{"notification_type": "idle_prompt"}},
	} {
		if err := ds.Hook(h); err != nil {
			t.Fatal(err)
		}
	}
	d := ds.tell(w.ID, "The box is ready", api.DeliveryUnblocked)
	waitFor(t, "delivered", func() bool { return ds.state(t, d.ID).State == api.DeliveryDelivered })
}

// A message no turn ever shows is typed three times, then fails with why;
// Send again sends the same text as a new delivery for the same card.
func TestDeliveryRetriesFailsAndSendsAgain(t *testing.T) {
	ds, w := newDLServer(t, api.StatusIdle)
	ds.set(func() { ds.take = false })
	d := ds.tell(w.ID, "Look at #815 in api", api.DeliveryWorkflow, "wr-9")
	waitFor(t, "failed", func() bool { return ds.state(t, d.ID).State == api.DeliveryFailed })
	got := ds.state(t, d.ID)
	if got.Attempts != deliverTries || len(ds.told()) != deliverTries || !strings.Contains(got.Error, "no turn") {
		t.Fatalf("failed = %+v, typed %d times", got, len(ds.told()))
	}

	ds.set(func() { ds.take = true })
	again, err := ds.Resend(w.ID, "wr-9")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "sent again", func() bool { return ds.state(t, again.ID).State == api.DeliveryDelivered })
	if again.ID == d.ID || again.Text != d.Text || strings.Join(again.Refs, ",") != "wr-9" {
		t.Fatalf("sent again = %+v", again)
	}
	if latest := ds.deliveryOf("wr-9"); latest == nil || latest.ID != again.ID || latest.State != api.DeliveryDelivered {
		t.Fatalf("the card shows %+v", latest)
	}
}

// A project's message to a subtask whose agent sits at a pop-up waits for
// it instead of failing, the subtask shows it's stuck, and the project's
// agent hears so once. An optional offer in the way is turned down.
func TestDeliveryWaitsOutAPopUp(t *testing.T) {
	ds, w := newDLServer(t, api.StatusIdle)
	if _, err := ds.Store.Insert(api.Work{ID: "w-78", Summary: "BIL-78 exports", Folder: t.TempDir(), Session: "w-78", Status: api.StatusWorking}); err != nil {
		t.Fatal(err)
	}
	if err := ds.Store.SetPlan("w-78", "", 1); err != nil {
		t.Fatal(err)
	}
	if err := ds.Store.AddSubtask("w-78", api.Subtask{Key: "s1", Title: "Limit it", WorkID: w.ID}); err != nil {
		t.Fatal(err)
	}
	unknown := []string{"  Pick a colour scheme?", "  ❯ Dark", "    Light", "  ↑/↓ to navigate · esc to cancel"}
	ds.set(func() { ds.screen = unknown })
	d := ds.tell(w.ID, fromLead(api.Project{})+"use the new token", api.DeliveryProject)
	waitFor(t, "stuck", func() bool { got, _ := ds.Store.Get(w.ID); return got.StatusDetail == api.StuckDetail })
	time.Sleep(3 * deliverPrompt)
	if got := ds.state(t, d.ID); got.State != api.DeliverySending || len(ds.told()) != 0 {
		t.Fatalf("held = %+v, typed %q", got, ds.told())
	}
	if ds, err := ds.Store.Deliveries("w-78", 10); err != nil || len(ds) != 1 || !strings.Contains(ds[0].Text, "s1 is stuck") {
		t.Fatalf("the project's agent was told %+v, %v", ds, err)
	}

	ds.Dismiss = func(api.Work) { ds.set(func() { ds.screen = idleScreen }) }
	ds.set(func() { ds.screen = screen("offer.txt") })
	waitFor(t, "delivered", func() bool { return ds.state(t, d.ID).State == api.DeliveryDelivered })
}

// One work's messages go one at a time: the second waits until the first
// is in. And what was still sending when the daemon stopped goes after a
// restart.
func TestDeliveriesSerialiseAndSurviveRestart(t *testing.T) {
	ds, w := newDLServer(t, api.StatusIdle)
	ds.set(func() { ds.take = false })
	first := ds.tell(w.ID, "First: fix the retry cap.", api.DeliveryPair, "pi-1")
	second := ds.tell(w.ID, "Second: add a test for it.", api.DeliveryPair, "pi-2")
	waitFor(t, "the first typed", func() bool { return len(ds.told()) == 1 })
	time.Sleep(deliverConfirm / 3)
	if got := ds.told(); len(got) != 1 || got[0] != first.Text {
		t.Fatalf("typed %q while the first waited for its turn", got)
	}
	if err := ds.turn(first.Text); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second typed", func() bool { return len(ds.told()) == 2 })
	if got := ds.told(); got[1] != second.Text || ds.state(t, first.ID).State != api.DeliveryDelivered {
		t.Fatalf("typed %q", got)
	}
	if err := ds.turn(second.Text); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second delivered", func() bool { return ds.state(t, second.ID).State == api.DeliveryDelivered })

	// The daemon stops with a message waiting on a working agent.
	if _, err := ds.Store.SetStatus(w.ID, api.StatusWorking, ""); err != nil {
		t.Fatal(err)
	}
	third := ds.tell(w.ID, "Third: rerun the export.", api.DeliveryWorkflow)
	path := filepath.Join(ds.dir, "test.db")
	ds.Store.Close()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	again := &dlServer{screen: idleScreen, take: true, path: ds.path, dir: ds.dir}
	again.Server = &Server{Store: db, StateDir: ds.dir}
	again.wire()
	if _, err := db.SetStatus(w.ID, api.StatusIdle, ""); err != nil {
		t.Fatal(err)
	}
	again.ResumeDeliveries()
	waitFor(t, "the third delivered", func() bool { return again.state(t, third.ID).State == api.DeliveryDelivered })
	if got := again.told(); len(got) != 1 || got[0] != third.Text {
		t.Fatalf("after the restart typed %q", got)
	}
}

// A Before round from before deliveries were kept sends again the message
// it sent: made again from its takes' findings.
func TestSendAgainRebuildsAnOldBeforeRound(t *testing.T) {
	ds, w := newDLServer(t, api.StatusIdle)
	if err := teammates.Save(teammates.Dir(ds.StateDir), teammates.File{Profile: api.Teammate{Login: "dortiz", Name: "Dana Ortiz"}}); err != nil {
		t.Fatal(err)
	}
	finding := api.PreReviewFinding{ID: "f1", File: "api/export.go", Line: 40, Say: "Cap the retries", FromText: "Asks for a retry cap"}
	p, err := ds.Store.AddPreReview(api.PreReview{Work: w.ID, Login: "dortiz", Name: "Dana Ortiz", Stage: api.TakeChanges,
		State: api.PreReviewFixing, Findings: []api.PreReviewFinding{finding}, Fixed: []string{"f1"}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := ds.Store.AddRun(api.WorkflowRun{Rule: "wf-pre", RuleName: "Pre-review PRs", Work: w.ID, Trigger: api.TriggerBeforePR,
		State: api.RunDone, Before: &api.BeforeRound{Kind: api.BeforePR, Phase: api.BeforeSent,
			Takes: []api.BeforeTake{{Login: "dortiz", Name: "Dana Ortiz", State: api.PreReviewDone, Findings: 1, PreReview: p.ID}}}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ds.Resend(w.ID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := workflows.FindingsMessage(api.BeforePR, []workflows.TakeResult{{Teammate: ds.teammateOr("dortiz"), Findings: []api.PreReviewFinding{finding}}})
	if d.Text != want || d.Source != api.DeliveryBefore || strings.Join(d.Refs, ",") != run.ID+","+p.ID {
		t.Fatalf("sent again %+v\nwant text %q", d, want)
	}
	waitFor(t, "delivered", func() bool { return ds.state(t, d.ID).State == api.DeliveryDelivered })
	if pre := ds.decoratePre(p); pre.Delivery == nil || pre.Delivery.State != api.DeliveryDelivered {
		t.Fatalf("the take card shows %+v", pre.Delivery)
	}
}

// A message the person sends a work whose machine just woke goes in as a
// delivery: not while the agent is still starting (at Claude's login, say),
// only once it's at its prompt. One that never gets there fails with why,
// and Send again can send it.
func TestMessageAfterAWakeWaitsForThePrompt(t *testing.T) {
	old := messagePrompt
	messagePrompt = 300 * time.Millisecond
	t.Cleanup(func() { messagePrompt = old })

	ds, w := newDLServer(t, api.StatusStarting)
	d, err := ds.deliver(w.ID, "Retry failed invoices with backoff", api.DeliveryMessage)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed", func() bool { return ds.state(t, d.ID).State == api.DeliveryFailed })
	if got := ds.state(t, d.ID); len(ds.told()) != 0 || !strings.Contains(got.Error, "never got to its prompt") {
		t.Fatalf("failed = %+v, typed %q", got, ds.told())
	}

	if _, err := ds.Store.SetStatus(w.ID, api.StatusIdle, ""); err != nil {
		t.Fatal(err)
	}
	again, err := ds.Resend(w.ID, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "delivered", func() bool { return ds.state(t, again.ID).State == api.DeliveryDelivered })
	if got := ds.told(); len(got) != 1 || got[0] != d.Text {
		t.Fatalf("typed %q", got)
	}
}

// The main marks a submitted message to a woken machine as a delivery,
// and leaves keys and empty sends as they are.
func TestAsDelivery(t *testing.T) {
	var got Send
	if err := json.Unmarshal(asDelivery([]byte(`{"text":"hi","enter":true}`)), &got); err != nil || !got.Deliver || got.Text != "hi" {
		t.Fatalf("message: %+v %v", got, err)
	}
	for _, body := range []string{`{"text":"","enter":true}`, `{"text":"draft","enter":false}`, `not json`} {
		if out := string(asDelivery([]byte(body))); out != body {
			t.Errorf("%s became %s", body, out)
		}
	}
}
