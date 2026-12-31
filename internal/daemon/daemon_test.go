package daemon_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/hook"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
)

// start runs a daemon on a tmux socket of its own, so tests never meet a
// real server. It returns the API client and the daemon's local socket.
func start(t *testing.T) (*client.Client, string) {
	t.Helper()
	c, sock, _ := startServer(t)
	return c, sock
}

// startServer is start that also returns the daemon, for tests that reach
// into it.
func startServer(t *testing.T) (*client.Client, string, *daemon.Server) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	// A short dir: unix socket paths are limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "lsg")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "d.sock")
	tm := tmux.Tmux{Socket: fmt.Sprintf("lasagna-test-%d-%s", os.Getpid(), strings.ReplaceAll(t.Name(), "/", "-")), Config: "/dev/null"}
	stubs(t, dir)
	srv := &daemon.Server{Tmux: tm, Token: "test-token", Store: db, StateDir: dir, HookSocket: sock,
		ClaudeConfig: filepath.Join(dir, "claude.json")}
	hs := httptest.NewServer(srv.Handler())
	stateDir[hs.URL] = dir
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stopPoll := context.WithCancel(context.Background())
	go srv.Poll(ctx)
	local := &http.Server{Handler: srv.LocalHandler()}
	go func() { _ = local.Serve(ln) }()
	t.Cleanup(func() {
		stopPoll()
		hs.Close()
		_ = local.Close()
		_, _ = tm.Run("kill-server")
		// tmux leaves the socket file behind after kill-server.
		tmpdir := os.Getenv("TMUX_TMPDIR")
		if tmpdir == "" {
			tmpdir = "/tmp"
		}
		_ = os.Remove(filepath.Join(tmpdir, fmt.Sprintf("tmux-%d", os.Getuid()), tm.Socket))
		_ = db.Close()
		if data := filepath.Join(dir, "mutagen"); hasDir(data) {
			stop := exec.Command("mutagen", "daemon", "stop")
			stop.Env = append(os.Environ(), "MUTAGEN_DATA_DIRECTORY="+data)
			_ = stop.Run()
		}
		_ = os.RemoveAll(dir)
	})
	return &client.Client{Base: hs.URL, Token: "test-token"}, sock, srv
}

func hasDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// stubs puts fake acli and gh first on PATH. acli knows B2B-1 and nothing
// else, and creates NEW-9; every call is logged to <dir>/calls.
func stubs(t *testing.T, dir string) {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	acli := `#!/bin/sh
echo "acli $*" >> "` + dir + `/calls"
case "$*" in
  "jira auth status") echo "  Site: example.atlassian.net" ;;
  *"workitem search"*B2B-404*) echo "✗ Error: failed to parse JQL query: issue does not exist or you do not have permission to see it." ;;
  *"workitem search"*) echo '[{"key":"B2B-1","fields":{"summary":"Login is slow","status":{"name":"To Do"}}}]' ;;
  *"workitem create"*) echo '{"key":"NEW-9"}' ;;
esac
`
	gh := `#!/bin/sh
echo "gh $*" >> "` + dir + `/calls"
case "$*" in
  *"pr view https://github.com/acme/infra/pull/6948"*) echo '{"number":6948,"title":"Deny Parameter Store reads","state":"MERGED","isDraft":false,"baseRefName":"deny-ssm","headRefName":"deny-ssm-reads","url":"https://github.com/acme/infra/pull/6948","reviewDecision":"APPROVED","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"}]}' ;;
  *"pr list --head B2B-7-login --state open"*) echo '[{"url":"https://github.com/acme/tb/pull/12"}]' ;;
  *"pr view 123 --json url"*) echo '{"url":"https://github.com/acme/tb/pull/123"}' ;;
  "pr create "*) echo 'https://github.com/acme/tb/pull/42' ;;
  *"--repo acme/tb --head B2B-1-"*) echo '[{"number":7,"title":"Speed up","state":"OPEN","isDraft":false,"baseRefName":"main","headRefName":"B2B-1-speed-up","url":"https://github.com/acme/tb/pull/7","reviewDecision":"REVIEW_REQUIRED","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"status":"IN_PROGRESS","conclusion":""}]}]' ;;
  *) echo '[]' ;;
esac
`
	// claude records its arguments, then waits like an agent at its prompt.
	claude := `#!/bin/sh
printf '%s\n' "$@" > "` + dir + `/claude-args"
exec sleep 300
`
	os.WriteFile(filepath.Join(bin, "claude"), []byte(claude), 0o755)
	os.WriteFile(filepath.Join(bin, "acli"), []byte(acli), 0o755)
	os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func calls(t *testing.T, c *client.Client) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(stateDir[c.Base], "calls"))
	return string(b)
}

