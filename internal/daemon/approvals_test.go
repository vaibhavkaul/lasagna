package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// waitApproval waits until the work has an approval waiting and returns it.
func waitApproval(t *testing.T, c *client.Client, id string) api.Work {
	t.Helper()
	for i := 0; i < 100; i++ {
		w, err := c.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Approvals) > 0 {
			return w
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no approval appeared")
	return api.Work{}
}

// An agent's ticket waits for the user: yes creates it, no creates nothing,
// and no answer in time leaves it with the user.
func TestTicketCreateWaitsForTheUser(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ask := func() chan error {
		done := make(chan error, 1)
		go func() {
			_, err := c.CreateTicket(w.ID, api.NewTicket{Space: "B2B", Summary: "Tidy the logs"})
			done <- err
		}()
		return done
	}

	done := ask()
	got := waitApproval(t, c, w.ID)
	if got.Status != api.StatusNeedsInput || got.Approvals[0].Kind != api.ApprovalTicket ||
		!strings.Contains(got.Approvals[0].Summary, `in B2B: "Tidy the logs"`) {
		t.Fatalf("waiting work = %+v", got)
	}
	if got.StatusDetail != "needs your OK: create ticket in B2B" {
		t.Fatalf("status detail = %q", got.StatusDetail)
	}
	if strings.Contains(calls(t, c), "workitem create") {
		t.Fatal("ticket created before the user said yes")
	}
	if err := c.Decide(got.Approvals[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls(t, c), "workitem create") {
		t.Fatal("approved, but no ticket was created")
	}
	if got, _ := c.Get(w.ID); got.Status != api.StatusWorking || got.StatusDetail != "" {
		t.Fatalf("after the answer: status %q, detail %q; want working with no detail", got.Status, got.StatusDetail)
	}

	before := strings.Count(calls(t, c), "workitem create")
	done = ask()
	got = waitApproval(t, c, w.ID)
	if err := c.Decide(got.Approvals[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "the user declined") {
		t.Fatalf("declined: err = %v", err)
	}

	// Unanswered when the call stops waiting, it stays with the user, and
	// a later no tells the agent through the delivery ledger.
	srv.ApprovalWait = 100 * time.Millisecond
	res, err := c.CreateTicket(w.ID, api.NewTicket{Space: "B2B", Summary: "Tidy the logs"})
	if err != nil || !strings.Contains(res.Waiting, "Lasagna will do it itself once they approve") {
		t.Fatalf("past the wait: %+v %v", res, err)
	}
	got = waitApproval(t, c, w.ID)
	if !got.Approvals[0].Later || got.Status != api.StatusNeedsInput {
		t.Fatalf("still waiting: %+v", got)
	}
	if err := c.Decide(got.Approvals[0].ID, false); err != nil {
		t.Fatal(err)
	}
	told := waitTold(t, srv, w.ID, "declined")
	if !strings.Contains(told, `Create a ticket in B2B: "Tidy the logs"`) {
		t.Fatalf("told %q", told)
	}
	if n := strings.Count(calls(t, c), "workitem create"); n != before {
		t.Fatalf("a declined ticket was created (%d creates, want %d)", n, before)
	}
	if got, _ := c.Get(w.ID); len(got.Approvals) != 0 {
		t.Fatalf("approvals left waiting: %+v", got.Approvals)
	}
}

// Deleting a work answers what its agent still waits on with no, as
// completing it does.
func TestDeleteDeclinesWaitingApprovals(t *testing.T) {
	c, _, _ := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.CreateTicket(w.ID, api.NewTicket{Space: "B2B", Summary: "Tidy the logs"})
		done <- err
	}()
	waitApproval(t, c, w.ID)
	if err := c.Delete(w.ID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "the user declined") {
			t.Fatalf("after delete: err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the agent still waits on an approval of a deleted work")
	}
}

// waitTold waits for a delivery to the work's agent holding text, and
// returns it.
func waitTold(t *testing.T, srv *daemon.Server, id, text string) string {
	t.Helper()
	for i := 0; i < 250; i++ {
		list, _ := srv.Store.Deliveries(id, 20)
		for _, d := range list {
			if d.Source == api.DeliveryApproval && strings.Contains(d.Text, text) {
				return d.Text
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the agent was never told %q", text)
	return ""
}

// prWork is a work with a worktree of a repo tb, on a daemon whose PRs
// stop waiting after wait.
func prWork(t *testing.T, wait time.Duration) (*client.Client, *daemon.Server, api.Work) {
	t.Helper()
	c, _, srv := startServer(t)
	srv.ApprovalWait = wait
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "tb")
	if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(repo), Repos: []setup.Repo{{Name: "tb", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 Speed up login", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = c.AddRepo(w.ID, "tb"); err != nil {
		t.Fatal(err)
	}
	return c, srv, w
}

// A PR nobody answered in time waits on, through a restart; Approve then
// opens it the way pr_create does and tells the agent the link.
func TestLatePRApprovalSurvivesRestartAndOpensIt(t *testing.T) {
	c, srv, w := prWork(t, 50*time.Millisecond)
	pr, err := c.OpenPR(w.ID, api.NewPR{Repo: "tb", Title: "B2B-1 Speed up login"})
	if err != nil || pr.Waiting == "" || pr.URL != "" {
		t.Fatalf("past the wait: %+v %v", pr, err)
	}
	if strings.Contains(calls(t, c), "pr create") {
		t.Fatal("opened before the user said yes")
	}

	// The daemon restarts: a new server on the same store.
	again := &daemon.Server{Tmux: srv.Tmux, Token: "test-token", Store: srv.Store, StateDir: srv.StateDir}
	again.ResumeApprovals()
	got, err := again.Get(w.ID)
	if err != nil || len(got.Approvals) != 1 || !got.Approvals[0].Later || got.Approvals[0].Repo != "tb" ||
		got.Approvals[0].Title != "B2B-1 Speed up login" || got.Status != api.StatusNeedsInput {
		t.Fatalf("after the restart: %+v %v", got, err)
	}
	if err := again.Decide(got.Approvals[0].ID, true); err != nil {
		t.Fatal(err)
	}
	told := waitTold(t, again, w.ID, "Lasagna opened it: https://github.com/acme/tb/pull/42")
	if !strings.Contains(calls(t, c), "gh pr create --head B2B-1-speed-up-login --title B2B-1 Speed up login") {
		t.Fatalf("told %q, calls:\n%s", told, calls(t, c))
	}
	cards, _ := again.Store.ApprovalCards(w.ID)
	if len(cards) != 1 || cards[0].State != api.ApprovalApproved || cards[0].URL != "https://github.com/acme/tb/pull/42" {
		t.Fatalf("chat card: %+v", cards)
	}
	if got, _ := again.Get(w.ID); len(got.Approvals) != 0 || got.Status == api.StatusNeedsInput {
		t.Fatalf("still waiting: %+v", got)
	}
}

// Settings > Approvals skip the yes or no: drafts only, then only in the
// listed repos, and a work's own setting wins either way. Each leaves a
// card in the chat.
func TestAutoApprove(t *testing.T) {
	c, _, w := prWork(t, time.Minute)
	open := func(draft bool) (api.OpenedPR, error) {
		return c.OpenPR(w.ID, api.NewPR{Repo: "tb", Title: "B2B-1 Speed up login", Draft: draft})
	}
	asks := func(draft bool) {
		t.Helper()
		done := make(chan error, 1)
		go func() { _, err := open(draft); done <- err }()
		got := waitApproval(t, c, w.ID)
		_ = c.Decide(got.Approvals[0].ID, false)
		<-done
	}
	auto := func(draft bool) {
		t.Helper()
		pr, err := open(draft)
		if err != nil || pr.URL != "https://github.com/acme/tb/pull/42" {
			t.Fatalf("auto-approved: %+v %v", pr, err)
		}
	}

	if _, err := c.SetApprovalSettings(api.ApprovalSettings{PRs: api.AutoDrafts}); err != nil {
		t.Fatal(err)
	}
	auto(true)
	asks(false)
	if _, err := c.SetApprovalSettings(api.ApprovalSettings{PRs: api.AutoAll, Repos: []string{"billing"}}); err != nil {
		t.Fatal(err)
	}
	asks(true) // tb isn't listed
	if _, err := c.SetAutoApprove(w.ID, api.AutoOn); err != nil {
		t.Fatal(err)
	}
	auto(false)
	if _, err := c.SetApprovalSettings(api.ApprovalSettings{PRs: api.AutoAll}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetAutoApprove(w.ID, api.AutoOff); err != nil {
		t.Fatal(err)
	}
	asks(true)

	// Tickets: their own setting, limited by Jira space.
	if _, err := c.SetAutoApprove(w.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetApprovalSettings(api.ApprovalSettings{Tickets: api.AutoAll, Spaces: []string{"b2b"}}); err != nil {
		t.Fatal(err)
	}
	if res, err := c.CreateTicket(w.ID, api.NewTicket{Space: "B2B", Summary: "Tidy the logs"}); err != nil || len(res.Work.Tickets) == 0 {
		t.Fatalf("auto-approved ticket: %+v %v", res, err)
	}
	set, _ := c.ApprovalSettings()
	if set.Spaces[0] != "B2B" || set.PRs != api.AutoAsk {
		t.Fatalf("settings kept as %+v", set)
	}

	page, err := c.Chat(w.ID, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	var cards []string
	for _, it := range page.Items {
		if it.Kind == api.ChatApproved && it.Approved.State == api.ApprovalAuto {
			cards = append(cards, it.Approved.Outcome)
		}
	}
	if len(cards) != 3 || cards[0] != "opened PR #42 in tb: B2B-1 Speed up login" || cards[2] != "created NEW-9: Tidy the logs" {
		t.Fatalf("chat cards: %q", cards)
	}
}

// A PR waits for the user too: yes pushes the branch and runs gh pr create
// in the worktree; no runs nothing. gh pr create typed by the agent is
// refused with the way to ask instead.
func TestPRCreateWaitsForTheUserAndGhIsBlocked(t *testing.T) {
	c, _ := start(t)
	dir := stateDir[c.Base]
	repo := gitRepo(t, t.TempDir(), "tb")
	if err := setup.Save(dir, setup.Config{Workdir: filepath.Dir(repo), Repos: []setup.Repo{{Name: "tb", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 Speed up login", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if w, err = c.AddRepo(w.ID, "tb"); err != nil {
		t.Fatal(err)
	}
	open := func() chan error {
		done := make(chan error, 1)
		go func() {
			_, err := c.OpenPR(w.ID, api.NewPR{Repo: "tb", Title: "B2B-1 Speed up login"})
			done <- err
		}()
		return done
	}

	done := open()
	got := waitApproval(t, c, w.ID)
	if err := c.Decide(got.Approvals[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("declined: err = %v", err)
	}
	if strings.Contains(calls(t, c), "pr create") {
		t.Fatal("gh pr create ran though the user said no")
	}

	done = open()
	got = waitApproval(t, c, w.ID)
	if !strings.Contains(got.Approvals[0].Summary, `PR in tb from B2B-1-speed-up-login: "B2B-1 Speed up login"`) {
		t.Fatalf("summary = %q", got.Approvals[0].Summary)
	}
	if err := c.Decide(got.Approvals[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls(t, c), "gh pr create --head B2B-1-speed-up-login --title B2B-1 Speed up login") {
		t.Fatalf("calls:\n%s", calls(t, c))
	}
	// The branch reached the remote.
	if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "tb-origin", ".git", "refs", "heads", "B2B-1-speed-up-login")); err != nil {
		t.Fatalf("branch not pushed: %v", err)
	}

	d, err := c.Guard(api.Guard{Work: w.ID, Tool: "Bash", Cwd: w.Folder, Input: map[string]any{"command": `cd tb && gh pr create --title x --body y`}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Decision != "deny" || !strings.Contains(d.Reason, "pr_create") {
		t.Fatalf("gh pr create: %+v, want it refused in favour of pr_create", d)
	}
}

// While approvals come and go, a reader never sees one on a work whose
// status doesn't say it's waiting, nor a waiting work with none.
func TestApprovalAndStatusAreReadTogether(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	bad := make(chan string, 1)
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got, err := srv.Get(w.ID)
				if err != nil {
					continue
				}
				waiting := got.Status == api.StatusNeedsInput
				if (len(got.Approvals) > 0) != waiting {
					select {
					case bad <- fmt.Sprintf("status %q with %d approvals", got.Status, len(got.Approvals)):
					default:
					}
				}
			}
		}()
	}
	for range 200 {
		done := make(chan error, 1)
		go func() { done <- srv.Ask(w.ID, api.ApprovalTicket, "Create a ticket", "needs your OK") }()
		for {
			if got, err := srv.Get(w.ID); err == nil && len(got.Approvals) > 0 {
				_ = srv.Decide(got.Approvals[0].ID, false)
				break
			}
		}
		<-done
	}
	close(stop)
	readers.Wait()
	select {
	case msg := <-bad:
		t.Fatal(msg)
	default:
	}
}