// stateDir finds a test daemon's state dir from its URL.
var stateDir = map[string]string{}

// gitRepo makes a repo with an origin in dir/name and returns its path.
func gitRepo(t *testing.T, dir, name string) string {
	t.Helper()
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	run := func(in string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = in, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	origin := filepath.Join(dir, name+"-origin")
	run(dir, "init", "-q", "-b", "main", origin)
	os.WriteFile(filepath.Join(origin, "README"), []byte("hi\n"), 0o644)
	run(origin, "add", ".")
	run(origin, "commit", "-q", "-m", "one")
	repo := filepath.Join(dir, name)
	run(dir, "clone", "-q", origin, repo)
	return repo
}

func TestWorksCreateListDelete(t *testing.T) {
	c, _ := start(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	works, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(works) != 1 || works[0].ID != w.ID || works[0].Status != api.StatusRunning || len(works[0].Tickets) != 0 {
		t.Fatalf("works = %+v, want one running work with no tickets", works)
	}
	if b, err := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md")); err != nil || !strings.Contains(string(b), "Tidy the logs") {
		t.Fatalf("CLAUDE.md: %v %s", err, b)
	}
	if strings.Contains(calls(t, c), "create") {
		t.Fatal("a work with no Jira space created a ticket")
	}
	if err := c.Delete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if works, _ = c.List(); len(works) != 0 {
		t.Fatalf("works after delete = %+v, want none", works)
	}
	if _, err := os.Stat(w.Folder); !os.IsNotExist(err) {
		t.Fatalf("folder still there after remove: %v", err)
	}
	bad := &client.Client{Base: c.Base, Token: "wrong"}
	if _, err := bad.List(); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong token: err = %v, want 401", err)
	}
}

// A work's session holds the agent's pane alone.
func TestSessionHoldsOnlyTheAgent(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "one pane", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	panes, err := srv.Tmux.Run("list-panes", "-t", "="+w.Session+":", "-F", "#{pane_id}")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(panes)); n != 1 {
		t.Fatalf("session has %d panes, want the agent's alone", n)
	}
	if v, _ := srv.Tmux.Run("show-options", "-gv", "detach-on-destroy"); strings.TrimSpace(v) != "off" {
		t.Fatalf("detach-on-destroy = %q, want off", strings.TrimSpace(v))
	}
}

// A key in the summary is linked (and nothing is created); an unknown key
// is refused; with no key, the Jira space gets a new ticket.
func TestNewWorkTickets(t *testing.T) {
	c, _ := start(t)
	w, err := c.Create(api.CreateWork{Summary: "B2B-1 speed up login", JiraSpace: "B2B", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Tickets) != 1 || w.Tickets[0].Key != "B2B-1" || w.Tickets[0].How != api.TicketLinked ||
		w.Tickets[0].Status != "To Do" || w.Tickets[0].URL != "https://example.atlassian.net/browse/B2B-1" {
		t.Fatalf("tickets = %+v", w.Tickets)
	}
	if strings.Contains(calls(t, c), "create") {
		t.Fatal("a summary with a key also created a ticket")
	}
	if _, err := c.Create(api.CreateWork{Summary: "B2B-404 nope", Command: "sh"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown key: err = %v", err)
	}
	w, err = c.Create(api.CreateWork{Summary: "Rotate the keys", JiraSpace: "plat", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Tickets) != 1 || w.Tickets[0].Key != "NEW-9" || w.Tickets[0].How != api.TicketCreated {
		t.Fatalf("tickets = %+v", w.Tickets)
	}
	if !strings.Contains(calls(t, c), "workitem create --project PLAT --type Task --summary Rotate the keys --json") {
		t.Fatalf("calls = %s", calls(t, c))
	}
}

// add-repo makes a worktree inside the work's folder on the work's branch,
// and summary changes rewrite CLAUDE.md.
func TestAddRepoAndSummary(t *testing.T) {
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
	if _, err := c.AddRepo(w.ID, "nope"); err == nil || !strings.Contains(err.Error(), "doesn't know a repo called") {
		t.Fatalf("unknown repo: err = %v", err)
	}
	w, err = c.AddRepo(w.ID, "tb")
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(w.Folder, "tb")
	if len(w.Repos) != 1 || w.Repos[0].Worktree != wt || w.Repos[0].Branch != "B2B-1-speed-up-login" {
		t.Fatalf("repos = %+v", w.Repos)
	}
	if _, err := os.Stat(filepath.Join(wt, "README")); err != nil {
		t.Fatalf("worktree not checked out: %v", err)
	}
	if _, err := c.SetSummary(w.ID, "B2B-1 Speed up login and signup"); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(w.Folder, "CLAUDE.md"))
	for _, want := range []string{"Speed up login and signup", "work_get"} {
		if !strings.Contains(string(md), want) {
			t.Fatalf("CLAUDE.md lacks %q:\n%s", want, md)
		}
	}
	if err := c.Delete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
}

// A hook posted on the local socket changes the work's status, and /events
// subscribers hear it.
func TestHookStatusEvent(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "agent", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events := make(chan api.Event, 16)
	go func() { _ = c.Events(ctx, func(ev api.Event) { events <- ev }) }()
	if ev := <-events; ev.Type != "snapshot" {
		t.Fatalf("first event = %+v, want snapshot", ev)
	}
	for _, step := range []struct{ event, want string }{
		{"UserPromptSubmit", api.StatusWorking},
		{"Notification", api.StatusNeedsInput},
		{"Stop", api.StatusIdle},
	} {
		if err := hook.Send(ctx, sock, w.ID, step.event, strings.NewReader(`{"hook_event_name":"`+step.event+`"}`)); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case ev := <-events:
				if ev.Type != "status" {
					continue // a refresh can send "updated"
				}
				if ev.ID != w.ID || ev.Status != step.want {
					t.Fatalf("after %s: event = %+v, want status %s", step.event, ev, step.want)
				}
			case <-ctx.Done():
				t.Fatalf("no event after %s", step.event)
			}
			break
		}
	}
	works, _ := c.List()
	if works[0].Status != api.StatusIdle {
		t.Fatalf("stored status = %q, want idle", works[0].Status)
	}
}

// An artifact the agent publishes shows on its work; publishing it again
// renames it rather than adding it twice; the user can add and remove links.
func TestWorkLinks(t *testing.T) {
	c, sock := start(t)
	w, err := c.Create(api.CreateWork{Summary: "docs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	publish := func(title, url string) {
		t.Helper()
		payload := fmt.Sprintf(`{"hook_event_name":"PostToolUse","tool_name":"Artifact",
			"tool_input":{"action":"publish","file_path":"/x/%s.html"},
			"tool_response":"Published %s"}`, title, url)
		if err := hook.Send(ctx, sock, w.ID, "PostToolUse", strings.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
	}
	publish("plan", "https://claude.ai/artifact/abc123")
	publish("plan-v2", "https://claude.ai/artifact/abc123/")
	got, err := c.Get(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Links) != 1 || got.Links[0].Title != "plan-v2" || got.Links[0].Kind != api.LinkArtifact || got.Links[0].Source != api.SourceAuto {
		t.Fatalf("links = %+v, want one artifact named plan-v2", got.Links)
	}
	got, err = c.AddLink(w.ID, api.AddLink{URL: "https://acme.atlassian.net/wiki/spaces/ENG/pages/9/Runbook"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Links) != 2 || got.Links[1].Title != "Runbook" || got.Links[1].Kind != api.LinkWiki || got.Links[1].Source != api.SourceUser {
		t.Fatalf("links after add = %+v", got.Links)
	}
	if _, err := c.AddLink(w.ID, api.AddLink{URL: "not a url"}); err == nil {
		t.Fatal("a link that isn't a web address was taken")
	}
	got, err = c.DeleteLink(w.ID, got.Links[0].N)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Links) != 1 || got.Links[0].Title != "Runbook" {
		t.Fatalf("links after delete = %+v", got.Links)
	}
}

// A doc first seen without a name gets its real one from a read of it or
// from another work; a generic name never replaces a real one, and the
// user's name stays.
func TestDocTitles(t *testing.T) {
	c, sock := start(t)
	a, _ := c.Create(api.CreateWork{Summary: "offsite", Command: "sh"})
	b, _ := c.Create(api.CreateWork{Summary: "budget", Command: "sh"})
	const u = "https://claude.ai/artifact/q1Offsite"
	call := func(id, tool, input, response string) {
		t.Helper()
		payload := fmt.Sprintf(`{"hook_event_name":"PostToolUse","tool_name":%q,"tool_input":%s,"tool_response":%s}`, tool, input, response)
		if err := hook.Send(context.Background(), sock, id, "PostToolUse", strings.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
	}
	title := func(id string) string {
		t.Helper()
		w, err := c.Get(id)
		if err != nil || len(w.Links) != 1 {
			t.Fatalf("links of %s = %+v %v", id, w.Links, err)
		}
		return w.Links[0].Title
	}
	republish := `{"slug":"q1Offsite","url":"` + u + `","version":"v2"}`
	call(a.ID, "mcp__claude-artifacts__publish_version", `{"slug":"q1Offsite"}`, republish)
	if got := title(a.ID); got != "Claude artifact" {
		t.Fatalf("republished title = %q", got)
	}
	call(a.ID, "mcp__claude-artifacts__get_artifact", `{"slug":"q1Offsite"}`, `{"url":"`+u+`","title":"Team offsite plan"}`)
	if got := title(a.ID); got != "Team offsite plan" {
		t.Fatalf("title after a read = %q", got)
	}
	call(a.ID, "mcp__claude-artifacts__publish_version", `{"slug":"q1Offsite"}`, republish)
	if got := title(a.ID); got != "Team offsite plan" {
		t.Fatalf("a generic name replaced the real one: %q", got)
	}
	if _, err := c.AddLink(b.ID, api.AddLink{URL: u, Source: api.SourceAgent}); err != nil {
		t.Fatal(err)
	}
	if got := title(b.ID); got != "Team offsite plan" {
		t.Fatalf("title from the other work = %q", got)
	}
	if _, err := c.RenameLink(b.ID, 1, "Offsite"); err != nil {
		t.Fatal(err)
	}
	call(b.ID, "mcp__claude-artifacts__publish_version", `{"slug":"q1Offsite","title":"Offsite v3"}`, `{"url":"`+u+`","title":"Offsite v3"}`)
	if got := title(b.ID); got != "Offsite" {
		t.Fatalf("capture renamed the user's name: %q", got)
	}
}

// The poller fills in each repo's PRs (with CI summed up) and pushes the
// work as updated; a repo it can't map to GitHub is noted on the work.
func TestRefreshPRs(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events := make(chan api.Event, 64)
	go func() { _ = c.Events(ctx, func(ev api.Event) { events <- ev }) }()
	if _, err := c.AddRepo(w.ID, "tb"); err != nil {
		t.Fatal(err)
	}
	waitFor := func(ok func(api.Work) bool) api.Work {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if ev.Work != nil && ev.Work.ID == w.ID && ok(*ev.Work) {
					return *ev.Work
				}
			case <-ctx.Done():
				got, _ := c.Get(w.ID)
				t.Fatalf("no matching update; work = %+v", got)
			}
		}
	}
	// A local origin is not on GitHub: that is noted, not fatal.
	waitFor(func(w api.Work) bool { return strings.Contains(w.Error, "not on GitHub") })

	cmd := exec.Command("git", "-C", repo, "remote", "set-url", "origin", "https://github.com/acme/tb.git")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := c.SetSummary(w.ID, "B2B-1 Speed up login fast"); err != nil { // a change refreshes
		t.Fatal(err)
	}
	got := waitFor(func(w api.Work) bool { return len(w.Repos) == 1 && len(w.Repos[0].PRs) == 1 })
	pr := got.Repos[0].PRs[0]
	if pr.Number != 7 || pr.CI != "pending" || pr.Review != "REVIEW_REQUIRED" || pr.Base != "main" || pr.Head != "B2B-1-speed-up" || got.Error != "" {
		t.Fatalf("work = %+v", got)
	}
}

// What a hook says the work waits on: a permission prompt in words, a
// question asked with AskUserQuestion or as the last words of a turn, and
// nothing for a turn that just ended or Claude idling at its prompt.
func TestHookStatusDetail(t *testing.T) {
	dir := t.TempDir()
	transcript := func(name string, lines ...string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	reply := func(text string) string {
		return `{"type":"assistant","message":{"content":[{"type":"text","text":` + strconv.Quote(text) + `}]}}`
	}
	// The question is in the last reply with text; a later tool call and a
	// subagent's question come after it and don't count.
	asked := transcript("asked.jsonl", `{"type":"user","message":{"content":"go"}}`,
		reply("I opened two PRs.\n\nWant me to merge them once CI passes?"),
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"Should I look?"}]}}`)
	done := transcript("done.jsonl", reply("Both PRs are merged. Nothing left to do."))
	// Offering choices is asking too, question mark or not.
	choices := transcript("choices.jsonl", reply("This work has no tickets yet. I can do either of these next:\n1. Look up the signal in Datadog.\n2. Draft a Terraform change."))
	// The Stop ran before the reply was written: the question before the
	// user's newer prompt has had its answer.
	late := transcript("late.jsonl", reply("Which do you want?"), `{"type":"user","message":{"content":"The second"}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`)
	for _, tc := range []struct {
		hook           api.Hook
		status, detail string
	}{
		{api.Hook{Event: "Stop", Payload: map[string]any{"transcript_path": late}}, api.StatusIdle, ""},
		{api.Hook{Event: "Stop", Payload: map[string]any{"transcript_path": late, "last_assistant_message": "It is pushed.\n\nCI is green. Shall I **merge** it?"}}, api.StatusNeedsInput, "asked: Shall I **merge** it?"},
		{api.Hook{Event: "Stop", Payload: map[string]any{"last_assistant_message": "Started.", "background_tasks": []any{map[string]any{"status": "running"}}}}, api.StatusIdle, api.BackgroundDetail},
		{api.Hook{Event: "Notification", Payload: map[string]any{"message": "Claude needs your permission to use Bash"}}, api.StatusNeedsInput, "asks permission: Bash"},
		{api.Hook{Event: "Notification", Payload: map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission"}}, api.StatusNeedsInput, "needs your answer"},
		{api.Hook{Event: "Notification", Payload: map[string]any{"message": "Claude is waiting for your input"}}, "", ""},
		{api.Hook{Event: "Notification", Payload: map[string]any{"notification_type": "idle_prompt", "message": "Claude is idle"}}, "", ""},
		{api.Hook{Event: "Notification", Payload: map[string]any{"notification_type": "elicitation_dialog", "message": "Pick one"}}, api.StatusNeedsInput, "has a question for you"},
		{api.Hook{Event: "Stop", Payload: map[string]any{"transcript_path": asked}}, api.StatusNeedsInput, "asked: Want me to merge them once CI passes?"},
		{api.Hook{Event: "Stop", Payload: map[string]any{"transcript_path": done}}, api.StatusIdle, ""},
		{api.Hook{Event: "Stop", Payload: map[string]any{"transcript_path": choices}}, api.StatusNeedsInput, "asked: This work has no tickets yet. I can do either of these next: 1. Look up the signal in Datadog. 2. Draft a Terraform change."},
		{api.Hook{Event: "PreToolUse", Payload: map[string]any{"tool_name": "AskUserQuestion"}}, api.StatusNeedsInput, "has a question for you"},
		{api.Hook{Event: "PreToolUse", Payload: map[string]any{"tool_name": "Read"}}, api.StatusWorking, ""},
		{api.Hook{Event: "Stop"}, api.StatusIdle, ""},
		{api.Hook{Event: "StopFailure", Payload: map[string]any{"error": "authentication_failed"}}, api.StatusNeedsInput, api.SignedOutDetail},
		{api.Hook{Event: "StopFailure", Payload: map[string]any{"error": "server_error"}}, api.StatusNeedsInput, "stopped on an error"},
	} {
		status, detail := daemon.StatusOf(tc.hook)
		if status != tc.status || detail != tc.detail {
			t.Errorf("%s %v: got %q %q, want %q %q", tc.hook.Event, tc.hook.Payload, status, detail, tc.status, tc.detail)
		}
	}

	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Hook(api.Hook{Work: w.ID, Event: "Notification", Payload: map[string]any{"message": "Claude needs your permission to use Bash"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get(w.ID); got.StatusDetail != "asks permission: Bash" {
		t.Fatalf("detail after the notification = %q", got.StatusDetail)
	}
	if err := srv.Hook(api.Hook{Work: w.ID, Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get(w.ID); got.Status != api.StatusIdle || got.StatusDetail != "" {
		t.Fatalf("after Stop: status %q, detail %q", got.Status, got.StatusDetail)
	}
}

// A pull request's address goes to the work's PRs, a Jira issue's page to
// its tickets, and an artifact to its docs. The poller fills in a linked
// PR's state, checks and review; d in the pane (here the API) unlinks it.
func TestLinksRouteToPRsTicketsAndDocs(t *testing.T) {
	c, _, srv := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "Lock down Parameter Store", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{
		"https://github.com/acme/infra/pull/6948",
		"https://example.atlassian.net/browse/B2B-1",
		"https://claude.ai/artifact/abc",
	} {
		if w, err = c.AddLink(w.ID, api.AddLink{URL: u, Source: api.SourceAgent}); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
	}
	if len(w.LinkedPRs) != 1 || w.LinkedPRs[0].Repo != "acme/infra" || w.LinkedPRs[0].Number != 6948 {
		t.Fatalf("linked PRs = %+v", w.LinkedPRs)
	}
	if len(w.Tickets) != 1 || w.Tickets[0].Key != "B2B-1" {
		t.Fatalf("tickets = %+v", w.Tickets)
	}
	if len(w.Links) != 1 || w.Links[0].Kind != api.LinkArtifact {
		t.Fatalf("docs = %+v", w.Links)
	}

	srv.Refresh()
	var pr api.PR
	for i := 0; i < 100 && pr.State == ""; i++ {
		got, _ := c.Get(w.ID)
		if len(got.LinkedPRs) == 1 {
			pr = got.LinkedPRs[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pr.State != "MERGED" || pr.Review != "APPROVED" || pr.CI != "passing" || pr.Title != "Deny Parameter Store reads" ||
		pr.Base != "deny-ssm" || pr.Head != "deny-ssm-reads" {
		t.Fatalf("refreshed linked PR = %+v", pr)
	}

	if w, err = c.UnlinkPR(w.ID, pr.URL); err != nil || len(w.LinkedPRs) != 0 {
		t.Fatalf("after unlink: %+v, %v", w.LinkedPRs, err)
	}
	// Linking it by hand shows it again; the app and the web UI sent the
	// address to remove in the body, which still works.
	if w, err = c.LinkPR(w.ID, pr.URL); err != nil || len(w.LinkedPRs) != 1 {
		t.Fatalf("after linking again: %+v, %v", w.LinkedPRs, err)
	}
	req, _ := http.NewRequest("DELETE", c.Base+"/works/"+w.ID+"/linked-prs", strings.NewReader(`{"url":"`+pr.URL+`"}`))
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got, _ := c.Get(w.ID); res.StatusCode != http.StatusOK || len(got.LinkedPRs) != 0 {
		t.Fatalf("unlink with a body: %d, %+v", res.StatusCode, got.LinkedPRs)
	}
}

// Lasagna's tmux server takes the mouse by default.
func TestMouseOn(t *testing.T) { checkMouse(t, nil, "on") }

// `mouse: false` in the config leaves the mouse to the terminal.
func TestMouseOff(t *testing.T) {
	off := false
	checkMouse(t, &off, "off")
}

func checkMouse(t *testing.T, mouse *bool, want string) {
	t.Helper()
	c, _, srv := startServer(t)
	if err := setup.Save(srv.StateDir, setup.Config{Mouse: mouse}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(api.CreateWork{Summary: "mouse", Command: "sh"}); err != nil {
		t.Fatal(err)
	}
	got, err := srv.Tmux.Run("show-options", "-gv", "mouse")
	if err != nil || strings.TrimSpace(got) != want {
		t.Fatalf("mouse = %q (%v), want %q", strings.TrimSpace(got), err, want)
	}
}

// A PATCH with an empty body changes nothing and answers with the work;
// one with only a blank summary is refused.
func TestPatchEmptyBody(t *testing.T) {
	c, _, _ := startServer(t)
	w, err := c.Create(api.CreateWork{Summary: "patch", Command: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if resp := req(t, c, "PATCH", "/works/"+w.ID, `{}`, true, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("empty patch: %d, want 200", resp.StatusCode)
	}
	if resp := req(t, c, "PATCH", "/works/"+w.ID, `{"summary":" "}`, true, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank summary: %d, want 400", resp.StatusCode)
	}
}
